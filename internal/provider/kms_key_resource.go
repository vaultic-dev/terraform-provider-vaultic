package provider

import (
	"context"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework-validators/int64validator"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/booldefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

var (
	_ resource.Resource                = &kmsKeyResource{}
	_ resource.ResourceWithConfigure   = &kmsKeyResource{}
	_ resource.ResourceWithImportState = &kmsKeyResource{}
	_ resource.ResourceWithModifyPlan  = &kmsKeyResource{}
)

func NewKMSKeyResource() resource.Resource {
	return &kmsKeyResource{}
}

type kmsKeyResource struct {
	client *Client
}

type kmsKeyModel struct {
	Workspace       types.String `tfsdk:"workspace"`
	Name            types.String `tfsdk:"name"`
	Type            types.String `tfsdk:"type"`
	Description     types.String `tfsdk:"description"`
	RotationDays    types.Int64  `tfsdk:"rotation_days"`
	LogUses         types.Bool   `tfsdk:"log_uses"`
	Enabled         types.Bool   `tfsdk:"enabled"`
	RotationTrigger types.String `tfsdk:"rotation_trigger"`
	CurrentVersion  types.Int64  `tfsdk:"current_version"`
	PublicKeyPEM    types.String `tfsdk:"public_key_pem"`
}

func (r *kmsKeyResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_kms_key"
}

func (r *kmsKeyResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		Description: "A KMS key that applications use through the Vaultic API to encrypt or sign their data. The key " +
			"material never leaves Vaultic, so it is never in Terraform state. Needs the Team plan.\n\n" +
			"Destroying this resource only disables the key: deleting it would make everything encrypted with it " +
			"unreadable, so a person has to do that in the app or the CLI. To manage the key again, import it.",
		Attributes: map[string]schema.Attribute{
			"workspace": schema.StringAttribute{
				Required:      true,
				Description:   "Workspace slug.",
				PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplace()},
			},
			"name": schema.StringAttribute{
				Required:      true,
				Description:   "Lower-case letters, digits and `-`. A name can never be used again for another key.",
				PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplace()},
			},
			"type": schema.StringAttribute{
				Required: true,
				Description: "`aes-256-gcm` to encrypt; `hmac-sha256`, `ed25519`, `ecdsa-p256`, `rsa-3072` or `rsa-4096` " +
					"to sign. Changing it needs a new name.",
				Validators: []validator.String{
					stringvalidator.OneOf("aes-256-gcm", "hmac-sha256", "ed25519", "ecdsa-p256", "rsa-3072", "rsa-4096"),
				},
				PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplace()},
			},
			"description": schema.StringAttribute{Optional: true},
			"rotation_days": schema.Int64Attribute{
				Optional:    true,
				Description: "Make a new version this often, 1–3650 days. Unset: only by hand.",
				Validators:  []validator.Int64{int64validator.Between(1, 3650)},
			},
			"log_uses": schema.BoolAttribute{
				Optional:    true,
				Computed:    true,
				Default:     booldefault.StaticBool(false),
				Description: "Write every use to the audit log. Defaults to false.",
			},
			"enabled": schema.BoolAttribute{
				Optional:    true,
				Computed:    true,
				Default:     booldefault.StaticBool(true),
				Description: "A disabled key refuses every operation. Defaults to true.",
			},
			"rotation_trigger": schema.StringAttribute{
				Optional:    true,
				Description: "Any value. Changing it makes a new version of the key now.",
			},
			"current_version": schema.Int64Attribute{
				Computed:    true,
				Description: "The version new data uses.",
			},
			"public_key_pem": schema.StringAttribute{
				Computed:    true,
				Description: "Public key of the current version. Null for `aes-256-gcm` and `hmac-sha256`.",
			},
		},
	}
}

func (r *kmsKeyResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	r.client = configureClient(req, &resp.Diagnostics)
}

// ModifyPlan stops a replacement that can't work: destroying only disables the key, so its name
// stays taken and creating the new one would fail halfway.
func (r *kmsKeyResource) ModifyPlan(ctx context.Context, req resource.ModifyPlanRequest, resp *resource.ModifyPlanResponse) {
	if req.State.Raw.IsNull() || req.Plan.Raw.IsNull() {
		return
	}
	var plan, state kmsKeyModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() || plan.Type.IsUnknown() || plan.Name.IsUnknown() || plan.Workspace.IsUnknown() {
		return
	}
	if !plan.Type.Equal(state.Type) && plan.Name.Equal(state.Name) && plan.Workspace.Equal(state.Workspace) {
		resp.Diagnostics.AddAttributeError(path.Root("type"), "A KMS key can't change its type",
			"Names are never reused, so a key of another type needs another `name`.")
	}
}

func (m *kmsKeyModel) fill(k *KMSKey) {
	m.Name = types.StringValue(k.Name)
	m.Type = types.StringValue(k.Type)
	m.Description = stringOrNull(k.Description)
	m.RotationDays = types.Int64PointerValue(k.RotationDays)
	m.LogUses = types.BoolValue(k.LogUses)
	m.Enabled = types.BoolValue(k.State == "enabled")
	m.CurrentVersion = types.Int64Value(k.CurrentVersion)
	m.PublicKeyPEM = types.StringNull()
	for _, v := range k.Versions {
		if v.Version == k.CurrentVersion {
			m.PublicKeyPEM = stringOrNull(v.PublicKeyPEM)
		}
	}
}

func (m *kmsKeyModel) settings() map[string]any {
	return map[string]any{
		"description":  m.Description.ValueStringPointer(),
		"rotationDays": m.RotationDays.ValueInt64Pointer(),
		"logUses":      m.LogUses.ValueBool(),
	}
}

func (r *kmsKeyResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan kmsKeyModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	workspace, name, enabled := plan.Workspace.ValueString(), plan.Name.ValueString(), plan.Enabled.ValueBool()
	body := plan.settings()
	body["name"] = name
	body["type"] = plan.Type.ValueString()
	key, err := r.client.CreateKMSKey(workspace, body)
	if err != nil {
		apiErrorDiag(&resp.Diagnostics, "Error creating the Vaultic KMS key", err)
		if existing, getErr := r.client.GetKMSKey(workspace, name); getErr == nil {
			resp.Diagnostics.AddWarning("The key already exists",
				"It is "+strings.ReplaceAll(existing.State, "_", " ")+". To manage it here: tofu import <address> "+workspace+"/"+name)
		}
		return
	}
	if !enabled {
		if key, err = r.client.UpdateKMSKey(workspace, name, map[string]any{"enabled": false}); err != nil {
			apiErrorDiag(&resp.Diagnostics, "Error disabling the new Vaultic KMS key", err)
			return
		}
	}
	plan.fill(key)
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *kmsKeyResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state kmsKeyModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	key, err := r.client.GetKMSKey(state.Workspace.ValueString(), state.Name.ValueString())
	if IsNotFound(err) {
		resp.State.RemoveResource(ctx)
		return
	}
	if err != nil {
		apiErrorDiag(&resp.Diagnostics, "Error reading the Vaultic KMS key", err)
		return
	}
	state.fill(key)
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

func (r *kmsKeyResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan, state kmsKeyModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	workspace, name := plan.Workspace.ValueString(), plan.Name.ValueString()
	rotate := !plan.RotationTrigger.Equal(state.RotationTrigger) && !plan.RotationTrigger.IsNull() && !state.RotationTrigger.IsNull()
	body := plan.settings()
	body["enabled"] = plan.Enabled.ValueBool()
	key, err := r.client.UpdateKMSKey(workspace, name, body)
	if err != nil {
		apiErrorDiag(&resp.Diagnostics, "Error updating the Vaultic KMS key", err)
		return
	}
	if rotate {
		rotated, err := r.client.RotateKMSKey(workspace, name)
		if err != nil {
			apiErrorDiag(&resp.Diagnostics, "Error rotating the Vaultic KMS key", err)
			plan.RotationTrigger = state.RotationTrigger // so that the next apply tries again
		} else {
			key = rotated
		}
	}
	plan.fill(key)
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *kmsKeyResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state kmsKeyModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	workspace, name := state.Workspace.ValueString(), state.Name.ValueString()
	key, err := r.client.GetKMSKey(workspace, name)
	if IsNotFound(err) || err == nil && key.State != "enabled" {
		return
	}
	if err == nil {
		_, err = r.client.UpdateKMSKey(workspace, name, map[string]any{"enabled": false})
	}
	if err != nil {
		apiErrorDiag(&resp.Diagnostics, "Error disabling the Vaultic KMS key", err)
		return
	}
	resp.Diagnostics.AddWarning("The KMS key was disabled, not deleted",
		"To delete \""+name+"\" for good, run: vaultic kms delete "+name)
}

func (r *kmsKeyResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	workspace, name, ok := strings.Cut(req.ID, "/")
	if !ok || workspace == "" || name == "" {
		resp.Diagnostics.AddError("Invalid import ID", "Expected <workspace>/<key name>.")
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("workspace"), workspace)...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("name"), name)...)
}

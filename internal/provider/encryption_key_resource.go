package provider

import (
	"context"

	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

var (
	_ resource.Resource                = &encryptionKeyResource{}
	_ resource.ResourceWithConfigure   = &encryptionKeyResource{}
	_ resource.ResourceWithImportState = &encryptionKeyResource{}
)

const ownerOnlyNote = "Needs the Enterprise plan and a workspace owner's session token. A configuration token can't " +
	"do this, so use a separate provider alias."

func NewEncryptionKeyResource() resource.Resource {
	return &encryptionKeyResource{}
}

type encryptionKeyResource struct {
	client *Client
}

type encryptionKeyModel struct {
	Workspace          types.String `tfsdk:"workspace"`
	Kind               types.String `tfsdk:"kind"`
	KeyID              types.String `tfsdk:"key_id"`
	Settings           types.Map    `tfsdk:"settings"`
	AcknowledgeKeyLoss types.Bool   `tfsdk:"acknowledge_key_loss"`
	RotationTrigger    types.String `tfsdk:"rotation_trigger"`
	Status             types.String `tfsdk:"status"`
}

func (r *encryptionKeyResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_encryption_key"
}

func (r *encryptionKeyResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		Description: "Protects a workspace with an encryption key you control. Creating it re-encrypts every value in " +
			"the workspace; changing the key re-wraps the workspace key; destroying it hands the key back to Vaultic, " +
			"for which your key must still work, so destroy this before the key itself.\n\n" +
			"If the key is deleted, the workspace's secrets are lost for good. Protect the key with " +
			"`lifecycle { prevent_destroy = true }`.\n\n" + ownerOnlyNote,
		Attributes: map[string]schema.Attribute{
			"workspace": schema.StringAttribute{
				Required:      true,
				Description:   "Workspace slug.",
				PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplace()},
			},
			"kind": schema.StringAttribute{
				Required:    true,
				Description: "`aws_kms`, `gcp_kms`, `azure_key_vault`, `hashicorp_vault`, `https` or `kmip`.",
				Validators: []validator.String{
					stringvalidator.OneOf("aws_kms", "gcp_kms", "azure_key_vault", "hashicorp_vault", "https", "kmip"),
				},
			},
			"key_id": schema.StringAttribute{
				Required: true,
				Description: "The key: a KMS key ARN, a Cloud KMS key resource name, a Key Vault key identifier without " +
					"version, a Transit key name, an endpoint URL or a KMIP unique identifier.",
			},
			"settings": schema.MapAttribute{
				Optional:    true,
				ElementType: types.StringType,
				Description: "How Vaultic reaches the key. `aws_kms`: `roleArn`. `gcp_kms`: `workloadIdentityProvider`. " +
					"`azure_key_vault`: `tenantId`, `clientId`. `hashicorp_vault`: `address`, `role`, and optionally " +
					"`transitMount`, `authMount`, `namespace`, `caCert`. `https`: optionally `caCert`. `kmip`: `host`, " +
					"`caCert`, and optionally `port`, `clientCert`. Keys follow the API (camelCase). Defaults the server " +
					"fills in are not echoed back.",
			},
			"acknowledge_key_loss": schema.BoolAttribute{
				Required:    true,
				Description: "Must be true: you understand that if the key is deleted, Vaultic can't recover the secrets.",
			},
			"rotation_trigger": schema.StringAttribute{
				Optional: true,
				Description: "Any value. Changing it replaces the workspace key and re-encrypts every value, e.g. with " +
					"`time_rotating.yearly.id`.",
			},
			"status": schema.StringAttribute{
				Computed:    true,
				Description: "`active`, `migrating` or `unavailable`.",
			},
		},
	}
}

func (r *encryptionKeyResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	r.client = configureClient(req, &resp.Diagnostics)
}

func (m *encryptionKeyModel) fill(ctx context.Context, e *WorkspaceEncryption, diags *diag.Diagnostics) {
	m.Kind = types.StringValue(e.Provider)
	m.KeyID = stringOrNull(e.ExternalKeyID)
	m.Status = types.StringValue(e.Status)
	// Only configured settings are compared, so server defaults cause no perpetual diff.
	// AcknowledgeKeyLoss is only null right after an import.
	if m.Settings.IsNull() && !m.AcknowledgeKeyLoss.IsNull() {
		return
	}
	configured := mapOfStrings(ctx, m.Settings, diags)
	out := map[string]string{}
	for k, v := range e.Settings {
		if _, ok := configured[k]; ok || len(configured) == 0 { // none configured: import
			out[k] = v
		}
	}
	settings, d := types.MapValueFrom(ctx, types.StringType, out)
	diags.Append(d...)
	m.Settings = settings
}

func (r *encryptionKeyResource) put(ctx context.Context, m *encryptionKeyModel, diags *diag.Diagnostics) *WorkspaceEncryption {
	if !m.AcknowledgeKeyLoss.ValueBool() {
		diags.AddAttributeError(path.Root("acknowledge_key_loss"), "Key loss not acknowledged",
			"If this key is deleted, the workspace's secrets are lost for good and Vaultic can't recover them. "+
				"Set acknowledge_key_loss = true to confirm that you understand.")
		return nil
	}
	settings := mapOfStrings(ctx, m.Settings, diags)
	if diags.HasError() {
		return nil
	}
	workspace := m.Workspace.ValueString()
	if _, err := r.client.SetupEncryption(workspace); err != nil {
		apiErrorDiag(diags, "Error starting the Vaultic encryption key setup", err)
		return nil
	}
	e, err := r.client.PutEncryption(workspace, map[string]any{
		"provider":           m.Kind.ValueString(),
		"externalKeyId":      m.KeyID.ValueString(),
		"settings":           settings,
		"acknowledgeKeyLoss": true,
	})
	if err != nil {
		apiErrorDiag(diags, "Error setting the Vaultic encryption key", err)
		return nil
	}
	return e
}

func (r *encryptionKeyResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan encryptionKeyModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	existing, err := r.client.GetEncryption(plan.Workspace.ValueString())
	if err != nil {
		apiErrorDiag(&resp.Diagnostics, "Error reading the Vaultic encryption key", err)
		return
	}
	if existing.Provider != "vaultic" {
		resp.Diagnostics.AddError("The workspace already uses its own key", "Import it instead: tofu import <address> "+plan.Workspace.ValueString())
		return
	}
	e := r.put(ctx, &plan, &resp.Diagnostics)
	if e == nil {
		return
	}
	plan.fill(ctx, e, &resp.Diagnostics)
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *encryptionKeyResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state encryptionKeyModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	e, err := r.client.GetEncryption(state.Workspace.ValueString())
	if err == nil && e.Provider == "vaultic" || IsNotFound(err) {
		resp.State.RemoveResource(ctx)
		return
	}
	if err != nil {
		apiErrorDiag(&resp.Diagnostics, "Error reading the Vaultic encryption key", err)
		return
	}
	state.fill(ctx, e, &resp.Diagnostics)
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

func (r *encryptionKeyResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan, state encryptionKeyModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	rotate := !plan.RotationTrigger.Equal(state.RotationTrigger) && !plan.RotationTrigger.IsNull() && !state.RotationTrigger.IsNull()
	// Written back even when the rotation below fails, so that it is what gets retried.
	oldTrigger := state.RotationTrigger

	var e *WorkspaceEncryption
	var err error
	if !plan.Kind.Equal(state.Kind) || !plan.KeyID.Equal(state.KeyID) || !plan.Settings.Equal(state.Settings) {
		if e = r.put(ctx, &plan, &resp.Diagnostics); e == nil {
			return
		}
	} else if e, err = r.client.GetEncryption(plan.Workspace.ValueString()); err != nil {
		apiErrorDiag(&resp.Diagnostics, "Error reading the Vaultic encryption key", err)
		return
	}
	if rotate {
		rotated, err := r.client.RotateEncryption(plan.Workspace.ValueString())
		if err != nil {
			apiErrorDiag(&resp.Diagnostics, "Error rotating the Vaultic workspace key", err)
			plan.RotationTrigger = oldTrigger
		} else {
			e = rotated
		}
	}
	plan.fill(ctx, e, &resp.Diagnostics)
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *encryptionKeyResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state encryptionKeyModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if err := r.client.DisableEncryption(state.Workspace.ValueString()); err != nil && !IsNotFound(err) {
		apiErrorDiag(&resp.Diagnostics, "Error handing the Vaultic encryption key back to Vaultic", err)
	}
}

func (r *encryptionKeyResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("workspace"), req.ID)...)
}

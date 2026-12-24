package provider

import (
	"context"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework-validators/int64validator"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/booldefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/int64default"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

var (
	_ resource.Resource                = &secretRotationResource{}
	_ resource.ResourceWithConfigure   = &secretRotationResource{}
	_ resource.ResourceWithImportState = &secretRotationResource{}
)

func NewSecretRotationResource() resource.Resource {
	return &secretRotationResource{}
}

type secretRotationResource struct {
	client *Client
}

type secretRotationResourceModel struct {
	ID                 types.String `tfsdk:"id"`
	Workspace          types.String `tfsdk:"workspace"`
	Project            types.String `tfsdk:"project"`
	Environment        types.String `tfsdk:"environment"`
	Path               types.String `tfsdk:"path"`
	Key                types.String `tfsdk:"key"`
	Provider           types.String `tfsdk:"rotation_provider"`
	Options            types.Map    `tfsdk:"options"`
	Credentials        types.Map    `tfsdk:"credentials"`
	IntervalMinutes    types.Int64  `tfsdk:"interval_minutes"`
	GraceMinutes       types.Int64  `tfsdk:"grace_minutes"`
	AutoRetire         types.Bool   `tfsdk:"auto_retire"`
	AcknowledgeCutover types.Bool   `tfsdk:"acknowledge_cutover"`
	NextRunAt          types.String `tfsdk:"next_run_at"`
	LastStatus         types.String `tfsdk:"last_status"`
}

func (r *secretRotationResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_secret_rotation"
}

func (r *secretRotationResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	replace := []planmodifier.String{stringplanmodifier.RequiresReplace()}
	resp.Schema = schema.Schema{
		Description: "How one secret is rotated: a rotation provider from the server's catalog " +
			"(`vaultic rotation-providers`), its options and an optional schedule. Vaultic runs scheduled " +
			"rotations itself, stores the new value, and can retire the previous credential automatically. " +
			"Needs the Team plan and an admin (or a token with write access to the environment).\n\n" +
			"`credentials` (the provider's credential options, e.g. `adminKey`) are write-only: the server " +
			"never returns them, so Terraform can't detect a change made outside it. The secret's value " +
			"itself is never read or written by this resource.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				Computed:      true,
				Description:   "`<workspace>/<project>/<environment>[/<folder>]/<key>`.",
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"workspace":   schema.StringAttribute{Required: true, Description: "Workspace slug.", PlanModifiers: replace},
			"project":     schema.StringAttribute{Required: true, Description: "Project slug.", PlanModifiers: replace},
			"environment": schema.StringAttribute{Required: true, Description: "Environment slug.", PlanModifiers: replace},
			"path": schema.StringAttribute{
				Optional:      true,
				Description:   "Folder the secret is in, e.g. `/db`. Omit for the root folder.",
				Validators:    []validator.String{folderPathValidator()},
				PlanModifiers: replace,
			},
			"key": schema.StringAttribute{Required: true, Description: "Secret key. The secret must exist.", PlanModifiers: replace},
			"rotation_provider": schema.StringAttribute{
				Required:    true,
				Description: "Provider id, e.g. `openai-project-key`, `postgres-dual-role`, `aws-iam`.",
			},
			"options": schema.MapAttribute{
				Optional:    true,
				ElementType: types.StringType,
				Description: "Non-credential options, e.g. `{ role = \"app\" }`. Keys follow the catalog (camelCase).",
			},
			"credentials": schema.MapAttribute{
				Optional:    true,
				Sensitive:   true,
				ElementType: types.StringType,
				Description: "Credential options (`secret: true` in the catalog), e.g. `{ adminKey = var.openai_admin_key }`. Write-only.",
			},
			"interval_minutes": schema.Int64Attribute{
				Optional:    true,
				Description: "Minutes between scheduled rotations. Unset: manual only (\"Rotate now\").",
				Validators:  []validator.Int64{int64validator.AtLeast(1)},
			},
			"grace_minutes": schema.Int64Attribute{
				Optional:    true,
				Computed:    true,
				Default:     int64default.StaticInt64(60),
				Description: "Minutes between a rotation and the automatic retire of the previous credential. Default 60.",
				Validators:  []validator.Int64{int64validator.Between(1, 10080)},
			},
			"auto_retire": schema.BoolAttribute{
				Optional:    true,
				Computed:    true,
				Default:     booldefault.StaticBool(false),
				Description: "Retire the previous credential automatically after `grace_minutes`, once every known consumer has the new value. Never forced.",
			},
			"acknowledge_cutover": schema.BoolAttribute{
				Optional:    true,
				Computed:    true,
				Default:     booldefault.StaticBool(false),
				Description: "Required to schedule a provider that cuts the old credential over (postgres, sqlserver, mongodb-atlas, cloudflare, gitlab; mysql and generic-webhook may): each run breaks consumers that have not re-read the secret.",
			},
			"next_run_at": schema.StringAttribute{
				Computed:    true,
				Description: "When the next scheduled rotation is due.",
			},
			"last_status": schema.StringAttribute{
				Computed:    true,
				Description: "`succeeded` or `failed` for the last run, if any.",
			},
		},
	}
}

func (r *secretRotationResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	r.client = configureClient(req, &resp.Diagnostics)
}

func (m *secretRotationResourceModel) path() (string, string, string, string, string) {
	return m.Workspace.ValueString(), m.Project.ValueString(), m.Environment.ValueString(), m.Path.ValueString(), m.Key.ValueString()
}

// body builds the PUT request. Credential keys present in `previous` but no longer configured
// are sent as "" so the server deletes them; unchanged ones are sent again (harmless).
func (m *secretRotationResourceModel) body(ctx context.Context, previous map[string]string, diags *diag.Diagnostics) map[string]any {
	options := map[string]string{}
	for k, v := range mapOfStrings(ctx, m.Options, diags) {
		options[k] = v
	}
	creds := mapOfStrings(ctx, m.Credentials, diags)
	for k := range previous {
		if _, ok := creds[k]; !ok {
			options[k] = ""
		}
	}
	for k, v := range creds {
		options[k] = v
	}
	b := map[string]any{
		"provider":     m.Provider.ValueString(),
		"options":      options,
		"graceMinutes": m.GraceMinutes.ValueInt64(),
		"autoRetire":   m.AutoRetire.ValueBool(),
	}
	if m.IntervalMinutes.IsNull() || m.IntervalMinutes.IsUnknown() {
		b["intervalMinutes"] = nil
	} else {
		b["intervalMinutes"] = m.IntervalMinutes.ValueInt64()
	}
	if m.AcknowledgeCutover.ValueBool() {
		b["acknowledgeCutover"] = true
	}
	return b
}

func (m *secretRotationResourceModel) fill(ctx context.Context, c *RotationConfig, diags *diag.Diagnostics) {
	ws, project, env, folder, key := m.path()
	m.ID = types.StringValue(ws + "/" + project + "/" + env + folder + "/" + key)
	m.Provider = types.StringValue(c.Provider)
	if len(c.Options) == 0 && m.Options.IsNull() {
		m.Options = types.MapNull(types.StringType)
	} else {
		v, d := types.MapValueFrom(ctx, types.StringType, c.Options)
		diags.Append(d...)
		m.Options = v
	}
	if c.IntervalMinutes != nil {
		m.IntervalMinutes = types.Int64Value(*c.IntervalMinutes)
	} else {
		m.IntervalMinutes = types.Int64Null()
	}
	m.GraceMinutes = types.Int64Value(c.GraceMinutes)
	m.AutoRetire = types.BoolValue(c.AutoRetire)
	if m.AcknowledgeCutover.IsNull() || m.AcknowledgeCutover.IsUnknown() {
		m.AcknowledgeCutover = types.BoolValue(c.CutoverAcknowledgedAt != nil)
	}
	m.NextRunAt = stringOrNull(c.NextRunAt)
	m.LastStatus = stringOrNull(c.LastStatus)
}

func (r *secretRotationResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan secretRotationResourceModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	body := plan.body(ctx, nil, &resp.Diagnostics)
	if resp.Diagnostics.HasError() {
		return
	}
	ws, project, env, folder, key := plan.path()
	c, err := r.client.PutRotationConfig(ws, project, env, folder, key, body)
	if err != nil {
		apiErrorDiag(&resp.Diagnostics, "Error creating Vaultic rotation config", err)
		return
	}
	plan.fill(ctx, c, &resp.Diagnostics)
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *secretRotationResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state secretRotationResourceModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	ws, project, env, folder, key := state.path()
	c, err := r.client.GetRotationConfig(ws, project, env, folder, key)
	if IsNotFound(err) {
		resp.State.RemoveResource(ctx)
		return
	}
	if err != nil {
		apiErrorDiag(&resp.Diagnostics, "Error reading Vaultic rotation config", err)
		return
	}
	state.fill(ctx, c, &resp.Diagnostics)
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

func (r *secretRotationResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan, state secretRotationResourceModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	previous := mapOfStrings(ctx, state.Credentials, &resp.Diagnostics)
	body := plan.body(ctx, previous, &resp.Diagnostics)
	if resp.Diagnostics.HasError() {
		return
	}
	ws, project, env, folder, key := plan.path()
	c, err := r.client.PutRotationConfig(ws, project, env, folder, key, body)
	if err != nil {
		apiErrorDiag(&resp.Diagnostics, "Error updating Vaultic rotation config", err)
		return
	}
	plan.fill(ctx, c, &resp.Diagnostics)
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *secretRotationResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state secretRotationResourceModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	ws, project, env, folder, key := state.path()
	if err := r.client.DeleteRotationConfig(ws, project, env, folder, key); err != nil && !IsNotFound(err) {
		apiErrorDiag(&resp.Diagnostics, "Error deleting Vaultic rotation config", err)
	}
}

// ImportState accepts "<workspace>/<project>/<environment>[/<folder>]/<key>". Credentials can't be
// imported (the server never returns them): set them in configuration and apply once after importing.
func (r *secretRotationResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	id, folder := req.ID, ""
	if parts := strings.Split(req.ID, "/"); len(parts) > 4 {
		folder = "/" + strings.Join(parts[3:len(parts)-1], "/")
		id = strings.Join(append(parts[:3:3], parts[len(parts)-1]), "/")
	}
	parts := splitImportID(id, 4, "<workspace>/<project>/<environment>[/<folder>]/<key>", &resp.Diagnostics)
	if parts == nil {
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("workspace"), parts[0])...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("project"), parts[1])...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("environment"), parts[2])...)
	if folder != "" {
		resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("path"), folder)...)
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("key"), parts[3])...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), req.ID)...)
}

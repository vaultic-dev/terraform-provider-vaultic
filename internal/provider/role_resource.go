package provider

import (
	"context"
	"sort"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework-validators/setvalidator"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringdefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

var (
	_ resource.Resource                = &roleResource{}
	_ resource.ResourceWithConfigure   = &roleResource{}
	_ resource.ResourceWithImportState = &roleResource{}
)

func NewRoleResource() resource.Resource {
	return &roleResource{}
}

type roleResource struct {
	client *Client
}

type roleResourceModel struct {
	ID          types.String `tfsdk:"id"`
	Workspace   types.String `tfsdk:"workspace"`
	Name        types.String `tfsdk:"name"`
	Description types.String `tfsdk:"description"`
	Scope       types.String `tfsdk:"scope"`
	Permissions types.Set    `tfsdk:"permissions"`
	Effective   types.Set    `tfsdk:"effective_permissions"`
}

func (r *roleResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_role"
}

func (r *roleResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		Description: "A custom role: a named set of permissions (see the Vaultic docs, \"Custom roles\"). `project` roles " +
			"are given on access grants and hold secret and environment permissions only; `workspace` roles are given to " +
			"developer and read-only members. Creating a role needs the Team plan.\n\n" +
			"**Authority.** A configuration token may create, edit and delete roles, but never one holding an " +
			"owner-only permission (`members.manage`, `billing.manage`, `workspace.delete`, `sso.manage`), and " +
			"it can't assign roles to people — that stays a human action. A role still assigned can't be deleted.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				Computed:      true,
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"workspace": schema.StringAttribute{
				Required:      true,
				Description:   "Workspace slug.",
				PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplace()},
			},
			"name": schema.StringAttribute{
				Required:    true,
				Description: "Unique within the workspace. Built-in role names are reserved.",
				Validators:  []validator.String{stringvalidator.LengthBetween(1, 64)},
			},
			"description": schema.StringAttribute{
				Optional:   true,
				Validators: []validator.String{stringvalidator.LengthAtMost(500)},
			},
			"scope": schema.StringAttribute{
				Optional:      true,
				Computed:      true,
				Default:       stringdefault.StaticString("project"),
				Description:   "`project` (default) or `workspace`. Changing it replaces the role.",
				Validators:    []validator.String{stringvalidator.OneOf("project", "workspace")},
				PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplace()},
			},
			"permissions": schema.SetAttribute{
				Required:    true,
				ElementType: types.StringType,
				Description: "Permission ids, e.g. `secrets.read_metadata`. List them with `vaultic workspace roles permissions`.",
				Validators:  []validator.Set{setvalidator.SizeAtLeast(1)},
			},
			"effective_permissions": schema.SetAttribute{
				Computed:    true,
				ElementType: types.StringType,
				Description: "`permissions` plus the dependencies the server adds (e.g. `secrets.reveal` adds `secrets.read_metadata`).",
			},
		},
	}
}

func (r *roleResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	r.client = configureClient(req, &resp.Diagnostics)
}

func setOf(ctx context.Context, v []string, diags *diag.Diagnostics) types.Set {
	if v == nil {
		v = []string{}
	}
	s, d := types.SetValueFrom(ctx, types.StringType, v)
	diags.Append(d...)
	return s
}

func stringsOfSet(ctx context.Context, s types.Set, diags *diag.Diagnostics) []string {
	out := []string{}
	if s.IsNull() || s.IsUnknown() {
		return out
	}
	diags.Append(s.ElementsAs(ctx, &out, false)...)
	sort.Strings(out)
	return out
}

// fill copies the server's view into the model. The server echoes the configured permissions
// with dependencies added, so `permissions` keeps the configured set when every configured
// permission is present (no perpetual diff) and `effective_permissions` reports the full set.
func (m *roleResourceModel) fill(ctx context.Context, role *CustomRole, diags *diag.Diagnostics) {
	m.ID = types.StringValue(role.ID)
	m.Name = types.StringValue(role.Name)
	m.Description = stringOrNull(role.Description)
	m.Scope = types.StringValue(role.Scope)
	m.Effective = setOf(ctx, role.Permissions, diags)

	have := map[string]bool{}
	for _, p := range role.Permissions {
		have[p] = true
	}
	configured := stringsOfSet(ctx, m.Permissions, diags)
	keep := len(configured) > 0
	for _, p := range configured {
		if !have[p] {
			keep = false
			break
		}
	}
	if !keep {
		m.Permissions = setOf(ctx, role.Permissions, diags)
	}
}

func (r *roleResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan roleResourceModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	body := map[string]any{
		"name":        plan.Name.ValueString(),
		"scope":       plan.Scope.ValueString(),
		"permissions": stringsOfSet(ctx, plan.Permissions, &resp.Diagnostics),
	}
	if !plan.Description.IsNull() {
		body["description"] = plan.Description.ValueString()
	}
	if resp.Diagnostics.HasError() {
		return
	}
	role, err := r.client.CreateCustomRole(plan.Workspace.ValueString(), body)
	if err != nil {
		apiErrorDiag(&resp.Diagnostics, "Error creating Vaultic role", err)
		return
	}
	plan.fill(ctx, role, &resp.Diagnostics)
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *roleResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state roleResourceModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	role, err := r.client.GetCustomRole(state.Workspace.ValueString(), state.ID.ValueString())
	if IsNotFound(err) {
		resp.State.RemoveResource(ctx)
		return
	}
	if err != nil {
		apiErrorDiag(&resp.Diagnostics, "Error reading Vaultic role", err)
		return
	}
	state.fill(ctx, role, &resp.Diagnostics)
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

func (r *roleResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan, state roleResourceModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	body := map[string]any{
		"name":        plan.Name.ValueString(),
		"permissions": stringsOfSet(ctx, plan.Permissions, &resp.Diagnostics),
	}
	if plan.Description.IsNull() {
		body["description"] = nil
	} else {
		body["description"] = plan.Description.ValueString()
	}
	if resp.Diagnostics.HasError() {
		return
	}
	role, err := r.client.UpdateCustomRole(plan.Workspace.ValueString(), state.ID.ValueString(), body)
	if err != nil {
		apiErrorDiag(&resp.Diagnostics, "Error updating Vaultic role", err)
		return
	}
	plan.ID = state.ID
	plan.fill(ctx, role, &resp.Diagnostics)
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *roleResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state roleResourceModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	err := r.client.DeleteCustomRole(state.Workspace.ValueString(), state.ID.ValueString())
	if err != nil && !IsNotFound(err) {
		apiErrorDiag(&resp.Diagnostics, "Error deleting Vaultic role", err)
	}
}

// ImportState accepts "<workspace>/<role id or name>".
func (r *roleResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	parts := splitImportID(req.ID, 2, "<workspace>/<role id or name>", &resp.Diagnostics)
	if parts == nil {
		return
	}
	id := parts[1]
	if r.client != nil {
		roles, err := r.client.ListCustomRoles(parts[0])
		if err != nil {
			apiErrorDiag(&resp.Diagnostics, "Error importing Vaultic role", err)
			return
		}
		for _, role := range roles {
			if role.ID == parts[1] || strings.EqualFold(role.Name, parts[1]) {
				id = role.ID
				break
			}
		}
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("workspace"), parts[0])...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), id)...)
}

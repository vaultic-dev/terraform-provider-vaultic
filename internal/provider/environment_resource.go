package provider

import (
	"context"

	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

var (
	_ resource.Resource                = &environmentResource{}
	_ resource.ResourceWithConfigure   = &environmentResource{}
	_ resource.ResourceWithImportState = &environmentResource{}
)

func NewEnvironmentResource() resource.Resource {
	return &environmentResource{}
}

type environmentResource struct {
	client *Client
}

type environmentResourceModel struct {
	ID        types.String `tfsdk:"id"`
	Workspace types.String `tfsdk:"workspace"`
	Project   types.String `tfsdk:"project"`
	Slug      types.String `tfsdk:"slug"`
	Name      types.String `tfsdk:"name"`
	CreatedAt types.String `tfsdk:"created_at"`
}

func (r *environmentResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_environment"
}

func (r *environmentResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		Description: "A base environment (a board column) in a Vaultic project. Sandbox forks aren't managed here. " +
			"Destroying an environment soft-deletes it and its secrets (recoverable from trash until purged), and the API " +
			"only lets a human workspace admin do it. A soft-deleted slug can't be reused until the trash is purged.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				Computed:      true,
				Description:   "Vaultic's internal environment ID.",
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"workspace": schema.StringAttribute{
				Required:      true,
				Description:   "Workspace slug.",
				PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplace()},
			},
			"project": schema.StringAttribute{
				Required:      true,
				Description:   "Project slug.",
				PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplace()},
			},
			"slug": schema.StringAttribute{
				Required:    true,
				Description: "Environment slug (e.g. \"production\"). Renamed in place — secrets are kept.",
			},
			"name": schema.StringAttribute{
				Optional:      true,
				Computed:      true,
				Description:   "Display name. Defaults to the slug. Updated in place.",
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"created_at": schema.StringAttribute{
				Computed:      true,
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
		},
	}
}

func (r *environmentResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	r.client = configureClient(req, &resp.Diagnostics)
}

func (m *environmentResourceModel) fill(e *Environment) {
	m.ID = types.StringValue(e.ID)
	m.Slug = types.StringValue(e.Slug)
	m.Name = types.StringValue(e.Name)
	m.CreatedAt = types.StringValue(e.CreatedAt)
}

func (r *environmentResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan environmentResourceModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	name := ""
	if !plan.Name.IsUnknown() && !plan.Name.IsNull() {
		name = plan.Name.ValueString()
	}
	e, err := r.client.CreateEnvironment(plan.Workspace.ValueString(), plan.Project.ValueString(), plan.Slug.ValueString(), name)
	if err != nil {
		apiErrorDiag(&resp.Diagnostics, "Error creating Vaultic environment", err)
		return
	}
	plan.fill(e)
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

// Read lists the project's environments and matches on the stable ID, so a rename made outside
// Terraform shows up as drift on `slug` instead of the environment looking deleted. Right after
// an import there's no ID yet, so it matches on the slug instead.
func (r *environmentResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state environmentResourceModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	envs, err := r.client.ListEnvironments(state.Workspace.ValueString(), state.Project.ValueString())
	if IsNotFound(err) {
		resp.State.RemoveResource(ctx)
		return
	}
	if err != nil {
		apiErrorDiag(&resp.Diagnostics, "Error reading Vaultic environment", err)
		return
	}
	var found *Environment
	for i := range envs {
		if (!state.ID.IsNull() && envs[i].ID == state.ID.ValueString()) ||
			(state.ID.IsNull() && envs[i].Slug == state.Slug.ValueString()) {
			found = &envs[i]
			break
		}
	}
	if found == nil {
		resp.State.RemoveResource(ctx)
		return
	}
	state.fill(found)
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

func (r *environmentResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan, state environmentResourceModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	name := ""
	if !plan.Name.IsUnknown() && !plan.Name.IsNull() && plan.Name.ValueString() != state.Name.ValueString() {
		name = plan.Name.ValueString()
	}
	newSlug := plan.Slug.ValueString()
	if newSlug == state.Slug.ValueString() && name == "" {
		// nothing the API stores changed (e.g. `name` removed from config, which keeps the
		// current name) — just carry state forward.
		plan.ID, plan.Name, plan.CreatedAt = state.ID, state.Name, state.CreatedAt
		resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
		return
	}
	e, err := r.client.UpdateEnvironment(plan.Workspace.ValueString(), plan.Project.ValueString(), state.Slug.ValueString(), newSlug, name)
	if err != nil {
		apiErrorDiag(&resp.Diagnostics, "Error updating Vaultic environment", err)
		return
	}
	plan.fill(e)
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *environmentResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state environmentResourceModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	err := r.client.DeleteEnvironment(state.Workspace.ValueString(), state.Project.ValueString(), state.Slug.ValueString())
	if err != nil && !IsNotFound(err) {
		apiErrorDiag(&resp.Diagnostics, "Error deleting Vaultic environment", err)
	}
}

// ImportState accepts "<workspace>/<project>/<environment-slug>".
func (r *environmentResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	parts := splitImportID(req.ID, 3, "<workspace>/<project>/<environment>", &resp.Diagnostics)
	if parts == nil {
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("workspace"), parts[0])...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("project"), parts[1])...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("slug"), parts[2])...)
}

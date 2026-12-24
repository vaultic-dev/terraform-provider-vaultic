package provider

import (
	"context"
	"errors"
	"net/http"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

var (
	_ resource.Resource                = &folderResource{}
	_ resource.ResourceWithConfigure   = &folderResource{}
	_ resource.ResourceWithImportState = &folderResource{}
)

func NewFolderResource() resource.Resource {
	return &folderResource{}
}

type folderResource struct {
	client *Client
}

type folderResourceModel struct {
	ID          types.String `tfsdk:"id"`
	Workspace   types.String `tfsdk:"workspace"`
	Project     types.String `tfsdk:"project"`
	Environment types.String `tfsdk:"environment"`
	Path        types.String `tfsdk:"path"`
	Description types.String `tfsdk:"description"`
}

func (r *folderResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_folder"
}

func (r *folderResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		Description: "A folder inside an environment. Missing parent folders are created with it, but not managed: " +
			"declare them too if they should be. Needs a token with write access to the folder's secrets; configuration " +
			"access alone is not enough. Destroying a folder also removes its subfolders and moves every secret in them " +
			"to the trash.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				Computed:    true,
				Description: "`<workspace>/<project>/<environment>/<folder>`.",
			},
			"workspace": schema.StringAttribute{
				Required:      true,
				Description:   "Workspace slug.",
				PlanModifiers: requiresReplaceString,
			},
			"project": schema.StringAttribute{
				Required:      true,
				Description:   "Project slug.",
				PlanModifiers: requiresReplaceString,
			},
			"environment": schema.StringAttribute{
				Required:      true,
				Description:   "Environment slug.",
				PlanModifiers: requiresReplaceString,
			},
			"path": schema.StringAttribute{
				Required:    true,
				Description: "Folder path, e.g. `/services/billing`. Changing it moves the folder with everything in it.",
				Validators:  []validator.String{folderPathValidator()},
			},
			"description": schema.StringAttribute{
				Optional:    true,
				Description: "Up to 500 characters.",
				Validators:  []validator.String{stringvalidator.LengthBetween(1, 500)},
			},
		},
	}
}

func (r *folderResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	r.client = configureClient(req, &resp.Diagnostics)
}

func (m *folderResourceModel) env() (string, string, string) {
	return m.Workspace.ValueString(), m.Project.ValueString(), m.Environment.ValueString()
}

func (m *folderResourceModel) fill(f *Folder) {
	ws, project, env := m.env()
	m.ID = types.StringValue(ws + "/" + project + "/" + env + f.Path)
	m.Path = types.StringValue(f.Path)
	m.Description = stringOrNull(f.Description)
}

// folderErrorDiag replaces apiErrorDiag's 403 hint, which is about configuration access.
func folderErrorDiag(diags *diag.Diagnostics, summary string, err error) {
	detail := err.Error()
	var apiErr *APIError
	if errors.As(err, &apiErr) && apiErr.StatusCode == http.StatusForbidden {
		detail += "\n\nManaging a folder needs a token with write access to the secrets in it. Configuration access " +
			"(`configAccess`) alone does not reach secrets or their folders."
	}
	diags.AddError(summary, detail)
}

func (r *folderResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan folderResourceModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	body := map[string]any{"path": plan.Path.ValueString()}
	if !plan.Description.IsNull() {
		body["description"] = plan.Description.ValueString()
	}
	ws, project, env := plan.env()
	f, err := r.client.CreateFolder(ws, project, env, body)
	if err != nil {
		folderErrorDiag(&resp.Diagnostics, "Error creating Vaultic folder", err)
		return
	}
	plan.fill(f)
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *folderResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state folderResourceModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	ws, project, env := state.env()
	f, err := r.client.GetFolder(ws, project, env, state.Path.ValueString())
	if err != nil && !IsNotFound(err) {
		folderErrorDiag(&resp.Diagnostics, "Error reading Vaultic folder", err)
		return
	}
	if f == nil {
		resp.State.RemoveResource(ctx)
		return
	}
	state.fill(f)
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

func (r *folderResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan, state folderResourceModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	body := map[string]any{"path": state.Path.ValueString(), "description": nil}
	if !plan.Description.IsNull() {
		body["description"] = plan.Description.ValueString()
	}
	if !plan.Path.Equal(state.Path) {
		body["newPath"] = plan.Path.ValueString()
	}
	ws, project, env := plan.env()
	f, err := r.client.UpdateFolder(ws, project, env, body)
	if err != nil {
		folderErrorDiag(&resp.Diagnostics, "Error updating Vaultic folder", err)
		return
	}
	plan.fill(f)
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *folderResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state folderResourceModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	ws, project, env := state.env()
	if err := r.client.DeleteFolder(ws, project, env, state.Path.ValueString()); err != nil && !IsNotFound(err) {
		folderErrorDiag(&resp.Diagnostics, "Error deleting Vaultic folder", err)
	}
}

// ImportState accepts "<workspace>/<project>/<environment>/<folder>", the folder without its
// leading slash: "acme/api/production/services/billing".
func (r *folderResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	const format = "<workspace>/<project>/<environment>/<folder>"
	parts := strings.SplitN(req.ID, "/", 4)
	if len(parts) != 4 {
		splitImportID(req.ID, 4, format, &resp.Diagnostics)
		return
	}
	for i, name := range []string{"workspace", "project", "environment"} {
		resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root(name), parts[i])...)
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("path"), "/"+parts[3])...)
}

package provider

import (
	"context"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/booldefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringdefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

var (
	_ resource.Resource                = &workloadProviderResource{}
	_ resource.ResourceWithConfigure   = &workloadProviderResource{}
	_ resource.ResourceWithImportState = &workloadProviderResource{}
)

var workloadProviderKinds = []string{"github_actions", "kubernetes", "gitlab_ci", "generic_oidc"}

func NewWorkloadProviderResource() resource.Resource {
	return &workloadProviderResource{}
}

type workloadProviderResource struct {
	client *Client
}

type workloadProviderResourceModel struct {
	ID         types.String `tfsdk:"id"`
	Workspace  types.String `tfsdk:"workspace"`
	Name       types.String `tfsdk:"name"`
	Kind       types.String `tfsdk:"kind"`
	IssuerURL  types.String `tfsdk:"issuer_url"`
	Audience   types.String `tfsdk:"audience"`
	JwksURI    types.String `tfsdk:"jwks_uri"`
	JwksJSON   types.String `tfsdk:"jwks_json"`
	Disabled   types.Bool   `tfsdk:"disabled"`
	Slug       types.String `tfsdk:"slug"`
	JwksPinned types.Bool   `tfsdk:"jwks_pinned"`
	CreatedAt  types.String `tfsdk:"created_at"`
}

func (r *workloadProviderResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_workload_provider"
}

func (r *workloadProviderResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		Description: "A workload identity provider: an OIDC issuer (GitHub Actions, a Kubernetes cluster, GitLab CI, or any " +
			"OIDC issuer) whose tokens workloads exchange for short-lived Vaultic tokens at `POST /auth/workload`, " +
			"subject to the provider's `vaultic_workload_rule`s. Destroying it deletes all of its rules.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				Computed:      true,
				Description:   "Vaultic's internal provider ID — what `vaultic_workload_rule.provider_id` takes.",
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"workspace": schema.StringAttribute{
				Required:      true,
				Description:   "Workspace slug.",
				PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplace()},
			},
			"name": schema.StringAttribute{
				Required: true,
				Description: "Name, unique within the workspace. Updated in place; the generated `slug` keeps the name " +
					"it was created with.",
				Validators: []validator.String{stringvalidator.LengthBetween(1, 64)},
			},
			"kind": schema.StringAttribute{
				Required:      true,
				Description:   "One of `github_actions`, `kubernetes`, `gitlab_ci`, `generic_oidc`. Changing it replaces the provider.",
				Validators:    []validator.String{stringvalidator.OneOf(workloadProviderKinds...)},
				PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplace()},
			},
			"issuer_url": schema.StringAttribute{
				Optional: true,
				Computed: true,
				Description: "OIDC issuer URL; must equal the token's `iss` exactly. Defaults to the preset for " +
					"`github_actions` (https://token.actions.githubusercontent.com) and `gitlab_ci` (https://gitlab.com); " +
					"required for `kubernetes` and `generic_oidc`. Changing it clears any fetched or pinned JWKS on the " +
					"server, so a pinned `jwks_json` is re-sent with it.",
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"audience": schema.StringAttribute{
				Optional:    true,
				Computed:    true,
				Default:     stringdefault.StaticString("vaultic"),
				Description: "Required `aud` of exchanged tokens. Defaults to \"vaultic\".",
				Validators:  []validator.String{stringvalidator.LengthBetween(1, 255)},
			},
			"jwks_uri": schema.StringAttribute{
				Optional:    true,
				Description: "Explicit JWKS endpoint. Omit to discover it from the issuer's `/.well-known/openid-configuration`.",
			},
			"jwks_json": schema.StringAttribute{
				Optional: true,
				Description: "Inline JWKS document (e.g. `kubectl get --raw /openid/v1/jwks`) for issuers this server can't " +
					"reach. Pins the keys: they are never auto-refreshed, so rotating the issuer's signing keys means " +
					"updating this. The API never returns the document, so drift is detected only when the pin is " +
					"removed outside Terraform (see `jwks_pinned`), not when the keys are changed.",
			},
			"disabled": schema.BoolAttribute{
				Optional:    true,
				Computed:    true,
				Default:     booldefault.StaticBool(false),
				Description: "A disabled provider refuses every exchange. Already-minted tokens expire on their own.",
			},
			"slug": schema.StringAttribute{
				Computed: true,
				Description: "Globally-unique identifier generated as `<workspace>-<name>` (suffixed on collision) — what " +
					"workloads pass as `provider` to `POST /auth/workload` / the Kubernetes operator.",
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"jwks_pinned": schema.BoolAttribute{
				Computed:    true,
				Description: "True when the JWKS was supplied inline (`jwks_json`) rather than fetched.",
			},
			"created_at": schema.StringAttribute{
				Computed:      true,
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
		},
	}
}

func (r *workloadProviderResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	r.client = configureClient(req, &resp.Diagnostics)
}

// fill copies the server's view into the model. jwks_json is write-only on the API: it's kept
// from config/state, except that a provider the server no longer reports as pinned can't still
// hold the configured document, so it's cleared to surface the drift.
func (m *workloadProviderResourceModel) fill(p *WorkloadProvider) {
	m.ID = types.StringValue(p.ID)
	m.Name = types.StringValue(p.Name)
	m.Kind = types.StringValue(strings.ToLower(p.Kind))
	m.IssuerURL = types.StringValue(p.IssuerURL)
	m.Audience = types.StringValue(p.Audience)
	m.JwksURI = stringOrNull(p.JwksURI)
	m.Disabled = types.BoolValue(p.DisabledAt != nil)
	m.Slug = types.StringValue(p.Slug)
	m.JwksPinned = types.BoolValue(p.JwksPinned)
	m.CreatedAt = types.StringValue(p.CreatedAt)
	if !p.JwksPinned {
		m.JwksJSON = types.StringNull()
	}
}

func (r *workloadProviderResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan workloadProviderResourceModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	body := map[string]any{
		"name":     plan.Name.ValueString(),
		"kind":     plan.Kind.ValueString(),
		"audience": plan.Audience.ValueString(),
	}
	if !plan.IssuerURL.IsUnknown() && !plan.IssuerURL.IsNull() {
		body["issuerUrl"] = plan.IssuerURL.ValueString()
	}
	if !plan.JwksURI.IsNull() {
		body["jwksUri"] = plan.JwksURI.ValueString()
	}
	if !plan.JwksJSON.IsNull() {
		body["jwksJson"] = plan.JwksJSON.ValueString()
	}
	workspace := plan.Workspace.ValueString()
	p, err := r.client.CreateWorkloadProvider(workspace, body)
	if err != nil {
		apiErrorDiag(&resp.Diagnostics, "Error creating Vaultic workload identity provider", err)
		return
	}
	// The create endpoint has no `disabled` field; disabling is an update.
	if plan.Disabled.ValueBool() {
		p, err = r.client.UpdateWorkloadProvider(workspace, p.ID, map[string]any{"disabled": true})
		if err != nil {
			apiErrorDiag(&resp.Diagnostics, "Error disabling Vaultic workload identity provider", err)
			return
		}
	}
	plan.fill(p)
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *workloadProviderResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state workloadProviderResourceModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	p, err := r.client.GetWorkloadProvider(state.Workspace.ValueString(), state.ID.ValueString())
	if IsNotFound(err) {
		resp.State.RemoveResource(ctx)
		return
	}
	if err != nil {
		apiErrorDiag(&resp.Diagnostics, "Error reading Vaultic workload identity provider", err)
		return
	}
	state.fill(p)
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

func (r *workloadProviderResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan, state workloadProviderResourceModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}

	body := map[string]any{}
	if plan.Name.ValueString() != state.Name.ValueString() {
		body["name"] = plan.Name.ValueString()
	}
	issuerChanged := !plan.IssuerURL.IsUnknown() && !plan.IssuerURL.IsNull() && plan.IssuerURL.ValueString() != state.IssuerURL.ValueString()
	if issuerChanged {
		body["issuerUrl"] = plan.IssuerURL.ValueString()
	}
	if plan.Audience.ValueString() != state.Audience.ValueString() {
		body["audience"] = plan.Audience.ValueString()
	}
	jwksURIChanged := !plan.JwksURI.Equal(state.JwksURI)
	if jwksURIChanged {
		if plan.JwksURI.IsNull() {
			body["jwksUri"] = nil
		} else {
			body["jwksUri"] = plan.JwksURI.ValueString()
		}
	}
	// The server drops the cached/pinned JWKS whenever the issuer or JWKS URI changes without a
	// jwksJson in the same request, so a configured document is re-sent alongside those changes.
	if !plan.JwksJSON.Equal(state.JwksJSON) || ((issuerChanged || jwksURIChanged) && !plan.JwksJSON.IsNull()) {
		if plan.JwksJSON.IsNull() {
			body["jwksJson"] = nil
		} else {
			body["jwksJson"] = plan.JwksJSON.ValueString()
		}
	}
	if plan.Disabled.ValueBool() != state.Disabled.ValueBool() {
		body["disabled"] = plan.Disabled.ValueBool()
	}

	p, err := r.client.UpdateWorkloadProvider(plan.Workspace.ValueString(), state.ID.ValueString(), body)
	if err != nil {
		apiErrorDiag(&resp.Diagnostics, "Error updating Vaultic workload identity provider", err)
		return
	}
	plan.fill(p)
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *workloadProviderResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state workloadProviderResourceModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	err := r.client.DeleteWorkloadProvider(state.Workspace.ValueString(), state.ID.ValueString())
	if err != nil && !IsNotFound(err) {
		apiErrorDiag(&resp.Diagnostics, "Error deleting Vaultic workload identity provider", err)
	}
}

// ImportState accepts "<workspace>/<provider id or slug>". A pinned JWKS can't be read back,
// so after importing a pinned provider, set `jwks_json` in config (the next apply re-pins it).
func (r *workloadProviderResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	parts := splitImportID(req.ID, 2, "<workspace>/<provider-id-or-slug>", &resp.Diagnostics)
	if parts == nil {
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("workspace"), parts[0])...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), parts[1])...)
}

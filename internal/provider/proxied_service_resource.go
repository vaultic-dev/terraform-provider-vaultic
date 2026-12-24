package provider

import (
	"context"

	"github.com/hashicorp/terraform-plugin-framework-validators/listvalidator"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/booldefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/boolplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/int64default"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/int64planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/listdefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

var (
	_ resource.Resource              = &proxiedServiceResource{}
	_ resource.ResourceWithConfigure = &proxiedServiceResource{}
)

func NewProxiedServiceResource() resource.Resource {
	return &proxiedServiceResource{}
}

type proxiedServiceResource struct {
	client *Client
}

type proxiedServiceResourceModel struct {
	ID               types.String `tfsdk:"id"`
	Workspace        types.String `tfsdk:"workspace"`
	Name             types.String `tfsdk:"name"`
	Project          types.String `tfsdk:"project"`
	Environment      types.String `tfsdk:"environment"`
	SecretKey        types.String `tfsdk:"secret_key"`
	AllowedHosts     types.List   `tfsdk:"allowed_hosts"`
	AllowedMethods   types.List   `tfsdk:"allowed_methods"`
	AllowedPaths     types.List   `tfsdk:"allowed_paths"`
	InjectionType    types.String `tfsdk:"injection_type"`
	HeaderName       types.String `tfsdk:"header_name"`
	HeaderTemplate   types.String `tfsdk:"header_template"`
	UsernameKey      types.String `tfsdk:"username_key"`
	QueryParam       types.String `tfsdk:"query_param"`
	TokenURL         types.String `tfsdk:"token_url"`
	ClientIDKey      types.String `tfsdk:"client_id_key"`
	OAuthScope       types.String `tfsdk:"oauth_scope"`
	DynHeaderName    types.String `tfsdk:"dynamic_header_name"`
	DynHeaderTmpl    types.String `tfsdk:"dynamic_header_template"`
	DynBasicUser     types.String `tfsdk:"dynamic_basic_username_field"`
	DynBasicPass     types.String `tfsdk:"dynamic_basic_password_field"`
	DynTTLSeconds    types.Int64  `tfsdk:"dynamic_ttl_seconds"`
	ScrubResponse    types.Bool   `tfsdk:"scrub_response"`
	MaxResponseBytes types.Int64  `tfsdk:"max_response_bytes"`
	ViaGateway       types.Bool   `tfsdk:"via_gateway"`
	Disabled         types.Bool   `tfsdk:"disabled"`
	CreatedAt        types.String `tfsdk:"created_at"`
}

func (r *proxiedServiceResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_proxied_service"
}

func emptyStringList() types.List {
	return types.ListValueMust(types.StringType, []attr.Value{})
}

func (r *proxiedServiceResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	replace := []planmodifier.String{stringplanmodifier.RequiresReplace()}
	resp.Schema = schema.Schema{
		Description: "A service AI agents may call *through* Vaultic without ever seeing its credential: Vaultic injects " +
			"the named secret into the outbound request and redacts it from the response. Configuration only — the secret " +
			"value never appears in state. A new service is inert until an admin grants it to an agent.\n\n" +
			"**Authority.** A configuration token may create and delete services and tune `allowed_methods`, " +
			"`allowed_paths`, `scrub_response`, `max_response_bytes` and `disabled`. Everything that decides where or " +
			"with what the credential is sent can only be changed by a workspace admin: `allowed_hosts` updates in place " +
			"but needs admin credentials, while the secret, injection and gateway settings force replacement — and " +
			"replacing a service removes its agent grants.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				Computed:      true,
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"workspace": schema.StringAttribute{Required: true, Description: "Workspace slug.", PlanModifiers: replace},
			"name": schema.StringAttribute{
				Required:      true,
				Description:   "What agents call the service: lowercase letters, digits and hyphens.",
				Validators:    []validator.String{stringvalidator.LengthBetween(1, 63)},
				PlanModifiers: replace,
			},
			"project":     schema.StringAttribute{Required: true, Description: "Project slug holding the secret.", PlanModifiers: replace},
			"environment": schema.StringAttribute{Required: true, Description: "Environment slug the secret is resolved in.", PlanModifiers: replace},
			"secret_key": schema.StringAttribute{
				Required:      true,
				Description:   "Key of an existing secret holding the credential.",
				PlanModifiers: replace,
			},
			"allowed_hosts": schema.ListAttribute{
				Required:    true,
				ElementType: types.StringType,
				Description: "Exact hosts or `*.example.com`. https only.",
				Validators:  []validator.List{listvalidator.SizeAtLeast(1)},
			},
			"allowed_methods": schema.ListAttribute{
				Optional:    true,
				Computed:    true,
				ElementType: types.StringType,
				Default:     listdefault.StaticValue(emptyStringList()),
				Description: "Allowed HTTP methods (`GET`, `POST`, `PUT`, `PATCH`, `DELETE`, `HEAD`). Empty = all.",
			},
			"allowed_paths": schema.ListAttribute{
				Optional:    true,
				Computed:    true,
				ElementType: types.StringType,
				Default:     listdefault.StaticValue(emptyStringList()),
				Description: "Path globs (`*` within a segment, `**` across segments). Empty = all.",
			},
			"injection_type": schema.StringAttribute{
				Required:      true,
				Description:   "`header`, `basic`, `query`, `oauth2` or `dynamic`.",
				Validators:    []validator.String{stringvalidator.OneOf("header", "basic", "query", "oauth2", "dynamic")},
				PlanModifiers: replace,
			},
			"header_name": schema.StringAttribute{
				Optional:      true,
				Description:   "For `header`: header to set, e.g. `Authorization`.",
				PlanModifiers: replace,
			},
			"header_template": schema.StringAttribute{
				Optional:      true,
				Description:   "For `header`: value template containing `{{value}}`, e.g. `Bearer {{value}}`.",
				PlanModifiers: replace,
			},
			"username_key": schema.StringAttribute{
				Optional:      true,
				Description:   "For `basic`: secret key holding the username. Omit to use the secret as the username with an empty password.",
				PlanModifiers: replace,
			},
			"query_param": schema.StringAttribute{
				Optional:      true,
				Description:   "For `query`: parameter name to set.",
				PlanModifiers: replace,
			},
			"token_url": schema.StringAttribute{
				Optional:      true,
				Description:   "For `oauth2` (client credentials): https token endpoint; its host must be in `allowed_hosts`. `secret_key` is then the client secret.",
				PlanModifiers: replace,
			},
			"client_id_key": schema.StringAttribute{
				Optional:      true,
				Description:   "For `oauth2`: secret key holding the OAuth client id.",
				PlanModifiers: replace,
			},
			"oauth_scope": schema.StringAttribute{
				Optional:      true,
				Description:   "For `oauth2`: scope to request.",
				PlanModifiers: replace,
			},
			"dynamic_header_name": schema.StringAttribute{
				Optional:      true,
				Description:   "For `dynamic`: header to set from the lease, e.g. `Authorization`. `secret_key` is then the name of a dynamic secret.",
				PlanModifiers: replace,
			},
			"dynamic_header_template": schema.StringAttribute{
				Optional:      true,
				Description:   "For `dynamic`: header value with `{{field}}` placeholders filled from the lease, e.g. `Bearer {{token}}`.",
				PlanModifiers: replace,
			},
			"dynamic_basic_username_field": schema.StringAttribute{
				Optional:      true,
				Description:   "For `dynamic`: lease field used as the HTTP Basic username (set together with `dynamic_basic_password_field`).",
				PlanModifiers: replace,
			},
			"dynamic_basic_password_field": schema.StringAttribute{
				Optional:      true,
				Description:   "For `dynamic`: lease field used as the HTTP Basic password.",
				PlanModifiers: replace,
			},
			"dynamic_ttl_seconds": schema.Int64Attribute{
				Optional:      true,
				Description:   "For `dynamic`: requested lease lifetime in seconds (60–3600; default 900).",
				PlanModifiers: []planmodifier.Int64{int64planmodifier.RequiresReplace()},
			},
			"scrub_response": schema.BoolAttribute{
				Optional:    true,
				Computed:    true,
				Default:     booldefault.StaticBool(true),
				Description: "Redact the credential (and common encodings of it) from responses.",
			},
			"max_response_bytes": schema.Int64Attribute{
				Optional:    true,
				Computed:    true,
				Default:     int64default.StaticInt64(1048576),
				Description: "Response size cap in bytes (max 5242880).",
			},
			"via_gateway": schema.BoolAttribute{
				Optional:      true,
				Computed:      true,
				Default:       booldefault.StaticBool(false),
				Description:   "Call from the environment's Gateway (private-network targets). Calls fail if none is assigned. Changing it replaces the service.",
				PlanModifiers: []planmodifier.Bool{boolplanmodifier.RequiresReplace()},
			},
			"disabled": schema.BoolAttribute{
				Optional:    true,
				Computed:    true,
				Default:     booldefault.StaticBool(false),
				Description: "A disabled service refuses every call.",
			},
			"created_at": schema.StringAttribute{
				Computed:      true,
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
		},
	}
}

func (r *proxiedServiceResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	r.client = configureClient(req, &resp.Diagnostics)
}

func stringsOf(ctx context.Context, l types.List, diags *diag.Diagnostics) []string {
	out := []string{}
	if l.IsNull() || l.IsUnknown() {
		return out
	}
	diags.Append(l.ElementsAs(ctx, &out, false)...)
	return out
}

func listOf(ctx context.Context, v []string, diags *diag.Diagnostics) types.List {
	if v == nil {
		v = []string{}
	}
	l, d := types.ListValueFrom(ctx, types.StringType, v)
	diags.Append(d...)
	return l
}

func optString(s string) types.String {
	if s == "" {
		return types.StringNull()
	}
	return types.StringValue(s)
}

// fill copies the server's view into the model. project/environment are slugs the API reports
// only as ids, so they stay as configured (both force replacement anyway).
func (m *proxiedServiceResourceModel) fill(ctx context.Context, s *ProxiedService, diags *diag.Diagnostics) {
	m.ID = types.StringValue(s.ID)
	m.Name = types.StringValue(s.Name)
	m.SecretKey = types.StringValue(s.SecretKey)
	m.AllowedHosts = listOf(ctx, s.AllowedHosts, diags)
	m.AllowedMethods = listOf(ctx, s.AllowedMethods, diags)
	m.AllowedPaths = listOf(ctx, s.AllowedPaths, diags)
	m.InjectionType = types.StringValue(s.Injection.Type)
	m.HeaderName = optString(s.Injection.Name)
	m.HeaderTemplate = optString(s.Injection.Template)
	m.UsernameKey = optString(s.Injection.UsernameKey)
	m.QueryParam = optString(s.Injection.Param)
	m.TokenURL = optString(s.Injection.TokenURL)
	m.ClientIDKey = optString(s.Injection.ClientIDKey)
	m.OAuthScope = optString(s.Injection.Scope)
	m.DynHeaderName = types.StringNull()
	m.DynHeaderTmpl = types.StringNull()
	if len(s.Injection.Headers) > 0 {
		m.DynHeaderName = optString(s.Injection.Headers[0].Name)
		m.DynHeaderTmpl = optString(s.Injection.Headers[0].Template)
	}
	m.DynBasicUser = types.StringNull()
	m.DynBasicPass = types.StringNull()
	if s.Injection.Basic != nil {
		m.DynBasicUser = optString(s.Injection.Basic.UsernameField)
		m.DynBasicPass = optString(s.Injection.Basic.PasswordField)
	}
	m.DynTTLSeconds = types.Int64Null()
	if s.Injection.TTLSeconds > 0 {
		m.DynTTLSeconds = types.Int64Value(s.Injection.TTLSeconds)
	}
	m.ScrubResponse = types.BoolValue(s.ScrubResponse)
	m.MaxResponseBytes = types.Int64Value(s.MaxResponseBytes)
	m.ViaGateway = types.BoolValue(s.ViaGateway)
	m.Disabled = types.BoolValue(s.DisabledAt != nil)
	m.CreatedAt = types.StringValue(s.CreatedAt)
}

func (m *proxiedServiceResourceModel) injection() map[string]any {
	switch m.InjectionType.ValueString() {
	case "header":
		return map[string]any{"type": "header", "name": m.HeaderName.ValueString(), "template": m.HeaderTemplate.ValueString()}
	case "basic":
		inj := map[string]any{"type": "basic"}
		if !m.UsernameKey.IsNull() && m.UsernameKey.ValueString() != "" {
			inj["usernameKey"] = m.UsernameKey.ValueString()
		}
		return inj
	case "oauth2":
		inj := map[string]any{"type": "oauth2", "tokenUrl": m.TokenURL.ValueString(), "clientIdKey": m.ClientIDKey.ValueString()}
		if !m.OAuthScope.IsNull() && m.OAuthScope.ValueString() != "" {
			inj["scope"] = m.OAuthScope.ValueString()
		}
		return inj
	case "dynamic":
		inj := map[string]any{"type": "dynamic"}
		if !m.DynHeaderName.IsNull() && m.DynHeaderName.ValueString() != "" {
			inj["headers"] = []map[string]any{{"name": m.DynHeaderName.ValueString(), "template": m.DynHeaderTmpl.ValueString()}}
		}
		if !m.DynBasicUser.IsNull() && m.DynBasicUser.ValueString() != "" {
			inj["basic"] = map[string]any{"usernameField": m.DynBasicUser.ValueString(), "passwordField": m.DynBasicPass.ValueString()}
		}
		if !m.DynTTLSeconds.IsNull() {
			inj["ttlSeconds"] = m.DynTTLSeconds.ValueInt64()
		}
		return inj
	default:
		return map[string]any{"type": "query", "param": m.QueryParam.ValueString()}
	}
}

func (r *proxiedServiceResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan proxiedServiceResourceModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	body := map[string]any{
		"name":             plan.Name.ValueString(),
		"projectSlug":      plan.Project.ValueString(),
		"environmentSlug":  plan.Environment.ValueString(),
		"secretKey":        plan.SecretKey.ValueString(),
		"allowedHosts":     stringsOf(ctx, plan.AllowedHosts, &resp.Diagnostics),
		"allowedMethods":   stringsOf(ctx, plan.AllowedMethods, &resp.Diagnostics),
		"allowedPaths":     stringsOf(ctx, plan.AllowedPaths, &resp.Diagnostics),
		"injection":        plan.injection(),
		"scrubResponse":    plan.ScrubResponse.ValueBool(),
		"maxResponseBytes": plan.MaxResponseBytes.ValueInt64(),
		"viaGateway":       plan.ViaGateway.ValueBool(),
	}
	if resp.Diagnostics.HasError() {
		return
	}
	workspace := plan.Workspace.ValueString()
	s, err := r.client.CreateProxiedService(workspace, body)
	if err != nil {
		apiErrorDiag(&resp.Diagnostics, "Error creating Vaultic proxied service", err)
		return
	}
	// The create endpoint has no `disabled` field; disabling is an update.
	if plan.Disabled.ValueBool() {
		s, err = r.client.UpdateProxiedService(workspace, s.Name, map[string]any{"disabled": true})
		if err != nil {
			apiErrorDiag(&resp.Diagnostics, "Error disabling Vaultic proxied service", err)
			return
		}
	}
	plan.fill(ctx, s, &resp.Diagnostics)
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *proxiedServiceResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state proxiedServiceResourceModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	s, err := r.client.GetProxiedService(state.Workspace.ValueString(), state.Name.ValueString())
	if IsNotFound(err) {
		resp.State.RemoveResource(ctx)
		return
	}
	if err != nil {
		apiErrorDiag(&resp.Diagnostics, "Error reading Vaultic proxied service", err)
		return
	}
	state.fill(ctx, s, &resp.Diagnostics)
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

func (r *proxiedServiceResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan, state proxiedServiceResourceModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}

	// Only changed fields are sent. allowed_hosts is the one in-place attribute a configuration
	// token may not change, so it is sent only when it actually changed (needs an admin's credentials).
	body := map[string]any{}
	if !plan.AllowedMethods.Equal(state.AllowedMethods) {
		body["allowedMethods"] = stringsOf(ctx, plan.AllowedMethods, &resp.Diagnostics)
	}
	if !plan.AllowedPaths.Equal(state.AllowedPaths) {
		body["allowedPaths"] = stringsOf(ctx, plan.AllowedPaths, &resp.Diagnostics)
	}
	if !plan.AllowedHosts.Equal(state.AllowedHosts) {
		body["allowedHosts"] = stringsOf(ctx, plan.AllowedHosts, &resp.Diagnostics)
	}
	if plan.ScrubResponse.ValueBool() != state.ScrubResponse.ValueBool() {
		body["scrubResponse"] = plan.ScrubResponse.ValueBool()
	}
	if plan.MaxResponseBytes.ValueInt64() != state.MaxResponseBytes.ValueInt64() {
		body["maxResponseBytes"] = plan.MaxResponseBytes.ValueInt64()
	}
	if plan.Disabled.ValueBool() != state.Disabled.ValueBool() {
		body["disabled"] = plan.Disabled.ValueBool()
	}
	if resp.Diagnostics.HasError() {
		return
	}

	s, err := r.client.UpdateProxiedService(plan.Workspace.ValueString(), state.Name.ValueString(), body)
	if err != nil {
		apiErrorDiag(&resp.Diagnostics, "Error updating Vaultic proxied service", err)
		return
	}
	plan.fill(ctx, s, &resp.Diagnostics)
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *proxiedServiceResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state proxiedServiceResourceModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	err := r.client.DeleteProxiedService(state.Workspace.ValueString(), state.Name.ValueString())
	if err != nil && !IsNotFound(err) {
		apiErrorDiag(&resp.Diagnostics, "Error deleting Vaultic proxied service", err)
	}
}

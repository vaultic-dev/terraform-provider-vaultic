package provider

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework-validators/int64validator"
	"github.com/hashicorp/terraform-plugin-framework-validators/listvalidator"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/booldefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/boolplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/int64default"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/int64planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/listplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/setplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringdefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

var (
	_ resource.Resource                   = &workloadRuleResource{}
	_ resource.ResourceWithConfigure      = &workloadRuleResource{}
	_ resource.ResourceWithImportState    = &workloadRuleResource{}
	_ resource.ResourceWithValidateConfig = &workloadRuleResource{}
)

func NewWorkloadRuleResource() resource.Resource {
	return &workloadRuleResource{}
}

type workloadRuleResource struct {
	client *Client
}

type workloadRuleResourceModel struct {
	ID                 types.String `tfsdk:"id"`
	Workspace          types.String `tfsdk:"workspace"`
	ProviderID         types.String `tfsdk:"provider_id"`
	Name               types.String `tfsdk:"name"`
	Claims             types.List   `tfsdk:"claims"`
	Project            types.String `tfsdk:"project"`
	Environment        types.String `tfsdk:"environment"`
	FolderPath         types.String `tfsdk:"folder_path"`
	Access             types.String `tfsdk:"access"`
	SecretsAccess      types.Bool   `tfsdk:"secrets_access"`
	CertificatesAccess types.Bool   `tfsdk:"certificates_access"`
	ConfigAccess       types.Bool   `tfsdk:"config_access"`
	KMSScopes          types.Set    `tfsdk:"kms_scopes"`
	TTLSeconds         types.Int64  `tfsdk:"ttl_seconds"`
	CreatedAt          types.String `tfsdk:"created_at"`
}

type claimModel struct {
	Claim  types.String `tfsdk:"claim"`
	Op     types.String `tfsdk:"op"`
	Value  types.String `tfsdk:"value"`
	Values types.List   `tfsdk:"values"`
}

var claimAttrTypes = map[string]attr.Type{
	"claim":  types.StringType,
	"op":     types.StringType,
	"value":  types.StringType,
	"values": types.ListType{ElemType: types.StringType},
}

func (r *workloadRuleResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_workload_rule"
}

var requiresReplaceString = []planmodifier.String{stringplanmodifier.RequiresReplace()}

func (r *workloadRuleResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		Description: "A trust rule on a `vaultic_workload_provider`: which verified tokens (every claim predicate must " +
			"match) may exchange for a Vaultic token, and what that token can reach.\n\n" +
			"**Ordering.** A provider's rules are evaluated oldest-first and the first match wins. The API has no " +
			"update or reorder, so every change replaces the rule, which moves it to the end of the order. Prefer " +
			"rules whose claims can't both match the same token; where they can, see the README's \"Rule ordering\".",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				Computed:      true,
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"workspace": schema.StringAttribute{
				Required:      true,
				Description:   "Workspace slug.",
				PlanModifiers: requiresReplaceString,
			},
			"provider_id": schema.StringAttribute{
				Required:      true,
				Description:   "The provider's `id` (`vaultic_workload_provider.<name>.id`).",
				PlanModifiers: requiresReplaceString,
			},
			"name": schema.StringAttribute{
				Required:      true,
				Description:   "Name, unique within the provider. Shows up in the audit log as `workload:<provider>:<name>`.",
				Validators:    []validator.String{stringvalidator.LengthBetween(1, 64)},
				PlanModifiers: requiresReplaceString,
			},
			"claims": schema.ListNestedAttribute{
				Required: true,
				Description: "Claim predicates; every one must match. `op` is `eq` (exact), `glob` (`*` matches any run of " +
					"characters except `/`, anchored at both ends) or `in` (one of `values`). A claim that is absent or " +
					"not a string never matches. 1–16 predicates.",
				Validators:    []validator.List{listvalidator.SizeBetween(1, 16)},
				PlanModifiers: []planmodifier.List{listplanmodifier.RequiresReplace()},
				NestedObject: schema.NestedAttributeObject{
					Attributes: map[string]schema.Attribute{
						"claim": schema.StringAttribute{
							Required:    true,
							Description: "JWT claim name, e.g. `repository`, `ref`, `sub`.",
							Validators:  []validator.String{stringvalidator.LengthAtLeast(1)},
						},
						"op": schema.StringAttribute{
							Required:   true,
							Validators: []validator.String{stringvalidator.OneOf("eq", "glob", "in")},
						},
						"value": schema.StringAttribute{
							Optional:    true,
							Description: "Value for `eq` / `glob`.",
						},
						"values": schema.ListAttribute{
							Optional:    true,
							ElementType: types.StringType,
							Description: "Values for `in`.",
						},
					},
				},
			},
			"project": schema.StringAttribute{
				Optional:      true,
				Description:   "Project slug to scope minted tokens to. Omit for workspace-wide.",
				PlanModifiers: requiresReplaceString,
			},
			"environment": schema.StringAttribute{
				Optional:      true,
				Description:   "Environment slug within `project` to scope minted tokens to.",
				PlanModifiers: requiresReplaceString,
			},
			"folder_path": schema.StringAttribute{
				Optional:      true,
				Description:   "Folder within `environment` to scope minted tokens to, e.g. `/services/billing`; folders below it are included. Omit for the whole environment. Needs the Team plan.",
				Validators:    []validator.String{folderPathValidator()},
				PlanModifiers: requiresReplaceString,
			},
			"access": schema.StringAttribute{
				Optional:      true,
				Computed:      true,
				Default:       stringdefault.StaticString("read"),
				Description:   "`read` or `write`. Defaults to `read`.",
				Validators:    []validator.String{stringvalidator.OneOf("read", "write")},
				PlanModifiers: requiresReplaceString,
			},
			"secrets_access": schema.BoolAttribute{
				Optional:      true,
				Computed:      true,
				Default:       booldefault.StaticBool(true),
				Description:   "Minted tokens can reach Secrets Management. Defaults to true.",
				PlanModifiers: []planmodifier.Bool{boolplanmodifier.RequiresReplace()},
			},
			"certificates_access": schema.BoolAttribute{
				Optional:      true,
				Computed:      true,
				Default:       booldefault.StaticBool(false),
				Description:   "Minted tokens can reach Certificate Manager. Defaults to false.",
				PlanModifiers: []planmodifier.Bool{boolplanmodifier.RequiresReplace()},
			},
			"config_access": schema.BoolAttribute{
				Optional: true,
				Computed: true,
				Default:  booldefault.StaticBool(false),
				Description: "Minted tokens can manage Vaultic configuration (what this provider's resources do). " +
					"Workspace-wide only. Only a human workspace admin can create such a rule, and a configuration-scoped " +
					"token can't delete it or change its provider — so this is normally the one rule you create by hand " +
					"(or import) to bootstrap a pipeline. Defaults to false.",
				PlanModifiers: []planmodifier.Bool{boolplanmodifier.RequiresReplace()},
			},
			"kms_scopes": schema.SetAttribute{
				Optional:    true,
				ElementType: types.StringType,
				Description: "KMS keys minted tokens may use, as `key:operation`, with `*` for any key or operation. " +
					"Operations: `encrypt`, `decrypt`, `rewrap`, `data-key`, `sign`, `verify`. Needs a person's session " +
					"with the `kms.manage` permission; a configuration token can't create such a rule or change its provider.",
				PlanModifiers: []planmodifier.Set{setplanmodifier.RequiresReplace()},
			},
			"ttl_seconds": schema.Int64Attribute{
				Optional:      true,
				Computed:      true,
				Default:       int64default.StaticInt64(900),
				Description:   "Lifetime of minted tokens, 60–3600 seconds. Defaults to 900.",
				Validators:    []validator.Int64{int64validator.Between(60, 3600)},
				PlanModifiers: []planmodifier.Int64{int64planmodifier.RequiresReplace()},
			},
			"created_at": schema.StringAttribute{
				Computed:      true,
				Description:   "Creation time — rules are evaluated in this order.",
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
		},
	}
}

func (r *workloadRuleResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	r.client = configureClient(req, &resp.Diagnostics)
}

func (r *workloadRuleResource) ValidateConfig(ctx context.Context, req resource.ValidateConfigRequest, resp *resource.ValidateConfigResponse) {
	var cfg workloadRuleResourceModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &cfg)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if !cfg.Environment.IsNull() && !cfg.Environment.IsUnknown() && cfg.Project.IsNull() {
		resp.Diagnostics.AddAttributeError(path.Root("environment"), "environment requires project", "Set `project` when setting `environment`.")
	}
	if !cfg.FolderPath.IsNull() && !cfg.FolderPath.IsUnknown() && cfg.Environment.IsNull() {
		resp.Diagnostics.AddAttributeError(path.Root("folder_path"), "folder_path requires environment", "Set `environment` when setting `folder_path`.")
	}
	if cfg.ConfigAccess.ValueBool() && (!cfg.Project.IsNull() || !cfg.Environment.IsNull()) {
		resp.Diagnostics.AddAttributeError(path.Root("config_access"), "config_access is workspace-wide",
			"A rule with `config_access = true` can't be scoped to a project or environment.")
	}
	if !cfg.SecretsAccess.IsUnknown() && !cfg.CertificatesAccess.IsUnknown() && !cfg.ConfigAccess.IsUnknown() &&
		!cfg.SecretsAccess.IsNull() && !cfg.SecretsAccess.ValueBool() &&
		!cfg.CertificatesAccess.ValueBool() && !cfg.ConfigAccess.ValueBool() && (cfg.KMSScopes.IsNull() || !cfg.KMSScopes.IsUnknown() && len(cfg.KMSScopes.Elements()) == 0) {
		resp.Diagnostics.AddAttributeError(path.Root("secrets_access"), "Rule grants nothing",
			"Enable at least one of `secrets_access`, `certificates_access`, `config_access` or `kms_scopes`.")
	}

	if cfg.Claims.IsNull() || cfg.Claims.IsUnknown() {
		return
	}
	var claims []claimModel
	resp.Diagnostics.Append(cfg.Claims.ElementsAs(ctx, &claims, false)...)
	for i, c := range claims {
		if c.Op.IsUnknown() || c.Value.IsUnknown() || c.Values.IsUnknown() {
			continue
		}
		p := path.Root("claims").AtListIndex(i)
		switch c.Op.ValueString() {
		case "eq", "glob":
			if c.Value.IsNull() || c.Value.ValueString() == "" || !c.Values.IsNull() {
				resp.Diagnostics.AddAttributeError(p, "Invalid claim predicate", fmt.Sprintf("op %q takes a non-empty `value` and no `values`.", c.Op.ValueString()))
			}
		case "in":
			if c.Values.IsNull() || len(c.Values.Elements()) == 0 || !c.Value.IsNull() {
				resp.Diagnostics.AddAttributeError(p, "Invalid claim predicate", "op \"in\" takes a non-empty `values` list and no `value`.")
			}
		}
	}
}

// claimsToAPI converts the Terraform list into the API's predicate shape.
func claimsToAPI(ctx context.Context, list types.List, diags *diag.Diagnostics) []map[string]any {
	var claims []claimModel
	diags.Append(list.ElementsAs(ctx, &claims, false)...)
	out := make([]map[string]any, 0, len(claims))
	for _, c := range claims {
		pred := map[string]any{"claim": c.Claim.ValueString(), "op": c.Op.ValueString()}
		if c.Op.ValueString() == "in" {
			var values []string
			diags.Append(c.Values.ElementsAs(ctx, &values, false)...)
			pred["value"] = values
		} else {
			pred["value"] = c.Value.ValueString()
		}
		out = append(out, pred)
	}
	return out
}

// claimsFromAPI converts the API's predicates back into the Terraform list.
func claimsFromAPI(preds []ClaimPredicate, diags *diag.Diagnostics) types.List {
	objType := types.ObjectType{AttrTypes: claimAttrTypes}
	elems := make([]attr.Value, 0, len(preds))
	for _, p := range preds {
		value := types.StringNull()
		values := types.ListNull(types.StringType)
		if p.Op == "in" {
			var vs []string
			if err := json.Unmarshal(p.Value, &vs); err != nil {
				diags.AddError("Unexpected claim predicate from Vaultic", err.Error())
				continue
			}
			lv, d := types.ListValueFrom(context.Background(), types.StringType, vs)
			diags.Append(d...)
			values = lv
		} else {
			var v string
			if err := json.Unmarshal(p.Value, &v); err != nil {
				diags.AddError("Unexpected claim predicate from Vaultic", err.Error())
				continue
			}
			value = types.StringValue(v)
		}
		obj, d := types.ObjectValue(claimAttrTypes, map[string]attr.Value{
			"claim":  types.StringValue(p.Claim),
			"op":     types.StringValue(p.Op),
			"value":  value,
			"values": values,
		})
		diags.Append(d...)
		elems = append(elems, obj)
	}
	list, d := types.ListValue(objType, elems)
	diags.Append(d...)
	return list
}

// fill copies the server's view of a rule into the model. The API reports the scope as IDs, so
// they're resolved back to slugs (two extra list calls, only for scoped rules).
func (r *workloadRuleResource) fill(m *workloadRuleResourceModel, rule *WorkloadRule, diags *diag.Diagnostics) {
	m.ID = types.StringValue(rule.ID)
	m.ProviderID = types.StringValue(rule.ProviderID)
	m.Name = types.StringValue(rule.Name)
	m.Claims = claimsFromAPI(rule.Claims, diags)
	m.Access = types.StringValue(strings.ToLower(rule.Access))
	m.SecretsAccess = types.BoolValue(rule.SecretsAccess)
	m.CertificatesAccess = types.BoolValue(rule.CertificatesAccess)
	m.ConfigAccess = types.BoolValue(rule.ConfigAccess)
	if len(rule.KMSScopes) > 0 || !m.KMSScopes.IsNull() {
		scopes, d := types.SetValueFrom(context.Background(), types.StringType, rule.KMSScopes)
		diags.Append(d...)
		m.KMSScopes = scopes
	}
	m.TTLSeconds = types.Int64Value(rule.TTLSeconds)
	m.CreatedAt = types.StringValue(rule.CreatedAt)
	m.FolderPath = stringOrNull(rule.FolderPath)

	m.Project = types.StringNull()
	m.Environment = types.StringNull()
	if rule.ProjectID == nil {
		return
	}
	workspace := m.Workspace.ValueString()
	projects, err := r.client.ListProjects(workspace)
	if err != nil {
		apiErrorDiag(diags, "Error resolving the trust rule's project", err)
		return
	}
	for _, p := range projects {
		if p.ID != *rule.ProjectID {
			continue
		}
		m.Project = types.StringValue(p.Slug)
		if rule.EnvironmentID == nil {
			return
		}
		envs, err := r.client.ListEnvironments(workspace, p.Slug)
		if err != nil {
			apiErrorDiag(diags, "Error resolving the trust rule's environment", err)
			return
		}
		for _, e := range envs {
			if e.ID == *rule.EnvironmentID {
				m.Environment = types.StringValue(e.Slug)
				return
			}
		}
		return
	}
}

func (r *workloadRuleResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan workloadRuleResourceModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	body := map[string]any{
		"name":               plan.Name.ValueString(),
		"claims":             claimsToAPI(ctx, plan.Claims, &resp.Diagnostics),
		"access":             plan.Access.ValueString(),
		"secretsAccess":      plan.SecretsAccess.ValueBool(),
		"certificatesAccess": plan.CertificatesAccess.ValueBool(),
		"ttlSeconds":         plan.TTLSeconds.ValueInt64(),
	}
	// Only sent when set, so the provider keeps working against servers that predate the
	// configuration scope for every rule that doesn't use it.
	if plan.ConfigAccess.ValueBool() {
		body["configAccess"] = true
	}
	if !plan.KMSScopes.IsNull() {
		var scopes []string
		resp.Diagnostics.Append(plan.KMSScopes.ElementsAs(ctx, &scopes, false)...)
		body["kmsScopes"] = scopes
	}
	if !plan.Project.IsNull() {
		body["projectSlug"] = plan.Project.ValueString()
	}
	if !plan.Environment.IsNull() {
		body["environmentSlug"] = plan.Environment.ValueString()
	}
	if !plan.FolderPath.IsNull() {
		body["folderPath"] = plan.FolderPath.ValueString()
	}
	if resp.Diagnostics.HasError() {
		return
	}
	rule, err := r.client.CreateWorkloadRule(plan.Workspace.ValueString(), plan.ProviderID.ValueString(), body)
	if err != nil {
		apiErrorDiag(&resp.Diagnostics, "Error creating Vaultic workload trust rule", err)
		return
	}
	// Keep the configured scope/claims verbatim (they round-trip unchanged); only server-assigned
	// fields come from the response, which avoids two lookups on every create.
	plan.ID = types.StringValue(rule.ID)
	plan.CreatedAt = types.StringValue(rule.CreatedAt)
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *workloadRuleResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state workloadRuleResourceModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	workspace := state.Workspace.ValueString()
	rules, err := r.client.ListWorkloadRules(workspace, state.ProviderID.ValueString())
	if IsNotFound(err) {
		resp.State.RemoveResource(ctx)
		return
	}
	if err != nil {
		apiErrorDiag(&resp.Diagnostics, "Error reading Vaultic workload trust rules", err)
		return
	}
	var found *WorkloadRule
	for i := range rules {
		if rules[i].ID == state.ID.ValueString() {
			found = &rules[i]
			break
		}
	}
	if found == nil {
		resp.State.RemoveResource(ctx)
		return
	}
	r.fill(&state, found, &resp.Diagnostics)
	if resp.Diagnostics.HasError() {
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

// Update is never called with a real change: every attribute requires replacement.
func (r *workloadRuleResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan workloadRuleResourceModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *workloadRuleResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state workloadRuleResourceModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	err := r.client.DeleteWorkloadRule(state.Workspace.ValueString(), state.ProviderID.ValueString(), state.ID.ValueString())
	if err != nil && !IsNotFound(err) {
		apiErrorDiag(&resp.Diagnostics, "Error deleting Vaultic workload trust rule", err)
	}
}

// ImportState accepts "<workspace>/<provider id or slug>/<rule id or name>".
func (r *workloadRuleResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	parts := splitImportID(req.ID, 3, "<workspace>/<provider-id-or-slug>/<rule-id-or-name>", &resp.Diagnostics)
	if parts == nil || r.client == nil {
		return
	}
	workspace := parts[0]
	provider, err := r.client.GetWorkloadProvider(workspace, parts[1])
	if err != nil {
		apiErrorDiag(&resp.Diagnostics, "Error importing Vaultic workload trust rule", err)
		return
	}
	rules, err := r.client.ListWorkloadRules(workspace, provider.ID)
	if err != nil {
		apiErrorDiag(&resp.Diagnostics, "Error importing Vaultic workload trust rule", err)
		return
	}
	var ruleID string
	for _, rule := range rules {
		if rule.ID == parts[2] {
			ruleID = rule.ID
			break
		}
	}
	if ruleID == "" {
		for _, rule := range rules {
			if rule.Name == parts[2] {
				ruleID = rule.ID
				break
			}
		}
	}
	if ruleID == "" {
		resp.Diagnostics.AddError("Trust rule not found", fmt.Sprintf("No rule with id or name %q on provider %q.", parts[2], parts[1]))
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("workspace"), workspace)...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("provider_id"), provider.ID)...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), ruleID)...)
}

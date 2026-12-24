package provider

import (
	"context"
	"fmt"
	"strconv"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/diag"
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
	_ resource.Resource                = &auditStreamResource{}
	_ resource.ResourceWithConfigure   = &auditStreamResource{}
	_ resource.ResourceWithImportState = &auditStreamResource{}
)

// Config keys the API takes as numbers; every other config value is a string.
var auditStreamNumericConfig = map[string]bool{"port": true}

func NewAuditStreamResource() resource.Resource {
	return &auditStreamResource{}
}

type auditStreamResource struct {
	client *Client
}

type auditStreamResourceModel struct {
	ID               types.String `tfsdk:"id"`
	Workspace        types.String `tfsdk:"workspace"`
	Name             types.String `tfsdk:"name"`
	Kind             types.String `tfsdk:"kind"`
	Config           types.Map    `tfsdk:"config"`
	Credentials      types.Map    `tfsdk:"credentials"`
	FilterActions    types.Set    `tfsdk:"filter_actions"`
	FilterSources    types.Set    `tfsdk:"filter_sources"`
	FilterProjectIDs types.Set    `tfsdk:"filter_project_ids"`
	IP               types.String `tfsdk:"ip"`
	ActorEmail       types.Bool   `tfsdk:"actor_email"`
	WorkloadClaims   types.Bool   `tfsdk:"workload_claims"`
	StartFrom        types.String `tfsdk:"start_from"`
	Paused           types.Bool   `tfsdk:"paused"`
	Status           types.String `tfsdk:"status"`
	ExternalID       types.String `tfsdk:"external_id"`
	SigningSecret    types.String `tfsdk:"signing_secret"`
}

func (r *auditStreamResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_audit_stream"
}

func (r *auditStreamResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		Description: "An audit log stream: continuously sends the workspace's audit log to a SIEM or storage " +
			"(Splunk HEC, Datadog, Amazon S3, syslog over TLS, Microsoft Sentinel, Sumo Logic or an HTTPS endpoint). " +
			"Needs the Team plan. Workspace owners manage streams in the app; a configuration token may manage them " +
			"here, and every new stream notifies the workspace owners.\n\n" +
			"`credentials` are write-only: the server never returns them, so Terraform can't detect a change made " +
			"outside it. Change the value in configuration to rotate them.",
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
				Required:   true,
				Validators: []validator.String{stringvalidator.LengthBetween(1, 80)},
			},
			"kind": schema.StringAttribute{
				Required:      true,
				Description:   "`https`, `splunk-hec`, `datadog`, `s3`, `syslog`, `azure-sentinel` or `sumo-logic`. Changing it replaces the stream.",
				Validators:    []validator.String{stringvalidator.OneOf("https", "splunk-hec", "datadog", "s3", "syslog", "azure-sentinel", "sumo-logic")},
				PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplace()},
			},
			"config": schema.MapAttribute{
				Required:    true,
				ElementType: types.StringType,
				Description: "Kind-specific settings, e.g. `{ url = \"https://splunk.example.com:8088\", index = \"security\" }` " +
					"for `splunk-hec`, or `{ bucket = \"…\", region = \"eu-west-1\", auth = \"role\", roleArn = \"…\" }` for `s3`. " +
					"Keys follow the API (camelCase). Defaults the server fills in are not echoed back.",
			},
			"credentials": schema.MapAttribute{
				Optional:    true,
				Sensitive:   true,
				ElementType: types.StringType,
				Description: "Kind-specific secrets, e.g. `{ token = var.hec_token }` (splunk-hec), `{ apiKey = … }` (datadog), " +
					"`{ accessKeyId = …, secretAccessKey = … }` (s3 with keys), `{ clientSecret = … }` (azure-sentinel), " +
					"`{ url = … }` (sumo-logic), `{ bearerToken = …, hmacSecret = … }` (https, both optional). Write-only.",
			},
			"filter_actions": schema.SetAttribute{
				Optional:    true,
				ElementType: types.StringType,
				Description: "Only these actions; an entry ending in `.` is a prefix (`secret.`). Unset sends everything.",
			},
			"filter_sources": schema.SetAttribute{
				Optional:    true,
				ElementType: types.StringType,
				Description: "Only events from these sources: `ui`, `cli`, `api`, `token`, `mcp`.",
			},
			"filter_project_ids": schema.SetAttribute{
				Optional:    true,
				ElementType: types.StringType,
				Description: "Only events of these project ids.",
			},
			"ip": schema.StringAttribute{
				Optional:    true,
				Computed:    true,
				Default:     stringdefault.StaticString("include"),
				Description: "`include` (default), `hash` (HMAC, same address gives the same value) or `drop`.",
				Validators:  []validator.String{stringvalidator.OneOf("include", "hash", "drop")},
			},
			"actor_email": schema.BoolAttribute{
				Optional:    true,
				Computed:    true,
				Default:     booldefault.StaticBool(true),
				Description: "Include user emails in `actorLabel`. Default true.",
			},
			"workload_claims": schema.BoolAttribute{
				Optional:    true,
				Computed:    true,
				Default:     booldefault.StaticBool(true),
				Description: "Include workload identity claims. Default true.",
			},
			"start_from": schema.StringAttribute{
				Optional:    true,
				Computed:    true,
				Default:     stringdefault.StaticString("now"),
				Description: "Where delivery starts: `now` (default), `earliest` (every retained event) or an RFC 3339 time. Only read at creation.",
			},
			"paused": schema.BoolAttribute{
				Optional:    true,
				Computed:    true,
				Default:     booldefault.StaticBool(false),
				Description: "Stop delivery without deleting the stream. Events are held (within retention) and sent on resume.",
			},
			"status": schema.StringAttribute{
				Computed:    true,
				Description: "`active`, `failing` or `paused`.",
			},
			"external_id": schema.StringAttribute{
				Computed:      true,
				Description:   "For `s3` with `auth = \"role\"`: the external ID to put in the role's trust policy (`sts:ExternalId`).",
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"signing_secret": schema.StringAttribute{
				Computed:      true,
				Sensitive:     true,
				Description:   "For `https` without `credentials.hmacSecret`: the generated signing key (only known after creation).",
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
		},
	}
}

func (r *auditStreamResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	r.client = configureClient(req, &resp.Diagnostics)
}

func mapOfStrings(ctx context.Context, m types.Map, diags *diag.Diagnostics) map[string]string {
	out := map[string]string{}
	if m.IsNull() || m.IsUnknown() {
		return out
	}
	diags.Append(m.ElementsAs(ctx, &out, false)...)
	return out
}

func (m *auditStreamResourceModel) configBody(ctx context.Context, diags *diag.Diagnostics) map[string]any {
	out := map[string]any{}
	for k, v := range mapOfStrings(ctx, m.Config, diags) {
		if auditStreamNumericConfig[k] {
			n, err := strconv.Atoi(v)
			if err != nil {
				diags.AddAttributeError(path.Root("config").AtMapKey(k), "Invalid number", fmt.Sprintf("%q is not a number", v))
				continue
			}
			out[k] = n
			continue
		}
		out[k] = v
	}
	return out
}

func (m *auditStreamResourceModel) filterBody(ctx context.Context, diags *diag.Diagnostics) any {
	f := map[string]any{}
	if v := stringsOfSet(ctx, m.FilterActions, diags); len(v) > 0 {
		f["actions"] = v
	}
	if v := stringsOfSet(ctx, m.FilterSources, diags); len(v) > 0 {
		f["sources"] = v
	}
	if v := stringsOfSet(ctx, m.FilterProjectIDs, diags); len(v) > 0 {
		f["projectIds"] = v
	}
	if len(f) == 0 {
		return nil
	}
	return f
}

func (m *auditStreamResourceModel) privacyBody() map[string]any {
	return map[string]any{
		"ip":             m.IP.ValueString(),
		"actorEmail":     m.ActorEmail.ValueBool(),
		"workloadClaims": m.WorkloadClaims.ValueBool(),
	}
}

func optionalSet(ctx context.Context, v []string, diags *diag.Diagnostics) types.Set {
	if len(v) == 0 {
		return types.SetNull(types.StringType)
	}
	return setOf(ctx, v, diags)
}

// fill copies the server's view into the model. Credentials and start_from are kept from the
// plan/state (never returned). For config, only keys present in configuration are compared, so
// server-filled defaults don't cause a perpetual diff; a changed value shows as drift.
func (m *auditStreamResourceModel) fill(ctx context.Context, s *AuditStream, diags *diag.Diagnostics) {
	m.ID = types.StringValue(s.ID)
	m.Name = types.StringValue(s.Name)
	m.Kind = types.StringValue(s.Kind)
	m.Status = types.StringValue(s.Status)
	m.Paused = types.BoolValue(s.Status == "paused")
	m.ExternalID = stringOrNull(s.ExternalID)
	if s.SigningSecret != nil {
		m.SigningSecret = types.StringValue(*s.SigningSecret)
	} else if m.SigningSecret.IsUnknown() {
		m.SigningSecret = types.StringNull()
	}
	m.IP = types.StringValue(s.Privacy.IP)
	m.ActorEmail = types.BoolValue(s.Privacy.ActorEmail)
	m.WorkloadClaims = types.BoolValue(s.Privacy.WorkloadClaims)

	configured := mapOfStrings(ctx, m.Config, diags)
	server := map[string]string{}
	for k, v := range s.Config {
		switch val := v.(type) {
		case string:
			server[k] = val
		case float64:
			server[k] = strconv.FormatFloat(val, 'f', -1, 64)
		case bool:
			server[k] = strconv.FormatBool(val)
		}
	}
	out := map[string]string{}
	if len(configured) == 0 {
		out = server // import: take everything the server has
	} else {
		for k := range configured {
			if v, ok := server[k]; ok {
				out[k] = v
			}
		}
	}
	cfg, d := types.MapValueFrom(ctx, types.StringType, out)
	diags.Append(d...)
	m.Config = cfg

	if s.Filter != nil {
		m.FilterActions = optionalSet(ctx, s.Filter.Actions, diags)
		m.FilterSources = optionalSet(ctx, s.Filter.Sources, diags)
		m.FilterProjectIDs = optionalSet(ctx, s.Filter.ProjectIDs, diags)
	} else {
		m.FilterActions = types.SetNull(types.StringType)
		m.FilterSources = types.SetNull(types.StringType)
		m.FilterProjectIDs = types.SetNull(types.StringType)
	}
	if m.StartFrom.IsNull() || m.StartFrom.IsUnknown() {
		m.StartFrom = types.StringValue("now")
	}
}

func (r *auditStreamResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan auditStreamResourceModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	body := map[string]any{
		"name":        plan.Name.ValueString(),
		"kind":        plan.Kind.ValueString(),
		"config":      plan.configBody(ctx, &resp.Diagnostics),
		"credentials": mapOfStrings(ctx, plan.Credentials, &resp.Diagnostics),
		"privacy":     plan.privacyBody(),
		"startFrom":   plan.StartFrom.ValueString(),
	}
	if f := plan.filterBody(ctx, &resp.Diagnostics); f != nil {
		body["filter"] = f
	}
	if resp.Diagnostics.HasError() {
		return
	}
	s, err := r.client.CreateAuditStream(plan.Workspace.ValueString(), body)
	if err != nil {
		apiErrorDiag(&resp.Diagnostics, "Error creating Vaultic audit stream", err)
		return
	}
	if plan.Paused.ValueBool() {
		if s, err = r.client.UpdateAuditStream(plan.Workspace.ValueString(), s.ID, map[string]any{"paused": true}); err != nil {
			apiErrorDiag(&resp.Diagnostics, "Error pausing Vaultic audit stream", err)
			return
		}
	}
	plan.fill(ctx, s, &resp.Diagnostics)
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *auditStreamResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state auditStreamResourceModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	s, err := r.client.GetAuditStream(state.Workspace.ValueString(), state.ID.ValueString())
	if IsNotFound(err) {
		resp.State.RemoveResource(ctx)
		return
	}
	if err != nil {
		apiErrorDiag(&resp.Diagnostics, "Error reading Vaultic audit stream", err)
		return
	}
	state.fill(ctx, s, &resp.Diagnostics)
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

func (r *auditStreamResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan, state auditStreamResourceModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	body := map[string]any{
		"name":    plan.Name.ValueString(),
		"config":  plan.configBody(ctx, &resp.Diagnostics),
		"filter":  plan.filterBody(ctx, &resp.Diagnostics),
		"privacy": plan.privacyBody(),
	}
	// Only when it changes: resuming resets the retry backoff.
	if !plan.Paused.Equal(state.Paused) {
		body["paused"] = plan.Paused.ValueBool()
	}
	if !plan.Credentials.Equal(state.Credentials) {
		body["credentials"] = mapOfStrings(ctx, plan.Credentials, &resp.Diagnostics)
	}
	if resp.Diagnostics.HasError() {
		return
	}
	s, err := r.client.UpdateAuditStream(plan.Workspace.ValueString(), state.ID.ValueString(), body)
	if err != nil {
		apiErrorDiag(&resp.Diagnostics, "Error updating Vaultic audit stream", err)
		return
	}
	plan.ID = state.ID
	plan.SigningSecret = state.SigningSecret
	plan.fill(ctx, s, &resp.Diagnostics)
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *auditStreamResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state auditStreamResourceModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	err := r.client.DeleteAuditStream(state.Workspace.ValueString(), state.ID.ValueString())
	if err != nil && !IsNotFound(err) {
		apiErrorDiag(&resp.Diagnostics, "Error deleting Vaultic audit stream", err)
	}
}

// ImportState accepts "<workspace>/<stream id or name>". Credentials can't be imported (the
// server never returns them): set them in configuration and apply once after importing.
func (r *auditStreamResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	parts := splitImportID(req.ID, 2, "<workspace>/<stream id or name>", &resp.Diagnostics)
	if parts == nil {
		return
	}
	id := parts[1]
	if r.client != nil {
		streams, err := r.client.ListAuditStreams(parts[0])
		if err != nil {
			apiErrorDiag(&resp.Diagnostics, "Error importing Vaultic audit stream", err)
			return
		}
		for _, s := range streams {
			if s.ID == parts[1] || strings.EqualFold(s.Name, parts[1]) {
				id = s.ID
				break
			}
		}
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("workspace"), parts[0])...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), id)...)
}

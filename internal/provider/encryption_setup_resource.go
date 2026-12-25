package provider

import (
	"context"

	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

var (
	_ resource.Resource                = &encryptionSetupResource{}
	_ resource.ResourceWithConfigure   = &encryptionSetupResource{}
	_ resource.ResourceWithImportState = &encryptionSetupResource{}
)

func NewEncryptionSetupResource() resource.Resource {
	return &encryptionSetupResource{}
}

type encryptionSetupResource struct {
	client *Client
}

type encryptionSetupModel struct {
	Workspace       types.String `tfsdk:"workspace"`
	WorkspaceID     types.String `tfsdk:"workspace_id"`
	AWSPrincipalARN types.String `tfsdk:"aws_principal_arn"`
	ExternalID      types.String `tfsdk:"external_id"`
	Issuer          types.String `tfsdk:"issuer"`
	Subject         types.String `tfsdk:"subject"`
	KMIPClientCert  types.String `tfsdk:"kmip_client_cert"`
	KMIPClientCSR   types.String `tfsdk:"kmip_client_csr"`
}

func (r *encryptionSetupResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_encryption_setup"
}

func (r *encryptionSetupResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	computed := func(description string) schema.StringAttribute {
		return schema.StringAttribute{
			Computed:      true,
			Description:   description,
			PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
		}
	}
	resp.Schema = schema.Schema{
		Description: "What your cloud must trust before a workspace can use your own encryption key. Create the key and " +
			"its access rules from these values, then point `vaultic_encryption_key` at the key. Destroying this only " +
			"removes it from state: the values stay the same for the life of the workspace.\n\n" + ownerOnlyNote,
		Attributes: map[string]schema.Attribute{
			"workspace": schema.StringAttribute{
				Required:      true,
				Description:   "Workspace slug.",
				PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplace()},
			},
			"workspace_id":      computed("The workspace's id, sent as `vaultic:workspaceId` in the AWS encryption context."),
			"aws_principal_arn": computed("AWS: the principal to name in the role's trust policy. Null when the server doesn't offer AWS."),
			"external_id":       computed("AWS: the `sts:ExternalId` the role must require."),
			"issuer":            computed("Google Cloud, Azure, Vault, HTTPS: the OIDC issuer of Vaultic's tokens."),
			"subject":           computed("Google Cloud, Azure, Vault, HTTPS: the token subject of this workspace."),
			"kmip_client_cert":  computed("KMIP: Vaultic's client certificate for this workspace (PEM)."),
			"kmip_client_csr":   computed("KMIP: a signing request for the same key (PEM)."),
		},
	}
}

func (r *encryptionSetupResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	r.client = configureClient(req, &resp.Diagnostics)
}

func (m *encryptionSetupModel) fill(e *WorkspaceEncryption) {
	m.WorkspaceID = types.StringValue(e.Identity.WorkspaceID)
	m.AWSPrincipalARN = stringOrNull(e.Identity.AWSPrincipalARN)
	m.ExternalID = stringOrNull(e.Identity.ExternalID)
	m.Issuer = stringOrNull(e.Identity.Issuer)
	m.Subject = types.StringValue(e.Identity.Subject)
	m.KMIPClientCert = stringOrNull(e.Identity.KMIPClientCert)
	m.KMIPClientCSR = stringOrNull(e.Identity.KMIPClientCSR)
}

func (r *encryptionSetupResource) setup(model *encryptionSetupModel, diags *diag.Diagnostics) {
	e, err := r.client.SetupEncryption(model.Workspace.ValueString())
	if err != nil {
		apiErrorDiag(diags, "Error starting the Vaultic encryption key setup", err)
		return
	}
	model.fill(e)
}

func (r *encryptionSetupResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan encryptionSetupModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if r.setup(&plan, &resp.Diagnostics); resp.Diagnostics.HasError() {
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *encryptionSetupResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state encryptionSetupModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	e, err := r.client.GetEncryption(state.Workspace.ValueString())
	if IsNotFound(err) {
		resp.State.RemoveResource(ctx)
		return
	}
	if err != nil {
		apiErrorDiag(&resp.Diagnostics, "Error reading the Vaultic encryption key setup", err)
		return
	}
	state.fill(e)
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

// Update never runs: the only configurable attribute forces replacement.
func (r *encryptionSetupResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	resp.State.Raw = req.Plan.Raw
}

func (r *encryptionSetupResource) Delete(context.Context, resource.DeleteRequest, *resource.DeleteResponse) {
}

func (r *encryptionSetupResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("workspace"), req.ID)...)
}

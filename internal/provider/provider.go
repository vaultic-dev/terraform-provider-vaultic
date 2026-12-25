package provider

import (
	"context"
	"net/http"
	"os"

	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/provider"
	"github.com/hashicorp/terraform-plugin-framework/provider/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

var (
	_ provider.Provider = &vaulticProvider{}
)

// New returns a factory function, as required by providerserver.Serve.
func New(version string) func() provider.Provider {
	return func() provider.Provider {
		return &vaulticProvider{version: version}
	}
}

type vaulticProvider struct {
	version string
}

type vaulticProviderModel struct {
	Endpoint types.String `tfsdk:"endpoint"`
	Token    types.String `tfsdk:"token"`
}

func (p *vaulticProvider) Metadata(_ context.Context, _ provider.MetadataRequest, resp *provider.MetadataResponse) {
	resp.TypeName = "vaultic"
	resp.Version = p.version
}

func (p *vaulticProvider) Schema(_ context.Context, _ provider.SchemaRequest, resp *provider.SchemaResponse) {
	resp.Schema = schema.Schema{
		Description: "Manage Vaultic configuration (projects, environments, workload identity providers and " +
			"trust rules) and read secrets from a Vaultic server.",
		Attributes: map[string]schema.Attribute{
			"endpoint": schema.StringAttribute{
				Optional:    true,
				Description: "Vaultic server URL. Defaults to the VAULTIC_API_URL env var, or http://localhost:4000.",
			},
			"token": schema.StringAttribute{
				Optional:  true,
				Sensitive: true,
				Description: "Vaultic token. Reading secrets needs a read-scoped service token; managing resources needs a " +
					"token with configuration access (`configAccess`, ideally minted per pipeline run via workload identity " +
					"federation) or a workspace admin's session. Defaults to the VAULTIC_TOKEN env var.",
			},
		},
	}
}

// Configure builds the shared API client once, from provider-block config or environment
// variables, and hands it to every data source and resource via req.ProviderData (see
// configureClient in resource_helpers.go).
func (p *vaulticProvider) Configure(ctx context.Context, req provider.ConfigureRequest, resp *provider.ConfigureResponse) {
	var config vaulticProviderModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &config)...)
	if resp.Diagnostics.HasError() {
		return
	}

	endpoint := os.Getenv("VAULTIC_API_URL")
	if !config.Endpoint.IsNull() && config.Endpoint.ValueString() != "" {
		endpoint = config.Endpoint.ValueString()
	}
	if endpoint == "" {
		endpoint = "http://localhost:4000"
	}

	token := os.Getenv("VAULTIC_TOKEN")
	if !config.Token.IsNull() && config.Token.ValueString() != "" {
		token = config.Token.ValueString()
	}
	if token == "" {
		resp.Diagnostics.AddAttributeError(
			path.Root("token"),
			"Missing Vaultic API token",
			"Set the provider's `token` attribute or the VAULTIC_TOKEN environment variable to a Vaultic token "+
				"(see the provider README's \"Authentication\" section).",
		)
		return
	}

	client := &Client{
		Endpoint:   endpoint,
		Token:      token,
		HTTPClient: &http.Client{},
	}
	resp.DataSourceData = client
	resp.ResourceData = client
}

func (p *vaulticProvider) Resources(_ context.Context) []func() resource.Resource {
	// Configuration only — secret *values* stay read-only (the vaultic_secret data source):
	// Vaultic is their source of truth, and a resource would copy them into state on every apply.
	return []func() resource.Resource{
		NewProjectResource,
		NewEnvironmentResource,
		NewFolderResource,
		NewWorkloadProviderResource,
		NewWorkloadRuleResource,
		NewProxiedServiceResource,
		NewRoleResource,
		NewAuditStreamResource,
		NewSecretRotationResource,
		NewEncryptionSetupResource,
		NewEncryptionKeyResource,
		NewKMSKeyResource,
	}
}

func (p *vaulticProvider) DataSources(_ context.Context) []func() datasource.DataSource {
	return []func() datasource.DataSource{
		NewSecretDataSource,
	}
}

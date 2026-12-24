package provider

import (
	"context"
	"fmt"

	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/datasource/schema"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

var (
	_ datasource.DataSource              = &secretDataSource{}
	_ datasource.DataSourceWithConfigure = &secretDataSource{}
)

func NewSecretDataSource() datasource.DataSource {
	return &secretDataSource{}
}

type secretDataSource struct {
	client *Client
}

type secretDataSourceModel struct {
	Workspace   types.String `tfsdk:"workspace"`
	Project     types.String `tfsdk:"project"`
	Environment types.String `tfsdk:"environment"`
	Path        types.String `tfsdk:"path"`
	Key         types.String `tfsdk:"key"`
	Value       types.String `tfsdk:"value"`
	ID          types.String `tfsdk:"id"`
}

func (d *secretDataSource) Metadata(_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_secret"
}

func (d *secretDataSource) Schema(_ context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	resp.Schema = schema.Schema{
		Description: "Reads a single secret's fully-resolved value from Vaultic — inheritance " +
			"fall-through and `${...}` reference interpolation are resolved server-side, the same " +
			"way `vaultic secrets get --reveal` and `vaultic export` resolve it.",
		Attributes: map[string]schema.Attribute{
			"workspace": schema.StringAttribute{
				Required:    true,
				Description: "Vaultic workspace slug.",
			},
			"project": schema.StringAttribute{
				Required:    true,
				Description: "Vaultic project slug.",
			},
			"environment": schema.StringAttribute{
				Required:    true,
				Description: "Vaultic environment slug (e.g. \"production\").",
			},
			"path": schema.StringAttribute{
				Optional:    true,
				Description: "Folder the secret is in, e.g. \"/db\". Omit for the root folder.",
				Validators:  []validator.String{folderPathValidator()},
			},
			"key": schema.StringAttribute{
				Required:    true,
				Description: "Secret key (UPPER_SNAKE_CASE).",
			},
			"value": schema.StringAttribute{
				Computed:    true,
				Sensitive:   true,
				Description: "The secret's resolved value.",
			},
			"id": schema.StringAttribute{
				Computed:    true,
				Description: "Terraform-internal identifier: \"workspace/project/environment[/folder]/key\".",
			},
		},
	}
}

func (d *secretDataSource) Configure(_ context.Context, req datasource.ConfigureRequest, resp *datasource.ConfigureResponse) {
	if req.ProviderData == nil {
		return
	}
	client, ok := req.ProviderData.(*Client)
	if !ok {
		resp.Diagnostics.AddError(
			"Unexpected Data Source Configure Type",
			fmt.Sprintf("Expected *provider.Client, got: %T. Please report this issue.", req.ProviderData),
		)
		return
	}
	d.client = client
}

func (d *secretDataSource) Read(ctx context.Context, req datasource.ReadRequest, resp *datasource.ReadResponse) {
	var data secretDataSourceModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &data)...)
	if resp.Diagnostics.HasError() {
		return
	}

	workspace := data.Workspace.ValueString()
	project := data.Project.ValueString()
	environment := data.Environment.ValueString()
	key := data.Key.ValueString()

	value, err := d.client.GetSecret(workspace, project, environment, data.Path.ValueString(), key)
	if err != nil {
		resp.Diagnostics.AddError("Error reading Vaultic secret", err.Error())
		return
	}

	data.Value = types.StringValue(value)
	data.ID = types.StringValue(fmt.Sprintf("%s/%s/%s%s/%s", workspace, project, environment, data.Path.ValueString(), key))

	resp.Diagnostics.Append(resp.State.Set(ctx, &data)...)
}

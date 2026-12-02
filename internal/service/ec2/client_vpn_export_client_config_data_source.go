package ec2

import (
	"context"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/ec2"
	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/datasource/schema"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/cloudposse/terraform-provider-awsutils/internal/framework"
)

var _ datasource.DataSourceWithConfigure = (*clientVPNExportClientConfigDataSource)(nil)

// NewClientVPNExportClientConfigDataSource returns the awsutils_ec2_client_vpn_export_client_config data source.
func NewClientVPNExportClientConfigDataSource() datasource.DataSource {
	return &clientVPNExportClientConfigDataSource{}
}

type clientVPNExportClientConfigDataSource struct {
	framework.DataSourceWithConfigure
}

type clientVPNExportClientConfigModel struct {
	framework.ScopeModel

	ClientConfiguration types.String `tfsdk:"client_configuration"`
	ID                  types.String `tfsdk:"id"`
}

func (d *clientVPNExportClientConfigDataSource) Metadata(_ context.Context, _ datasource.MetadataRequest, response *datasource.MetadataResponse) {
	response.TypeName = "awsutils_ec2_client_vpn_export_client_config"
}

func (d *clientVPNExportClientConfigDataSource) Schema(_ context.Context, _ datasource.SchemaRequest, response *datasource.SchemaResponse) {
	response.Schema = schema.Schema{
		Description: "Passthru for configuring and executing `aws ec2 export-client-vpn-client-configuration`",
		Attributes: framework.DataSourceWithScope(map[string]schema.Attribute{
			"client_configuration": schema.StringAttribute{
				Description: "Output from 'export-client-vpn-client-configuration' call",
				Computed:    true,
			},
			"id": schema.StringAttribute{
				Description: "The ID of the VPN endpoint to export the config for.",
				Required:    true,
			},
		}),
	}
}

func (d *clientVPNExportClientConfigDataSource) Read(ctx context.Context, request datasource.ReadRequest, response *datasource.ReadResponse) {
	var data clientVPNExportClientConfigModel
	response.Diagnostics.Append(request.Config.Get(ctx, &data)...)
	if response.Diagnostics.HasError() {
		return
	}

	conn, ok := framework.Client(ctx, d.Meta(), &data.ScopeModel, &response.Diagnostics, d.Meta().EC2Client)
	if !ok {
		return
	}

	output, err := conn.ExportClientVpnClientConfiguration(ctx, &ec2.ExportClientVpnClientConfigurationInput{
		ClientVpnEndpointId: data.ID.ValueStringPointer(),
	})
	if err != nil {
		response.Diagnostics.AddError("Exporting EC2 Client VPN client configuration", err.Error())
		return
	}

	data.ClientConfiguration = types.StringValue(aws.ToString(output.ClientConfiguration))
	response.Diagnostics.Append(response.State.Set(ctx, &data)...)
}

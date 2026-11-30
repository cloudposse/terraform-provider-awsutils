// Package meta implements the data sources that do not call an AWS API.
package meta

import (
	"context"

	"github.com/aws/aws-sdk-go-v2/aws/arn"
	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/datasource/schema"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/cloudposse/terraform-provider-awsutils/internal/framework"
)

var _ datasource.DataSource = (*arnDataSource)(nil)

// NewARNDataSource returns the awsutils_arn data source.
func NewARNDataSource() datasource.DataSource {
	return &arnDataSource{}
}

type arnDataSource struct{}

type arnModel struct {
	Account   types.String `tfsdk:"account"`
	ARN       types.String `tfsdk:"arn"`
	ID        types.String `tfsdk:"id"`
	Partition types.String `tfsdk:"partition"`
	Region    types.String `tfsdk:"region"`
	Resource  types.String `tfsdk:"resource"`
	Service   types.String `tfsdk:"service"`
}

func (d *arnDataSource) Metadata(_ context.Context, _ datasource.MetadataRequest, response *datasource.MetadataResponse) {
	response.TypeName = "awsutils_arn"
}

func (d *arnDataSource) Schema(_ context.Context, _ datasource.SchemaRequest, response *datasource.SchemaResponse) {
	response.Schema = schema.Schema{
		Description: "Parses an Amazon Resource Name (ARN) into its constituent parts.",
		Attributes: map[string]schema.Attribute{
			"account": schema.StringAttribute{
				Description: "The ID of the AWS account that owns the resource, without the hyphens.",
				Computed:    true,
			},
			"arn": schema.StringAttribute{
				Description: "The ARN to parse.",
				Required:    true,
				Validators: []validator.String{
					framework.ValidARN(),
				},
			},
			"id": schema.StringAttribute{
				Description: "The ARN.",
				Optional:    true,
				Computed:    true,
			},
			"partition": schema.StringAttribute{
				Description: "The partition that the resource is in.",
				Computed:    true,
			},
			"region": schema.StringAttribute{
				Description: "The Region the resource resides in. The ARNs of some resources do not have a Region, so this component might be empty.",
				Computed:    true,
			},
			"resource": schema.StringAttribute{
				Description: "The content of this part of the ARN varies by service. It often includes an indicator of the type of resource, followed by a slash or a colon, followed by the resource name itself.",
				Computed:    true,
			},
			"service": schema.StringAttribute{
				Description: "The service namespace that identifies the AWS product.",
				Computed:    true,
			},
		},
	}
}

func (d *arnDataSource) Read(ctx context.Context, request datasource.ReadRequest, response *datasource.ReadResponse) {
	var data arnModel
	response.Diagnostics.Append(request.Config.Get(ctx, &data)...)
	if response.Diagnostics.HasError() {
		return
	}

	v, err := arn.Parse(data.ARN.ValueString())
	if err != nil {
		response.Diagnostics.AddError("Parsing ARN", err.Error())
		return
	}

	data.Account = types.StringValue(v.AccountID)
	data.ID = types.StringValue(v.String())
	data.Partition = types.StringValue(v.Partition)
	data.Region = types.StringValue(v.Region)
	data.Resource = types.StringValue(v.Resource)
	data.Service = types.StringValue(v.Service)

	response.Diagnostics.Append(response.State.Set(ctx, &data)...)
}

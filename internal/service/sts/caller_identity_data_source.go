// Package sts implements the AWS STS data sources.
package sts

import (
	"context"
	"strings"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/aws/arn"
	"github.com/aws/aws-sdk-go-v2/service/sts"
	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/datasource/schema"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/cloudposse/terraform-provider-awsutils/internal/framework"
)

var _ datasource.DataSourceWithConfigure = (*callerIdentityDataSource)(nil)

// NewCallerIdentityDataSource returns the awsutils_caller_identity data source.
func NewCallerIdentityDataSource() datasource.DataSource {
	return &callerIdentityDataSource{}
}

type callerIdentityDataSource struct {
	framework.DataSourceWithConfigure
}

type callerIdentityModel struct {
	framework.ScopeModel

	AccountID  types.String `tfsdk:"account_id"`
	ARN        types.String `tfsdk:"arn"`
	EKSRoleARN types.String `tfsdk:"eks_role_arn"`
	ID         types.String `tfsdk:"id"`
	UserID     types.String `tfsdk:"user_id"`
}

func (d *callerIdentityDataSource) Metadata(_ context.Context, _ datasource.MetadataRequest, response *datasource.MetadataResponse) {
	response.TypeName = "awsutils_caller_identity"
}

func (d *callerIdentityDataSource) Schema(_ context.Context, _ datasource.SchemaRequest, response *datasource.SchemaResponse) {
	response.Schema = schema.Schema{
		Description: "Use this data source to get the access to the effective Account ID, User ID, ARN and EKS Role ARN in which Terraform is authorized.",
		Attributes: framework.DataSourceWithScope(map[string]schema.Attribute{
			"account_id": schema.StringAttribute{
				Description: "AWS Account ID number of the account that owns or contains the calling entity.",
				Computed:    true,
			},
			"arn": schema.StringAttribute{
				Description: "The AWS ARN associated with the calling entity.",
				Computed:    true,
			},
			"eks_role_arn": schema.StringAttribute{
				Description: "If the calling identity is an assumed role, this is the transformation of that assumed role ARN " +
					"into something suitable for use in configuring EKS access. See " +
					"[Add IAM principals to your Amazon EKS cluster](https://docs.aws.amazon.com/eks/latest/userguide/add-user-role.html#aws-auth-users). " +
					"Otherwise, `null`.",
				Computed: true,
			},
			"id": schema.StringAttribute{
				Description: "AWS Account ID number of the account that owns or contains the calling entity.",
				Computed:    true,
			},
			"user_id": schema.StringAttribute{
				Description: "Unique identifier of the calling entity.",
				Computed:    true,
			},
		}),
	}
}

func (d *callerIdentityDataSource) Read(ctx context.Context, request datasource.ReadRequest, response *datasource.ReadResponse) {
	var data callerIdentityModel
	response.Diagnostics.Append(request.Config.Get(ctx, &data)...)
	if response.Diagnostics.HasError() {
		return
	}

	conn, ok := framework.Client(ctx, d.Meta(), &data.ScopeModel, &response.Diagnostics, d.Meta().STSClient)
	if !ok {
		return
	}

	output, err := conn.GetCallerIdentity(ctx, &sts.GetCallerIdentityInput{})
	if err != nil {
		response.Diagnostics.AddError("Reading STS caller identity", err.Error())
		return
	}

	data.AccountID = types.StringValue(aws.ToString(output.Account))
	data.ARN = types.StringValue(aws.ToString(output.Arn))
	data.EKSRoleARN = types.StringPointerValue(roleARNFromAssumedRoleARN(aws.ToString(output.Arn)))
	data.ID = data.AccountID
	data.UserID = types.StringValue(aws.ToString(output.UserId))

	response.Diagnostics.Append(response.State.Set(ctx, &data)...)
}

// roleARNFromAssumedRoleARN returns the ARN of the IAM role of an assumed role session, or nil if the ARN is not one.
//
//	arn:aws:sts::123456789012:assumed-role/role-name/role-session-name -> arn:aws:iam::123456789012:role/role-name
//
// A session ARN does not carry the path of the role, so a role with a path gives the ARN without it.
func roleARNFromAssumedRoleARN(sessionARN string) *string {
	v, err := arn.Parse(sessionARN)
	if err != nil || v.Service != "sts" {
		return nil
	}

	parts := strings.Split(v.Resource, "/")
	if len(parts) != 3 || parts[0] != "assumed-role" {
		// Not an assumed role, a federated user for example.
		return aws.String(sessionARN)
	}

	v.Service = "iam"
	v.Resource = "role/" + parts[1]

	return aws.String(v.String())
}

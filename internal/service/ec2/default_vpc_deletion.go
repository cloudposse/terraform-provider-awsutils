// Package ec2 implements the Amazon EC2 resources and data sources.
package ec2

import (
	"context"
	"fmt"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/ec2"
	ec2types "github.com/aws/aws-sdk-go-v2/service/ec2/types"
	"github.com/hashicorp/aws-sdk-go-base/v2/tfawserr"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-log/tflog"

	"github.com/cloudposse/terraform-provider-awsutils/internal/framework"
)

const noDefaultVPC = "no-default-vpc-found"

var (
	_ resource.ResourceWithConfigure  = (*defaultVPCDeletionResource)(nil)
	_ resource.ResourceWithModifyPlan = (*defaultVPCDeletionResource)(nil)
)

// NewDefaultVPCDeletionResource returns the awsutils_default_vpc_deletion resource.
func NewDefaultVPCDeletionResource() resource.Resource {
	return &defaultVPCDeletionResource{}
}

type defaultVPCDeletionResource struct {
	framework.ResourceWithConfigure
}

type defaultVPCDeletionModel struct {
	framework.ScopeModel

	ID types.String `tfsdk:"id"`
}

func (r *defaultVPCDeletionResource) Metadata(_ context.Context, _ resource.MetadataRequest, response *resource.MetadataResponse) {
	response.TypeName = "awsutils_default_vpc_deletion"
}

func (r *defaultVPCDeletionResource) Schema(_ context.Context, _ resource.SchemaRequest, response *resource.SchemaResponse) {
	response.Schema = schema.Schema{
		Version: 1,
		Description: `Deletes the default VPC along with the child resources of the VPC including Subnets, Route Tables, NACLs and Internet
Gateways in a Region.

Best-practices call for not using the default VPC, but rather, creating a new set of VPCs as necessary. AWS Security
Hub will flag the default VPCs as non-compliant if they aren't configured with best-practices. Rather than jumping
through hoops, it's easier to delete to default VPCs. This task cannot be accomplished with the official AWS
Terraform Provider, so this resource is necessary.

Please note that applying this resource is destructive and nonreversible. This resource is unusual as it will
**DELETE** infrastructure when ` + "`terraform apply`" + ` is run rather than creating it. This is a permanent
deletion and nothing will be restored when ` + "`terraform destroy`" + ` is run.`,
		Attributes: framework.WithScope(map[string]schema.Attribute{
			"id": framework.IDAttribute("The ID of the VPC that was deleted."),
		}),
	}
}

func (r *defaultVPCDeletionResource) Create(ctx context.Context, request resource.CreateRequest, response *resource.CreateResponse) {
	var data defaultVPCDeletionModel
	response.Diagnostics.Append(request.Plan.Get(ctx, &data)...)
	if response.Diagnostics.HasError() {
		return
	}

	conn, ok := framework.Client(ctx, r.Meta(), &data.ScopeModel, &response.Diagnostics, r.Meta().EC2Client)
	if !ok {
		return
	}

	vpc, err := findDefaultVPC(ctx, conn)
	if err != nil {
		response.Diagnostics.AddError("Reading default EC2 VPC", err.Error())
		return
	}

	if vpc == nil {
		data.ID = types.StringValue(noDefaultVPC)
		response.Diagnostics.Append(response.State.Set(ctx, &data)...)
		return
	}

	vpcID := aws.ToString(vpc.VpcId)

	if err := deleteInternetGateways(ctx, conn, vpcID); err != nil {
		response.Diagnostics.AddError("Deleting default EC2 VPC", err.Error())
		return
	}
	if err := deleteSubnets(ctx, conn, vpcID); err != nil {
		response.Diagnostics.AddError("Deleting default EC2 VPC", err.Error())
		return
	}
	// Something that is already gone, deleted by another resource for the same Region for example, is not an error
	// here or in the steps before: the goal is reached.
	if _, err := conn.DeleteVpc(ctx, &ec2.DeleteVpcInput{VpcId: aws.String(vpcID)}); err != nil && !tfawserr.ErrCodeEquals(err, "InvalidVpcID.NotFound") {
		response.Diagnostics.AddError("Deleting default EC2 VPC", fmt.Sprintf("deleting EC2 VPC (%s): %s", vpcID, err))
		return
	}

	data.ID = types.StringValue(vpcID)
	response.Diagnostics.Append(response.State.Set(ctx, &data)...)
}

func (r *defaultVPCDeletionResource) Read(ctx context.Context, request resource.ReadRequest, response *resource.ReadResponse) {
	var data defaultVPCDeletionModel
	response.Diagnostics.Append(request.State.Get(ctx, &data)...)
	if response.Diagnostics.HasError() {
		return
	}

	conn, ok := framework.Client(ctx, r.Meta(), &data.ScopeModel, &response.Diagnostics, r.Meta().EC2Client)
	if !ok {
		return
	}

	vpc, err := findDefaultVPC(ctx, conn)
	if err != nil {
		response.Diagnostics.AddError("Reading default EC2 VPC", err.Error())
		return
	}

	// A default VPC exists again: plan to delete it once more.
	if vpc != nil {
		tflog.Warn(ctx, "Default EC2 VPC found, removing from state", map[string]any{"vpc_id": aws.ToString(vpc.VpcId)})
		response.State.RemoveResource(ctx)
		return
	}

	response.Diagnostics.Append(response.State.Set(ctx, &data)...)
}

// Update only records the Region and account in a state written before these arguments existed:
// a change of either replaces the resource.
func (r *defaultVPCDeletionResource) Update(ctx context.Context, request resource.UpdateRequest, response *resource.UpdateResponse) {
	var data defaultVPCDeletionModel
	response.Diagnostics.Append(request.Plan.Get(ctx, &data)...)
	if response.Diagnostics.HasError() {
		return
	}

	if _, ok := framework.Client(ctx, r.Meta(), &data.ScopeModel, &response.Diagnostics, r.Meta().EC2Client); !ok {
		return
	}

	response.Diagnostics.Append(response.State.Set(ctx, &data)...)
}

// Delete only forgets the resource: a deleted default VPC is not restored.
func (r *defaultVPCDeletionResource) Delete(ctx context.Context, _ resource.DeleteRequest, _ *resource.DeleteResponse) {
	tflog.Info(ctx, "Removing default VPC deletion state")
}

// findDefaultVPC returns the default VPC of the Region, or nil if there is none.
func findDefaultVPC(ctx context.Context, conn *ec2.Client) (*ec2types.Vpc, error) {
	output, err := conn.DescribeVpcs(ctx, &ec2.DescribeVpcsInput{
		Filters: []ec2types.Filter{{
			Name:   aws.String("isDefault"),
			Values: []string{"true"},
		}},
	})
	if err != nil {
		return nil, err
	}
	if len(output.Vpcs) == 0 {
		return nil, nil
	}

	return &output.Vpcs[0], nil
}

func deleteInternetGateways(ctx context.Context, conn *ec2.Client, vpcID string) error {
	pages := ec2.NewDescribeInternetGatewaysPaginator(conn, &ec2.DescribeInternetGatewaysInput{
		Filters: []ec2types.Filter{{
			Name:   aws.String("attachment.vpc-id"),
			Values: []string{vpcID},
		}},
	})
	for pages.HasMorePages() {
		page, err := pages.NextPage(ctx)
		if err != nil {
			return fmt.Errorf("reading EC2 Internet Gateways of VPC (%s): %w", vpcID, err)
		}

		for _, gateway := range page.InternetGateways {
			id := aws.ToString(gateway.InternetGatewayId)

			if _, err := conn.DetachInternetGateway(ctx, &ec2.DetachInternetGatewayInput{
				InternetGatewayId: gateway.InternetGatewayId,
				VpcId:             aws.String(vpcID),
			}); err != nil && !tfawserr.ErrCodeEquals(err, "Gateway.NotAttached", "InvalidInternetGatewayID.NotFound") {
				return fmt.Errorf("detaching EC2 Internet Gateway (%s): %w", id, err)
			}

			if _, err := conn.DeleteInternetGateway(ctx, &ec2.DeleteInternetGatewayInput{
				InternetGatewayId: gateway.InternetGatewayId,
			}); err != nil && !tfawserr.ErrCodeEquals(err, "InvalidInternetGatewayID.NotFound") {
				return fmt.Errorf("deleting EC2 Internet Gateway (%s): %w", id, err)
			}
		}
	}

	return nil
}

func deleteSubnets(ctx context.Context, conn *ec2.Client, vpcID string) error {
	pages := ec2.NewDescribeSubnetsPaginator(conn, &ec2.DescribeSubnetsInput{
		Filters: []ec2types.Filter{{
			Name:   aws.String("vpc-id"),
			Values: []string{vpcID},
		}},
	})
	for pages.HasMorePages() {
		page, err := pages.NextPage(ctx)
		if err != nil {
			return fmt.Errorf("reading EC2 Subnets of VPC (%s): %w", vpcID, err)
		}

		for _, subnet := range page.Subnets {
			if _, err := conn.DeleteSubnet(ctx, &ec2.DeleteSubnetInput{SubnetId: subnet.SubnetId}); err != nil && !tfawserr.ErrCodeEquals(err, "InvalidSubnetID.NotFound") {
				return fmt.Errorf("deleting EC2 Subnet (%s): %w", aws.ToString(subnet.SubnetId), err)
			}
		}
	}

	return nil
}

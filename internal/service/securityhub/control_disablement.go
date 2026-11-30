// Package securityhub implements the AWS Security Hub resources.
package securityhub

import (
	"context"
	"fmt"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/securityhub"
	securityhubtypes "github.com/aws/aws-sdk-go-v2/service/securityhub/types"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringdefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-log/tflog"

	"github.com/cloudposse/terraform-provider-awsutils/internal/framework"
)

var (
	_ resource.ResourceWithConfigure  = (*controlDisablementResource)(nil)
	_ resource.ResourceWithModifyPlan = (*controlDisablementResource)(nil)
)

// NewControlDisablementResource returns the awsutils_security_hub_control_disablement resource.
func NewControlDisablementResource() resource.Resource {
	return &controlDisablementResource{}
}

type controlDisablementResource struct {
	framework.ResourceWithConfigure
}

type controlDisablementModel struct {
	framework.ScopeModel

	ControlARN types.String `tfsdk:"control_arn"`
	ID         types.String `tfsdk:"id"`
	Reason     types.String `tfsdk:"reason"`
}

func (r *controlDisablementResource) Metadata(_ context.Context, _ resource.MetadataRequest, response *resource.MetadataResponse) {
	response.TypeName = "awsutils_security_hub_control_disablement"
}

func (r *controlDisablementResource) Schema(_ context.Context, _ resource.SchemaRequest, response *resource.SchemaResponse) {
	response.Schema = schema.Schema{
		Version: 1,
		Description: `Disables a Security Hub control in a Region.

It can be useful to turn off security checks for controls that are not relevant to your environment. For example, you
might use a single Amazon S3 bucket to log your CloudTrail logs. If so, you can turn off controls related to CloudTrail
logging in all accounts and Regions except for the account and Region where the centralized S3 bucket is located.
Disabling irrelevant controls reduces the number of irrelevant findings. It also removes the failed check from the
readiness score for the associated standard.`,
		Attributes: framework.WithScope(map[string]schema.Attribute{
			"control_arn": schema.StringAttribute{
				Description: "The ARN of the Security Hub Standards Control to disable.",
				Required:    true,
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.RequiresReplace(),
				},
			},
			"id": framework.IDAttribute("The ID of this resource."),
			"reason": schema.StringAttribute{
				Description: "The reason the control is being disabled.",
				Optional:    true,
				Computed:    true,
				Default:     stringdefault.StaticString(""),
			},
		}),
	}
}

func (r *controlDisablementResource) Create(ctx context.Context, request resource.CreateRequest, response *resource.CreateResponse) {
	var data controlDisablementModel
	response.Diagnostics.Append(request.Plan.Get(ctx, &data)...)
	if response.Diagnostics.HasError() {
		return
	}

	conn, ok := framework.Client(ctx, r.Meta(), &data.ScopeModel, &response.Diagnostics, r.Meta().SecurityHubClient)
	if !ok {
		return
	}

	if err := disableControl(ctx, conn, &data); err != nil {
		response.Diagnostics.AddError("Disabling Security Hub control", err.Error())
		return
	}

	data.ID = data.ControlARN
	response.Diagnostics.Append(response.State.Set(ctx, &data)...)
}

func (r *controlDisablementResource) Read(ctx context.Context, request resource.ReadRequest, response *resource.ReadResponse) {
	var data controlDisablementModel
	response.Diagnostics.Append(request.State.Get(ctx, &data)...)
	if response.Diagnostics.HasError() {
		return
	}

	conn, ok := framework.Client(ctx, r.Meta(), &data.ScopeModel, &response.Diagnostics, r.Meta().SecurityHubClient)
	if !ok {
		return
	}

	controlARN := data.ControlARN.ValueString()

	control, err := findControl(ctx, conn, controlARN)
	if err != nil {
		response.Diagnostics.AddError("Reading Security Hub control", fmt.Sprintf("reading Security Hub control (%s): %s", controlARN, err))
		return
	}

	if control == nil || control.ControlStatus != securityhubtypes.ControlStatusDisabled {
		tflog.Warn(ctx, "Security Hub control is no longer disabled, removing from state", map[string]any{"control_arn": controlARN})
		response.State.RemoveResource(ctx)
		return
	}

	data.Reason = types.StringValue(aws.ToString(control.DisabledReason))
	response.Diagnostics.Append(response.State.Set(ctx, &data)...)
}

func (r *controlDisablementResource) Update(ctx context.Context, request resource.UpdateRequest, response *resource.UpdateResponse) {
	var data controlDisablementModel
	response.Diagnostics.Append(request.Plan.Get(ctx, &data)...)
	if response.Diagnostics.HasError() {
		return
	}

	conn, ok := framework.Client(ctx, r.Meta(), &data.ScopeModel, &response.Diagnostics, r.Meta().SecurityHubClient)
	if !ok {
		return
	}

	if err := disableControl(ctx, conn, &data); err != nil {
		response.Diagnostics.AddError("Disabling Security Hub control", err.Error())
		return
	}

	response.Diagnostics.Append(response.State.Set(ctx, &data)...)
}

func (r *controlDisablementResource) Delete(ctx context.Context, request resource.DeleteRequest, response *resource.DeleteResponse) {
	var data controlDisablementModel
	response.Diagnostics.Append(request.State.Get(ctx, &data)...)
	if response.Diagnostics.HasError() {
		return
	}

	conn, ok := framework.Client(ctx, r.Meta(), &data.ScopeModel, &response.Diagnostics, r.Meta().SecurityHubClient)
	if !ok {
		return
	}

	controlARN := data.ControlARN.ValueString()

	if _, err := conn.UpdateStandardsControl(ctx, &securityhub.UpdateStandardsControlInput{
		ControlStatus:       securityhubtypes.ControlStatusEnabled,
		StandardsControlArn: aws.String(controlARN),
	}); err != nil {
		response.Diagnostics.AddError("Enabling Security Hub control", fmt.Sprintf("enabling Security Hub control (%s): %s", controlARN, err))
	}
}

func disableControl(ctx context.Context, conn *securityhub.Client, data *controlDisablementModel) error {
	controlARN := data.ControlARN.ValueString()

	input := &securityhub.UpdateStandardsControlInput{
		ControlStatus:       securityhubtypes.ControlStatusDisabled,
		StandardsControlArn: aws.String(controlARN),
	}
	if v := data.Reason.ValueString(); v != "" {
		input.DisabledReason = aws.String(v)
	}

	if _, err := conn.UpdateStandardsControl(ctx, input); err != nil {
		return fmt.Errorf("disabling Security Hub control (%s): %w", controlARN, err)
	}

	return nil
}

// findControl returns a control of an enabled standard, or nil if no enabled standard has it.
func findControl(ctx context.Context, conn *securityhub.Client, controlARN string) (*securityhubtypes.StandardsControl, error) {
	standards := securityhub.NewGetEnabledStandardsPaginator(conn, &securityhub.GetEnabledStandardsInput{})
	for standards.HasMorePages() {
		page, err := standards.NextPage(ctx)
		if err != nil {
			return nil, err
		}

		for _, subscription := range page.StandardsSubscriptions {
			controls := securityhub.NewDescribeStandardsControlsPaginator(conn, &securityhub.DescribeStandardsControlsInput{
				StandardsSubscriptionArn: subscription.StandardsSubscriptionArn,
			})
			for controls.HasMorePages() {
				page, err := controls.NextPage(ctx)
				if err != nil {
					return nil, err
				}

				for i := range page.Controls {
					if aws.ToString(page.Controls[i].StandardsControlArn) == controlARN {
						return &page.Controls[i], nil
					}
				}
			}
		}
	}

	return nil, nil
}

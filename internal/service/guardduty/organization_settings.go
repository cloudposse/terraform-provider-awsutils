// Package guardduty implements the Amazon GuardDuty resources.
package guardduty

import (
	"context"
	"fmt"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/guardduty"
	guarddutytypes "github.com/aws/aws-sdk-go-v2/service/guardduty/types"
	"github.com/google/uuid"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/cloudposse/terraform-provider-awsutils/internal/framework"
)

const (
	// The GuardDuty API accepts at most this many accounts per request.
	membersPerRequest = 50

	// GuardDuty ignores the email address of organization members.
	memberEmail = "notused2join@awsorganization.com"
)

var (
	_ resource.ResourceWithConfigure  = (*organizationSettingsResource)(nil)
	_ resource.ResourceWithModifyPlan = (*organizationSettingsResource)(nil)
)

// NewOrganizationSettingsResource returns the awsutils_guardduty_organization_settings resource.
func NewOrganizationSettingsResource() resource.Resource {
	return &organizationSettingsResource{}
}

type organizationSettingsResource struct {
	framework.ResourceWithConfigure
}

type organizationSettingsModel struct {
	framework.ScopeModel

	DetectorID     types.String `tfsdk:"detector_id"`
	ID             types.String `tfsdk:"id"`
	MemberAccounts types.Set    `tfsdk:"member_accounts"`
}

func (r *organizationSettingsResource) Metadata(_ context.Context, _ resource.MetadataRequest, response *resource.MetadataResponse) {
	response.TypeName = "awsutils_guardduty_organization_settings"
}

func (r *organizationSettingsResource) Schema(_ context.Context, _ resource.SchemaRequest, response *resource.SchemaResponse) {
	response.Schema = schema.Schema{
		Version: 1,
		Description: `Enables a list of accounts as GuardDuty member accounts in an existing AWS Organization.

Designating an account as the GuardDuty Administrator account in an AWS Organization can optionally enable all
newly created accounts and accounts that join the organization after the setting is enabled, however it does not
enable existing accounts. Use this resource to enable a list of existing accounts`,
		DeprecationMessage: "Use the aws_guardduty_organization_configuration resource of the AWS provider with auto_enable_organization_members = \"ALL\" instead.",
		Attributes: framework.WithScope(map[string]schema.Attribute{
			"detector_id": schema.StringAttribute{
				Description: "The ID of the GuardDuty detector of the GuardDuty Administrator account.",
				Required:    true,
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.RequiresReplace(),
				},
				Validators: []validator.String{
					stringvalidator.LengthAtLeast(1),
				},
			},
			"id": framework.IDAttribute("The ID of this resource."),
			"member_accounts": schema.SetAttribute{
				Description: "A list of AWS Organization member accounts to associate with the GuardDuty Administrator account.",
				ElementType: types.StringType,
				Required:    true,
			},
		}),
	}
}

func (r *organizationSettingsResource) Create(ctx context.Context, request resource.CreateRequest, response *resource.CreateResponse) {
	var data organizationSettingsModel
	response.Diagnostics.Append(request.Plan.Get(ctx, &data)...)
	if response.Diagnostics.HasError() {
		return
	}

	accounts := framework.ExpandStringSet(ctx, data.MemberAccounts, &response.Diagnostics)
	if response.Diagnostics.HasError() {
		return
	}

	conn, ok := framework.Client(ctx, r.Meta(), &data.ScopeModel, &response.Diagnostics, r.Meta().GuardDutyClient)
	if !ok {
		return
	}

	if err := addMembers(ctx, conn, data.DetectorID.ValueString(), accounts); err != nil {
		response.Diagnostics.AddError("Adding GuardDuty organization members", err.Error())
		return
	}

	data.ID = types.StringValue(uuid.NewString())
	response.Diagnostics.Append(response.State.Set(ctx, &data)...)
}

// Read only records the Region and account: the members are not read back.
func (r *organizationSettingsResource) Read(ctx context.Context, request resource.ReadRequest, response *resource.ReadResponse) {
	var data organizationSettingsModel
	response.Diagnostics.Append(request.State.Get(ctx, &data)...)
	if response.Diagnostics.HasError() {
		return
	}

	if _, ok := framework.Client(ctx, r.Meta(), &data.ScopeModel, &response.Diagnostics, r.Meta().GuardDutyClient); !ok {
		return
	}

	response.Diagnostics.Append(response.State.Set(ctx, &data)...)
}

func (r *organizationSettingsResource) Update(ctx context.Context, request resource.UpdateRequest, response *resource.UpdateResponse) {
	var plan, state organizationSettingsModel
	response.Diagnostics.Append(request.Plan.Get(ctx, &plan)...)
	response.Diagnostics.Append(request.State.Get(ctx, &state)...)
	if response.Diagnostics.HasError() {
		return
	}

	planned := framework.ExpandStringSet(ctx, plan.MemberAccounts, &response.Diagnostics)
	current := framework.ExpandStringSet(ctx, state.MemberAccounts, &response.Diagnostics)
	if response.Diagnostics.HasError() {
		return
	}

	conn, ok := framework.Client(ctx, r.Meta(), &plan.ScopeModel, &response.Diagnostics, r.Meta().GuardDutyClient)
	if !ok {
		return
	}

	detectorID := plan.DetectorID.ValueString()

	if err := addMembers(ctx, conn, detectorID, framework.Difference(planned, current)); err != nil {
		response.Diagnostics.AddError("Adding GuardDuty organization members", err.Error())
		return
	}
	if err := removeMembers(ctx, conn, detectorID, framework.Difference(current, planned)); err != nil {
		response.Diagnostics.AddError("Removing GuardDuty organization members", err.Error())
		return
	}

	response.Diagnostics.Append(response.State.Set(ctx, &plan)...)
}

func (r *organizationSettingsResource) Delete(ctx context.Context, request resource.DeleteRequest, response *resource.DeleteResponse) {
	var data organizationSettingsModel
	response.Diagnostics.Append(request.State.Get(ctx, &data)...)
	if response.Diagnostics.HasError() {
		return
	}

	accounts := framework.ExpandStringSet(ctx, data.MemberAccounts, &response.Diagnostics)
	if response.Diagnostics.HasError() {
		return
	}

	conn, ok := framework.Client(ctx, r.Meta(), &data.ScopeModel, &response.Diagnostics, r.Meta().GuardDutyClient)
	if !ok {
		return
	}

	if err := removeMembers(ctx, conn, data.DetectorID.ValueString(), accounts); err != nil {
		response.Diagnostics.AddError("Removing GuardDuty organization members", err.Error())
	}
}

func addMembers(ctx context.Context, conn *guardduty.Client, detectorID string, accounts []string) error {
	for _, chunk := range framework.Chunks(accounts, membersPerRequest) {
		details := make([]guarddutytypes.AccountDetail, len(chunk))
		for i, account := range chunk {
			details[i] = guarddutytypes.AccountDetail{
				AccountId: aws.String(account),
				Email:     aws.String(memberEmail),
			}
		}

		output, err := conn.CreateMembers(ctx, &guardduty.CreateMembersInput{
			AccountDetails: details,
			DetectorId:     aws.String(detectorID),
		})
		if err != nil {
			return err
		}
		if err := unprocessedAccountsError(output.UnprocessedAccounts); err != nil {
			return err
		}
	}

	return nil
}

func removeMembers(ctx context.Context, conn *guardduty.Client, detectorID string, accounts []string) error {
	for _, chunk := range framework.Chunks(accounts, membersPerRequest) {
		if _, err := conn.DisassociateMembers(ctx, &guardduty.DisassociateMembersInput{
			AccountIds: chunk,
			DetectorId: aws.String(detectorID),
		}); err != nil {
			return fmt.Errorf("disassociating members: %w", err)
		}

		output, err := conn.DeleteMembers(ctx, &guardduty.DeleteMembersInput{
			AccountIds: chunk,
			DetectorId: aws.String(detectorID),
		})
		if err != nil {
			return fmt.Errorf("deleting members: %w", err)
		}
		if err := unprocessedAccountsError(output.UnprocessedAccounts); err != nil {
			return err
		}
	}

	return nil
}

func unprocessedAccountsError(accounts []guarddutytypes.UnprocessedAccount) error {
	if len(accounts) == 0 {
		return nil
	}

	err := fmt.Errorf("%d unprocessed account(s)", len(accounts))
	for _, account := range accounts {
		err = fmt.Errorf("%w; %s: %s", err, aws.ToString(account.AccountId), aws.ToString(account.Result))
	}

	return err
}

package securityhub

import (
	"context"
	"fmt"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/securityhub"
	securityhubtypes "github.com/aws/aws-sdk-go-v2/service/securityhub/types"
	"github.com/google/uuid"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/booldefault"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/cloudposse/terraform-provider-awsutils/internal/framework"
)

// The Security Hub API accepts at most this many accounts per request.
const membersPerRequest = 50

var (
	_ resource.ResourceWithConfigure  = (*organizationSettingsResource)(nil)
	_ resource.ResourceWithModifyPlan = (*organizationSettingsResource)(nil)
)

// NewOrganizationSettingsResource returns the awsutils_security_hub_organization_settings resource.
func NewOrganizationSettingsResource() resource.Resource {
	return &organizationSettingsResource{}
}

type organizationSettingsResource struct {
	framework.ResourceWithConfigure
}

type organizationSettingsModel struct {
	framework.ScopeModel

	AutoEnableNewAccounts types.Bool   `tfsdk:"auto_enable_new_accounts"`
	ID                    types.String `tfsdk:"id"`
	MemberAccounts        types.Set    `tfsdk:"member_accounts"`
}

func (r *organizationSettingsResource) Metadata(_ context.Context, _ resource.MetadataRequest, response *resource.MetadataResponse) {
	response.TypeName = "awsutils_security_hub_organization_settings"
}

func (r *organizationSettingsResource) Schema(_ context.Context, _ resource.SchemaRequest, response *resource.SchemaResponse) {
	response.Schema = schema.Schema{
		Version: 1,
		Description: `Enables a list of accounts as Security Hub member accounts in an existing AWS Organization.

Designating an account as the Security Hub Administrator account in an AWS Organization can optionally enable all
newly created accounts and accounts that join the organization after the setting is enabled, however it does not
enable existing accounts. Use this resource to enable a list of existing accounts`,
		Attributes: framework.WithScope(map[string]schema.Attribute{
			"auto_enable_new_accounts": schema.BoolAttribute{
				Description: "A flag to indicate if the automatic enablement setting, should be enabled. If enabled, Security Hub begins to enable new accounts as they are added to the organization",
				Optional:    true,
				Computed:    true,
				Default:     booldefault.StaticBool(true),
			},
			"id": framework.IDAttribute("The ID of this resource."),
			"member_accounts": schema.SetAttribute{
				Description: "A list of AWS Organization member accounts to associate with the Security Hub Administrator account.",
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

	conn, ok := framework.Client(ctx, r.Meta(), &data.ScopeModel, &response.Diagnostics, r.Meta().SecurityHubClient)
	if !ok {
		return
	}

	if err := addMembers(ctx, conn, accounts); err != nil {
		response.Diagnostics.AddError("Adding Security Hub organization members", err.Error())
		return
	}
	if err := updateAutoEnable(ctx, conn, data.AutoEnableNewAccounts.ValueBool()); err != nil {
		response.Diagnostics.AddError("Updating Security Hub organization configuration", err.Error())
		return
	}

	data.ID = types.StringValue(uuid.NewString())
	response.Diagnostics.Append(response.State.Set(ctx, &data)...)
}

func (r *organizationSettingsResource) Read(ctx context.Context, request resource.ReadRequest, response *resource.ReadResponse) {
	var data organizationSettingsModel
	response.Diagnostics.Append(request.State.Get(ctx, &data)...)
	if response.Diagnostics.HasError() {
		return
	}

	conn, ok := framework.Client(ctx, r.Meta(), &data.ScopeModel, &response.Diagnostics, r.Meta().SecurityHubClient)
	if !ok {
		return
	}

	output, err := conn.DescribeOrganizationConfiguration(ctx, &securityhub.DescribeOrganizationConfigurationInput{})
	if err != nil {
		response.Diagnostics.AddError("Reading Security Hub organization configuration", err.Error())
		return
	}

	data.AutoEnableNewAccounts = types.BoolValue(aws.ToBool(output.AutoEnable))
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

	conn, ok := framework.Client(ctx, r.Meta(), &plan.ScopeModel, &response.Diagnostics, r.Meta().SecurityHubClient)
	if !ok {
		return
	}

	if !plan.AutoEnableNewAccounts.Equal(state.AutoEnableNewAccounts) {
		if err := updateAutoEnable(ctx, conn, plan.AutoEnableNewAccounts.ValueBool()); err != nil {
			response.Diagnostics.AddError("Updating Security Hub organization configuration", err.Error())
			return
		}
	}

	if err := addMembers(ctx, conn, framework.Difference(planned, current)); err != nil {
		response.Diagnostics.AddError("Adding Security Hub organization members", err.Error())
		return
	}
	if err := removeMembers(ctx, conn, framework.Difference(current, planned)); err != nil {
		response.Diagnostics.AddError("Removing Security Hub organization members", err.Error())
		return
	}

	response.Diagnostics.Append(response.State.Set(ctx, &plan)...)
}

// Delete only forgets the resource: the member accounts stay associated.
func (r *organizationSettingsResource) Delete(context.Context, resource.DeleteRequest, *resource.DeleteResponse) {
}

func updateAutoEnable(ctx context.Context, conn *securityhub.Client, autoEnable bool) error {
	_, err := conn.UpdateOrganizationConfiguration(ctx, &securityhub.UpdateOrganizationConfigurationInput{
		AutoEnable: aws.Bool(autoEnable),
	})

	return err
}

func addMembers(ctx context.Context, conn *securityhub.Client, accounts []string) error {
	for _, chunk := range framework.Chunks(accounts, membersPerRequest) {
		details := make([]securityhubtypes.AccountDetails, len(chunk))
		for i, account := range chunk {
			details[i] = securityhubtypes.AccountDetails{AccountId: aws.String(account)}
		}

		output, err := conn.CreateMembers(ctx, &securityhub.CreateMembersInput{AccountDetails: details})
		if err != nil {
			return err
		}
		if err := unprocessedAccountsError(output.UnprocessedAccounts); err != nil {
			return err
		}
	}

	return nil
}

func removeMembers(ctx context.Context, conn *securityhub.Client, accounts []string) error {
	for _, chunk := range framework.Chunks(accounts, membersPerRequest) {
		if _, err := conn.DisassociateMembers(ctx, &securityhub.DisassociateMembersInput{AccountIds: chunk}); err != nil {
			return fmt.Errorf("disassociating members: %w", err)
		}

		output, err := conn.DeleteMembers(ctx, &securityhub.DeleteMembersInput{AccountIds: chunk})
		if err != nil {
			return fmt.Errorf("deleting members: %w", err)
		}
		if err := unprocessedAccountsError(output.UnprocessedAccounts); err != nil {
			return err
		}
	}

	return nil
}

func unprocessedAccountsError(accounts []securityhubtypes.Result) error {
	if len(accounts) == 0 {
		return nil
	}

	err := fmt.Errorf("%d unprocessed account(s)", len(accounts))
	for _, account := range accounts {
		err = fmt.Errorf("%w; %s: %s", err, aws.ToString(account.AccountId), aws.ToString(account.ProcessingResult))
	}

	return err
}

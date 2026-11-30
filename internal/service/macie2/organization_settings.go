// Package macie2 implements the Amazon Macie resources.
package macie2

import (
	"context"
	"fmt"
	"strings"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/macie2"
	macie2types "github.com/aws/aws-sdk-go-v2/service/macie2/types"
	"github.com/google/uuid"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-log/tflog"

	"github.com/cloudposse/terraform-provider-awsutils/internal/framework"
)

const (
	// Macie ignores the email address of organization members.
	memberEmail = "notused2join@awsorganization.com"

	errMessageNotAssociated = "specified account is not associated with your account"
)

var (
	_ resource.ResourceWithConfigure  = (*organizationSettingsResource)(nil)
	_ resource.ResourceWithModifyPlan = (*organizationSettingsResource)(nil)
)

// NewOrganizationSettingsResource returns the awsutils_macie2_organization_settings resource.
func NewOrganizationSettingsResource() resource.Resource {
	return &organizationSettingsResource{}
}

type organizationSettingsResource struct {
	framework.ResourceWithConfigure
}

type organizationSettingsModel struct {
	framework.ScopeModel

	ID             types.String `tfsdk:"id"`
	MemberAccounts types.Set    `tfsdk:"member_accounts"`
}

func (r *organizationSettingsResource) Metadata(_ context.Context, _ resource.MetadataRequest, response *resource.MetadataResponse) {
	response.TypeName = "awsutils_macie2_organization_settings"
}

func (r *organizationSettingsResource) Schema(_ context.Context, _ resource.SchemaRequest, response *resource.SchemaResponse) {
	response.Schema = schema.Schema{
		Version: 1,
		Description: `Enables a list of accounts as Macie2 member accounts in an existing AWS Organization.

Designating an account as the Macie2 Administrator account in an AWS Organization can optionally enable all
newly created accounts and accounts that join the organization after the setting is enabled, however, it does not
enable existing accounts. Use this resource to enable a list of existing accounts.`,
		Attributes: framework.WithScope(map[string]schema.Attribute{
			"id": framework.IDAttribute("The ID of this resource."),
			"member_accounts": schema.SetAttribute{
				Description: "A list of AWS Organization member accounts to associate with the Macie2 Administrator account.",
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

	conn, ok := framework.Client(ctx, r.Meta(), &data.ScopeModel, &response.Diagnostics, r.Meta().Macie2Client)
	if !ok {
		return
	}

	if err := addMembers(ctx, conn, accounts); err != nil {
		response.Diagnostics.AddError("Adding Macie organization members", err.Error())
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

	conn, ok := framework.Client(ctx, r.Meta(), &data.ScopeModel, &response.Diagnostics, r.Meta().Macie2Client)
	if !ok {
		return
	}

	accounts, err := findMembers(ctx, conn)
	if err != nil {
		response.Diagnostics.AddError("Reading Macie organization members", err.Error())
		return
	}

	data.MemberAccounts = framework.FlattenStringSet(ctx, accounts, &response.Diagnostics)
	response.Diagnostics.Append(response.State.Set(ctx, &data)...)
}

func (r *organizationSettingsResource) Update(ctx context.Context, request resource.UpdateRequest, response *resource.UpdateResponse) {
	var plan organizationSettingsModel
	response.Diagnostics.Append(request.Plan.Get(ctx, &plan)...)
	if response.Diagnostics.HasError() {
		return
	}

	planned := framework.ExpandStringSet(ctx, plan.MemberAccounts, &response.Diagnostics)
	if response.Diagnostics.HasError() {
		return
	}

	conn, ok := framework.Client(ctx, r.Meta(), &plan.ScopeModel, &response.Diagnostics, r.Meta().Macie2Client)
	if !ok {
		return
	}

	current, err := findMembers(ctx, conn)
	if err != nil {
		response.Diagnostics.AddError("Reading Macie organization members", err.Error())
		return
	}

	if err := addMembers(ctx, conn, framework.Difference(planned, current)); err != nil {
		response.Diagnostics.AddError("Adding Macie organization members", err.Error())
		return
	}
	if err := removeMembers(ctx, conn, framework.Difference(current, planned)); err != nil {
		response.Diagnostics.AddError("Removing Macie organization members", err.Error())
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

	conn, ok := framework.Client(ctx, r.Meta(), &data.ScopeModel, &response.Diagnostics, r.Meta().Macie2Client)
	if !ok {
		return
	}

	if err := removeMembers(ctx, conn, accounts); err != nil {
		response.Diagnostics.AddError("Removing Macie organization members", err.Error())
	}
}

// findMembers returns the accounts associated with the Macie administrator account.
func findMembers(ctx context.Context, conn *macie2.Client) ([]string, error) {
	var accounts []string

	pages := macie2.NewListMembersPaginator(conn, &macie2.ListMembersInput{})
	for pages.HasMorePages() {
		page, err := pages.NextPage(ctx)
		if err != nil {
			return nil, err
		}

		for _, member := range page.Members {
			accounts = append(accounts, aws.ToString(member.AccountId))
		}
	}

	return accounts, nil
}

func addMembers(ctx context.Context, conn *macie2.Client, accounts []string) error {
	for _, account := range accounts {
		if _, err := conn.CreateMember(ctx, &macie2.CreateMemberInput{
			Account: &macie2types.AccountDetail{
				AccountId: aws.String(account),
				Email:     aws.String(memberEmail),
			},
		}); err != nil {
			return fmt.Errorf("creating member (%s): %w", account, err)
		}
	}

	return nil
}

func removeMembers(ctx context.Context, conn *macie2.Client, accounts []string) error {
	for _, account := range accounts {
		if _, err := conn.DisassociateMember(ctx, &macie2.DisassociateMemberInput{Id: aws.String(account)}); err != nil {
			return fmt.Errorf("disassociating member (%s): %w", account, err)
		}

		if _, err := conn.DeleteMember(ctx, &macie2.DeleteMemberInput{Id: aws.String(account)}); err != nil {
			if strings.Contains(err.Error(), errMessageNotAssociated) {
				tflog.Warn(ctx, "Macie member account is not associated with the administrator account", map[string]any{"account": account})
				continue
			}
			return fmt.Errorf("deleting member (%s): %w", account, err)
		}
	}

	return nil
}

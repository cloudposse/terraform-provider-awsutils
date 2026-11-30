package framework

import (
	"context"
	"fmt"

	dsschema "github.com/hashicorp/terraform-plugin-framework/datasource/schema"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/cloudposse/terraform-provider-awsutils/internal/conns"
)

const (
	accountDescription = "AWS account ID where this resource will be managed. Defaults to the account of the provider's credentials. " +
		"Another account requires an `assume_role_in_account` block in the provider configuration."
	regionDescription = "Region where this resource will be managed. Defaults to the Region set in the provider configuration."
)

// ScopeModel holds the `region` and `account` arguments. Resource and data source models embed it.
type ScopeModel struct {
	Account types.String `tfsdk:"account"`
	Region  types.String `tfsdk:"region"`
}

// WithScope adds the `region` and `account` arguments to the attributes of a resource.
func WithScope(attributes map[string]schema.Attribute) map[string]schema.Attribute {
	attributes["account"] = schema.StringAttribute{
		Description: accountDescription,
		Optional:    true,
		Computed:    true,
		Validators:  []validator.String{ValidAccountID()},
	}
	attributes["region"] = schema.StringAttribute{
		Description: regionDescription,
		Optional:    true,
		Computed:    true,
		Validators:  []validator.String{ValidRegion()},
	}

	return attributes
}

// DataSourceWithScope adds the `region` and `account` arguments to the attributes of a data source.
func DataSourceWithScope(attributes map[string]dsschema.Attribute) map[string]dsschema.Attribute {
	attributes["account"] = dsschema.StringAttribute{
		Description: accountDescription,
		Optional:    true,
		Computed:    true,
		Validators:  []validator.String{ValidAccountID()},
	}
	attributes["region"] = dsschema.StringAttribute{
		Description: regionDescription,
		Optional:    true,
		Computed:    true,
		Validators:  []validator.String{ValidRegion()},
	}

	return attributes
}

// Client returns the API client for the scope in a model, and false after adding an error if there is none.
// It writes the scope back to the model, so that the state records the Region and account the resource is in.
func Client[T any](ctx context.Context, meta *conns.AWSClient, model *ScopeModel, diags *diag.Diagnostics, newClient func(context.Context, conns.Scope) (T, error)) (T, bool) {
	// An unknown value reads as empty, which stands for the provider's own Region and account. Never guess.
	if model.Region.IsUnknown() || model.Account.IsUnknown() {
		var zero T
		diags.AddError("Unknown region or account", "The region or account of the resource is not known. This is a bug in the provider.")
		return zero, false
	}

	scope := meta.Scope(model.Region.ValueString(), model.Account.ValueString())

	conn, err := newClient(ctx, scope)
	if err != nil {
		diags.AddError("Creating AWS API client", err.Error())
		return conn, false
	}

	model.Region = types.StringValue(scope.Region)
	model.Account = types.StringValue(scope.Account)

	return conn, true
}

// ModifyPlan plans the `region` and `account` of a resource.
//
// When the configuration sets neither, a new resource goes to the provider's own Region and account.
// A resource cannot move: a change of either replaces it.
func (r *ResourceWithConfigure) ModifyPlan(ctx context.Context, request resource.ModifyPlanRequest, response *resource.ModifyPlanResponse) {
	// Nothing to plan on destroy, and nothing to plan with before the provider is configured.
	if request.Plan.Raw.IsNull() || r.meta == nil {
		return
	}

	var config, state ScopeModel
	response.Diagnostics.Append(request.Config.GetAttribute(ctx, path.Root("region"), &config.Region)...)
	response.Diagnostics.Append(request.Config.GetAttribute(ctx, path.Root("account"), &config.Account)...)
	exists := !request.State.Raw.IsNull()
	if exists {
		response.Diagnostics.Append(request.State.GetAttribute(ctx, path.Root("region"), &state.Region)...)
		response.Diagnostics.Append(request.State.GetAttribute(ctx, path.Root("account"), &state.Account)...)
	}
	if response.Diagnostics.HasError() {
		return
	}

	// A state written before these arguments existed has neither: the resource is where the provider is.
	current := r.meta.Scope(state.Region.ValueString(), state.Account.ValueString())
	planned := r.meta.Scope(config.Region.ValueString(), config.Account.ValueString())

	if exists && config.Account.IsNull() && current.Account != planned.Account {
		response.Diagnostics.AddAttributeError(
			path.Root("account"),
			"Resource is in another AWS account",
			fmt.Sprintf("The resource is in AWS account %s, which is not the provider's account: set account = %q to keep it there.", current.Account, current.Account),
		)
		return
	}

	// A value that is not known yet is validated once it is: during apply.
	// For a resource that exists it may turn out to be a change, so the plan has to be a replacement.
	validate := conns.Scope{}
	if config.Region.IsUnknown() {
		if exists {
			response.RequiresReplace = append(response.RequiresReplace, path.Root("region"))
		}
	} else {
		validate.Region = planned.Region
		response.Diagnostics.Append(response.Plan.SetAttribute(ctx, path.Root("region"), planned.Region)...)
		if exists && planned.Region != current.Region {
			response.RequiresReplace = append(response.RequiresReplace, path.Root("region"))
		}
	}
	if config.Account.IsUnknown() {
		if exists {
			response.RequiresReplace = append(response.RequiresReplace, path.Root("account"))
		}
	} else {
		validate.Account = planned.Account
		response.Diagnostics.Append(response.Plan.SetAttribute(ctx, path.Root("account"), planned.Account)...)
		if exists && planned.Account != current.Account {
			response.RequiresReplace = append(response.RequiresReplace, path.Root("account"))
		}
	}

	if err := r.meta.ValidateScope(validate); err != nil {
		response.Diagnostics.AddError("Invalid region or account", err.Error())
	}
}

// ImportScope splits an import ID into the ID and the `region` and `account` it names, which it writes to the state.
// An import ID optionally ends with "@<account ID>" and "@<region>", in either order.
func ImportScope(ctx context.Context, request resource.ImportStateRequest, response *resource.ImportStateResponse) (string, ScopeModel) {
	id, scope := conns.ParseImportID(request.ID)

	var model ScopeModel
	if scope.Region != "" {
		model.Region = types.StringValue(scope.Region)
		response.Diagnostics.Append(response.State.SetAttribute(ctx, path.Root("region"), scope.Region)...)
	}
	if scope.Account != "" {
		model.Account = types.StringValue(scope.Account)
		response.Diagnostics.Append(response.State.SetAttribute(ctx, path.Root("account"), scope.Account)...)
	}

	return id, model
}

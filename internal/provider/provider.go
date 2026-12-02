// Package provider implements the awsutils Terraform provider.
package provider

import (
	"context"
	"fmt"
	"os"
	"regexp"
	"slices"
	"strconv"
	"time"

	"github.com/aws/aws-sdk-go-v2/feature/ec2/imds"
	awsbase "github.com/hashicorp/aws-sdk-go-base/v2"
	"github.com/hashicorp/terraform-plugin-framework-validators/int64validator"
	"github.com/hashicorp/terraform-plugin-framework-validators/listvalidator"
	"github.com/hashicorp/terraform-plugin-framework-validators/setvalidator"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/provider"
	"github.com/hashicorp/terraform-plugin-framework/provider/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-go/tftypes"

	"github.com/cloudposse/terraform-provider-awsutils/internal/conns"
	"github.com/cloudposse/terraform-provider-awsutils/internal/framework"
	"github.com/cloudposse/terraform-provider-awsutils/internal/service/ec2"
	"github.com/cloudposse/terraform-provider-awsutils/internal/service/guardduty"
	"github.com/cloudposse/terraform-provider-awsutils/internal/service/iam"
	"github.com/cloudposse/terraform-provider-awsutils/internal/service/macie2"
	"github.com/cloudposse/terraform-provider-awsutils/internal/service/meta"
	"github.com/cloudposse/terraform-provider-awsutils/internal/service/securityhub"
	"github.com/cloudposse/terraform-provider-awsutils/internal/service/sts"
)

const (
	minAssumeRoleDuration = 15 * time.Minute
	maxAssumeRoleDuration = 12 * time.Hour
)

var _ provider.Provider = (*awsutilsProvider)(nil)

type awsutilsProvider struct {
	version string
}

// New returns the provider.
func New(version string) func() provider.Provider {
	return func() provider.Provider {
		return &awsutilsProvider{version: version}
	}
}

func (p *awsutilsProvider) Metadata(_ context.Context, _ provider.MetadataRequest, response *provider.MetadataResponse) {
	response.TypeName = "awsutils"
	response.Version = p.version
}

func (p *awsutilsProvider) Resources(context.Context) []func() resource.Resource {
	return []func() resource.Resource{
		ec2.NewDefaultVPCDeletionResource,
		guardduty.NewOrganizationSettingsResource,
		iam.NewExpiringAccessKeyResource,
		macie2.NewOrganizationSettingsResource,
		securityhub.NewControlDisablementResource,
		securityhub.NewOrganizationSettingsResource,
	}
}

func (p *awsutilsProvider) DataSources(context.Context) []func() datasource.DataSource {
	return []func() datasource.DataSource{
		ec2.NewClientVPNExportClientConfigDataSource,
		meta.NewARNDataSource,
		sts.NewCallerIdentityDataSource,
	}
}

func (p *awsutilsProvider) Schema(_ context.Context, _ provider.SchemaRequest, response *provider.SchemaResponse) {
	response.Schema = schema.Schema{
		Attributes: map[string]schema.Attribute{
			"access_key": schema.StringAttribute{
				Optional: true,
				Description: "The access key for API operations. You can retrieve this " +
					"from the 'Security & Credentials' section of the AWS console.",
			},
			"allowed_account_ids": schema.SetAttribute{
				ElementType: types.StringType,
				Optional:    true,
				Description: "List of allowed AWS account IDs to prevent you from mistakenly using an incorrect one. " +
					"Conflicts with `forbidden_account_ids`.",
				Validators: []validator.Set{
					setvalidator.ConflictsWith(path.MatchRoot("forbidden_account_ids")),
				},
			},
			"custom_ca_bundle": schema.StringAttribute{
				Optional: true,
				Description: "File containing custom root and intermediate certificates. " +
					"Can also be configured using the `AWS_CA_BUNDLE` environment variable. " +
					"(Setting `ca_bundle` in the shared config file is not supported.)",
			},
			"ec2_metadata_service_endpoint": schema.StringAttribute{
				Optional: true,
				Description: "Address of the EC2 metadata service endpoint to use. " +
					"Can also be configured using the `AWS_EC2_METADATA_SERVICE_ENDPOINT` environment variable.",
			},
			"ec2_metadata_service_endpoint_mode": schema.StringAttribute{
				Optional: true,
				Description: "Protocol to use with EC2 metadata service endpoint. " +
					"Valid values are `IPv4` and `IPv6`. Can also be configured using the `AWS_EC2_METADATA_SERVICE_ENDPOINT_MODE` environment variable.",
			},
			"forbidden_account_ids": schema.SetAttribute{
				ElementType: types.StringType,
				Optional:    true,
				Description: "List of forbidden AWS account IDs to prevent you from mistakenly using an incorrect one. " +
					"Conflicts with `allowed_account_ids`.",
			},
			"http_proxy": schema.StringAttribute{
				Optional: true,
				Description: "The address of an HTTP proxy to use when accessing the AWS API. " +
					"Can also be configured using the `HTTP_PROXY` or `HTTPS_PROXY` environment variables.",
			},
			"insecure": schema.BoolAttribute{
				Optional: true,
				Description: "Explicitly allow the provider to perform \"insecure\" SSL requests. If omitted, " +
					"default value is `false`",
			},
			"max_retries": schema.Int64Attribute{
				Optional: true,
				Description: "The maximum number of times an AWS API request is " +
					"being executed. If the API request still fails, an error is " +
					"thrown.",
				Validators: []validator.Int64{
					int64validator.AtLeast(0),
				},
			},
			"profile": schema.StringAttribute{
				Optional: true,
				Description: "The profile for API operations. If not set, the default profile " +
					"created with `aws configure` will be used.",
			},
			"region": schema.StringAttribute{
				Optional: true,
				Description: "The region where AWS operations will take place. Examples " +
					"are us-east-1, us-west-2, etc.",
			},
			"s3_force_path_style": schema.BoolAttribute{
				Optional:           true,
				DeprecationMessage: "The provider has no Amazon S3 resources. This argument has no effect and will be removed.",
				Description:        "Has no effect.",
			},
			"s3_use_path_style": schema.BoolAttribute{
				Optional:           true,
				DeprecationMessage: "The provider has no Amazon S3 resources. This argument has no effect and will be removed.",
				Description:        "Has no effect.",
			},
			"secret_key": schema.StringAttribute{
				Optional:  true,
				Sensitive: true,
				Description: "The secret key for API operations. You can retrieve this " +
					"from the 'Security & Credentials' section of the AWS console.",
			},
			"shared_config_files": schema.ListAttribute{
				ElementType: types.StringType,
				Optional:    true,
				Description: "List of paths to shared config files. If not set, defaults to [~/.aws/config].",
			},
			"shared_credentials_file": schema.StringAttribute{
				Optional:           true,
				DeprecationMessage: "Use shared_credentials_files instead.",
				Description:        "The path to the shared credentials file. If not set, defaults to ~/.aws/credentials.",
				Validators: []validator.String{
					stringvalidator.ConflictsWith(path.MatchRoot("shared_credentials_files")),
				},
			},
			"shared_credentials_files": schema.ListAttribute{
				ElementType: types.StringType,
				Optional:    true,
				Description: "List of paths to shared credentials files. If not set, defaults to [~/.aws/credentials].",
			},
			"skip_credentials_validation": schema.BoolAttribute{
				Optional: true,
				Description: "Skip the credentials validation via STS API. " +
					"Used for AWS API implementations that do not have STS available/implemented.",
			},
			"skip_get_ec2_platforms": schema.BoolAttribute{
				Optional:           true,
				DeprecationMessage: "EC2-Classic is retired. This argument has no effect and will be removed.",
				Description:        "Has no effect.",
			},
			"skip_metadata_api_check": schema.StringAttribute{
				Optional: true,
				Description: "Skip the AWS Metadata API check. " +
					"Used for AWS API implementations that do not have a metadata api endpoint.",
				Validators: []validator.String{
					framework.ValidNullableBool(),
				},
			},
			"skip_region_validation": schema.BoolAttribute{
				Optional: true,
				Description: "Skip static validation of region name. " +
					"Used by users of alternative AWS-like APIs or users w/ access to regions that are not public (yet).",
			},
			"skip_requesting_account_id": schema.BoolAttribute{
				Optional: true,
				Description: "Skip requesting the account ID. " +
					"Used for AWS API implementations that do not have IAM/STS API and/or metadata API.",
			},
			"sts_region": schema.StringAttribute{
				Optional: true,
				Description: "The region where AWS STS operations will take place. Examples " +
					"are us-east-1 and us-west-2.",
			},
			"token": schema.StringAttribute{
				Optional:  true,
				Sensitive: true,
				Description: "session token. A session token is only required if you are " +
					"using temporary security credentials.",
			},
			"use_dualstack_endpoint": schema.BoolAttribute{
				Optional:    true,
				Description: "Resolve an endpoint with DualStack capability",
			},
			"use_fips_endpoint": schema.BoolAttribute{
				Optional:    true,
				Description: "Resolve an endpoint with FIPS capability",
			},
		},
		Blocks: providerBlocks(),
	}
}

func providerBlocks() map[string]schema.Block {
	return map[string]schema.Block{
		"assume_role": schema.ListNestedBlock{
			Description: "Configuration of an IAM role to assume before making API calls. " +
				"Several blocks chain: each role is assumed with the credentials of the one before it.",
			NestedObject: schema.NestedBlockObject{
				Attributes: map[string]schema.Attribute{
					"duration": schema.StringAttribute{
						Optional:    true,
						Description: "The duration, between 15 minutes and 12 hours, of the role session. Valid time units are ns, us (or µs), ms, s, h, or m.",
						Validators: []validator.String{
							framework.ValidDuration(minAssumeRoleDuration, maxAssumeRoleDuration),
							stringvalidator.ConflictsWith(path.MatchRelative().AtParent().AtName("duration_seconds")),
						},
					},
					"duration_seconds": schema.Int64Attribute{
						Optional:           true,
						DeprecationMessage: "Use assume_role.duration instead",
						Description:        "The duration, in seconds, of the role session.",
						Validators: []validator.Int64{
							int64validator.Between(int64(minAssumeRoleDuration.Seconds()), int64(maxAssumeRoleDuration.Seconds())),
						},
					},
					"external_id":  externalIDAttribute(),
					"policy":       policyAttribute(),
					"policy_arns":  policyARNsAttribute(),
					"role_arn":     roleARNAttribute(),
					"session_name": sessionNameAttribute(),
					"source_identity": schema.StringAttribute{
						Optional:    true,
						Description: "Source identity specified by the principal assuming the role.",
						Validators:  sessionNameValidators(),
					},
					"tags": schema.MapAttribute{
						ElementType: types.StringType,
						Optional:    true,
						Description: "Assume role session tags.",
					},
					"transitive_tag_keys": schema.SetAttribute{
						ElementType: types.StringType,
						Optional:    true,
						Description: "Assume role session tag keys to pass to any subsequent sessions.",
					},
				},
			},
		},
		"assume_role_in_account": schema.ListNestedBlock{
			Description: "Configuration of the IAM role to assume, from the provider's own credentials, for resources that set `account` to another AWS account. " +
				"A block applies to the accounts in `account_ids`. At most one block may omit `account_ids`: it applies to every other account.",
			NestedObject: schema.NestedBlockObject{
				Attributes: map[string]schema.Attribute{
					"account_ids": schema.SetAttribute{
						ElementType: types.StringType,
						Optional:    true,
						Description: "AWS account IDs the block applies to. If omitted, the block applies to every account that no other block names.",
						Validators: []validator.Set{
							setvalidator.SizeAtLeast(1),
							setvalidator.ValueStringsAre(framework.ValidAccountID()),
						},
					},
					"duration": schema.StringAttribute{
						Optional:    true,
						Description: "The duration, between 15 minutes and 12 hours, of the role session. Valid time units are ns, us (or µs), ms, s, h, or m.",
						Validators: []validator.String{
							framework.ValidDuration(minAssumeRoleDuration, maxAssumeRoleDuration),
						},
					},
					"external_id": externalIDAttribute(),
					"policy":      policyAttribute(),
					"policy_arns": policyARNsAttribute(),
					"role_name": schema.StringAttribute{
						Required:    true,
						Description: "Name of the IAM role to assume in the account, with its path if it has one. The role ARN is built from the account of the resource and this name.",
						Validators: []validator.String{
							stringvalidator.LengthBetween(1, 576),
							stringvalidator.RegexMatches(regexp.MustCompile(`^[\w+=,.@/\-]+$`), "must be an IAM role name, optionally with a path, not an ARN"),
						},
					},
					"session_name": sessionNameAttribute(),
					"source_identity": schema.StringAttribute{
						Optional:    true,
						Description: "Source identity specified by the principal assuming the role.",
						Validators:  sessionNameValidators(),
					},
					"tags": schema.MapAttribute{
						ElementType: types.StringType,
						Optional:    true,
						Description: "Assume role session tags.",
					},
					"transitive_tag_keys": schema.SetAttribute{
						ElementType: types.StringType,
						Optional:    true,
						Description: "Assume role session tag keys to pass to any subsequent sessions.",
					},
				},
			},
		},
		"assume_role_with_web_identity": schema.ListNestedBlock{
			Description: "Configuration of an IAM role to assume with a web identity token before making API calls.",
			Validators: []validator.List{
				listvalidator.SizeAtMost(1),
			},
			NestedObject: schema.NestedBlockObject{
				Attributes: map[string]schema.Attribute{
					"duration": schema.StringAttribute{
						Optional:    true,
						Description: "The duration, between 15 minutes and 12 hours, of the role session. Valid time units are ns, us (or µs), ms, s, h, or m.",
						Validators: []validator.String{
							framework.ValidDuration(minAssumeRoleDuration, maxAssumeRoleDuration),
						},
					},
					"policy":       policyAttribute(),
					"policy_arns":  policyARNsAttribute(),
					"role_arn":     roleARNAttribute(),
					"session_name": sessionNameAttribute(),
					"web_identity_token": schema.StringAttribute{
						Optional:  true,
						Sensitive: true,
						Validators: []validator.String{
							stringvalidator.LengthBetween(4, 20000),
							stringvalidator.ExactlyOneOf(path.MatchRelative().AtParent().AtName("web_identity_token_file")),
						},
					},
					"web_identity_token_file": schema.StringAttribute{
						Optional: true,
					},
				},
			},
		},
		"default_tags": schema.ListNestedBlock{
			DeprecationMessage: "The provider has no resources with tags. This block has no effect and will be removed.",
			Description:        "Has no effect.",
			Validators: []validator.List{
				listvalidator.SizeAtMost(1),
			},
			NestedObject: schema.NestedBlockObject{
				Attributes: map[string]schema.Attribute{
					"tags": schema.MapAttribute{
						ElementType: types.StringType,
						Optional:    true,
					},
				},
			},
		},
		"endpoints": schema.SetNestedBlock{
			Description: "Custom service endpoints.",
			NestedObject: schema.NestedBlockObject{
				Attributes: endpointsAttributes(),
			},
		},
		"ignore_tags": schema.ListNestedBlock{
			DeprecationMessage: "The provider has no resources with tags. This block has no effect and will be removed.",
			Description:        "Has no effect.",
			Validators: []validator.List{
				listvalidator.SizeAtMost(1),
			},
			NestedObject: schema.NestedBlockObject{
				Attributes: map[string]schema.Attribute{
					"keys": schema.SetAttribute{
						ElementType: types.StringType,
						Optional:    true,
					},
					"key_prefixes": schema.SetAttribute{
						ElementType: types.StringType,
						Optional:    true,
					},
				},
			},
		},
	}
}

func externalIDAttribute() schema.StringAttribute {
	return schema.StringAttribute{
		Optional:    true,
		Description: "A unique identifier that might be required when you assume a role in another account.",
		Validators: []validator.String{
			stringvalidator.LengthBetween(2, 1224),
			stringvalidator.RegexMatches(regexp.MustCompile(`^[\w+=,.@:/\-]*$`), "must contain only alphanumeric characters and +=,.@:/-_"),
		},
	}
}

func policyAttribute() schema.StringAttribute {
	return schema.StringAttribute{
		Optional:    true,
		Description: "IAM Policy JSON describing further restricting permissions for the IAM Role being assumed.",
		Validators: []validator.String{
			framework.ValidJSON(),
		},
	}
}

func policyARNsAttribute() schema.SetAttribute {
	return schema.SetAttribute{
		ElementType: types.StringType,
		Optional:    true,
		Description: "Amazon Resource Names (ARNs) of IAM Policies describing further restricting permissions for the IAM Role being assumed.",
		Validators: []validator.Set{
			setvalidator.ValueStringsAre(framework.ValidARN()),
		},
	}
}

func roleARNAttribute() schema.StringAttribute {
	return schema.StringAttribute{
		Optional:    true,
		Description: "Amazon Resource Name (ARN) of an IAM Role to assume prior to making API calls.",
		Validators: []validator.String{
			framework.ValidARN(),
		},
	}
}

func sessionNameAttribute() schema.StringAttribute {
	return schema.StringAttribute{
		Optional:    true,
		Description: "An identifier for the assumed role session.",
		Validators:  sessionNameValidators(),
	}
}

func sessionNameValidators() []validator.String {
	return []validator.String{
		stringvalidator.LengthBetween(2, 64),
		stringvalidator.RegexMatches(regexp.MustCompile(`^[\w+=,.@\-]*$`), "must contain only alphanumeric characters and +=,.@-_"),
	}
}

func endpointsAttributes() map[string]schema.Attribute {
	attributes := make(map[string]schema.Attribute)
	for _, service := range conns.Services() {
		attributes[service] = schema.StringAttribute{
			Optional:    true,
			Description: "Use this to override the default service endpoint URL",
		}
	}

	return attributes
}

type providerModel struct {
	AccessKey                      types.String `tfsdk:"access_key"`
	AllowedAccountIDs              types.Set    `tfsdk:"allowed_account_ids"`
	AssumeRole                     types.List   `tfsdk:"assume_role"`
	AssumeRoleInAccount            types.List   `tfsdk:"assume_role_in_account"`
	AssumeRoleWithWebIdentity      types.List   `tfsdk:"assume_role_with_web_identity"`
	CustomCABundle                 types.String `tfsdk:"custom_ca_bundle"`
	DefaultTags                    types.List   `tfsdk:"default_tags"`
	EC2MetadataServiceEndpoint     types.String `tfsdk:"ec2_metadata_service_endpoint"`
	EC2MetadataServiceEndpointMode types.String `tfsdk:"ec2_metadata_service_endpoint_mode"`
	Endpoints                      types.Set    `tfsdk:"endpoints"`
	ForbiddenAccountIDs            types.Set    `tfsdk:"forbidden_account_ids"`
	HTTPProxy                      types.String `tfsdk:"http_proxy"`
	IgnoreTags                     types.List   `tfsdk:"ignore_tags"`
	Insecure                       types.Bool   `tfsdk:"insecure"`
	MaxRetries                     types.Int64  `tfsdk:"max_retries"`
	Profile                        types.String `tfsdk:"profile"`
	Region                         types.String `tfsdk:"region"`
	S3ForcePathStyle               types.Bool   `tfsdk:"s3_force_path_style"`
	S3UsePathStyle                 types.Bool   `tfsdk:"s3_use_path_style"`
	SecretKey                      types.String `tfsdk:"secret_key"`
	SharedConfigFiles              types.List   `tfsdk:"shared_config_files"`
	SharedCredentialsFile          types.String `tfsdk:"shared_credentials_file"`
	SharedCredentialsFiles         types.List   `tfsdk:"shared_credentials_files"`
	SkipCredentialsValidation      types.Bool   `tfsdk:"skip_credentials_validation"`
	SkipGetEC2Platforms            types.Bool   `tfsdk:"skip_get_ec2_platforms"`
	SkipMetadataAPICheck           types.String `tfsdk:"skip_metadata_api_check"`
	SkipRegionValidation           types.Bool   `tfsdk:"skip_region_validation"`
	SkipRequestingAccountID        types.Bool   `tfsdk:"skip_requesting_account_id"`
	STSRegion                      types.String `tfsdk:"sts_region"`
	Token                          types.String `tfsdk:"token"`
	UseDualStackEndpoint           types.Bool   `tfsdk:"use_dualstack_endpoint"`
	UseFIPSEndpoint                types.Bool   `tfsdk:"use_fips_endpoint"`
}

type assumeRoleModel struct {
	Duration          types.String `tfsdk:"duration"`
	DurationSeconds   types.Int64  `tfsdk:"duration_seconds"`
	ExternalID        types.String `tfsdk:"external_id"`
	Policy            types.String `tfsdk:"policy"`
	PolicyARNs        types.Set    `tfsdk:"policy_arns"`
	RoleARN           types.String `tfsdk:"role_arn"`
	SessionName       types.String `tfsdk:"session_name"`
	SourceIdentity    types.String `tfsdk:"source_identity"`
	Tags              types.Map    `tfsdk:"tags"`
	TransitiveTagKeys types.Set    `tfsdk:"transitive_tag_keys"`
}

type assumeRoleInAccountModel struct {
	AccountIDs        types.Set    `tfsdk:"account_ids"`
	Duration          types.String `tfsdk:"duration"`
	ExternalID        types.String `tfsdk:"external_id"`
	Policy            types.String `tfsdk:"policy"`
	PolicyARNs        types.Set    `tfsdk:"policy_arns"`
	RoleName          types.String `tfsdk:"role_name"`
	SessionName       types.String `tfsdk:"session_name"`
	SourceIdentity    types.String `tfsdk:"source_identity"`
	Tags              types.Map    `tfsdk:"tags"`
	TransitiveTagKeys types.Set    `tfsdk:"transitive_tag_keys"`
}

type assumeRoleWithWebIdentityModel struct {
	Duration             types.String `tfsdk:"duration"`
	Policy               types.String `tfsdk:"policy"`
	PolicyARNs           types.Set    `tfsdk:"policy_arns"`
	RoleARN              types.String `tfsdk:"role_arn"`
	SessionName          types.String `tfsdk:"session_name"`
	WebIdentityToken     types.String `tfsdk:"web_identity_token"`
	WebIdentityTokenFile types.String `tfsdk:"web_identity_token_file"`
}

func (p *awsutilsProvider) Configure(ctx context.Context, request provider.ConfigureRequest, response *provider.ConfigureResponse) {
	requireKnown(request.Config.Raw, &response.Diagnostics)
	if response.Diagnostics.HasError() {
		return
	}

	var data providerModel
	response.Diagnostics.Append(request.Config.Get(ctx, &data)...)
	if response.Diagnostics.HasError() {
		return
	}

	config := expandConfig(ctx, &data, &response.Diagnostics)
	if response.Diagnostics.HasError() {
		return
	}
	config.TerraformVersion = request.TerraformVersion

	client, diags := config.Client(ctx)
	response.Diagnostics.Append(diags...)
	if response.Diagnostics.HasError() {
		return
	}

	response.DataSourceData = client
	response.ResourceData = client
}

// mayBeUnknown are the arguments that have no effect, so it does not matter that their value is not known yet.
var mayBeUnknown = map[string]bool{
	"default_tags":           true,
	"ignore_tags":            true,
	"s3_force_path_style":    true,
	"s3_use_path_style":      true,
	"skip_get_ec2_platforms": true,
}

// requireKnown rejects a configuration in which an argument, or anything inside it, is not known yet.
//
// During planning Terraform configures the provider with the values it has. Reading an unknown value as an
// omitted one would plan with other credentials, in another account or Region, or against another endpoint
// than the apply: an unknown role is no role, unknown account_ids are every account, an unknown region is the
// Region of the environment. The planned region and account of a resource are what the apply then acts on.
func requireKnown(raw tftypes.Value, diags *diag.Diagnostics) {
	var attributes map[string]tftypes.Value
	if err := raw.As(&attributes); err != nil {
		diags.AddError("Reading provider configuration", err.Error())
		return
	}

	names := make([]string, 0, len(attributes))
	for name := range attributes {
		names = append(names, name)
	}
	slices.Sort(names)

	for _, name := range names {
		if mayBeUnknown[name] || attributes[name].IsFullyKnown() {
			continue
		}
		diags.AddAttributeError(
			path.Root(name),
			fmt.Sprintf("Unknown %s configuration", name),
			fmt.Sprintf("Everything in %s must be known when the provider is configured. It cannot depend on a value that is only known after apply.", name),
		)
	}
}

func expandConfig(ctx context.Context, data *providerModel, diags *diag.Diagnostics) *conns.Config {
	config := &conns.Config{
		AccessKey:                      data.AccessKey.ValueString(),
		AllowedAccountIDs:              framework.ExpandStringSet(ctx, data.AllowedAccountIDs, diags),
		CustomCABundle:                 data.CustomCABundle.ValueString(),
		EC2MetadataServiceEndpoint:     data.EC2MetadataServiceEndpoint.ValueString(),
		EC2MetadataServiceEndpointMode: data.EC2MetadataServiceEndpointMode.ValueString(),
		Endpoints:                      expandEndpoints(ctx, data.Endpoints, diags),
		ForbiddenAccountIDs:            framework.ExpandStringSet(ctx, data.ForbiddenAccountIDs, diags),
		Insecure:                       data.Insecure.ValueBool(),
		MaxRetries:                     conns.DefaultMaxRetries,
		Profile:                        data.Profile.ValueString(),
		Region:                         data.Region.ValueString(),
		SecretKey:                      data.SecretKey.ValueString(),
		SharedConfigFiles:              expandStringList(ctx, data.SharedConfigFiles, diags),
		SharedCredentialsFiles:         expandStringList(ctx, data.SharedCredentialsFiles, diags),
		SkipCredsValidation:            data.SkipCredentialsValidation.ValueBool(),
		SkipRegionValidation:           data.SkipRegionValidation.ValueBool(),
		SkipRequestingAccountID:        data.SkipRequestingAccountID.ValueBool(),
		STSRegion:                      data.STSRegion.ValueString(),
		Token:                          data.Token.ValueString(),
		UseDualStackEndpoint:           data.UseDualStackEndpoint.ValueBool(),
		UseFIPSEndpoint:                data.UseFIPSEndpoint.ValueBool(),
	}

	// Zero keeps the default, as it always did.
	if v := data.MaxRetries.ValueInt64(); v != 0 {
		config.MaxRetries = int(v)
	}

	// aws-sdk-go-base tells "no proxy configured" from "proxy set to the empty string" by a nil pointer.
	if !data.HTTPProxy.IsNull() && !data.HTTPProxy.IsUnknown() {
		config.HTTPProxy = data.HTTPProxy.ValueStringPointer()
	}

	if v := data.SharedCredentialsFile.ValueString(); v != "" {
		config.SharedCredentialsFiles = []string{v}
	}

	if v := data.SkipMetadataAPICheck.ValueString(); v != "" {
		if skip, _ := strconv.ParseBool(v); skip {
			config.EC2MetadataServiceEnableState = imds.ClientDisabled
		} else {
			config.EC2MetadataServiceEnableState = imds.ClientEnabled
		}
	}

	assumeRoles := expandBlocks[assumeRoleModel](ctx, data.AssumeRole, diags)
	for i := range assumeRoles {
		if assumeRole := expandAssumeRole(ctx, &assumeRoles[i], diags); assumeRole.RoleARN != "" {
			config.AssumeRole = append(config.AssumeRole, assumeRole)
		}
	}

	accountRoles := expandBlocks[assumeRoleInAccountModel](ctx, data.AssumeRoleInAccount, diags)
	for i := range accountRoles {
		config.AccountRoles = append(config.AccountRoles, expandAssumeRoleInAccount(ctx, &accountRoles[i], diags))
	}

	if webIdentity := expandBlocks[assumeRoleWithWebIdentityModel](ctx, data.AssumeRoleWithWebIdentity, diags); len(webIdentity) > 0 {
		config.AssumeRoleWithWebIdentity = expandAssumeRoleWithWebIdentity(ctx, &webIdentity[0], diags)
	}

	return config
}

func expandAssumeRole(ctx context.Context, data *assumeRoleModel, diags *diag.Diagnostics) awsbase.AssumeRole {
	assumeRole := awsbase.AssumeRole{
		ExternalID:        data.ExternalID.ValueString(),
		Policy:            data.Policy.ValueString(),
		PolicyARNs:        framework.ExpandStringSet(ctx, data.PolicyARNs, diags),
		RoleARN:           data.RoleARN.ValueString(),
		SessionName:       data.SessionName.ValueString(),
		SourceIdentity:    data.SourceIdentity.ValueString(),
		TransitiveTagKeys: framework.ExpandStringSet(ctx, data.TransitiveTagKeys, diags),
	}

	// The value passed validation, so it parses.
	if v := data.Duration.ValueString(); v != "" {
		assumeRole.Duration, _ = time.ParseDuration(v)
	} else if v := data.DurationSeconds.ValueInt64(); v != 0 {
		assumeRole.Duration = time.Duration(v) * time.Second
	}

	if !data.Tags.IsNull() && !data.Tags.IsUnknown() {
		diags.Append(data.Tags.ElementsAs(ctx, &assumeRole.Tags, false)...)
	}

	return assumeRole
}

func expandAssumeRoleInAccount(ctx context.Context, data *assumeRoleInAccountModel, diags *diag.Diagnostics) conns.AccountRole {
	role := conns.AccountRole{
		AccountIDs: framework.ExpandStringSet(ctx, data.AccountIDs, diags),
		RoleName:   data.RoleName.ValueString(),
	}
	role.AssumeRole = expandAssumeRole(ctx, &assumeRoleModel{
		Duration:          data.Duration,
		ExternalID:        data.ExternalID,
		Policy:            data.Policy,
		PolicyARNs:        data.PolicyARNs,
		SessionName:       data.SessionName,
		SourceIdentity:    data.SourceIdentity,
		Tags:              data.Tags,
		TransitiveTagKeys: data.TransitiveTagKeys,
	}, diags)

	return role
}

func expandAssumeRoleWithWebIdentity(ctx context.Context, data *assumeRoleWithWebIdentityModel, diags *diag.Diagnostics) *awsbase.AssumeRoleWithWebIdentity {
	assumeRole := &awsbase.AssumeRoleWithWebIdentity{
		Policy:               data.Policy.ValueString(),
		PolicyARNs:           framework.ExpandStringSet(ctx, data.PolicyARNs, diags),
		RoleARN:              data.RoleARN.ValueString(),
		SessionName:          data.SessionName.ValueString(),
		WebIdentityToken:     data.WebIdentityToken.ValueString(),
		WebIdentityTokenFile: data.WebIdentityTokenFile.ValueString(),
	}

	if v := data.Duration.ValueString(); v != "" {
		assumeRole.Duration, _ = time.ParseDuration(v)
	}

	return assumeRole
}

// expandBlocks returns the blocks of a list.
func expandBlocks[T any](ctx context.Context, list types.List, diags *diag.Diagnostics) []T {
	if list.IsNull() || list.IsUnknown() {
		return nil
	}

	var blocks []T
	diags.Append(list.ElementsAs(ctx, &blocks, false)...)

	return blocks
}

// legacyEndpointEnvVars are the endpoint environment variables that predate AWS_ENDPOINT_URL_<SERVICE>,
// in order of precedence.
var legacyEndpointEnvVars = map[string][]string{
	conns.EC2: {"TF_AWS_EC2_ENDPOINT", "AWS_EC2_ENDPOINT"},
	conns.IAM: {"TF_AWS_IAM_ENDPOINT", "AWS_IAM_ENDPOINT"},
	conns.STS: {"TF_AWS_STS_ENDPOINT", "AWS_STS_ENDPOINT"},
}

// expandEndpoints merges the `endpoints` blocks. The first block that sets a service wins.
// A service without one takes its legacy environment variable, if set.
// AWS_ENDPOINT_URL and AWS_ENDPOINT_URL_<SERVICE> are handled by the AWS SDK.
func expandEndpoints(ctx context.Context, set types.Set, diags *diag.Diagnostics) map[string]string {
	endpoints := make(map[string]string)

	var blocks []types.Object
	if !set.IsNull() {
		diags.Append(set.ElementsAs(ctx, &blocks, false)...)
	}

	defer func() {
		for service, names := range legacyEndpointEnvVars {
			for _, name := range names {
				if v := os.Getenv(name); v != "" && endpoints[service] == "" {
					endpoints[service] = v
				}
			}
		}
	}()

	for _, block := range blocks {
		for service, value := range block.Attributes() {
			v, ok := value.(types.String)
			if !ok || v.ValueString() == "" {
				continue
			}
			if _, ok := endpoints[service]; !ok {
				endpoints[service] = v.ValueString()
			}
		}
	}

	return endpoints
}

func expandStringList(ctx context.Context, list types.List, diags *diag.Diagnostics) []string {
	if list.IsNull() || list.IsUnknown() {
		return nil
	}

	var v []string
	diags.Append(list.ElementsAs(ctx, &v, false)...)

	return v
}

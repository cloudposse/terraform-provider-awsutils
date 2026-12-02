// Package conns configures the AWS SDK and hands out API clients.
package conns

import (
	"context"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/feature/ec2/imds"
	awsbase "github.com/hashicorp/aws-sdk-go-base/v2"
	basediag "github.com/hashicorp/aws-sdk-go-base/v2/diag"
	"github.com/hashicorp/aws-sdk-go-base/v2/endpoints"
	"github.com/hashicorp/aws-sdk-go-base/v2/logging"
	basevalidation "github.com/hashicorp/aws-sdk-go-base/v2/validation"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-log/tflog"

	"github.com/cloudposse/terraform-provider-awsutils/version"
)

const (
	// DefaultMaxRetries is the number of attempts of an API request when max_retries is not set.
	DefaultMaxRetries = 25

	maxBackoff = 300 * time.Second
)

// Service keys of the provider's `endpoints` block.
const (
	EC2         = "ec2"
	GuardDuty   = "guardduty"
	IAM         = "iam"
	Macie2      = "macie2"
	SecurityHub = "securityhub"
	STS         = "sts"
)

// Services returns the service keys of the provider's `endpoints` block.
func Services() []string {
	return []string{EC2, GuardDuty, IAM, Macie2, SecurityHub, STS}
}

// Config is the provider configuration.
type Config struct {
	AccessKey                      string
	AccountRoles                   []AccountRole
	AllowedAccountIDs              []string
	AssumeRole                     []awsbase.AssumeRole
	AssumeRoleWithWebIdentity      *awsbase.AssumeRoleWithWebIdentity
	CustomCABundle                 string
	EC2MetadataServiceEnableState  imds.ClientEnableState
	EC2MetadataServiceEndpoint     string
	EC2MetadataServiceEndpointMode string
	Endpoints                      map[string]string
	ForbiddenAccountIDs            []string
	HTTPProxy                      *string
	Insecure                       bool
	MaxRetries                     int
	Profile                        string
	Region                         string
	SecretKey                      string
	SharedConfigFiles              []string
	SharedCredentialsFiles         []string
	SkipCredsValidation            bool
	SkipRegionValidation           bool
	SkipRequestingAccountID        bool
	STSRegion                      string
	TerraformVersion               string
	Token                          string
	UseDualStackEndpoint           bool
	UseFIPSEndpoint                bool
}

// appendDiags adds the diagnostics of aws-sdk-go-base, keeping warnings as warnings.
func appendDiags(diags *diag.Diagnostics, awsDiags basediag.Diagnostics, prefix string) {
	for _, d := range awsDiags {
		if d.Severity() == basediag.SeverityWarning {
			diags.AddWarning(prefix+d.Summary(), d.Detail())
		} else {
			diags.AddError(prefix+d.Summary(), d.Detail())
		}
	}
}

// Client resolves the credentials and Region of the configuration and returns the client that resources use.
func (c *Config) Client(ctx context.Context) (*AWSClient, diag.Diagnostics) {
	var diags diag.Diagnostics

	ctx, logger := logging.NewTfLogger(ctx)

	awsbaseConfig := awsbase.Config{
		AccessKey:         c.AccessKey,
		AllowedAccountIds: c.AllowedAccountIDs,
		APNInfo: &awsbase.APNInfo{
			PartnerName: "HashiCorp",
			Products: []awsbase.UserAgentProduct{
				{Name: "Terraform", Version: c.TerraformVersion, Comment: "+https://www.terraform.io"},
				{Name: "terraform-provider-awsutils", Version: version.ProviderVersion, Comment: "+https://registry.terraform.io/providers/cloudposse/awsutils"},
			},
		},
		AssumeRole:                     c.AssumeRole,
		AssumeRoleWithWebIdentity:      c.AssumeRoleWithWebIdentity,
		CallerDocumentationURL:         "https://registry.terraform.io/providers/cloudposse/awsutils",
		CallerName:                     "Terraform AWS Utils Provider",
		CustomCABundle:                 c.CustomCABundle,
		EC2MetadataServiceEnableState:  c.EC2MetadataServiceEnableState,
		EC2MetadataServiceEndpoint:     c.EC2MetadataServiceEndpoint,
		EC2MetadataServiceEndpointMode: c.EC2MetadataServiceEndpointMode,
		ForbiddenAccountIds:            c.ForbiddenAccountIDs,
		HTTPProxy:                      c.HTTPProxy,
		HTTPProxyMode:                  awsbase.HTTPProxyModeLegacy,
		IamEndpoint:                    c.Endpoints[IAM],
		Insecure:                       c.Insecure,
		Logger:                         logger,
		MaxBackoff:                     maxBackoff,
		MaxRetries:                     c.MaxRetries,
		Profile:                        c.Profile,
		Region:                         c.Region,
		SecretKey:                      c.SecretKey,
		SharedConfigFiles:              c.SharedConfigFiles,
		SharedCredentialsFiles:         c.SharedCredentialsFiles,
		SkipRequestingAccountId:        c.SkipRequestingAccountID,
		StsEndpoint:                    c.Endpoints[STS],
		StsRegion:                      c.STSRegion,
		Token:                          c.Token,
		UseDualStackEndpoint:           c.UseDualStackEndpoint,
		UseFIPSEndpoint:                c.UseFIPSEndpoint,
	}

	// Credentials are validated once, by GetAwsAccountIDAndPartition below.
	awsbaseConfig.SkipCredsValidation = true

	tflog.Debug(ctx, "Configuring Terraform AWS Utils Provider")
	ctx, cfg, awsDiags := awsbase.GetAwsConfig(ctx, &awsbaseConfig)
	appendDiags(&diags, awsDiags, "")
	if diags.HasError() {
		return nil, diags
	}

	if !c.SkipRegionValidation {
		if err := basevalidation.SupportedRegion(cfg.Region); err != nil {
			diags.AddError("Invalid AWS Region", err.Error())
			return nil, diags
		}
	}

	awsbaseConfig.SkipCredsValidation = c.SkipCredsValidation

	tflog.Debug(ctx, "Retrieving AWS account details")
	accountID, partitionID, awsDiags := awsbase.GetAwsAccountIDAndPartition(ctx, cfg, &awsbaseConfig)
	appendDiags(&diags, awsDiags, "Retrieving AWS account details: ")
	if diags.HasError() {
		return nil, diags
	}

	if accountID == "" && !c.SkipRequestingAccountID {
		diags.AddWarning(
			"AWS account ID not found for provider",
			"The provider could not determine the AWS account ID of its credentials.",
		)
	}

	if err := awsbaseConfig.VerifyAccountIDAllowed(accountID); err != nil {
		diags.AddError("AWS account not allowed", err.Error())
		return nil, diags
	}

	roles, err := accountRoles(c.AccountRoles)
	if err != nil {
		diags.AddError("Invalid assume_role_in_account configuration", err.Error())
		return nil, diags
	}

	client := &AWSClient{
		accountConfigs:       make(map[string]*aws.Config),
		accountID:            accountID,
		accountRoles:         roles,
		awsConfig:            &cfg,
		awsbaseConfig:        &awsbaseConfig,
		clients:              make(map[string]any),
		endpoints:            c.Endpoints,
		region:               cfg.Region,
		skipRegionValidation: c.SkipRegionValidation,
		stsRegion:            c.STSRegion,
	}

	partitions := endpoints.DefaultPartitions()
	for _, partition := range partitions {
		if partition.ID() == partitionID {
			client.partition = partition
		}
	}
	if client.partition.ID() == "" {
		if partition, ok := endpoints.PartitionForRegion(partitions, cfg.Region); ok {
			client.partition = partition
		}
	}

	return client, diags
}

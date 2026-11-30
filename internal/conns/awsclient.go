package conns

import (
	"context"
	"sync"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/ec2"
	"github.com/aws/aws-sdk-go-v2/service/guardduty"
	"github.com/aws/aws-sdk-go-v2/service/iam"
	"github.com/aws/aws-sdk-go-v2/service/macie2"
	"github.com/aws/aws-sdk-go-v2/service/securityhub"
	"github.com/aws/aws-sdk-go-v2/service/sts"
	awsbase "github.com/hashicorp/aws-sdk-go-base/v2"
	"github.com/hashicorp/aws-sdk-go-base/v2/endpoints"
)

// AWSClient is the configured provider: its identity and its API clients.
type AWSClient struct {
	accountID            string
	accountRoles         map[string]*AccountRole
	awsConfig            *aws.Config
	awsbaseConfig        *awsbase.Config
	endpoints            map[string]string
	partition            endpoints.Partition
	region               string
	skipRegionValidation bool
	stsRegion            string

	// lock guards clients, which is keyed by service, Region and account.
	lock    sync.Mutex
	clients map[string]any

	// accountLock guards accountConfigs, which is keyed by account.
	accountLock    sync.Mutex
	accountConfigs map[string]*aws.Config
}

// AccountID returns the AWS account of the provider's credentials.
// It is empty when the provider is configured not to request it.
func (c *AWSClient) AccountID() string {
	return c.accountID
}

// Partition returns the AWS partition of the provider's credentials.
func (c *AWSClient) Partition() string {
	return c.partition.ID()
}

// Region returns the provider's Region.
func (c *AWSClient) Region() string {
	return c.region
}

// client returns the cached API client of a service in a scope, creating it on first use.
func client[T any](_ context.Context, c *AWSClient, service string, scope Scope, newClient func(cfg aws.Config) T) (T, error) {
	var zero T

	scope = c.Scope(scope.Region, scope.Account)
	if err := c.ValidateScope(scope); err != nil {
		return zero, err
	}

	cfg, accountKey, err := c.effectiveConfig(scope.Account)
	if err != nil {
		return zero, err
	}

	key := service + "|" + scope.Region + "|" + accountKey

	c.lock.Lock()
	defer c.lock.Unlock()

	if v, ok := c.clients[key]; ok {
		return v.(T), nil
	}

	regional := cfg.Copy()
	regional.Region = scope.Region

	v := newClient(regional)
	c.clients[key] = v

	return v, nil
}

// setEndpoint applies the custom endpoint configured for a service, if any.
// Without one it leaves what the SDK resolved, from AWS_ENDPOINT_URL_<SERVICE> for example.
func (c *AWSClient) setEndpoint(baseEndpoint **string, service string) {
	if v := c.endpoints[service]; v != "" {
		*baseEndpoint = aws.String(v)
	}
}

// EC2Client returns the Amazon EC2 client of a scope.
func (c *AWSClient) EC2Client(ctx context.Context, scope Scope) (*ec2.Client, error) {
	return client(ctx, c, EC2, scope, func(cfg aws.Config) *ec2.Client {
		return ec2.NewFromConfig(cfg, func(o *ec2.Options) {
			c.setEndpoint(&o.BaseEndpoint, EC2)
		})
	})
}

// GuardDutyClient returns the Amazon GuardDuty client of a scope.
func (c *AWSClient) GuardDutyClient(ctx context.Context, scope Scope) (*guardduty.Client, error) {
	return client(ctx, c, GuardDuty, scope, func(cfg aws.Config) *guardduty.Client {
		return guardduty.NewFromConfig(cfg, func(o *guardduty.Options) {
			c.setEndpoint(&o.BaseEndpoint, GuardDuty)
		})
	})
}

// IAMClient returns the AWS IAM client of a scope.
func (c *AWSClient) IAMClient(ctx context.Context, scope Scope) (*iam.Client, error) {
	return client(ctx, c, IAM, scope, func(cfg aws.Config) *iam.Client {
		return iam.NewFromConfig(cfg, func(o *iam.Options) {
			c.setEndpoint(&o.BaseEndpoint, IAM)
		})
	})
}

// Macie2Client returns the Amazon Macie client of a scope.
func (c *AWSClient) Macie2Client(ctx context.Context, scope Scope) (*macie2.Client, error) {
	return client(ctx, c, Macie2, scope, func(cfg aws.Config) *macie2.Client {
		return macie2.NewFromConfig(cfg, func(o *macie2.Options) {
			c.setEndpoint(&o.BaseEndpoint, Macie2)
		})
	})
}

// SecurityHubClient returns the AWS Security Hub client of a scope.
func (c *AWSClient) SecurityHubClient(ctx context.Context, scope Scope) (*securityhub.Client, error) {
	return client(ctx, c, SecurityHub, scope, func(cfg aws.Config) *securityhub.Client {
		return securityhub.NewFromConfig(cfg, func(o *securityhub.Options) {
			c.setEndpoint(&o.BaseEndpoint, SecurityHub)
		})
	})
}

// STSClient returns the AWS STS client of a scope.
// In the provider's own Region it honors the provider's sts_region.
func (c *AWSClient) STSClient(ctx context.Context, scope Scope) (*sts.Client, error) {
	return client(ctx, c, STS, scope, c.newSTSClient)
}

func (c *AWSClient) newSTSClient(cfg aws.Config) *sts.Client {
	return sts.NewFromConfig(cfg, func(o *sts.Options) {
		c.setEndpoint(&o.BaseEndpoint, STS)
		if c.stsRegion != "" && cfg.Region == c.region {
			o.Region = c.stsRegion
		}
	})
}

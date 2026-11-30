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
	accountID     string
	awsConfig     *aws.Config
	awsbaseConfig *awsbase.Config
	endpoints     map[string]string
	partition     endpoints.Partition
	region        string
	stsRegion     string

	lock    sync.Mutex
	clients map[string]any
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

// client returns the cached API client of a service, creating it on first use.
func client[T any](c *AWSClient, service string, newClient func(cfg aws.Config) T) T {
	c.lock.Lock()
	defer c.lock.Unlock()

	if v, ok := c.clients[service]; ok {
		return v.(T)
	}

	v := newClient(c.awsConfig.Copy())
	c.clients[service] = v

	return v
}

// endpoint returns the custom endpoint configured for a service, if any.
func (c *AWSClient) endpoint(service string) *string {
	if v := c.endpoints[service]; v != "" {
		return aws.String(v)
	}
	return nil
}

// EC2Client returns the Amazon EC2 client.
func (c *AWSClient) EC2Client(_ context.Context) *ec2.Client {
	return client(c, EC2, func(cfg aws.Config) *ec2.Client {
		return ec2.NewFromConfig(cfg, func(o *ec2.Options) {
			o.BaseEndpoint = c.endpoint(EC2)
		})
	})
}

// GuardDutyClient returns the Amazon GuardDuty client.
func (c *AWSClient) GuardDutyClient(_ context.Context) *guardduty.Client {
	return client(c, GuardDuty, func(cfg aws.Config) *guardduty.Client {
		return guardduty.NewFromConfig(cfg, func(o *guardduty.Options) {
			o.BaseEndpoint = c.endpoint(GuardDuty)
		})
	})
}

// IAMClient returns the AWS IAM client.
func (c *AWSClient) IAMClient(_ context.Context) *iam.Client {
	return client(c, IAM, func(cfg aws.Config) *iam.Client {
		return iam.NewFromConfig(cfg, func(o *iam.Options) {
			o.BaseEndpoint = c.endpoint(IAM)
		})
	})
}

// Macie2Client returns the Amazon Macie client.
func (c *AWSClient) Macie2Client(_ context.Context) *macie2.Client {
	return client(c, Macie2, func(cfg aws.Config) *macie2.Client {
		return macie2.NewFromConfig(cfg, func(o *macie2.Options) {
			o.BaseEndpoint = c.endpoint(Macie2)
		})
	})
}

// SecurityHubClient returns the AWS Security Hub client.
func (c *AWSClient) SecurityHubClient(_ context.Context) *securityhub.Client {
	return client(c, SecurityHub, func(cfg aws.Config) *securityhub.Client {
		return securityhub.NewFromConfig(cfg, func(o *securityhub.Options) {
			o.BaseEndpoint = c.endpoint(SecurityHub)
		})
	})
}

// STSClient returns the AWS STS client. It honors the provider's sts_region.
func (c *AWSClient) STSClient(_ context.Context) *sts.Client {
	return client(c, STS, func(cfg aws.Config) *sts.Client {
		return sts.NewFromConfig(cfg, func(o *sts.Options) {
			o.BaseEndpoint = c.endpoint(STS)
			if c.stsRegion != "" {
				o.Region = c.stsRegion
			}
		})
	})
}

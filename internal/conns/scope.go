package conns

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strings"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/aws/arn"
	"github.com/aws/aws-sdk-go-v2/credentials/stscreds"
	ststypes "github.com/aws/aws-sdk-go-v2/service/sts/types"
	awsbase "github.com/hashicorp/aws-sdk-go-base/v2"
	"github.com/hashicorp/aws-sdk-go-base/v2/endpoints"
	basevalidation "github.com/hashicorp/aws-sdk-go-base/v2/validation"
)

var (
	accountIDRegexp = regexp.MustCompile(`^\d{12}$`)
	regionRegexp    = regexp.MustCompile(`^[a-z]{2,4}(-[a-z]+)+-\d{1,2}$`)
)

// IsAccountID reports whether s has the form of an AWS account ID.
func IsAccountID(s string) bool {
	return accountIDRegexp.MatchString(s)
}

// IsRegion reports whether s has the form of an AWS Region name.
func IsRegion(s string) bool {
	return regionRegexp.MatchString(s)
}

// Scope is where an operation runs: a Region of an AWS account.
type Scope struct {
	Region  string
	Account string
}

// Scope returns the scope of a resource's `region` and `account`.
// An empty value stands for the provider's own Region or account.
func (c *AWSClient) Scope(region, account string) Scope {
	if region == "" {
		region = c.region
	}
	if account == "" {
		account = c.accountID
	}

	return Scope{Region: region, Account: account}
}

// AccountRole is a provider-level assume_role_in_account block:
// the IAM role the provider assumes, from its own credentials, for resources in other AWS accounts.
type AccountRole struct {
	awsbase.AssumeRole          // RoleARN is not used: the ARN is built from the resource's account and RoleName.
	AccountIDs         []string // The accounts the block applies to. Empty for the block that applies to every other account.
	RoleName           string
}

// accountRoles indexes assume_role_in_account blocks by account ID.
// The block that names no accounts is indexed under the empty string.
func accountRoles(blocks []AccountRole) (map[string]*AccountRole, error) {
	m := make(map[string]*AccountRole, len(blocks))
	for i := range blocks {
		accountIDs := blocks[i].AccountIDs
		if len(accountIDs) == 0 {
			accountIDs = []string{""}
		}
		for _, accountID := range accountIDs {
			if _, ok := m[accountID]; ok {
				if accountID == "" {
					return nil, errors.New("only one assume_role_in_account block may omit account_ids")
				}
				return nil, fmt.Errorf("account (%s) is in more than one assume_role_in_account block", accountID)
			}
			m[accountID] = &blocks[i]
		}
	}

	return m, nil
}

func (c *AWSClient) accountRole(accountID string) *AccountRole {
	if v, ok := c.accountRoles[accountID]; ok {
		return v
	}
	return c.accountRoles[""]
}

// isOtherAccount reports whether an account is not the account of the provider's credentials.
func (c *AWSClient) isOtherAccount(accountID string) bool {
	return accountID != "" && accountID != c.accountID
}

// ValidateScope verifies that the provider can operate in a scope:
// the Region is one of the provider's partition, and for another account,
// the provider configuration allows the account and has a role to assume in it.
func (c *AWSClient) ValidateScope(scope Scope) error {
	if scope.Region != c.region && scope.Region != "" && !c.skipRegionValidation {
		if err := basevalidation.SupportedRegion(scope.Region); err != nil {
			return fmt.Errorf("region (%s): %w", scope.Region, err)
		}
		if partition, ok := endpoints.PartitionForRegion(endpoints.DefaultPartitions(), scope.Region); ok && partition.ID() != c.partition.ID() {
			return fmt.Errorf("region (%s) is in partition %q, the provider is configured for partition %q", scope.Region, partition.ID(), c.partition.ID())
		}
	}

	if !c.isOtherAccount(scope.Account) {
		return nil
	}

	if c.accountID == "" {
		return fmt.Errorf("account (%s): the provider does not know the account of its own credentials, so it cannot tell another account from it: remove skip_requesting_account_id from the provider configuration", scope.Account)
	}
	if err := c.awsbaseConfig.VerifyAccountIDAllowed(scope.Account); err != nil {
		return fmt.Errorf("account (%s): %w", scope.Account, err)
	}
	if c.accountRole(scope.Account) == nil {
		return fmt.Errorf("account (%s) is not the provider's account and no assume_role_in_account block in the provider configuration applies to it", scope.Account)
	}

	return nil
}

// effectiveConfig returns the AWS configuration for an account and the key its API clients are cached under.
// The key is empty for the provider's own account.
//
// For another account the credentials come from assuming that account's role.
// There is no fallback to the provider's credentials: that would silently operate in the wrong account.
func (c *AWSClient) effectiveConfig(ctx context.Context, accountID string) (*aws.Config, string, error) {
	if !c.isOtherAccount(accountID) {
		return c.awsConfig, "", nil
	}

	if err := c.ValidateScope(Scope{Account: accountID}); err != nil {
		return nil, "", err
	}

	c.accountLock.Lock()
	defer c.accountLock.Unlock()

	if cfg, ok := c.accountConfigs[accountID]; ok {
		return cfg, accountID, nil
	}

	role := c.accountRole(accountID)

	roleARN := arn.ARN{
		Partition: c.partition.ID(),
		Service:   "iam",
		AccountID: accountID,
		Resource:  "role/" + strings.TrimPrefix(role.RoleName, "/"),
	}.String()

	// The role is assumed from the provider's own account and Region, with its STS endpoint and sts_region.
	stsClient := c.newSTSClient(c.awsConfig.Copy())

	cfg := c.awsConfig.Copy()
	cfg.Credentials = aws.NewCredentialsCache(stscreds.NewAssumeRoleProvider(stsClient, roleARN, func(o *stscreds.AssumeRoleOptions) {
		if role.SessionName != "" {
			o.RoleSessionName = role.SessionName
		}
		if role.Duration != 0 {
			o.Duration = role.Duration
		}
		if role.ExternalID != "" {
			o.ExternalID = aws.String(role.ExternalID)
		}
		if role.Policy != "" {
			o.Policy = aws.String(role.Policy)
		}
		for _, v := range role.PolicyARNs {
			o.PolicyARNs = append(o.PolicyARNs, ststypes.PolicyDescriptorType{Arn: aws.String(v)})
		}
		for k, v := range role.Tags {
			o.Tags = append(o.Tags, ststypes.Tag{Key: aws.String(k), Value: aws.String(v)})
		}
		o.TransitiveTagKeys = role.TransitiveTagKeys
		if role.SourceIdentity != "" {
			o.SourceIdentity = aws.String(role.SourceIdentity)
		}
	}))

	c.accountConfigs[accountID] = &cfg

	return &cfg, accountID, nil
}

// ParseImportID splits an import ID into the ID and the scope it names.
// An import ID optionally ends with "@<account ID>" and "@<region>", in either order.
func ParseImportID(importID string) (string, Scope) {
	var scope Scope

	id := importID
	for {
		i := strings.LastIndex(id, "@")
		if i <= 0 {
			break
		}

		suffix := id[i+1:]
		switch {
		case scope.Account == "" && IsAccountID(suffix):
			scope.Account = suffix
		case scope.Region == "" && IsRegion(suffix):
			scope.Region = suffix
		default:
			return id, scope
		}

		id = id[:i]
	}

	return id, scope
}

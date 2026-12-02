package provider_test

import (
	"context"
	"fmt"
	"path/filepath"
	"regexp"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/providerserver"
	"github.com/hashicorp/terraform-plugin-go/tfprotov6"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"

	"github.com/cloudposse/terraform-provider-awsutils/internal/acctest"
	"github.com/cloudposse/terraform-provider-awsutils/internal/provider"
)

const (
	providerRegion = "eu-central-1"
	otherRegion    = "eu-west-1"
	otherAccount   = "222222222222"
	thirdAccount   = "333333333333"
)

var protoV6ProviderFactories = map[string]func() (tfprotov6.ProviderServer, error){
	"awsutils": providerserver.NewProtocol6WithError(provider.New("test")()),
}

// isolate keeps the credentials and configuration of the machine out of a test.
func isolate(t *testing.T) {
	t.Helper()

	empty := filepath.Join(t.TempDir(), "empty")
	t.Setenv("AWS_CONFIG_FILE", empty)
	t.Setenv("AWS_SHARED_CREDENTIALS_FILE", empty)
	for _, name := range []string{
		"AWS_PROFILE", "AWS_DEFAULT_PROFILE", "AWS_REGION", "AWS_DEFAULT_REGION",
		"AWS_ACCESS_KEY_ID", "AWS_SECRET_ACCESS_KEY", "AWS_SESSION_TOKEN",
		"AWS_ROLE_ARN", "AWS_WEB_IDENTITY_TOKEN_FILE", "AWS_ENDPOINT_URL",
		"AWS_ENDPOINT_URL_EC2", "AWS_ENDPOINT_URL_IAM", "AWS_ENDPOINT_URL_STS",
		"TF_AWS_EC2_ENDPOINT", "TF_AWS_IAM_ENDPOINT", "TF_AWS_STS_ENDPOINT",
		"AWS_EC2_ENDPOINT", "AWS_IAM_ENDPOINT", "AWS_STS_ENDPOINT",
		"AWS_ENDPOINT_URL_GUARDDUTY", "AWS_ENDPOINT_URL_MACIE2", "AWS_ENDPOINT_URL_SECURITYHUB",
		"AWS_IGNORE_CONFIGURED_ENDPOINT_URLS", "AWS_USE_FIPS_ENDPOINT", "AWS_USE_DUALSTACK_ENDPOINT",
		"AWS_STS_REGIONAL_ENDPOINTS", "AWS_CA_BUNDLE", "AWS_MAX_ATTEMPTS", "AWS_RETRY_MODE",
		"AWS_EC2_METADATA_SERVICE_ENDPOINT", "AWS_EC2_METADATA_SERVICE_ENDPOINT_MODE",
		"AWS_CONTAINER_CREDENTIALS_RELATIVE_URI", "AWS_CONTAINER_CREDENTIALS_FULL_URI",
		"HTTP_PROXY", "HTTPS_PROXY", "NO_PROXY", "http_proxy", "https_proxy", "no_proxy",
	} {
		t.Setenv(name, "")
	}
}

// providerConfig returns a provider configuration that talks to the fake AWS API.
func providerConfig(aws *acctest.MockAWS, extra string) string {
	return fmt.Sprintf(`
provider "awsutils" {
  region                  = %[1]q
  access_key              = %[2]q
  secret_key              = "secret"
  skip_metadata_api_check = true
  max_retries             = 1

  endpoints {
    ec2 = %[3]q
    iam = %[3]q
    sts = %[3]q
  }
%[4]s
}
`, providerRegion, acctest.ProviderAccessKey, aws.URL, extra)
}

const assumeAnyAccount = `
  assume_role_in_account {
    role_name = "terraform"
  }
`

func TestProvider_schema(t *testing.T) {
	t.Parallel()

	server, err := protoV6ProviderFactories["awsutils"]()
	if err != nil {
		t.Fatal(err)
	}

	response, err := server.GetProviderSchema(context.Background(), &tfprotov6.GetProviderSchemaRequest{})
	if err != nil {
		t.Fatal(err)
	}
	for _, diagnostic := range response.Diagnostics {
		t.Errorf("%s: %s", diagnostic.Summary, diagnostic.Detail)
	}

	for _, name := range []string{
		"awsutils_default_vpc_deletion",
		"awsutils_expiring_iam_access_key",
		"awsutils_guardduty_organization_settings",
		"awsutils_macie2_organization_settings",
		"awsutils_security_hub_control_disablement",
		"awsutils_security_hub_organization_settings",
	} {
		if _, ok := response.ResourceSchemas[name]; !ok {
			t.Errorf("resource %s is not registered", name)
		}
	}
	for _, name := range []string{
		"awsutils_arn",
		"awsutils_caller_identity",
		"awsutils_ec2_client_vpn_export_client_config",
	} {
		if _, ok := response.DataSourceSchemas[name]; !ok {
			t.Errorf("data source %s is not registered", name)
		}
	}
}

// A resource that sets neither argument is in the provider's Region and account, and the state says so.
func TestScope_default(t *testing.T) {
	isolate(t)
	aws := acctest.NewMockAWS(t)
	vpcID := aws.AddDefaultVPC(acctest.ProviderAccount, providerRegion)

	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: protoV6ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config: providerConfig(aws, "") + `resource "awsutils_default_vpc_deletion" "test" {}`,
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("awsutils_default_vpc_deletion.test", "id", vpcID),
					resource.TestCheckResourceAttr("awsutils_default_vpc_deletion.test", "region", providerRegion),
					resource.TestCheckResourceAttr("awsutils_default_vpc_deletion.test", "account", acctest.ProviderAccount),
					func(*terraform.State) error {
						if aws.HasDefaultVPC(acctest.ProviderAccount, providerRegion) {
							return fmt.Errorf("the default VPC still exists")
						}
						if calls := aws.Calls("AssumeRole"); len(calls) != 0 {
							return fmt.Errorf("unexpected AssumeRole calls: %v", calls)
						}
						return nil
					},
				),
			},
			{
				// Setting the arguments to where the resource already is changes nothing.
				Config: providerConfig(aws, "") + fmt.Sprintf(`
resource "awsutils_default_vpc_deletion" "test" {
  region  = %q
  account = %q
}`, providerRegion, acctest.ProviderAccount),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
				},
			},
		},
	})
}

// A resource in another Region and account is managed there, with the credentials of the assumed role.
func TestScope_otherRegionAndAccount(t *testing.T) {
	isolate(t)
	aws := acctest.NewMockAWS(t)
	vpcID := aws.AddDefaultVPC(otherAccount, otherRegion)
	aws.AddDefaultVPC(acctest.ProviderAccount, providerRegion)
	aws.AddDefaultVPC(acctest.ProviderAccount, otherRegion)
	aws.AddDefaultVPC(otherAccount, providerRegion)

	config := func(region, account string) string {
		return providerConfig(aws, assumeAnyAccount) + fmt.Sprintf(`
resource "awsutils_default_vpc_deletion" "test" {
  count   = 2
  region  = %q
  account = %q
}

data "awsutils_caller_identity" "test" {
  account = %q
}`, region, account, account)
	}

	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: protoV6ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config: config(otherRegion, otherAccount),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("awsutils_default_vpc_deletion.test.0", "region", otherRegion),
					resource.TestCheckResourceAttr("awsutils_default_vpc_deletion.test.0", "account", otherAccount),
					resource.TestCheckResourceAttr("data.awsutils_caller_identity.test", "account_id", otherAccount),
					resource.TestCheckResourceAttr("data.awsutils_caller_identity.test", "eks_role_arn", "arn:aws:iam::"+otherAccount+":role/terraform"),
					func(*terraform.State) error {
						if aws.HasDefaultVPC(otherAccount, otherRegion) {
							return fmt.Errorf("the default VPC %s still exists", vpcID)
						}
						// Nothing else was touched.
						for _, at := range [][2]string{{acctest.ProviderAccount, providerRegion}, {acctest.ProviderAccount, otherRegion}, {otherAccount, providerRegion}} {
							if !aws.HasDefaultVPC(at[0], at[1]) {
								return fmt.Errorf("the default VPC of %s in %s was deleted", at[0], at[1])
							}
						}
						for _, call := range aws.Calls("DeleteVpc") {
							if call.Account != otherAccount || call.Region != otherRegion {
								return fmt.Errorf("DeleteVpc ran in %s/%s", call.Account, call.Region)
							}
						}
						// The role is assumed from the provider's own account and Region,
						// once per configured provider, however many resources, Regions and services use the account.
						// Terraform configures the provider for each command, and each time validates its credentials.
						configured := 0
						for _, call := range aws.Calls("GetCallerIdentity") {
							if call.Account == acctest.ProviderAccount {
								configured++
							}
						}
						calls := aws.Calls("AssumeRole")
						if len(calls) == 0 || len(calls) > configured {
							return fmt.Errorf("%d AssumeRole calls for %d provider configurations", len(calls), configured)
						}
						for _, call := range calls {
							if want := "arn:aws:iam::" + otherAccount + ":role/terraform"; call.RoleARN != want {
								return fmt.Errorf("assumed %s, want %s", call.RoleARN, want)
							}
							if call.Account != acctest.ProviderAccount || call.Region != providerRegion {
								return fmt.Errorf("AssumeRole ran in %s/%s", call.Account, call.Region)
							}
						}
						return nil
					},
				),
			},
			{
				// A change of account replaces the resource.
				Config: config(otherRegion, thirdAccount),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction("awsutils_default_vpc_deletion.test[0]", plancheck.ResourceActionDestroyBeforeCreate),
					},
				},
				Check: resource.TestCheckResourceAttr("awsutils_default_vpc_deletion.test.0", "account", thirdAccount),
			},
			{
				// A change of Region replaces the resource.
				Config: config(providerRegion, thirdAccount),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction("awsutils_default_vpc_deletion.test[0]", plancheck.ResourceActionDestroyBeforeCreate),
					},
				},
				Check: resource.TestCheckResourceAttr("awsutils_default_vpc_deletion.test.0", "region", providerRegion),
			},
			{
				// Dropping the account must not move the resource to the provider's account.
				Config: providerConfig(aws, assumeAnyAccount) + `
resource "awsutils_default_vpc_deletion" "test" {
  count = 2
}`,
				ExpectError: regexp.MustCompile(`is in AWS account 333333333333, which is not the provider's\s+account`),
			},
		},
	})
}

// Another account needs a role to assume, and passes the provider's account restrictions.
func TestScope_accountNotUsable(t *testing.T) {
	isolate(t)
	aws := acctest.NewMockAWS(t)

	const config = `
resource "awsutils_default_vpc_deletion" "test" {
  account = "222222222222"
}`

	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: protoV6ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config:      providerConfig(aws, "") + config,
				ExpectError: regexp.MustCompile(`no\s+assume_role_in_account\s+block`),
			},
			{
				Config: providerConfig(aws, `
  assume_role_in_account {
    account_ids = ["333333333333"]
    role_name   = "terraform"
  }
`) + config,
				ExpectError: regexp.MustCompile(`no\s+assume_role_in_account\s+block`),
			},
			{
				Config:      providerConfig(aws, assumeAnyAccount+`  forbidden_account_ids = ["222222222222"]`) + config,
				ExpectError: regexp.MustCompile(`not\s+allowed:\s+222222222222`),
			},
			{
				Config:      providerConfig(aws, assumeAnyAccount+`  allowed_account_ids = ["111111111111"]`) + config,
				ExpectError: regexp.MustCompile(`not\s+allowed:\s+222222222222`),
			},
			{
				// A role that cannot be assumed fails. It does not fall back to the provider's credentials.
				Config: providerConfig(aws, `
  assume_role_in_account {
    role_name = "denied"
  }
`) + config,
				ExpectError: regexp.MustCompile(`AccessDenied`),
			},
			{
				Config: providerConfig(aws, `
  assume_role_in_account {
    role_name = "terraform"
  }
  assume_role_in_account {
    role_name = "other"
  }
`) + config,
				ExpectError: regexp.MustCompile(`only\s+one\s+assume_role_in_account\s+block\s+may\s+omit\s+account_ids`),
			},
		},
	})

	if calls := aws.Calls("DescribeVpcs"); len(calls) != 0 {
		t.Errorf("EC2 was called: %v", calls)
	}
}

// The block that names the account wins over the block for every other account.
func TestScope_roleByAccount(t *testing.T) {
	isolate(t)
	aws := acctest.NewMockAWS(t)

	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: protoV6ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config: providerConfig(aws, `
  assume_role_in_account {
    role_name = "everywhere-else"
  }
  assume_role_in_account {
    account_ids  = ["222222222222"]
    role_name    = "path/legacy-admin"
    session_name = "legacy"
  }
`) + `
data "awsutils_caller_identity" "other" {
  account = "222222222222"
}

data "awsutils_caller_identity" "third" {
  account = "333333333333"
}`,
				Check: func(*terraform.State) error {
					want := map[string]bool{
						"arn:aws:iam::222222222222:role/path/legacy-admin": true,
						"arn:aws:iam::333333333333:role/everywhere-else":   true,
					}
					for _, call := range aws.Calls("AssumeRole") {
						if !want[call.RoleARN] {
							return fmt.Errorf("unexpected AssumeRole of %s", call.RoleARN)
						}
						delete(want, call.RoleARN)
					}
					if len(want) != 0 {
						return fmt.Errorf("roles not assumed: %v", want)
					}
					return nil
				},
			},
		},
	})
}

func TestExpiringAccessKey(t *testing.T) {
	isolate(t)
	aws := acctest.NewMockAWS(t)

	config := func(status string) string {
		return providerConfig(aws, assumeAnyAccount) + fmt.Sprintf(`
resource "awsutils_expiring_iam_access_key" "test" {
  user    = "bob"
  status  = %q
  region  = "us-west-1"
  account = "222222222222"
}`, status)
	}

	const name = "awsutils_expiring_iam_access_key.test"

	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: protoV6ProviderFactories,
		CheckDestroy: func(*terraform.State) error {
			if ids := aws.AccessKeyIDs(otherAccount); len(ids) != 0 {
				return fmt.Errorf("access keys were not deleted: %v", ids)
			}
			return nil
		},
		Steps: []resource.TestStep{
			{
				Config: config("Active"),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(name, "user", "bob"),
					resource.TestCheckResourceAttr(name, "status", "Active"),
					resource.TestCheckResourceAttr(name, "max_age", "2147483647"),
					resource.TestCheckResourceAttr(name, "create_date", "2026-01-01T00:00:00Z"),
					resource.TestCheckResourceAttr(name, "secret", "some+secret+key"),
					// The SES SMTP password is derived for the Region of the resource.
					resource.TestCheckResourceAttr(name, "ses_smtp_password_v4", "BH+jbMzper5WwlwUar9E1ySBqHa9whi0GPo+sJ0mVYJj"),
					resource.TestCheckNoResourceAttr(name, "encrypted_secret"),
					func(*terraform.State) error {
						if len(aws.AccessKeyIDs(otherAccount)) != 1 || len(aws.AccessKeyIDs(acctest.ProviderAccount)) != 0 {
							return fmt.Errorf("the access key is not in account %s", otherAccount)
						}
						return nil
					},
				),
			},
			{
				// The status changes in place, and everything computed keeps its value.
				Config: config("Inactive"),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(name, plancheck.ResourceActionUpdate),
					},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(name, "status", "Inactive"),
					resource.TestCheckResourceAttr(name, "secret", "some+secret+key"),
				),
			},
			{
				// An import names the account and the Region after the ID.
				ResourceName:      name,
				ImportState:       true,
				ImportStateVerify: true,
				ImportStateIdFunc: func(s *terraform.State) (string, error) {
					return s.RootModule().Resources[name].Primary.ID + "@us-west-1@222222222222", nil
				},
				// The secret is only returned when the access key is created.
				ImportStateVerifyIgnore: []string{"secret", "ses_smtp_password_v4"},
			},
		},
	})
}

// An access key past its expiration date is replaced.
func TestExpiringAccessKey_expired(t *testing.T) {
	isolate(t)
	aws := acctest.NewMockAWS(t)

	// The fake creates access keys on 2026-01-01, so a max_age of one second is in the past.
	config := providerConfig(aws, "") + `
resource "awsutils_expiring_iam_access_key" "test" {
  user    = "bob"
  max_age = 1
}`

	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: protoV6ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config:             config,
				ExpectNonEmptyPlan: true,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PostApplyPostRefresh: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction("awsutils_expiring_iam_access_key.test", plancheck.ResourceActionDestroyBeforeCreate),
					},
				},
			},
		},
	})
}

// State written by the last SDKv2 release of the provider plans without changes.
//
// It downloads that release from the Terraform Registry, so it only runs with TF_ACC set.
func TestUpgradeFromSDKv2(t *testing.T) {
	isolate(t)
	aws := acctest.NewMockAWS(t)
	aws.AddDefaultVPC(acctest.ProviderAccount, providerRegion)

	config := providerConfig(aws, "") + `
resource "awsutils_default_vpc_deletion" "test" {}

resource "awsutils_expiring_iam_access_key" "test" {
  user    = "bob"
  max_age = 2000000000
}

resource "awsutils_expiring_iam_access_key" "inactive" {
  user   = "alice"
  status = "Inactive"
}`

	resource.Test(t, resource.TestCase{
		Steps: []resource.TestStep{
			{
				ExternalProviders: map[string]resource.ExternalProvider{
					"awsutils": {Source: "cloudposse/awsutils", VersionConstraint: "0.20.1"},
				},
				Config: config,
			},
			{
				ProtoV6ProviderFactories: protoV6ProviderFactories,
				Config:                   config,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("awsutils_default_vpc_deletion.test", "region", providerRegion),
					resource.TestCheckResourceAttr("awsutils_default_vpc_deletion.test", "account", acctest.ProviderAccount),
					resource.TestCheckResourceAttr("awsutils_expiring_iam_access_key.test", "secret", "some+secret+key"),
					resource.TestCheckResourceAttr("awsutils_expiring_iam_access_key.inactive", "status", "Inactive"),
				),
			},
		},
	})
}

// A warning of the AWS configuration, here about a proxy for HTTP only, does not fail the provider.
func TestProvider_httpProxyWarning(t *testing.T) {
	isolate(t)
	aws := acctest.NewMockAWS(t)
	t.Setenv("NO_PROXY", "127.0.0.1")

	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: protoV6ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config: providerConfig(aws, `  http_proxy = "http://127.0.0.1:1"`) + `data "awsutils_caller_identity" "test" {}`,
				Check:  resource.TestCheckResourceAttr("data.awsutils_caller_identity.test", "account_id", acctest.ProviderAccount),
			},
		},
	})
}

// Without an endpoints block the endpoint environment variables of the AWS SDK apply to every API client.
func TestProvider_endpointFromEnvironment(t *testing.T) {
	isolate(t)
	aws := acctest.NewMockAWS(t)
	aws.AddDefaultVPC(acctest.ProviderAccount, providerRegion)
	t.Setenv("AWS_ENDPOINT_URL", aws.URL)

	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: protoV6ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config: fmt.Sprintf(`
provider "awsutils" {
  region                  = %q
  access_key              = %q
  secret_key              = "secret"
  skip_metadata_api_check = true
  max_retries             = 1
}

resource "awsutils_default_vpc_deletion" "test" {}
`, providerRegion, acctest.ProviderAccessKey),
				Check: func(*terraform.State) error {
					if aws.HasDefaultVPC(acctest.ProviderAccount, providerRegion) {
						return fmt.Errorf("the request did not go to the endpoint of AWS_ENDPOINT_URL")
					}
					return nil
				},
			},
		},
	})
}

// A block whose accounts are not known yet must not be read as the block for every account.
func TestScope_unknownAccountIDs(t *testing.T) {
	isolate(t)
	aws := acctest.NewMockAWS(t)

	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: protoV6ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config: `
resource "terraform_data" "accounts" {
  input = ["333333333333"]
}
` + providerConfig(aws, `
  assume_role_in_account {
    account_ids = terraform_data.accounts.output
    role_name   = "legacy-admin"
  }
`) + `
data "awsutils_caller_identity" "test" {
  account = "222222222222"
}`,
				ExpectError: regexp.MustCompile(`Unknown assume_role_in_account configuration`),
			},
		},
	})

	if calls := aws.Calls("AssumeRole"); len(calls) != 0 {
		t.Errorf("a role was assumed: %v", calls)
	}
}

// A Region that is only known during apply plans a replacement of a resource that exists, and applies.
func TestScope_unknownRegion(t *testing.T) {
	isolate(t)
	aws := acctest.NewMockAWS(t)

	config := func(region string) string {
		return providerConfig(aws, "") + fmt.Sprintf(`
resource "terraform_data" "region" {
  input = %q
}

resource "awsutils_default_vpc_deletion" "test" {
  region = terraform_data.region.output
}`, region)
	}

	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: protoV6ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config: config(otherRegion),
				Check:  resource.TestCheckResourceAttr("awsutils_default_vpc_deletion.test", "region", otherRegion),
			},
			{
				Config: config("us-west-2"),
				Check:  resource.TestCheckResourceAttr("awsutils_default_vpc_deletion.test", "region", "us-west-2"),
			},
		},
	})
}

// What decides the credentials, the account or the endpoint of an operation must be known when the provider is
// configured. An unknown value must not be read as an omitted one: the plan would then use the provider's own
// credentials, or the default endpoint.
func TestProvider_unknownConfiguration(t *testing.T) {
	isolate(t)
	aws := acctest.NewMockAWS(t)

	const unknown = `
resource "terraform_data" "unknown" {
  input = "value"
}
`
	const read = `
data "awsutils_caller_identity" "test" {
  account = "222222222222"
}`

	tests := map[string]struct {
		extra string
		want  string
	}{
		"assume_role role_arn": {
			extra: `
  assume_role {
    role_arn = terraform_data.unknown.output
  }
`,
			want: `Unknown assume_role configuration`,
		},
		"assume_role_in_account role_name": {
			extra: `
  assume_role_in_account {
    role_name = terraform_data.unknown.output
  }
`,
			want: `Unknown assume_role_in_account configuration`,
		},
		"assume_role_in_account external_id": {
			extra: `
  assume_role_in_account {
    role_name   = "terraform"
    external_id = terraform_data.unknown.output
  }
`,
			want: `Unknown assume_role_in_account configuration`,
		},
		"assume_role_in_account account_ids element": {
			extra: `
  assume_role_in_account {
    role_name   = "terraform"
    account_ids = [terraform_data.unknown.output]
  }
`,
			want: `Unknown assume_role_in_account configuration`,
		},
		"assume_role_in_account tags": {
			extra: `
  assume_role_in_account {
    role_name = "terraform"
    tags      = { team = terraform_data.unknown.output }
  }
`,
			want: `Unknown assume_role_in_account configuration`,
		},
		"assume_role_in_account dynamic": {
			extra: `
  dynamic "assume_role_in_account" {
    for_each = terraform_data.unknown.output == "value" ? [1] : []
    content {
      role_name = "terraform"
    }
  }
`,
			want: `Unknown assume_role_in_account configuration`,
		},
		"assume_role_with_web_identity role_arn": {
			extra: `
  assume_role_with_web_identity {
    role_arn           = terraform_data.unknown.output
    web_identity_token = "token"
  }
`,
			want: `Unknown assume_role_with_web_identity configuration`,
		},
		"allowed_account_ids": {
			extra: `
  allowed_account_ids = [terraform_data.unknown.output]
`,
			want: `Unknown allowed_account_ids configuration`,
		},
		"forbidden_account_ids": {
			extra: assumeAnyAccount + `
  forbidden_account_ids = [terraform_data.unknown.output]
`,
			want: `Unknown forbidden_account_ids configuration`,
		},
		"profile": {
			extra: `
  profile = terraform_data.unknown.output
`,
			want: `Unknown profile configuration`,
		},
		"sts_region": {
			extra: `
  sts_region = terraform_data.unknown.output
`,
			want: `Unknown sts_region configuration`,
		},
		"use_fips_endpoint": {
			extra: `
  use_fips_endpoint = terraform_data.unknown.output == "value"
`,
			want: `Unknown use_fips_endpoint configuration`,
		},
	}

	for name, test := range tests {
		t.Run(name, func(t *testing.T) {
			resource.UnitTest(t, resource.TestCase{
				ProtoV6ProviderFactories: protoV6ProviderFactories,
				Steps: []resource.TestStep{
					{
						Config:      unknown + providerConfig(aws, test.extra) + read,
						ExpectError: regexp.MustCompile(test.want),
					},
				},
			})
		})
	}

	// The provider did not get as far as using any credentials.
	for _, action := range []string{"GetCallerIdentity", "AssumeRole"} {
		if calls := aws.Calls(action); len(calls) != 0 {
			t.Errorf("%s was called: %v", action, calls)
		}
	}
}

// An endpoint that is not known yet must not be read as the default endpoint.
func TestProvider_unknownEndpoint(t *testing.T) {
	isolate(t)

	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: protoV6ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config: fmt.Sprintf(`
resource "terraform_data" "unknown" {
  input = "http://127.0.0.1:1"
}

provider "awsutils" {
  region                      = %q
  access_key                  = %q
  secret_key                  = "secret"
  skip_metadata_api_check     = true
  skip_credentials_validation = true
  skip_requesting_account_id  = true

  endpoints {
    ec2 = terraform_data.unknown.output
  }
}

resource "awsutils_default_vpc_deletion" "test" {}
`, providerRegion, acctest.ProviderAccessKey),
				ExpectError: regexp.MustCompile(`Unknown endpoints configuration`),
			},
		},
	})
}

// The endpoint environment variables that predate AWS_ENDPOINT_URL_<SERVICE> still apply.
func TestProvider_legacyEndpointEnvironment(t *testing.T) {
	isolate(t)
	aws := acctest.NewMockAWS(t)
	aws.AddDefaultVPC(acctest.ProviderAccount, providerRegion)
	t.Setenv("TF_AWS_STS_ENDPOINT", aws.URL)
	t.Setenv("AWS_EC2_ENDPOINT", aws.URL)
	// The TF_AWS_ form wins over the AWS_ form.
	t.Setenv("AWS_STS_ENDPOINT", "http://127.0.0.1:1")

	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: protoV6ProviderFactories,
		Steps: []resource.TestStep{
			{
				// max_retries = 0 is accepted. TestExpandConfig_maxRetries checks what it means.
				Config: fmt.Sprintf(`
provider "awsutils" {
  region                  = %q
  access_key              = %q
  secret_key              = "secret"
  skip_metadata_api_check = true
  max_retries             = 0
}

resource "awsutils_default_vpc_deletion" "test" {}
`, providerRegion, acctest.ProviderAccessKey),
				Check: func(*terraform.State) error {
					if aws.HasDefaultVPC(acctest.ProviderAccount, providerRegion) {
						return fmt.Errorf("the request did not go to the endpoint of AWS_EC2_ENDPOINT")
					}
					return nil
				},
			},
		},
	})
}

func TestProvider_invalidPolicy(t *testing.T) {
	isolate(t)
	aws := acctest.NewMockAWS(t)

	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: protoV6ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config: providerConfig(aws, `
  assume_role_in_account {
    role_name = "terraform"
    policy    = "not json"
  }
`) + `data "awsutils_caller_identity" "test" {}`,
				ExpectError: regexp.MustCompile(`not valid JSON`),
			},
		},
	})
}

// A PGP key that cannot be used fails before the access key is created.
func TestExpiringAccessKey_invalidPGPKey(t *testing.T) {
	isolate(t)
	aws := acctest.NewMockAWS(t)

	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: protoV6ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config: providerConfig(aws, "") + `
resource "awsutils_expiring_iam_access_key" "test" {
  user    = "bob"
  pgp_key = "bm90IGEgcGdwIGtleQ=="
}`,
				ExpectError: regexp.MustCompile(`Invalid PGP key`),
			},
		},
	})

	if calls := aws.Calls("CreateAccessKey"); len(calls) != 0 {
		t.Errorf("an access key was created: %v", calls)
	}
}

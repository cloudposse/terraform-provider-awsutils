package ec2_test

// Lifecycle tests for awsutils_default_vpc_deletion. They run the Terraform CLI (plan to a saved plan file,
// apply it, then check that both a plan and a refresh followed by a plan are empty) against a fake EC2
// endpoint, so they need no AWS account. Like other acceptance tests they run only with TF_ACC set.

import (
	"context"
	"fmt"
	"testing"

	"github.com/cloudposse/terraform-provider-awsutils/internal/provider"
	tfec2 "github.com/cloudposse/terraform-provider-awsutils/internal/service/ec2"
	"github.com/hashicorp/terraform-plugin-go/tfprotov5"
	"github.com/hashicorp/terraform-plugin-sdk/v2/helper/resource"
	"github.com/hashicorp/terraform-plugin-sdk/v2/terraform"
)

const resourceName = "awsutils_default_vpc_deletion.test"

// protoV5ProviderFactories serves this provider as "awsutils". (acctest.ProtoV5ProviderFactories serves it
// as "aws", the name inherited from the AWS provider, which does not match the awsutils_ resource types.)
var protoV5ProviderFactories = map[string]func() (tfprotov5.ProviderServer, error){
	"awsutils": func() (tfprotov5.ProviderServer, error) {
		factory, err := provider.ProtoV5ProviderServerFactory(context.Background())
		if err != nil {
			return nil, err
		}

		return factory(), nil
	},
}

// preCheck serves the provider under test as registry.terraform.io/cloudposse/awsutils, the address of the
// published provider, so the same configuration and state work with both (see the upgrade test).
func preCheck(t *testing.T) {
	t.Helper()
	t.Setenv(resource.EnvTfAccProviderNamespace, "cloudposse")
}

// providerConfig configures the provider for region, with EC2 calls sent to the fake endpoint and every
// other AWS call (STS, IMDS) skipped.
func providerConfig(ec2Endpoint, region string) string {
	return fmt.Sprintf(`
terraform {
  required_providers {
    awsutils = {
      source = "cloudposse/awsutils"
    }
  }
}

provider "awsutils" {
  region                      = %[2]q
  access_key                  = "test"
  secret_key                  = "test"
  skip_credentials_validation = true
  skip_requesting_account_id  = true
  skip_metadata_api_check     = true

  endpoints {
    ec2 = %[1]q
  }
}
`, ec2Endpoint, region)
}

// checkDeletedIn checks that the fake endpoint received a DeleteVpc call in each of regions, and in no other.
func checkDeletedIn(fake interface{ Calls() []tfec2.FakeEC2Call }, regions ...string) resource.TestCheckFunc {
	return func(*terraform.State) error {
		want := map[string]bool{}
		for _, r := range regions {
			want[r] = true
		}

		got := map[string]bool{}
		for _, c := range fake.Calls() {
			if c.Action != "DeleteVpc" {
				continue
			}
			if !want[c.Region] {
				return fmt.Errorf("default VPC deleted in unexpected region %q", c.Region)
			}
			got[c.Region] = true
		}

		for r := range want {
			if !got[r] {
				return fmt.Errorf("default VPC not deleted in region %q", r)
			}
		}

		return nil
	}
}

func TestAccDefaultVpcDeletion_providerRegion(t *testing.T) {
	fake, endpoint := tfec2.NewFakeEC2(t, "us-east-1", "eu-west-1")

	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { preCheck(t) },
		ProtoV5ProviderFactories: protoV5ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config: providerConfig(endpoint, "us-east-1") + `
resource "awsutils_default_vpc_deletion" "test" {}
`,
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(resourceName, "id", tfec2.TestVpcID),
					resource.TestCheckResourceAttr(resourceName, "region", "us-east-1"),
					checkDeletedIn(fake, "us-east-1"),
				),
			},
		},
	})
}

func TestAccDefaultVpcDeletion_explicitRegion(t *testing.T) {
	fake, endpoint := tfec2.NewFakeEC2(t, "us-east-1", "eu-west-1")

	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { preCheck(t) },
		ProtoV5ProviderFactories: protoV5ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config: providerConfig(endpoint, "us-east-1") + `
resource "awsutils_default_vpc_deletion" "test" {
  region = "eu-west-1"
}
`,
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(resourceName, "id", tfec2.TestVpcID),
					resource.TestCheckResourceAttr(resourceName, "region", "eu-west-1"),
					checkDeletedIn(fake, "eu-west-1"),
				),
			},
		},
	})
}

// An empty region means the provider's region, and must not cause a perpetual diff.
func TestAccDefaultVpcDeletion_emptyRegion(t *testing.T) {
	fake, endpoint := tfec2.NewFakeEC2(t, "us-east-1")

	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { preCheck(t) },
		ProtoV5ProviderFactories: protoV5ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config: providerConfig(endpoint, "us-east-1") + `
resource "awsutils_default_vpc_deletion" "test" {
  region = ""
}
`,
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(resourceName, "region", "us-east-1"),
					checkDeletedIn(fake, "us-east-1"),
				),
			},
		},
	})
}

// A region that is only known at apply time is planned as unknown, and resolved by Create.
func TestAccDefaultVpcDeletion_regionKnownAfterApply(t *testing.T) {
	fake, endpoint := tfec2.NewFakeEC2(t, "us-west-2", "eu-west-1")

	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { preCheck(t) },
		ProtoV5ProviderFactories: protoV5ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config: providerConfig(endpoint, "us-east-1") + `
resource "awsutils_default_vpc_deletion" "first" {
  region = "us-west-2"
}

# The id of "first" is unknown until it is applied, so this region is too.
resource "awsutils_default_vpc_deletion" "test" {
  region = awsutils_default_vpc_deletion.first.id != "" ? "eu-west-1" : "ap-south-1"
}
`,
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("awsutils_default_vpc_deletion.first", "region", "us-west-2"),
					resource.TestCheckResourceAttr(resourceName, "region", "eu-west-1"),
					checkDeletedIn(fake, "us-west-2", "eu-west-1"),
				),
			},
		},
	})
}

// Without region in the configuration, the resource follows the provider's region: changing it replaces
// the resource, which deletes the default VPC in the new region.
func TestAccDefaultVpcDeletion_providerRegionChange(t *testing.T) {
	fake, endpoint := tfec2.NewFakeEC2(t, "us-east-1", "us-west-2")
	config := `
resource "awsutils_default_vpc_deletion" "test" {}
`

	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { preCheck(t) },
		ProtoV5ProviderFactories: protoV5ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config: providerConfig(endpoint, "us-east-1") + config,
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(resourceName, "region", "us-east-1"),
					checkDeletedIn(fake, "us-east-1"),
				),
			},
			{
				Config: providerConfig(endpoint, "us-west-2") + config,
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(resourceName, "region", "us-west-2"),
					checkDeletedIn(fake, "us-east-1", "us-west-2"),
				),
			},
		},
	})
}

// A state written by v0.20.1, which has no region attribute, upgrades without any planned change, and the
// provider's region is recorded in state.
func TestAccDefaultVpcDeletion_upgradeFromV0201(t *testing.T) {
	fake, endpoint := tfec2.NewFakeEC2(t, "us-east-1")
	config := providerConfig(endpoint, "us-east-1") + `
resource "awsutils_default_vpc_deletion" "test" {}
`

	resource.Test(t, resource.TestCase{
		PreCheck: func() { preCheck(t) },
		Steps: []resource.TestStep{
			{
				ExternalProviders: map[string]resource.ExternalProvider{
					"awsutils": {Source: "cloudposse/awsutils", VersionConstraint: "0.20.1"},
				},
				Config: config,
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(resourceName, "id", tfec2.TestVpcID),
					resource.TestCheckNoResourceAttr(resourceName, "region"),
					checkDeletedIn(fake, "us-east-1"),
				),
			},
			{
				ProtoV5ProviderFactories: protoV5ProviderFactories,
				Config:                   config,
				PlanOnly:                 true,
			},
			{
				ProtoV5ProviderFactories: protoV5ProviderFactories,
				Config:                   config,
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(resourceName, "id", tfec2.TestVpcID),
					resource.TestCheckResourceAttr(resourceName, "region", "us-east-1"),
				),
			},
		},
	})
}

terraform {
  required_providers {
    awsutils = {
      source = "cloudposse/awsutils"
    }
  }
}

provider "awsutils" {
  region = "us-east-1"

  # The role to assume for resources that set `account` to another AWS account.
  assume_role_in_account {
    role_name = "terraform"
  }
}

# Delete the default VPC in the provider's Region and account.
resource "awsutils_default_vpc_deletion" "default" {
}

# Delete the default VPC in several Regions with a single provider configuration.
resource "awsutils_default_vpc_deletion" "regions" {
  for_each = toset(["us-west-2", "eu-west-1", "ap-southeast-1"])

  region = each.value
}

# Delete the default VPC in a Region of every account of a list.
resource "awsutils_default_vpc_deletion" "accounts" {
  for_each = toset(["222222222222", "333333333333"])

  region  = "eu-central-1"
  account = each.value
}

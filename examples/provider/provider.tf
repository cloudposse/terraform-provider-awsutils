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
resource "awsutils_default_vpc_deletion" "example" {
}

# Delete the default VPC in another Region of another account.
resource "awsutils_default_vpc_deletion" "other" {
  region  = "eu-west-1"
  account = "222222222222"
}

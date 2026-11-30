terraform {
  required_providers {
    awsutils = {
      source = "cloudposse/awsutils"
    }
  }
}

provider "awsutils" {
  region = "us-east-1"
}

data "awsutils_caller_identity" "this" {}

resource "awsutils_security_hub_control_disablement" "default" {
  control_arn = "arn:aws:securityhub:us-east-1:${data.awsutils_caller_identity.this.account_id}:control/cis-aws-foundations-benchmark/v/1.2.0/1.1"
  reason      = "Global Resources are not evaluated in this region"
}

# Disable the control in every other Region where global resources are not recorded.
resource "awsutils_security_hub_control_disablement" "regions" {
  for_each = toset(["us-west-2", "eu-west-1"])

  region      = each.value
  control_arn = "arn:aws:securityhub:${each.value}:${data.awsutils_caller_identity.this.account_id}:control/cis-aws-foundations-benchmark/v/1.2.0/1.1"
  reason      = "Global Resources are not evaluated in this region"
}

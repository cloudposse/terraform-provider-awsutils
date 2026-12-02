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

resource "awsutils_macie2_organization_settings" "default" {
  member_accounts = ["111111111111", "222222222222"]
}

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

resource "awsutils_security_hub_organization_settings" "default" {
  member_accounts          = ["111111111111", "222222222222"]
  auto_enable_new_accounts = true
}

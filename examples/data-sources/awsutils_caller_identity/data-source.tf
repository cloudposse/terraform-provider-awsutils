terraform {
  required_providers {
    awsutils = {
      source = "cloudposse/awsutils"
    }
  }
}

provider "awsutils" {
  region = "us-east-1"

  assume_role_in_account {
    role_name = "terraform"
  }
}

data "awsutils_caller_identity" "default" {
}

output "account_id" {
  value = data.awsutils_caller_identity.default.account_id
}

output "caller_arn" {
  value = data.awsutils_caller_identity.default.arn
}

output "caller_user" {
  value = data.awsutils_caller_identity.default.user_id
}

output "eks_role_arn" {
  value = data.awsutils_caller_identity.default.eks_role_arn
}

# The identity the provider has in another account.
data "awsutils_caller_identity" "other" {
  account = "222222222222"
}

output "other_account_caller_arn" {
  value = data.awsutils_caller_identity.other.arn
}

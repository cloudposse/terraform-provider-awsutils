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

resource "awsutils_expiring_iam_access_key" "test" {
  user    = "test"
  max_age = 60 * 60 * 24 * 30 # 30 days
}

output "id" {
  value = awsutils_expiring_iam_access_key.test.id
}

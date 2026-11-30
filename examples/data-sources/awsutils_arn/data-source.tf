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

data "awsutils_arn" "example" {
  arn = "arn:aws:rds:eu-west-1:123456789012:db:mysql-db"
}

output "account" {
  value = data.awsutils_arn.example.account
}

output "resource" {
  value = data.awsutils_arn.example.resource
}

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

data "awsutils_ec2_client_vpn_export_client_config" "default" {
  id = "cvpn-endpoint-0123456789abcdef0"
}

output "client_configuration" {
  value = data.awsutils_ec2_client_vpn_export_client_config.default.client_configuration
}

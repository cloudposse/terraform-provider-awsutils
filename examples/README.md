## Examples

This directory contains examples that are mostly used for documentation, but can also be run/tested manually via the Terraform CLI.

The document generation tool looks for files in the following locations by default.
All other \*.tf files besides the ones mentioned below are ignored by the documentation tool.
This is useful for creating examples that can run and/or are testable even if some parts are not relevant for the documentation.

- **provider/provider.tf** example file for the provider index page
- **data-sources/<full data source name>/data-source.tf** example file for the named data source page
- **resources/<full resource name>/resource.tf** example file for the named resource page
- **resources/<full resource name>/import.sh** example file for the import section of the named resource page

## Authentication

The Cloud Posse AWS Utils provider supports the same authentication methods as the official [AWS Terraform Provider](https://registry.terraform.io/providers/hashicorp/aws/latest/docs#authentication).

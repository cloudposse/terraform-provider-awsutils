---
page_title: "Managing several Regions and accounts with one provider configuration"
subcategory: ""
description: |-
  Use the region and account arguments to manage resources in any Region and AWS account with a single provider configuration.
---

# Managing several Regions and accounts with one provider configuration

Every resource and data source of this provider that calls an AWS API has two optional arguments:

- `region` - Region where the resource is managed. Defaults to the Region of the provider configuration.
- `account` - AWS account ID where the resource is managed. Defaults to the account of the provider's credentials.

With them, one provider configuration covers every Region and every account. Without them, each Region and each
account needs its own provider configuration with an alias. Each provider configuration is a separate process, and
the set of provider configurations cannot be computed, so a list of accounts cannot simply be data.

The `awsutils_arn` data source calls no AWS API and does not have these arguments. Its `region` and `account`
attributes are the parts of the ARN.

## Region

```terraform
provider "awsutils" {
  region = "us-east-1"
}

resource "awsutils_default_vpc_deletion" "all" {
  for_each = toset(["us-east-1", "us-west-2", "eu-west-1"])

  region = each.value
}
```

The Region must be in the same partition as the Region of the provider configuration.

## Account

For a resource in another account, the provider assumes an IAM role in that account, from its own credentials.
The role is set in the provider configuration, never on the resource:

```terraform
provider "awsutils" {
  region = "us-east-1"

  # For every account that no other block names.
  assume_role_in_account {
    role_name = "terraform"
  }

  # For these accounts.
  assume_role_in_account {
    account_ids = ["333333333333", "444444444444"]
    role_name   = "legacy-admin"
    external_id = var.external_id
  }
}

resource "awsutils_default_vpc_deletion" "all" {
  for_each = var.account_ids

  account = each.value
}
```

For the resource in account `222222222222` the provider assumes `arn:aws:iam::222222222222:role/terraform`.

- The role is found by name: `role_name` is the name of the role, with its path if it has one.
- A block applies to the accounts in its `account_ids`. At most one block may omit `account_ids`. It applies to
  every other account.
- A block also takes `duration`, `external_id`, `policy`, `policy_arns`, `session_name`, `source_identity`, `tags`
  and `transitive_tag_keys`, with the same meaning as in `assume_role`.
- The role is assumed with the provider's own credentials. If those come from `assume_role`, this is role chaining,
  which limits the session to one hour.
- The role is assumed once per account, however many resources, Regions and services use it.
- The role can change between runs, for example a read-only role to plan, without changing any resource. Nothing
  about the role is stored in the state.

### Safeguards

- The account must pass `allowed_account_ids` and `forbidden_account_ids` of the provider configuration.
- If no `assume_role_in_account` block applies to the account, or the role cannot be assumed, the operation fails.
  The provider never falls back to its own credentials.
- `account` needs the account ID of the provider's own credentials, so it cannot be combined with
  `skip_requesting_account_id`. Do not turn that option on later either: the state records the account of every
  resource, and the provider can then no longer tell that it is its own.
- Everything in `assume_role`, `assume_role_in_account`, `assume_role_with_web_identity`, `endpoints`,
  `allowed_account_ids` and `forbidden_account_ids` must be known when the provider is configured. It cannot depend
  on a value that is only known after apply. Otherwise a plan would run with other credentials, in another account
  or against another endpoint than the apply.

## State

The Region and the account of a resource are recorded in the state, also when the configuration does not set them.

- Changing `region` or `account` replaces the resource. This includes removing `region` from a resource that is
  not in the provider's Region.
- Removing `account` from a resource that is in another account is an error. Set `account` to keep the resource
  where it is, or remove the resource from the configuration.
- Resources created by an earlier version of the provider have no Region or account in the state. They are in the
  Region and account of the provider configuration that created them, and the first refresh records that.

## Moving from one provider configuration per Region or account

1. Upgrade the provider and run `terraform apply -refresh-only`. This records where every resource is.
2. Point the resources at a single provider configuration, and set `region` and `account` on those that are not
   in its Region and account. The plan fails for a resource in another account until `account` is set.
3. Run `terraform plan`. It shows no changes.

## Import

A resource that supports import takes the account and the Region after the ID, in either order:

```shell
terraform import awsutils_expiring_iam_access_key.example AKIA1234567890EXAMPLE@222222222222
terraform import awsutils_expiring_iam_access_key.example AKIA1234567890EXAMPLE@222222222222@eu-west-1
```

Without them the resource is imported from the provider's Region and account.

## Limitations

- While a `region` or `account` value is not known during planning, for example when it comes from a resource that
  is not created yet, it is validated only during apply. For a resource that already exists, the plan is then a
  replacement, because the value may turn out to be a change.

# Import an access key by its ID.
terraform import awsutils_expiring_iam_access_key.test AKIA1234567890EXAMPLE

# The access key of a user in another account: the ID, followed by the account.
# A Region may follow as well, in either order.
terraform import awsutils_expiring_iam_access_key.test AKIA1234567890EXAMPLE@222222222222

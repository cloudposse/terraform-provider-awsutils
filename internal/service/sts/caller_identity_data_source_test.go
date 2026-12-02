package sts

import (
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
)

func TestRoleARNFromAssumedRoleARN(t *testing.T) {
	t.Parallel()

	tests := []struct {
		arn  string
		want *string
	}{
		{"arn:aws:sts::123456789012:assumed-role/role-name/session", aws.String("arn:aws:iam::123456789012:role/role-name")},
		{"arn:aws-us-gov:sts::123456789012:assumed-role/role-name/session", aws.String("arn:aws-us-gov:iam::123456789012:role/role-name")},
		{"arn:aws:sts::123456789012:federated-user/bob", aws.String("arn:aws:sts::123456789012:federated-user/bob")},
		{"arn:aws:iam::123456789012:user/bob", nil},
		{"not an arn", nil},
	}
	for _, test := range tests {
		if got := roleARNFromAssumedRoleARN(test.arn); aws.ToString(got) != aws.ToString(test.want) || (got == nil) != (test.want == nil) {
			t.Errorf("roleARNFromAssumedRoleARN(%q) = %v, want %v", test.arn, aws.ToString(got), aws.ToString(test.want))
		}
	}
}

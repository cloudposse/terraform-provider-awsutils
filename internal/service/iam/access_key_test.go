package iam

import "testing"

func TestSESSMTPPasswordV4(t *testing.T) {
	t.Parallel()

	tests := []struct {
		region, secret, want string
	}{
		{"eu-central-1", "some+secret+key", "BMXhUYlu5Z3gSXVQORxlVa7XPaz91aGWdfHxvkOZdWZ2"},
		{"eu-central-1", "another+secret+key", "BBbphbrQmrKMx42d1N6+C7VINYEBGI5v9VsZeTxwskfh"},
		{"us-west-1", "some+secret+key", "BH+jbMzper5WwlwUar9E1ySBqHa9whi0GPo+sJ0mVYJj"},
		{"us-west-1", "another+secret+key", "BKVmjjMDFk/qqw8EROW99bjCS65PF8WKvK5bSr4Y6EqF"},
	}
	for _, test := range tests {
		got, err := sesSMTPPasswordV4(test.secret, test.region)
		if err != nil {
			t.Fatal(err)
		}
		if got != test.want {
			t.Errorf("sesSMTPPasswordV4(%q, %q) = %q, want %q", test.secret, test.region, got, test.want)
		}
	}
}

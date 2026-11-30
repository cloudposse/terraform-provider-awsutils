package conns

import (
	"testing"
)

func TestParseImportID(t *testing.T) {
	t.Parallel()

	tests := []struct {
		importID string
		id       string
		scope    Scope
	}{
		{"AKIAEXAMPLE", "AKIAEXAMPLE", Scope{}},
		{"AKIAEXAMPLE@222222222222", "AKIAEXAMPLE", Scope{Account: "222222222222"}},
		{"AKIAEXAMPLE@eu-west-1", "AKIAEXAMPLE", Scope{Region: "eu-west-1"}},
		{"AKIAEXAMPLE@eu-west-1@222222222222", "AKIAEXAMPLE", Scope{Region: "eu-west-1", Account: "222222222222"}},
		{"AKIAEXAMPLE@222222222222@us-gov-west-1", "AKIAEXAMPLE", Scope{Region: "us-gov-west-1", Account: "222222222222"}},
		// Only one of each: the rest belongs to the ID.
		{"a@111111111111@222222222222", "a@111111111111", Scope{Account: "222222222222"}},
		{"user@example.com", "user@example.com", Scope{}},
		{"user@example.com@eu-west-1", "user@example.com", Scope{Region: "eu-west-1"}},
		{"@222222222222", "@222222222222", Scope{}},
		{"", "", Scope{}},
	}
	for _, test := range tests {
		id, scope := ParseImportID(test.importID)
		if id != test.id || scope != test.scope {
			t.Errorf("ParseImportID(%q) = %q, %+v, want %q, %+v", test.importID, id, scope, test.id, test.scope)
		}
	}
}

func TestIsRegion(t *testing.T) {
	t.Parallel()

	for _, region := range []string{"us-east-1", "ap-southeast-4", "il-central-1", "us-gov-west-1", "cn-north-1", "eu-isoe-west-1", "eusc-de-east-1"} {
		if !IsRegion(region) {
			t.Errorf("IsRegion(%q) = false", region)
		}
	}
	for _, region := range []string{"", "us-east", "US-EAST-1", "222222222222", "us_east_1", "us-east-1a"} {
		if IsRegion(region) {
			t.Errorf("IsRegion(%q) = true", region)
		}
	}
}

func TestAccountRoles(t *testing.T) {
	t.Parallel()

	roles, err := accountRoles([]AccountRole{
		{RoleName: "default"},
		{RoleName: "named", AccountIDs: []string{"222222222222", "333333333333"}},
	})
	if err != nil {
		t.Fatal(err)
	}

	c := &AWSClient{accountID: "111111111111", accountRoles: roles}
	for account, want := range map[string]string{"222222222222": "named", "333333333333": "named", "444444444444": "default"} {
		if got := c.accountRole(account).RoleName; got != want {
			t.Errorf("accountRole(%s) = %s, want %s", account, got, want)
		}
	}

	if _, err := accountRoles([]AccountRole{{RoleName: "a"}, {RoleName: "b"}}); err == nil {
		t.Error("two blocks without account_ids: expected an error")
	}
	if _, err := accountRoles([]AccountRole{{RoleName: "a", AccountIDs: []string{"222222222222"}}, {RoleName: "b", AccountIDs: []string{"222222222222"}}}); err == nil {
		t.Error("an account in two blocks: expected an error")
	}

	if c := (&AWSClient{accountID: "111111111111"}); c.accountRole("222222222222") != nil {
		t.Error("no blocks: expected no role")
	}
}

func TestScope(t *testing.T) {
	t.Parallel()

	c := &AWSClient{accountID: "111111111111", region: "eu-central-1"}

	if got, want := c.Scope("", ""), (Scope{Region: "eu-central-1", Account: "111111111111"}); got != want {
		t.Errorf("Scope() = %+v, want %+v", got, want)
	}
	if got, want := c.Scope("eu-west-1", "222222222222"), (Scope{Region: "eu-west-1", Account: "222222222222"}); got != want {
		t.Errorf("Scope() = %+v, want %+v", got, want)
	}
	if c.isOtherAccount("111111111111") || c.isOtherAccount("") || !c.isOtherAccount("222222222222") {
		t.Error("isOtherAccount is wrong")
	}
}

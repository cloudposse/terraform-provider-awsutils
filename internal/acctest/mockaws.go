// Package acctest provides a fake AWS API for testing the provider without an AWS account.
package acctest

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"sync"
	"testing"
)

const (
	// ProviderAccessKey is the access key of the provider's own credentials. They belong to ProviderAccount.
	ProviderAccessKey = "AKIAPROVIDER00000000"
	// ProviderAccount is the account of the provider's own credentials.
	ProviderAccount = "111111111111"

	createDate = "2026-01-01T00:00:00Z"
)

var credentialRegexp = regexp.MustCompile(`Credential=([^/]+)/[^/]+/([^/]+)/([^/]+)/aws4_request`)

// Call is an API request that the fake received.
type Call struct {
	Action  string
	Account string // The account of the credentials that signed the request.
	Region  string // The Region the request was signed for.
	RoleARN string // AssumeRole only.
}

type accessKey struct {
	user   string
	status string
}

// MockAWS is a fake of the STS, EC2 and IAM query APIs.
//
// Credentials returned by AssumeRole carry the account of the role in their access key ID,
// so that every later request shows which account it runs in.
type MockAWS struct {
	URL string

	mu          sync.Mutex
	calls       []Call
	defaultVPCs map[string]string               // "account/region" -> VPC ID
	accessKeys  map[string]map[string]accessKey // account -> access key ID -> access key
	sequence    int
}

// NewMockAWS starts a fake AWS API. It stops when the test ends.
func NewMockAWS(t *testing.T) *MockAWS {
	t.Helper()

	m := &MockAWS{
		defaultVPCs: make(map[string]string),
		accessKeys:  make(map[string]map[string]accessKey),
	}

	server := httptest.NewServer(http.HandlerFunc(m.serve))
	t.Cleanup(server.Close)
	m.URL = server.URL

	return m
}

// AddDefaultVPC gives a Region of an account a default VPC and returns its ID.
func (m *MockAWS) AddDefaultVPC(account, region string) string {
	m.mu.Lock()
	defer m.mu.Unlock()

	m.sequence++
	id := fmt.Sprintf("vpc-%08d", m.sequence)
	m.defaultVPCs[account+"/"+region] = id

	return id
}

// HasDefaultVPC reports whether a Region of an account has a default VPC.
func (m *MockAWS) HasDefaultVPC(account, region string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()

	_, ok := m.defaultVPCs[account+"/"+region]

	return ok
}

// AccessKeyIDs returns the IDs of the IAM access keys of an account.
func (m *MockAWS) AccessKeyIDs(account string) []string {
	m.mu.Lock()
	defer m.mu.Unlock()

	var ids []string
	for id := range m.accessKeys[account] {
		ids = append(ids, id)
	}

	return ids
}

// Calls returns the requests received for an action.
func (m *MockAWS) Calls(action string) []Call {
	m.mu.Lock()
	defer m.mu.Unlock()

	var calls []Call
	for _, call := range m.calls {
		if call.Action == action {
			calls = append(calls, call)
		}
	}

	return calls
}

func accountOfAccessKey(id string) string {
	if account, ok := strings.CutPrefix(id, "ASIA"); ok {
		return account
	}
	return ProviderAccount
}

func (m *MockAWS) serve(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}

	call := Call{Action: r.Form.Get("Action"), RoleARN: r.Form.Get("RoleArn")}
	if match := credentialRegexp.FindStringSubmatch(r.Header.Get("Authorization")); match != nil {
		call.Account = accountOfAccessKey(match[1])
		call.Region = match[2]
	}

	m.mu.Lock()
	defer m.mu.Unlock()

	m.calls = append(m.calls, call)

	w.Header().Set("Content-Type", "text/xml")

	switch call.Action {
	case "GetCallerIdentity":
		arn := "arn:aws:iam::" + call.Account + ":user/test"
		if call.Account != ProviderAccount {
			arn = "arn:aws:sts::" + call.Account + ":assumed-role/terraform/session"
		}
		fmt.Fprintf(w, `<GetCallerIdentityResponse xmlns="https://sts.amazonaws.com/doc/2011-06-15/"><GetCallerIdentityResult><Arn>%s</Arn><UserId>AIDATEST</UserId><Account>%s</Account></GetCallerIdentityResult><ResponseMetadata><RequestId>1</RequestId></ResponseMetadata></GetCallerIdentityResponse>`, arn, call.Account)

	case "AssumeRole":
		// arn:aws:iam::<account>:role/<name>
		parts := strings.SplitN(call.RoleARN, ":", 6)
		if len(parts) != 6 {
			writeError(w, "ValidationError", "invalid RoleArn")
			return
		}
		account, role := parts[4], strings.TrimPrefix(parts[5], "role/")
		if role == "denied" {
			writeError(w, "AccessDenied", "not authorized to perform sts:AssumeRole")
			return
		}
		fmt.Fprintf(w, `<AssumeRoleResponse xmlns="https://sts.amazonaws.com/doc/2011-06-15/"><AssumeRoleResult><AssumedRoleUser><Arn>arn:aws:sts::%[1]s:assumed-role/%[2]s/session</Arn><AssumedRoleId>AROATEST:session</AssumedRoleId></AssumedRoleUser><Credentials><AccessKeyId>ASIA%[1]s</AccessKeyId><SecretAccessKey>secret</SecretAccessKey><SessionToken>token</SessionToken><Expiration>2099-01-01T00:00:00Z</Expiration></Credentials></AssumeRoleResult><ResponseMetadata><RequestId>1</RequestId></ResponseMetadata></AssumeRoleResponse>`, account, role)

	case "DescribeVpcs":
		var items string
		if id, ok := m.defaultVPCs[call.Account+"/"+call.Region]; ok {
			items = "<item><vpcId>" + id + "</vpcId><isDefault>true</isDefault></item>"
		}
		fmt.Fprintf(w, `<DescribeVpcsResponse xmlns="http://ec2.amazonaws.com/doc/2016-11-15/"><requestId>1</requestId><vpcSet>%s</vpcSet></DescribeVpcsResponse>`, items)

	case "DescribeInternetGateways":
		fmt.Fprint(w, `<DescribeInternetGatewaysResponse xmlns="http://ec2.amazonaws.com/doc/2016-11-15/"><requestId>1</requestId><internetGatewaySet/></DescribeInternetGatewaysResponse>`)

	case "DescribeSubnets":
		fmt.Fprint(w, `<DescribeSubnetsResponse xmlns="http://ec2.amazonaws.com/doc/2016-11-15/"><requestId>1</requestId><subnetSet/></DescribeSubnetsResponse>`)

	case "DeleteVpc":
		if m.defaultVPCs[call.Account+"/"+call.Region] != r.Form.Get("VpcId") {
			w.WriteHeader(http.StatusBadRequest)
			fmt.Fprint(w, `<Response><Errors><Error><Code>InvalidVpcID.NotFound</Code><Message>the VPC does not exist</Message></Error></Errors><RequestID>1</RequestID></Response>`)
			return
		}
		delete(m.defaultVPCs, call.Account+"/"+call.Region)
		fmt.Fprint(w, `<DeleteVpcResponse xmlns="http://ec2.amazonaws.com/doc/2016-11-15/"><requestId>1</requestId><return>true</return></DeleteVpcResponse>`)

	case "CreateAccessKey":
		m.sequence++
		id := fmt.Sprintf("AKIATEST%012d", m.sequence)
		if m.accessKeys[call.Account] == nil {
			m.accessKeys[call.Account] = make(map[string]accessKey)
		}
		m.accessKeys[call.Account][id] = accessKey{user: r.Form.Get("UserName"), status: "Active"}
		fmt.Fprintf(w, `<CreateAccessKeyResponse xmlns="https://iam.amazonaws.com/doc/2010-05-08/"><CreateAccessKeyResult><AccessKey><UserName>%s</UserName><AccessKeyId>%s</AccessKeyId><Status>Active</Status><SecretAccessKey>some+secret+key</SecretAccessKey><CreateDate>%s</CreateDate></AccessKey></CreateAccessKeyResult><ResponseMetadata><RequestId>1</RequestId></ResponseMetadata></CreateAccessKeyResponse>`, r.Form.Get("UserName"), id, createDate)

	case "ListAccessKeys":
		var members string
		for id, key := range m.accessKeys[call.Account] {
			if key.user == r.Form.Get("UserName") {
				members += fmt.Sprintf("<member><UserName>%s</UserName><AccessKeyId>%s</AccessKeyId><Status>%s</Status><CreateDate>%s</CreateDate></member>", key.user, id, key.status, createDate)
			}
		}
		fmt.Fprintf(w, `<ListAccessKeysResponse xmlns="https://iam.amazonaws.com/doc/2010-05-08/"><ListAccessKeysResult><AccessKeyMetadata>%s</AccessKeyMetadata><IsTruncated>false</IsTruncated></ListAccessKeysResult><ResponseMetadata><RequestId>1</RequestId></ResponseMetadata></ListAccessKeysResponse>`, members)

	case "GetAccessKeyLastUsed":
		key, ok := m.accessKeys[call.Account][r.Form.Get("AccessKeyId")]
		if !ok {
			writeError(w, "NoSuchEntity", "the access key does not exist")
			return
		}
		fmt.Fprintf(w, `<GetAccessKeyLastUsedResponse xmlns="https://iam.amazonaws.com/doc/2010-05-08/"><GetAccessKeyLastUsedResult><UserName>%s</UserName><AccessKeyLastUsed><Region>N/A</Region><ServiceName>N/A</ServiceName></AccessKeyLastUsed></GetAccessKeyLastUsedResult><ResponseMetadata><RequestId>1</RequestId></ResponseMetadata></GetAccessKeyLastUsedResponse>`, key.user)

	case "UpdateAccessKey":
		id := r.Form.Get("AccessKeyId")
		key, ok := m.accessKeys[call.Account][id]
		if !ok || key.user != r.Form.Get("UserName") {
			writeError(w, "NoSuchEntity", "the access key does not exist")
			return
		}
		key.status = r.Form.Get("Status")
		m.accessKeys[call.Account][id] = key
		fmt.Fprint(w, `<UpdateAccessKeyResponse xmlns="https://iam.amazonaws.com/doc/2010-05-08/"><ResponseMetadata><RequestId>1</RequestId></ResponseMetadata></UpdateAccessKeyResponse>`)

	case "DeleteAccessKey":
		if key, ok := m.accessKeys[call.Account][r.Form.Get("AccessKeyId")]; !ok || key.user != r.Form.Get("UserName") {
			writeError(w, "NoSuchEntity", "the access key does not exist")
			return
		}
		delete(m.accessKeys[call.Account], r.Form.Get("AccessKeyId"))
		fmt.Fprint(w, `<DeleteAccessKeyResponse xmlns="https://iam.amazonaws.com/doc/2010-05-08/"><ResponseMetadata><RequestId>1</RequestId></ResponseMetadata></DeleteAccessKeyResponse>`)

	default:
		writeError(w, "InvalidAction", "the fake does not implement "+call.Action)
	}
}

func writeError(w http.ResponseWriter, code, message string) {
	w.WriteHeader(http.StatusBadRequest)
	fmt.Fprintf(w, `<ErrorResponse><Error><Type>Sender</Type><Code>%s</Code><Message>%s</Message></Error><RequestId>1</RequestId></ErrorResponse>`, code, message)
}

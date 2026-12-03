package ec2

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"regexp"
	"sync"
	"testing"

	"github.com/aws/aws-sdk-go/aws"
	"github.com/aws/aws-sdk-go/aws/credentials"
	"github.com/aws/aws-sdk-go/aws/request"
	"github.com/aws/aws-sdk-go/aws/session"
	"github.com/aws/aws-sdk-go/service/ec2"
	"github.com/cloudposse/terraform-provider-awsutils/internal/conns"
	"github.com/hashicorp/go-cty/cty"
	"github.com/hashicorp/terraform-plugin-sdk/v2/helper/schema"
	"github.com/hashicorp/terraform-plugin-sdk/v2/terraform"
)

const (
	testProviderRegion = "us-east-1"
	testOtherRegion    = "eu-west-1"
	testVpcID          = "vpc-0123456789abcdef0"
)

// fakeEC2 is a minimal EC2 Query API server. It records every call with the region the request was signed
// for, and serves one default VPC (with an internet gateway and two subnets) in each region listed in
// defaultVpcs. Deleting a default VPC removes it.
type fakeEC2 struct {
	mu          sync.Mutex
	defaultVpcs map[string]bool
	calls       []fakeEC2Call
}

type fakeEC2Call struct {
	Region string
	Action string
}

var credentialScopeRegion = regexp.MustCompile(`Credential=[^/]+/[^/]+/([^/]+)/ec2/aws4_request`)

func newFakeEC2(t *testing.T, defaultVpcRegions ...string) (*fakeEC2, string) {
	t.Helper()

	f := &fakeEC2{defaultVpcs: map[string]bool{}}
	for _, r := range defaultVpcRegions {
		f.defaultVpcs[r] = true
	}

	srv := httptest.NewServer(http.HandlerFunc(f.serveHTTP))
	t.Cleanup(srv.Close)

	return f, srv.URL
}

func (f *fakeEC2) serveHTTP(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}

	region := ""
	if m := credentialScopeRegion.FindStringSubmatch(r.Header.Get("Authorization")); m != nil {
		region = m[1]
	}
	action := r.Form.Get("Action")

	f.mu.Lock()
	f.calls = append(f.calls, fakeEC2Call{Region: region, Action: action})

	var body string
	switch action {
	case "DescribeVpcs":
		body = "<vpcSet/>"
		if f.defaultVpcs[region] {
			body = fmt.Sprintf("<vpcSet><item><vpcId>%s</vpcId><isDefault>true</isDefault></item></vpcSet>", testVpcID)
		}
	case "DescribeInternetGateways":
		body = "<internetGatewaySet><item><internetGatewayId>igw-1</internetGatewayId></item></internetGatewaySet>"
	case "DescribeSubnets":
		body = "<subnetSet><item><subnetId>subnet-1</subnetId></item><item><subnetId>subnet-2</subnetId></item></subnetSet>"
	case "DeleteVpc":
		delete(f.defaultVpcs, region)
		body = "<return>true</return>"
	case "DetachInternetGateway", "DeleteInternetGateway", "DeleteSubnet":
		body = "<return>true</return>"
	default:
		f.mu.Unlock()
		http.Error(w, "unexpected action "+action, http.StatusBadRequest)
		return
	}
	f.mu.Unlock()

	w.Header().Set("Content-Type", "text/xml")
	fmt.Fprintf(w, `<%[1]sResponse xmlns="http://ec2.amazonaws.com/doc/2016-11-15/"><requestId>req-1</requestId>%[2]s</%[1]sResponse>`,
		action, body)
}

func (f *fakeEC2) Calls() []fakeEC2Call {
	f.mu.Lock()
	defer f.mu.Unlock()

	return append([]fakeEC2Call(nil), f.calls...)
}

// handlerCounter counts how many times a named request handler runs.
type handlerCounter struct {
	mu    sync.Mutex
	count int
}

func (c *handlerCounter) handler(name string) request.NamedHandler {
	return request.NamedHandler{Name: name, Fn: func(*request.Request) {
		c.mu.Lock()
		defer c.mu.Unlock()
		c.count++
	}}
}

func (c *handlerCounter) Count() int {
	c.mu.Lock()
	defer c.mu.Unlock()

	return c.count
}

// newTestClient builds an AWSClient the way the provider does: a session with its own handlers, and an EC2
// client made from a copy of that session with the EC2 endpoint override (empty when not configured) and
// an EC2-only handler. The counters record whether the session-level and the EC2-level handlers run.
func newTestClient(t *testing.T, ec2Endpoint string) (client *conns.AWSClient, sessionHandler, ec2Handler *handlerCounter) {
	t.Helper()

	sess, err := session.NewSession(&aws.Config{
		Region:      aws.String(testProviderRegion),
		Credentials: credentials.NewStaticCredentials("test", "test", ""),
		MaxRetries:  aws.Int(0),
	})
	if err != nil {
		t.Fatalf("creating session: %v", err)
	}

	sessionHandler, ec2Handler = &handlerCounter{}, &handlerCounter{}
	sess.Handlers.Complete.PushBackNamed(sessionHandler.handler("test.SessionHandler"))

	ec2Conn := ec2.New(sess.Copy(&aws.Config{Endpoint: aws.String(ec2Endpoint)}))
	ec2Conn.Handlers.Complete.PushBackNamed(ec2Handler.handler("test.EC2Handler"))

	client = &conns.AWSClient{
		AccountID:        "123456789012",
		EC2Conn:          ec2Conn,
		Region:           testProviderRegion,
		Session:          sess,
		TerraformVersion: "1.0.0",
	}

	return client, sessionHandler, ec2Handler
}

func TestResolveRegion(t *testing.T) {
	client := &conns.AWSClient{Region: testProviderRegion}

	if got := resolveRegion(client, ""); got != testProviderRegion {
		t.Errorf("resolveRegion(\"\") = %q, want the provider's region %q", got, testProviderRegion)
	}

	if got := resolveRegion(client, testOtherRegion); got != testOtherRegion {
		t.Errorf("resolveRegion(%q) = %q, want %q", testOtherRegion, got, testOtherRegion)
	}
}

func TestEC2ConnForRegion_ProviderRegionUsesProviderClient(t *testing.T) {
	client, _, _ := newTestClient(t, "")

	for _, region := range []string{"", testProviderRegion} {
		if conn := ec2ConnForRegion(client, region); conn != client.EC2Conn {
			t.Errorf("ec2ConnForRegion(%q) returned a new client, want the provider's EC2 client", region)
		}
	}
}

func TestEC2ConnForRegion_OtherRegion(t *testing.T) {
	client, _, _ := newTestClient(t, "")

	conn := ec2ConnForRegion(client, testOtherRegion)

	if conn == client.EC2Conn {
		t.Fatal("ec2ConnForRegion returned the provider's EC2 client for another region")
	}

	if got := aws.StringValue(conn.Config.Region); got != testOtherRegion {
		t.Errorf("region = %q, want %q", got, testOtherRegion)
	}

	if want := "https://ec2." + testOtherRegion + ".amazonaws.com"; conn.Endpoint != want {
		t.Errorf("endpoint = %q, want %q", conn.Endpoint, want)
	}

	if conn.SigningRegion != testOtherRegion {
		t.Errorf("signing region = %q, want %q", conn.SigningRegion, testOtherRegion)
	}

	if conn.Config.Credentials != client.EC2Conn.Config.Credentials {
		t.Error("the regional client does not use the provider's credentials")
	}

	if got, want := aws.IntValue(conn.Config.MaxRetries), aws.IntValue(client.EC2Conn.Config.MaxRetries); got != want {
		t.Errorf("MaxRetries = %d, want the provider's %d", got, want)
	}

	if got, want := conn.Handlers.Retry.Len(), client.EC2Conn.Handlers.Retry.Len(); got != want {
		t.Errorf("retry handlers = %d, want the provider EC2 client's %d", got, want)
	}

	if aws.StringValue(client.EC2Conn.Config.Region) != testProviderRegion {
		t.Error("creating a regional client changed the provider's EC2 client")
	}
}

// The regional client must keep the provider's EC2 endpoint override and request handlers (the provider
// installs retry handlers on both the session and the EC2 client).
func TestEC2ConnForRegion_OtherRegionKeepsEndpointOverrideAndHandlers(t *testing.T) {
	fake, endpoint := newFakeEC2(t)
	client, sessionHandler, ec2Handler := newTestClient(t, endpoint)

	conn := ec2ConnForRegion(client, testOtherRegion)

	if conn.Endpoint != endpoint {
		t.Errorf("endpoint = %q, want the provider's EC2 endpoint override %q", conn.Endpoint, endpoint)
	}

	if _, err := FindDefaultVpc(conn); err != nil {
		t.Fatalf("FindDefaultVpc: %v", err)
	}

	if want := []fakeEC2Call{{Region: testOtherRegion, Action: "DescribeVpcs"}}; !reflect.DeepEqual(fake.Calls(), want) {
		t.Errorf("calls = %+v, want %+v", fake.Calls(), want)
	}

	if sessionHandler.Count() != 1 {
		t.Errorf("session handler ran %d times, want 1", sessionHandler.Count())
	}

	if ec2Handler.Count() != 1 {
		t.Errorf("EC2 client handler ran %d times, want 1", ec2Handler.Count())
	}
}

func TestRegionConfigured(t *testing.T) {
	objectType := cty.Object(map[string]cty.Type{"id": cty.String, "region": cty.String})
	config := func(region cty.Value) cty.Value {
		return cty.ObjectVal(map[string]cty.Value{"id": cty.NullVal(cty.String), "region": region})
	}

	cases := []struct {
		name   string
		config cty.Value
		want   bool
	}{
		{"region set", config(cty.StringVal(testOtherRegion)), true},
		{"region unknown", config(cty.UnknownVal(cty.String)), true},
		{"region not set", config(cty.NullVal(cty.String)), false},
		{"region empty", config(cty.StringVal("")), false},
		{"no raw config", cty.NullVal(objectType), true},
		{"unknown raw config", cty.UnknownVal(objectType), true},
		{"nil raw config", cty.NilVal, true},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := regionConfigured(tc.config); got != tc.want {
				t.Errorf("regionConfigured() = %v, want %v", got, tc.want)
			}
		})
	}
}

// planRegion runs the resource's plan-time diff, as Terraform's PlanResourceChange does, and returns the
// planned change to `region` (nil when there is none).
func planRegion(t *testing.T, providerRegion string, state map[string]string, configRegion cty.Value) *terraform.ResourceAttrDiff {
	t.Helper()

	res := ResourceDefaultVpcDeletion()
	client := &conns.AWSClient{Region: providerRegion}

	config := map[string]any{}
	if !configRegion.IsNull() {
		config["region"] = configRegion.AsString()
	}

	priorState := &terraform.InstanceState{Attributes: map[string]string{}}
	if state != nil {
		priorState.ID = state["id"]
		priorState.Attributes = state
	}
	priorState.RawConfig = cty.ObjectVal(map[string]cty.Value{"id": cty.NullVal(cty.String), "region": configRegion})

	diff, err := res.SimpleDiff(context.Background(), priorState, terraform.NewResourceConfigRaw(config), client)
	if err != nil {
		t.Fatalf("SimpleDiff: %v", err)
	}

	if diff == nil {
		return nil
	}

	return diff.Attributes["region"]
}

func TestCustomizeDiff_NewResourceWithoutRegionPlansProviderRegion(t *testing.T) {
	attr := planRegion(t, testProviderRegion, nil, cty.NullVal(cty.String))

	if attr == nil || attr.New != testProviderRegion || attr.NewComputed {
		t.Fatalf("region diff = %+v, want the provider's region %q, known at plan time", attr, testProviderRegion)
	}
}

func TestCustomizeDiff_NewResourceWithRegionPlansConfiguredRegion(t *testing.T) {
	attr := planRegion(t, testProviderRegion, nil, cty.StringVal(testOtherRegion))

	if attr == nil || attr.New != testOtherRegion {
		t.Fatalf("region diff = %+v, want %q", attr, testOtherRegion)
	}
}

func TestCustomizeDiff_UnchangedProviderRegionPlansNoChange(t *testing.T) {
	state := map[string]string{"id": testVpcID, "region": testProviderRegion}

	if attr := planRegion(t, testProviderRegion, state, cty.NullVal(cty.String)); attr != nil {
		t.Fatalf("region diff = %+v, want no change", attr)
	}
}

// Without `region` in the configuration, the resource follows the provider's region, as it did before
// `region` existed: a new provider region replaces it, which deletes the default VPC there.
func TestCustomizeDiff_ChangedProviderRegionReplacesResource(t *testing.T) {
	state := map[string]string{"id": testVpcID, "region": testProviderRegion}

	attr := planRegion(t, "us-west-2", state, cty.NullVal(cty.String))

	if attr == nil || attr.Old != testProviderRegion || attr.New != "us-west-2" || !attr.RequiresNew {
		t.Fatalf("region diff = %+v, want %q -> %q, requiring replacement", attr, testProviderRegion, "us-west-2")
	}
}

func TestCustomizeDiff_ConfiguredRegionIgnoresProviderRegion(t *testing.T) {
	state := map[string]string{"id": testVpcID, "region": testOtherRegion}

	if attr := planRegion(t, "us-west-2", state, cty.StringVal(testOtherRegion)); attr != nil {
		t.Fatalf("region diff = %+v, want no change", attr)
	}
}

func TestCustomizeDiff_ChangedConfiguredRegionReplacesResource(t *testing.T) {
	state := map[string]string{"id": testVpcID, "region": testProviderRegion}

	attr := planRegion(t, testProviderRegion, state, cty.StringVal(testOtherRegion))

	if attr == nil || attr.New != testOtherRegion || !attr.RequiresNew {
		t.Fatalf("region diff = %+v, want %q, requiring replacement", attr, testOtherRegion)
	}
}

func TestCreate_DeletesDefaultVpcInConfiguredRegion(t *testing.T) {
	fake, endpoint := newFakeEC2(t, testOtherRegion)
	client, _, _ := newTestClient(t, endpoint)

	d := schema.TestResourceDataRaw(t, ResourceDefaultVpcDeletion().Schema, map[string]any{"region": testOtherRegion})

	if err := resourceDefaultVpcDeletionCreate(d, client); err != nil {
		t.Fatalf("Create: %v", err)
	}

	if d.Id() != testVpcID {
		t.Errorf("id = %q, want %q", d.Id(), testVpcID)
	}

	if got := d.Get("region").(string); got != testOtherRegion {
		t.Errorf("region = %q, want %q", got, testOtherRegion)
	}

	var want []fakeEC2Call
	for _, action := range []string{
		"DescribeVpcs",
		"DescribeInternetGateways", "DetachInternetGateway", "DeleteInternetGateway",
		"DescribeSubnets", "DeleteSubnet", "DeleteSubnet",
		"DeleteVpc",
		"DescribeVpcs", // Read
	} {
		want = append(want, fakeEC2Call{Region: testOtherRegion, Action: action})
	}

	if got := fake.Calls(); !reflect.DeepEqual(got, want) {
		t.Errorf("calls =\n%+v\nwant\n%+v", got, want)
	}
}

func TestCreate_WithoutRegionUsesProviderClient(t *testing.T) {
	fake, endpoint := newFakeEC2(t)
	client, _, ec2Handler := newTestClient(t, endpoint)

	d := schema.TestResourceDataRaw(t, ResourceDefaultVpcDeletion().Schema, map[string]any{})

	if err := resourceDefaultVpcDeletionCreate(d, client); err != nil {
		t.Fatalf("Create: %v", err)
	}

	if d.Id() != noDefaultVPC {
		t.Errorf("id = %q, want %q", d.Id(), noDefaultVPC)
	}

	if got := d.Get("region").(string); got != testProviderRegion {
		t.Errorf("region = %q, want the provider's region %q", got, testProviderRegion)
	}

	// Create and its Read both go through the provider's EC2 client (and its endpoint override).
	want := []fakeEC2Call{
		{Region: testProviderRegion, Action: "DescribeVpcs"},
		{Region: testProviderRegion, Action: "DescribeVpcs"},
	}
	if got := fake.Calls(); !reflect.DeepEqual(got, want) {
		t.Errorf("calls = %+v, want %+v", got, want)
	}

	if ec2Handler.Count() != len(want) {
		t.Errorf("provider EC2 client handler ran %d times, want %d", ec2Handler.Count(), len(want))
	}
}

// readExisting runs Read on a resource that already exists in state.
func readExisting(t *testing.T, client *conns.AWSClient, attributes map[string]string) *schema.ResourceData {
	t.Helper()

	d := ResourceDefaultVpcDeletion().Data(&terraform.InstanceState{ID: attributes["id"], Attributes: attributes})

	if err := resourceDefaultVpcDeletionRead(d, client); err != nil {
		t.Fatalf("Read: %v", err)
	}

	return d
}

// Regression test: once `region` is stored in state, Read must keep using the provider's EC2 client (and
// its endpoint override) when the region is the provider's.
func TestRead_ProviderRegionInStateUsesProviderClient(t *testing.T) {
	fake, endpoint := newFakeEC2(t)
	client, _, ec2Handler := newTestClient(t, endpoint)

	d := readExisting(t, client, map[string]string{"id": testVpcID, "region": testProviderRegion})

	if d.Id() != testVpcID {
		t.Errorf("id = %q, want %q", d.Id(), testVpcID)
	}

	want := []fakeEC2Call{{Region: testProviderRegion, Action: "DescribeVpcs"}}
	if got := fake.Calls(); !reflect.DeepEqual(got, want) {
		t.Errorf("calls = %+v, want %+v", got, want)
	}

	if ec2Handler.Count() != 1 {
		t.Errorf("provider EC2 client handler ran %d times, want 1", ec2Handler.Count())
	}
}

func TestRead_OtherRegionInStateUsesThatRegion(t *testing.T) {
	fake, endpoint := newFakeEC2(t)
	client, _, _ := newTestClient(t, endpoint)

	d := readExisting(t, client, map[string]string{"id": testVpcID, "region": testOtherRegion})

	if got := d.Get("region").(string); got != testOtherRegion {
		t.Errorf("region = %q, want %q", got, testOtherRegion)
	}

	want := []fakeEC2Call{{Region: testOtherRegion, Action: "DescribeVpcs"}}
	if got := fake.Calls(); !reflect.DeepEqual(got, want) {
		t.Errorf("calls = %+v, want %+v", got, want)
	}
}

// Resources created before `region` existed have none in state. Read records the provider's region.
func TestRead_BackfillsRegionForExistingResources(t *testing.T) {
	fake, endpoint := newFakeEC2(t)
	client, _, _ := newTestClient(t, endpoint)

	d := readExisting(t, client, map[string]string{"id": testVpcID})

	if got := d.Get("region").(string); got != testProviderRegion {
		t.Errorf("region = %q, want the provider's region %q", got, testProviderRegion)
	}

	if d.Id() != testVpcID {
		t.Errorf("id = %q, want %q", d.Id(), testVpcID)
	}

	want := []fakeEC2Call{{Region: testProviderRegion, Action: "DescribeVpcs"}}
	if got := fake.Calls(); !reflect.DeepEqual(got, want) {
		t.Errorf("calls = %+v, want %+v", got, want)
	}
}

// When the default VPC exists again, Read removes the resource from state so the next apply deletes it.
func TestRead_RecreatedDefaultVpcRemovesResource(t *testing.T) {
	_, endpoint := newFakeEC2(t, testOtherRegion)
	client, _, _ := newTestClient(t, endpoint)

	d := readExisting(t, client, map[string]string{"id": testVpcID, "region": testOtherRegion})

	if d.Id() != "" {
		t.Errorf("id = %q, want it removed from state", d.Id())
	}
}

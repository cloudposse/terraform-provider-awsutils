package ec2

// Test helpers shared with the lifecycle tests in package ec2_test.

// NewFakeEC2 starts a fake EC2 endpoint. See newFakeEC2.
var NewFakeEC2 = newFakeEC2

// FakeEC2Call is a call recorded by the fake EC2 endpoint.
type FakeEC2Call = fakeEC2Call

// TestVpcID is the ID of the default VPC served by the fake EC2 endpoint.
const TestVpcID = testVpcID

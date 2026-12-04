package ec2

import (
	"context"
	"fmt"
	"log"

	"github.com/aws/aws-sdk-go/aws"
	"github.com/aws/aws-sdk-go/service/ec2"
	"github.com/cloudposse/terraform-provider-awsutils/internal/conns"
	"github.com/hashicorp/go-cty/cty"
	"github.com/hashicorp/terraform-plugin-sdk/v2/helper/schema"
)

const noDefaultVPC string = "no-default-vpc-found"

// attrRegion is the name of the resource's region attribute.
const attrRegion = "region"

func ResourceDefaultVpcDeletion() *schema.Resource {
	return &schema.Resource{
		Description: `Deletes the default VPC along with the child resources of the VPC including Subnets, Route Tables, NACLs and Internet
Gateways in the specified region.

Best-practices call for not using the default VPC, but rather, creating a new set of VPCs as necessary. AWS Security
Hub will flag the default VPCs as non-compliant if they aren't configured with best-practices. Rather than jumping
through hoops, it's easier to delete to default VPCs. This task cannot be accomplished with the official AWS
Terraform Provider, so this resource is necessary.

Please note that applying this resource is destructive and nonreversible. This resource is unusual as it will
**DELETE** infrastructure when ` + "`terraform apply`" + ` is run rather than creating it. This is a permanent
deletion and nothing will be restored when ` + "`terraform destroy`" + ` is run. `,
		Create:        resourceDefaultVpcDeletionCreate,
		Read:          resourceDefaultVpcDeletionRead,
		Delete:        resourceDefaultVpcDeletionDelete,
		CustomizeDiff: resourceDefaultVpcDeletionCustomizeDiff,
		SchemaVersion: 1,
		Schema: map[string]*schema.Schema{
			attrRegion: {
				Description: "The region to delete the default VPC from. Defaults to the provider's region. " +
					"When not set, the resource follows the provider's region: changing the provider's region " +
					"replaces the resource, which deletes the default VPC in the new region.",
				Type:     schema.TypeString,
				Optional: true,
				Computed: true,
				ForceNew: true,
			},
			"id": {
				Description: "The ID of the VPC that was deleted.",
				Type:        schema.TypeString,
				Computed:    true,
			},
		},
	}
}

// resolveRegion returns region, or the provider's region when region is empty.
func resolveRegion(client *conns.AWSClient, region string) string {
	if region == "" {
		return client.Region
	}
	return region
}

// ec2ConnForRegion returns an EC2 client for region.
//
// For the provider's own region it returns the provider's EC2 client unchanged. For any other region it
// returns a client derived from the provider's EC2 client, so it keeps the same credentials, HTTP client,
// logging, retry limits, EC2 endpoint override (if configured) and request handlers, including the
// provider's EC2 and network-error retry handlers. Only the region differs.
func ec2ConnForRegion(client *conns.AWSClient, region string) *ec2.EC2 {
	if region == "" || region == client.Region {
		return client.EC2Conn
	}

	log.Printf("[DEBUG] Creating EC2 client for account %s in region %s", client.AccountID, region)

	cfg := client.EC2Conn.Config.Copy(&aws.Config{Region: aws.String(region)})
	conn := ec2.New(client.Session, cfg)
	conn.Handlers = client.EC2Conn.Handlers.Copy()

	return conn
}

// resourceDefaultVpcDeletionCustomizeDiff makes a resource without `region` in its configuration follow the
// provider's region. Its planned region is set to the provider's region, so changing the provider's region
// replaces the resource (region is ForceNew) and deletes the default VPC in the new region. This keeps the
// behavior the resource had before `region` was added.
func resourceDefaultVpcDeletionCustomizeDiff(_ context.Context, d *schema.ResourceDiff, meta any) error {
	if regionConfigured(d.GetRawConfig()) {
		return nil
	}

	providerRegion := meta.(*conns.AWSClient).Region
	if d.Get(attrRegion).(string) == providerRegion {
		return nil
	}

	return d.SetNew(attrRegion, providerRegion)
}

// regionConfigured reports whether the configuration sets `region` to a non-empty value. An unknown value
// counts as configured: it is resolved at apply time, and Create falls back to the provider's region if it
// is empty. A missing raw configuration also counts as configured, so the planned region is left alone.
func regionConfigured(rawConfig cty.Value) bool {
	if rawConfig.IsNull() || !rawConfig.IsKnown() || !rawConfig.Type().IsObjectType() ||
		!rawConfig.Type().HasAttribute(attrRegion) {
		return true
	}

	v := rawConfig.GetAttr(attrRegion)
	if !v.IsKnown() {
		return true
	}

	return !v.IsNull() && v.AsString() != ""
}

func resourceDefaultVpcDeletionCreate(d *schema.ResourceData, meta any) error {
	client := meta.(*conns.AWSClient)
	region := resolveRegion(client, d.Get(attrRegion).(string))
	conn := ec2ConnForRegion(client, region)

	if err := d.Set(attrRegion, region); err != nil {
		return fmt.Errorf("error setting region: %w", err)
	}

	vpc, err := FindDefaultVpc(conn)
	if err != nil {
		return err
	}

	if vpc == nil {
		d.SetId(noDefaultVPC)
		return resourceDefaultVpcDeletionRead(d, meta)
	}

	vpcid := aws.StringValue(vpc.VpcId)
	log.Printf("[INFO] Deleting default VPC %s in account %s region %s", vpcid, client.AccountID, region)

	if err = deleteInternetGateway(conn, vpcid); err != nil {
		return err
	}

	if err = deleteSubnets(conn, vpcid); err != nil {
		return err
	}

	if err = deleteVpc(conn, vpcid); err != nil {
		return err
	}

	d.SetId(vpcid)

	return resourceDefaultVpcDeletionRead(d, meta)
}

func resourceDefaultVpcDeletionRead(d *schema.ResourceData, meta any) error {
	client := meta.(*conns.AWSClient)

	// Resources created before `region` existed have none in state, and they always used the provider's
	// region. Record it, so the plan does not replace them.
	region := resolveRegion(client, d.Get(attrRegion).(string))
	if err := d.Set(attrRegion, region); err != nil {
		return fmt.Errorf("error setting region: %w", err)
	}

	vpc, err := FindDefaultVpc(ec2ConnForRegion(client, region))
	if err != nil {
		return err
	}

	if !d.IsNewResource() && vpc != nil {
		d.SetId("")
	}

	return nil
}

func resourceDefaultVpcDeletionDelete(d *schema.ResourceData, meta any) error {
	log.Printf("[INFO] Removing default VPC deletion state")
	return nil
}

func deleteInternetGateway(conn *ec2.EC2, vpcID string) error {
	// Detach and Delete Internet Gateway
	ig, err := FindInternetGatewayForVPC(conn, vpcID)
	if err != nil {
		return fmt.Errorf("error while looking for EC2 Internet Gateway for VPC (%s): %w", vpcID, err)
	}

	if ig != nil {
		igid := *ig.InternetGatewayId
		detachInternetGatewayInput := &ec2.DetachInternetGatewayInput{
			InternetGatewayId: aws.String(igid),
			VpcId:             &vpcID,
		}

		if _, err = conn.DetachInternetGateway(detachInternetGatewayInput); err != nil {
			return fmt.Errorf("error while detaching EC2 Internet Gateway (%s): %w", igid, err)
		}

		deleteInternetGatewayInput := &ec2.DeleteInternetGatewayInput{
			InternetGatewayId: aws.String(igid),
		}

		if _, err = conn.DeleteInternetGateway(deleteInternetGatewayInput); err != nil {
			return fmt.Errorf("error while deleting EC2 Internet Gateway (%s): %w", igid, err)
		}
	}
	return nil
}

func deleteSubnets(conn *ec2.EC2, vpcID string) error {
	subnets, err := FindSubnetsForVPC(conn, vpcID)
	if err != nil {
		return fmt.Errorf("error while looking for EC2 Subnets for VPC (%s): %w", vpcID, err)
	}

	for _, s := range subnets {
		deleteSubnetInput := &ec2.DeleteSubnetInput{
			SubnetId: s.SubnetId,
		}

		if _, err = conn.DeleteSubnet(deleteSubnetInput); err != nil {
			return fmt.Errorf("error while deleting EC2 Subnet (%s): %w", *s.SubnetId, err)
		}
	}
	return nil
}

func deleteVpc(conn *ec2.EC2, vpcID string) error {
	deleteVpcInput := &ec2.DeleteVpcInput{
		VpcId: aws.String(vpcID),
	}

	if _, err := conn.DeleteVpc(deleteVpcInput); err != nil {
		return fmt.Errorf("error while deleting EC2 VPC (%s): %w", vpcID, err)
	}

	return nil
}

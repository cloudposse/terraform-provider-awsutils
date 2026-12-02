// Package iam implements the AWS IAM resources.
package iam

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"math"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/iam"
	iamtypes "github.com/aws/aws-sdk-go-v2/service/iam/types"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/int64default"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/int64planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringdefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-log/tflog"

	"github.com/cloudposse/terraform-provider-awsutils/internal/framework"
)

const defaultMaxAge = math.MaxInt32

var (
	_ resource.ResourceWithConfigure   = (*expiringAccessKeyResource)(nil)
	_ resource.ResourceWithImportState = (*expiringAccessKeyResource)(nil)
	_ resource.ResourceWithModifyPlan  = (*expiringAccessKeyResource)(nil)
)

// NewExpiringAccessKeyResource returns the awsutils_expiring_iam_access_key resource.
func NewExpiringAccessKeyResource() resource.Resource {
	return &expiringAccessKeyResource{}
}

type expiringAccessKeyResource struct {
	framework.ResourceWithConfigure
}

type expiringAccessKeyModel struct {
	framework.ScopeModel

	CreateDate                 types.String `tfsdk:"create_date"`
	EncryptedSecret            types.String `tfsdk:"encrypted_secret"`
	EncryptedSESSMTPPasswordV4 types.String `tfsdk:"encrypted_ses_smtp_password_v4"`
	ExpirationDate             types.String `tfsdk:"expiration_date"`
	ID                         types.String `tfsdk:"id"`
	KeyFingerprint             types.String `tfsdk:"key_fingerprint"`
	MaxAge                     types.Int64  `tfsdk:"max_age"`
	PGPKey                     types.String `tfsdk:"pgp_key"`
	Secret                     types.String `tfsdk:"secret"`
	SESSMTPPasswordV4          types.String `tfsdk:"ses_smtp_password_v4"`
	Status                     types.String `tfsdk:"status"`
	User                       types.String `tfsdk:"user"`
}

func (r *expiringAccessKeyResource) Metadata(_ context.Context, _ resource.MetadataRequest, response *resource.MetadataResponse) {
	response.TypeName = "awsutils_expiring_iam_access_key"
}

func (r *expiringAccessKeyResource) Schema(_ context.Context, _ resource.SchemaRequest, response *resource.SchemaResponse) {
	computed := func(description string, sensitive bool) schema.StringAttribute {
		return schema.StringAttribute{
			Description: description,
			Computed:    true,
			Sensitive:   sensitive,
			PlanModifiers: []planmodifier.String{
				stringplanmodifier.UseStateForUnknown(),
			},
		}
	}

	response.Schema = schema.Schema{
		Description: "Provides an IAM access key that expires after max_age seconds. This is a set of credentials that allow API requests to be made as an IAM user.",
		Attributes: framework.WithScope(map[string]schema.Attribute{
			"create_date":                    computed("Date and time in RFC3339 format that the access key was created.", false),
			"encrypted_secret":               computed("Encrypted secret, base64 encoded, if `pgp_key` was specified.", false),
			"encrypted_ses_smtp_password_v4": computed("Encrypted SES SMTP password, base64 encoded, if `pgp_key` was specified.", false),
			"expiration_date":                computed("Date and time in RFC3339 format that the access key expires. The access key is replaced by the first apply after this date.", false),
			"id":                             framework.IDAttribute("Access key ID."),
			"key_fingerprint":                computed("Fingerprint of the PGP key used to encrypt the secret.", false),
			"max_age": schema.Int64Attribute{
				Description: "Number of seconds after which the access key expires.",
				Optional:    true,
				Computed:    true,
				Default:     int64default.StaticInt64(defaultMaxAge),
				PlanModifiers: []planmodifier.Int64{
					int64planmodifier.RequiresReplace(),
				},
			},
			"pgp_key": schema.StringAttribute{
				Description: "Either a base-64 encoded PGP public key, or a keybase username in the form `keybase:some_person_that_exists`, for use in the `encrypted_secret` output attribute.",
				Optional:    true,
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.RequiresReplace(),
				},
			},
			"secret":               computed("Secret access key. It is in the state in plain text unless `pgp_key` is specified.", true),
			"ses_smtp_password_v4": computed("Secret access key converted into an SES SMTP password by applying AWS's documented Sigv4 conversion algorithm.", true),
			"status": schema.StringAttribute{
				Description: "Access key status to apply. Valid values are `Active` and `Inactive`.",
				Optional:    true,
				Computed:    true,
				Default:     stringdefault.StaticString(string(iamtypes.StatusTypeActive)),
				Validators: []validator.String{
					stringvalidator.OneOf(string(iamtypes.StatusTypeActive), string(iamtypes.StatusTypeInactive)),
				},
			},
			"user": schema.StringAttribute{
				Description: "IAM user to associate with this access key.",
				Required:    true,
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.RequiresReplace(),
				},
			},
		}),
	}
}

// ModifyPlan plans the Region and account, and replaces an access key that is past its expiration date.
func (r *expiringAccessKeyResource) ModifyPlan(ctx context.Context, request resource.ModifyPlanRequest, response *resource.ModifyPlanResponse) {
	r.ResourceWithConfigure.ModifyPlan(ctx, request, response)
	if response.Diagnostics.HasError() {
		return
	}

	if request.State.Raw.IsNull() || request.Plan.Raw.IsNull() {
		return
	}

	var expirationDate types.String
	response.Diagnostics.Append(request.State.GetAttribute(ctx, path.Root("expiration_date"), &expirationDate)...)
	if response.Diagnostics.HasError() || expirationDate.ValueString() == "" {
		return
	}

	expiration, err := time.Parse(time.RFC3339, expirationDate.ValueString())
	if err != nil {
		response.Diagnostics.AddAttributeError(path.Root("expiration_date"), "Parsing expiration_date", err.Error())
		return
	}

	if time.Now().After(expiration) {
		response.Diagnostics.Append(response.Plan.SetAttribute(ctx, path.Root("expiration_date"), types.StringUnknown())...)
		response.RequiresReplace = append(response.RequiresReplace, path.Root("expiration_date"))
	}
}

func (r *expiringAccessKeyResource) Create(ctx context.Context, request resource.CreateRequest, response *resource.CreateResponse) {
	var data expiringAccessKeyModel
	response.Diagnostics.Append(request.Plan.Get(ctx, &data)...)
	if response.Diagnostics.HasError() {
		return
	}

	// Resolve and try the PGP key first: once the access key exists, a failure leaves a key to clean up.
	var encryptionKey string
	if v := data.PGPKey.ValueString(); v != "" {
		var err error
		if encryptionKey, err = RetrieveGPGKey(v); err == nil && encryptionKey == "" {
			err = fmt.Errorf("no public key found for %s", v)
		}
		if err == nil {
			_, _, err = EncryptValue(encryptionKey, "test", "test value")
		}
		if err != nil {
			response.Diagnostics.AddAttributeError(path.Root("pgp_key"), "Invalid PGP key", err.Error())
			return
		}
	}

	conn, ok := framework.Client(ctx, r.Meta(), &data.ScopeModel, &response.Diagnostics, r.Meta().IAMClient)
	if !ok {
		return
	}

	user := data.User.ValueString()

	output, err := conn.CreateAccessKey(ctx, &iam.CreateAccessKeyInput{UserName: aws.String(user)})
	if err != nil {
		response.Diagnostics.AddError("Creating IAM access key", fmt.Sprintf("creating IAM access key for user (%s): %s", user, err))
		return
	}
	if output.AccessKey == nil || output.AccessKey.AccessKeyId == nil {
		response.Diagnostics.AddError("Creating IAM access key", fmt.Sprintf("creating IAM access key for user (%s): empty response", user))
		return
	}

	key := output.AccessKey

	data.ID = types.StringPointerValue(key.AccessKeyId)
	data.CreateDate, data.ExpirationDate = flattenDates(key.CreateDate, data.MaxAge.ValueInt64())
	data.EncryptedSecret = types.StringNull()
	data.EncryptedSESSMTPPasswordV4 = types.StringNull()
	data.KeyFingerprint = types.StringNull()
	data.Secret = types.StringNull()
	data.SESSMTPPasswordV4 = types.StringNull()

	// From here on the access key exists: a failure keeps it in the state, tainted, so that Terraform deletes it.
	err = r.finishCreate(ctx, conn, key, encryptionKey, &data)

	response.Diagnostics.Append(response.State.Set(ctx, &data)...)
	if err != nil {
		response.Diagnostics.AddError("Creating IAM access key", fmt.Sprintf("IAM access key (%s): %s", data.ID.ValueString(), err))
	}
}

func (r *expiringAccessKeyResource) finishCreate(ctx context.Context, conn *iam.Client, key *iamtypes.AccessKey, encryptionKey string, data *expiringAccessKeyModel) error {
	if key.SecretAccessKey == nil {
		return errors.New("the response has no secret access key")
	}

	secret := aws.ToString(key.SecretAccessKey)

	password, err := sesSMTPPasswordV4(secret, data.Region.ValueString())
	if err != nil {
		return fmt.Errorf("getting SES SigV4 SMTP password from secret access key: %w", err)
	}

	if encryptionKey != "" {
		fingerprint, encrypted, err := EncryptValue(encryptionKey, secret, "IAM Access Key Secret")
		if err != nil {
			return err
		}
		data.KeyFingerprint = types.StringValue(fingerprint)
		data.EncryptedSecret = types.StringValue(encrypted)

		_, encrypted, err = EncryptValue(encryptionKey, password, "SES SMTP password")
		if err != nil {
			return err
		}
		data.EncryptedSESSMTPPasswordV4 = types.StringValue(encrypted)
	} else {
		data.Secret = types.StringValue(secret)
		data.SESSMTPPasswordV4 = types.StringValue(password)
	}

	if data.Status.ValueString() == string(iamtypes.StatusTypeInactive) {
		if err := updateStatus(ctx, conn, data); err != nil {
			return fmt.Errorf("deactivating: %w", err)
		}
	}

	return nil
}

func (r *expiringAccessKeyResource) Read(ctx context.Context, request resource.ReadRequest, response *resource.ReadResponse) {
	var data expiringAccessKeyModel
	response.Diagnostics.Append(request.State.Get(ctx, &data)...)
	if response.Diagnostics.HasError() {
		return
	}

	conn, ok := framework.Client(ctx, r.Meta(), &data.ScopeModel, &response.Diagnostics, r.Meta().IAMClient)
	if !ok {
		return
	}

	key, err := findAccessKey(ctx, conn, data.User.ValueString(), data.ID.ValueString())
	if err != nil {
		response.Diagnostics.AddError("Reading IAM access key", fmt.Sprintf("reading IAM access key (%s): %s", data.ID.ValueString(), err))
		return
	}
	if key == nil {
		tflog.Warn(ctx, "IAM access key not found, removing from state", map[string]any{"id": data.ID.ValueString()})
		response.State.RemoveResource(ctx)
		return
	}

	// An imported access key has no max_age yet.
	if data.MaxAge.IsNull() {
		data.MaxAge = types.Int64Value(defaultMaxAge)
	}

	data.CreateDate, data.ExpirationDate = flattenDates(key.CreateDate, data.MaxAge.ValueInt64())
	data.Status = types.StringValue(string(key.Status))
	data.User = types.StringPointerValue(key.UserName)

	response.Diagnostics.Append(response.State.Set(ctx, &data)...)
}

func (r *expiringAccessKeyResource) Update(ctx context.Context, request resource.UpdateRequest, response *resource.UpdateResponse) {
	var plan, state expiringAccessKeyModel
	response.Diagnostics.Append(request.Plan.Get(ctx, &plan)...)
	response.Diagnostics.Append(request.State.Get(ctx, &state)...)
	if response.Diagnostics.HasError() {
		return
	}

	// A change of Region or account replaces the access key, so the state has where it is.
	conn, ok := framework.Client(ctx, r.Meta(), &state.ScopeModel, &response.Diagnostics, r.Meta().IAMClient)
	if !ok {
		return
	}

	// Only the status changes in place. Everything else keeps its value from the state.
	if !plan.Status.Equal(state.Status) {
		state.Status = plan.Status
		if err := updateStatus(ctx, conn, &state); err != nil {
			response.Diagnostics.AddError("Updating IAM access key", fmt.Sprintf("updating IAM access key (%s): %s", state.ID.ValueString(), err))
			return
		}
	}

	response.Diagnostics.Append(response.State.Set(ctx, &state)...)
}

func (r *expiringAccessKeyResource) Delete(ctx context.Context, request resource.DeleteRequest, response *resource.DeleteResponse) {
	var data expiringAccessKeyModel
	response.Diagnostics.Append(request.State.Get(ctx, &data)...)
	if response.Diagnostics.HasError() {
		return
	}

	conn, ok := framework.Client(ctx, r.Meta(), &data.ScopeModel, &response.Diagnostics, r.Meta().IAMClient)
	if !ok {
		return
	}

	_, err := conn.DeleteAccessKey(ctx, &iam.DeleteAccessKeyInput{
		AccessKeyId: data.ID.ValueStringPointer(),
		UserName:    data.User.ValueStringPointer(),
	})
	if err != nil && !isNoSuchEntity(err) {
		response.Diagnostics.AddError("Deleting IAM access key", fmt.Sprintf("deleting IAM access key (%s): %s", data.ID.ValueString(), err))
	}
}

// ImportState imports an access key by its ID, optionally followed by "@<account ID>" and "@<region>".
//
// ListAccessKeys requires the user name when called with credentials that are not the user's own,
// so the user is looked up with GetAccessKeyLastUsed.
func (r *expiringAccessKeyResource) ImportState(ctx context.Context, request resource.ImportStateRequest, response *resource.ImportStateResponse) {
	id, scope := framework.ImportScope(ctx, request, response)
	if response.Diagnostics.HasError() {
		return
	}

	conn, ok := framework.Client(ctx, r.Meta(), &scope, &response.Diagnostics, r.Meta().IAMClient)
	if !ok {
		return
	}

	output, err := conn.GetAccessKeyLastUsed(ctx, &iam.GetAccessKeyLastUsedInput{
		AccessKeyId: aws.String(id),
	})
	if err != nil {
		response.Diagnostics.AddError("Importing IAM access key", fmt.Sprintf("reading the user of IAM access key (%s): %s", id, err))
		return
	}
	if output.UserName == nil {
		response.Diagnostics.AddError("Importing IAM access key", fmt.Sprintf("reading the user of IAM access key (%s): empty response", id))
		return
	}

	response.Diagnostics.Append(response.State.SetAttribute(ctx, path.Root("id"), id)...)
	response.Diagnostics.Append(response.State.SetAttribute(ctx, path.Root("user"), aws.ToString(output.UserName))...)
}

// findAccessKey returns an access key of a user, or nil if the user or the access key does not exist.
func findAccessKey(ctx context.Context, conn *iam.Client, user, id string) (*iamtypes.AccessKeyMetadata, error) {
	pages := iam.NewListAccessKeysPaginator(conn, &iam.ListAccessKeysInput{UserName: aws.String(user)})
	for pages.HasMorePages() {
		page, err := pages.NextPage(ctx)
		if isNoSuchEntity(err) {
			return nil, nil
		}
		if err != nil {
			return nil, err
		}

		for i := range page.AccessKeyMetadata {
			if aws.ToString(page.AccessKeyMetadata[i].AccessKeyId) == id {
				return &page.AccessKeyMetadata[i], nil
			}
		}
	}

	return nil, nil
}

func updateStatus(ctx context.Context, conn *iam.Client, data *expiringAccessKeyModel) error {
	_, err := conn.UpdateAccessKey(ctx, &iam.UpdateAccessKeyInput{
		AccessKeyId: data.ID.ValueStringPointer(),
		Status:      iamtypes.StatusType(data.Status.ValueString()),
		UserName:    data.User.ValueStringPointer(),
	})

	return err
}

func isNoSuchEntity(err error) bool {
	var notFound *iamtypes.NoSuchEntityException
	return errors.As(err, &notFound)
}

// flattenDates returns the creation and the expiration date of an access key.
func flattenDates(createDate *time.Time, maxAge int64) (types.String, types.String) {
	if createDate == nil {
		return types.StringNull(), types.StringNull()
	}

	expirationDate := createDate.Add(time.Duration(maxAge) * time.Second)

	return types.StringValue(createDate.Format(time.RFC3339)), types.StringValue(expirationDate.Format(time.RFC3339))
}

func hmacSignature(key, value []byte) ([]byte, error) {
	h := hmac.New(sha256.New, key)
	if _, err := h.Write(value); err != nil {
		return nil, err
	}

	return h.Sum(nil), nil
}

// sesSMTPPasswordV4 converts a secret access key into an Amazon SES SMTP password for a Region.
// See https://docs.aws.amazon.com/ses/latest/dg/smtp-credentials.html.
func sesSMTPPasswordV4(secret, region string) (string, error) {
	const version = byte(0x04)

	signature := []byte("AWS4" + secret)
	for _, value := range []string{"11111111", region, "ses", "aws4_request", "SendRawEmail"} {
		var err error
		if signature, err = hmacSignature(signature, []byte(value)); err != nil {
			return "", err
		}
	}

	return base64.StdEncoding.EncodeToString(append([]byte{version}, signature...)), nil
}

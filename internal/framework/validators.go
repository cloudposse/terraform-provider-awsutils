package framework

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws/arn"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"

	"github.com/cloudposse/terraform-provider-awsutils/internal/conns"
)

type stringValidator struct {
	description string
	validate    func(string) error
}

func (v stringValidator) Description(context.Context) string {
	return v.description
}

func (v stringValidator) MarkdownDescription(context.Context) string {
	return v.description
}

func (v stringValidator) ValidateString(_ context.Context, request validator.StringRequest, response *validator.StringResponse) {
	if request.ConfigValue.IsNull() || request.ConfigValue.IsUnknown() {
		return
	}

	if err := v.validate(request.ConfigValue.ValueString()); err != nil {
		response.Diagnostics.AddAttributeError(request.Path, "Invalid Attribute Value", err.Error())
	}
}

// ValidARN validates that a string is an Amazon Resource Name.
func ValidARN() validator.String {
	return stringValidator{
		description: "value must be an Amazon Resource Name (ARN)",
		validate: func(s string) error {
			if _, err := arn.Parse(s); err != nil {
				return fmt.Errorf("%q is not an Amazon Resource Name (ARN): %w", s, err)
			}
			return nil
		},
	}
}

// ValidDuration validates that a string is a duration between min and max.
func ValidDuration(minimum, maximum time.Duration) validator.String {
	return stringValidator{
		description: fmt.Sprintf("value must be a duration between %s and %s", minimum, maximum),
		validate: func(s string) error {
			d, err := time.ParseDuration(s)
			if err != nil {
				return fmt.Errorf("%q is not a duration: %w", s, err)
			}
			if d < minimum || d > maximum {
				return fmt.Errorf("duration %q must be between %s and %s", s, minimum, maximum)
			}
			return nil
		},
	}
}

// ValidNullableBool validates that a string is empty or a boolean.
func ValidNullableBool() validator.String {
	return stringValidator{
		description: "value must be a boolean or an empty string",
		validate: func(s string) error {
			if s == "" {
				return nil
			}
			if _, err := strconv.ParseBool(s); err != nil {
				return fmt.Errorf("%q is not a boolean", s)
			}
			return nil
		},
	}
}

// ValidJSON validates that a string is JSON.
func ValidJSON() validator.String {
	return stringValidator{
		description: "value must be valid JSON",
		validate: func(s string) error {
			if !json.Valid([]byte(s)) {
				return errors.New("value is not valid JSON")
			}
			return nil
		},
	}
}

// ValidAccountID validates that a string is an AWS account ID.
func ValidAccountID() validator.String {
	return stringValidator{
		description: "value must be a 12-digit AWS account ID",
		validate: func(s string) error {
			if !conns.IsAccountID(s) {
				return fmt.Errorf("%q is not a 12-digit AWS account ID", s)
			}
			return nil
		},
	}
}

// ValidRegion validates that a string has the form of an AWS Region name.
func ValidRegion() validator.String {
	return stringValidator{
		description: "value must be an AWS Region name",
		validate: func(s string) error {
			if !conns.IsRegion(s) {
				return fmt.Errorf("%q is not an AWS Region name", s)
			}
			return nil
		},
	}
}

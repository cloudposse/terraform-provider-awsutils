package provider

import (
	"context"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/cloudposse/terraform-provider-awsutils/internal/conns"
)

// max_retries = 0 keeps the default number of retries: it does not turn retries off.
func TestExpandConfig_maxRetries(t *testing.T) {
	t.Parallel()

	for value, want := range map[int64]int{0: conns.DefaultMaxRetries, 3: 3} {
		var diags diag.Diagnostics
		config := expandConfig(context.Background(), &providerModel{MaxRetries: types.Int64Value(value)}, &diags)
		if diags.HasError() {
			t.Fatalf("max_retries = %d: %v", value, diags)
		}
		if config.MaxRetries != want {
			t.Errorf("max_retries = %d: got %d retries, want %d", value, config.MaxRetries, want)
		}
	}
}

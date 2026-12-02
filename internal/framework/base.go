// Package framework holds what the provider's resources and data sources share.
package framework

import (
	"context"
	"fmt"

	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/cloudposse/terraform-provider-awsutils/internal/conns"
)

// ResourceWithConfigure is embedded by resources to receive the configured provider.
type ResourceWithConfigure struct {
	meta *conns.AWSClient
}

// Configure stores the configured provider.
func (r *ResourceWithConfigure) Configure(_ context.Context, request resource.ConfigureRequest, response *resource.ConfigureResponse) {
	r.meta = providerData(request.ProviderData, &response.Diagnostics)
}

// Meta returns the configured provider.
func (r *ResourceWithConfigure) Meta() *conns.AWSClient {
	return r.meta
}

// DataSourceWithConfigure is embedded by data sources to receive the configured provider.
type DataSourceWithConfigure struct {
	meta *conns.AWSClient
}

// Configure stores the configured provider.
func (d *DataSourceWithConfigure) Configure(_ context.Context, request datasource.ConfigureRequest, response *datasource.ConfigureResponse) {
	d.meta = providerData(request.ProviderData, &response.Diagnostics)
}

// Meta returns the configured provider.
func (d *DataSourceWithConfigure) Meta() *conns.AWSClient {
	return d.meta
}

func providerData(v any, diags *diag.Diagnostics) *conns.AWSClient {
	if v == nil {
		// The provider is not configured yet, for example while validating.
		return nil
	}

	meta, ok := v.(*conns.AWSClient)
	if !ok {
		diags.AddError(
			"Unexpected provider data",
			fmt.Sprintf("Expected *conns.AWSClient, got %T. This is a bug in the provider.", v),
		)
		return nil
	}

	return meta
}

// IDAttribute returns the computed `id` attribute of a resource.
func IDAttribute(description string) schema.StringAttribute {
	return schema.StringAttribute{
		Description: description,
		Computed:    true,
		PlanModifiers: []planmodifier.String{
			stringplanmodifier.UseStateForUnknown(),
		},
	}
}

// ExpandStringSet returns the elements of a set of strings.
func ExpandStringSet(ctx context.Context, set types.Set, diags *diag.Diagnostics) []string {
	if set.IsNull() || set.IsUnknown() {
		return nil
	}

	var v []string
	diags.Append(set.ElementsAs(ctx, &v, false)...)

	return v
}

// FlattenStringSet returns a set of strings.
func FlattenStringSet(ctx context.Context, v []string, diags *diag.Diagnostics) types.Set {
	if v == nil {
		v = []string{}
	}

	set, d := types.SetValueFrom(ctx, types.StringType, v)
	diags.Append(d...)

	return set
}

// Difference returns the elements of a that are not in b.
func Difference(a, b []string) []string {
	in := make(map[string]struct{}, len(b))
	for _, v := range b {
		in[v] = struct{}{}
	}

	var diff []string
	for _, v := range a {
		if _, ok := in[v]; !ok {
			diff = append(diff, v)
		}
	}

	return diff
}

// Chunks splits s into consecutive slices of at most size elements.
func Chunks(s []string, size int) [][]string {
	var chunks [][]string
	for size < len(s) {
		s, chunks = s[size:], append(chunks, s[:size:size])
	}
	if len(s) > 0 {
		chunks = append(chunks, s)
	}

	return chunks
}

package main

import (
	"context"
	"flag"
	"log"

	"github.com/hashicorp/terraform-plugin-framework/providerserver"

	"github.com/cloudposse/terraform-provider-awsutils/internal/provider"
	"github.com/cloudposse/terraform-provider-awsutils/version"
)

//go:generate go run github.com/hashicorp/terraform-plugin-docs/cmd/tfplugindocs generate --provider-name awsutils

func main() {
	debug := flag.Bool("debug", false, "Start provider in debug mode.")
	flag.Parse()

	err := providerserver.Serve(context.Background(), provider.New(version.ProviderVersion), providerserver.ServeOpts{
		Address: "registry.terraform.io/cloudposse/awsutils",
		Debug:   *debug,
	})
	if err != nil {
		log.Fatal(err)
	}
}

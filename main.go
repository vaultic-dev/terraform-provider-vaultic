// Command terraform-provider-vaultic is a Terraform/OpenTofu provider for Vaultic, backed by the
// Vaultic REST API (https://vaultic.dev): a `vaultic_secret` data source plus resources for
// Vaultic configuration (projects, environments, workload identity providers and trust rules). It's built with the
// Terraform Plugin Framework, the modern (non-SDKv2) way to write providers.
package main

import (
	"context"
	"flag"
	"log"

	"github.com/hashicorp/terraform-plugin-framework/providerserver"

	"github.com/vaultic-dev/terraform-provider-vaultic/internal/provider"
)

// providerVersion is overridden at release-build time via -ldflags; "dev" for local builds.
var providerVersion = "dev"

func main() {
	var debug bool
	flag.BoolVar(&debug, "debug", false, "set to true to run the provider with support for debuggers like delve")
	flag.Parse()

	opts := providerserver.ServeOpts{
		Address: "registry.terraform.io/vaultic-dev/vaultic",
		Debug:   debug,
	}

	if err := providerserver.Serve(context.Background(), provider.New(providerVersion), opts); err != nil {
		log.Fatal(err.Error())
	}
}

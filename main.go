// Command terraform-provider-strato is the Terraform provider for Strato.
package main

import (
	"context"
	"flag"
	"log"

	"github.com/hashicorp/terraform-plugin-framework/providerserver"

	"github.com/stratocloud/terraform-provider-strato/internal/provider"
)

// version is set by the release build.
var version = "dev"

func main() {
	debug := flag.Bool("debug", false, "run the provider so that a debugger can attach")
	flag.Parse()
	err := providerserver.Serve(context.Background(), provider.New(version), providerserver.ServeOpts{
		Address: "registry.terraform.io/stratocloud/strato",
		Debug:   *debug,
	})
	if err != nil {
		log.Fatal(err)
	}
}

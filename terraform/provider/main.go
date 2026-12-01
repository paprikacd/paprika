// Command terraform-provider-paprika serves the Paprika Terraform provider over the plugin protocol.
package main

import (
	"context"
	"flag"
	"log"

	"github.com/hashicorp/terraform-plugin-framework/providerserver"

	"github.com/benebsworth/paprika/terraform/provider/internal/provider"
)

// version is set when the provider is built; a development build says dev.
var version = "dev"

func main() {
	var debug bool
	flag.BoolVar(&debug, "debug", false, "run the provider with support for debuggers")
	flag.Parse()
	err := providerserver.Serve(context.Background(), provider.New(version), providerserver.ServeOpts{
		Address: "registry.terraform.io/paprikacd/paprika",
		Debug:   debug,
	})
	if err != nil {
		log.Fatal(err)
	}
}

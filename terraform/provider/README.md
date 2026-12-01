# Paprika Terraform provider

This provider manages Paprika Insights dashboards and saved queries as Terraform resources. It talks to the
Insights routes of the Paprika API server (`/api/insights`) and marks everything it writes as managed by
`terraform`, so the console shows a managed dashboard read only and refuses a save that would overwrite it.

The provider is not published. It has no registry address and no release workflow, and the owner decides when it
is published. Until then, build it from this directory and use it through a development override.

## Build

From `terraform/provider`:

    go build -o bin/terraform-provider-paprika .

The binary must be named `terraform-provider-paprika`. The module is separate from the Paprika server module, so
its dependencies do not enter the server's `go.mod`.

## Use it with a development override

Create a Terraform CLI configuration file that points the provider's source at the directory holding the binary:

    provider_installation {
      dev_overrides {
        "paprikacd/paprika" = "/absolute/path/to/terraform/provider/bin"
      }
      direct {}
    }

Then point Terraform at that file with `TF_CLI_CONFIG_FILE`. With a development override, Terraform does not run
`terraform init` for this provider, and it prints a warning that it is using an override. That is expected.

## Provider block

    provider "paprika" {
      endpoint         = "https://paprika.example"   # or PAPRIKA_SERVER
      token            = var.paprika_token            # or PAPRIKA_TOKEN; sensitive, optional for a development server
      managed_source = "github.com/acme/dashboards" # required: what the ownership record names
    }

`managed_source` is the source the server records beside each managed dashboard, such as a repository and path.
It takes 1 to 200 printable ASCII characters. It is named `managed_source` rather than `source` because Terraform
reserves `source` inside a provider block.

## A dashboard as a document

    resource "paprika_insights_dashboard" "checkout" {
      document = file("checkout.yaml") # JSON or YAML; rows are allowed
      adopt    = false
    }

`id`, `document_json`, `etag` and `managed_at` are computed. `document_json` is the saved document in canonical
form, so a change that only reformats the document plans nothing. Set `adopt = true` to take over a dashboard that
exists and is not managed, or one that another source manages. Import an existing dashboard by its id:

    terraform import paprika_insights_dashboard.checkout checkout-health

The saved-query resource, `paprika_insights_saved_query`, takes the same arguments and imports the same way.

## Tests

    TF_ACC=1 go test ./...

The acceptance tests run Terraform against an in-memory fake of the Insights routes. They use the Terraform binary
at `bin/ci-tools/terraform` in the repository root when it exists, and otherwise the one on `PATH`.

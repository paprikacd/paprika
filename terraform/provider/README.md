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
      endpoint       = "https://paprika.example"    # or PAPRIKA_SERVER
      token          = var.paprika_token            # or PAPRIKA_TOKEN; sensitive, optional for a development server
      managed_source = "github.com/acme/dashboards" # required: what the ownership record names
    }

`managed_source` is the source the server records beside each managed dashboard, such as a repository and path.
It takes 1 to 200 printable ASCII characters. It is named `managed_source` rather than `source` because Terraform
reserves `source` inside a provider block.

## Signing in

The provider takes the server and the sign-in from the first place that names them. For the endpoint, that is the
`endpoint` attribute, then `PAPRIKA_SERVER`, then `server` in the CLI configuration file. For the credential, it is
the `token` attribute, then `PAPRIKA_TOKEN`, then `token` in that file (sent as a bearer token), then `username` and
`password` in that file (sent as basic credentials). A person who has run `paprika login` can therefore run
`terraform apply` with no token in the configuration.

The CLI configuration file is `~/.paprika/config.yaml`. The provider reads only its `server`, `username`, `password`,
`token` and `tokenExpiresAt` keys. The file's credentials are sent only to the server the file names: when the
endpoint in use is another server, or the file names none, they are not sent. When the file's token has expired,
configuring the provider stops with a message to run `paprika login` again. A credential is never written to state,
a plan, a log or an error.

## A dashboard as a document

    resource "paprika_insights_dashboard" "checkout" {
      document = file("checkout.yaml") # JSON or YAML; rows are allowed
      adopt    = false
    }

## A dashboard as typed blocks

    resource "paprika_insights_dashboard" "checkout" {
      dashboard_id     = "checkout-health"
      title            = "Checkout health"
      time_range       = "6h"
      refresh_interval = 30

      widget {
        id       = "requests"
        title    = "Request rate"
        type     = "stat"
        provider = "prom-main"
        query    = "sum(rate(http_requests_total[5m]))"
        unit     = "req/s"
        color    = "#2f9e44"
        options  = jsonencode({ decimals = 1, showSparkline = true })
        layout   = { x = 0, y = 0, w = 6, h = 2 }
      }
    }

Set either `document` or the typed form, not both. The typed form needs `dashboard_id`. Values that have no typed
attribute (`annotation_source` on a widget, `options`, `config`, `query_ref`, `drilldowns`, `selection_bindings`, and
the `extra` objects at either level) are JSON written with `jsonencode()`. The typed form writes its keys in the order
of the published schema, then the keys of `extra` in the order written. In the typed form `document` stays null: the
typed attributes are the configuration, and `document_json` is the one whole-document view of the saved dashboard. A formatting-only change inside them plans nothing. An `extra` key that
a typed attribute already writes is refused at plan time.

`id`, `document_json`, `etag` and `managed_at` are computed. `document_json` is the saved document in canonical
form. Set `adopt = true` to take over a dashboard that exists and is not managed, or one that another source
manages. `managed_at` is set only while the server names `terraform` as the manager and this configuration's
`managed_source` as the source. A dashboard that was released, or taken over by someone else, shows null there, and
the next plan writes it again even when its document is unchanged.

Import always fills `document` with the saved document as JSON, whichever form wrote it. A user who wants the typed
form writes the blocks, or prints them with `paprika-insights convert --to terraform`, and sets `adopt = true`.
An imported dashboard that this configuration does not manage therefore plans an update: its managed time is not
this configuration's, so the first plan writes it again. An apply with `adopt = false` is refused while nobody
manages it or another source does, and `adopt = true` takes it over. Import by id:

    terraform import paprika_insights_dashboard.checkout checkout-health

The saved-query resource, `paprika_insights_saved_query`, takes the same arguments and imports the same way.

## Tests

    TF_ACC=1 go test ./...

The acceptance tests run Terraform against an in-memory fake of the Insights routes. They use the Terraform binary
at `bin/ci-tools/terraform` in the repository root when it exists, and otherwise the one on `PATH`.

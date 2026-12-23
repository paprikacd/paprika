# Dashboards as code

An Insights dashboard is one JSON document. You can keep it in a repository as
JSON or as YAML, check it without a server, and convert between the two with
the `paprika-insights` binary.

This guide covers what is built today: YAML and JSON sources, rows, TypeScript
programs, Terraform resources, `convert`, `synth`, `lint`, and the
`paprika insights` commands that compare files with a server and apply them.

<Figure title="Insights · Side-by-Side YAML & JSON Dashboard Source" badge="Demo Explorer · Dashboards as code" href="https://paprikacd.github.io/paprika/demo/dashboard/insights/?example=1&dashboard=example-paprika-storefront-service" cta="Try Dashboard as Code in Demo Explorer" caption="Inspect and edit canonical YAML or JSON alongside the live dashboard canvas, validate documents before applying, and export portable bundles.">

![Paprika Insights showing the Storefront Service Health dashboard beside the live Dashboard source YAML and JSON editor](../images/insights-dashboards-as-code.png)

</Figure>

<Tip title="Copy ready-to-paste snippets for every chart type">
Open the [live Chart Types browser](https://paprikacd.github.io/paprika/demo/dashboard/insights/?view=charts) to switch any of the 36 chart types between **JSON**, **YAML**, **TypeScript**, and **Terraform** snippets.
</Tip>

## What a source file holds

A `.json`, `.yaml` or `.yml` file holds one of:

- one dashboard;
- a bundle, which is the library file the console exports: an object with
  `kind: PaprikaDashboardLibrary`, `schemaVersion: 1`, a `dashboards` list and
  a `savedQueries` list;
- a list, each item a dashboard or a bundle;
- in YAML, several documents separated by `---`, each a dashboard or a bundle.

A directory is read recursively for those three extensions, in name order. Two
sources that define the same dashboard id, or the same saved query id, are an
error that names both files.

## YAML

<Warning title="YAML 1.2 strictness">
Paprika reads YAML 1.2 (`yes`, `no`, `on`, `off`, and `2026-12-01` are strings; only `true` and `false` are booleans; aliases `*name` are rejected). Older YAML 1.1 parsers such as PyYAML interpret the layout key `y` as boolean `true`—always use a YAML 1.2 reader.
</Warning>

The YAML reader accepts what the console's code panel accepts:

- YAML 1.2. `yes`, `no`, `on` and `off` are strings, and so is a date such as
  `2026-12-01`. Only `true` and `false` are booleans.
- A key may appear once in a mapping.
- These files are YAML 1.2. A YAML 1.1 tool, such as PyYAML, reads some plain
  words differently: `yes` and `on` as booleans, an unquoted date as a date, and
  the layout key `y` as `true`. Use a YAML 1.2 reader on them.
- Aliases (`*name`) are refused. Write the value again.
- A dashboard is at most 256 KiB.

A YAML dashboard has the same fields as the JSON one:

```yaml
schemaVersion: 1
id: checkout-health
title: Checkout health
timeRange: 6h
refreshInterval: 30
widgets:
  - id: request-rate
    title: Request rate
    type: stat
    providerId: prom-main
    query: sum(rate(http_requests_total{service="checkout"}[5m]))
    unit: req/s
    options:
      decimals: 1
      showSparkline: true
      sparklinePlacement: side
    layout: { x: 0, y: 0, w: 3, h: 2 }
```

## Rows

A source may give `rows` in place of a `layout` on each widget. A row places
its widgets, so there are no coordinates to work out:

```yaml
schemaVersion: 1
id: checkout-health
title: Checkout health
timeRange: 6h
refreshInterval: 30
rows:
  - h: 2
    widgets:
      - id: requests
        title: Request rate
        type: stat
        providerId: prom-main
        query: sum(rate(http_requests_total{service="checkout"}[5m]))
        unit: req/s
      - id: errors
        title: Error ratio
        type: stat
        providerId: prom-main
        query: sum(rate(http_requests_total{service="checkout",code=~"5.."}[5m])) / sum(rate(http_requests_total{service="checkout"}[5m])) * 100
        unit: "%"
  - widgets:
      - id: latency
        title: Latency
        type: timeseries
        span: 8
        providerId: prom-main
        query: histogram_quantile(0.95, sum by (le) (rate(http_request_duration_seconds_bucket{service="checkout"}[5m])))
        unit: s
      - id: by-route
        title: Requests by route
        type: bar
        span: 4
        providerId: prom-main
        query: sum by (route) (rate(http_requests_total{service="checkout"}[5m]))
        unit: req/s
```

Here the two stats take six columns each and two rows, and the second row starts
under them: the chart takes eight columns and the bars four, both four rows tall.

The rules:

- The grid has 12 columns. Rows run from the top down.
- A widget's `span` is the number of columns it takes, from 1 to 12. Widgets
  without `span` share the columns the spans leave. When the columns do not
  divide evenly, the leftmost widgets take one more.
- A widget's height is its own `h`, or else its row's `h`, or else 4. A row is
  as tall as its tallest widget.
- A widget in a row must not carry `layout`, and a dashboard has `rows` or
  `widgets`, not both.

Rows exist only in a source. Reading a source writes `layout` on every widget
and removes `rows`, `span` and `h`, so what is saved and what `convert` prints
is an ordinary dashboard.

## TypeScript

A dashboard can also be written as a TypeScript program. The package
`@paprika/insights`, in `sdk/typescript` of this repository, gives the program
its types and its builders. It has no dependencies. It is not published
anywhere, so it is used from a checkout.

`paprika-insights synth` runs a program with Node and writes the documents it
exports. It needs Node 22.18 or later, found on `PATH` or named by
`PAPRIKA_NODE`. It finds the package in one of two ways:

- install it by path in the directory that holds the program, with
  `npm install /path/to/paprika/sdk/typescript`. That directory's
  `package.json` needs `"type": "module"`, because Node reads the `.ts` file
  as a module;
- or name the package's directory on each run, with
  `--package /path/to/paprika/sdk/typescript`, or with the environment variable
  `PAPRIKA_INSIGHTS_PACKAGE`. The flag wins over the variable.

A small program, with a row of two stats and a full-width chart:

```ts
import { Dashboard, row, stat, timeseries } from "@paprika/insights"

export default new Dashboard("checkout-health", {
  title: "Checkout health",
  timeRange: "6h",
  refreshInterval: 30,
  rows: [
    row({ h: 2 },
      stat("requests", "Request rate", { providerId: "prom-main", query: 'sum(rate(http_requests_total{service="checkout"}[5m]))', unit: "req/s", span: 6 }),
      stat("errors", "Error ratio", { providerId: "prom-main", query: 'sum(rate(http_requests_total{service="checkout",code=~"5.."}[5m])) / sum(rate(http_requests_total{service="checkout"}[5m])) * 100', unit: "%", span: 6 }),
    ),
    row({},
      timeseries("latency", "Latency", { providerId: "prom-main", query: 'histogram_quantile(0.95, sum by (le) (rate(http_request_duration_seconds_bucket{service="checkout"}[5m])))', unit: "s", span: 12 }),
    ),
  ],
})
```

With the package installed, `synth` prints the dashboard as YAML:

```sh
paprika-insights synth dashboards/checkout.ts --to yaml
```

Without installing it, add the flag: `paprika-insights synth --package /path/to/paprika/sdk/typescript dashboards/checkout.ts --to yaml`.
`synth` takes `--to` (`json`, `yaml` or `typescript`) and `--out` as `convert` does, and checks
every document as a save would. A source that throws, prints nothing usable,
or runs longer than 30 seconds is an error, and the output names the file.

The other way round, `convert` prints a dashboard as a program:

```sh
paprika-insights convert --to typescript dashboards/checkout.yaml --out dashboards/checkout.ts
paprika insights export --as typescript --out dashboards/
```

The second writes one `.ts` file for each dashboard the server holds. A printed
program imports `@paprika/insights`, so it is read back with `synth`.

## Terraform

A dashboard or a saved query can be a Terraform resource. The provider is in
`terraform/provider` of this repository, as a Go module of its own. It is not
published anywhere, so build it and use it through a development override:

```sh
cd terraform/provider
go build -o bin/terraform-provider-paprika .
```

```hcl
# A Terraform CLI configuration file, named by TF_CLI_CONFIG_FILE.
provider_installation {
  dev_overrides {
    "paprikacd/paprika" = "/path/to/paprika/terraform/provider/bin"
  }
  direct {}
}
```

With an override in place Terraform needs no `terraform init` for this provider,
and it prints a warning that an override is in use.

The provider block names the source that the server records beside everything
this configuration writes:

```hcl
terraform {
  required_providers {
    paprika = { source = "paprikacd/paprika" }
  }
}

provider "paprika" {
  managed_source = "github.com/acme/dashboards" # 1 to 200 printable ASCII characters
}
```

That is the whole block for a person who has run `paprika login`: the provider
reads the server and the sign-in from the CLI's own file,
`~/.paprika/config.yaml`, so Terraform is handed no credential. The argument is
`managed_source` because Terraform keeps the name `source` for itself in a
provider block.

The server is the first of these that is set: the `endpoint` argument, the
`PAPRIKA_SERVER` environment variable, the `server` in the CLI's file. The
sign-in is the first of: the `token` argument, `PAPRIKA_TOKEN`, the token in the
CLI's file, the user name and password in the CLI's file. The file's sign-in is
sent only to the server the file names (the same scheme, host and port). Point
the provider at any other server and it sends nothing from the file. An expired
sign-in in the file stops the run with a message to run `paprika login` again.
No token or password is written to the state, a plan or an error.

A dashboard takes one of two forms. The first is a whole document, from a JSON
or YAML file, with rows allowed:

```hcl
resource "paprika_insights_dashboard" "checkout" {
  document = file("${path.module}/checkout.yaml")
}
```

The second is typed attributes and one `widget` block for each widget:

```hcl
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
    query    = "sum(rate(http_requests_total{service=\"checkout\"}[5m]))"
    unit     = "req/s"
    options  = jsonencode({ decimals = 1, showSparkline = true })
    layout   = { x = 0, y = 0, w = 6, h = 2 }
  }
}
```

In the typed form each attribute is the document's key in snake case, with two
exceptions: `dashboard_id` is the document's `id`, and a widget's `provider` is
its `providerId`. The parts of a dashboard whose shape depends on the chart type
are JSON, written with `jsonencode()`: `options`, `config`, `query_ref`,
`drilldowns`, `selection_bindings` and `annotation_source` on a widget, and
`variables`, `custom_time_range`, `annotation_source`, `covers` and
`trace_capture` on the dashboard. `extra`, at either level, takes any key the typed form does not
name. A widget's `layout` is written in full; rows are for the document form.

A saved query is a document:

```hcl
resource "paprika_insights_saved_query" "request_rate" {
  document = jsonencode({
    schemaVersion = 1
    id            = "request-rate"
    name          = "Request rate"
    providerId    = "prom-main"
    kind          = "metrics"
    query         = "sum(rate(http_requests_total[5m]))"
  })
}
```

What to expect from a plan:

- Documents are compared as values. A change of formatting, key order or
  quoting, or `30.0` for `30`, plans nothing.
- A dashboard changed on the server shows as an update that puts the
  configuration back. A dashboard deleted on the server is planned for creation.
- `document_json` is the saved document with its keys sorted, and it is where a
  plan shows a change to a document most clearly.
- What the server refuses, it refuses at apply, in its own words. A dashboard
  that fails the schema, for example, fails with
  `required dashboard field "refreshInterval" is missing`.

Everything the provider writes is a managed dashboard (see below), with
`terraform` as the manager and `managed_source` as the source. So:

- Creating a resource for a dashboard that already exists is refused. Set
  `adopt = true` on the resource to take over one that is not managed, or one
  that another manager or another source owns.
- After `paprika insights release` or a release from the console, the dashboard
  is no longer Terraform's. The next plan says so, as an update to `managed_at`
  even when the document has not changed, and the apply is refused until the
  resource has `adopt = true`. The same happens when another manager or another
  source takes the dashboard over.
- `terraform destroy` deletes the dashboard from the server.

To bring existing dashboards under Terraform, print them. `convert` and
`export` write the typed form, laid out as `terraform fmt` lays it out:

```sh
paprika-insights convert --to terraform dashboards/checkout.yaml --out dashboards/checkout.tf
paprika insights export --as terraform --out dashboards/
```

Then apply with `adopt = true` on each resource. That is what puts a dashboard
that already exists under Terraform.

`terraform import` is for a dashboard this configuration already manages whose
state was lost:

```sh
terraform import paprika_insights_dashboard.checkout checkout-health
```

An import records the saved document in the document form. A resource written
in the typed form therefore shows one update on its first plan after an import,
which leaves the saved dashboard as it was.

Terraform files are not read by `convert`, `lint`, `plan` or `apply`. A
Terraform configuration is a program, and `terraform plan` and
`terraform apply` are what run it.

`lint`, `plan` and `apply` do not read a `.ts` file: `lint` refuses one and says
to run `synth`, and `plan` and `apply` read only the JSON and YAML sources. To
check or apply a program, synthesise it first, and give them the YAML or JSON
that `synth` writes.

## Convert

```sh
paprika-insights convert --to yaml dashboards/checkout.json
paprika-insights convert dashboards/checkout.yaml --to json --out checkout.json
paprika-insights convert --to typescript dashboards/checkout.yaml --out dashboards/checkout.ts
paprika-insights convert --to terraform dashboards/checkout.yaml --out dashboards/checkout.tf
cat checkout.yaml | paprika-insights convert --from yaml --to json -
```

- `--to` is `yaml`, `json`, `typescript`, or `terraform`.
- `--from` is taken from the file's extension, and is required when the source
  is standard input (`-`).
- `--out` names a file to write. Without it the result goes to standard output.
  `convert` refuses to overwrite its own input.
- Flags may stand before or after the path.

Every dashboard is checked as a save would check it. If one has an error,
`convert` prints the findings to standard error, writes nothing and exits
with 1. Warnings are printed and do not stop it.

One dashboard prints as that dashboard. Anything more prints as a bundle.

The output keeps the order of the document's keys. YAML output never wraps a
line, and quotes a string only where YAML would otherwise read it as something
else.

## Lint

```sh
paprika-insights lint dashboards/
```

`lint` reads JSON and YAML sources, with or without rows, and reports the same
findings a save reports. It exits with 0 when no document has an error, 1 when
one does, and 2 when a path cannot be read.

## Plan, apply and export

The `paprika` command talks to a server with the sign-in and the server URL it
already uses. Its `insights` commands work on the server's dashboards and saved
queries.

```sh
paprika insights export --as yaml --out dashboards/
paprika insights plan dashboards/
paprika insights apply --source git@example.com:team/dashboards.git dashboards/
paprika insights release checkout-health
```

- `export` writes the server's dashboards and saved queries. Without ids it
  writes all of them. `--as` is `json` (the default), `yaml`, `typescript`, or
  `terraform`. With `--out DIR`
  it writes one file for each document, `DIR/<id>.<ext>`, and saved queries go
  to `DIR/saved-queries/`. Without `--out` it writes one bundle to standard
  output.
- `plan` reads the sources, compares them with the server, and prints one line
  for each document that would be created, updated or deleted. An update lists
  what differs: changed top-level fields, and widgets added, removed or changed
  by id. Unchanged documents are counted, not listed. The exit code is 0 when
  nothing would change, 2 when something would, and 1 on an error. `--prune`
  also plans the deletion of managed documents from the source that the sources
  no longer hold.
- `apply` does what `plan` shows. First it checks every document as a save would,
  and if any has an error it stops and sends nothing. Then it writes the creates
  and updates in plan order, saved queries first. Each write names the version
  the plan read, so a document changed on the server since then is refused, not
  overwritten. With `--prune` it deletes after the writes. `--dry-run` stops
  after the plan.
- `--source` names where the documents come from, such as a repository and path.
  It is recorded on each write. Without it, `apply` uses the origin remote of the
  working directory. If there is no origin remote and no `--source`, it stops
  with a usage error. A source is 1 to 200 printable ASCII characters.
- `--adopt` takes over a document that exists and is not managed, or one that is
  managed from another source. Without it those writes are refused.
- Writing stops at the first refusal. The output says which documents were
  written, which one was refused and why, and which were not written, and the
  command exits with 1. Documents written before the refusal stay written.
- `release` removes the managed record from a dashboard, or from a saved query
  with `--saved-query`. The document stays, as an ordinary one.

## Managed dashboards

A dashboard or saved query that `apply` writes is managed. The server keeps a
small record beside it: who applied it (`cli`, `terraform` or `mcp`), from which
source, and when. The record is not part of the document, so an export carries
nothing about it, and the saved JSON stays the same.

While the record is there, a save that does not come from the same manager and
source is refused with HTTP 409 and a message that says what to do:

- a save from the console, or any save without the ownership headers, is refused
  with `this dashboard is managed by cli from <source>; change it there, or release
  it first`;
- a save from another source, or from another manager, is refused with
  `this dashboard is managed by <manager> from <source>; adopt it to take it over`;
- a managed save onto a dashboard that exists and is not managed is refused with
  `this dashboard exists and is not managed; adopt it to take it over`.

To change a managed dashboard, change it in its source and apply again. To take
it over from the console, release it first. `--adopt` is for the cases where a
person has decided that the source should take over. A restore of an old
revision is a save from the console, so it is refused too.

The record guards against accidents. It is not access control: anyone who can
write Insights can still apply, adopt or release a dashboard, and the server
does not check who the applier is.

## Through Observe MCP

Agents connected to `/observe/mcp` can run the same dashboards-as-code workflow without shelling out to the CLI:

- `convert_dashboard` (`paprika:observe`) — convert a dashboard between YAML (`rows` shorthand) and canonical JSON.
- `plan_dashboards` (`paprika:observe`) — compare submitted YAML/JSON sources against the server and return planned creates, updates, deletes (with `prune: true`), and exact ETags.
- `apply_dashboards` (`paprika:observe` + `paprika:insights:write`) — validate and commit the planned batch with the returned ETags, optionally stamping a managed `source` (`manager: mcp`) and `prune: true` for source-owned documents.
- `release_dashboard` (`paprika:observe` + `paprika:insights:write`) — remove the managed ownership record so a dashboard or saved query can be edited interactively in the console again.

## In the chart browser

**Insights → Chart types** shows every chart type, and a page for each with
live examples. Under the example is its widget in four forms, chosen with a switch: JSON, YAML, TS
(a TypeScript program) and TF (a Terraform `widget { ... }` block for the
`paprika` provider, `paprikacd/paprika`). A Copy button copies the form on screen, ready to
paste into a source file. A form that has no text for an example says so in
place of the source; TF needs a layout of four whole numbers.

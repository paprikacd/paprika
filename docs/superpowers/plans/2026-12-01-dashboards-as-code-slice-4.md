# Dashboards as code, slice 4: Terraform

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** A dashboard and a saved query can be managed as Terraform resources, and any saved dashboard can be printed as HCL that applies back to the same document.

**Architecture:** `terraform/provider` is a Go module of its own, built with the Terraform plugin framework, that talks to the Insights REST API at `/api/insights` and marks what it writes as managed by `terraform`. `internal/insights/ascode` gains a Terraform printer in the main module. One fixture of printed HCL is read by both: the printer must produce it, and the provider must apply it to the document it was printed from.

**Tech Stack:** Go 1.26, `terraform-plugin-framework`, `terraform-plugin-testing`, Terraform 1.14.6 (the version `hack/ci/tools.sh` pins).

**Spec:** `docs/superpowers/specs/2026-12-01-dashboards-as-code-design.md` (sections 5, 8 and 13).

## Global Constraints

- The provider is a separate module (`terraform/provider/go.mod`, module path `github.com/benebsworth/paprika/terraform/provider`). It does not import the main module, and the main module does not import it. Its dependencies never enter the root `go.mod`.
- Provider type name `paprika`; resources `paprika_insights_dashboard` and `paprika_insights_saved_query`. Unpublished: no registry, no release workflow.
- Every write carries `Paprika-Managed-By: terraform` and `Paprika-Managed-Source: <the provider's source>`; `adopt = true` on a resource adds `Paprika-Managed-Adopt: true`.
- Documents compare as JSON values. Formatting, key order and `30.0` against `30` never show as a change in a plan.
- The token is a sensitive attribute and is never logged or put in an error.
- The state holds nothing the server does not: the document, its ETag and the ownership fields.
- Commit messages follow the repository's style. No AI attribution lines. A shell hook rewrites `grep`, `cat`, `ls`, `find`, `head`, `tail`; prefix a raw command with `rtk proxy`.

## Review Focus

- A dashboard changed in the console after a release: the next plan shows the drift as a change to the document, not an error. Pinned by Task 1.
- A dashboard deleted on the server: the next plan proposes to create it again. Pinned by Task 1.
- Two resources with the same dashboard id in one configuration: the second write is refused by the server's ETag rule, and the error names the id. Pinned by Task 1.
- A widget field the provider's typed attributes do not name: it is written through `extra`, never dropped. Pinned by Task 2.
- A query holding a dollar-brace or percent-brace sequence, a quote, a backslash or a newline: the printed HCL is valid and applies to the same string. Pinned by Task 3.

---

### Task 1: The provider, with a document attribute

**Files:** Create `terraform/provider/go.mod`, `main.go`, `internal/provider/provider.go`, `client.go`, `dashboard_resource.go`, `saved_query_resource.go`, `document.go` (canonical JSON, equality, the YAML reader and the rows compiler), tests beside each, `README.md`. Modify `.github/workflows/ci.yml` and `hack/ci/jobs/terraform.sh` (one step).

**Interfaces (produces):**

The provider's source argument is `managed_source`, not `source`: Terraform 1.14.6 reserves `source` inside a provider block and refuses it.

```hcl
provider "paprika" {
  endpoint = "https://paprika.example"    # or PAPRIKA_SERVER
  token    = var.paprika_token            # or PAPRIKA_TOKEN; sensitive
  managed_source = "github.com/acme/dashboards" # required: what the ownership record names
}

resource "paprika_insights_dashboard" "checkout" {
  document = file("checkout.yaml") # JSON or YAML; rows allowed
  adopt    = false
}
# computed: id (the document's id), document_json (the saved document, canonical), etag, managed_at
```

- `document` is read as YAML 1.2 or JSON with the rules of the main module's reader (unique keys, no aliases). The provider has its own small reader and rows compiler, held to the shared fixtures `docs/design/insights/conformance/yaml.json` and `rows.json`.
- Create sends `If-None-Match: *`; update sends `If-Match` with the stored ETag; delete sends `If-Match`. A 409 or 412 becomes a diagnostic carrying the server's `error` text.
- Read gets the document. A 404 takes the resource out of state. The plan compares the configured document with `document_json` as JSON values, so a difference that is only formatting plans nothing.
- Import by id fills `document` with the saved document as JSON.
- `paprika_insights_saved_query` is the same with the saved-query routes.
- The `terraform` CI job gains a step, "Test the Terraform provider": `go test ./...` in `terraform/provider` with `TF_ACC=1` and the pinned Terraform, in `ci.yml` (with Go set up for the job) and its local mirror.

- [ ] Tests with `terraform-plugin-testing` against an `httptest` server that implements the dashboard and saved-query routes with ETags and the ownership rules: create, no-op plan, update, import, delete; a formatting-only change is a no-op; drift after an outside edit shows as an update; a 404 leads to re-creation; a refusal surfaces the server's message; the three headers are sent; the token never appears in output.
- [ ] `cd terraform/provider && TF_ACC=1 go test ./...` passes; `go test ./internal/cicontract/` passes in the main module. Commit.

### Task 2: Typed widgets

**Files:** Modify `terraform/provider/internal/provider/dashboard_resource.go`; create `dashboard_model.go` (the HCL model to a document and back), tests.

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
    query    = "sum(rate(http_requests_total[5m]))"
    unit     = "req/s"
    options  = jsonencode({ decimals = 1, showSparkline = true })
    layout   = { x = 0, y = 0, w = 6, h = 2 }
  }
}
```

- Exactly one of `document` and the typed form. Typed top-level attributes: `dashboard_id`, `title`, `description`, `folder`, `time_range`, `refresh_interval`, `time_zone`, and free-form JSON values written with `jsonencode()`: `custom_time_range`, `variables`, `annotation_source`, `covers`, `extra`.
- `widget` blocks in order. Typed: `id`, `title`, `type`, `provider` (the document's `providerId`), `query`, `unit`, `description`, `color`, `plugin_id`, `data_kind`, `layout` (an object of four numbers). Free-form JSON values written with `jsonencode()` and passed through as written, keys included: `query_ref`, `annotation_source`, `options`, `config`, `drilldowns`, `selection_bindings`, `extra`. They are JSON strings, not dynamic attributes, because terraform-plugin-framework 1.19 refuses a dynamic type inside a repeated block.
- `extra` at either level is a JSON object merged into the document last; a key that a typed attribute or another free-form attribute already writes is an error, raised at plan time.
- A free-form value that is not valid JSON is an error at plan time, naming the attribute and the widget. A formatting-only change inside a JSON value (spacing, key order, `30.0` for `30`) plans nothing.
- The mapping is exact in both directions: a document built from blocks, read back from the server, plans no difference.

- [ ] Tests: the example above applies to the expected document, and a second plan is empty; every typed attribute maps to its JSON key; `extra` survives; a clash between `extra` and a typed attribute is refused at plan time; `document` together with a block is refused.
- [ ] Commit.

### Task 3: The Terraform printer and the shared fixture

**Files:** Main module: create `internal/insights/ascode/print_terraform.go` and its test; create `docs/design/insights/conformance/terraform-printed.json`; modify `print.go` (`FormatTerraform`, accepted names `terraform`, `tf`, `hcl`), `cmd/paprika-insights/convert.go`, `cmd/paprika/insights.go` (files end `.tf`), the convert endpoint and the MCP `convert_dashboard` tool. Provider module: `printed_fixture_test.go`.

- A dashboard prints as one `resource "paprika_insights_dashboard" "<name>"` in the typed form. `<name>` is the id with every character outside `[a-z0-9_]` replaced by `_`, prefixed with `d_` when it starts with a digit. A saved query prints as `resource "paprika_insights_saved_query"` with `document = jsonencode({...})`. A bundle prints its resources one after another, saved queries first.
- Values print as HCL: strings double-quoted with the quote, the backslash, newline and tab escaped, and each template opener (dollar-brace, percent-brace) doubled so it stays literal; numbers as written; objects with `=`; keys quoted unless they are HCL identifiers. A free-form key (`options`, `extra` and the others of Task 2) prints as `jsonencode({...})` with HCL object syntax inside, so `options = jsonencode({ decimals = 1, showSparkline = true })`.
- `PrintWidget` for Terraform prints one `widget { ... }` block.
- The fixture holds the documents of `typescript-printed.json` with their HCL. Main module: the printer's output equals it (the update switch rewrites it). Provider module: each `terraform` text is applied against the test server and the document written equals `json`.
- [ ] One whole-corpus check by hand, recorded in the commit message: every starter and catalogue document printed, applied and compared.
- [ ] Commit.

### Task 4: Terraform in the chart browser and the guide

- [ ] `chart-sources.generated.json` gains a `terraform` text for each widget; the chart browser's switch gains **Terraform** (shown as `TF`, accessible name `Terraform`).
- [ ] The guide gains "Terraform": building the provider, a development override in the Terraform CLI configuration, the provider block, a dashboard as a document and as typed blocks, `adopt`, import, and what a managed dashboard means for the console.
- [ ] The chart browser's unit tests and browser suite pass. Commit.

# Dashboards as code: design

Date: 2026-12-01

Status: the owner approved the approach, the ownership default and the publishing default on 2026-12-01 ("proceed with the recommendations for dashboards as code"). Everything else in this document is my call unless it says otherwise, and is open to correction.

## Intent

The owner asked for "something like vercel-labs/ui but for Paprika dashboards", with charts represented "as yaml, json, typescript (special sdk, think terraform), and terraform", and all of it "entirely manageable via mcp".

vercel-labs/ui is one core of UI behaviours with an adapter for each of six frameworks, written for agents to build with. Read the same way, the request is:

- one dashboard model;
- an adapter for each way of writing it;
- every step (write, check, preview, compare with the server, ship) available to an agent over MCP.

Why it matters: a team keeps dashboards in a repository beside the service they describe, reviews changes to them, and rolls them out the way it rolls out everything else. An agent writes or edits a dashboard in whichever form the repository uses, and proves it before anyone looks.

## Goals

1. A dashboard can be written as YAML, JSON, a TypeScript program or a Terraform resource, and every form produces the same saved document.
2. Any saved dashboard can be exported in each of the four forms, and the export reproduces it exactly when applied again.
3. A set of files can be compared with a server (a plan) and applied to it, from the command line and over MCP.
4. A dashboard that came from code says so, and cannot be edited by accident in the console.
5. The chart browser on the public demo shows every chart example in all four forms, with a Copy button.

## Non-goals

- A new saved format. The saved document stays `schemaVersion: 1`, as defined by `ui/src/features/insights/schema.ts` and published as `docs/design/insights/dashboard.schema.json`.
- A protobuf model of the dashboard. The owner's standing rule is protobuf for data models; they accepted an exception here. Protobuf's JSON form cannot write today's document: a plugin's `config` is typed by a sibling `id`, and names such as `stacked-timeseries` are not valid enum names. It would mean a version 2 format and a migration of every saved dashboard.
- Publishing. The Terraform provider and the TypeScript package are built in this repository and published nowhere until the owner says so.
- Running a TypeScript program or evaluating Terraform on the server or inside an MCP tool. Those run on the author's machine.
- The compact "sketch" format of the 30 November engine design (Track 4). Its row layout is adopted here; the rest of it stays a separate question.
- Git synchronisation by the server (polling a repository). Apply is always started by a person, a pipeline or an agent.
- Moving one set of sources between servers whose providers have different ids. A source set targets one server. TypeScript and Terraform have variables of their own for this; YAML and JSON do not get a mapping mechanism yet.
- Drawing a dashboard that is not saved. `render_dashboard` takes a saved id and its renderer loads the saved document; rendering a draft is the drafts work of the 30 November design. Before an apply, the check is a dry run that runs each query (`validate_dashboard` with `execute`); the picture comes after.

## Anti-goals

- Two forms of one dashboard that disagree. Every printer and parser is held to a round-trip test over every starter and every example dashboard.
- A second implementation of validation. Every path into the server goes through the same schema pass and lint that a save in the console does (`insights.CheckDocument`).
- A code-managed dashboard quietly overwritten from the console, or a console edit quietly overwritten by the next apply.

## What exists today

| Piece | State |
|---|---|
| Saved document | JSON, `schemaVersion: 1`. Go holds it as raw JSON (`internal/insights/types.go`). |
| YAML | The console's code panel parses and writes it (`parseDashboard`, `serializeDashboard` in `schema.ts`: YAML 1.2, unique keys, no aliases, no merge keys, 256 KiB). The server, the CLI and MCP take JSON only. |
| Bundle | The console exports and imports a `PaprikaDashboardLibrary` envelope: `{ kind, schemaVersion, dashboards, savedQueries }`. |
| CLI | `paprika-insights lint PATH...` checks JSON files offline. The `paprika` CLI (cobra, with sign-in) has no Insights commands. |
| Server | `GET/PUT/DELETE /api/dashboards/{id}` with `ETag`, `If-Match` and `If-None-Match`; `POST /api/dashboards/validate`; revisions. Reached through the API server at `/api/insights`. A save records where it came from (`internal/insights/revisionsource`, today only `mcp`). |
| MCP | Create, update, patch, validate, render, query and revisions for dashboards and saved queries (`internal/observabilitygateway/insights_*.go`). The served instructions are capped at 4,096 characters. |
| TypeScript | No package. The example library is built by a private Python kit. |
| Terraform | No provider. `terraform/` is infrastructure. |

## Approaches

**A. Adapters around today's document (chosen by the owner).** The saved JSON stays the one model. Each form gets a parser, a printer, or both. Nothing saved changes, and every dashboard that exists can be exported in all four forms as soon as the printers exist. The cost is generators to write and keep honest, which the round-trip tests do.

**B. A protobuf model with everything generated.** One source for every language. Ruled out for the reason under Non-goals.

**C. The compact sketch as the code format.** The shortest to write, but a second format with a compile step: a Terraform plan would show the sketch while the server held something else. Ruled out as the code format. Its best idea, rows that place their tiles, is taken into A.

## Design

### 1. Forms

Two kinds of form:

- **Data forms: JSON and YAML.** The document itself. They can be parsed anywhere, including on the server and in an MCP tool.
- **Program forms: TypeScript and Terraform.** Code that produces the document. They are printed anywhere (printing is deterministic text generation) and are turned back into a document only by running them on the author's machine: `paprika-insights synth` for TypeScript, the provider for Terraform.

So conversion goes from JSON or YAML to any of the four, and from a program form to a data form only through its own tool. An MCP tool never executes code.

### 2. Sources

A source file holds one of:

- one dashboard;
- a bundle: the existing `PaprikaDashboardLibrary` envelope with `dashboards` and `savedQueries`;
- in YAML, several documents separated by `---`, each a dashboard or a bundle.

A directory is read recursively for `*.json`, `*.yaml` and `*.yml`, in name order. Two sources that define the same dashboard id, or the same saved query id, are an error that names both files.

### 3. YAML

The Go YAML reader must accept and refuse exactly what the console's reader does: YAML 1.2 scalars, unique keys, no anchors or aliases, no merge keys, 256 KiB for each dashboard. A fixture set under `docs/design/insights/conformance/yaml/` holds inputs with the expected JSON or the expected refusal. A Go test and a console test both read it, so the two readers cannot drift.

The YAML printer keeps the document's key order, writes strings plainly where YAML 1.2 allows and quotes them where a plain scalar would be read as another type (`1d` and `on` are safe, `1e3`, `0x1F` and `true` are not), and never wraps lines. This is what the console's own writer does. A YAML 1.1 tool reads some of these plain strings differently (`on` and `yes` as booleans, `2026-12-01` as a date, and the layout key `y` as `true`); the files are YAML 1.2 and the guide says so.

### 4. Rows

A dashboard source may give `rows` in place of a `layout` on each widget:

```yaml
rows:
  - h: 2
    widgets:
      - { id: requests, title: Request rate, type: stat, ... }
      - { id: errors, title: Error ratio, type: stat, ... }
  - widgets:
      - { id: latency, title: Latency, type: timeseries, span: 8, ... }
      - { id: slow, title: Slowest endpoints, type: table, span: 4, ... }
```

Rules:

- Rows run top to bottom. A row's widgets share its 12 columns equally unless a widget gives `span`. Spans in a row must add up to 12 or less.
- A widget's height is its own `h`, else the row's `h`, else 4. A row is as tall as its tallest widget.
- A widget in a row must not carry `layout`. A source may have `widgets` (with layouts) or `rows`, not both.
- Compiling writes `layout: { x, y, w, h }` on each widget and removes `rows`, `span` and `h`. The result is an ordinary saved document.

Rows exist in the sources only. Printers always write explicit layouts, so an export never depends on the compiler. The compiler exists twice, in Go and in the TypeScript package, about fifty lines each, held together by one fixture set under `docs/design/insights/conformance/rows/` that both test suites read.

### 5. Printers and the round-trip law

For every starter and every example dashboard `d`:

- `parse(print(d, yaml))` equals `d`;
- `parse(print(d, json))` equals `d`;
- `synth(print(d, typescript))` equals `d`;
- the document the provider computes from `print(d, terraform)` equals `d`.

"Equals" means equal as JSON values. These are required tests. The TypeScript and Terraform printers also have golden files for a handful of dashboards, so a change in their output is reviewed as text.

Printers exist for a whole dashboard, a bundle, and a single widget (the chart browser shows widgets).

### 6. Core package

A new Go package, `internal/insights/ascode`:

- `ParseSource(name, bytes, format)` returns dashboards and saved queries, with rows compiled.
- `ReadPaths(paths)` walks files and directories into one set, and reports duplicates.
- `Print(document, format)` and `PrintWidget(widget, format)`.
- `Plan(local, remote)` returns, for each dashboard and saved query: create, update, unchanged or (only when asked) delete, and for an update a short list of what differs: widgets added, removed and changed by id, and changed top-level fields.

It depends on `internal/insights` for checking and on nothing in the server.

### 7. Command line

Offline commands join `lint` in `paprika-insights`, which already ships with the server image and needs no sign-in:

- `paprika-insights convert --to yaml|json|typescript|terraform [--from json|yaml] [PATH|-]` writes to standard output or `--out`.
- `paprika-insights lint` also reads YAML and sources with rows.
- `paprika-insights synth FILE.ts` runs a TypeScript source and prints its documents (slice 3).

Commands that talk to a server go in the `paprika` CLI, which already holds the sign-in:

- `paprika insights plan PATH...` prints the plan. Exit code 0 for no changes, 2 for changes, 1 for an error.
- `paprika insights apply PATH...` checks every document, shows the plan, and writes it. Each write carries the `ETag` the plan read, so a dashboard changed in between is refused, not overwritten. `--prune` deletes managed dashboards that the sources no longer hold, and only those whose owner label matches.
- `paprika insights export [--as FORMAT] [--out DIR] [ID...]` writes dashboards from the server in any form.

### 8. Ownership

Approved default: a dashboard applied from code is managed, and the console shows it read only.

**What the record is.** The server keeps a small ownership record beside each managed dashboard and each managed saved query, not inside the document: `{ manager, source, appliedAt }`. `manager` is `terraform`, `cli` or `mcp`. `source` is free text the applier supplies, such as a repository URL and path or a Terraform workspace name. The record lives beside the document because the document is portable: an export imported somewhere else must not arrive claiming to be managed.

**What it is for.** It is a guard against accidents, not an access control. Anyone with Insights write permission can apply, adopt or release. A browser that set the header by hand could save a managed dashboard, as it can already overwrite any dashboard it may write. The API server does not try to prove who the applier is.

**How it is set and enforced.**

- A save sets the record when it carries `Paprika-Managed-By` and `Paprika-Managed-Source`. `paprika insights apply`, the provider and the MCP apply tool send them. The API server's proxy forwards a fixed list of request headers (`internal/api/insights_proxy.go`), so these two join that list.
- A save or delete without the headers to a managed dashboard or saved query is refused with a 409 that names the manager and the source. The console's saves and the existing MCP `update_dashboard`, `patch_dashboard` and their saved-query counterparts are such saves.
- A save whose manager and source differ from the record is refused in the same way, and so is a managed save onto a dashboard that exists and is unmanaged. Both go through with `Paprika-Managed-Adopt: true` (`--adopt` on the CLI, an `adopt` argument elsewhere). Two repositories, or Terraform and the CLI, therefore never overwrite each other silently, and code never takes over a dashboard somebody made in the console without being told to.
- Prune deletes only dashboards and saved queries whose record matches the applier's manager and source exactly. Deleting a saved query needs its ETag (`If-Match`), as it does today.
- Release: `paprika insights release ID`, a console action and an MCP tool remove the record. The dashboard is then an ordinary one.

**In the console.** A managed dashboard has a banner naming the manager and source, opens read only, and offers two actions: edit a copy, and release. The code panel still shows the document in every form. Listings carry the record, so the sidebar can mark managed dashboards.

**In history.** The revision source the server stores is a protobuf enum (`insightsv1.RevisionSource`: UI, MCP, RESTORE). It gains CLI and TERRAFORM, set from the same header, so revision history says where a version came from.

### 9. Server

- `POST /api/dashboards/convert`: a JSON or YAML source in, any form out. Bounded like validate (256 KiB a dashboard, the existing body budget), and it runs no queries. The console's code panel and the MCP tools use it, so there is one printer implementation.
- `PUT` and `DELETE` on dashboards and saved queries honour the ownership headers as in section 8. `GET` returns the record in a response header, and the lists include it.
- The server stores and returns the document as it was given, so a plan that compares JSON values shows no false differences.

### 10. MCP

New tools in `internal/observabilitygateway`, each a thin call to the server:

| Tool | Does |
|---|---|
| `convert_dashboard` | A JSON or YAML source, or a saved dashboard id, to any of the four forms. Read access only. |
| `plan_dashboards` | Sources (JSON or YAML text) against the server: what would be created, updated or left alone, with the differences. Read access only. |
| `apply_dashboards` | Writes a plan's creates and updates with the ETags the plan returned. Needs the same write consent and permission as `update_dashboard`. When the agent names a source, the dashboards and saved queries are marked managed by `mcp` with that source; with no source they are ordinary saves and nothing is locked. |
| `release_dashboard` | Removes the ownership record. Needs write consent. |

An agent working in a repository edits YAML, TypeScript or Terraform files with its own file tools, converts or synthesises locally, checks with `validate_dashboard` (which accepts a YAML source as well as JSON, and can run each query), plans with `plan_dashboards`, applies with `apply_dashboards`, and then draws the saved result with `render_dashboard`.

The served instructions are near their 4,096-character cap, so the new tools are described in their own tool descriptions, and the instructions gain one sentence at most.

### 11. Console and chart browser

- The code panel gains a form switch: JSON and YAML stay editable, TypeScript and Terraform are read-only views from the convert endpoint, each with Copy.
- The chart browser shows each example widget as JSON, YAML, TypeScript and Terraform. The public demo has no server, so the three non-JSON forms are generated at build time by the Go printer into a file the chart browser loads on demand. The `generated` CI job fails when that file is stale, as it does for the schema today.

### 12. TypeScript package

`sdk/typescript`, package name `@paprika/insights` (private, unpublished).

- Types generated from `dashboard.schema.json` and `widget-plugin-configs.schema.json`, so the package has no dependency on the console.
- Builders: `new Dashboard(id, props)`, `row(props, ...widgets)`, one function for each built-in widget type (`stat`, `timeseries`, `table`, `bar`, `heatmap`, `traces`) and `plugin(id, title, props)` with the plugin's config type. Builders are thin: they return the document's own shapes, so anything the schema allows can be written.
- `dashboard.toJSON()` returns the saved document. `bundle(...)` groups dashboards and saved queries.
- `paprika-insights synth FILE.ts` loads the file with Node, takes its default export (a dashboard, a bundle, or an array of them), and prints the documents. The result goes through the same check as any other source.
- The TypeScript printer writes a program in this API, and the round-trip law holds it to the builders.

### 13. Terraform provider

A separate Go module, `terraform/provider`, so its dependencies stay out of the main module. Built with the Terraform plugin framework.

- `resource "paprika_insights_dashboard"`: top-level attributes for the document's own fields, and `widget` blocks with typed attributes for the common fields (`id`, `title`, `type`, `provider`, `query`, `unit`, `plugin`, `layout`) and dynamically typed `options` and `config`, so every chart type can be written as HCL without the provider knowing each plugin's settings. `row` blocks follow the rows rules.
- `resource "paprika_insights_saved_query"`.
- `document` is an alternative to blocks: a JSON or YAML string, for `file()` and `yamldecode`.
- Read compares documents as JSON values, so formatting never shows as a change. Create and update send the ownership headers with `manager = terraform`. Delete removes the dashboard.
- The provider talks to the API server at `/api/insights` with a bearer token from its configuration or `PAPRIKA_TOKEN`. It accepts whatever token the API accepts; see the open question on credentials.
- Unpublished: the repository documents how to build it and use it through a development override.

### 14. Safety

- No code from a source runs on the server or in an MCP tool.
- Sizes are bounded where the existing limits bound them: 256 KiB a dashboard, 48 widgets, the request body budget.
- Printers quote every string for their target language, and tests include titles and queries with quotes, newlines, `${`, `%{` and backticks.
- Nothing here stores or prints a credential. The provider's token is a sensitive attribute.

## Slices

One pull request each, stacked.

1. **Data forms and the offline CLI.** `ascode` with JSON and YAML parsing, bundles, rows, the JSON and YAML printers, the conformance fixtures, `paprika-insights convert`, YAML in `lint`, a YAML view of each example in the chart browser, and a guide.
2. **Plan, apply and ownership.** `Plan`, the ownership record and its enforcement, the convert endpoint, `paprika insights plan|apply|export|release`, the MCP tools, the console's read-only state for a managed dashboard.
3. **TypeScript.** The package, `synth`, the TypeScript printer, and TypeScript in the chart browser and the code panel.
4. **Terraform.** The provider, the Terraform printer, and Terraform in the chart browser and the code panel.

## Left to the builder

- Where the ownership record is stored in the data directory, and how it follows a dashboard through a revision restore.
- The exact wording of plan output.
- How `synth` finds Node and the package when run outside this repository.
- Whether the convert endpoint also accepts a widget alone, or the chart browser's build step calls the printer directly (it can: both are Go).

## Open with the owner

Nothing here blocks slice 1.

1. **The credential a pipeline or Terraform uses (slices 2 and 4).** The `paprika` CLI holds an interactive sign-in token that expires, and the repository has no long-lived Paprika API token. The GitHub Actions exchange mints Kubernetes service-account tokens, not Paprika ones. Running apply from a pipeline, or the provider unattended, needs a token that does not exist yet. Building one (for example extending the exchange to mint a token with Insights write) is a piece of work of its own. Until the owner decides, slices 2 and 4 accept the sign-in token, which is enough for a person and for an agent at a terminal.
2. **The provider's name on a registry**, when it is published.

## Settled after the builder's read (2026-12-01)

A reviewer read this document as a builder would. These were its questions, and each answer above is my call:

- The ownership record guards against accidents and is not access control (section 8).
- A different manager, or a first apply onto an existing unmanaged dashboard, needs an explicit adopt (section 8).
- Saved queries are managed as dashboards are (section 8).
- Prune matches manager and source exactly (section 8).
- A plan is checked with a dry run before apply and drawn after; nothing unsaved is drawn (Non-goals, section 10).
- One source set targets one server (Non-goals).

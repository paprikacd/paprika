# Dashboards as code, slice 3: TypeScript

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** A dashboard can be written as a TypeScript program with a small typed package, turned into the saved document with `paprika-insights synth`, and any saved dashboard can be printed as such a program.

**Architecture:** `sdk/typescript` is a standalone package with no dependencies: types generated from the published JSON Schemas, thin builders that return the document's own shapes, and the rows compiler. `paprika-insights synth` runs a source with Node and reads what it exports. `internal/insights/ascode` gains a TypeScript printer, held to the package by a shared fixture and a round trip through `synth`.

**Tech Stack:** TypeScript run by Node's own type stripping (the version in `.nvmrc`), `node --test`, Go 1.26.

**Spec:** `docs/superpowers/specs/2026-12-01-dashboards-as-code-design.md` (sections 4, 5, 7 and 12).

## Global Constraints

- The package is named `@paprika/insights`, is marked `"private": true`, and is published nowhere.
- No runtime or development dependency in `sdk/typescript/package.json`. Tests run with `node --test`; sources are `.ts` files Node runs directly.
- Builders are thin: each returns a plain object in the saved document's own shape, so anything the schema allows can be written.
- A printed program, run through `synth`, gives back the document it was printed from, equal as a JSON value. This is the round-trip law.
- No code from a source runs on the server or in an MCP tool. `synth` is a command-line step on the author's machine.
- Commit messages follow the repository's style. No AI attribution lines. A shell hook rewrites `grep`, `cat`, `ls`, `find`, `head`, `tail`; prefix a raw command with `rtk proxy`.

## Review Focus

- A title, query or description holding a backtick, `${`, a backslash, a quote, a newline or `</script>`: the printed program is valid TypeScript and synthesises to the same string. Pinned by Task 3's fixture.
- A widget key the builders do not name (a future field): it must survive printing and synthesis untouched. Pinned by Task 3.
- A source that exports nothing, or something that is not a dashboard: `synth` says which file and what it found, and exits 2. Pinned by Task 2.
- A source that throws, loops or prints to standard output: `synth` reports the error with the file's own stack line, enforces a time limit, and is not confused by stray output. Pinned by Task 2.
- A stale generated types file: the package's own test fails. Pinned by Task 1.

---

### Task 1: The package

**Files:** Create `sdk/typescript/package.json`, `README.md`, `src/index.ts`, `src/types.generated.ts`, `src/rows.ts`, `scripts/generate-types.mjs`, `test/builders.test.ts`, `test/rows.test.ts`, `test/types.test.ts`. Modify `.github/workflows/ci.yml` (one step in the `ui` job) and `hack/ci/jobs/ui.sh` (its mirror).

**Interfaces (produces), all exported from `src/index.ts`:**

```ts
export type { Dashboard as DashboardDocument, Widget, SavedQuery, Layout } from "./types.generated.ts"
export class Dashboard {
  constructor(id: string, props: DashboardProps)   // DashboardProps = the document without schemaVersion and id; widgets or rows
  toJSON(): DashboardDocument                        // schemaVersion: 1 first, then id, then the props in the order given; rows compiled
}
export function row(props: { h?: number }, ...widgets: RowWidget[]): Row
export function stat(id: string, title: string, props: WidgetProps): Widget        // also timeseries, table, bar, heatmap, traces
export function plugin(pluginId: string, id: string, title: string, props: PluginProps): Widget
export function savedQuery(id: string, props: SavedQueryProps): SavedQuery
export function bundle(...items: (Dashboard | DashboardDocument | SavedQuery)[]): Bundle   // { kind: "PaprikaDashboardLibrary", schemaVersion: 1, dashboards, savedQueries }
export function compileRows(source: unknown): unknown   // the same rules and messages as the Go compiler
```

A builder returns `{ id, title, type, ...props }` (`plugin` adds `pluginId`) with keys in that order, then the props in the order given. A row widget may carry `span` and `h` and must not carry `layout`.

- [ ] `scripts/generate-types.mjs` reads `docs/design/insights/dashboard.schema.json`, `saved-query.schema.json` and `widget-plugin-configs.schema.json` and writes `src/types.generated.ts`: an interface or type alias for the dashboard, the widget (a union by `type`), the layout, the saved query and each plugin's `config`, with the schemas' own descriptions as doc comments. It handles what those three files use (`type`, `properties`, `required`, `enum`, `const`, `anyOf`, `allOf`, `items`, `additionalProperties`, `$ref` into `$defs`) and fails loudly on a keyword it does not know.
- [ ] `test/types.test.ts` runs the generator in memory and fails when `src/types.generated.ts` differs, naming the command that rewrites it.
- [ ] `test/rows.test.ts` reads `docs/design/insights/conformance/rows.json` and holds `compileRows` to every case, as the Go test does.
- [ ] `test/builders.test.ts`: the key order of each builder; `Dashboard.toJSON` with widgets and with rows; `bundle`; a widget with a key the builders do not name keeps it.
- [ ] The `ui` job gains a step, "Test the TypeScript package", running `node --test` in `sdk/typescript`, in `ci.yml` and in `hack/ci/jobs/ui.sh`, placed after "Browser-render worker and visual probe tests". `go test ./internal/cicontract/` passes.
- [ ] `cd sdk/typescript && node --test` passes. Commit.

### Task 2: `paprika-insights synth`

**Files:** Create `cmd/paprika-insights/synth.go`, `synth_runner.mjs` (embedded), `synth_test.go`, `testdata/synth/*.ts`. Modify `cmd/paprika-insights/main.go`.

**Interfaces (produces):** `func runSynth(args []string, stdout, stderr io.Writer) int`; `func synthesise(ctx context.Context, path string) (ascode.Set, error)`.

Behaviour: `paprika-insights synth [--to json|yaml] [--out FILE] FILE.ts`. It finds `node` on `PATH` (or `PAPRIKA_NODE` when set), refuses a version older than 22.18, and runs the embedded runner with the source's absolute path under a 30 second limit. The runner imports the file, takes its default export (a `Dashboard`, a document, a saved query, a bundle, or an array of them), calls `toJSON` where there is one, and writes one JSON value to a file descriptor of its own, so anything the source prints to standard output does not corrupt it. The Go side reads the value with `ascode.ParseSource`, checks every document as `convert` does, and prints as `convert` does. Exit codes as `convert`: 0, 1 for error findings, 2 for a usage, Node or source error.

- [ ] Tests (skipped with a clear message only when no suitable `node` is on `PATH`): `TestSynthDashboard`, `TestSynthRowsAndBundle`, `TestSynthNamesAMissingDefaultExport`, `TestSynthReportsAThrow`, `TestSynthStopsARunawaySource` (a source that loops; a 2 second limit injected for the test), `TestSynthIgnoresStandardOutput`, `TestSynthRefusesADashboardTheServerWould`.
- [ ] `go test ./cmd/paprika-insights/` passes. Commit.

### Task 3: The TypeScript printer

**Files:** Create `internal/insights/ascode/print_typescript.go`, `print_typescript_test.go`, `docs/design/insights/conformance/typescript-printed.json`, `sdk/typescript/test/printed.test.ts`. Modify `internal/insights/ascode/print.go` (`FormatTypeScript`, `ParseFormat` accepts `typescript` and `ts`), `cmd/paprika-insights/convert.go` and `cmd/paprika/insights.go` (`--to typescript`, `export --as typescript` writing `.ts` files), `internal/insights/server.go` (the convert endpoint accepts `"to": "typescript"`), `internal/observabilitygateway/insights_ascode_tools.go` (`convert_dashboard` accepts it).

**Interfaces (produces):** `const FormatTypeScript Format = "typescript"`; `Print` handles it for a dashboard and for a bundle; `func PrintWidget(widget json.RawMessage, format Format) ([]byte, error)` for all three formats.

The program a dashboard prints as:

```ts
import { Dashboard, stat, timeseries } from "@paprika/insights"

export default new Dashboard("checkout-health", {
  title: "Checkout health",
  timeRange: "6h",
  refreshInterval: 30,
  widgets: [
    stat("requests", "Request rate", {
      providerId: "prom-main",
      query: "sum(rate(http_requests_total[5m]))",
      unit: "req/s",
      layout: { x: 0, y: 0, w: 6, h: 2 },
    }),
  ],
})
```

Rules: two-space indent; double-quoted strings with JSON escapes plus ` `, ` ` and `<` in `</` escaped; keys unquoted when they are identifiers; an object of only scalars on one line when it fits in 100 columns; only the builders in use are imported, in the order they first appear; a widget whose `type` no builder covers prints as a plain object literal; a bundle prints `export default bundle(...)`; `schemaVersion` is not printed (the class adds it).

- [ ] `typescript-printed.json`: `{ "$comment", "cases": [{ "name", "json", "typescript" }] }` holding the four starters, six catalogue dashboards chosen to cover every widget type and at least ten plugin types, a bundle with a saved query, and one dashboard built for the Review Focus strings.
- [ ] Go: `TestTypeScriptPrintedFixture` (the printer's output equals `typescript`; `-update` rewrites it), `TestTypeScriptPrintsEveryDocument` (every starter and catalogue document prints, and prints the same twice), `TestPrintWidgetAllFormats`.
- [ ] Node: `printed.test.ts` writes each case's `typescript` to a temporary file that imports the package by path, imports it, and holds `toJSON()` to `json`.
- [ ] One whole-corpus check, run by hand and recorded in the commit message: print all catalogue documents, run each through `synth`, compare.
- [ ] Commit.

### Task 4: TypeScript in the chart browser and the guide

**Files:** Create `ui/src/features/insights/chart-browser/chart-sources.generated.json` and the Go test that keeps it fresh (`cmd/paprika-insights/chart_sources_test.go`, with `-update`). Modify `chart-browser.tsx` (a third form, loaded on demand), its test, `docs/guides/dashboards-as-code.md`.

- [ ] The generated file maps `<dashboard id>/<widget id>` to `{ "typescript": "<text>" }` for every example widget the chart browser lists (`chart-types.ts` names them). The Go test regenerates it from `catalog.json` and fails when the committed file differs.
- [ ] The source switch gains **TypeScript**. Choosing it loads the generated file once, with a "Loading…" line meanwhile and the JSON form kept if it cannot load.
- [ ] The guide gains "TypeScript": installing the package from this repository by path, a small program with rows, `synth`, and `convert --to typescript`.
- [ ] The chart browser's unit tests and browser suite pass; the public demo's size budget still holds (`node hack/verify-landing-demo.mjs` after a demo build). Commit.

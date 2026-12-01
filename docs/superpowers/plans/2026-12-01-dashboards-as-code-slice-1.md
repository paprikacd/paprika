# Dashboards as code, slice 1: data forms and the offline CLI

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** A dashboard written as YAML or JSON, alone, in a bundle or with rows, can be read, checked and converted offline, and the chart browser shows each example as YAML as well as JSON.

**Architecture:** A new Go package, `internal/insights/ascode`, reads sources into saved documents and prints documents as JSON or YAML. `paprika-insights` gains `convert` and its `lint` reads the same sources. Three fixture files under `docs/design/insights/conformance/` are read by both the Go tests and the console's tests, so the Go YAML reader and the console's cannot drift.

**Tech Stack:** Go 1.26 with `gopkg.in/yaml.v3` (already in `go.mod`); the console's `yaml` 2.9.1 and vitest.

**Spec:** `docs/superpowers/specs/2026-12-01-dashboards-as-code-design.md` (sections 1 to 7 and slice 1).

## Global Constraints

- The saved document does not change: `schemaVersion: 1`, and nothing this slice writes may be refused by `insights.CheckDocument` when its input was accepted.
- YAML rules: YAML 1.2 core scalars, unique keys, no alias, 256 KiB for each dashboard. The console's reader (`parseDocument(source, { uniqueKeys: true, merge: false })` then `toJS({ maxAliasCount: 0 })`) is the reference. Where a fixture's expected value disagrees with what the console produces, fix the fixture and the Go reader, never the console.
- Printers keep a document's key order and never wrap a line.
- No new Go module dependency.
- Commit messages follow the repository's style: a `feat(insights): ...` subject in plain words, then short prose paragraphs. No AI attribution lines.
- A shell hook rewrites `grep`, `cat`, `ls`, `find`, `head` and `tail`; prefix a raw command with `rtk proxy`, and quote paths that contain `[`, `]`, `*` or `?`.

## Review Focus

- A string that YAML would read as another type (`on`, `1e3`, `0x1F`, `null`, `~`, `2026-12-01`, an empty string, a string with a leading space): printed YAML must read back as the same string in both readers. Pinned by Task 2's printed fixture.
- A query with quotes, braces and a newline (`rate(x{a="b"}[5m])`, `{{service}}`): unchanged through YAML and back. Pinned by Task 2.
- Two files that define the same dashboard id: an error that names both files, not a silent last-one-wins. Pinned by Task 4.
- A row whose spans exceed 12 columns, or a widget with both a row and a `layout`: refused with the widget's id in the message. Pinned by Task 3.
- A YAML file with several documents where one is broken: the error names the file and the document's number, and nothing is converted. Pinned by Task 4.

---

### Task 1: The YAML reader and its shared fixture

**Files:**
- Create: `internal/insights/ascode/yaml_read.go`, `internal/insights/ascode/yaml_read_test.go`
- Create: `docs/design/insights/conformance/yaml.json`
- Modify: `ui/src/features/insights/schema.ts` (export the YAML step of `parseDashboard`)
- Create: `ui/src/features/insights/yaml-conformance.test.ts`

**Interfaces:**
- Produces (Go): `func YAMLToJSON(data []byte) ([]json.RawMessage, error)`: one JSON value for each YAML document in the stream, keys in source order. `func YAMLDocumentToJSON(data []byte) (json.RawMessage, error)`: the same, refusing a stream that does not hold exactly one document.
- Produces (console): `export function parseYamlValue(source: string): unknown` in `schema.ts`, the exact YAML step `parseDashboard` runs today; `parseDashboard` calls it.

- [ ] **Step 1: Write `yaml.json`.** Shape: `{ "$comment": "...", "cases": [ { "name", "yaml", "json" } | { "name", "yaml", "refused": true } ] }`. Cases, at least: plain mapping of string, integer, float, `true`, `false` and `null`; `on`, `yes`, `no`, `off`, `y`, `n` as strings; `0777` as 777; `0o17` as 15; `0x1F` as 31; `1e3`, `.5` and `-1.5e-3` as numbers; `2026-12-01` and `12:30` as strings; `~` and an empty value as null; quoted `"true"` and `'1'` as strings; `|` and `>` block scalars; flow collections; a comment; a `<<` key as an ordinary key named `<<`; an integer key as the string key; a top-level list; a top-level scalar; escapes in a double-quoted string; a duplicate key refused; an alias refused; a tab indent refused.
- [ ] **Step 2: Write the console test.** `yaml-conformance.test.ts` reads the fixture with `readFileSync("../docs/design/insights/conformance/yaml.json")`-style relative path from the `ui` directory, and for each case asserts `parseYamlValue(yaml)` deep-equals `json`, or throws when `refused`. Run `cd ui && npx vitest run src/features/insights/yaml-conformance.test.ts`. Correct any expected value the console disagrees with, and note in `$comment` that the console is the reference.
- [ ] **Step 3: Write the Go test** `TestYAMLConformance` reading the same file (path `../../../docs/design/insights/conformance/yaml.json`): `YAMLDocumentToJSON` equals `json` as a JSON value, or errors when `refused`. Add Go-only tests: `TestYAMLToJSONStream` (three documents, order kept), `TestYAMLRefusesWhatJSONCannotHold` (`.inf`, `.nan`, an unknown tag `!thing x`, a mapping key that is a list), `TestYAMLKeepsKeyOrder` (`{b: 1, a: 2}` prints `{"b":1,"a":2}`). Run `go test ./internal/insights/ascode/` and see them fail to compile.
- [ ] **Step 4: Implement** on `yaml.v3` nodes: decode each document to a `yaml.Node`, refuse alias nodes and non-scalar keys, and resolve plain scalars with the YAML 1.2 core schema by this package's own rules (do not trust `node.Tag` for plain scalars: `yaml.v3` reads `0777` as octal and `2026-12-01` as a timestamp). Quoted and block scalars are strings. Duplicate keys in one mapping are an error that names the key and its line.
- [ ] **Step 5: Run** `go test ./internal/insights/ascode/` and the console test. Both pass.
- [ ] **Step 6: Commit** the five files.

### Task 2: The JSON and YAML printers

**Files:**
- Create: `internal/insights/ascode/print.go`, `internal/insights/ascode/print_test.go`
- Create: `docs/design/insights/conformance/yaml-printed.json`
- Modify: `ui/src/features/insights/yaml-conformance.test.ts`

**Interfaces:**
- Consumes: `YAMLDocumentToJSON` from Task 1.
- Produces: `type Format string`; `const FormatJSON Format = "json"`; `const FormatYAML Format = "yaml"`; `func ParseFormat(name string) (Format, error)` (accepts `json`, `yaml`, `yml`); `func Print(document json.RawMessage, format Format) ([]byte, error)`. JSON is indented by two spaces with a final newline and keeps key order. YAML keeps key order, indents by two spaces and never wraps.

- [ ] **Step 1: Write `yaml-printed.json`.** Shape: `{ "$comment", "cases": [ { "name", "json", "goYaml", "consoleYaml" } ] }`. `json` values: each of these strings as a map value: `on`, `yes`, `null`, `~`, `true`, `1e3`, `0x1F`, `0o17`, `0777`, `+1`, `.5`, `-`, `2026-12-01`, `12:30`, the empty string, ` lead`, `trail `, `a: b`, `# hash`, `- dash`, `{brace`, `[bracket`, `@at`, `` `tick ``, `%pct`, `!bang`, `&amp`, `*star`, `?q`, `|pipe`, `>gt`, `'q'`, `"dq"`, `é`, a two-line string, `rate(http_requests_total{service="checkout",code=~"5.."}[5m])`, `paprika_example_x{service={{service}}}`, a 300-character sentence; also the numbers 0, -1, 1.5 and 1e21, `true`, `false`, `null`, `{}`, `[]`, and one whole widget from `internal/insights/starters/service-overview.json`.
- [ ] **Step 2: Go test** `TestYAMLPrintedFixture`: for each case, `Print(json, FormatYAML)` equals `goYaml` (with `-update` it rewrites `goYaml`), `YAMLDocumentToJSON(goYaml)` equals `json`, and `YAMLDocumentToJSON(consoleYaml)` equals `json`. `TestPrintRoundTripsEveryDocument`: every starter in `internal/insights/starters/*.json` and every sample and live dashboard in `../../../ui/src/features/insights/repository-examples/catalog.json` survives `Print` then read, for both formats, as an equal JSON value. `TestPrintNeverWraps`: no line of the 300-character case is split. `TestPrintJSONKeepsOrderAndEndsWithNewline`.
- [ ] **Step 3: Console test** in the same vitest file: for each case, `parseYamlValue(goYaml)` deep-equals `json`, and `stringify(json, { lineWidth: 0 })` equals `consoleYaml` (with `UPDATE_CONFORMANCE=1` it rewrites `consoleYaml`).
- [ ] **Step 4: Implement `Print`.** Build `yaml.Node` values from a token walk of the JSON so key order survives. Give a string the double-quoted style whenever Task 1's own plain-scalar rules would read it as anything but that string.
- [ ] **Step 5: Fill the fixture** with `go test ./internal/insights/ascode/ -run TestYAMLPrintedFixture -update` and `UPDATE_CONFORMANCE=1 npx vitest run src/features/insights/yaml-conformance.test.ts`, then run both suites without the update switches. Both pass.
- [ ] **Step 6: Commit.**

### Task 3: Rows

**Files:**
- Create: `internal/insights/ascode/rows.go`, `internal/insights/ascode/rows_test.go`
- Create: `docs/design/insights/conformance/rows.json`

**Interfaces:**
- Produces: `func CompileRows(source json.RawMessage) (json.RawMessage, error)`. A source with no `rows` key is returned unchanged, byte for byte.

Rules, from the spec's section 4, with the cases it leaves open settled here:

- 12 columns. A widget's `span` is an integer from 1 to 12. Widgets without `span` share the columns the spans leave, as whole columns, the leftmost taking one more when they do not divide evenly. Every widget gets at least one column.
- A widget's height is its own `h`, else the row's `h`, else 4; an integer from 1 to 24. A row is as tall as its tallest widget; shorter widgets sit at its top.
- Output: `rows` is replaced, at its own position among the dashboard's keys, by `widgets`. Each widget keeps its keys in order without `span` and `h`, and gains `layout: {x, y, w, h}` as its last key.
- Refused, each with a message that names the row's number and, where there is one, the widget's `id`: both `rows` and `widgets`; a row with no widgets; a row widget that carries `layout`; spans that total more than 12; more widgets than columns left; a `span` or `h` that is not an integer in range.

- [ ] **Step 1: Write `rows.json`:** `{ "$comment", "cases": [ { "name", "source", "document" } | { "name", "source", "refused": "<text the message contains>" } ] }` with a case for each rule above, including five widgets sharing a row (3, 3, 2, 2, 2), spans of 6 with two unspanned widgets (6, 3, 3), and a tall widget in a short row.
- [ ] **Step 2: Go test** `TestRowsConformance` over the fixture, comparing JSON values and key order; `TestCompileRowsLeavesOtherSourcesUntouched`. See them fail.
- [ ] **Step 3: Implement.**
- [ ] **Step 4: Run** `go test ./internal/insights/ascode/ -run Rows`. Pass.
- [ ] **Step 5: Commit.**

### Task 4: Sources

**Files:**
- Create: `internal/insights/ascode/source.go`, `internal/insights/ascode/source_test.go`
- Modify: `internal/insights/saved_query_schema.go` (one exported wrapper), with a test beside the existing saved-query tests

**Interfaces:**
- Consumes: `YAMLToJSON`, `CompileRows`, `Print`.
- Produces:
  - `type Item struct { ID string; Origin string; Document json.RawMessage }` (`Origin` is the file name, with ` (document N)` or `[N]` appended when the file holds more than one).
  - `type Set struct { Dashboards []Item; SavedQueries []Item }`.
  - `func ParseSource(origin string, data []byte, format Format) (Set, error)`.
  - `func ReadPaths(paths []string) (Set, error)`: files and directories; a directory is read recursively for `.json`, `.yaml` and `.yml` in name order; a file of any other extension named directly is an error.
  - `func (s Set) Envelope() json.RawMessage`: `{"kind":"PaprikaDashboardLibrary","schemaVersion":1,"dashboards":[...],"savedQueries":[...]}`.
  - `func FormatForPath(path string) (Format, bool)`.
  - In `internal/insights`: `func CheckSavedQuery(document json.RawMessage) error`, which reads the document's `id` and calls `validateSavedQuery`.

A JSON or YAML value is read as: a bundle when it is an object whose `kind` is `PaprikaDashboardLibrary` (read `ui/src/features/insights/workspace-transfer.ts` and `bundle-import.ts` for the exact envelope the console writes, and accept that); a list, each element a dashboard or a bundle; otherwise one dashboard. Rows are compiled. Each dashboard is at most 256 KiB once printed as compact JSON. An item's `ID` is its document's `id`; a missing or non-string `id` is an error.

- [ ] **Step 1: Tests:** `TestParseSourceSingleDashboard`, `TestParseSourceBundle` (the envelope from `ui/src/features/insights/portable-import.test.ts`), `TestParseSourceYAMLStream` (two dashboards and a bundle), `TestParseSourceCompilesRows`, `TestParseSourceNamesTheBrokenDocument` (a three-document stream whose second is malformed: the error contains the origin and `document 2`, and the set is empty), `TestReadPathsWalksDirectoriesInNameOrder` (with `t.TempDir()`), `TestReadPathsRefusesDuplicateIDs` (the error names both files), `TestSetEnvelope`, `TestParseSourceRefusesOversizeDashboard`.
- [ ] **Step 2: Implement.**
- [ ] **Step 3: Run** `go test ./internal/insights/...`. Pass.
- [ ] **Step 4: Commit.**

### Task 5: `paprika-insights convert`, and YAML in `lint`

**Files:**
- Create: `cmd/paprika-insights/convert.go`, `cmd/paprika-insights/convert_test.go`
- Modify: `cmd/paprika-insights/main.go` (dispatch `convert` beside `lint`), `cmd/paprika-insights/lint.go` (`collectLintInputs`, `readLintFile`), `cmd/paprika-insights/lint_test.go`
- Modify: `internal/insights/README.md` (the section that documents `lint`)

**Interfaces:**
- Consumes: `ascode.ReadPaths`, `ascode.ParseSource`, `ascode.Print`, `ascode.ParseFormat`, `ascode.FormatForPath`, `Set.Envelope`, `insights.CheckDocument`, `insights.CheckSavedQuery`.
- Produces: `func runConvert(args []string, stdin io.Reader, stdout, stderr io.Writer) int`.

Behaviour:

- `paprika-insights convert --to yaml|json [--from yaml|json] [--out FILE] [PATH|-]`. Exactly one source. `--from` defaults from the file's extension and is required for `-`.
- Every dashboard is checked with `insights.CheckDocument` and every saved query with `insights.CheckSavedQuery`. Findings of error severity are printed to standard error in `lint`'s format, nothing is written, and the exit code is 1. Warnings are printed to standard error and do not stop the conversion.
- Output: one dashboard and no saved queries prints the dashboard; anything else prints the envelope. `--out` writes the file with mode 0644 and refuses to overwrite its own input.
- Exit codes as `lint`: 0, 1 for error findings, 2 for a usage or read error.
- `lint`: a directory contributes `.json`, `.yaml` and `.yml` files; a YAML file goes through `ascode.ParseSource`; a JSON object goes through `ascode.CompileRows` before it is checked. The repository-examples catalogue path is unchanged.

- [ ] **Step 1: Tests:** `TestConvertYAMLToJSONAndBack` (a starter, both directions, equal JSON value), `TestConvertStdinNeedsFrom` (exit 2), `TestConvertRefusesADashboardTheServerWould` (a widget overlap: exit 1, empty standard output, the finding on standard error), `TestConvertBundlePrintsEnvelope`, `TestConvertRowsSourcePrintsLayouts`, `TestConvertOutRefusesItsOwnInput`, `TestLintReadsYAMLAndRows`.
- [ ] **Step 2: Implement.**
- [ ] **Step 3: Run** `go test ./cmd/paprika-insights/ ./internal/insights/...` and `go vet ./cmd/paprika-insights/ ./internal/insights/ascode/`. Pass.
- [ ] **Step 4: Run** `go run ./cmd/paprika-insights convert --to yaml internal/insights/starters/service-overview.json | go run ./cmd/paprika-insights convert --from yaml --to json -` and compare with the starter as a JSON value. Equal.
- [ ] **Step 5: Commit.**

### Task 6: YAML beside JSON in the chart browser

**Files:**
- Modify: `ui/src/features/insights/chart-browser/chart-browser.tsx` (the `figcaption` in the specimen component, about line 340), `chart-browser.module.css`, `chart-browser.test.tsx`
- Modify: `ui/e2e/insights-chart-browser.e2e.mjs` only if a selector it uses changes

**Interfaces:**
- Consumes: `stringify` from `yaml` with `{ lineWidth: 0 }`, as `serializeDashboard` does.

Behaviour: the source head gains a two-option switch, JSON and YAML, built as a `role="radiogroup"` named "Source form" with two `role="radio"` buttons. JSON is selected at first. The `<strong>` reads "Widget JSON" or "Widget YAML", the `<pre>` shows that form and its `aria-label` names it, and Copy copies it. The choice holds while the visitor moves between examples and chart types, and is not stored.

- [ ] **Step 1: Test** in `chart-browser.test.tsx`: choosing YAML shows a `pre` whose text parses with `parseYamlValue` to the widget's JSON value, Copy writes that text to a mocked clipboard, and choosing another example keeps YAML selected.
- [ ] **Step 2: Implement.** The switch must fit the source column at its narrowest (300 px) without wrapping the Copy button under it.
- [ ] **Step 3: Run** `cd ui && npx vitest run src/features/insights/chart-browser` and `npx eslint src/features/insights/chart-browser`. Pass.
- [ ] **Step 4: Run the browser suite:** `cd ui && npm run build && node --experimental-strip-types e2e/insights-chart-browser.e2e.mjs`. 8 of 8.
- [ ] **Step 5: Commit.**

### Task 7: The guide, and the whole-slice check

**Files:**
- Create: `docs/guides/dashboards-as-code.md`

- [ ] **Step 1: Write the guide:** what a source file may hold; the YAML rules; rows, with the example from the spec; `convert` and `lint` with their exit codes; that plan, apply, TypeScript and Terraform are not built yet. Check whether `landing/content/site.json` must list every guide (`npm test --prefix landing` says); list it only if the check requires it.
- [ ] **Step 2: Run** `go test ./internal/insights/... ./cmd/paprika-insights/...`, `cd ui && npx vitest run src/features/insights/yaml-conformance.test.ts src/features/insights/chart-browser src/features/insights/schema.test.ts`, then `task ci:job JOB=go-lint`, `task ci:job JOB=generated` and `task ci:job JOB=ui`.
- [ ] **Step 3: Commit.**

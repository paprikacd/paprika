# Dashboards as code, slice 2: plan, apply and ownership

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** A set of YAML or JSON sources can be compared with a server and applied to it from the `paprika` CLI and over MCP, a dashboard or saved query applied from code is marked as managed, and the console and ordinary saves cannot change a managed one by accident.

**Architecture:** The Insights server keeps an ownership record beside each managed document and enforces it on save and delete from three request headers. `internal/insights/ascode` gains `Plan`. The `paprika` CLI gains `insights export|plan|apply|release` over the REST API at `/api/insights`. The MCP gateway gains four tools that do the same through its in-process client. The console reads the records from the list and shows a managed dashboard read only.

**Tech Stack:** Go 1.26, cobra, the existing Insights file store, protobuf (one enum), the console's React and vitest.

**Spec:** `docs/superpowers/specs/2026-12-01-dashboards-as-code-design.md` (sections 6 to 11).

Three pull requests: Tasks 1 to 7 (server and CLI), Task 8 (MCP), Task 9 (console).

## Global Constraints

- The saved document does not change. The ownership record is never written into a document.
- Header names, exactly: request `Paprika-Managed-By`, `Paprika-Managed-Source`, `Paprika-Managed-Adopt`; response `Paprika-Managed-By`, `Paprika-Managed-Source`, `Paprika-Managed-At`.
- Managers, exactly: `terraform`, `cli`, `mcp`. A source is 1 to 200 printable ASCII characters (0x20 to 0x7E). `Paprika-Managed-Adopt` is `true` or absent.
- A request with `Paprika-Managed-By` and no valid `Paprika-Managed-Source`, or with an unknown manager, is a 400.
- The record guards against accidents and is not access control: the API server forwards the headers from any caller that has Insights write permission.
- Every refusal by ownership is a 409 whose JSON body is `{"error": "<message>", "managed": {"manager", "source", "appliedAt"}}` (`managed` absent when there is no record).
- Messages, exactly, with "dashboard" or "saved query" as the thing:
  - a save or delete without the headers onto a managed thing: `this <thing> is managed by <manager> from <source>; change it there, or release it first`
  - a managed save onto an existing unmanaged thing without adopt: `this <thing> exists and is not managed; adopt it to take it over`
  - a managed save or delete with a different manager or source without adopt: `this <thing> is managed by <manager> from <source>; adopt it to take it over`
- Commit messages follow the repository's style: a `feat(insights): ...` subject in plain words, then short prose paragraphs. No AI attribution lines.
- A shell hook rewrites `grep`, `cat`, `ls`, `find`, `head` and `tail`; prefix a raw command with `rtk proxy`.

## Review Focus

- A record whose document is gone (deleted by hand from the data directory): it must not make a later create with that id fail. Pinned by Task 1.
- A managed save that fails its schema check or its `If-Match`: the record must not change. Pinned by Task 3.
- Two applies racing on one dashboard: the second is refused by its ETag, and the record names the first. Pinned by Task 3 (ownership is decided and written under the mutation lock).
- A console restore of an old revision of a managed dashboard: refused like any other unmanaged save. Pinned by Task 3.
- `apply` when the server changed between plan and write: nothing after the refused document is written, and the output says which documents were written. Pinned by Task 7.

---

### Task 1: The ownership store

**Files:** Create `internal/insights/ownership.go`, `internal/insights/ownership_test.go`.

**Interfaces (produces):**

```go
type Ownership struct {
	Manager   string `json:"manager"`
	Source    string `json:"source"`
	AppliedAt string `json:"appliedAt"` // RFC 3339, UTC
}
const ownershipDashboards, ownershipSavedQueries = "dashboards", "saved-queries"
func newOwnershipStore(dataDir string) (*ownershipStore, error)
func (o *ownershipStore) get(kind, id string) (Ownership, bool)
func (o *ownershipStore) set(kind, id string, record Ownership) error
func (o *ownershipStore) clear(kind, id string) error // no record is not an error
func (o *ownershipStore) all(kind string) map[string]Ownership // a copy
func (o *ownershipStore) generation() uint64 // moves on every set and clear
```

Records live at `<dataDir>/ownership/<kind>/<id>.json`, written with the store's `persistFile` (atomic, synced). `newOwnershipStore` loads every record into memory. A file whose stem is not a valid id (`validID`) or that does not decode is skipped with a logged warning and left in place; it never stops startup. The type has its own mutex.

- [ ] Tests: `TestOwnershipStoreRoundTrip` (set, reopen, get), `TestOwnershipStoreClearIsIdempotent`, `TestOwnershipStoreSkipsBadFiles` (a `.json` with a bad stem and one with bad JSON), `TestOwnershipStoreGenerationMoves`, `TestOwnershipStoreAllIsACopy`. Fail, implement, pass, commit.

### Task 2: Reading the request and deciding

**Files:** Create `internal/insights/ownership_request.go`, `internal/insights/ownership_request_test.go`.

**Interfaces (produces):**

```go
type managedRequest struct {
	Manager, Source string
	Adopt           bool
	Present         bool // Paprika-Managed-By was sent
}
func managedRequestFromHeaders(h http.Header) (managedRequest, error)
// decideOwnership is pure. current and managed describe the record before the write; exists says whether
// the document exists. It returns the record to store (nil leaves the record as it is) or a refusal message.
func decideOwnership(thing string, current Ownership, managed, exists bool, req managedRequest, now time.Time) (*Ownership, string)
```

The decision, for a save:

| Record | Headers | Result |
|---|---|---|
| none | none | allowed, no record |
| none | present, document absent | allowed, record written |
| none | present, document exists, no adopt | refused: `exists and is not managed` |
| none | present, document exists, adopt | allowed, record written |
| exists | none | refused: `change it there, or release it first` |
| exists | same manager and source | allowed, `appliedAt` refreshed |
| exists | different, no adopt | refused: `adopt it to take it over` |
| exists | different, adopt | allowed, record replaced |

A delete follows the same table except that an allowed managed delete writes no record (the caller clears it).

- [ ] Tests: `TestManagedRequestFromHeaders` (table: absent; each manager; unknown manager is an error; source missing, empty, 201 characters, a control character, a non-ASCII character are errors; adopt `true`; adopt `yes` is an error) and `TestDecideOwnership` (one case for each row above, asserting the exact message from Global Constraints with `thing` substituted). Fail, implement, pass, commit.

### Task 3: Dashboards honour the record

**Files:** Modify `internal/insights/server.go` (`putDashboard`, `saveDashboard`, `deleteDashboard`, `deleteDashboardLocked`, `getDashboard`, the route table, the `Server` struct and its constructor), `internal/insights/revision_http.go` (`saveRequest`, the restore handler), `internal/insights/collections.go` (`listDashboards`). Create `internal/insights/ownership_http.go` (the 409 writer, the response headers, the release handler) and `internal/insights/ownership_http_test.go`. Modify `proto/paprika/insights/v1/revisions.proto` and regenerate.

**Interfaces:**
- Consumes Tasks 1 and 2.
- Produces: `saveRequest` gains `managed managedRequest`; `Server` gains `ownership *ownershipStore`; routes `DELETE /api/dashboards/{id}/ownership`; the enum values `REVISION_SOURCE_CLI = 5` and `REVISION_SOURCE_TERRAFORM = 6`.

Behaviour:

- `putDashboard` reads the headers before the body; a bad header is a 400. `saveDashboard`, under `s.mutations`, calls `decideOwnership` after the schema check and before `PutRevision`. A refusal writes the 409 and stores nothing. On an allowed managed save the record is written only after `PutRevision` succeeds, so a failed precondition leaves it as it was.
- A managed save sets the revision's source from the manager: `cli` gives `REVISION_SOURCE_CLI`, `terraform` gives `REVISION_SOURCE_TERRAFORM`, `mcp` keeps `REVISION_SOURCE_MCP`.
- A successful save or read of a managed dashboard carries the three response headers.
- `deleteDashboardLocked` takes the request's `managedRequest`, decides the same way, and clears the record when the delete succeeds. Deleting an unmanaged dashboard is unchanged.
- A revision restore is a save without the headers, so it is refused on a managed dashboard.
- `DELETE /api/dashboards/{id}/ownership`: 404 when the dashboard does not exist; otherwise the record is cleared and the response is 204, whether or not there was one.
- `listDashboards` adds `"managed": {"<id>": {...}}` beside `"dashboards"` when any listed dashboard has a record, in both the full and the summary variant, and its collection tag is computed from `s.store.Generation() + s.ownership.generation()` so a release moves it.
- A record whose dashboard no longer exists is treated as absent and cleared on the next save or delete of that id.

- [ ] Tests, through the HTTP handler with a temporary data directory: `TestManagedSaveSetsTheRecordAndHeaders`; `TestUnmanagedSaveOntoManagedIsRefused` (409, the exact message, the `managed` object, the stored document unchanged); `TestManagedSaveOntoUnmanagedNeedsAdopt`; `TestManagedSaveFromAnotherSourceNeedsAdopt`; `TestFailedManagedSaveLeavesTheRecord` (a schema error and a stale `If-Match`); `TestManagedDeleteClearsTheRecord`; `TestUnmanagedDeleteOfManagedIsRefused`; `TestReleaseMakesItOrdinaryAgain`; `TestRestoreOnManagedIsRefused`; `TestListCarriesManagedAndMovesItsTag`; `TestOrphanRecordDoesNotBlockACreate`; `TestManagedSaveRecordsTheRevisionSource` (the revision list shows CLI).
- [ ] Regenerate the protobuf code the way the `generated` CI job expects (read `hack/ci/jobs/generated.sh` for the command), and add the two labels ("CLI", "Terraform") to the source labels in `ui/src/features/insights/dashboard-history.tsx` with its test.
- [ ] `go test ./internal/insights/...` passes. Commit.

### Task 4: Saved queries honour the record

**Files:** Modify `internal/insights/saved_query_handlers.go` (`putSavedQuery`, `writeSavedQuery`, `deleteSavedQuery`, `deleteSavedQueryLocked`, `getSavedQuery`, `listSavedQueries`), the route table. Add tests beside Task 3's.

The same behaviour as Task 3 with `thing` = `saved query`, kind `ownershipSavedQueries`, route `DELETE /api/saved-queries/{id}/ownership`, and `"managed"` beside `"queries"` in the list. The existing "in use" 409 on delete keeps its own message and comes after the ownership check.

- [ ] Tests mirroring Task 3's first eight, for saved queries. Pass. Commit.

### Task 5: The API server forwards the headers

**Files:** Modify `internal/api/insights_proxy.go` (the forwarded header list and `insightsReadPost`), its test file.

- The three request headers join the forwarded list.
- `POST /api/insights/dashboards/convert` joins `insightsReadPost`, so it needs read permission only.

- [ ] Tests: the three headers reach the upstream; an unlisted header still does not; `dashboards/convert` maps to `auth.ActionRead`. Pass. Commit.

### Task 6: `ascode.Plan` and the convert endpoint

**Files:** Create `internal/insights/ascode/plan.go`, `plan_test.go`. Modify `internal/insights/server.go` (route and handler `convertDashboard`), with a test.

**Interfaces (produces):**

```go
type Action string
const ActionCreate, ActionUpdate, ActionUnchanged, ActionDelete Action = "create", "update", "unchanged", "delete"
type RemoteItem struct { Document json.RawMessage; ETag, Manager, Source string }
type Remote struct { Dashboards, SavedQueries map[string]RemoteItem }
type Change struct {
	Kind        string   `json:"kind"` // "dashboard" or "savedQuery"
	ID          string   `json:"id"`
	Action      Action   `json:"action"`
	Origin      string   `json:"origin,omitempty"`
	ETag        string   `json:"etag,omitempty"` // the remote version this change was planned against
	Differences []string `json:"differences,omitempty"`
}
// Prune names whose remote documents may be planned for deletion: those managed by exactly this manager and source.
type Prune struct{ Manager, Source string }
func Plan(local Set, remote Remote, prune *Prune) []Change
```

Saved queries come before dashboards in the result (a dashboard may refer to one), each group in id order; deletes come last, dashboards before saved queries. Two documents are unchanged when they are equal as JSON values, whatever their key order. `Differences` for a dashboard: `<field> changed` for each top-level field other than `widgets`, then `widget "<id>" added`, `widget "<id>" removed`, `widget "<id>" changed`, in the local document's order; at most 20 lines, then `and N more`. For a saved query: `changed`.

The convert endpoint: `POST /api/dashboards/convert` with `{"source": "<text>", "from": "json"|"yaml", "to": "json"|"yaml"}`, body bounded by `maxCheckRequestBytes`. It reads the source with `ascode.ParseSource` (rows compiled), prints one dashboard as itself and anything else as the bundle envelope, and answers `{"output": "<text>", "dashboards": N, "savedQueries": M}`. It checks nothing and stores nothing. A source that cannot be read is a 400 with the reader's message.

- [ ] Tests: `TestPlanCreateUpdateUnchanged`, `TestPlanIgnoresKeyOrder`, `TestPlanOrdersSavedQueriesFirst`, `TestPlanPruneOnlyMatchingManagerAndSource`, `TestPlanDifferencesNameWidgets`, `TestPlanCapsDifferences`; `TestConvertEndpoint` (YAML with rows in, JSON out; a bad source is a 400; an oversize body is refused). Pass. Commit.

### Task 7: `paprika insights`

**Files:** Create `cmd/paprika/insights.go`, `insights_rest.go`, `insights_test.go`. Modify `cmd/paprika/main.go` (register the command).

**Interfaces (produces):**

```go
// insightsREST talks to /api/insights with the credentials the rest of the CLI uses.
type insightsREST struct { base string; authorize func(*http.Request); http *http.Client }
func newInsightsREST(cfg *Config) (*insightsREST, error)
func (c *insightsREST) remote(ctx context.Context) (ascode.Remote, error)                 // lists, then reads each ETag
func (c *insightsREST) put(ctx context.Context, kind, id string, document json.RawMessage, etag string, managed http.Header) error
func (c *insightsREST) delete(ctx context.Context, kind, id, etag string, managed http.Header) error
func (c *insightsREST) release(ctx context.Context, kind, id string) error
```

Commands:

- `paprika insights export [--as json|yaml] [--out DIR] [ID...]`: without ids, every dashboard and saved query. With `--out`, one file for each document, `<id>.<ext>`, saved queries under `saved-queries/`; without it, one bundle on standard output.
- `paprika insights plan PATH...`: prints one line for each change (`create dashboard checkout-health`, `update dashboard checkout-health`, then its differences indented by two spaces; unchanged documents are counted, not listed) and a summary line. Exit code 0 for no changes, 2 for changes, 1 for an error. `--prune` adds deletions.
- `paprika insights apply PATH...`: checks every document with `insights.CheckDocument` and `insights.CheckSavedQuery` first and stops on an error finding; prints the plan; writes creates and updates in plan order with `If-None-Match: *` or `If-Match: <etag>` and the ownership headers; with `--prune`, then the deletes. `--source` names the source and defaults to `git remote get-url origin` run in the working directory; with no git remote and no `--source` it is a usage error. `--adopt` sends `Paprika-Managed-Adopt: true`. `--dry-run` stops after the plan. On the first refused write it stops, prints what was written and what was not, and exits 1.
- `paprika insights release ID... [--saved-query]`.

A 409 from the server prints its `error` text.

- [ ] Tests against an `httptest` server that records requests: `TestInsightsPlanExitCodes`, `TestInsightsApplyWritesInOrderWithHeaders` (saved query first; `If-None-Match: *` on a create; `If-Match` on an update; the three headers), `TestInsightsApplyStopsAtTheFirstRefusal` (the second write answers 412: the third is never sent, the output lists one written and two not), `TestInsightsApplyChecksBeforeWriting` (a document with an overlap: nothing is sent), `TestInsightsApplyNeedsASource`, `TestInsightsExportWritesFiles`, `TestInsightsReleaseCallsTheRoute`, `TestInsightsIsRegisteredOnRootCommand`.
- [ ] `go test ./cmd/paprika/ ./internal/...` passes; extend `docs/guides/dashboards-as-code.md` with plan, apply, export, release and what "managed" means. Commit.

### Task 8: MCP tools (second pull request)

**Files:** Create `internal/observabilitygateway/insights_ascode_tools.go` and its test. Modify `insights_tools.go` (registration), `insights_authoring.go` only if a helper must be shared, the tool contract tests, and the served instructions only if one sentence fits the 4,000-character budget.

Tools, each with a JSON schema and a description under 600 characters:

- `convert_dashboard` (scope `mcp.ScopeObserve`): `{ "source"?: string, "id"?: string, "from"?: "json"|"yaml", "to": "json"|"yaml" }`; exactly one of `source` and `id`.
- `plan_dashboards` (scope `mcp.ScopeObserve`): `{ "sources": [{ "name": string, "text": string, "format": "json"|"yaml" }], "prune"?: { "source": string } }`; at most 20 sources and 2 MiB in all. Returns the changes with their ETags, and the check findings for each document.
- `apply_dashboards` (scope `mcp.ScopeInsightsWrite`): the same `sources`, `"etags": { "<kind>/<id>": "<etag>" }` from the plan, `"source"?: string`, `"adopt"?: bool`. It plans again; if any remote ETag differs from the one supplied, nothing is written and the answer says which documents moved. With `source` it sends the ownership headers with manager `mcp`; without, the saves are ordinary ones.
- `release_dashboard` (scope `mcp.ScopeInsightsWrite`): `{ "id": string, "kind"?: "dashboard"|"savedQuery" }`.

- [ ] Tests with the in-process client against a real Insights handler: each tool's happy path; `apply_dashboards` refuses a moved ETag and writes nothing; a managed dashboard refuses `update_dashboard` and `patch_dashboard` with the server's message; the instruction budget test still passes. Commit.

### Task 9: The console shows a managed dashboard read only (third pull request)

**Files:** Modify `ui/src/features/insights/client.ts` (the list returns the `managed` map; `release`), the workspace state that holds the list, `shell/dashboard-header.tsx` (the banner and the actions), `shell/use-document-actions.ts` (no save), `shell/use-dashboard-session.ts` (no edit), with tests beside each.

Behaviour: a managed dashboard shows a notice under its title, "Managed by Terraform from <source>" (the manager's display name: Terraform, the CLI, an agent). **Edit dashboard** is replaced by **Edit a copy**, which duplicates the dashboard under a new id and opens the copy for editing, and **Release**, which asks once ("Release this dashboard from <manager>? The next apply from <source> will need adopt.") and then calls the release route. The code panel opens read only. The sidebar marks managed dashboards with a small lock icon and the manager's name as its title. A 409 with a `managed` object from any save shows its message as the notice.

- [ ] Tests: the banner and the two actions render for a managed dashboard and not for an ordinary one; **Edit a copy** creates an unmanaged copy; **Release** calls the client and the dashboard becomes editable; a narrow screen (390 px) keeps the notice on screen without overflow. Run the Insights browser smoke suite. Commit.

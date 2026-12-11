# Paprika Observe plugin

## One-command install (Codex / Claude Code)

Requires Node.js 20+ and an installed Codex or Claude Code CLI. This GitHub-backed
npx command installs the complete plugin and both bundled skills (`paprika-observe`
for provider discovery and telemetry queries, and `paprika-dashboards` for
creating, patching, styling, querying, and visually verifying Insights charts
and dashboards), not just an MCP URL:

```sh
npx --yes --package=github:paprikacd/paprika -- paprika-plugins install observe --client codex
# Or use --client claude, or --client both
```

The installer stages the marketplace at `~/.paprika/plugin-marketplace`, registers
it with the selected client, and installs `paprika-observe@paprika`. Rerun the
command to refresh the staged package; restart the client or refresh its plugin.
It never copies OAuth tokens or silently registers a second direct MCP entry.

Complete sign-in in your client. First grant `paprika:observe` for read-only
telemetry and dashboards; for Insights authoring, reconnect with
`paprika:observe,paprika:insights:write` and your existing Insights RBAC.
Verify access with `list_observability_providers`, then `list_dashboards` and
`query_dashboard`. Successful installation alone is not proof of connection.

**ChatGPT:** npx configures Codex or Claude Code; it cannot register a ChatGPT
custom MCP app or initiate browser consent on the user's behalf. In ChatGPT,
add `https://paprika.benebsworth.com/observe/mcp` as a custom MCP app and
complete OAuth there. To bundle that registered app into a private ChatGPT
plugin, use its actual app ID in `.app.json` and reference it from
`extensions.com.openai.apps`; never guess that ID or copy another user's app
binding into this public repository.


An optional plugin for Paprika's separate observability gateway. It bundles
provider discovery, bounded telemetry queries, dashboard query bundles, and
saved-query/dashboard authoring.
It does not add a connection to the existing fleet plugin automatically.

The packaged endpoint is `https://paprika.benebsworth.com/observe/mcp`.
Deployment and client access are separate: installing this source cannot
deploy the gateway or establish which providers the server can access.
For GKE or another origin, select the verified deployment URL and use the
endpoint-only connection instructions in the [integration guide](../../docs/guides/mcp-plugin.md#observability-gateway).

When the user explicitly requests installation, run from the repository root:

```sh
codex plugin marketplace add .
codex plugin add paprika-observe@paprika
```

Or in Claude Code:

```sh
claude plugin marketplace add .
claude plugin install paprika-observe@paprika --scope user
```

Complete native OAuth for this connection with `paprika:observe` for reads and
explicitly consent to `paprika:insights:write` to create or update saved queries
and dashboards. Authoring also requires your existing Insights write permission.
The server advertises the authoring scope only when Insights is configured.
Existing read-only tokens stay read-only, including on refresh: update the
plugin and reconnect through native OAuth to request the new scope. Clients
using the compatibility manifest must request `paprika:insights:write` in their
OAuth authorization flow; a request with no scope keeps the read-only default.
Never copy fleet tokens, service-account keys, or provider credentials into a manifest.
Then discover tools, call `list_observability_providers`, select an actual
provider identity, and run a small discovery/query. Native client sign-in,
real tool discovery, and real backend queries require independent validation.

Validate package structure without installing or authenticating:

```sh
claude plugin validate --strict plugins/paprika-observe
node --experimental-strip-types --test internal/api/mcp/ui/tests/observe-plugin.test.ts
```

Portable `mcp.json` uses `streamable-http` and the OpenAI per-server OAuth
extension; compatibility `.mcp.json` uses `http`. The Codex and Claude overlays
point to the compatibility file. No background hooks or credential scripts
are included.

## Read a dashboard query bundle

For an existing dashboard, call `list_application_dashboards` (by Kubernetes
`namespace` and `name`) or `list_dashboards` to discover its ID, then
`query_dashboard` to collect its live signals in one request:

```json
{
  "name": "query_dashboard",
  "arguments": {
    "id": "service-overview",
    "range": "6h",
    "variables": { "service": "uptime-api" },
    "history_points": 16
  }
}
```

The gateway resolves the dashboard's saved queries and parameter bindings,
applies one shared time range (`range` shorthand `15m`..`30d`, or explicit
`start`/`end`) and filter set, and executes identical queries once. Its compact
`structuredContent` includes widget-to-signal references, exact readings, units,
timestamps, range summaries, a small trace sample, and a deep-linked
`dashboard.uiUrl` preserving variables and range. Alongside `structuredContent`,
it returns a short synopsis plus a grouped, attention-first **Markdown All-Signals
Board** (with inline Unicode sparklines, comparison deltas, SLO budgets, and
record/trace tables) and — in MCP Apps hosts — the interactive
**`ui://paprika/dashboard`** board with live range/variable switching.
Missing data, failed queries and truncation remain explicit. Under the 130 KiB
result cap, optional detail can be dropped: the result's `omitted` array names
what was dropped, in order, and `widget_ids` narrows the query to get it back. Attention
counts, declared bands and signals are never dropped; a dashboard whose kept facts still
exceed the cap is refused.

This is read-only: it requires `paprika:observe` plus existing Insights/provider
permissions, and never changes the dashboard's defaults. Clients do not need to
fetch each saved query and execute it separately. To inspect a small trend, add
`"widget_ids": ["request-rate"]` and `"history_points": 12`. The default uses
the saved dashboard range; pass `range` (e.g. `"6h"`) or both `start` and `end`
for a fixed interval. Tooltip-only queries still need a hovered observation. See the
[dashboard query contract](../../docs/design/insights/dashboard-query.md) for
limits, result interpretation and live validation.

## Authoring flow

Discover `list_insights_providers` to map each `providerRef` (`<namespace>/<name>`)
to the opaque `id` (`providerId`) required by dashboard and saved-query documents.
Inspect first-party starters with `list_starters` and `get_starter`.
Use `get_insights_schema` with `kind: dashboard`, `widget`, `saved_query`, or
`plugin` (for all 30 built-in widget plugins) for the deployed schema, examples
and semantic constraints. Read existing documents with `list_saved_queries`,
`get_saved_query`, `list_dashboards`, `list_application_dashboards`, and
`get_dashboard`. `list_saved_queries` takes `q` to find a query by its words
(all must match). Dry-run changes before saving with `validate_dashboard`
(pass `execute: true` to run each distinct widget query once). Create saved
queries before dashboards that reference them, using `create_saved_query` and
`create_dashboard`. Targeted edits use `patch_saved_query` and `patch_dashboard`:
nested objects merge, `null` removes a field, and arrays replace. Dashboard
`widget_edits` add, update or remove widgets by stable ID in one atomic save.
Full-document replacements remain available through `update_saved_query` and
`update_dashboard`. Dashboards kept as code (YAML `rows` or JSON) can also be
converted, diffed, applied, and released via `convert_dashboard`,
`plan_dashboards`, `apply_dashboards`, and `release_dashboard`. When the private
browser renderer is deployed, verify layouts with `render_dashboard` (passing
`width`, `theme`, `focus_widget` or `checks_only`, plus optional `variables` and
`range`/`start`/`end`). A dashboard's retained revisions are listed with
`list_dashboard_revisions` and read with `get_dashboard_revision`;
`restore_dashboard_revision` writes one back as a new revision. Every edit requires the exact ETag
returned by the last read. A conflict requires a fresh read and review of both
changes; do not retry an overwrite with a wildcard ETag. Query provider/kind
identity and existing dashboard parameter bindings remain protected by the
same service that handles UI edits.

These tools edit the shared Insights documents. An open UI refreshes external
changes while preserving unsaved local drafts. Returned dashboard links open
the saved workspace. Authoring grants no fleet writes, provider configuration,
credential management, or deletion tools.

See the [targeted authoring contract](../../docs/design/insights/targeted-authoring.md)
for patch examples, immutable fields and limits.

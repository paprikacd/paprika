# Why we are building an AI-first dashboarding and Kubernetes orchestration platform

Most infrastructure tools treat AI as a sidebar bolted onto an interface designed exclusively for mouse clicks. An assistant can suggest a YAML snippet or summarize a chart screenshot, but it still cannot discover your real metric schema safely, inspect live desired-state drift beside service telemetry, edit a shared dashboard without clobbering a teammate's work, or verify that the panels it built actually render readable data.

We are building Paprika around a different premise: **AI agents and human engineers should operate Kubernetes delivery and observability through the exact same declarative contracts, authorization boundaries, and verification loops.** That is what it takes to become the best AI-first dashboarding and infrastructure orchestration platform—not a chat box layered over legacy silos, but an operational control plane designed from the ground up for safe, verifiable human-and-agent co-operation.

<Focus eyebrow="Try it live" badge="39 dashboards · 36 chart types" title="Explore Paprika Insights in your browser" href="https://paprikacd.github.io/paprika/demo/dashboard/insights/?example=1&dashboard=example-paprika-control-plane" cta="Open Control Plane in Demo Explorer">
Inspect Paprika's own GitOps delivery and control-plane telemetry board—or switch across 39 interactive sample dashboards and 36 chart types—directly in your browser with zero cluster setup.
</Focus>

## Why bolted-on AI fails in production operations

In a typical Kubernetes stack, GitOps delivery lives in one controller, metrics live in a second platform, traces and logs sit in a third, profiling and Kubernetes spend live in separate UIs, and permissions are scattered across static service accounts. When you drop an AI agent into that environment, four predictable failure modes appear immediately:

- **Over-privileged blast radius:** Giving one agent token access to both cluster mutations and telemetry backends turns a read-only incident triage prompt into a cluster-write risk.
- **Unverified telemetry assumptions:** Without structured discovery of metric names, labels, and metadata, agents guess PromQL expressions and present empty graphs as healthy zero-error states.
- **Blind dashboard edits:** Generating raw JSON without exact concurrency checks overwrites human edits, drops variable bindings, or produces clipped layouts that nobody inspects.
- **Disconnected delivery and observability:** A rollout controller knows that pods are `Ready`, yet has no shared contract linking that pinned Git revision to RED signals, SLO burn windows, trace waterfalls, or cost regressions.

Paprika is architected to close all four gaps directly in the platform layer.

## Two governed MCP surfaces, never one blanket token

Paprika splits AI and tool access into two independent Model Context Protocol endpoints on the same hostname and TLS identity, each with its own OAuth token audience and consent boundary:

<Columns cols="2">
<Column title="Fleet & Delivery surface (/mcp)">
Inspects and orchestrates Kubernetes delivery: `Application`, `Release`, `Stage`, `Pipeline`, `Cluster`, desired-state drift, resource health, approval gates, and `get_system_health`. Tokens minted for `/mcp` cannot be replayed against observability backends.
</Column>
<Column title="Observability surface (/observe/mcp)">
Queries bounded telemetry through `ObservabilityProvider` connectors (Prometheus, Loki, Tempo, OTLP, Grafana Pyroscope, OpenCost, cloud monitoring, and read-only PostgreSQL) under `paprika:observe`, with separate explicit `paprika:insights:write` consent for dashboard authoring.
</Column>
</Columns>

<Important title="Caller-delegated RBAC all the way down">
Neither `/mcp` nor `/observe/mcp` elevates an agent to a shared cluster-admin or service-account bypass. Every query, saved-query write, and dashboard patch enforces the signed-in human's Kubernetes namespace RBAC and Insights permissions, while provider credentials stay locked in server-side Secrets labelled `observability.paprika.io/credentials=true`.
</Important>

See the [Observability Gateway guide](../../../docs/guides/observability-gateway.md) and [MCP client setup guide](../../../docs/guides/mcp-client-setup.md) for the exact OAuth scopes, capacity bulkheads, and admission rules.

## Delivery and observability anchored to one application model

In Paprika, `Application`, `Release`, `Stage`, and `Template` custom resources are the system of record for Kubernetes delivery. Every release pins its resolved Git commit SHA, runs optional container-backed `Pipeline` steps, tracks API-group-aware desired-state drift separately from resource health, and supports staged promotion and canary gates.

On the observability side, Insights dashboards declare `covers` rules matching Kubernetes applications by namespace and name globs alongside variable bindings and a `summaryWidgetId`. That single link bridges delivery and telemetry:

- On an Application page—or via `list_application_dashboards` over MCP—operators and agents jump straight from a deploying revision to the exact dashboards covering that workload.
- First-party starters (`service-overview`, `slo-burn-rate`, `namespace-capacity`, and `paprika-control-plane`) encode opinionated golden-signal, error-budget, capacity, and control-plane views from day one.

<Figure title="Paprika Control Plane & GitOps Delivery" badge="Demo Explorer · 13 widgets" href="https://paprikacd.github.io/paprika/demo/dashboard/insights/?example=1&dashboard=example-paprika-control-plane" cta="Open in Demo Explorer" caption="Reconcile throughput, controller liveness, stale apps, GitOps promotion topology, and 30-day controller reconcile SLOs in one unified Paprika workspace.">

![Paprika Control Plane and GitOps Delivery dashboard showing stale applications, out-of-sync resources, reconcile outcomes, GitOps promotion topology, and 30-day reconcile SLOs](../../../docs/images/insights-control-plane.png)

</Figure>

## Closed-loop AI dashboarding: discover, query, author, and visually verify

An AI-first dashboarding platform cannot stop at generating declarative JSON. Paprika builds the complete verification loop directly into Observe MCP and Insights:

<Steps>
<Step title="Self-describing schemas and live provider discovery">
Agents call `list_observability_providers`, `list_insights_providers`, `list_metric_names`, `get_metric_metadata`, and `get_insights_schema` (`dashboard`, `widget`, `saved_query`, and all 30 registered plugins alongside 6 built-ins) rather than relying on stale prompt assumptions.
</Step>
<Step title="Atomic, conflict-safe co-authoring">
Saved queries and dashboards use exact ETags on every update (`patch_dashboard`, `patch_saved_query`, `apply_dashboards`). Wildcard ETags are refused, managed as-code ownership locks protect Git-synced boards, and every dashboard keeps its last 20 revisions with semantic diffs and **Restore as draft**.
</Step>
<Step title="One-call multi-signal execution (query_dashboard)">
`query_dashboard` deduplicates identical bound queries once over a shared range, returning structured `attention` counts (`CRITICAL → WARNING → FAILED → STALE → OK`), SLO budgets, freshness timestamps, and an interactive `ui://paprika/dashboard` MCP App in hosts supporting MCP Apps.
</Step>
<Step title="Built-in native snapshots and optional browser DOM QA">
`render_dashboard` and `render_chart` work out of the box via Paprika's pure-Go native renderer—synced 1:1 across all 36 chart types—returning Gamma light/dark PNGs or vector SVGs directly from live signals. When the isolated Chromium [browser verification worker](../../../docs/guides/observe-browser-renderer.md) is enabled, it additionally audits clipped text, internal scrollbars, empty plots, and responsive overflow across phone through ultrawide viewports.
</Step>
</Steps>

<Figure title="Storefront · Service Health in Paprika Insights" badge="Demo Explorer · 17 widgets" href="https://paprikacd.github.io/paprika/demo/dashboard/insights/?example=1&dashboard=example-paprika-storefront-service" cta="Open in Demo Explorer" caption="Synchronized crosshairs, shared time domains, latency distribution heatmaps, and multi-window SLO error budgets rendered identically in the browser and native Go snapshots.">

![Paprika Insights Service Health dashboard in dark theme showing KPI stats, stacked requests by status class, latency distribution heatmap, latency percentiles, and availability objective](../../../docs/images/insights-storefront-service.png)

</Figure>

## Truthfulness as a platform invariant

AI systems amplify ambiguity. If a monitoring backend collapses missing telemetry into `0%`, blends unallocated cluster spend into a canary's cost per request, or silently falls back from exact trace-ID log lookup to a noisy service search, both humans and agents will make bad rollout decisions with high confidence.

Every surface we add to Paprika enforces explicit truthfulness contracts:

- **Nine evidence coverage states** keep `zero_valued` distinct from `no_data`, `missing_expected`, `partial`, `sampled`, `stale`, `uninstrumented`, and `failed`.
- **Correlated Loki logs** (`POST /api/insights/related-logs`) fail closed on `exact_id` when trace or span IDs are absent instead of silently broadening scope.
- **Pyroscope differential profiling** validates Flamebearer v1 sample accounting (`exclusive_samples == numTicks`) and keeps share deltas in percentage points (`pp`).
- **OpenCost interval allocations** keep bounded windows (`1h–168h`) un-rescaled and isolate `unallocated` spend outside cohort unit-cost ratios.
- **Historical alert rule dry-runs** (`POST /api/insights/rule-dryrun`) stamp `runMode: "simulated"` and `externalEngineParityClaim: false` so simulations never masquerade as live Alertmanager state.

<Note title="What AI orchestration cannot replace">
Governed MCP tools, schema validation, and rendered snapshots make delivery and incident investigation dramatically faster, but they do not replace human ownership of production approval gates, scrape pipeline reliability, or SLO targets. A green `query_dashboard` call reports data availability, not business correctness; a ready pod still requires drift verification against Git.
</Note>

## Where to go next

You can explore all 36 chart renderers on synthetic data in the [public Chart Showcase](/paprika/#charts), open any of the 39 live boards in the [Demo Explorer](https://paprikacd.github.io/paprika/demo/dashboard/insights/?example=1&dashboard=example-paprika-storefront-service), or dive into the guides behind this architecture:

<CardGrid cols="3">
<Card eyebrow="Blog · Workbenches" title="Correlated logs, profiles & costs" href="truthful-investigation-workbenches-logs-profiles-and-costs.md" cta="Read article">
How Paprika connects Loki logs, Pyroscope stacks, and OpenCost intervals under one RBAC boundary.
</Card>
<Card eyebrow="Blog · Co-authoring" title="Dashboards as code for humans & AI" href="dashboards-as-code-and-ai-coauthoring.md" cta="Read article">
YAML rows, TypeScript, Terraform, Explore metadata, exact ETags, and 20-revision semantic diffs.
</Card>
<Card eyebrow="Docs · Start" title="Install Paprika" href="../../../docs/getting-started.md" cta="Deploy first app">
Install the CLI and Kubernetes operator, connect providers, and run your first verified release.
</Card>
</CardGrid>

# Replacing Argo CD + Grafana glue with release-bound Kubernetes dashboards

Almost every mature Kubernetes team builds the same fragile bridge sooner or later: an Argo CD or Flux installation for GitOps sync on one side, a Grafana instance for Prometheus and Loki dashboards on the other, and a growing pile of annotation templates, deep-link URL generators, and folder-permission scripts trying to connect the two.

It looks harmless until the third time a service renames its Prometheus `job` label, a scrape target stalls and draws a reassuring flat `0%` error line during an outage, or an on-call engineer spends ten minutes hunting through nested Grafana folders to find the board that actually covers the failing canary.

Replacing brittle CD-to-dashboard glue does **not** mean throwing away Prometheus, Loki, or Tempo. It means binding truthful, release-aware dashboards directly to your Kubernetes `Application` and `Release` model—and letting your existing telemetry stores do what they do best.

<Focus eyebrow="Check data coverage rules" badge="9 Coverage States · Zero Fake Zeroes" title="Review Paprika's dashboard data coverage guide" href="../../../docs/guides/dashboard-data-coverage.md" cta="Read coverage guide">
Learn how Paprika separates reachable providers from real telemetry coverage, handles mixed OTel HTTP schemas, and validates live boards automatically.
</Focus>

## Why Argo CD + Grafana glue breaks down over time

When your delivery controller and your dashboard layer know nothing about each other's schemas, four operational leaks appear in every cluster:

1. **Broken deep links and drifted variables:** Annotation-based URLs (`link.argocd.argoproj.io/...`) hardcode dashboard UIDs and query parameters (`var-namespace`, `var-service`). Rename a dashboard or switch from legacy `http_request_count_total` to stable OpenTelemetry `http_server_request_duration_seconds_bucket`, and links silently land on empty panels.
2. **Reachability mistaken for coverage:** Standard dashboards happily render `0% error rate` or `0 ms` when a Prometheus exporter stops scraping, a ServiceMonitor selector drifts, or a canary receives zero traffic. During a rollout, a fake zero is far worse than an explicit error.
3. **Siloed signals across tools:** Jumping from a RED metric spike to Tempo traces, Loki logs, Pyroscope profiles, and OpenCost spend requires manually carrying time windows and trace IDs across separate query builders—often resulting in overly broad namespace log queries when trace IDs are absent.
4. **No ETag or schema discipline for edits:** Shared dashboards suffer from silent last-write-wins overwrites and unvalidated PromQL edits that only surface as broken panels during the next incident.

## Declarative `covers` selectors: bind telemetry to the Application

In **Paprika Insights**, dashboards are not orphaned JSON files living in unrelated folders. Every dashboard can declare declarative **`covers` selector rules** matching Kubernetes namespaces, `Application` names, or glob patterns and binding template variables (`$namespace`, `$service`, `$cluster`) directly to the workload.

When an engineer opens an `Application` page—or an AI assistant calls `list_application_dashboards`—Paprika resolves every covering dashboard automatically alongside the active pinned `Release` commit SHA, live desired-state diff, and resource health.

| Capability | Stitched Argo CD + Grafana glue | Paprika Insights (release-bound) |
| --- | --- | --- |
| **Service-to-dashboard link** | Hand-maintained annotations & hardcoded dashboard UIDs | Declarative `covers` selector rules resolved live per `Application` |
| **Release context** | External webhook annotations or manual timestamp matching | Same control plane knows exact pinned `Release` SHA, canary weights, and health vs. drift |
| **Missing telemetry behavior** | Often coalesced to `0` (`or vector(0)`) hiding broken scrapes | **9 explicit coverage states** (`zero_valued`, `no_data`, `missing_expected`, `partial`, `sampled`, `stale`, `uninstrumented`, `failed`, complete) |
| **Log & trace correlation** | Copy-paste trace IDs or broad namespace fallback | `exact_id` Loki/Tempo correlation that fails closed instead of widening silently |
| **Dashboard editing safety** | Last-write-wins JSON overwrites | Exact-ETag writes, 20-revision history with semantic diff, and CLI/CI lint gates |
| **Charting & snapshot fidelity** | Heavy browser bundles; separate screenshot plugins | **36 in-tree SVG chart types** synced 1:1 with a pure-Go native renderer (`internal/insights/render`) |

## Keep your existing Prometheus, Loki, Tempo, Pyroscope, and OpenCost

Consolidating the dashboard and navigation layer does not require re-ingesting a single byte of telemetry. Paprika's **Observability Gateway** connects directly to the backends you already operate via `ObservabilityProvider` resources:

- **Dedicated read credentials:** Keep write-only OTLP ingestion tokens separate from `metrics:read` query credentials, stored strictly inside Kubernetes Secrets labeled `observability.paprika.io/credentials=true`.
- **Mixed OTel schema discipline:** Query legacy custom counters (`http_request_count_total`) and stable OTel histograms (`http_server_request_duration_seconds_bucket`) cleanly without summing incompatible metric families together.
- **Strict empty-vs-zero semantics:** An absent error-class series becomes `0` *only* against observed request traffic (`> 0`). Zero-traffic error ratios and quantiles remain explicitly undefined (`N/A`), never `0%` or `0 ms`.

## How to verify dashboards continuously in CI (not during an outage)

Most dashboard regressions go unnoticed until someone is paged. Paprika treats dashboards as testable engineering contracts:

<Steps>
<Step title="Lint schemas and starters in CI">
Run `go run ./cmd/paprika-insights lint` against your starter catalogs and saved dashboards so invalid chart types, broken variable references, or unguarded zero-fill patterns fail pull requests before deployment.
</Step>
<Step title="Patch queries with exact-ETag receipts">
When migrating PromQL across a fleet of services (such as adopting stable OTel HTTP conventions), preview and apply patches using exact-ETag verification (`hack/insights-patch/` and `hack/service-overview/`) so concurrent human edits are never clobbered.
</Step>
<Step title="Verify live data coverage across real variables">
Use `query_dashboard` (or `ui/e2e/insights-service-overview.e2e.mjs`) across at least two real services or namespaces to confirm finite chart history, stat precision, matching Tempo trace services, and light/dark visual rendering.
</Step>
</Steps>

<Tip title="Start read-only without touching Argo CD">
You do not need to replace Argo CD or Flux to retire dashboard glue. Deploy Paprika's Observability Gateway and Insights against your existing Prometheus, Loki, and Tempo backends first, bind starter boards (`service-overview`, `slo-burn-rate`, `namespace-capacity`), and experience truthful release-aware navigation before migrating a single delivery namespace.
</Tip>

## Where to go next

<CardGrid cols="3">
<Card eyebrow="Blog · Playbook" title="The tool-sprawl consolidation playbook" href="platform-engineering-tool-sprawl-consolidation-playbook.md" cta="Read playbook">
Unify the read path first, then coexist cleanly beside Argo CD or Flux per namespace.
</Card>
<Card eyebrow="Blog · Workbenches" title="Correlated logs, differential profiling & costs" href="truthful-investigation-workbenches-logs-profiles-and-costs.md" cta="Read article">
See exact-ID Loki log pivots, Tempo span waterfalls, Pyroscope flamegraphs, and OpenCost windows.
</Card>
<Card eyebrow="Compare · Argo CD" title="Paprika vs Argo CD" href="/paprika/compare/argocd/" cta="Compare tradeoffs">
Factual breakdown of diffing, built-in pipelines, progressive delivery, and integrated observability.
</Card>
</CardGrid>

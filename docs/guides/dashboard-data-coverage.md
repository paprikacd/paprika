# Validating dashboard data coverage

A healthy provider proves that its endpoint is reachable. A successful query with zero series does not prove that a dashboard has the telemetry it needs. Validate the source identity, metric names, labels, units, and time window before treating an imported or newly authored dashboard as live.

<Important title="Reachability is not coverage">
An empty result can mean a paused stack, a missing metric exporter, a mismatched service label, or an ingestion-only token that lacks `metrics:read`. Paprika never fabricates zeros or falls back to sample fixtures when live data is absent.
</Important>

## Service overview and mixed OTel schemas

A shared `service` variable commonly binds both HTTP metrics and Tempo trace searches on the same board. Different services in a cluster often emit different HTTP metric conventions:

<Columns cols="2">
<Column title="Legacy / custom HTTP counters">
Services emitting custom request counters (for example `http_request_count_total`) and millisecond histogram buckets scoped by `otel_scope_name` or `job`. Keep queries scoped to the owning job rather than summing across incompatible instruments.
</Column>
<Column title="Stable OTel HTTP conventions">
Services emitting `http_server_request_duration_seconds_bucket` and `_count` keyed by `service_name`. Multiply second-based quantiles by `1000` for millisecond panels, and verify that both a `MeterProvider` and Prometheus exporter are initialized alongside tracing.
</Column>
</Columns>

<Warning title="Traces alone do not populate HTTP metrics">
Initializing an OpenTelemetry `TraceProvider` and exposing `/metrics` is not sufficient if the application has not registered an OTel `MeterProvider` before wiring its HTTP middleware. Verify active series in **Explore** or via `list_metric_names` before editing panel expressions.
</Warning>

Follow these rules whenever you patch or migrate service-overview queries:

- Select each schema independently instead of summing incompatible metric families together.
- Keep missing telemetry empty. An absent error-class series may become `0` only relative to observed request traffic (`> 0`).
- Zero-traffic error percentages and latency quantiles remain undefined (`null` / `N/A`), never `0%` or `0 ms`.
- Apply bulk query migrations with exact-ETag checks (for example using the patch tooling under [`hack/service-overview/README.md`](../../hack/service-overview/README.md)) only after the owning scrape job exposes the expected metric and service labels.

## Mapping imported dashboards to real telemetry stacks

An imported dashboard bundle often spans several independent monitoring backends. A compatible Prometheus API is not evidence that it contains the intended workload's metrics:

| Dashboard family | Typical required source | Common mismatch to check |
| --- | --- | --- |
| Application operations & RED metrics | Workload Prometheus / Mimir / Grafana Cloud Prometheus | Reading a cluster-infra Prometheus that does not scrape application workloads |
| Database exporter & SQL analytics | Exporter (`postgres_exporter`) or read-only PostgreSQL adapter for the target database | Matching `pg_stat_database_*` from an unrelated database instance (`datname`) |
| Prometheus self-monitoring | The Prometheus instance serving the target scrape pool | Querying a federated or remote-write target that drops self-scrape metrics |
| Traces & span waterfalls | Tempo or OTLP backend receiving spans for the same `service.name` | Mismatched service naming between Prometheus labels and Tempo resource attributes |
| Profiles & interval costs | Pyroscope and OpenCost providers scoped to the same cluster and namespace | Unlabelled credentials or misaligned window bounds (`<= 24h` for profiles, `1h–168h` for OpenCost) |

<Tip title="Keep ingestion and read credentials separate">
OTLP and remote-write ingestion credentials frequently have write-only scope. Discover your Prometheus query endpoint and tenant from stack metadata, then provision a dedicated credential with `metrics:read` inside a Kubernetes Secret labelled `observability.paprika.io/credentials=true`. Never embed tokens in dashboards, saved queries, or Git.
</Tip>

## Verification workflow

<Steps>
<Step title="Discover live metric names, labels, and metadata">
Use **Insights → Explore** (which queries Prometheus `metric_metadata` automatically via `GET /api/providers/{id}/metadata?kind=metric_metadata`) or the Observe MCP tools `list_metric_names`, `list_label_names`, and `list_label_values`. Check for OTel unit or type suffixes (`_seconds`, `_total`) and verify that error-ratio operands share identical vector labels.
</Step>
<Step title="Match window length to scrape and batch cadence">
Periodically sampled batch jobs and billing exports may require windows longer than five minutes. Use actual source timestamps and avoid inventing continuous history between sparse runs.
</Step>
<Step title="Rebind saved queries cleanly when switching providers">
Changing a saved query's provider changes its identity. Create a new saved query targeting the verified provider, then update the dashboard's widget references using the dashboard's latest ETag while preserving shared parameter bindings and unrelated widgets.
</Step>
<Step title="Verify live execution across multiple variable values">
Run `query_dashboard` (or inspect the live workspace) and test a second filter selection—such as a second service or namespace—to confirm variable substitution, finite chart history, stat precision, and matching trace services.
</Step>
</Steps>

<Focus eyebrow="Interactive reference" badge="Demo Explorer" title="Compare healthy coverage with intentional empty states" href="https://paprikacd.github.io/paprika/demo/dashboard/insights/?example=1&dashboard=example-paprika-storefront-service" cta="Open Service Health in Demo Explorer">
Explore how Paprika Insights renders synchronized traffic, latency heatmaps, and SLO burn rates in the live browser demo, or review the [investigation workbenches guide](insights-workbenches.md#evidence-coverage-and-sampling-provenance) for all nine evidence coverage states.
</Focus>

## Automated browser checks

`ui/e2e/insights-service-overview.e2e.mjs` enforces real data coverage for every configured service by default. It verifies finite chart history, stat precision, matching trace services, shared filters, light and dark rendering, and unchanged saved documents. Reserve explicit empty expectations strictly for intentional negative test cases rather than waiving a missing production source.

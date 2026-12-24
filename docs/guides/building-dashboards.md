# Building and Authoring Dashboards

Paprika Insights lets platform engineers, SREs, and authorized AI assistants author truthful, schema-validated dashboards in three ways—through the **visual widget editor**, **dashboards-as-code**, or **Observe MCP (`/observe/mcp`)**—while querying your existing Prometheus, Loki, Tempo, Pyroscope, OpenCost, and PostgreSQL stores in place.

![Signal Line illustration showing open telemetry stores feeding a four-chart precision drafting board linked cleanly to an isometric Kubernetes workload cube](../images/dashboards-charts-covers.png)

## End-to-end dashboard building workflow

<Steps>
<Step title="1. Register a read-only ObservabilityProvider">
Connect your existing Prometheus/Mimir, Loki, Tempo, OTLP, Pyroscope, OpenCost, cloud monitoring, or read-only PostgreSQL backend via an `ObservabilityProvider`. Keep dedicated `metrics:read` credentials inside a Kubernetes Secret labeled `observability.paprika.io/credentials=true`—separate from write-only OTLP ingestion tokens.
</Step>
<Step title="2. Discover real metrics, labels, and units first">
Never guess metric names from memory. Open **Insights → Explore** (which queries `/api/providers/{id}/metadata?kind=metric_metadata`) or call `list_observability_providers`, `list_metric_names`, `list_label_names`, and `list_label_values` over `/observe/mcp`. Check whether services emit legacy counters (`http_request_count_total`) or stable OpenTelemetry histograms (`http_server_request_duration_seconds_bucket`)—never sum incompatible schemas together.
</Step>
<Step title="3. Create reusable saved queries with honest zero semantics">
Bind each widget to a canonical `provider_id` and parameterized saved query (`$namespace`, `$service`, `$cluster`). Follow Paprika's strict truthfulness rules:
- Leave missing telemetry empty (`no_data` / `missing_expected`) instead of wrapping queries in blind `or vector(0)`.
- Coalesce an absent error-class series to `0` **only** against observed request traffic (`> 0`).
- Keep zero-traffic error percentages and latency quantiles explicitly undefined (`N/A`), never `0%` or `0 ms`.
</Step>
<Step title="4. Choose the right chart type and bind covers selectors">
Pick from Paprika's **36 in-tree chart types** ([Charts Reference](charts-reference.md)), organize rows cleanly on a shared time domain with synchronized crosshairs, and add declarative [`covers` rules](linking-dashboards.md) so the board attaches automatically to your Kubernetes `Application`s.
</Step>
<Step title="5. Save with exact ETags and verify both data and visual rendering">
Every dashboard and saved-query update requires the exact current `ETag` (preventing silent concurrent overwrites) and keeps a **20-revision history with semantic diffs**. After saving:
- Run `query_dashboard` across at least two real filter values to verify live freshness, finite series, and zero query errors.
- Run `render_dashboard` (using the 1:1 pure-Go native renderer or optional Chromium worker) to inspect the rendered light and dark layout visually.
</Step>
</Steps>

## Lint and validate dashboards in CI

Treat dashboards like production code with Paprika's schema linter and patch tooling:

```sh
# Validate starter catalogs and dashboard JSON against published schemas
go run ./cmd/paprika-insights lint \
  --served-schema-examples ui/packages/insights/src/repository-examples/catalog.json \
  internal/insights/starters
```

For bulk query updates across live boards (such as migrating services to stable OTel HTTP conventions), use exact-ETag patch plans (`hack/insights-patch/` and `hack/service-overview/`) so concurrent human edits are never lost.

## Co-authoring dashboards safely with AI agents

Connecting an AI assistant to `/observe/mcp` with `paprika:insights:write` (which still requires the signed-in human's Insights write permissions) executes the exact same closed loop: `get_insights_schema` → `list_metric_names` → exact-ETag write → `query_dashboard` → `render_dashboard`.

## Related guides

- [Charts and Visualization Reference (36 Chart Types)](charts-reference.md)
- [Linking Dashboards to Applications (`covers`)](linking-dashboards.md)
- [Validating Dashboard Data Coverage](dashboard-data-coverage.md)
- [Dashboards as Code](dashboards-as-code.md)
- [Dashboard Repository Examples](dashboard-repository-examples.md)
- [Build and Verify Dashboards Through MCP (Blog)](/paprika/blog/building-dashboards-with-mcp/)

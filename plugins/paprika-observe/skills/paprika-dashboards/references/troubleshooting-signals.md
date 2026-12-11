# Troubleshooting Signals and Queries

Use this decision tree whenever a widget renders empty, stale, partial, truncated, or errored.

## 1. Check provider health & ID mapping first

1. Call `list_observability_providers` (or `get_observability_provider`) and inspect `state`:
   - `NotConfigured` / `NotAvailable`: backend not reachable or capability unsupported — empty results are expected, never report "zero traffic".
   - `Forbidden`: backend rejected credentials (permissions issue, not connectivity).
   - `Error`: transient or config failure on last probe.
2. Call `list_insights_providers` and verify the widget's `providerId` matches the opaque `id` corresponding to the intended `providerRef` (`<namespace>/<name>`) and supports the widget's `dataKind` (`metrics`, `records`, or `traces`).

## 2. Diagnose empty metric panels

1. Confirm the metric exists: `list_metric_names` with a short `prefix`.
2. Inspect exact label names and values present right now:
   - `list_metric_series` with `metric: "<metric_name>"` (fastest way to see exact label keys/values).
   - `list_label_names` and `list_label_values` for variable-bound labels.
3. Check metric type with `get_metric_metadata`:
   - **Counters** require `rate(...[5m])` or `increase(...)`; plotting raw counters produces monotonically climbing ramps.
   - **Gauges** should be read directly (`avg`, `max`, `sum`).
   - **Histograms** need `sum by (le) (rate(<metric>_bucket[5m]))` for `histogram_quantile(...)` or `distribution-heatmap`.
4. Probe directly with `query_metrics`:
   - Use `"instant": true` to check whether a sample exists at `end` without range step alignment issues.
   - Set `"step_seconds"` explicitly (e.g., `60`) when matching a dashboard's scrape interval.

## 3. Diagnose variable & SQL binding failures

- **Unset variable:** Every variable referenced via `{{name}}` or `queryRef.bindings` must declare a `defaultValue` (or receive an override in `query_dashboard`).
- **Multi-value variables:** A variable with `"multi": true` must use regex matching (`=~{{cluster}}`) in PromQL, never `={{cluster}}`. Passing `[]` selects All.
- **Sourced variables:** Check `variableDefinitions[].state` and `warnings` in `query_dashboard`. If `sourceOptions` is empty or errored, the UI falls back to `options` (`fallbackOptions`).
- **PostgreSQL range & parameter bindings:** PostgreSQL queries do **not** inherit the dashboard time range automatically. Bind `{"range":"start"}` and `{"range":"end"}` in the JSON `parameters` array and reference them positionally (`$1`, `$2`, `$3`) in fixed SQL text — never interpolate `{{var}}` directly into SQL:

```json
{
  "sql": "SELECT route, round(avg(duration_ms)::numeric, 1) AS avg_ms, count(*) AS requests FROM request_log WHERE service = $1 AND observed_at >= $2 AND observed_at <= $3 GROUP BY route ORDER BY avg_ms DESC LIMIT 25",
  "parameters": [{{service}}, {"range": "start"}, {"range": "end"}]
}
```

## 4. Interpret `query_dashboard` & `validate_dashboard` diagnostics

| Field | Meaning and next action |
| --- | --- |
| `validate_dashboard(execute: true)` `data.*` warnings | Flags empty results, single-point series, mismatched labels, or provider errors before you save. |
| `widgets[].state` | Data availability (`ok`, `empty`, `partial`, `error`, `unavailable`, `not_run`) — never service health. |
| `widgets[].sample.stale` | Latest sample is older than `options.staleAfterSeconds`; triggers `attention.stale`. |
| `widgets[].providerTruncation` | `row_limit` means the first N rows/series/traces were returned (narrow filters/groupings); `partial` or `provider_warning` means the backend reported incomplete execution. |
| `omitted` (top-level array) | Output hit the 130 KiB budget and dropped optional detail in order; re-query with `widget_ids: ["<id>"]` to retrieve full detail for specific widgets. |
| `warnings` (top-level array) | Variable override outside declared/sourced options, empty override, or degraded variable source. |
| `widgets[].slo.state` | Evaluates the authored SLO objective (`meeting`, `at_risk`, `breaching`, `unknown`, `partial`) with `reasons` (`no_traffic` ≠ zero errors; `incomplete` = group cap truncated). |
| `widgets[].comparison.state` | When `not_run`, the prior window wasn't evaluated — never report "0% change". |
| `widgets[].ranking.partial` | `record-table` `rank` orders only loaded rows; add `ORDER BY` in SQL / `topk` in PromQL for source-wide ranking. |

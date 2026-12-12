# Grafana Pyroscope profiling provider

The `pyroscope` Observability Gateway connector queries Grafana Pyroscope's `/pyroscope/render` HTTP API over bounded time ranges and normalizes validated single Flamebearer v1 responses into typed `dataframe.Frame` records on the `records` signal. Paprika Insights uses this connector for authorized live differential CPU and memory profiling without exposing Pyroscope endpoints or credentials to the browser.

<Figure title="Performance Workbench · Differential Latency & Attribution" badge="Chart Showcase · Interactive study" href="https://paprikacd.github.io/paprika/charts/#performance-workbench" cta="Open Performance Workbench" caption="Compare candidate versus baseline behavior using bounded distributions and non-overlapping attribution; live Pyroscope captures feed the same differential workbench in Insights.">

![Paprika Performance Workbench showing candidate versus baseline latency distribution heatmap, build distributions, and phase contributions](../images/insights-performance-workbench.png)

</Figure>

## Configuration and authentication

<Important title="Credentials stay server-side in labelled Secrets">
Never place tokens or passwords in `spec.config`; the admission webhook rejects inline credentials. Any Secret referenced by `credentialsSecretRef` must carry the opt-in label `observability.paprika.io/credentials=true`.
</Important>

<Steps>
<Step title="Create and label the credential Secret (if authenticated)">
<Tabs label="Pyroscope authentication">
<Tab label="Bearer token">
```sh
kubectl create secret generic pyroscope-credentials \
  -n observability \
  --from-literal=credentials="<your-pyroscope-token>"

kubectl label secret pyroscope-credentials -n observability \
  observability.paprika.io/credentials=true
```
</Tab>
<Tab label="HTTP Basic Auth">
```sh
kubectl create secret generic pyroscope-credentials \
  -n observability \
  --from-literal=credentials="Basic $(printf '%s:%s' '<user>' '<password>' | base64)"

kubectl label secret pyroscope-credentials -n observability \
  observability.paprika.io/credentials=true
```
</Tab>
</Tabs>
</Step>
<Step title="Apply the ObservabilityProvider manifest">
```yaml
apiVersion: observability.paprika.io/v1alpha1
kind: ObservabilityProvider
metadata:
  name: pyroscope
  namespace: observability
spec:
  type: pyroscope
  config:
    endpoint: http://pyroscope.observability:4040
    # Optional shared HTTP settings:
    # headers:
    #   X-Scope-OrgID: production
    # insecureSkipTLS: false
  # Optional for authenticated Pyroscope endpoints:
  # credentialsSecretRef:
  #   name: pyroscope-credentials
  #   key: credentials
```
</Step>
<Step title="Verify readiness and test from Insights">
Confirm the gateway prober reports `OK`, then open **Insights → Data sources** and click **Test connection** (executes a bounded 5-minute `process_cpu:cpu:nanoseconds:cpu:nanoseconds{}` probe):

```sh
kubectl get observabilityproviders -n observability
```
</Step>
</Steps>

Configuration reference:

- `endpoint` is required and must be an absolute `http` or `https` URL. The connector appends `/pyroscope/render` and rejects unknown config keys.
- `headers` (optional) accepts up to 16 extra HTTP headers (up to 4 KiB combined), such as multi-tenant `X-Scope-OrgID`.
- `credentialsSecretRef` (optional) sends a raw token as `Authorization: Bearer <token>`, while values prefixed with `Bearer ` or `Basic ` are forwarded as written.
- Access control follows the caller's Kubernetes namespace RBAC on `observabilityproviders`, enforced per request by the Observability Gateway.

## Query contract

Pass a Pyroscope profile selector in `query` with `signal: "records"` (or `kind: "records"` in Insights Explore and `query_records` over Observe MCP):

```text
process_cpu:cpu:nanoseconds:cpu:nanoseconds{service_name="checkout-api",version="v2.8.1"}
```

When queried through the Insights Explore workspace or `InsightsClient.query`, the active dashboard/request `start` and `end` bounds are forwarded automatically.

### Bounds and validation

| Bound | Limit | Behavior when exceeded or invalid |
| --- | --- | --- |
| Time window | `> 0` and `<= 24h` | Rejected as unsupported (`StateNotAvailable`) |
| Health probe window | Trailing `5m` when `start`/`end` are both omitted | Used by the gateway status prober and Insights **Test connection** |
| `max-nodes` (`limit`) | Default `1024`, clamped to `16..4096` | Clamped safely before calling `/pyroscope/render` |
| Response body | `4 MiB` | Refused with `StateError` without echoing upstream bodies |
| Flamebearer format | Version `0` or `1`, `format: "single"` | Multi-profile or non-single payloads are rejected |
| Symbol & depth bounds | `<= 20,000` symbols, `<= 128` stack frames | Rejected on overflow |
| Sample accounting | Sum of exclusive leaf samples must equal `numTicks` | Mismatched totals fail validation instead of showing skewed shares |
| Output frame | `<= 1,000` scalar rows (or caller `limit`) | Truncated explicitly (`truncated: true`, `partial: true`) |

## Returned record frame columns

Each row represents one validated exclusive leaf stack path:

| Column | Type | Unit | Meaning |
| --- | --- | --- | --- |
| `call_path` | `string` | — | Semicolon-delimited root-to-leaf call path (synthetic `total` wrapper stripped) |
| `frame` | `string` | — | Leaf frame label |
| `raw_address` | `string` | — | Raw hex address (e.g. `0x4012ab`) when unsymbolized, else empty |
| `exclusive_samples` | `number` | Profile unit | Exclusive (self) samples attributed to the leaf frame |
| `sample_rate_hz` | `number` | `Hz` | Profile sample rate (defaults to `100` when omitted by Pyroscope) |
| `profile_type` | `string` | — | Canonical type (`cpu`, `alloc_space`, `alloc_objects`, `goroutines`) |
| `unit` | `string` | — | Canonical unit (`samples`, `bytes`, `objects`, etc.) |
| `build_id` | `string` | — | Build or release identifier reported in Flamebearer metadata |
| `symbol_status` | `string` | — | `symbolized`, `partial_symbols`, or `raw_addresses` |
| `partial` | `boolean` | — | `true` when Pyroscope or row caps truncated the capture |
| `duration_seconds` | `number` | `s` | Capture window duration in seconds |

## Live differential profiling in Insights

`@paprika/insights-ui` exports `createGatewayProfileFetcher(client)` and `decodePyroscopeRecordFrame(frame, meta)` to connect shared Pyroscope providers directly to the differential profile workbench:

<Columns cols="2">
<Column title="Provenance & live cancellation">
- Control and canary fetches run in parallel through `InsightsClient.query` with `AbortSignal` cancellation so superseded requests never overwrite newer selections.
- Live gateway captures (`sourceKind: "live"`) stay strictly distinct from imported captures (`sourceKind: "imported"`), and failed refreshes mark prior results `stale_error` instead of falling back to samples.
</Column>
<Column title="Honest sample accounting">
- Exclusive leaf totals reconcile across frames; inclusive parent totals are reported separately and never summed as disjoint costs.
- Normalization modes (`cpu_time` in seconds, `per_request` in ms/request, and `share` in `%`) keep share deltas strictly in percentage points (`pp`). Incompatible profile types or units are blocked explicitly.
</Column>
</Columns>

## Verification

Run a scoped selector in **Insights → Explore** or via Observe MCP `query_records` and inspect the returned `call_path`, `exclusive_samples`, `build_id`, and `symbol_status` columns.

## Related guides

<CardGrid cols="2">
<Card eyebrow="Gateway" title="Observability Gateway" href="observability-gateway.md" cta="Read guide">
`ObservabilityProvider` RBAC, capacity bulkheads, and additional CA certificates.
</Card>
<Card eyebrow="Workbenches" title="Insights investigation workbenches" href="insights-workbenches.md" cta="Read guide">
Differential profiling, correlated Loki logs, rule dry-runs, synthetic journeys, and cost allocation.
</Card>
</CardGrid>

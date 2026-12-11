# Grafana Pyroscope profiling provider

The `pyroscope` Observability Gateway connector queries Grafana Pyroscope's
`/pyroscope/render` HTTP API over bounded time ranges and normalizes validated
single Flamebearer v1 responses into typed `dataframe.Frame` records on the
`records` signal. Paprika Insights uses this connector for authorized live
differential CPU and memory profiling without exposing Pyroscope endpoints or
credentials to the browser.

## Configuration and authentication

Register a namespaced `ObservabilityProvider` CR with `type: pyroscope`:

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

- `endpoint` is required and must be an absolute `http` or `https` URL. The
  connector appends `/pyroscope/render` and rejects unknown config keys.
- `headers` (optional) accepts up to 16 extra HTTP headers (up to 4 KiB
  combined), such as multi-tenant `X-Scope-OrgID`. Never place credentials in
  `spec.config`; the admission webhook rejects inline token or password fields.
- `credentialsSecretRef` (optional) references a Secret labelled
  `observability.paprika.io/credentials=true`. A raw token is sent as
  `Authorization: Bearer <token>`, while values already prefixed with `Bearer `
  or `Basic ` are forwarded as written.
- Access control follows the caller's Kubernetes namespace RBAC on
  `observabilityproviders`, enforced per request by the Observability Gateway.

Label a manually created credential Secret before referencing it:

```sh
kubectl label secret pyroscope-credentials -n observability \
  observability.paprika.io/credentials=true
```

## Query contract

Pass a Pyroscope profile selector in `query` with `signal: "records"` (or
`kind: "records"` in Insights Explore and `query_records` over Observe MCP):

```text
process_cpu:cpu:nanoseconds:cpu:nanoseconds{service_name="checkout-api",version="v2.8.1"}
```

When queried through the Insights Explore workspace or `InsightsClient.query`,
the active dashboard/request `start` and `end` bounds are forwarded
automatically.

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

`@paprika/insights-ui` exports `createGatewayProfileFetcher(client)` and
`decodePyroscopeRecordFrame(frame, meta)` to connect shared Pyroscope providers
directly to the differential profile workbench:

- **Control vs. canary fetches** run in parallel through `InsightsClient.query`
  with `AbortSignal` cancellation so superseded requests never overwrite newer
  selections.
- **Explicit source provenance:** Live gateway captures (`sourceKind: "live"`)
  remain strictly distinct from imported pprof/folded fixtures
  (`sourceKind: "imported"`). A failed live refresh preserves the prior scoped
  result as `stale_error` rather than silently falling back to sample data.
- **Honest accounting:** Exclusive sample totals reconcile across frames;
  inclusive parent totals are reported separately and never summed as disjoint
  costs. Normalization modes (`cpu_time` in seconds, `per_request` in
  ms/request when a workload denominator is supplied, and `share` in `%`) keep
  share deltas strictly in percentage points (`pp`) separate from relative
  percentage changes.
- **Compatibility guards:** Comparing incompatible profile types (for example,
  CPU vs. memory allocation) or incompatible units is blocked explicitly.

## Verification

1. Apply the `ObservabilityProvider` manifest and confirm the gateway status
   prober reports `OK`:
   ```sh
   kubectl get observabilityproviders -n observability
   ```
2. Open **Insights → Data sources**, verify the shared Pyroscope provider
   appears under Paprika Observe, and run **Test connection** (executes a
   bounded 5-minute `process_cpu:cpu:nanoseconds:cpu:nanoseconds{}` probe).
3. Run a scoped selector in **Insights → Explore** or via Observe MCP
   `query_records` and inspect the returned `call_path`, `exclusive_samples`,
   `build_id`, and `symbol_status` columns.

## Related guides

- [Observability Gateway](observability-gateway.md) — `ObservabilityProvider`
  RBAC, capacity bulkheads, and additional CA certificates.
- [Insights investigation workbenches](insights-workbenches.md) — Differential
  profiling, correlated logs, rule dry-runs, synthetic journeys, and cost
  allocation.

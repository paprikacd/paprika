# OpenCost allocation provider

The `opencost` Observability Gateway connector queries OpenCost's `/allocation/compute` HTTP API over bounded hour intervals (`1h` to `168h`) with `includeIdle=true` and emits reconciled cohort/category allocation rows as a validated `dataframe.Frame` on the `records` signal.

<Warning title="Interval spend is never rescaled into monthly figures">
Bounded interval totals (such as a 24-hour release window) are never stored in `monthlyAmount` or silently projected into monthly numbers. `__idle__`, `__unallocated__`, and unmatched costs remain explicitly labelled `unallocated` rather than redistributed across control or canary cohorts.
</Warning>

<Figure title="FinOps & Kubernetes Mesh · Capacity & Spend" badge="Demo Explorer · 11 widgets" href="https://paprikacd.github.io/paprika/demo/dashboard/insights/?example=1&dashboard=example-paprika-finops-mesh" cta="Open in Demo Explorer" caption="Pair Kubernetes workload placement with regional spend maps, CPU/memory request efficiency, and spend treemaps in Paprika Insights.">

![Paprika Insights FinOps and Kubernetes Mesh dashboard showing workload placement by availability zone, cloud spend hexmap, fleet efficiency pills, and domain spend treemap](../images/insights-finops-cost.png)

</Figure>

## Configuration and authentication

<Steps>
<Step title="Create and label a Secret (if OpenCost sits behind auth)">
```sh
kubectl create secret generic opencost-credentials \
  -n observability \
  --from-literal=credentials="<your-bearer-token>"

kubectl label secret opencost-credentials -n observability \
  observability.paprika.io/credentials=true
```
</Step>
<Step title="Apply the ObservabilityProvider manifest">
```yaml
apiVersion: observability.paprika.io/v1alpha1
kind: ObservabilityProvider
metadata:
  name: opencost
  namespace: observability
spec:
  type: opencost
  config:
    endpoint: http://opencost.opencost:9003
    # Optional shared HTTP settings:
    # headers:
    #   X-Tenant-ID: platform
    # insecureSkipTLS: false
  # Optional when OpenCost sits behind an authenticated proxy:
  # credentialsSecretRef:
  #   name: opencost-credentials
  #   key: credentials
```
</Step>
<Step title="Verify readiness and run a bounded test query">
Confirm the gateway prober reports `OK` (runs a bounded `1h` `/allocation/compute` probe), then test the connection under **Insights → Data sources**:

```sh
kubectl get observabilityproviders -n observability
```
</Step>
</Steps>

- `endpoint` is required and must be an absolute `http` or `https` URL serving `/allocation/compute`. Unknown config keys are rejected at admission.
- `credentialsSecretRef` (optional) references a Secret labelled `observability.paprika.io/credentials=true`. Raw tokens are sent as `Authorization: Bearer <token>`; `Bearer ` and `Basic ` prefixes are preserved.
- Credentials and endpoints remain server-side in the Observability Gateway and are never sent to the browser or stored in dashboard documents.

## Query contract

Supply either a plain bounded hour window (such as `24h`) or a JSON query specification (recommended in Insights Explore and saved queries):

```json
{
  "window": "24h",
  "aggregate": "label:version",
  "currency": "AUD",
  "controlKey": "v2.8.0",
  "canaryKey": "v2.8.1"
}
```

| Field | Required | Default | Allowed values & behavior |
| --- | --- | --- | --- |
| `window` | Optional when `start`/`end` are set | Derived from `start..end` hours | Explicit integer hours `1h`..`168h` (up to 7 days) |
| `aggregate` | No | `label:version` | `namespace`, `pod`, `controller`, `service`, `node`, `cluster`, or `label:<safe-key>` |
| `currency` | No | `USD` | 3-letter ISO currency code (`[A-Z]{3}`) |
| `controlKey` | No | `""` | Allocation key mapped to cohort `control` |
| `canaryKey` | No | `""` | Allocation key mapped to cohort `canary` |

Unknown JSON fields are rejected (`DisallowUnknownFields`). When `controlKey` or `canaryKey` is supplied, any entry matching neither key — along with `__idle__`, `__unallocated__`, and empty names — is placed in cohort `unallocated`. When neither key is supplied, `__idle__` and `__unallocated__` still map to `unallocated` while other allocation keys preserve their names.

## Returned record frame columns

OpenCost cost fields are grouped into four reconciled categories per cohort:

- **Compute:** `cpuCost + ramCost + gpuCost`
- **Database:** `pvCost + externalCost`
- **Network:** `networkCost + loadBalancerCost`
- **Observability:** `sharedCost`

Non-finite or negative upstream values are sanitized to `0`.

| Column | Type | Unit | Meaning |
| --- | --- | --- | --- |
| `cohort` | `string` | — | `control`, `canary`, `unallocated`, or raw allocation key |
| `category` | `string` | — | `Compute`, `Database`, `Network`, or `Observability` |
| `amount` | `number` | Currency | Reconciled interval spend (rounded to 6 decimals) |
| `currency` | `string` | — | 3-letter ISO currency code |
| `interval_hours` | `number` | `h` | Exact bounded allocation window in hours |
| `basis` | `string` | — | Always `list_price_allocation` for OpenCost reads |
| `allocation_rule` | `string` | — | Human-readable attribution rule for the category |

Responses are capped at `4 MiB` and `1,000` rows (or a lower caller `limit`) with `truncated: true` when clipped.

## Evaluating unit economics with Insights

Pair a live gateway OpenCost `RecordFrame` with release outcome populations (unique attempts vs. completions) using either the HTTP API or frontend adapter:

<Tabs label="Unit-economics integration">
<Tab label="HTTP API (POST /api/insights/cost-allocation/evaluate)">
Requires read-only Insights RBAC (also exposed on `InsightsClient.evaluateCostAllocation`). Pass `openCostFrame` (or explicit `rows`) alongside `outcomes`:

```json
{
  "openCostFrame": { "columns": ["..."], "rows": ["..."] },
  "windowLabel": "24 hours · AUD · OpenCost list-price allocation",
  "outcomes": {
    "controlAttempts": 100000,
    "canaryAttempts": 100000,
    "controlCompletions": 99600,
    "canaryCompletions": 93800,
    "retries": 0,
    "windowCompatible": true
  }
}
```
</Tab>
<Tab label="Frontend adapter (@paprika/insights-ui)">
Use `decodeOpenCostRecordFrame(frame)` to convert a gateway `RecordFrame` into `{ currency, currencySymbol, intervalHours, basis, rows }` for `evaluateCostAllocationLedger(...)` and `CostAllocationView`.
</Tab>
</Tabs>

### Reconciliation and denominator guarantees

<Columns cols="2">
<Column title="Spend reconciliation & unallocated isolation">
- `controlTotal + canaryTotal + unallocatedTotal` is verified against `grandTotal` (`reconciles: true/false`).
- `unallocatedIncludedInCohortRatios` is always `false`: inspecting unallocated spend never silently shifts idle cost into release cohort ratios.
</Column>
<Column title="Attempts vs. completions & missing denominators">
- `per1000Attempts` and `per1000Completions` stay separate so elevated retry traffic never masks a real cost-per-completion regression.
- Missing, zero, non-finite, or window-incompatible (`windowCompatible: false`) denominators return `available: false` (`null`), never `0`, `NaN`, or `Infinity`.
</Column>
</Columns>

## Verification

Run a bounded JSON query in **Insights → Explore** or via Observe MCP `query_records` and confirm `control`, `canary`, and `unallocated` rows reconcile to the exact interval window.

## Related guides

<CardGrid cols="2">
<Card eyebrow="Gateway" title="Observability Gateway" href="observability-gateway.md" cta="Read guide">
`ObservabilityProvider` RBAC, capacity limits, and TLS trust.
</Card>
<Card eyebrow="Workbenches" title="Insights investigation workbenches" href="insights-workbenches.md" cta="Read guide">
Cost allocation ledgers, differential profiling, rule dry-runs, correlated logs, and synthetic journeys.
</Card>
</CardGrid>

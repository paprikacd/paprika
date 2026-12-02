# @paprika/insights

A dashboard for Paprika Insights can be written as a TypeScript program. This package gives that program its types and its builders. It has no dependencies, and it is not published anywhere: it is used from a checkout of this repository.

The types are generated from the published JSON Schemas for dashboards, saved queries and plugin configs, so `src/types.generated.ts` matches the server. Run `node scripts/generate-types.mjs` after a schema changes; the test suite fails until the file is regenerated.

## Using it

Install it from a checkout by path, or import it by a relative path inside this repository:

```sh
npm install /path/to/paprika/sdk/typescript
```

```ts
import { Dashboard, row, stat, timeseries } from "@paprika/insights"

export default new Dashboard("checkout-health", {
  title: "Checkout health",
  timeRange: "6h",
  refreshInterval: 30,
  rows: [
    row({ h: 2 },
      stat("requests", "Request rate", { providerId: "prom-main", query: "sum(rate(http_requests_total[5m]))", unit: "req/s", span: 6 }),
      stat("errors", "Error ratio", { providerId: "prom-main", query: "sum(rate(http_requests_total{code=~\"5..\"}[5m]))", unit: "%", span: 6 }),
    ),
    row({},
      timeseries("latency", "Latency", { providerId: "prom-main", query: "histogram_quantile(0.95, sum by (le) (rate(http_request_duration_seconds_bucket[5m])))", unit: "s", span: 12 }),
    ),
  ],
})
```

A row gives its widgets the twelve columns of the dashboard. A widget takes a `span` of columns, and the rest share what is left. A widget's height is its own `h`, else its row's `h`, else 4. Rows are compiled into a `layout` for each widget when the dashboard is written, so the saved document has the same shape as any other.

`new Dashboard(...)` gives a dashboard. `JSON.stringify(dashboard)` gives the saved document, and `dashboard.toJSON()` gives the same value as an object.

`paprika-insights synth` runs a source like this with Node and prints the saved document, so a program can be checked and converted the same way as any other source. It finds this package through an install, as above, or through `--package DIR` (or `PAPRIKA_INSIGHTS_PACKAGE`) naming this directory. See `docs/guides/dashboards-as-code.md`.

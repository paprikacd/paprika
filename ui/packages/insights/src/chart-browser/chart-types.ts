/**
 * What the chart browser says about each chart type, and the example widgets it draws for it. A specimen names a
 * widget of a sample dashboard in the example library, so every preview is a real widget that can be opened and edited.
 * A preview keeps the height the widget has on its dashboard, so a specimen needs no size of its own here.
 * chart-types.test.ts checks that every listed chart type has an entry and that every specimen exists.
 */

/** The families, in the order the line runs through them. Each answers one question. */
export const CHART_GROUPS = [
  { id: "time", label: "Over time", question: "How did it move?" },
  { id: "value", label: "Single values", question: "Is it all right now?" },
  { id: "compare", label: "Comparison", question: "Which one is bigger?" },
  { id: "distribution", label: "Distribution", question: "How is it spread?" },
  { id: "status", label: "Status and history", question: "What broke, and when?" },
  { id: "records", label: "Tables and records", question: "Which one exactly?" },
  { id: "place", label: "Maps and flows", question: "Where is it, and what feeds it?" },
  { id: "kubernetes", label: "Kubernetes", question: "Will it fit?" },
] as const
export type ChartGroupId = (typeof CHART_GROUPS)[number]["id"]

export interface ChartSpecimen {
  /** A sample dashboard id in the example library. */
  readonly dashboard: string
  /** A widget id on that dashboard. */
  readonly widget: string
}

export interface ChartTypeNote {
  readonly group: ChartGroupId
  /** The question this chart answers well. */
  readonly goodFor: string
  /** The data it needs from its query. */
  readonly needs: string
  readonly specimens: readonly ChartSpecimen[]
}

const service = "example-paprika-storefront-service"
const reliability = "example-paprika-storefront-reliability"
const edge = "example-paprika-storefront-edge"
const cluster = "example-paprika-kubernetes-cluster"
const namespace = "example-paprika-kubernetes-namespace"
const workload = "example-paprika-kubernetes-workload"
const grid = "example-paprika-studies-grid"
const inference = "example-paprika-studies-inference"
const market = "example-paprika-studies-market"
const postgres = "example-paprika-postgres-analytics"
const postgresDisk = "example-paprika-postgres-disk"
const postgresQueries = "example-paprika-postgres-queries"
const postgresSessions = "example-paprika-postgres-sessions"
const postgresReplication = "example-paprika-postgres-replication"
const frontendRum = "example-paprika-frontend-rum"
const productDelivery = "example-paprika-product-delivery"

/** Keyed by the widget type, or by the plugin id for a plugin. */
export const CHART_TYPE_NOTES: Readonly<Record<string, ChartTypeNote>> = {
  timeseries: {
    group: "time",
    goodFor: "How a signal moved, and when it changed. Add a reference line for an objective, a baseline band to compare with yesterday, and event markers for incidents or releases.",
    needs: "Metric series with samples over the range. One line for each series.",
    specimens: [
      { dashboard: service, widget: "service-latency-quantiles" },
      { dashboard: reliability, widget: "reliability-burn" },
      { dashboard: frontendRum, widget: "fe-cwv-trend" },
      { dashboard: productDelivery, widget: "prod-api-latency" },
    ],
  },
  "stacked-timeseries": {
    group: "time",
    goodFor: "Parts of a whole over time, when the total matters as much as each part. Areas for continuous signals, bars for counts in each interval.",
    needs: "Metric series that add up to a meaningful total, such as requests by status class.",
    specimens: [
      { dashboard: service, widget: "service-requests-by-class" },
      { dashboard: postgres, widget: "pg-tx-tuples" },
      { dashboard: grid, widget: "grid-mix" },
    ],
  },
  "small-multiples": {
    group: "time",
    goodFor: "The same signal for many things, side by side on one scale, when overlaid lines would tangle.",
    needs: "Metric series, one small chart for each. They share the time and value axes.",
    specimens: [
      { dashboard: edge, widget: "edge-region-latency" },
      { dashboard: postgres, widget: "pg-autovacuum-multiples" },
      { dashboard: inference, widget: "inference-ttft-by-model" },
    ],
  },
  "directional-traffic": {
    group: "time",
    goodFor: "Two opposite flows on one chart: inbound above zero and outbound below.",
    needs: "Nonnegative metric series with a direction label. The series whose label has the outbound value is drawn below zero.",
    specimens: [
      { dashboard: edge, widget: "edge-traffic" },
      { dashboard: postgres, widget: "pg-wal-directional" },
      { dashboard: grid, widget: "grid-battery" },
    ],
  },
  "records-line": {
    group: "time",
    goodFor: "A line chart from query rows, not from metric samples: dated records from a database or an application API.",
    needs: "Records with an x column (a number, a time or a category) and one to eight numeric columns.",
    specimens: [{ dashboard: market, widget: "market-sector-trend" }],
  },
  streamgraph: {
    group: "time",
    goodFor: "How relative workload mix ebbs and flows over time around a centered axis, making surges and handoffs between categories stand out immediately.",
    needs: "Nonnegative metric series over time; each series becomes one smooth organic ribbon.",
    specimens: [{ dashboard: postgresSessions, widget: "pgsess-wait-stream" }],
  },
  stat: {
    group: "value",
    goodFor: "One number a reader should see first. A sparkline shows where it has been, a comparison shows the change from an earlier window, and thresholds name its state.",
    needs: "One metric series. The value shown is its latest sample.",
    specimens: [{ dashboard: service, widget: "service-request-rate" }, { dashboard: service, widget: "service-error-ratio" }, { dashboard: edge, widget: "edge-inbound" }],
  },
  "threshold-gauge": {
    group: "value",
    goodFor: "A bounded reading against its limits, such as use against capacity, for one thing or a short list.",
    needs: "Metric series with a known minimum and maximum, and thresholds for the warning and critical bands.",
    specimens: [
      { dashboard: edge, widget: "edge-pop-load" },
      { dashboard: postgres, widget: "pg-pool-gauges" },
      { dashboard: workload, widget: "workload-memory-limit-share" },
    ],
  },
  "slo-summary": {
    group: "value",
    goodFor: "Whether a service meets its objective: availability over the period, the error budget left and the burn rate over each alert window.",
    needs: "A total selector and a bad or good selector. The widget writes its own query from them, so it needs no query text.",
    specimens: [
      { dashboard: service, widget: "service-objective" },
      { dashboard: reliability, widget: "reliability-objectives" },
      { dashboard: productDelivery, widget: "prod-api-slo" },
    ],
  },
  bar: {
    group: "compare",
    goodFor: "Ranking a handful of things by their latest value.",
    needs: "Metric series, one bar for each, read at the latest sample.",
    specimens: [{ dashboard: service, widget: "service-endpoints" }, { dashboard: inference, widget: "inference-regions" }, { dashboard: cluster, widget: "cluster-namespace-memory" }],
  },
  pie: {
    group: "compare",
    goodFor: "The share each of a few parts has of a total. Past five or six slices a bar chart reads better.",
    needs: "Metric series whose latest values add up to a whole.",
    specimens: [{ dashboard: service, widget: "service-regions" }, { dashboard: inference, widget: "inference-models" }, { dashboard: postgresReplication, widget: "pgrepl-wal-composition" }],
  },
  "records-bar": {
    group: "compare",
    goodFor: "Bars from query rows: counts by week, by team or by any category the query returns.",
    needs: "Records with an x column and one to eight numeric columns. A group column makes one set of bars for each value.",
    specimens: [
      { dashboard: reliability, widget: "reliability-releases" },
      { dashboard: productDelivery, widget: "prod-dora-cadence" },
      { dashboard: frontendRum, widget: "fe-browser-errors" },
    ],
  },
  "record-treemap": {
    group: "compare",
    goodFor: "Many parts of a whole at once, nested in groups, when their sizes differ widely.",
    needs: "Records with a label, a positive numeric value and optionally a group.",
    specimens: [
      { dashboard: postgres, widget: "pg-table-bloat-treemap" },
      { dashboard: frontendRum, widget: "fe-bundle-treemap" },
      { dashboard: market, widget: "market-holdings" },
    ],
  },
  "record-matrix": {
    group: "compare",
    goodFor: "A value for every pair of two categories, such as a correlation or a region by service table.",
    needs: "Records with two category columns and a numeric value.",
    specimens: [
      { dashboard: productDelivery, widget: "prod-dep-matrix" },
      { dashboard: market, widget: "market-correlation" },
      { dashboard: postgres, widget: "pg-lock-matrix" },
    ],
  },
  "scatter-quadrant": {
    group: "compare",
    goodFor: "Finding high-impact outliers across two dimensions at once—like call frequency vs. latency or seq scans vs. bloat—sized by a third metric and split into action quadrants.",
    needs: "Records with a label column, numeric x and y columns, and optional bubble size and status columns.",
    specimens: [
      { dashboard: postgresQueries, widget: "pgq-impact-scatter" },
      { dashboard: postgres, widget: "pg-table-risk-scatter" },
    ],
  },
  "distribution-heatmap": {
    group: "distribution",
    goodFor: "The whole shape of a latency or size distribution over time, not only one percentile. A slow tail and a split into two modes both show.",
    needs: "Cumulative histogram buckets: one metric series for each bucket boundary, with the boundary in a label such as le.",
    specimens: [
      { dashboard: service, widget: "service-latency-distribution" },
      { dashboard: inference, widget: "inference-ttft-distribution" },
      { dashboard: postgres, widget: "pg-query-latency-dist" },
      { dashboard: frontendRum, widget: "fe-lcp-dist" },
    ],
  },
  histogram: {
    group: "distribution",
    goodFor: "Exposing bimodal latency peaks, long SLA breach tails, and shifts against a prior baseline with automatic p50, p95, and p99 markers.",
    needs: "Records with a bucket label column and a numeric count column, plus optional lower/upper bounds and prior-period baseline counts.",
    specimens: [
      { dashboard: postgresQueries, widget: "pgq-duration-histogram" },
      { dashboard: postgresReplication, widget: "pgrepl-ckpt-histogram" },
    ],
  },
  "box-plot": {
    group: "distribution",
    goodFor: "Comparing spread, skew, median, interquartile range, and extreme outlier spikes side by side across tables, endpoints, or standbys.",
    needs: "Records with category, min, q1, median, q3, and max numeric columns, plus optional mean and outlier values.",
    specimens: [
      { dashboard: postgres, widget: "pg-latency-boxplot" },
      { dashboard: postgresDisk, widget: "pgdisk-table-boxplot" },
    ],
  },
  heatmap: {
    group: "status",
    goodFor: "The current state of a set of things as coloured cells with their values.",
    needs: "Metric series, one cell for each, read at the latest sample. Thresholds set the colours.",
    specimens: [{ dashboard: edge, widget: "edge-pop-health" }, { dashboard: market, widget: "market-contribution" }, { dashboard: cluster, widget: "cluster-deployment-availability" }],
  },
  "status-grid": {
    group: "status",
    goodFor: "The current state of hundreds of monitors in a small space. One failing cell stands out.",
    needs: "Metric series, one small cell for each, read at the latest sample.",
    specimens: [{ dashboard: reliability, widget: "reliability-monitors" }, { dashboard: inference, widget: "inference-gpus" }],
  },
  "status-history": {
    group: "status",
    goodFor: "When each of a few things was healthy and when it was not, on one time axis.",
    needs: "Metric series whose values map to states through thresholds, such as 1 for up and 0 for down.",
    specimens: [{ dashboard: reliability, widget: "reliability-state" }, { dashboard: inference, widget: "inference-racks" }, { dashboard: service, widget: "service-dependencies" }],
  },
  "uptime-calendar": {
    group: "status",
    goodFor: "One monitor's days at a glance: which days were clean and which had downtime.",
    needs: "One metric series of up and down samples over weeks. Each day shows the states recorded in it.",
    specimens: [{ dashboard: reliability, widget: "reliability-calendar" }],
  },
  "uptime-timeline": {
    group: "status",
    goodFor: "The same daily record for several monitors, one row each, to see whether they failed together.",
    needs: "Metric series of up and down samples over weeks, one row for each series.",
    specimens: [{ dashboard: reliability, widget: "reliability-timeline" }],
  },
  "incident-calendar": {
    group: "status",
    goodFor: "How often something happened and how bad each day was: incidents, failed jobs or pages by day.",
    needs: "Records with a date column. A numeric column can be summed for each day.",
    specimens: [
      { dashboard: reliability, widget: "reliability-incident-days" },
      { dashboard: frontendRum, widget: "fe-release-calendar" },
    ],
  },
  table: {
    group: "records",
    goodFor: "Exact values for many series: the latest reading with its minimum and maximum over the range.",
    needs: "Metric series, one row for each.",
    specimens: [{ dashboard: service, widget: "service-endpoint-latency" }, { dashboard: cluster, widget: "cluster-pod-restarts" }],
  },
  "record-table": {
    group: "records",
    goodFor: "Rows a reader will scan, filter and page through: slow queries, web routes, incidents, components.",
    needs: "Records. Choose the columns to show and their order.",
    specimens: [
      { dashboard: postgres, widget: "pg-slow-queries" },
      { dashboard: frontendRum, widget: "fe-route-table" },
      { dashboard: productDelivery, widget: "prod-component-table" },
      { dashboard: edge, widget: "edge-risk" },
    ],
  },
  "record-list": {
    group: "records",
    goodFor: "A few records as cards, each with a title and a line of detail, where a table would be too dense.",
    needs: "Records with a title column and optionally a body column.",
    specimens: [
      { dashboard: postgres, widget: "pg-dba-advisories" },
      { dashboard: productDelivery, widget: "prod-rollout-cards" },
      { dashboard: "example-uptime-overview", widget: "needs-attention" },
    ],
  },
  traces: {
    group: "records",
    goodFor: "Recent requests with their duration, status and provider icons, as a way into one waterfall trace.",
    needs: "A trace query to a tracing provider.",
    specimens: [
      { dashboard: postgres, widget: "pg-query-traces" },
      { dashboard: frontendRum, widget: "fe-rum-traces" },
      { dashboard: service, widget: "service-traces" },
    ],
  },
  "geo-heatmap": {
    group: "place",
    goodFor: "Where activity is concentrated: located records binned into hexagons on a map.",
    needs: "Records with latitude and longitude columns, and optionally a numeric value to sum or average.",
    specimens: [{ dashboard: edge, widget: "edge-origins" }],
  },
  "connection-map": {
    group: "place",
    goodFor: "Where things are: named places sized by a value and coloured by a state, or thousands of connections as compact dots.",
    needs: "Records with latitude, longitude and a label, and optionally a numeric value and a status.",
    specimens: [
      { dashboard: edge, widget: "edge-geography" },
      { dashboard: frontendRum, widget: "fe-geo-ux" },
    ],
  },
  "pipeline-topology": {
    group: "place",
    goodFor: "What calls what, or which stage feeds which, with the volume on each connection.",
    needs: "Records with a source and a target column, and optionally a numeric value and a status for each connection.",
    specimens: [
      { dashboard: postgres, widget: "pg-replication-topology" },
      { dashboard: productDelivery, widget: "prod-component-flow" },
      { dashboard: edge, widget: "edge-request-path" },
    ],
  },
  "lock-tree": {
    group: "place",
    goodFor: "Tracing root blockers and cascading wait chains in a horizontal hierarchy tree so on-call engineers immediately spot which upstream session or task is stalling downstream work.",
    needs: "Records with id, parent, and label columns, plus optional lock mode, wait duration, table, and status columns.",
    specimens: [{ dashboard: postgresSessions, widget: "pgsess-lock-tree" }],
  },
  "kubernetes-placement": {
    group: "kubernetes",
    goodFor: "Which pods sit on which node, namespace or deployment, sized by CPU or memory requests against allocatable capacity.",
    needs: "Node capacity and pod request series, told apart by a signal label.",
    specimens: [{ dashboard: cluster, widget: "cluster-placement" }],
  },
  "kubernetes-resource-bars": {
    group: "kubernetes",
    goodFor: "Use against requests and limits for each service, tier, team, pod or node, for CPU and memory together.",
    needs: "Use, request and limit series for each group, told apart by a signal label.",
    specimens: [
      { dashboard: cluster, widget: "cluster-fleet-comparison" },
      { dashboard: namespace, widget: "namespace-pod-resources" },
      { dashboard: cluster, widget: "cluster-node-resources" },
    ],
  },
  "kubernetes-throttle-matrix": {
    group: "kubernetes",
    goodFor: "Which containers are held back by their CPU limit, and when.",
    needs: "Throttled and total CPU period series for each pod or container.",
    specimens: [{ dashboard: namespace, widget: "namespace-cpu-throttling" }],
  },
  "kubernetes-resource-trend": {
    group: "kubernetes",
    goodFor: "One group's use over time against its request and limit lines.",
    needs: "Use, request and limit series for one group, told apart by a signal label.",
    specimens: [{ dashboard: namespace, widget: "namespace-resource-trend" }],
  },
}

/** The key of a chart type in CHART_TYPE_NOTES and in a chart browser link. */
export function chartTypeKey(definition: { readonly id: string }): string {
  return definition.id
}

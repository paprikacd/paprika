/**
 * What the chart browser says about each chart type, and the example widgets it draws for it. A specimen names a
 * widget of a sample dashboard in the example library, so every preview is a real widget that can be opened and edited.
 * chart-types.test.ts checks that every listed chart type has an entry and that every specimen exists.
 */

export const CHART_GROUPS = [
  { id: "time", label: "Over time" },
  { id: "value", label: "Single values" },
  { id: "compare", label: "Comparison" },
  { id: "distribution", label: "Distribution" },
  { id: "status", label: "Status and history" },
  { id: "records", label: "Tables and records" },
  { id: "place", label: "Maps and flows" },
  { id: "kubernetes", label: "Kubernetes" },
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
  /** The preview needs more height than most, in pixels. */
  readonly height?: number
  /** The preview needs the width of two cards where the page has room for them. */
  readonly wide?: boolean
}

const service = "example-paprika-storefront-service"
const reliability = "example-paprika-storefront-reliability"
const edge = "example-paprika-storefront-edge"
const cluster = "example-paprika-kubernetes-cluster"
const namespace = "example-paprika-kubernetes-namespace"
const workload = "example-paprika-kubernetes-workload"

/** Keyed by the widget type, or by the plugin id for a plugin. */
export const CHART_TYPE_NOTES: Readonly<Record<string, ChartTypeNote>> = {
  timeseries: {
    group: "time",
    goodFor: "How a signal moved, and when it changed. Add a reference line for an objective, a baseline band to compare with yesterday, and event markers for incidents or releases.",
    needs: "Metric series with samples over the range. One line for each series.",
    specimens: [{ dashboard: service, widget: "service-latency-quantiles" }, { dashboard: "example-shorted-operations", widget: "p1-t0" }, { dashboard: namespace, widget: "namespace-memory-by-pod" }],
    height: 320,
  },
  "stacked-timeseries": {
    group: "time",
    goodFor: "Parts of a whole over time, when the total matters as much as each part. Areas for continuous signals, bars for counts in each interval.",
    needs: "Metric series that add up to a meaningful total, such as requests by status class.",
    specimens: [{ dashboard: service, widget: "service-requests-by-class" }, { dashboard: edge, widget: "edge-cache" }],
    height: 360,
  },
  "small-multiples": {
    group: "time",
    goodFor: "The same signal for many things, side by side on one scale, when overlaid lines would tangle.",
    needs: "Metric series, one small chart for each. They share the time and value axes.",
    specimens: [{ dashboard: edge, widget: "edge-region-latency" }, { dashboard: workload, widget: "workload-cpu-by-pod" }],
    height: 260,
    wide: true,
  },
  "directional-traffic": {
    group: "time",
    goodFor: "Two opposite flows on one chart: inbound above zero and outbound below.",
    needs: "Nonnegative metric series with a direction label. The series whose label has the outbound value is drawn below zero.",
    specimens: [{ dashboard: edge, widget: "edge-traffic" }],
  },
  "records-line": {
    group: "time",
    goodFor: "A line chart from query rows, not from metric samples: dated records from a database or an application API.",
    needs: "Records with an x column (a number, a time or a category) and one to eight numeric columns.",
    specimens: [{ dashboard: "example-shorted-housing-feature", widget: "bank-short-basket" }],
  },
  stat: {
    group: "value",
    goodFor: "One number a reader should see first. A sparkline shows where it has been, a comparison shows the change from an earlier window, and thresholds name its state.",
    needs: "One metric series. The value shown is its latest sample.",
    specimens: [{ dashboard: service, widget: "service-request-rate" }, { dashboard: service, widget: "service-error-ratio" }, { dashboard: edge, widget: "edge-cache-hit" }],
    height: 150,
  },
  "threshold-gauge": {
    group: "value",
    goodFor: "A bounded reading against its limits, such as use against capacity, for one thing or a short list.",
    needs: "Metric series with a known minimum and maximum, and thresholds for the warning and critical bands.",
    specimens: [{ dashboard: edge, widget: "edge-pop-load" }, { dashboard: workload, widget: "workload-memory-limit-share" }],
    height: 220,
  },
  "slo-summary": {
    group: "value",
    goodFor: "Whether a service meets its objective: availability over the period, the error budget left and the burn rate over each alert window.",
    needs: "A total selector and a bad or good selector. The widget writes its own query from them, so it needs no query text.",
    specimens: [{ dashboard: service, widget: "service-objective" }, { dashboard: reliability, widget: "reliability-objectives" }],
    height: 300,
  },
  bar: {
    group: "compare",
    goodFor: "Ranking a handful of things by their latest value.",
    needs: "Metric series, one bar for each, read at the latest sample.",
    specimens: [{ dashboard: service, widget: "service-endpoints" }, { dashboard: cluster, widget: "cluster-namespace-memory" }],
  },
  pie: {
    group: "compare",
    goodFor: "The share each of a few parts has of a total. Past five or six slices a bar chart reads better.",
    needs: "Metric series whose latest values add up to a whole.",
    specimens: [{ dashboard: service, widget: "service-regions" }, { dashboard: "example-shorted-operations", widget: "p10-t0" }],
  },
  "records-bar": {
    group: "compare",
    goodFor: "Bars from query rows: counts by week, by team or by any category the query returns.",
    needs: "Records with an x column and one to eight numeric columns. A group column makes one set of bars for each value.",
    specimens: [{ dashboard: reliability, widget: "reliability-releases" }],
  },
  "record-treemap": {
    group: "compare",
    goodFor: "Many parts of a whole at once, nested in groups, when their sizes differ widely.",
    needs: "Records with a label, a positive numeric value and optionally a group.",
    specimens: [{ dashboard: edge, widget: "edge-transfer" }, { dashboard: "example-shorted-my-dashboard", widget: "industry" }],
  },
  "record-matrix": {
    group: "compare",
    goodFor: "A value for every pair of two categories, such as a correlation or a region by service table.",
    needs: "Records with two category columns and a numeric value.",
    specimens: [{ dashboard: "example-shorted-widget-catalog", widget: "correlation-matrix" }],
  },
  "distribution-heatmap": {
    group: "distribution",
    goodFor: "The whole shape of a latency or size distribution over time, not only one percentile. A slow tail and a split into two modes both show.",
    needs: "Cumulative histogram buckets: one metric series for each bucket boundary, with the boundary in a label such as le.",
    specimens: [{ dashboard: service, widget: "service-latency-distribution" }],
    height: 340,
  },
  heatmap: {
    group: "status",
    goodFor: "The current state of a set of things as coloured cells with their values.",
    needs: "Metric series, one cell for each, read at the latest sample. Thresholds set the colours.",
    specimens: [{ dashboard: edge, widget: "edge-pop-health" }, { dashboard: cluster, widget: "cluster-deployment-availability" }],
    height: 360,
  },
  "status-grid": {
    group: "status",
    goodFor: "The current state of hundreds of monitors in a small space. One failing cell stands out.",
    needs: "Metric series, one small cell for each, read at the latest sample.",
    specimens: [{ dashboard: reliability, widget: "reliability-monitors" }],
    height: 200,
    wide: true,
  },
  "status-history": {
    group: "status",
    goodFor: "When each of a few things was healthy and when it was not, on one time axis.",
    needs: "Metric series whose values map to states through thresholds, such as 1 for up and 0 for down.",
    specimens: [{ dashboard: service, widget: "service-dependencies" }, { dashboard: namespace, widget: "namespace-pod-readiness" }],
  },
  "uptime-calendar": {
    group: "status",
    goodFor: "One monitor's days at a glance: which days were clean and which had downtime.",
    needs: "One metric series of up and down samples over weeks. Each day shows the states recorded in it.",
    specimens: [{ dashboard: reliability, widget: "reliability-calendar" }],
    height: 340,
  },
  "uptime-timeline": {
    group: "status",
    goodFor: "The same daily record for several monitors, one row each, to see whether they failed together.",
    needs: "Metric series of up and down samples over weeks, one row for each series.",
    specimens: [{ dashboard: reliability, widget: "reliability-timeline" }],
    height: 500,
    wide: true,
  },
  "incident-calendar": {
    group: "status",
    goodFor: "How often something happened and how bad each day was: incidents, failed jobs or pages by day.",
    needs: "Records with a date column. A numeric column can be summed for each day.",
    specimens: [{ dashboard: reliability, widget: "reliability-incident-days" }],
    height: 380,
    wide: true,
  },
  table: {
    group: "records",
    goodFor: "Exact values for many series: the latest reading with its minimum and maximum over the range.",
    needs: "Metric series, one row for each.",
    specimens: [{ dashboard: service, widget: "service-endpoint-latency" }, { dashboard: cluster, widget: "cluster-pod-restarts" }],
  },
  "record-table": {
    group: "records",
    goodFor: "Rows a reader will scan, filter and page through: incidents, orders, deployments.",
    needs: "Records. Choose the columns to show and their order.",
    specimens: [{ dashboard: reliability, widget: "reliability-incidents" }, { dashboard: "example-shorted-my-dashboard", widget: "top-shorts" }],
    height: 460,
  },
  "record-list": {
    group: "records",
    goodFor: "A few records as cards, each with a title and a line of detail, where a table would be too dense.",
    needs: "Records with a title column and optionally a body column.",
    specimens: [{ dashboard: "example-uptime-overview", widget: "needs-attention" }],
  },
  traces: {
    group: "records",
    goodFor: "Recent requests with their duration and status, as a way into one trace.",
    needs: "A trace query to a tracing provider.",
    specimens: [{ dashboard: service, widget: "service-traces" }],
    height: 380,
  },
  "geo-heatmap": {
    group: "place",
    goodFor: "Where activity is concentrated: located records binned into hexagons on a map.",
    needs: "Records with latitude and longitude columns, and optionally a numeric value to sum or average.",
    specimens: [{ dashboard: edge, widget: "edge-origins" }],
    height: 360,
  },
  "connection-map": {
    group: "place",
    goodFor: "A set of named places and their state: edge locations, regions or offices, sized by a value.",
    needs: "Records with latitude, longitude and a label, and optionally a numeric value and a status.",
    specimens: [{ dashboard: edge, widget: "edge-locations" }],
    height: 340,
  },
  "pipeline-topology": {
    group: "place",
    goodFor: "What calls what, or which stage feeds which, with the volume on each connection.",
    needs: "Records with a source and a target column, and optionally a numeric value and a status for each connection.",
    specimens: [{ dashboard: edge, widget: "edge-request-path" }],
    height: 520,
    wide: true,
  },
  "kubernetes-placement": {
    group: "kubernetes",
    goodFor: "Which pods sit on which node, and how much of each node's capacity their requests take.",
    needs: "Node capacity and pod request series, told apart by a signal label.",
    specimens: [{ dashboard: cluster, widget: "cluster-placement" }],
    height: 440,
    wide: true,
  },
  "kubernetes-resource-bars": {
    group: "kubernetes",
    goodFor: "Use against requests and limits for each pod, node or namespace, for CPU and memory together.",
    needs: "Use, request and limit series for each group, told apart by a signal label.",
    specimens: [{ dashboard: cluster, widget: "cluster-node-resources" }, { dashboard: workload, widget: "workload-pod-resources" }],
    height: 240,
  },
  "kubernetes-throttle-matrix": {
    group: "kubernetes",
    goodFor: "Which containers are held back by their CPU limit, and when.",
    needs: "Throttled and total CPU period series for each pod or container.",
    specimens: [{ dashboard: namespace, widget: "namespace-cpu-throttling" }],
    height: 360,
  },
  "kubernetes-resource-trend": {
    group: "kubernetes",
    goodFor: "One group's use over time against its request and limit lines.",
    needs: "Use, request and limit series for one group, told apart by a signal label.",
    specimens: [{ dashboard: namespace, widget: "namespace-resource-trend" }],
    height: 360,
  },
}

/** The key of a chart type in CHART_TYPE_NOTES and in a chart browser link. */
export function chartTypeKey(definition: { readonly id: string }): string {
  return definition.id
}

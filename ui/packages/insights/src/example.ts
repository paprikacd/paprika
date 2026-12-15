import type { Dashboard, Provider, QueryRequest, QueryResult } from "./schema"
import type { InsightsClient } from "./client"

export const exampleProviders: Provider[] = [
  {
    id: "example-prometheus",
    name: "Prometheus · example",
    type: "prometheus",
    capabilities: ["metrics"],
  },
  {
    id: "example-tempo",
    name: "Tempo · example",
    type: "tempo",
    capabilities: ["traces"],
  },
]
export const exampleDashboard: Dashboard = {
  schemaVersion: 1,
  id: "service-overview",
  title: "Service overview",
  description: "Live throughput, latency, availability, and traces across core services.",
  folder: "Examples/Services",
  covers: {
    applications: [
      { namespace: "paprika-prod" },
      { namespace: "security-core", name: "auth-service" },
    ],
    variables: { service: "name" },
    summaryWidget: "traffic",
  },
  timeRange: "1h",
  refreshInterval: 0,
  variables: [
    {
      name: "service",
      label: "Service",
      defaultValue: "checkout",
      options: [
        "api-gateway",
        "checkout",
        "payments",
        "orders-worker",
        "inventory-sync",
        "auth-service",
      ],
    },
    {
      name: "region",
      label: "Region",
      defaultValue: "us-east",
      options: ["us-east", "eu-west", "ap-south"],
    },
  ],
  widgets: [
    {
      id: "requests",
      title: "Request rate",
      type: "stat",
      providerId: "example-prometheus",
      query: "sum(rate(http_requests_total{service={{service}}}[5m]))",
      unit: "req/s",
      color: "#2867b9",
      options: {
        showSparkline: true,
        sparklinePlacement: "background",
        decimals: 0,
        statTone: "subtle-fill",
        statIcon: "activity",
        compare: { window: "previous", good: "up" },
      },
      drilldowns: [
        {
          id: "to-storefront-service",
          title: "Storefront service",
          dashboardId: "example-paprika-storefront-service",
          bindings: [{ variable: "service", source: "label", value: "service" }],
        },
        {
          id: "to-platform-command",
          title: "Platform Command Ops",
          dashboardId: "example-paprika-platform-command",
        },
      ],
      layout: { x: 0, y: 0, w: 3, h: 2 },
    },
    {
      id: "availability",
      title: "Success rate",
      type: "stat",
      providerId: "example-prometheus",
      query:
        '100 - (sum(rate(http_requests_total{status=~"5..",service={{service}}}[5m])) / sum(rate(http_requests_total{service={{service}}}[5m])) * 100)',
      unit: "%",
      color: "#1b7f4c",
      options: {
        showSparkline: true,
        sparklinePlacement: "background",
        decimals: 2,
        statTone: "accent",
        statIcon: "shield",
        compare: { window: "previous", good: "up" },
      },
      drilldowns: [
        {
          id: "to-reliability-slo",
          title: "Reliability & SLOs",
          dashboardId: "example-paprika-storefront-reliability",
        },
      ],
      layout: { x: 3, y: 0, w: 3, h: 2 },
    },
    {
      id: "latency",
      title: "P95 latency",
      type: "stat",
      providerId: "example-prometheus",
      query:
        "histogram_quantile(0.95, sum by (le) (rate(http_request_duration_seconds_bucket{service={{service}}}[5m]))) * 1000",
      unit: "ms",
      color: "#087f8c",
      options: {
        showSparkline: true,
        sparklinePlacement: "background",
        decimals: 1,
        statTone: "subtle-fill",
        statIcon: "target",
        compare: { window: "previous", good: "down" },
      },
      drilldowns: [
        {
          id: "to-latency-reliability",
          title: "Reliability & SLOs",
          dashboardId: "example-paprika-storefront-reliability",
        },
        {
          id: "to-signal-lab",
          title: "Signal Patterns & Zoom Lab",
          dashboardId: "example-paprika-signal-lab",
        },
      ],
      layout: { x: 6, y: 0, w: 3, h: 2 },
    },
    {
      id: "errors",
      title: "Error ratio",
      type: "stat",
      providerId: "example-prometheus",
      query:
        'sum(rate(http_requests_total{status=~"5..",service={{service}}}[5m])) / sum(rate(http_requests_total{service={{service}}}[5m])) * 100',
      unit: "%",
      color: "#b65332",
      options: {
        showSparkline: true,
        sparklinePlacement: "background",
        decimals: 2,
        statTone: "subtle-fill",
        statIcon: "network",
        compare: { window: "previous", good: "down" },
        thresholds: [
          { value: 0, status: "ok", label: "Nominal" },
          { value: 0.5, status: "warning", label: "Elevated" },
          { value: 1.5, status: "critical", label: "Degraded" },
        ],
      },
      drilldowns: [
        {
          id: "to-atlas-command",
          title: "Global & Regional Atlas",
          dashboardId: "example-paprika-atlas-command",
        },
        {
          id: "to-edge-ingress",
          title: "Edge ingress",
          dashboardId: "example-paprika-storefront-edge",
        },
      ],
      layout: { x: 9, y: 0, w: 3, h: 2 },
    },
    {
      id: "traffic",
      title: "Traffic over time",
      description: "Requests per second by service · click any point to filter or drill down",
      type: "timeseries",
      providerId: "example-prometheus",
      query: "sum by (service) (rate(http_requests_total[5m]))",
      unit: "req/s",
      options: {
        display: "area",
        curve: "monotone",
        fillOpacity: 0.2,
        gridStyle: "dashed",
        legendStats: true,
        palette: "paprika",
        referenceLines: [
          { value: 1100, label: "Capacity warn", color: "#c98219" },
          { value: 1380, label: "Peak limit", color: "#c43d2d" },
        ],
      },
      selectionBindings: [{ variable: "service", source: "label", value: "service" }],
      drilldowns: [
        {
          id: "traffic-to-app",
          title: "Open Paprika application",
          application: {
            namespace: { source: "constant", value: "paprika-prod" },
            name: { source: "label", value: "service" },
          },
        },
        {
          id: "traffic-to-service",
          title: "Inspect service",
          dashboardId: "example-paprika-storefront-service",
          bindings: [{ variable: "service", source: "label", value: "service" }],
        },
        {
          id: "traffic-to-reliability",
          title: "Reliability & SLOs",
          dashboardId: "example-paprika-storefront-reliability",
        },
      ],
      layout: { x: 0, y: 2, w: 8, h: 4 },
    },
    {
      id: "services",
      title: "Requests by service",
      type: "bar",
      providerId: "example-prometheus",
      query: "sum by (service) (rate(http_requests_total[5m]))",
      unit: "req/s",
      options: {
        barRadius: 4,
        barGap: 0.22,
        gridStyle: "dashed",
        palette: "paprika",
      },
      selectionBindings: [{ variable: "service", source: "label", value: "service" }],
      drilldowns: [
        {
          id: "services-to-detail",
          title: "Inspect service",
          dashboardId: "example-paprika-storefront-service",
          bindings: [{ variable: "service", source: "label", value: "service" }],
        },
        {
          id: "services-to-cluster",
          title: "Cluster capacity",
          dashboardId: "example-paprika-kubernetes-cluster",
        },
      ],
      layout: { x: 8, y: 2, w: 4, h: 4 },
    },
    {
      id: "latency-table",
      title: "Service latency (P95)",
      description: "Inline threshold gauges · click a row to filter or drill down",
      type: "table",
      providerId: "example-prometheus",
      query: "histogram_quantile(0.95, sum by (service, le) (rate(http_request_duration_seconds_bucket[5m]))) * 1000",
      unit: "ms",
      options: {
        decimals: 1,
        tableDisplay: "lcd-gauge",
        cellSize: "comfortable",
        yAxisLabel: "Service",
        xAxisLabel: "P95 Latency",
        thresholds: [
          { value: 0, status: "ok", color: "#238651", label: "Fast" },
          { value: 45, status: "warning", color: "#c98219", label: "Elevated" },
          { value: 75, status: "critical", color: "#c43d2d", label: "Slow" },
        ],
      },
      selectionBindings: [{ variable: "service", source: "label", value: "service" }],
      drilldowns: [
        {
          id: "latency-to-service",
          title: "Inspect service",
          dashboardId: "example-paprika-storefront-service",
          bindings: [{ variable: "service", source: "label", value: "service" }],
        },
        {
          id: "latency-to-reliability",
          title: "Reliability & SLOs",
          dashboardId: "example-paprika-storefront-reliability",
        },
      ],
      layout: { x: 0, y: 6, w: 6, h: 4 },
    },
    {
      id: "health",
      title: "Service health",
      description: "Latest availability by service · hover or click a tile to drill down",
      type: "heatmap",
      providerId: "example-prometheus",
      query: "up",
      unit: "",
      options: {
        cellSize: "comfortable",
        thresholds: [
          { value: 0, status: "critical", color: "#e11d48", label: "Unavailable" },
          { value: 1, status: "ok", color: "#059669", label: "Healthy" },
        ],
        showLegend: true,
        decimals: 0,
      },
      selectionBindings: [{ variable: "service", source: "label", value: "service" }],
      drilldowns: [
        {
          id: "health-to-service",
          title: "Inspect service",
          dashboardId: "example-paprika-storefront-service",
          bindings: [{ variable: "service", source: "label", value: "service" }],
        },
        {
          id: "health-to-cluster",
          title: "Cluster capacity",
          dashboardId: "example-paprika-kubernetes-cluster",
        },
      ],
      layout: { x: 6, y: 6, w: 6, h: 4 },
    },
    {
      id: "traces",
      title: "Recent traces",
      description: "Slow and errored requests · full waterfall view with span breakdown",
      type: "traces",
      providerId: "example-tempo",
      query: "{ duration > 100ms }",
      unit: "ms",
      options: {
        traceView: "waterfall",
        traceColorMode: "service",
      },
      selectionBindings: [{ variable: "service", source: "label", value: "service" }],
      drilldowns: [
        {
          id: "traces-to-service",
          title: "Inspect service",
          dashboardId: "example-paprika-storefront-service",
          bindings: [{ variable: "service", source: "label", value: "service" }],
        },
        {
          id: "traces-to-atlas",
          title: "Global & Regional Atlas",
          dashboardId: "example-paprika-atlas-command",
        },
        {
          id: "traces-to-finops",
          title: "FinOps & K8s Mesh",
          dashboardId: "example-paprika-finops-mesh",
        },
      ],
      layout: { x: 0, y: 10, w: 12, h: 4 },
    },
  ],
}

const exampleServices = [
  "api-gateway",
  "checkout",
  "payments",
  "worker-east",
  "worker-west",
  "auth-service",
]
const exampleRequestRates = [1240, 940, 640, 390, 260, 180]
const exampleLatencies = [34.2, 48.6, 86.4, 29.1, 61.8, 22.5]

/** A small sample-data selector reader, not a general PromQL evaluator. */
function exampleServiceFilters(query: string): string[] {
  // Keep quoted values atomic so escaped quotes, braces and template-looking
  // label data cannot become another matcher. Saved queries use JSON literals.
  const tokens = query.match(/"(?:\\.|[^"\\])*"|'(?:\\.|[^'\\])*'|`[^`]*`|#[^\n]*|[A-Za-z_][A-Za-z0-9_]*|=~|!~|!=|\S/g) ?? []
  const filters: string[] = []
  let inSelector = false
  for (let index = 0; index < tokens.length; index++) {
    const token = tokens[index]
    if (token === "{") inSelector = true
    else if (token === "}") inSelector = false
    else if (inSelector && token === "service") {
      if (tokens[index + 1] !== "=" || !tokens[index + 2]?.startsWith('"'))
        throw new Error('Example service filters support exact matches: service="api-gateway".')
      try {
        filters.push(JSON.parse(tokens[index + 2]) as string)
      } catch {
        throw new Error("The example service filter needs a valid quoted value.")
      }
      index += 2
    }
  }
  return filters
}

// Deliberately isolated example adapter. Never used as a fallback for a failed live query.
export async function exampleQuery(
  request: QueryRequest,
  signal: AbortSignal,
): Promise<QueryResult> {
  if (signal.aborted) throw new DOMException("Aborted", "AbortError")
  const serviceFilters = request.kind === "metrics" ? exampleServiceFilters(request.query) : []
  const selectedServices = exampleServices.filter((name) => serviceFilters.every((value) => value === name))
  if (request.kind === "metrics" && /^\s*up\s*(?:\{[\s\S]*\})?\s*$/.test(request.query))
    return {
      series: selectedServices.map((name) => ({
        name,
        labels: { service: name, job: "example" },
        points: Array.from({ length: 121 }, (_, i) => ({
          timestamp: (request.start + ((request.end - request.start) * i) / 120) * 1000,
          value: (name === "payments" && i >= 30 && i < 42) || (name === "worker-west" && i >= 81) ? 0 : 1,
        })),
      })),
    }
  if (request.kind === "traces")
    return {
      traces: [
        {
          traceId: "e5a71bd983fa4a51",
          service: "api-gateway",
          operation: "GET /api/products",
          durationMs: 142,
          startTime: request.end * 1000 - 12000,
          status: "ok",
        },
        {
          traceId: "c87ab23e764b92c1",
          service: "checkout",
          operation: "POST /orders",
          durationMs: 286,
          startTime: request.end * 1000 - 28000,
          status: "ok",
        },
        {
          traceId: "a13dc9ed5a9e7f21",
          service: "payments",
          operation: "POST /charge",
          durationMs: 510,
          startTime: request.end * 1000 - 42000,
          status: "error",
        },
        {
          traceId: "f92a6e20b3194d5a",
          service: "api-gateway",
          operation: "GET /api/cart",
          durationMs: 118,
          startTime: request.end * 1000 - 64000,
          status: "ok",
        },
      ],
    }
  const isAvailability = request.query.trim().startsWith("100 -")
  const isLatency = request.query.includes("histogram_quantile")
  const isErrors = !isAvailability && request.query.includes("5..")
  const names = serviceFilters.length
    ? selectedServices
    : request.query.includes("by (service")
      ? (isLatency ? exampleServices : exampleServices.slice(0, 4))
      : [isAvailability ? "Success rate" : isLatency ? "Latency" : isErrors ? "Errors" : "Requests"]
  return {
    series: names.map((name, seriesIndex) => {
      const index = Math.max(0, serviceFilters.length || request.query.includes("by (service") ? exampleServices.indexOf(name) : seriesIndex)
      return {
        name,
        labels: { service: name },
        points: Array.from({ length: 121 }, (_, i) => {
          const wave =
            1 +
            0.09 * Math.sin(i * 0.14 + index) +
            0.045 * Math.cos(i * 0.7) +
            (i > 72 && i < 88 ? 0.13 : 0)
          const raw = isAvailability
            ? Math.min(99.99, Math.max(97.5, 99.84 - 0.11 * Math.abs(Math.sin(i * 0.12 + index)) - (i > 72 && i < 88 ? 0.18 : 0)))
            : Math.max(
                0,
                (isLatency ? exampleLatencies[index % exampleLatencies.length] : isErrors ? 0.14 : exampleRequestRates[index % exampleRequestRates.length]) * wave,
              )
          return {
            timestamp: (request.start + ((request.end - request.start) * i) / 120) * 1000,
            value: raw,
          }
        }),
      }
    }),
  }
}

export const exampleMetadata: InsightsClient["metadata"] = async (id, options, signal) => {
  if (signal?.aborted) throw new DOMException("Aborted", "AbortError")
  if (!exampleProviders.some((provider) => provider.id === id))
    throw new Error("Example provider not found.")
  if (options.kind === "series") {
    const end = Math.floor(Date.now() / 1000)
    return { values: [], series: {
      sample: true, count: 9, limit: 1000, start: end - 86400, end,
      labels: [
        { name: "job", cardinality: 1, values: ["example"] },
        { name: "service", cardinality: 3, values: ["api-gateway", "checkout", "payments"] },
        { name: "status", cardinality: 3, values: ["200", "404", "500"] },
      ],
    } }
  }
  if (options.kind === "metrics")
    return {
      values: ["up", "http_requests_total", "http_request_duration_seconds_bucket"],
    }
  if (options.kind === "labels") return { values: ["job", "service", "status"] }
  return {
    values:
      (
        {
          service: ["api-gateway", "checkout", "payments"],
          cluster: ["omega", "delta"],
          job: ["example"],
          status: ["200", "404", "500"],
        } as Record<string, string[]>
      )[options.label ?? ""] ?? [],
  }
}

import type { ProviderMetadata, RelatedLogQueryRequest } from "../client"
import type { PrometheusMetricInfo } from "../source-compatibility"
import type {
  Provider,
  QueryRequest,
  QueryResult,
  RecordFrame,
  SavedQuery,
} from "../schema"
import { createRng, hashString, seededWaveNoise } from "./prng"
import type { MockScenarioId } from "./types"

/**
 * Rich, contract-accurate mock providers covering core Paprika Insights data sources
 * (prometheus, postgresql, mysql, elasticsearch, mongodb, clickhouse, loki, tempo,
 * pyroscope, opencost, uptime, mock) plus specialized workloads (EU edge cluster,
 * AI/GPU inference fleet, payments tracing mesh) so dashboards, Explore, compatibility
 * checks, and workbenches can be tested thoroughly without external backends.
 */
export const MOCK_SHARED_PROVIDERS: readonly Provider[] = [
  {
    id: "mock-prometheus-eu",
    name: "Prometheus · EU-West Edge Cluster",
    type: "prometheus",
    capabilities: ["metrics"],
    source: "observability",
    transport: "mcp",
    providerRef: "observability/prometheus-eu-west",
    state: "OK",
    minStepSeconds: 15,
  },
  {
    id: "mock-prometheus-gpu",
    name: "Prometheus · AI / GPU Inference Fleet",
    type: "prometheus",
    capabilities: ["metrics"],
    source: "observability",
    transport: "mcp",
    providerRef: "observability/prometheus-gpu-fleet",
    state: "OK",
    minStepSeconds: 15,
  },
  {
    id: "mock-postgres-analytics",
    name: "PostgreSQL · Analytics Warehouse",
    type: "postgresql",
    capabilities: ["records"],
    source: "observability",
    transport: "mcp",
    providerRef: "observability/postgres-analytics",
    state: "OK",
  },
  {
    id: "mock-mysql-orders",
    name: "MySQL · Orders & Billing Primary",
    type: "mysql",
    capabilities: ["records"],
    source: "observability",
    transport: "mcp",
    providerRef: "observability/mysql-orders-primary",
    state: "OK",
  },
  {
    id: "mock-elasticsearch-search",
    name: "Elasticsearch · Application Logs & Search",
    type: "elasticsearch",
    capabilities: ["records"],
    source: "observability",
    transport: "mcp",
    providerRef: "observability/elasticsearch-prod",
    state: "OK",
  },
  {
    id: "mock-mongodb-catalog",
    name: "MongoDB · Product Catalog & Sessions",
    type: "mongodb",
    capabilities: ["records"],
    source: "observability",
    transport: "mcp",
    providerRef: "observability/mongodb-catalog",
    state: "OK",
  },
  {
    id: "mock-clickhouse-events",
    name: "ClickHouse · Real-Time Event Analytics",
    type: "clickhouse",
    capabilities: ["records"],
    source: "observability",
    transport: "mcp",
    providerRef: "observability/clickhouse-events",
    state: "OK",
  },
  {
    id: "mock-loki-prod",
    name: "Loki · Production Cluster Logs",
    type: "loki",
    capabilities: ["records"],
    source: "observability",
    transport: "mcp",
    providerRef: "observability/loki-prod",
    state: "OK",
  },
  {
    id: "mock-tempo-payments",
    name: "Tempo · Payments & Checkout Mesh",
    type: "tempo",
    capabilities: ["traces"],
    source: "observability",
    transport: "mcp",
    providerRef: "observability/tempo-payments",
    state: "OK",
  },
  {
    id: "mock-pyroscope-profiles",
    name: "Pyroscope · Continuous Profiling",
    type: "pyroscope",
    capabilities: ["records"],
    source: "observability",
    transport: "mcp",
    providerRef: "observability/pyroscope-prod",
    state: "OK",
  },
  {
    id: "mock-opencost-finops",
    name: "OpenCost · Cloud FinOps Allocation",
    type: "opencost",
    capabilities: ["records"],
    source: "observability",
    transport: "mcp",
    providerRef: "observability/opencost-fleet",
    state: "OK",
  },
  {
    id: "mock-uptime-synthetics",
    name: "Uptime · Global Synthetic Probes",
    type: "uptime",
    capabilities: ["records"],
    source: "observability",
    transport: "mcp",
    providerRef: "observability/uptime-global",
    state: "OK",
  },
  {
    id: "mock-synthetic-lab",
    name: "Synthetic · Multi-Signal Product Analytics",
    type: "mock",
    capabilities: ["metrics", "traces", "records"],
    source: "observability",
    transport: "mcp",
    providerRef: "observability/synthetic-lab",
    state: "OK",
    minStepSeconds: 15,
  },
] as const

export const MOCK_DEGRADED_PROVIDER: Provider = {
  id: "mock-prometheus-dr-degraded",
  name: "Prometheus · DR Failover (Degraded)",
  type: "prometheus",
  capabilities: ["metrics"],
  source: "observability",
  transport: "mcp",
  providerRef: "observability/prometheus-dr",
  state: "Error",
  minStepSeconds: 30,
}

const MOCK_PROVIDER_IDS = new Set([
  ...MOCK_SHARED_PROVIDERS.map((p) => p.id),
  MOCK_DEGRADED_PROVIDER.id,
])

export function isExtendedMockProvider(providerId: string): boolean {
  return MOCK_PROVIDER_IDS.has(providerId)
}

/**
 * Ready-to-run saved queries seeded for each extended mock provider so opening
 * Explore on any provider immediately offers runnable, contract-valid queries.
 */
export const MOCK_PROVIDER_SAVED_QUERIES: readonly SavedQuery[] = [
  {
    schemaVersion: 1,
    id: "mock-sq-pg-slow-queries",
    name: "PostgreSQL · Top Slow Statements",
    description: "Highest total execution time statements from pg_stat_statements with cache hit ratios.",
    providerId: "mock-postgres-analytics",
    kind: "records",
    query:
      "SELECT query_id, database, calls, mean_exec_time_ms, p95_exec_time_ms, shared_blks_hit_pct, rows_returned FROM pg_stat_statements ORDER BY p95_exec_time_ms DESC LIMIT 12",
    tags: ["postgresql", "latency", "database"],
    parameters: [],
  },
  {
    schemaVersion: 1,
    id: "mock-sq-pg-revenue-cohorts",
    name: "PostgreSQL · SaaS Revenue & Retention Cohorts",
    description: "Monthly product analytics cohort table tracking MRR, active accounts, NRR, and churn.",
    providerId: "mock-postgres-analytics",
    kind: "records",
    query:
      "SELECT cohort_month, plan_tier, active_accounts, mrr_usd, net_retention_pct, expansion_usd, churn_rate_pct FROM analytics.saas_cohorts ORDER BY cohort_month DESC",
    tags: ["analytics", "revenue", "bi"],
    parameters: [],
  },
  {
    schemaVersion: 1,
    id: "mock-sq-pg-locks",
    name: "PostgreSQL · Active Lock Contention",
    description: "Blocked and blocking database sessions with wait event classification.",
    providerId: "mock-postgres-analytics",
    kind: "records",
    query:
      "SELECT pid, blocked_by_pid, app_name, wait_event_type, wait_event, lock_mode, duration_ms, state FROM pg_stat_activity WHERE state != 'idle' ORDER BY duration_ms DESC",
    tags: ["postgresql", "locks", "sessions"],
    parameters: [],
  },
  {
    schemaVersion: 1,
    id: "mock-sq-pyroscope-cpu",
    name: "Pyroscope · Checkout API CPU Hotspots",
    description: "Exclusive CPU leaf stack paths normalized from Flamebearer v1 for differential profiling.",
    providerId: "mock-pyroscope-profiles",
    kind: "records",
    query: 'process_cpu:cpu:nanoseconds:cpu:nanoseconds{service_name="checkout-api",version="v2.8.1"}',
    tags: ["pyroscope", "cpu", "profiling"],
    parameters: [],
  },
  {
    schemaVersion: 1,
    id: "mock-sq-pyroscope-alloc",
    name: "Pyroscope · Memory Allocation Space",
    description: "Heap allocation hotspots in bytes by symbolized call path.",
    providerId: "mock-pyroscope-profiles",
    kind: "records",
    query: 'memory:alloc_space:bytes:space:bytes{service_name="payments-worker",version="v2.8.1"}',
    tags: ["pyroscope", "memory", "profiling"],
    parameters: [],
  },
  {
    schemaVersion: 1,
    id: "mock-sq-opencost-release",
    name: "OpenCost · 24h Control vs Canary Spend",
    description: "Reconciled 24-hour interval spend by category with explicit unallocated balance.",
    providerId: "mock-opencost-finops",
    kind: "records",
    query: JSON.stringify(
      {
        window: "24h",
        aggregate: "label:version",
        currency: "USD",
        controlKey: "v2.8.0",
        canaryKey: "v2.8.1",
      },
      null,
      2,
    ),
    tags: ["opencost", "finops", "unit-economics"],
    parameters: [],
  },
  {
    schemaVersion: 1,
    id: "mock-sq-uptime-checks",
    name: "Uptime · Global Endpoint Check Summaries",
    description: "Regional PoP availability, p95 TTFB, TLS expiry days, and check status.",
    providerId: "mock-uptime-synthetics",
    kind: "records",
    query: JSON.stringify({ operation: "check_summaries", args: { windowDays: 7, limit: 12 } }, null, 2),
    tags: ["uptime", "synthetics", "slo"],
    parameters: [],
  },
  {
    schemaVersion: 1,
    id: "mock-sq-uptime-slo",
    name: "Uptime · Multi-Window SLO Burn Ledger",
    description: "Error budget remaining and 1h/6h burn rates across public endpoints.",
    providerId: "mock-uptime-synthetics",
    kind: "records",
    query: JSON.stringify({ operation: "slo_summary", args: { windowDays: 30 } }, null, 2),
    tags: ["uptime", "slo", "burn-rate"],
    parameters: [],
  },
  {
    schemaVersion: 1,
    id: "mock-sq-mysql-orders",
    name: "MySQL · InnoDB Order Fulfillment Latency",
    description: "Slow digest statements and row lock waits on the MySQL orders & billing cluster.",
    providerId: "mock-mysql-orders",
    kind: "records",
    query:
      "SELECT schema_name, digest_label, exec_count, avg_latency_ms, p95_latency_ms, rows_examined, lock_time_ms FROM performance_schema.events_statements_summary_by_digest ORDER BY p95_latency_ms DESC LIMIT 10",
    tags: ["mysql", "sql", "database"],
    parameters: [],
  },
  {
    schemaVersion: 1,
    id: "mock-sq-es-indices",
    name: "Elasticsearch · Search & Log Index Health",
    description: "Shard health, query latency, indexing throughput, and storage size per Elasticsearch index.",
    providerId: "mock-elasticsearch-search",
    kind: "records",
    query: JSON.stringify({ operation: "index_stats", index: "logs-*,search-*", size: 12 }, null, 2),
    tags: ["elasticsearch", "search", "logs"],
    parameters: [],
  },
  {
    schemaVersion: 1,
    id: "mock-sq-mongo-collections",
    name: "MongoDB · Collection Operations & Index Hit Ratio",
    description: "Read/write ops, p95 execution latency, and index efficiency across primary MongoDB collections.",
    providerId: "mock-mongodb-catalog",
    kind: "records",
    query: JSON.stringify({ operation: "collection_stats", collection: "catalog.*", limit: 10 }, null, 2),
    tags: ["mongodb", "nosql", "database"],
    parameters: [],
  },
  {
    schemaVersion: 1,
    id: "mock-sq-clickhouse-events",
    name: "ClickHouse · High-Volume Event Ingestion by Topic",
    description: "Real-time event ingestion throughput, compression ratio, and p95 scan time in ClickHouse.",
    providerId: "mock-clickhouse-events",
    kind: "records",
    query:
      "SELECT event_stream, rows_per_sec, compressed_gb, compression_ratio, p95_query_ms, active_parts FROM analytics.stream_health ORDER BY rows_per_sec DESC",
    tags: ["clickhouse", "olap", "analytics"],
    parameters: [],
  },
  {
    schemaVersion: 1,
    id: "mock-sq-loki-errors",
    name: "Loki · Production Error Log Stream",
    description: "Recent structured error and warning log lines aggregated across production namespaces.",
    providerId: "mock-loki-prod",
    kind: "records",
    query: '{env="production", level=~"ERROR|WARN"} | json',
    tags: ["loki", "logs", "errors"],
    parameters: [],
  },
  {
    schemaVersion: 1,
    id: "mock-sq-gpu-ttft",
    name: "GPU Fleet · LLM Time-to-First-Token (P95)",
    description: "P95 time to first token across inference models in milliseconds.",
    providerId: "mock-prometheus-gpu",
    kind: "metrics",
    query: "histogram_quantile(0.95, sum by (model, le) (rate(vllm_time_to_first_token_seconds_bucket[5m]))) * 1000",
    tags: ["ai", "gpu", "llm", "latency"],
    parameters: [],
  },
  {
    schemaVersion: 1,
    id: "mock-sq-gpu-tokens",
    name: "GPU Fleet · Token Generation Throughput",
    description: "Decoded output tokens per second grouped by serving model.",
    providerId: "mock-prometheus-gpu",
    kind: "metrics",
    query: "sum by (model) (rate(vllm_generation_tokens_total[5m]))",
    tags: ["ai", "gpu", "throughput"],
    parameters: [],
  },
  {
    schemaVersion: 1,
    id: "mock-sq-eu-kafka-lag",
    name: "EU-West · Kafka Consumer Group Lag",
    description: "Unprocessed message lag across EU-West event consumer groups.",
    providerId: "mock-prometheus-eu",
    kind: "metrics",
    query: "sum by (consumer_group) (kafka_consumer_lag)",
    tags: ["eu-west", "kafka", "streaming"],
    parameters: [],
  },
  {
    schemaVersion: 1,
    id: "mock-sq-payments-traces",
    name: "Payments Mesh · Slow & Errored Checkout Traces",
    description: "Distributed checkout and payment authorization traces exceeding 120ms.",
    providerId: "mock-tempo-payments",
    kind: "traces",
    query: '{ resource.service.name =~ "payments|checkout" && duration > 120ms }',
    tags: ["tempo", "payments", "traces"],
    parameters: [],
  },
  {
    schemaVersion: 1,
    id: "mock-sq-product-funnel",
    name: "Product Analytics · Activation Funnel",
    description: "Conversion stages, drop-off rates, and median step time across signup cohorts.",
    providerId: "mock-synthetic-lab",
    kind: "records",
    query: JSON.stringify({ dataset: "product_funnel", cohort: "last_30d" }, null, 2),
    tags: ["product", "funnel", "analytics"],
    parameters: [],
  },
] as const

/** Live Prometheus metric metadata map for Explore's Source & Visualization Compatibility workbench. */
const PROMETHEUS_METRIC_CATALOG: Record<string, PrometheusMetricInfo> = {
  up: {
    metric: "up",
    type: "gauge",
    unit: "",
    help: "Target scrape health (1 = up, 0 = down).",
  },
  http_requests_total: {
    metric: "http_requests_total",
    type: "counter",
    unit: "requests",
    help: "Total HTTP requests served by service, route, and status code.",
  },
  http_request_duration_seconds_bucket: {
    metric: "http_request_duration_seconds_bucket",
    type: "histogram",
    unit: "s",
    help: "HTTP request latency histogram buckets in seconds.",
  },
  node_cpu_seconds_total: {
    metric: "node_cpu_seconds_total",
    type: "counter",
    unit: "s",
    help: "Seconds the CPUs spent in each scheduling mode.",
  },
  nginx_ingress_requests_total: {
    metric: "nginx_ingress_requests_total",
    type: "counter",
    unit: "requests",
    help: "Edge ingress HTTP requests across EU-West POPs.",
  },
  nginx_ingress_latency_seconds_bucket: {
    metric: "nginx_ingress_latency_seconds_bucket",
    type: "histogram",
    unit: "s",
    help: "Edge ingress upstream latency distribution in seconds.",
  },
  kafka_consumer_lag: {
    metric: "kafka_consumer_lag",
    type: "gauge",
    unit: "messages",
    help: "Uncommitted record lag per Kafka consumer group.",
  },
  redis_hit_ratio: {
    metric: "redis_hit_ratio",
    type: "gauge",
    unit: "%",
    help: "Cache hit ratio across regional Redis clusters.",
  },
  vllm_time_to_first_token_seconds_bucket: {
    metric: "vllm_time_to_first_token_seconds_bucket",
    type: "histogram",
    unit: "s",
    help: "Time to first generated token distribution in seconds.",
  },
  vllm_generation_tokens_total: {
    metric: "vllm_generation_tokens_total",
    type: "counter",
    unit: "tokens",
    help: "Cumulative output tokens generated by model replica.",
  },
  dcgm_gpu_utilization_ratio: {
    metric: "dcgm_gpu_utilization_ratio",
    type: "gauge",
    unit: "%",
    help: "Streaming multiprocessor utilization across H100/L40S GPUs.",
  },
  dcgm_gpu_memory_used_bytes: {
    metric: "dcgm_gpu_memory_used_bytes",
    type: "gauge",
    unit: "bytes",
    help: "Framebuffer HBM memory allocated per GPU device.",
  },
  dcgm_gpu_temp_celsius: {
    metric: "dcgm_gpu_temp_celsius",
    type: "gauge",
    unit: "°C",
    help: "GPU die thermal sensor reading in degrees Celsius.",
  },
  inference_queue_depth: {
    metric: "inference_queue_depth",
    type: "gauge",
    unit: "requests",
    help: "Pending inference prompts waiting for KV-cache slots.",
  },
}

export function resolveMetricInfo(metric: string): PrometheusMetricInfo {
  const clean = metric.trim()
  if (PROMETHEUS_METRIC_CATALOG[clean]) {
    return PROMETHEUS_METRIC_CATALOG[clean]
  }
  const base = clean.replace(/(?:_bucket|_sum|_count)$/, "")
  if (PROMETHEUS_METRIC_CATALOG[base]) {
    return { ...PROMETHEUS_METRIC_CATALOG[base], metric: clean }
  }
  if (clean.endsWith("_bucket")) {
    return { metric: clean, type: "histogram", unit: clean.includes("seconds") ? "s" : "", help: `Histogram buckets for ${base}.` }
  }
  if (clean.endsWith("_total")) {
    return { metric: clean, type: "counter", unit: clean.includes("bytes") ? "bytes" : "", help: `Monotonic counter ${clean}.` }
  }
  return {
    metric: clean,
    type: "gauge",
    unit: clean.includes("ratio") || clean.includes("pct") ? "%" : clean.includes("bytes") ? "bytes" : "",
    help: `Gauge metric ${clean}.`,
  }
}

function makeTimeSeries(
  request: QueryRequest,
  seed: number,
  entities: readonly { name: string; labels: Record<string, string>; base: number; waveAmp?: number; clampMax?: number }[],
): QueryResult {
  const pointCount = Math.min(180, Math.max(24, Math.round((request.end - request.start) / Math.max(15, request.step || 30)) + 1))
  const span = Math.max(60, request.end - request.start)
  return {
    series: entities.map((entity, idx) => {
      const phase = ((hashString(`${seed}:${request.providerId}:${entity.name}`) % 628) / 100)
      const amp = entity.waveAmp ?? 0.12
      return {
        name: entity.name,
        labels: entity.labels,
        points: Array.from({ length: pointCount }, (_, i) => {
          const timestamp = Math.round((request.start + (span * i) / (pointCount - 1)) * 1000)
          const wave = 1 + amp * Math.sin(i * 0.15 + phase) + (amp * 0.45) * Math.cos(i * 0.41 + idx)
          const noise = 1 + seededWaveNoise(seed, `${request.providerId}:${request.query}:${entity.name}`, i, 0.035)
          let val = Math.max(0, entity.base * wave * noise)
          if (entity.clampMax !== undefined) val = Math.min(entity.clampMax, val)
          return { timestamp, value: Number(val.toFixed(3)) }
        }),
      }
    }),
  }
}

function queryPrometheusEU(request: QueryRequest, seed: number): QueryResult {
  const q = request.query.toLowerCase()
  if (q.includes("kafka_consumer_lag")) {
    return makeTimeSeries(request, seed, [
      { name: "orders-enrichment", labels: { consumer_group: "orders-enrichment", region: "eu-west-1" }, base: 420, waveAmp: 0.22 },
      { name: "billing-ledger", labels: { consumer_group: "billing-ledger", region: "eu-west-1" }, base: 185, waveAmp: 0.18 },
      { name: "fraud-scoring", labels: { consumer_group: "fraud-scoring", region: "eu-west-1" }, base: 640, waveAmp: 0.28 },
      { name: "webhook-dispatch", labels: { consumer_group: "webhook-dispatch", region: "eu-west-1" }, base: 92, waveAmp: 0.14 },
    ])
  }
  if (q.includes("redis_hit_ratio")) {
    return makeTimeSeries(request, seed, [
      { name: "redis-session-eu", labels: { cluster: "redis-session-eu", region: "eu-west-1" }, base: 97.4, waveAmp: 0.012, clampMax: 99.9 },
      { name: "redis-catalog-eu", labels: { cluster: "redis-catalog-eu", region: "eu-west-1" }, base: 94.8, waveAmp: 0.02, clampMax: 99.9 },
      { name: "redis-ratelimit-eu", labels: { cluster: "redis-ratelimit-eu", region: "eu-west-1" }, base: 99.1, waveAmp: 0.005, clampMax: 99.95 },
    ])
  }
  if (q.includes("latency") || q.includes("duration") || q.includes("histogram_quantile")) {
    return makeTimeSeries(request, seed, [
      { name: "eu-edge-dublin", labels: { pop: "dublin", service: "edge-ingress", region: "eu-west-1" }, base: 28.4 },
      { name: "eu-edge-frankfurt", labels: { pop: "frankfurt", service: "edge-ingress", region: "eu-central-1" }, base: 34.1 },
      { name: "eu-edge-london", labels: { pop: "london", service: "edge-ingress", region: "eu-west-2" }, base: 24.8 },
      { name: "eu-edge-paris", labels: { pop: "paris", service: "edge-ingress", region: "eu-west-3" }, base: 31.6 },
    ])
  }
  return makeTimeSeries(request, seed, [
    { name: "dublin-edge", labels: { pop: "dublin", region: "eu-west-1" }, base: 1840 },
    { name: "frankfurt-edge", labels: { pop: "frankfurt", region: "eu-central-1" }, base: 2420 },
    { name: "london-edge", labels: { pop: "london", region: "eu-west-2" }, base: 1620 },
    { name: "paris-edge", labels: { pop: "paris", region: "eu-west-3" }, base: 1190 },
  ])
}

function queryPrometheusGPU(request: QueryRequest, seed: number): QueryResult {
  const q = request.query.toLowerCase()
  if (q.includes("time_to_first_token") || q.includes("ttft") || q.includes("latency") || q.includes("histogram_quantile")) {
    return makeTimeSeries(request, seed, [
      { name: "llama-3.3-70b-instruct", labels: { model: "llama-3.3-70b-instruct", gpu_pool: "h100-sxm" }, base: 142 },
      { name: "qwen-2.5-coder-32b", labels: { model: "qwen-2.5-coder-32b", gpu_pool: "h100-sxm" }, base: 86 },
      { name: "mistral-small-24b", labels: { model: "mistral-small-24b", gpu_pool: "l40s" }, base: 64 },
      { name: "bge-reranker-v2", labels: { model: "bge-reranker-v2", gpu_pool: "l40s" }, base: 21 },
    ])
  }
  if (q.includes("gpu_temp")) {
    return makeTimeSeries(request, seed, [
      { name: "gpu-node-01:h100-0", labels: { node: "gpu-node-01", gpu: "h100-0" }, base: 67, waveAmp: 0.04, clampMax: 92 },
      { name: "gpu-node-01:h100-1", labels: { node: "gpu-node-01", gpu: "h100-1" }, base: 71, waveAmp: 0.05, clampMax: 92 },
      { name: "gpu-node-02:h100-0", labels: { node: "gpu-node-02", gpu: "h100-0" }, base: 64, waveAmp: 0.04, clampMax: 92 },
      { name: "gpu-node-02:h100-1", labels: { node: "gpu-node-02", gpu: "h100-1" }, base: 69, waveAmp: 0.045, clampMax: 92 },
    ])
  }
  if (q.includes("memory_used") || q.includes("hbm")) {
    return makeTimeSeries(request, seed, [
      { name: "gpu-node-01 (H100 80GB)", labels: { node: "gpu-node-01", model: "llama-3.3-70b-instruct" }, base: 71.4e9, waveAmp: 0.03 },
      { name: "gpu-node-02 (H100 80GB)", labels: { node: "gpu-node-02", model: "qwen-2.5-coder-32b" }, base: 62.8e9, waveAmp: 0.04 },
      { name: "gpu-node-03 (L40S 48GB)", labels: { node: "gpu-node-03", model: "mistral-small-24b" }, base: 38.2e9, waveAmp: 0.05 },
    ])
  }
  if (q.includes("utilization")) {
    return makeTimeSeries(request, seed, [
      { name: "h100-pool-us-east", labels: { gpu_pool: "h100-sxm", region: "us-east" }, base: 82.5, waveAmp: 0.08, clampMax: 99.5 },
      { name: "h100-pool-eu-west", labels: { gpu_pool: "h100-sxm", region: "eu-west" }, base: 74.2, waveAmp: 0.09, clampMax: 99.5 },
      { name: "l40s-pool-us-east", labels: { gpu_pool: "l40s", region: "us-east" }, base: 63.8, waveAmp: 0.11, clampMax: 99.5 },
    ])
  }
  if (q.includes("queue_depth")) {
    return makeTimeSeries(request, seed, [
      { name: "llama-3.3-70b-instruct", labels: { model: "llama-3.3-70b-instruct" }, base: 14, waveAmp: 0.35 },
      { name: "qwen-2.5-coder-32b", labels: { model: "qwen-2.5-coder-32b" }, base: 7, waveAmp: 0.3 },
      { name: "mistral-small-24b", labels: { model: "mistral-small-24b" }, base: 4, waveAmp: 0.25 },
    ])
  }
  return makeTimeSeries(request, seed, [
    { name: "llama-3.3-70b-instruct", labels: { model: "llama-3.3-70b-instruct", gpu_pool: "h100-sxm" }, base: 3840 },
    { name: "qwen-2.5-coder-32b", labels: { model: "qwen-2.5-coder-32b", gpu_pool: "h100-sxm" }, base: 5120 },
    { name: "mistral-small-24b", labels: { model: "mistral-small-24b", gpu_pool: "l40s" }, base: 4290 },
    { name: "bge-reranker-v2", labels: { model: "bge-reranker-v2", gpu_pool: "l40s" }, base: 1940 },
  ])
}

function queryPostgresAnalytics(request: QueryRequest, seed: number, scenario: MockScenarioId): QueryResult {
  const q = request.query.toLowerCase()
  const rng = createRng(hashString(`${seed}:pg:${request.query}`))
  const latencyScale = scenario === "latency-spike" ? 2.8 : scenario === "incident-outage" ? 4.2 : scenario === "degraded-node" ? 1.85 : 1

  if (q.includes("cohort") || q.includes("mrr") || q.includes("revenue") || q.includes("saas")) {
    const cohorts = [
      ["2026-11", "Enterprise", 184, 412800, 118.4, 34200, 0.8],
      ["2026-11", "Growth", 642, 238400, 109.2, 18900, 1.9],
      ["2026-11", "Starter", 1940, 95060, 98.4, 4120, 3.4],
      ["2026-10", "Enterprise", 172, 386400, 116.8, 29400, 0.9],
      ["2026-10", "Growth", 615, 224100, 107.6, 15200, 2.1],
      ["2026-10", "Starter", 1875, 91875, 97.9, 3880, 3.6],
      ["2026-09", "Enterprise", 163, 364200, 115.2, 26100, 1.0],
      ["2026-09", "Growth", 588, 211680, 106.4, 14100, 2.2],
      ["2026-09", "Starter", 1810, 88690, 97.1, 3450, 3.8],
    ] as const
    const frame: RecordFrame = {
      columns: [
        { key: "cohort_month", label: "Cohort", type: "string" },
        { key: "plan_tier", label: "Tier", type: "string" },
        { key: "active_accounts", label: "Active accounts", type: "number" },
        { key: "mrr_usd", label: "MRR", type: "number", unit: "USD" },
        { key: "net_retention_pct", label: "NRR", type: "number", unit: "%" },
        { key: "expansion_usd", label: "Expansion", type: "number", unit: "USD" },
        { key: "churn_rate_pct", label: "Churn", type: "number", unit: "%" },
      ],
      rows: cohorts.map(([month, tier, accts, mrr, nrr, exp, churn]) => [
        month,
        tier,
        accts,
        Math.round(mrr * (0.98 + rng() * 0.04)),
        Number(nrr.toFixed(1)),
        exp,
        Number((churn * (scenario === "incident-outage" ? 1.35 : 1)).toFixed(2)),
      ]),
    }
    return { records: frame }
  }

  if (q.includes("lock") || q.includes("pg_stat_activity") || q.includes("session")) {
    const rows = [
      [48210, null, "billing-reconciler", "IO", "DataFileRead", "ExclusiveLock", 4280, "active"],
      [48304, 48210, "checkout-api", "Lock", "transactionid", "ShareLock", 3190, "active"],
      [48319, 48210, "checkout-api", "Lock", "relation", "RowExclusiveLock", 2840, "active"],
      [48341, 48304, "payments-worker", "Lock", "tuple", "AccessShareLock", 1920, "active"],
      [48355, 48304, "orders-api", "Lock", "transactionid", "RowExclusiveLock", 1480, "active"],
      [48402, null, "analytics-etl", "CPU", "CPU", "AccessShareLock", 960, "active"],
      [48418, null, "inventory-sync", "LWLock", "WALWrite", "RowExclusiveLock", 540, "idle in transaction"],
    ] as const
    return {
      records: {
        columns: [
          { key: "pid", label: "PID", type: "number" },
          { key: "blocked_by_pid", label: "Blocked by", type: "number" },
          { key: "app_name", label: "Application", type: "string" },
          { key: "wait_event_type", label: "Wait class", type: "string" },
          { key: "wait_event", label: "Wait event", type: "string" },
          { key: "lock_mode", label: "Lock mode", type: "string" },
          { key: "duration_ms", label: "Duration", type: "number", unit: "ms" },
          { key: "state", label: "State", type: "string" },
        ],
        rows: rows.map(([pid, blocker, app, wtype, wevent, mode, dur, state]) => [
          pid,
          blocker,
          app,
          wtype,
          wevent,
          mode,
          Math.round(dur * latencyScale),
          state,
        ]),
      },
    }
  }

  // Default: pg_stat_statements top slow queries
  const statements = [
    ["q_84a1c9", "orders_prod", 42810, 14.2, 48.6, 99.4, 184200],
    ["q_31f0e2", "payments_prod", 18420, 29.8, 112.4, 96.8, 52100],
    ["q_9c72b5", "analytics_wh", 1240, 184.5, 462.0, 88.2, 840000],
    ["q_52d8a1", "orders_prod", 91200, 4.1, 16.8, 99.9, 91200],
    ["q_77e4f0", "inventory_prod", 27650, 11.6, 41.2, 98.5, 110400],
    ["q_19b3d7", "sessions_prod", 154300, 1.8, 7.4, 99.95, 154300],
    ["q_65a9c4", "analytics_wh", 860, 242.1, 618.5, 84.6, 1240000],
    ["q_08e2a6", "payments_prod", 14200, 18.4, 67.3, 97.9, 28400],
  ] as const

  return {
    records: {
      columns: [
        { key: "query_id", label: "Query ID", type: "string" },
        { key: "database", label: "Database", type: "string" },
        { key: "calls", label: "Calls", type: "number" },
        { key: "mean_exec_time_ms", label: "Mean time", type: "number", unit: "ms" },
        { key: "p95_exec_time_ms", label: "P95 time", type: "number", unit: "ms" },
        { key: "shared_blks_hit_pct", label: "Cache hit", type: "number", unit: "%" },
        { key: "rows_returned", label: "Rows", type: "number" },
      ],
      rows: statements.map(([id, db, calls, mean, p95, hit, rowsReturned]) => [
        id,
        db,
        calls,
        Number((mean * latencyScale * (0.94 + rng() * 0.12)).toFixed(2)),
        Number((p95 * latencyScale * (0.94 + rng() * 0.12)).toFixed(2)),
        Number(Math.max(60, hit - (scenario === "degraded-node" ? 6.4 : 0)).toFixed(2)),
        rowsReturned,
      ]),
    },
  }
}

function queryPyroscope(request: QueryRequest, seed: number, scenario: MockScenarioId): QueryResult {
  const q = request.query.toLowerCase()
  const isAlloc = q.includes("alloc") || q.includes("memory") || q.includes("heap")
  const isGoroutines = q.includes("goroutine")
  const isCanary = q.includes("v2.8.1") || q.includes("canary")
  const durationSeconds = Math.max(60, Math.round(request.end - request.start))
  const profileType = isAlloc ? "alloc_space" : isGoroutines ? "goroutines" : "cpu"
  const unit = isAlloc ? "bytes" : isGoroutines ? "goroutines" : "samples"
  const buildId = isCanary ? "v2.8.1-canary-9f2c1a" : "v2.8.0-control-4d8e0b"
  const spikeFactor = scenario === "latency-spike" ? 1.65 : scenario === "incident-outage" ? 2.1 : 1
  const rng = createRng(hashString(`${seed}:pyro:${request.query}`))

  const cpuStacks: readonly [string, string, number][] = [
    ["net/http.(*conn).serve;checkout/handler.CreateOrder;encoding/json.Marshal;encoding/json.(*encodeState).reflectValue", "encoding/json.(*encodeState).reflectValue", isCanary ? 1840 : 1210],
    ["net/http.(*conn).serve;checkout/handler.CreateOrder;payments/client.Authorize;crypto/tls.(*Conn).Handshake", "crypto/tls.(*Conn).Handshake", isCanary ? 1420 : 1380],
    ["net/http.(*conn).serve;checkout/handler.CreateOrder;pgx/v5.(*Conn).Query;pgx/v5/pgproto3.(*Frontend).Send", "pgx/v5/pgproto3.(*Frontend).Send", isCanary ? 980 : 1040],
    ["net/http.(*conn).serve;checkout/handler.ValidateCart;pricing/engine.ComputeTax;regexp.(*Regexp).FindStringSubmatch", "regexp.(*Regexp).FindStringSubmatch", isCanary ? 1160 : 620],
    ["runtime.gcBgMarkWorker;runtime.gcDrain;runtime.scanobject", "runtime.scanobject", isCanary ? 790 : 540],
    ["net/http.(*conn).serve;otel/sdk/trace.(*span).End;protobuf.Marshal", "protobuf.Marshal", isCanary ? 420 : 410],
    ["net/http.(*conn).serve;auth/jwt.VerifyRS256;crypto/rsa.VerifyPKCS1v15", "crypto/rsa.VerifyPKCS1v15", isCanary ? 510 : 495],
    ["runtime.mcall;runtime.schedule;runtime.findRunnable", "runtime.findRunnable", isCanary ? 310 : 290],
  ]

  const allocStacks: readonly [string, string, number][] = [
    ["payments/worker.ProcessBatch;encoding/json.Unmarshal;reflect.New", "reflect.New", isCanary ? 48_200_000 : 31_400_000],
    ["payments/worker.ProcessBatch;pgx/v5.(*Rows).Scan;bytes.growSlice", "bytes.growSlice", isCanary ? 29_600_000 : 28_100_000],
    ["payments/worker.BuildReceipt;text/template.(*Template).Execute;strings.(*Builder).grow", "strings.(*Builder).grow", isCanary ? 22_400_000 : 14_800_000],
    ["grpc.(*Server).handleStream;google.golang.org/protobuf/proto.Unmarshal", "proto.Unmarshal", isCanary ? 18_900_000 : 17_200_000],
    ["kafka/consumer.FetchBatch;compress/gzip.NewReader", "compress/gzip.NewReader", isCanary ? 15_100_000 : 14_600_000],
  ]

  const stacks = isAlloc ? allocStacks : cpuStacks
  return {
    records: {
      columns: [
        { key: "call_path", label: "Call path", type: "string" },
        { key: "frame", label: "Leaf frame", type: "string" },
        { key: "raw_address", label: "Raw address", type: "string" },
        { key: "exclusive_samples", label: "Exclusive samples", type: "number", unit },
        { key: "sample_rate_hz", label: "Sample rate", type: "number", unit: "Hz" },
        { key: "profile_type", label: "Profile type", type: "string" },
        { key: "unit", label: "Unit", type: "string" },
        { key: "build_id", label: "Build ID", type: "string" },
        { key: "symbol_status", label: "Symbol status", type: "string" },
        { key: "partial", label: "Partial", type: "boolean" },
        { key: "duration_seconds", label: "Duration", type: "number", unit: "s" },
      ],
      rows: stacks.map(([callPath, frame, baseSamples]) => [
        callPath,
        frame,
        "",
        Math.round(baseSamples * spikeFactor * (0.95 + rng() * 0.1)),
        100,
        profileType,
        unit,
        buildId,
        "symbolized",
        false,
        durationSeconds,
      ]),
    },
  }
}

function queryOpenCost(request: QueryRequest, seed: number, scenario: MockScenarioId): QueryResult {
  let currency = "USD"
  let intervalHours = Math.max(1, Math.min(168, Math.round((request.end - request.start) / 3600) || 24))
  try {
    const parsed = JSON.parse(request.query) as Record<string, unknown>
    if (typeof parsed.currency === "string" && /^[A-Z]{3}$/.test(parsed.currency)) {
      currency = parsed.currency
    }
    if (typeof parsed.window === "string") {
      const m = parsed.window.match(/^(\d+)h$/i)
      if (m) intervalHours = Math.max(1, Math.min(168, Number(m[1])))
    }
  } catch {
    // Plain window string like "24h"
    const m = request.query.trim().match(/^(\d+)h$/i)
    if (m) intervalHours = Math.max(1, Math.min(168, Number(m[1])))
  }

  const hourScale = intervalHours / 24
  const surge = scenario === "degraded-node" ? 1.18 : scenario === "incident-outage" ? 1.32 : 1
  const rng = createRng(hashString(`${seed}:opencost:${currency}:${intervalHours}`))

  const categories: readonly { category: string; control: number; canary: number; unallocated: number; rule: string }[] = [
    { category: "Compute", control: 72, canary: 80.4, unallocated: 27.6, rule: "cpuCost + ramCost + gpuCost by label:version" },
    { category: "Database", control: 28.8, canary: 31.2, unallocated: 12.0, rule: "pvCost + externalCost by label:version" },
    { category: "Network", control: 12.0, canary: 13.2, unallocated: 4.8, rule: "networkCost + loadBalancerCost by label:version" },
    { category: "Observability", control: 7.2, canary: 7.2, unallocated: 3.6, rule: "sharedCost allocation by label:version" },
  ]

  const rows: (string | number | boolean | null)[][] = []
  for (const item of categories) {
    const jitter = 0.98 + rng() * 0.04
    for (const [cohort, base] of [
      ["control", item.control],
      ["canary", item.canary],
      ["unallocated", item.unallocated],
    ] as const) {
      rows.push([
        cohort,
        item.category,
        Number((base * hourScale * surge * jitter).toFixed(2)),
        currency,
        intervalHours,
        "list_price_allocation",
        item.rule,
      ])
    }
  }

  return {
    records: {
      columns: [
        { key: "cohort", label: "Cohort", type: "string" },
        { key: "category", label: "Category", type: "string" },
        { key: "amount", label: "Spend", type: "number", unit: currency },
        { key: "currency", label: "Currency", type: "string" },
        { key: "interval_hours", label: "Interval", type: "number", unit: "h" },
        { key: "basis", label: "Basis", type: "string" },
        { key: "allocation_rule", label: "Allocation rule", type: "string" },
      ],
      rows,
    },
  }
}

function queryUptime(request: QueryRequest, seed: number, scenario: MockScenarioId): QueryResult {
  let operation = "check_summaries"
  try {
    const parsed = JSON.parse(request.query) as { operation?: string }
    if (typeof parsed.operation === "string") operation = parsed.operation
  } catch {
    // Fallback to default operation
  }
  const rng = createRng(hashString(`${seed}:uptime:${operation}`))
  const degraded = scenario === "incident-outage" || scenario === "degraded-node"
  const latFactor = scenario === "latency-spike" ? 2.6 : scenario === "incident-outage" ? 3.4 : 1

  if (operation === "slo_summary" || operation === "slo") {
    const services = [
      ["checkout-api", 99.95, 99.97, 84.2, 0.42, 0.35],
      ["payments-gateway", 99.99, 99.985, 61.5, 1.18, 0.88],
      ["auth-oidc", 99.99, 99.996, 94.0, 0.14, 0.12],
      ["public-storefront", 99.9, 99.94, 78.6, 0.65, 0.54],
      ["webhooks-egress", 99.5, 99.72, 89.1, 0.31, 0.28],
    ] as const
    return {
      records: {
        columns: [
          { key: "service", label: "Service", type: "string" },
          { key: "objective_pct", label: "Target SLO", type: "number", unit: "%" },
          { key: "achieved_pct", label: "Achieved", type: "number", unit: "%" },
          { key: "budget_remaining_pct", label: "Budget left", type: "number", unit: "%" },
          { key: "burn_rate_1h", label: "1h burn", type: "number", unit: "x" },
          { key: "burn_rate_6h", label: "6h burn", type: "number", unit: "x" },
        ],
        rows: services.map(([svc, target, achieved, budget, burn1h, burn6h]) => [
          svc,
          target,
          Number((degraded ? Math.max(96.2, achieved - 1.4) : achieved).toFixed(3)),
          Number((degraded ? Math.max(4, budget - 48) : budget).toFixed(1)),
          Number((degraded ? burn1h * 6.5 : burn1h).toFixed(2)),
          Number((degraded ? burn6h * 3.8 : burn6h).toFixed(2)),
        ]),
      },
    }
  }

  const checks = [
    ["https://api.paprika.example/healthz", "us-east-1", "healthy", 99.98, 42, 68],
    ["https://api.paprika.example/healthz", "eu-west-1", "healthy", 99.96, 54, 68],
    ["https://api.paprika.example/healthz", "ap-southeast-2", "healthy", 99.94, 79, 68],
    ["https://checkout.paprika.example/v1/cart", "us-east-1", "healthy", 99.95, 118, 41],
    ["https://checkout.paprika.example/v1/cart", "eu-central-1", "healthy", 99.91, 134, 41],
    ["https://payments.paprika.example/v2/charge", "us-west-2", degraded ? "failing" : "healthy", 99.89, 162, 24],
    ["https://auth.paprika.example/.well-known/jwks", "global-anycast", "healthy", 99.99, 29, 112],
    ["https://status.paprika.example/", "ap-northeast-1", "healthy", 99.97, 63, 85],
  ] as const

  return {
    records: {
      columns: [
        { key: "endpoint", label: "Endpoint", type: "string" },
        { key: "pop", label: "Probe PoP", type: "string" },
        { key: "status", label: "Status", type: "string" },
        { key: "uptime_pct", label: "Availability", type: "number", unit: "%" },
        { key: "p95_ttfb_ms", label: "P95 TTFB", type: "number", unit: "ms" },
        { key: "tls_days_remaining", label: "TLS expiry", type: "number", unit: "d" },
      ],
      rows: checks.map(([endpoint, pop, status, uptime, ttfb, tlsDays]) => [
        endpoint,
        pop,
        scenario === "incident-outage" && ttfb > 100 ? "failing" : status,
        Number((scenario === "incident-outage" ? Math.max(91.5, uptime - 4.8) : uptime).toFixed(2)),
        Math.round(ttfb * latFactor * (0.94 + rng() * 0.12)),
        tlsDays,
      ]),
    },
  }
}

function queryMySQLOrders(request: QueryRequest, seed: number, scenario: MockScenarioId): QueryResult {
  const rng = createRng(hashString(`${seed}:mysql:${request.query}`))
  const latencyScale = scenario === "latency-spike" ? 2.6 : scenario === "incident-outage" ? 3.8 : 1
  const digests = [
    ["orders_db", "SELECT * FROM orders WHERE account_id = ? ORDER BY created_at DESC", 64210, 6.4, 22.8, 128400, 1.4],
    ["orders_db", "UPDATE inventory_stock SET reserved = reserved + ? WHERE sku = ?", 38940, 11.2, 48.5, 38940, 9.6],
    ["billing_db", "INSERT INTO invoice_lines (invoice_id, sku, amount_cents) VALUES (...)", 27400, 8.9, 34.1, 27400, 4.2],
    ["billing_db", "SELECT SUM(amount_cents) FROM ledger_entries WHERE tenant_id = ?", 9120, 42.6, 138.4, 912000, 3.1],
    ["orders_db", "SELECT o.id, s.tracking_code FROM orders o JOIN shipments s ON ...", 51800, 9.5, 29.7, 155400, 2.0],
    ["sessions_db", "DELETE FROM expired_cart_tokens WHERE expires_at < NOW()", 1440, 64.2, 192.0, 240000, 18.5],
  ] as const

  return {
    records: {
      columns: [
        { key: "schema_name", label: "Schema", type: "string" },
        { key: "digest_label", label: "Statement digest", type: "string" },
        { key: "exec_count", label: "Executions", type: "number" },
        { key: "avg_latency_ms", label: "Avg latency", type: "number", unit: "ms" },
        { key: "p95_latency_ms", label: "P95 latency", type: "number", unit: "ms" },
        { key: "rows_examined", label: "Rows examined", type: "number" },
        { key: "lock_time_ms", label: "Lock wait", type: "number", unit: "ms" },
      ],
      rows: digests.map(([schema, digest, count, avg, p95, rowsExamined, lockMs]) => [
        schema,
        digest,
        count,
        Number((avg * latencyScale * (0.94 + rng() * 0.12)).toFixed(2)),
        Number((p95 * latencyScale * (0.94 + rng() * 0.12)).toFixed(2)),
        rowsExamined,
        Number((lockMs * latencyScale).toFixed(2)),
      ]),
    },
  }
}

function queryElasticsearch(request: QueryRequest, seed: number, scenario: MockScenarioId): QueryResult {
  const rng = createRng(hashString(`${seed}:es:${request.query}`))
  const degraded = scenario === "incident-outage" || scenario === "degraded-node"
  const indices = [
    ["logs-checkout-2026.12", "green", 6, 48_420_000, 84.2, 14.8, 12_400],
    ["logs-payments-2026.12", degraded ? "yellow" : "green", 6, 31_180_000, 56.4, 21.6, 8_950],
    ["search-catalog-v4", "green", 4, 4_820_000, 18.9, 9.2, 420],
    ["logs-ingress-2026.12", "green", 12, 142_600_000, 214.5, 32.4, 34_800],
    ["audit-security-2026.12", "green", 3, 9_140_000, 24.1, 11.5, 1_120],
    ["traces-apm-2026.12", degraded ? "yellow" : "green", 8, 76_900_000, 132.8, 28.9, 19_200],
  ] as const

  return {
    records: {
      columns: [
        { key: "index", label: "Index", type: "string" },
        { key: "health", label: "Health", type: "string" },
        { key: "shards", label: "Shards", type: "number" },
        { key: "docs_count", label: "Documents", type: "number" },
        { key: "store_gb", label: "Store size", type: "number", unit: "GB" },
        { key: "p95_search_ms", label: "P95 search", type: "number", unit: "ms" },
        { key: "ingest_docs_sec", label: "Ingest/s", type: "number", unit: "docs/s" },
      ],
      rows: indices.map(([index, health, shards, docs, storeGb, p95, ingest]) => [
        index,
        health,
        shards,
        docs,
        storeGb,
        Number((p95 * (degraded ? 2.1 : 1) * (0.95 + rng() * 0.1)).toFixed(1)),
        Math.round(ingest * (0.95 + rng() * 0.1)),
      ]),
    },
  }
}

function queryMongoDB(request: QueryRequest, seed: number, scenario: MockScenarioId): QueryResult {
  const rng = createRng(hashString(`${seed}:mongo:${request.query}`))
  const factor = scenario === "latency-spike" ? 2.4 : scenario === "incident-outage" ? 3.2 : 1
  const collections = [
    ["catalog.products", 1_420_000, 4_820, 640, 4.8, 99.6, 14.2],
    ["catalog.inventory_snapshots", 8_940_000, 2_190, 1_480, 12.4, 98.1, 38.6],
    ["sessions.active_carts", 640_000, 7_450, 3_120, 3.2, 99.9, 6.4],
    ["events.clickstream_raw", 42_600_000, 910, 6_840, 28.6, 94.2, 118.4],
    ["users.preferences", 2_180_000, 3_610, 410, 5.1, 99.4, 9.8],
  ] as const

  return {
    records: {
      columns: [
        { key: "collection", label: "Collection", type: "string" },
        { key: "documents", label: "Documents", type: "number" },
        { key: "reads_per_sec", label: "Reads/s", type: "number" },
        { key: "writes_per_sec", label: "Writes/s", type: "number" },
        { key: "p95_op_ms", label: "P95 op", type: "number", unit: "ms" },
        { key: "index_hit_pct", label: "Index hit", type: "number", unit: "%" },
        { key: "storage_gb", label: "Storage", type: "number", unit: "GB" },
      ],
      rows: collections.map(([col, docs, rps, wps, p95, hit, gb]) => [
        col,
        docs,
        Math.round(rps * (0.95 + rng() * 0.1)),
        Math.round(wps * (0.95 + rng() * 0.1)),
        Number((p95 * factor * (0.94 + rng() * 0.12)).toFixed(2)),
        hit,
        gb,
      ]),
    },
  }
}

function queryClickHouse(request: QueryRequest, seed: number, scenario: MockScenarioId): QueryResult {
  const rng = createRng(hashString(`${seed}:ch:${request.query}`))
  const factor = scenario === "latency-spike" ? 2.2 : 1
  const streams = [
    ["telemetry.http_spans", 184_000, 412.6, 7.8, 38.4, 42],
    ["analytics.page_views", 92_400, 168.2, 9.1, 21.6, 28],
    ["billing.usage_meters", 28_600, 64.5, 6.4, 16.2, 19],
    ["security.waf_events", 54_200, 96.8, 8.3, 29.8, 31],
    ["ml.inference_logs", 41_800, 148.0, 5.2, 54.1, 36],
  ] as const

  return {
    records: {
      columns: [
        { key: "event_stream", label: "Table / stream", type: "string" },
        { key: "rows_per_sec", label: "Ingest rows/s", type: "number" },
        { key: "compressed_gb", label: "Compressed", type: "number", unit: "GB" },
        { key: "compression_ratio", label: "Ratio", type: "number", unit: "x" },
        { key: "p95_query_ms", label: "P95 scan", type: "number", unit: "ms" },
        { key: "active_parts", label: "Active parts", type: "number" },
      ],
      rows: streams.map(([stream, rps, gb, ratio, p95, parts]) => [
        stream,
        Math.round(rps * (0.94 + rng() * 0.12)),
        gb,
        ratio,
        Number((p95 * factor * (0.95 + rng() * 0.1)).toFixed(1)),
        parts,
      ]),
    },
  }
}

function queryLokiProd(request: QueryRequest, seed: number, scenario: MockScenarioId): QueryResult {
  return synthesizeRelatedLogs(
    {
      providerId: request.providerId,
      service: "checkout-api",
      mode: "approximate_service_time",
      startMs: request.start * 1000,
      endMs: request.end * 1000,
      limit: 25,
    },
    seed,
    scenario,
  )
}

function querySyntheticLab(request: QueryRequest, seed: number, scenario: MockScenarioId): QueryResult {
  if (request.kind === "metrics") {
    return makeTimeSeries(request, seed, [
      { name: "signup-started", labels: { funnel: "self-serve", stage: "started" }, base: 410 },
      { name: "workspace-created", labels: { funnel: "self-serve", stage: "workspace" }, base: 268 },
      { name: "first-dashboard-saved", labels: { funnel: "self-serve", stage: "activated" }, base: 174 },
      { name: "paid-converted", labels: { funnel: "self-serve", stage: "converted" }, base: 46 },
    ])
  }
  if (request.kind === "traces") {
    return queryTempoPayments(request, seed)
  }

  const dropPenalty = scenario === "incident-outage" ? 0.68 : scenario === "latency-spike" ? 0.86 : 1
  const stages = [
    ["1. Landing Page Visit", 48_200, 100.0, 0.0, 0],
    ["2. OAuth / SSO Sign-up", 14_940, 31.0, 69.0, 42],
    ["3. Connect First Provider", 9_412, 19.5, 37.0, 185],
    ["4. Run Explore Query", 7_150, 14.8, 24.0, 310],
    ["5. Save Production Dashboard", 4_862, 10.1, 32.0, 540],
    ["6. Upgrade to Team Plan", 1_458, 3.0, 70.0, 1920],
  ] as const

  return {
    records: {
      columns: [
        { key: "stage", label: "Funnel stage", type: "string" },
        { key: "users", label: "Unique users", type: "number" },
        { key: "conversion_pct", label: "Cumulative conv.", type: "number", unit: "%" },
        { key: "dropoff_pct", label: "Step drop-off", type: "number", unit: "%" },
        { key: "median_seconds", label: "Median time", type: "number", unit: "s" },
      ],
      rows: stages.map(([stage, users, conv, dropoff, medSec], idx) => {
        const factor = idx === 0 ? 1 : dropPenalty
        return [
          stage,
          Math.round(users * factor),
          Number((conv * factor).toFixed(1)),
          Number(Math.min(98, dropoff / factor).toFixed(1)),
          medSec,
        ]
      }),
    },
  }
}

function queryTempoPayments(request: QueryRequest, seed: number): QueryResult {
  const rng = createRng(hashString(`${seed}:tempo-pay:${request.query}`))
  const baseTraces = [
    { traceId: "7f9a2e6d6b0a4c1188a0b2c3d4e5f601", service: "checkout-api", operation: "POST /v1/checkout/confirm", durationMs: 318, status: "ok" },
    { traceId: "9a4b1c8e2d7f4a20b5e6c7d8e9f0a112", service: "payments-gateway", operation: "POST /v2/stripe/authorize", durationMs: 642, status: "error" },
    { traceId: "3d8e5f1a9b2c4e30a1b2c3d4e5f60723", service: "fraud-engine", operation: "gRPC FraudScore/Evaluate", durationMs: 194, status: "ok" },
    { traceId: "6c2a8d4e1f9b4c40d4e5f6a7b8c9d034", service: "ledger-service", operation: "POST /v1/journal/commit", durationMs: 268, status: "ok" },
    { traceId: "1e7f9a3b5c8d4f50e9f0a1b2c3d4e545", service: "payments-gateway", operation: "POST /v2/3ds/challenge", durationMs: 512, status: "error" },
    { traceId: "4b6d8e2a7c1f4a60f1a2b3c4d5e6f756", service: "checkout-api", operation: "GET /v1/cart/pricing", durationMs: 128, status: "ok" },
  ]
  const wantsErrorsOnly = /status\s*=\s*error/i.test(request.query)
  const filtered = wantsErrorsOnly ? baseTraces.filter((t) => t.status === "error") : baseTraces
  return {
    traces: filtered.map((item, idx) => ({
      ...item,
      durationMs: Math.round(item.durationMs * (0.9 + rng() * 0.2)),
      startTime: Math.round((request.end - (idx + 1) * 19) * 1000),
    })),
  }
}

/** Synthesizes a rich parent-child span waterfall whenever a user clicks any trace row. */
export function synthesizeTraceSpans(
  request: QueryRequest,
  seed: number,
  scenario: MockScenarioId,
): QueryResult {
  const traceId = request.traceId ?? "7f9a2e6d6b0a4c1188a0b2c3d4e5f601"
  const rng = createRng(hashString(`${seed}:spans:${traceId}`))
  const factor = scenario === "latency-spike" ? 2.4 : scenario === "incident-outage" ? 3.1 : 1
  const rootStart = Math.round((request.end - 18) * 1000)
  const isErrorTrace =
    scenario === "incident-outage" ||
    traceId.startsWith("9a4b") ||
    traceId.startsWith("a13d") ||
    traceId.startsWith("1e7f")

  const totalDur = Math.round((285 + rng() * 140) * factor)
  const authDur = Math.round(totalDur * 0.11)
  const cartDur = Math.round(totalDur * 0.16)
  const dbReadDur = Math.round(cartDur * 0.65)
  const fraudDur = Math.round(totalDur * 0.22)
  const payDur = Math.round(totalDur * 0.44)
  const stripeDur = Math.round(payDur * 0.68)
  const ledgerDur = Math.round(payDur * 0.24)

  const h = (suffix: string) =>
    hashString(`${traceId}:${suffix}`).toString(16).padStart(8, "0") +
    hashString(`${suffix}:${traceId}`).toString(16).padStart(8, "0")

  const rootId = h("root")
  const authId = h("auth")
  const cartId = h("cart")
  const dbId = h("db")
  const fraudId = h("fraud")
  const payId = h("pay")
  const stripeId = h("stripe")
  const ledgerId = h("ledger")

  return {
    spans: [
      {
        spanId: rootId,
        kind: "server",
        service: "api-gateway",
        operation: "POST /v1/checkout/confirm",
        startTime: rootStart,
        durationMs: totalDur,
        status: isErrorTrace ? "error" : "ok",
        attributes: [
          { key: "http.method", value: "POST" },
          { key: "http.route", value: "/v1/checkout/confirm" },
          { key: "http.status_code", value: isErrorTrace ? "502" : "200" },
          { key: "net.peer.region", value: "us-east-1" },
        ],
      },
      {
        spanId: authId,
        parentSpanId: rootId,
        kind: "client",
        service: "auth-service",
        operation: "gRPC Auth/VerifySession",
        startTime: rootStart + 4,
        durationMs: authDur,
        status: "ok",
        attributes: [
          { key: "rpc.system", value: "grpc" },
          { key: "auth.provider", value: "oidc" },
        ],
      },
      {
        spanId: cartId,
        parentSpanId: rootId,
        kind: "server",
        service: "checkout",
        operation: "checkout.LoadAndLockCart",
        startTime: rootStart + 6 + authDur,
        durationMs: cartDur,
        status: "ok",
        attributes: [
          { key: "cart.items", value: "4" },
          { key: "currency", value: "USD" },
        ],
      },
      {
        spanId: dbId,
        parentSpanId: cartId,
        kind: "client",
        service: "postgres-orders",
        operation: "SELECT * FROM carts WHERE id = $1 FOR UPDATE",
        startTime: rootStart + 10 + authDur,
        durationMs: dbReadDur,
        status: "ok",
        attributes: [
          { key: "db.system", value: "postgresql" },
          { key: "db.name", value: "orders_prod" },
        ],
      },
      {
        spanId: fraudId,
        parentSpanId: rootId,
        kind: "client",
        service: "fraud-engine",
        operation: "gRPC FraudScore/Evaluate",
        startTime: rootStart + 8 + authDur + cartDur,
        durationMs: fraudDur,
        status: "ok",
        attributes: [
          { key: "fraud.score", value: "0.08" },
          { key: "model.version", value: "xgb-2026.11" },
        ],
      },
      {
        spanId: payId,
        parentSpanId: rootId,
        kind: "server",
        service: "payments",
        operation: "POST /v2/charge",
        startTime: rootStart + 10 + authDur + cartDur + fraudDur,
        durationMs: payDur,
        status: isErrorTrace ? "error" : "ok",
        attributes: [
          { key: "payment.gateway", value: "stripe" },
          { key: "payment.amount_cents", value: "18400" },
        ],
      },
      {
        spanId: stripeId,
        parentSpanId: payId,
        kind: "client",
        service: "stripe-upstream",
        operation: "POST https://api.stripe.com/v1/payment_intents",
        startTime: rootStart + 14 + authDur + cartDur + fraudDur,
        durationMs: stripeDur,
        status: isErrorTrace ? "error" : "ok",
        attributes: [
          { key: "http.status_code", value: isErrorTrace ? "504" : "200" },
          { key: "retry.attempt", value: isErrorTrace ? "2" : "0" },
        ],
      },
      {
        spanId: ledgerId,
        parentSpanId: payId,
        kind: "client",
        service: "ledger-service",
        operation: "INSERT INTO payment_journal",
        startTime: rootStart + 16 + authDur + cartDur + fraudDur + stripeDur,
        durationMs: ledgerDur,
        status: isErrorTrace ? "error" : "ok",
        attributes: [
          { key: "db.system", value: "postgresql" },
          { key: "ledger.entry", value: isErrorTrace ? "rollback" : "committed" },
        ],
      },
    ],
  }
}

/** Synthesizes bounded correlated Loki log rows for TraceLogWorkbench. */
export function synthesizeRelatedLogs(
  request: RelatedLogQueryRequest,
  seed: number,
  scenario: MockScenarioId,
): QueryResult {
  const limit = Math.min(200, Math.max(1, request.limit ?? 50))
  const service = request.service || "payments"
  const traceId = request.traceId || "7f9a2e6d6b0a4c1188a0b2c3d4e5f601"
  const spanId = request.spanId || "a1b2c3d4e5f60708"
  const baseTs = Math.round((request.startMs + request.endMs) / 2)
  const rng = createRng(hashString(`${seed}:logs:${traceId}:${spanId}:${request.mode}`))
  const severe = scenario === "incident-outage" || scenario === "latency-spike"

  const entries: readonly [number, string, string][] = [
    [-42, "INFO", `Accepted request on ${service} (mode=${request.mode}, pool_active=14/64)`],
    [-26, "INFO", `Resolved upstream route and acquired connection in ${Math.round(4 + rng() * 9)}ms`],
    [-11, severe ? "WARN" : "INFO", severe ? `Upstream response approaching deadline (${Math.round(280 + rng() * 140)}ms elapsed)` : `Upstream authorization validated cleanly`],
    [4, severe ? "ERROR" : "INFO", severe ? `Upstream gateway timeout; rolling back idempotency key and returning 502` : `Committed ledger entry and published order.confirmed event`],
    [18, "INFO", `Request completed; emitted span telemetry to collector`],
  ]

  return {
    records: {
      columns: [
        { key: "timestamp", label: "Timestamp", type: "timestamp" },
        { key: "level", label: "Level", type: "string" },
        { key: "service", label: "Service", type: "string" },
        { key: "message", label: "Message", type: "string" },
        { key: "trace_id", label: "Trace ID", type: "string" },
        { key: "span_id", label: "Span ID", type: "string" },
        { key: "correlation_mode", label: "Correlation", type: "string" },
      ],
      rows: entries.slice(0, limit).map(([offsetMs, level, message]) => [
        new Date(baseTs + offsetMs).toISOString(),
        level,
        service,
        message,
        traceId,
        spanId,
        request.mode,
      ]),
    },
  }
}

export function queryExtendedMockProvider(
  request: QueryRequest,
  seed: number,
  scenario: MockScenarioId,
): QueryResult | undefined {
  switch (request.providerId) {
    case "mock-prometheus-eu":
      return queryPrometheusEU(request, seed)
    case "mock-prometheus-gpu":
      return queryPrometheusGPU(request, seed)
    case "mock-tempo-payments":
      return request.traceId
        ? synthesizeTraceSpans(request, seed, scenario)
        : queryTempoPayments(request, seed)
    case "mock-postgres-analytics":
      return queryPostgresAnalytics(request, seed, scenario)
    case "mock-mysql-orders":
      return queryMySQLOrders(request, seed, scenario)
    case "mock-elasticsearch-search":
      return queryElasticsearch(request, seed, scenario)
    case "mock-mongodb-catalog":
      return queryMongoDB(request, seed, scenario)
    case "mock-clickhouse-events":
      return queryClickHouse(request, seed, scenario)
    case "mock-loki-prod":
      return queryLokiProd(request, seed, scenario)
    case "mock-pyroscope-profiles":
      return queryPyroscope(request, seed, scenario)
    case "mock-opencost-finops":
      return queryOpenCost(request, seed, scenario)
    case "mock-uptime-synthetics":
      return queryUptime(request, seed, scenario)
    case "mock-synthetic-lab":
      return querySyntheticLab(request, seed, scenario)
    default:
      return undefined
  }
}

export function metadataForExtendedMockProvider(
  providerId: string,
  options: {
    kind: "metrics" | "labels" | "values" | "series" | "metric_metadata"
    label?: string
    metric?: string
  },
): ProviderMetadata | undefined {
  if (options.kind === "metric_metadata" && options.metric) {
    return { values: [], metricInfo: resolveMetricInfo(options.metric) }
  }
  if (providerId === "mock-prometheus-eu") {
    if (options.kind === "metrics") {
      return {
        values: [
          "nginx_ingress_requests_total",
          "nginx_ingress_latency_seconds_bucket",
          "kafka_consumer_lag",
          "redis_hit_ratio",
          "http_requests_total",
          "up",
        ],
      }
    }
    if (options.kind === "labels") {
      return { values: ["pop", "region", "consumer_group", "cluster", "service"] }
    }
    if (options.kind === "values") {
      const map: Record<string, string[]> = {
        pop: ["dublin", "frankfurt", "london", "paris"],
        region: ["eu-west-1", "eu-west-2", "eu-west-3", "eu-central-1"],
        consumer_group: ["orders-enrichment", "billing-ledger", "fraud-scoring", "webhook-dispatch"],
        cluster: ["redis-session-eu", "redis-catalog-eu", "redis-ratelimit-eu"],
        service: ["edge-ingress", "checkout", "payments"],
      }
      return { values: map[options.label ?? ""] ?? [] }
    }
  }
  if (providerId === "mock-prometheus-gpu") {
    if (options.kind === "metrics") {
      return {
        values: [
          "vllm_time_to_first_token_seconds_bucket",
          "vllm_generation_tokens_total",
          "dcgm_gpu_utilization_ratio",
          "dcgm_gpu_memory_used_bytes",
          "dcgm_gpu_temp_celsius",
          "inference_queue_depth",
        ],
      }
    }
    if (options.kind === "labels") {
      return { values: ["model", "gpu_pool", "node", "gpu", "region"] }
    }
    if (options.kind === "values") {
      const map: Record<string, string[]> = {
        model: ["llama-3.3-70b-instruct", "qwen-2.5-coder-32b", "mistral-small-24b", "bge-reranker-v2"],
        gpu_pool: ["h100-sxm", "l40s"],
        node: ["gpu-node-01", "gpu-node-02", "gpu-node-03"],
        gpu: ["h100-0", "h100-1"],
        region: ["us-east", "eu-west"],
      }
      return { values: map[options.label ?? ""] ?? [] }
    }
  }
  if (providerId === "mock-tempo-payments") {
    if (options.kind === "labels") {
      return { values: ["service.name", "http.method", "http.status_code", "payment.gateway"] }
    }
    if (options.kind === "values") {
      const map: Record<string, string[]> = {
        "service.name": ["checkout-api", "payments-gateway", "fraud-engine", "ledger-service"],
        "http.method": ["GET", "POST"],
        "http.status_code": ["200", "400", "502", "504"],
        "payment.gateway": ["stripe", "adyen"],
      }
      return { values: map[options.label ?? ""] ?? [] }
    }
  }
  if (providerId === "mock-postgres-analytics") {
    if (options.kind === "metrics" || options.kind === "labels") {
      return { values: ["pg_stat_statements", "pg_stat_activity", "analytics.saas_cohorts"] }
    }
  }
  if (providerId === "mock-mysql-orders") {
    if (options.kind === "metrics" || options.kind === "labels") {
      return { values: ["orders_db.orders", "orders_db.inventory_stock", "billing_db.invoice_lines", "performance_schema.events_statements_summary_by_digest"] }
    }
  }
  if (providerId === "mock-elasticsearch-search") {
    if (options.kind === "metrics" || options.kind === "labels") {
      return { values: ["logs-checkout-*", "logs-payments-*", "search-catalog-v4", "traces-apm-*"] }
    }
  }
  if (providerId === "mock-mongodb-catalog") {
    if (options.kind === "metrics" || options.kind === "labels") {
      return { values: ["catalog.products", "catalog.inventory_snapshots", "sessions.active_carts", "events.clickstream_raw"] }
    }
  }
  if (providerId === "mock-clickhouse-events") {
    if (options.kind === "metrics" || options.kind === "labels") {
      return { values: ["telemetry.http_spans", "analytics.page_views", "billing.usage_meters", "ml.inference_logs"] }
    }
  }
  if (providerId === "mock-loki-prod") {
    if (options.kind === "labels") {
      return { values: ["env", "namespace", "service", "level"] }
    }
    if (options.kind === "values") {
      const map: Record<string, string[]> = {
        env: ["production", "staging"],
        namespace: ["checkout", "payments", "edge-ingress"],
        service: ["checkout-api", "payments-gateway", "api-gateway"],
        level: ["INFO", "WARN", "ERROR"],
      }
      return { values: map[options.label ?? ""] ?? [] }
    }
  }
  if (providerId === "mock-pyroscope-profiles") {
    if (options.kind === "metrics") {
      return {
        values: [
          "process_cpu:cpu:nanoseconds:cpu:nanoseconds",
          "memory:alloc_space:bytes:space:bytes",
          "goroutines:goroutine:count:goroutine:count",
        ],
      }
    }
    if (options.kind === "labels") {
      return { values: ["service_name", "version", "env"] }
    }
    if (options.kind === "values") {
      const map: Record<string, string[]> = {
        service_name: ["checkout-api", "payments-worker", "orders-api"],
        version: ["v2.8.0", "v2.8.1"],
        env: ["production", "staging"],
      }
      return { values: map[options.label ?? ""] ?? [] }
    }
  }
  return undefined
}

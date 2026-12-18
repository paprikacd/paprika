export type MockScenarioId =
  | "nominal"
  | "latency-spike"
  | "degraded-node"
  | "incident-outage"
  | "empty"

export type MockFaultMode =
  | "none"
  | "rate-limit-429"
  | "partial-failure"
  | "auth-401"
  | "timeout"

export type MockCatalogMode = "healthy" | "busy" | "forbidden" | "unavailable"

export interface MockQueryOverride {
  id: string
  /** Substring or regex pattern matched against the PromQL/TraceQL/record query string. */
  match: string
  enabled: boolean
  mode: "scale" | "constant" | "error"
  factor?: number
  constantValue?: number
  errorMessage?: string
}

export interface MockEngineConfig {
  scenario: MockScenarioId
  seed: number
  latencyMs: number
  jitterMs: number
  faultMode: MockFaultMode
  /** Fraction [0, 1] of queries that fail under partial-failure mode. */
  faultRate: number
  catalogMode: MockCatalogMode
  includeUnsupportedProvider: boolean
  /** Includes a degraded shared provider (state: "Error") that fails queries to test degraded-source UX. */
  includeDegradedProvider: boolean
  /** Optional provider IDs toggled off in the Mock Workbench to test missing/disabled sources. */
  disabledProviderIds: string[]
  overrides: MockQueryOverride[]
}

export interface MockTraceEntry {
  id: string
  timestamp: number
  operation:
    | "query"
    | "metadata"
    | "relatedLogs"
    | "workbench"
    | "list"
    | "get"
    | "save"
    | "saveChecked"
    | "validate"
    | "remove"
    | "providers"
    | "revisions"
    | "restore"
    | "savedQueries"
    | "starters"
    | "observe"
  providerId?: string
  query?: string
  kind?: string
  durationMs: number
  status: "ok" | "error" | "aborted"
  summary: string
  error?: string
  responsePreview?: unknown
}

export interface MockScenarioDescriptor {
  id: MockScenarioId
  label: string
  summary: string
}

export const MOCK_SCENARIOS: readonly MockScenarioDescriptor[] = [
  {
    id: "nominal",
    label: "Nominal Fleet",
    summary: "Healthy production traffic, normal latency and availability baselines.",
  },
  {
    id: "latency-spike",
    label: "Latency Spike",
    summary: "Mid-window p95/p99 latency surge (3x–4x) and elevated trace durations.",
  },
  {
    id: "degraded-node",
    label: "Degraded Node",
    summary: "High resource saturation (88%–97%) with rolling availability dips.",
  },
  {
    id: "incident-outage",
    label: "Incident Outage",
    summary: "Severe 5xx error storm, dropped throughput, and failing service checks.",
  },
  {
    id: "empty",
    label: "Empty Data",
    summary: "Zero series, traces, and records to test widget empty-state rendering.",
  },
] as const

export const DEFAULT_MOCK_CONFIG: MockEngineConfig = {
  scenario: "nominal",
  seed: 42,
  latencyMs: 35,
  jitterMs: 15,
  faultMode: "none",
  faultRate: 0.35,
  catalogMode: "healthy",
  includeUnsupportedProvider: false,
  includeDegradedProvider: true,
  disabledProviderIds: [],
  overrides: [],
}

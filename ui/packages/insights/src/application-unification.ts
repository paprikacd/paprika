import type { Dashboard, DashboardCoverage } from "./schema"
import type { AlertRule } from "./alerting"
import { alertRulesToChartEvents } from "./alerting"
import type { StoredEvent } from "./workspace-events"
import { sortStoredEvents } from "./workspace-events"
import type { VariableValues } from "./drilldown"

/** Canonical reference to a Paprika Kubernetes Application (`namespace/name`). */
export interface ApplicationRef {
  namespace: string
  name: string
}

export type ApplicationHealthState = "Healthy" | "Degraded" | "Progressing" | "Failed" | "Unknown"
export type ApplicationSyncState = "Synced" | "OutOfSync" | "Unknown"
export type LifecyclePhaseStatusState = "succeeded" | "running" | "blocked" | "failed" | "pending"

export interface ApplicationLifecyclePhase {
  id: "source" | "build" | "test" | "render" | "deploy" | "verify"
  label: string
  state: LifecyclePhaseStatusState
  duration: string
  detail: string
}

export interface ApplicationResourceItem {
  kind: "Deployment" | "Service" | "HorizontalPodAutoscaler" | "StatefulSet" | "Ingress" | "ConfigMap" | "PodDisruptionBudget"
  name: string
  namespace: string
  health: ApplicationHealthState
  syncStatus: ApplicationSyncState
  ready?: number
  total?: number
  message?: string
}

export interface ApplicationHealthCheck {
  name: string
  kind: "HTTP" | "CEL"
  target: string
  interval: string
  status: ApplicationHealthState
  latencyMs: number
  httpStatus?: number
  message: string
}

export interface ApplicationReleaseItem {
  name: string
  revision: string
  phase: "Complete" | "Canarying" | "Verifying" | "RolledBack" | "Superseded"
  pipeline: string
  target: string
  createdAt: string
  policiesPassed: number
  policiesTotal: number
  summary: string
}

export interface PaprikaApplicationSummary {
  namespace: string
  name: string
  project: string
  phase: string
  health: ApplicationHealthState
  sync: ApplicationSyncState
  outOfSync: number
  currentStage: string
  strategy: string
  revision: string
  releaseRef: string
  owner: string
  onCall: string
  tier: 1 | 2 | 3
  sourceType: "git" | "oci" | "helm"
  sourceRepo: string
  sourcePath: string
  cluster: string
  sloTarget: number
  sloActual: number
  lifecycle: ApplicationLifecyclePhase[]
  resources: ApplicationResourceItem[]
  healthChecks: ApplicationHealthCheck[]
  releases: ApplicationReleaseItem[]
}

export function formatApplicationRef(ref: ApplicationRef): string {
  return `${ref.namespace}/${ref.name}`
}

export function parseApplicationRef(value: string | undefined | null): ApplicationRef | undefined {
  if (!value) return undefined
  const trimmed = value.trim()
  const slash = trimmed.indexOf("/")
  if (slash <= 0 || slash >= trimmed.length - 1) return undefined
  const namespace = trimmed.slice(0, slash).trim()
  const name = trimmed.slice(slash + 1).trim()
  if (!namespace || !name) return undefined
  return { namespace, name }
}

export function sameApplicationRef(a?: ApplicationRef | null, b?: ApplicationRef | null): boolean {
  if (!a || !b) return false
  return a.namespace.toLowerCase() === b.namespace.toLowerCase() && a.name.toLowerCase() === b.name.toLowerCase()
}

/**
 * Evaluates whether a Dashboard's `covers` specification matches a Paprika Application.
 * Matches exact namespace/name, namespace wildcard, name wildcard, or empty wildcard object.
 */
export function dashboardMatchesApplication(
  dashboard: Pick<Dashboard, "covers">,
  app: ApplicationRef,
): boolean {
  const entries = dashboard.covers?.applications
  if (!entries || entries.length === 0) return false
  return entries.some((entry) => {
    const nsMatch = !entry.namespace || entry.namespace.toLowerCase() === app.namespace.toLowerCase()
    const nameMatch = !entry.name || entry.name.toLowerCase() === app.name.toLowerCase()
    return nsMatch && nameMatch
  })
}

/**
 * Resolves declared dashboard variables from `dashboard.covers.variables` for a given Application.
 */
export function resolveDashboardVariablesForApplication(
  dashboard: Pick<Dashboard, "covers" | "variables">,
  app: ApplicationRef,
): Record<string, string> {
  const result: Record<string, string> = {}
  const mapping = dashboard.covers?.variables
  if (mapping) {
    for (const [varName, sourceField] of Object.entries(mapping)) {
      result[varName] = sourceField === "namespace" ? app.namespace : app.name
    }
  }
  return result
}

/** Builds a query string using the official Insights `vars` JSON parameter (e.g. `vars=%7B%22service%22%3A%22payments%22%7D`). */
export function buildDashboardVariableSearch(variables: Record<string, string>): string {
  const entries = Object.entries(variables)
    .filter(([, value]) => Boolean(value))
    .sort(([left], [right]) => left.localeCompare(right))
  if (entries.length === 0) return ""
  const params = new URLSearchParams()
  params.set("vars", JSON.stringify(Object.fromEntries(entries)))
  return params.toString()
}

/**
 * Returns the Paprika Applications covered by a dashboard. If the dashboard currently has an
 * active variable value (e.g. `service = "payments"`), orders that active application first.
 */
export function resolveApplicationsForDashboard(
  dashboard: Pick<Dashboard, "covers" | "variables">,
  applications: readonly ApplicationRef[],
  variableValues?: VariableValues,
): ApplicationRef[] {
  const matched = applications.filter((app) => dashboardMatchesApplication(dashboard, app))
  if (matched.length <= 1 || !variableValues || !dashboard.covers?.variables) return matched

  const activeNameVar = Object.entries(dashboard.covers.variables).find(([, target]) => target === "name")?.[0]
  const activeNsVar = Object.entries(dashboard.covers.variables).find(([, target]) => target === "namespace")?.[0]
  const activeNameRaw = activeNameVar ? variableValues[activeNameVar] : undefined
  const activeNsRaw = activeNsVar ? variableValues[activeNsVar] : undefined
  const activeName = typeof activeNameRaw === "string" ? activeNameRaw : Array.isArray(activeNameRaw) ? activeNameRaw[0] : undefined
  const activeNs = typeof activeNsRaw === "string" ? activeNsRaw : Array.isArray(activeNsRaw) ? activeNsRaw[0] : undefined

  if (!activeName && !activeNs) return matched
  return [...matched].sort((a, b) => {
    const score = (item: ApplicationRef) =>
      (activeName && item.name.toLowerCase() === activeName.toLowerCase() ? 2 : 0) +
      (activeNs && item.namespace.toLowerCase() === activeNs.toLowerCase() ? 1 : 0)
    return score(b) - score(a)
  })
}

/** Returns true if an AlertRule is scoped to the given Paprika Application (explicit ref or matching service). */
export function alertRuleMatchesApplication(
  rule: Pick<AlertRule, "application" | "service">,
  app: ApplicationRef,
): boolean {
  if (rule.application) {
    return sameApplicationRef(rule.application, app)
  }
  if (!rule.service) return false
  return rule.service.trim().toLowerCase() === app.name.toLowerCase()
}

/** Returns true if a StoredEvent is scoped to the given Paprika Application (explicit ref or matching service). */
export function eventMatchesApplication(
  event: Pick<StoredEvent, "application" | "service">,
  app: ApplicationRef,
): boolean {
  if (event.application) {
    return sameApplicationRef(event.application, app)
  }
  if (!event.service) return false
  return event.service.trim().toLowerCase() === app.name.toLowerCase()
}

export interface BoundDashboardSummary {
  dashboard: Dashboard
  variables: Record<string, string>
  variableSearch: string
  summaryWidgetId: string
  summaryWidgetTitle: string
}

export interface ApplicationObservabilitySummary {
  application: ApplicationRef
  dashboards: BoundDashboardSummary[]
  alerts: AlertRule[]
  firingAlerts: AlertRule[]
  pendingAlerts: AlertRule[]
  silencedAlerts: AlertRule[]
  healthyAlerts: AlertRule[]
  events: StoredEvent[]
}

/**
 * Unifies dashboards, alert rules, and events for a single Paprika Application.
 * Combines explicit stored events with live firing alert events without duplicating entries.
 */
export function buildApplicationObservabilitySummary(
  app: ApplicationRef,
  dashboards: readonly Dashboard[],
  alertRules: readonly AlertRule[],
  events: readonly StoredEvent[],
): ApplicationObservabilitySummary {
  const matchedDashboards: BoundDashboardSummary[] = dashboards
    .filter((d) => dashboardMatchesApplication(d, app))
    .map((dashboard) => {
      const variables = resolveDashboardVariablesForApplication(dashboard, app)
      const explicitSummaryId = dashboard.covers?.summaryWidget
      const summaryWidget =
        (explicitSummaryId ? dashboard.widgets.find((w) => w.id === explicitSummaryId) : undefined) ??
        dashboard.widgets.find((w) => w.type === "timeseries") ??
        dashboard.widgets[0]
      return {
        dashboard,
        variables,
        variableSearch: buildDashboardVariableSearch(variables),
        summaryWidgetId: summaryWidget?.id ?? "",
        summaryWidgetTitle: summaryWidget?.title ?? dashboard.title,
      }
    })

  const matchedAlerts = alertRules.filter((rule) => alertRuleMatchesApplication(rule, app))
  const firingAlerts = matchedAlerts.filter((r) => r.enabled && r.state === "firing")
  const pendingAlerts = matchedAlerts.filter((r) => r.enabled && r.state === "pending")
  const silencedAlerts = matchedAlerts.filter((r) => r.state === "silenced")
  const healthyAlerts = matchedAlerts.filter((r) => r.enabled && r.state === "normal")

  const directEvents = events.filter((event) => eventMatchesApplication(event, app))
  const alertEvents = alertRulesToChartEvents(matchedAlerts)
  const dedup = new Map<string, StoredEvent>()
  for (const evt of [...directEvents, ...alertEvents]) {
    if (!dedup.has(evt.id)) dedup.set(evt.id, evt)
  }

  return {
    application: app,
    dashboards: matchedDashboards,
    alerts: matchedAlerts,
    firingAlerts,
    pendingAlerts,
    silencedAlerts,
    healthyAlerts,
    events: sortStoredEvents([...dedup.values()]),
  }
}

/**
 * Produces an updated Dashboard with `covers` extended to include `app` (and auto-maps a matching
 * `service` or `namespace` variable when present on the dashboard).
 */
export function attachApplicationCoverage(dashboard: Dashboard, app: ApplicationRef): Dashboard {
  if (dashboardMatchesApplication(dashboard, app)) return dashboard
  const existing = dashboard.covers
  const nextApplications = [
    ...(existing?.applications ?? []),
    { namespace: app.namespace, name: app.name },
  ].slice(0, 16)

  const nextVariables: Record<string, "namespace" | "name"> = { ...(existing?.variables ?? {}) }
  if (dashboard.variables) {
    for (const variable of dashboard.variables) {
      if (variable.name in nextVariables) continue
      if (variable.name === "service" || variable.name === "app" || variable.name === "application") {
        nextVariables[variable.name] = "name"
      } else if (variable.name === "namespace") {
        nextVariables[variable.name] = "namespace"
      }
    }
  }

  const summaryWidget =
    existing?.summaryWidget ??
    dashboard.widgets.find((w) => w.type === "timeseries")?.id ??
    dashboard.widgets[0]?.id

  const covers: DashboardCoverage = {
    applications: nextApplications,
    ...(Object.keys(nextVariables).length > 0 ? { variables: nextVariables } : {}),
    ...(summaryWidget ? { summaryWidget } : {}),
  }

  return {
    ...dashboard,
    covers,
  }
}

/**
 * Seeded Paprika Fleet Applications matching the workspace's seeded telemetry, alerts, and events.
 */
export function createSeededPaprikaApplications(nowMs = Date.now()): PaprikaApplicationSummary[] {
  const min = 60_000
  const iso = (offsetMinutes: number) => new Date(nowMs - offsetMinutes * min).toISOString()

  return [
    {
      namespace: "paprika-prod",
      name: "payments",
      project: "commerce-core",
      phase: "Degraded",
      health: "Degraded",
      sync: "Synced",
      outOfSync: 0,
      currentStage: "prod-us-east",
      strategy: "Canary · 25%",
      revision: "a4f92c8",
      releaseRef: "payments-r482",
      owner: "team-payments",
      onCall: "#oncall-payments",
      tier: 1,
      sourceType: "git",
      sourceRepo: "github.com/paprikacd/commerce-platform",
      sourcePath: "deploy/payments/overlays/prod",
      cluster: "vke-prod-us-east",
      sloTarget: 99.9,
      sloActual: 99.64,
      lifecycle: [
        { id: "source", label: "Source", state: "succeeded", duration: "4s", detail: "git a4f92c8 fetched" },
        { id: "build", label: "Build", state: "succeeded", duration: "1m 18s", detail: "ghcr.io/paprika/payments:v4.12.1" },
        { id: "test", label: "Test", state: "succeeded", duration: "42s", detail: "184 integration specs passed" },
        { id: "render", label: "Render", state: "succeeded", duration: "3s", detail: "14 manifests rendered" },
        { id: "deploy", label: "Deploy", state: "succeeded", duration: "28s", detail: "Canary weight held at 25%" },
        { id: "verify", label: "Verify", state: "failed", duration: "14m", detail: "P95 latency 83.4ms > 75ms SLO" },
      ],
      resources: [
        { kind: "Deployment", name: "payments-api", namespace: "paprika-prod", health: "Degraded", syncStatus: "Synced", ready: 6, total: 8, message: "2 canary pods reporting elevated DB pool wait" },
        { kind: "Service", name: "payments-api", namespace: "paprika-prod", health: "Healthy", syncStatus: "Synced", message: "ClusterIP 10.96.44.18 active" },
        { kind: "HorizontalPodAutoscaler", name: "payments-api-hpa", namespace: "paprika-prod", health: "Progressing", syncStatus: "Synced", ready: 8, total: 12, message: "Scaling up on P95 latency metric" },
        { kind: "PodDisruptionBudget", name: "payments-pdb", namespace: "paprika-prod", health: "Healthy", syncStatus: "Synced", message: "minAvailable: 4 satisfied" },
        { kind: "ConfigMap", name: "payments-pool-config", namespace: "paprika-prod", health: "Healthy", syncStatus: "Synced", message: "max_connections=120" },
      ],
      healthChecks: [
        { name: "payments-ledger-ready", kind: "HTTP", target: "GET https://payments.internal/healthz/ledger", interval: "15s", status: "Degraded", latencyMs: 148, httpStatus: 200, message: "Responding slowly (>100ms threshold) during pool contention" },
        { name: "payments-canary-error-budget", kind: "CEL", target: "metrics.p95_latency_ms <= 75.0 && metrics.error_rate < 0.005", interval: "30s", status: "Degraded", latencyMs: 12, message: "Expression evaluated false: p95_latency_ms=83.4" },
      ],
      releases: [
        { name: "payments-r482", revision: "a4f92c8", phase: "Canarying", pipeline: "prod-canary", target: "prod-us-east", createdAt: iso(34), policiesPassed: 4, policiesTotal: 5, summary: "Connection pool statement timeout update (held at 25%)" },
        { name: "payments-r481", revision: "9c10be1", phase: "Complete", pipeline: "prod-canary", target: "prod-us-east", createdAt: iso(380), policiesPassed: 5, policiesTotal: 5, summary: "Stripe idempotency key backoff improvement" },
        { name: "payments-r480", revision: "7e84aa3", phase: "Superseded", pipeline: "prod-canary", target: "prod-us-east", createdAt: iso(1520), policiesPassed: 5, policiesTotal: 5, summary: "Upgrade Go runtime to 1.24.2" },
      ],
    },
    {
      namespace: "paprika-prod",
      name: "checkout",
      project: "commerce-core",
      phase: "Healthy",
      health: "Healthy",
      sync: "Synced",
      outOfSync: 0,
      currentStage: "prod-us-east",
      strategy: "Rolling · Auto",
      revision: "e72d410",
      releaseRef: "checkout-r319",
      owner: "team-checkout",
      onCall: "#oncall-checkout",
      tier: 1,
      sourceType: "git",
      sourceRepo: "github.com/paprikacd/commerce-platform",
      sourcePath: "deploy/checkout/overlays/prod",
      cluster: "vke-prod-us-east",
      sloTarget: 99.5,
      sloActual: 99.81,
      lifecycle: [
        { id: "source", label: "Source", state: "succeeded", duration: "3s", detail: "git e72d410 fetched" },
        { id: "build", label: "Build", state: "succeeded", duration: "54s", detail: "ghcr.io/paprika/checkout:v2.18.4" },
        { id: "test", label: "Test", state: "succeeded", duration: "31s", detail: "All 112 checkout specs passed" },
        { id: "render", label: "Render", state: "succeeded", duration: "2s", detail: "11 manifests rendered" },
        { id: "deploy", label: "Deploy", state: "succeeded", duration: "22s", detail: "10/10 replicas rolled out" },
        { id: "verify", label: "Verify", state: "succeeded", duration: "5m", detail: "Availability 99.81% >= 99.5%" },
      ],
      resources: [
        { kind: "Deployment", name: "checkout-web", namespace: "paprika-prod", health: "Healthy", syncStatus: "Synced", ready: 10, total: 10, message: "All replicas available" },
        { kind: "Service", name: "checkout-web", namespace: "paprika-prod", health: "Healthy", syncStatus: "Synced", message: "ClusterIP 10.96.18.9 active" },
        { kind: "Ingress", name: "checkout-edge", namespace: "paprika-prod", health: "Healthy", syncStatus: "Synced", message: "TLS valid · checkout.paprika.dev" },
        { kind: "HorizontalPodAutoscaler", name: "checkout-hpa", namespace: "paprika-prod", health: "Healthy", syncStatus: "Synced", ready: 10, total: 24, message: "CPU 48% / 70% target" },
      ],
      healthChecks: [
        { name: "checkout-cart-probe", kind: "HTTP", target: "GET https://checkout.internal/readyz", interval: "30s", status: "Healthy", latencyMs: 24, httpStatus: 200, message: "Cart & session store reachable" },
        { name: "checkout-slo-gate", kind: "CEL", target: "metrics.availability_pct >= 99.5", interval: "30s", status: "Healthy", latencyMs: 9, message: "Availability 99.81% within SLO" },
      ],
      releases: [
        { name: "checkout-r319", revision: "e72d410", phase: "Complete", pipeline: "prod-rolling", target: "prod-us-east", createdAt: iso(44), policiesPassed: 6, policiesTotal: 6, summary: "Deploy checkout v2.18.4 with Apple Pay express button" },
        { name: "checkout-r318", revision: "b81f02d", phase: "Superseded", pipeline: "prod-rolling", target: "prod-us-east", createdAt: iso(940), policiesPassed: 6, policiesTotal: 6, summary: "Reduce bundle chunk preload overhead" },
      ],
    },
    {
      namespace: "paprika-prod",
      name: "api-gateway",
      project: "platform-edge",
      phase: "Healthy",
      health: "Healthy",
      sync: "Synced",
      outOfSync: 0,
      currentStage: "prod-global",
      strategy: "Blue-Green",
      revision: "3f8c901",
      releaseRef: "api-gateway-r611",
      owner: "team-edge",
      onCall: "#oncall-edge",
      tier: 1,
      sourceType: "oci",
      sourceRepo: "oci://ghcr.io/paprikacd/charts/api-gateway",
      sourcePath: "v3.9.0",
      cluster: "vke-prod-us-east",
      sloTarget: 99.95,
      sloActual: 99.97,
      lifecycle: [
        { id: "source", label: "Source", state: "succeeded", duration: "2s", detail: "OCI chart v3.9.0 verified" },
        { id: "build", label: "Build", state: "succeeded", duration: "19s", detail: "Envoy filter config signed" },
        { id: "test", label: "Test", state: "succeeded", duration: "27s", detail: "Route table contract tests passed" },
        { id: "render", label: "Render", state: "succeeded", duration: "2s", detail: "9 manifests rendered" },
        { id: "deploy", label: "Deploy", state: "succeeded", duration: "18s", detail: "HPA floor raised to 12 pods" },
        { id: "verify", label: "Verify", state: "succeeded", duration: "3m", detail: "0 upstream 502s observed" },
      ],
      resources: [
        { kind: "Deployment", name: "api-gateway-envoy", namespace: "paprika-prod", health: "Healthy", syncStatus: "Synced", ready: 12, total: 12, message: "HPA floor 12 pods healthy" },
        { kind: "Service", name: "api-gateway-lb", namespace: "paprika-prod", health: "Healthy", syncStatus: "Synced", message: "External LB 198.51.100.42 ready" },
        { kind: "HorizontalPodAutoscaler", name: "api-gateway-hpa", namespace: "paprika-prod", health: "Healthy", syncStatus: "Synced", ready: 12, total: 32, message: "minReplicas=12 applied" },
      ],
      healthChecks: [
        { name: "edge-tls-handshake", kind: "HTTP", target: "GET https://api.paprika.dev/healthz", interval: "15s", status: "Healthy", latencyMs: 11, httpStatus: 200, message: "Edge TLS + upstream mesh healthy" },
      ],
      releases: [
        { name: "api-gateway-r611", revision: "3f8c901", phase: "Complete", pipeline: "edge-bluegreen", target: "prod-global", createdAt: iso(8), policiesPassed: 4, policiesTotal: 4, summary: "HPA floor raised to 12 pods ahead of peak traffic" },
        { name: "api-gateway-r610", revision: "1d2b7f4", phase: "Superseded", pipeline: "edge-bluegreen", target: "prod-global", createdAt: iso(1120), policiesPassed: 4, policiesTotal: 4, summary: "Enable HTTP/3 QUIC listener" },
      ],
    },
    {
      namespace: "ml-platform",
      name: "vllm-inference",
      project: "ai-serving",
      phase: "Progressing",
      health: "Progressing",
      sync: "OutOfSync",
      outOfSync: 1,
      currentStage: "gpu-pool-a",
      strategy: "Canary · GPU",
      revision: "c91e5b2",
      releaseRef: "vllm-inference-r108",
      owner: "team-ml-platform",
      onCall: "#oncall-ml",
      tier: 2,
      sourceType: "helm",
      sourceRepo: "github.com/paprikacd/ml-serving",
      sourcePath: "charts/vllm-h100",
      cluster: "vke-gpu-us-west",
      sloTarget: 99.0,
      sloActual: 99.12,
      lifecycle: [
        { id: "source", label: "Source", state: "succeeded", duration: "5s", detail: "git c91e5b2 fetched" },
        { id: "build", label: "Build", state: "succeeded", duration: "2m 11s", detail: "vllm-engine:0.8.2-cuda12.4" },
        { id: "test", label: "Test", state: "succeeded", duration: "1m 04s", detail: "KV-cache benchmark passed" },
        { id: "render", label: "Render", state: "succeeded", duration: "3s", detail: "8 manifests rendered" },
        { id: "deploy", label: "Deploy", state: "running", duration: "3m 10s", detail: "Warming KV cache on replica 4/4" },
        { id: "verify", label: "Verify", state: "pending", duration: "", detail: "TTFT P95 alert pending (468.2ms > 450ms)" },
      ],
      resources: [
        { kind: "StatefulSet", name: "vllm-llama33-70b", namespace: "ml-platform", health: "Progressing", syncStatus: "OutOfSync", ready: 3, total: 4, message: "Pod vllm-llama33-70b-3 loading tensor weights" },
        { kind: "Service", name: "vllm-inference", namespace: "ml-platform", health: "Healthy", syncStatus: "Synced", message: "3/4 H100 endpoints active" },
        { kind: "ConfigMap", name: "vllm-router-config", namespace: "ml-platform", health: "Healthy", syncStatus: "Synced", message: "max_num_seqs=128" },
      ],
      healthChecks: [
        { name: "vllm-tokenize-health", kind: "HTTP", target: "GET http://vllm-inference.ml-platform:8000/health", interval: "30s", status: "Healthy", latencyMs: 38, httpStatus: 200, message: "3 H100 shards serving requests" },
        { name: "ttft-latency-budget", kind: "CEL", target: "metrics.ttft_p95_ms <= 450.0", interval: "30s", status: "Progressing", latencyMs: 14, message: "Pending 3m window: observed 468.2ms during shard warm-up" },
      ],
      releases: [
        { name: "vllm-inference-r108", revision: "c91e5b2", phase: "Verifying", pipeline: "gpu-canary", target: "gpu-pool-a", createdAt: iso(12), policiesPassed: 3, policiesTotal: 3, summary: "Enable chunked prefill for Llama 3.3 70B" },
        { name: "vllm-inference-r107", revision: "80ac3f9", phase: "Complete", pipeline: "gpu-canary", target: "gpu-pool-a", createdAt: iso(2140), policiesPassed: 3, policiesTotal: 3, summary: "Increase prefix-cache memory fraction to 0.90" },
      ],
    },
    {
      namespace: "data-infra",
      name: "postgres-primary",
      project: "data-platform",
      phase: "Healthy",
      health: "Healthy",
      sync: "Synced",
      outOfSync: 0,
      currentStage: "prod-db-primary",
      strategy: "Stateful · Manual",
      revision: "51b09e7",
      releaseRef: "postgres-primary-r094",
      owner: "team-data-infra",
      onCall: "#oncall-dba",
      tier: 1,
      sourceType: "helm",
      sourceRepo: "github.com/paprikacd/data-clusters",
      sourcePath: "charts/cnpg-primary",
      cluster: "vke-prod-us-east",
      sloTarget: 99.99,
      sloActual: 99.99,
      lifecycle: [
        { id: "source", label: "Source", state: "succeeded", duration: "2s", detail: "git 51b09e7 fetched" },
        { id: "build", label: "Build", state: "succeeded", duration: "12s", detail: "CNPG cluster spec validated" },
        { id: "test", label: "Test", state: "succeeded", duration: "18s", detail: "WAL archive dry-run passed" },
        { id: "render", label: "Render", state: "succeeded", duration: "2s", detail: "7 manifests rendered" },
        { id: "deploy", label: "Deploy", state: "succeeded", duration: "15s", detail: "Primary + 2 sync standbys healthy" },
        { id: "verify", label: "Verify", state: "succeeded", duration: "2m", detail: "Replication lag < 4ms" },
      ],
      resources: [
        { kind: "StatefulSet", name: "postgres-primary-cnpg", namespace: "data-infra", health: "Healthy", syncStatus: "Synced", ready: 3, total: 3, message: "1 primary + 2 streaming replicas" },
        { kind: "Service", name: "postgres-rw", namespace: "data-infra", health: "Healthy", syncStatus: "Synced", message: "Primary endpoint bound to pod-0" },
        { kind: "PodDisruptionBudget", name: "postgres-pdb", namespace: "data-infra", health: "Healthy", syncStatus: "Synced", message: "Zero voluntary disruption" },
      ],
      healthChecks: [
        { name: "pg-isready-rw", kind: "HTTP", target: "GET http://postgres-exporter.data-infra:9187/health", interval: "15s", status: "Healthy", latencyMs: 7, httpStatus: 200, message: "Accepting read/write connections" },
      ],
      releases: [
        { name: "postgres-primary-r094", revision: "51b09e7", phase: "Complete", pipeline: "stateful-manual", target: "prod-db-primary", createdAt: iso(190), policiesPassed: 5, policiesTotal: 5, summary: "Tune autovacuum_cost_limit for analytics partitions" },
      ],
    },
    {
      namespace: "security-core",
      name: "auth-service",
      project: "security-trust",
      phase: "Failed",
      health: "Failed",
      sync: "OutOfSync",
      outOfSync: 2,
      currentStage: "prod-global",
      strategy: "Blue-Green · Gate",
      revision: "f801a9c",
      releaseRef: "auth-service-r274",
      owner: "team-security",
      onCall: "#oncall-security",
      tier: 1,
      sourceType: "git",
      sourceRepo: "github.com/paprikacd/identity-platform",
      sourcePath: "deploy/auth-service/overlays/prod",
      cluster: "vke-prod-us-east",
      sloTarget: 99.99,
      sloActual: 95.18,
      lifecycle: [
        { id: "source", label: "Source", state: "succeeded", duration: "2s", detail: "git f801a9c fetched" },
        { id: "build", label: "Build", state: "succeeded", duration: "47s", detail: "ghcr.io/paprika/auth-service:v6.4.0" },
        { id: "test", label: "Test", state: "succeeded", duration: "36s", detail: "OIDC conformance suite passed" },
        { id: "render", label: "Render", state: "succeeded", duration: "2s", detail: "10 manifests rendered" },
        { id: "deploy", label: "Deploy", state: "failed", duration: "1m 42s", detail: "JWKS ConfigMap drift across 2 pods" },
        { id: "verify", label: "Verify", state: "blocked", duration: "", detail: "Blocked by 4.82% token verification 5xx" },
      ],
      resources: [
        { kind: "Deployment", name: "auth-service", namespace: "security-core", health: "Failed", syncStatus: "OutOfSync", ready: 4, total: 6, message: "2 pods failing JWKS key-id signature lookup" },
        { kind: "Service", name: "auth-service", namespace: "security-core", health: "Healthy", syncStatus: "Synced", message: "ClusterIP 10.96.8.14 active" },
        { kind: "ConfigMap", name: "auth-jwks-keys", namespace: "security-core", health: "Degraded", syncStatus: "OutOfSync", message: "Live key rotation differs from rendered manifest" },
        { kind: "PodDisruptionBudget", name: "auth-pdb", namespace: "security-core", health: "Healthy", syncStatus: "Synced", message: "minAvailable: 4 enforced" },
      ],
      healthChecks: [
        { name: "oidc-well-known", kind: "HTTP", target: "GET https://auth.internal/.well-known/jwks.json", interval: "15s", status: "Failed", latencyMs: 312, httpStatus: 503, message: "Keyset signature mismatch on rotated kid=2026-12-b" },
        { name: "auth-5xx-gate", kind: "CEL", target: "metrics.error_rate_pct <= 1.5", interval: "15s", status: "Failed", latencyMs: 8, message: "Expression evaluated false: error_rate_pct=4.82" },
      ],
      releases: [
        { name: "auth-service-r274", revision: "f801a9c", phase: "RolledBack", pipeline: "security-bluegreen", target: "prod-global", createdAt: iso(15), policiesPassed: 4, policiesTotal: 6, summary: "Rotate OIDC RSA-4096 signing keyset (rollback in progress)" },
        { name: "auth-service-r273", revision: "9d42e10", phase: "Complete", pipeline: "security-bluegreen", target: "prod-global", createdAt: iso(1840), policiesPassed: 6, policiesTotal: 6, summary: "Enforce PKCE S256 for browser OAuth clients" },
      ],
    },
    {
      namespace: "paprika-prod",
      name: "orders-worker",
      project: "commerce-core",
      phase: "Degraded",
      health: "Degraded",
      sync: "OutOfSync",
      outOfSync: 1,
      currentStage: "prod-us-east",
      strategy: "Rolling · Manual",
      revision: "7b21d0e",
      releaseRef: "orders-worker-r192",
      owner: "team-commerce",
      onCall: "#oncall-commerce",
      tier: 2,
      sourceType: "git",
      sourceRepo: "github.com/paprikacd/commerce-platform",
      sourcePath: "deploy/orders-worker/overlays/prod",
      cluster: "vke-prod-us-east",
      sloTarget: 99.5,
      sloActual: 98.74,
      lifecycle: [
        { id: "source", label: "Source", state: "succeeded", duration: "3s", detail: "git 7b21d0e fetched" },
        { id: "build", label: "Build", state: "succeeded", duration: "1m 02s", detail: "ghcr.io/paprika/orders-worker:v3.7.2" },
        { id: "test", label: "Test", state: "succeeded", duration: "45s", detail: "Fulfillment saga tests passed" },
        { id: "render", label: "Render", state: "succeeded", duration: "2s", detail: "8 manifests rendered" },
        { id: "deploy", label: "Deploy", state: "succeeded", duration: "31s", detail: "1 pod OOMKilled under batch spike" },
        { id: "verify", label: "Verify", state: "failed", duration: "19m", detail: "DLQ depth 146 msgs > 100 threshold" },
      ],
      resources: [
        { kind: "Deployment", name: "orders-worker", namespace: "paprika-prod", health: "Degraded", syncStatus: "OutOfSync", ready: 5, total: 6, message: "worker-3 restarted (OOMKilled · memory limit 1Gi)" },
        { kind: "HorizontalPodAutoscaler", name: "orders-worker-hpa", namespace: "paprika-prod", health: "Progressing", syncStatus: "Synced", ready: 6, total: 16, message: "Scaling on Kafka lag custom metric" },
        { kind: "ConfigMap", name: "orders-consumer-cfg", namespace: "paprika-prod", health: "Healthy", syncStatus: "Synced", message: "max_poll_records=250" },
      ],
      healthChecks: [
        { name: "orders-consumer-heartbeat", kind: "HTTP", target: "GET http://orders-worker.paprika-prod:8080/healthz", interval: "30s", status: "Degraded", latencyMs: 64, httpStatus: 200, message: "Consumer group rebalancing after worker-3 restart" },
        { name: "orders-dlq-budget", kind: "CEL", target: "metrics.dlq_messages <= 100", interval: "30s", status: "Degraded", latencyMs: 11, message: "DLQ backlog at 146 messages" },
      ],
      releases: [
        { name: "orders-worker-r192", revision: "7b21d0e", phase: "Verifying", pipeline: "prod-rolling", target: "prod-us-east", createdAt: iso(29), policiesPassed: 4, policiesTotal: 5, summary: "Increase fulfillment batch size for flash sale throughput" },
        { name: "orders-worker-r191", revision: "4e19ca8", phase: "Complete", pipeline: "prod-rolling", target: "prod-us-east", createdAt: iso(980), policiesPassed: 5, policiesTotal: 5, summary: "Add idempotent shipment label retry" },
      ],
    },
    {
      namespace: "paprika-prod",
      name: "inventory-sync",
      project: "commerce-core",
      phase: "Healthy",
      health: "Healthy",
      sync: "Synced",
      outOfSync: 0,
      currentStage: "prod-us-east",
      strategy: "Rolling · Auto",
      revision: "2d8e41b",
      releaseRef: "inventory-sync-r145",
      owner: "team-commerce",
      onCall: "#oncall-commerce",
      tier: 3,
      sourceType: "git",
      sourceRepo: "github.com/paprikacd/commerce-platform",
      sourcePath: "deploy/inventory-sync/overlays/prod",
      cluster: "vke-prod-us-east",
      sloTarget: 99.0,
      sloActual: 99.92,
      lifecycle: [
        { id: "source", label: "Source", state: "succeeded", duration: "2s", detail: "git 2d8e41b fetched" },
        { id: "build", label: "Build", state: "succeeded", duration: "38s", detail: "ghcr.io/paprika/inventory-sync:v1.14.0" },
        { id: "test", label: "Test", state: "succeeded", duration: "22s", detail: "ERP delta replay specs passed" },
        { id: "render", label: "Render", state: "succeeded", duration: "2s", detail: "6 manifests rendered" },
        { id: "deploy", label: "Deploy", state: "succeeded", duration: "19s", detail: "4/4 sync workers ready" },
        { id: "verify", label: "Verify", state: "succeeded", duration: "3m", detail: "1.42M SKUs reconciled with zero drift" },
      ],
      resources: [
        { kind: "Deployment", name: "inventory-sync", namespace: "paprika-prod", health: "Healthy", syncStatus: "Synced", ready: 4, total: 4, message: "All ERP delta workers healthy" },
        { kind: "Service", name: "inventory-sync", namespace: "paprika-prod", health: "Healthy", syncStatus: "Synced", message: "Metrics endpoint active" },
      ],
      healthChecks: [
        { name: "erp-delta-freshness", kind: "HTTP", target: "GET http://inventory-sync.paprika-prod:8080/readyz", interval: "60s", status: "Healthy", latencyMs: 18, httpStatus: 200, message: "Last warehouse delta 42s ago" },
      ],
      releases: [
        { name: "inventory-sync-r145", revision: "2d8e41b", phase: "Complete", pipeline: "prod-rolling", target: "prod-us-east", createdAt: iso(112), policiesPassed: 4, policiesTotal: 4, summary: "Parallelize multi-warehouse SKU checksum reconciliation" },
      ],
    },
    {
      namespace: "data-infra",
      name: "clickhouse-analytics",
      project: "data-platform",
      phase: "Degraded",
      health: "Degraded",
      sync: "Synced",
      outOfSync: 0,
      currentStage: "prod-analytics",
      strategy: "Stateful · Manual",
      revision: "6a30cf4",
      releaseRef: "clickhouse-analytics-r067",
      owner: "team-data-infra",
      onCall: "#oncall-dba",
      tier: 2,
      sourceType: "helm",
      sourceRepo: "github.com/paprikacd/data-clusters",
      sourcePath: "charts/clickhouse-sharded",
      cluster: "vke-prod-us-east",
      sloTarget: 99.5,
      sloActual: 99.18,
      lifecycle: [
        { id: "source", label: "Source", state: "succeeded", duration: "3s", detail: "git 6a30cf4 fetched" },
        { id: "build", label: "Build", state: "succeeded", duration: "18s", detail: "MergeTree storage profiles validated" },
        { id: "test", label: "Test", state: "succeeded", duration: "29s", detail: "Shard quorum check passed" },
        { id: "render", label: "Render", state: "succeeded", duration: "2s", detail: "12 manifests rendered" },
        { id: "deploy", label: "Deploy", state: "succeeded", duration: "40s", detail: "6/6 shard pods running" },
        { id: "verify", label: "Verify", state: "failed", duration: "24m", detail: "Active parts 412 > 300 merge threshold" },
      ],
      resources: [
        { kind: "StatefulSet", name: "clickhouse-shard-01", namespace: "data-infra", health: "Healthy", syncStatus: "Synced", ready: 3, total: 3, message: "Replicas in sync" },
        { kind: "StatefulSet", name: "clickhouse-shard-02", namespace: "data-infra", health: "Degraded", syncStatus: "Synced", ready: 3, total: 3, message: "Background merge queue saturated (412 parts)" },
        { kind: "Service", name: "clickhouse-http", namespace: "data-infra", health: "Healthy", syncStatus: "Synced", message: "HTTP 8123 / Native 9000 active" },
      ],
      healthChecks: [
        { name: "clickhouse-ping", kind: "HTTP", target: "GET http://clickhouse-http.data-infra:8123/ping", interval: "15s", status: "Healthy", latencyMs: 14, httpStatus: 200, message: "Ok." },
        { name: "mergetree-parts-budget", kind: "CEL", target: "metrics.max_parts_per_partition <= 300", interval: "30s", status: "Degraded", latencyMs: 9, message: "Shard-02 events partition at 412 active parts" },
      ],
      releases: [
        { name: "clickhouse-analytics-r067", revision: "6a30cf4", phase: "Complete", pipeline: "stateful-manual", target: "prod-analytics", createdAt: iso(260), policiesPassed: 5, policiesTotal: 5, summary: "Upgrade ClickHouse 25.3 LTS and increase background_pool_size" },
      ],
    },
    {
      namespace: "data-infra",
      name: "kafka-ingest",
      project: "data-platform",
      phase: "Progressing",
      health: "Progressing",
      sync: "Synced",
      outOfSync: 0,
      currentStage: "prod-streaming",
      strategy: "Stateful · Canary",
      revision: "1c77ea5",
      releaseRef: "kafka-ingest-r118",
      owner: "team-data-infra",
      onCall: "#oncall-dba",
      tier: 1,
      sourceType: "helm",
      sourceRepo: "github.com/paprikacd/data-clusters",
      sourcePath: "charts/strimzi-kafka",
      cluster: "vke-prod-us-east",
      sloTarget: 99.95,
      sloActual: 99.94,
      lifecycle: [
        { id: "source", label: "Source", state: "succeeded", duration: "2s", detail: "git 1c77ea5 fetched" },
        { id: "build", label: "Build", state: "succeeded", duration: "14s", detail: "Topic CRD diffs validated" },
        { id: "test", label: "Test", state: "succeeded", duration: "24s", detail: "ISR safety checks passed" },
        { id: "render", label: "Render", state: "succeeded", duration: "2s", detail: "11 manifests rendered" },
        { id: "deploy", label: "Deploy", state: "running", duration: "9m 15s", detail: "Reassigning 48 partitions across 6 brokers" },
        { id: "verify", label: "Verify", state: "pending", duration: "", detail: "Consumer lag pending check (28.4k > 25k)" },
      ],
      resources: [
        { kind: "StatefulSet", name: "kafka-ingest-broker", namespace: "data-infra", health: "Progressing", syncStatus: "Synced", ready: 6, total: 6, message: "Throttled partition reassignment 78% complete" },
        { kind: "Service", name: "kafka-ingest-bootstrap", namespace: "data-infra", health: "Healthy", syncStatus: "Synced", message: "Bootstrap port 9092 healthy" },
        { kind: "PodDisruptionBudget", name: "kafka-ingest-pdb", namespace: "data-infra", health: "Healthy", syncStatus: "Synced", message: "maxUnavailable: 1 enforced" },
      ],
      healthChecks: [
        { name: "kafka-under-replicated", kind: "CEL", target: "metrics.under_replicated_partitions == 0", interval: "15s", status: "Progressing", latencyMs: 12, message: "2 partitions syncing during expansion" },
      ],
      releases: [
        { name: "kafka-ingest-r118", revision: "1c77ea5", phase: "Verifying", pipeline: "stateful-canary", target: "prod-streaming", createdAt: iso(37), policiesPassed: 5, policiesTotal: 5, summary: "Expand orders.v2 from 32 to 48 partitions" },
      ],
    },
    {
      namespace: "ml-platform",
      name: "embedding-router",
      project: "ai-serving",
      phase: "Healthy",
      health: "Healthy",
      sync: "Synced",
      outOfSync: 0,
      currentStage: "gpu-pool-b",
      strategy: "Canary · GPU",
      revision: "49ab8d3",
      releaseRef: "embedding-router-r083",
      owner: "team-ml-platform",
      onCall: "#oncall-ml",
      tier: 2,
      sourceType: "oci",
      sourceRepo: "oci://ghcr.io/paprikacd/charts/embedding-router",
      sourcePath: "v2.4.1",
      cluster: "vke-gpu-us-west",
      sloTarget: 99.5,
      sloActual: 99.89,
      lifecycle: [
        { id: "source", label: "Source", state: "succeeded", duration: "2s", detail: "OCI chart v2.4.1 verified" },
        { id: "build", label: "Build", state: "succeeded", duration: "1m 32s", detail: "BGE-M3 FP8 TRT engine built" },
        { id: "test", label: "Test", state: "succeeded", duration: "48s", detail: "Cosine recall regression < 0.001" },
        { id: "render", label: "Render", state: "succeeded", duration: "2s", detail: "7 manifests rendered" },
        { id: "deploy", label: "Deploy", state: "succeeded", duration: "44s", detail: "6/6 L40S replicas active" },
        { id: "verify", label: "Verify", state: "succeeded", duration: "4m", detail: "P95 latency dropped 28% (19ms)" },
      ],
      resources: [
        { kind: "Deployment", name: "embedding-router", namespace: "ml-platform", health: "Healthy", syncStatus: "Synced", ready: 6, total: 6, message: "BGE-M3 FP8 serving 14.2k vec/s" },
        { kind: "Service", name: "embedding-router", namespace: "ml-platform", health: "Healthy", syncStatus: "Synced", message: "gRPC 50051 active" },
      ],
      healthChecks: [
        { name: "embedding-vector-probe", kind: "HTTP", target: "GET http://embedding-router.ml-platform:8080/healthz", interval: "30s", status: "Healthy", latencyMs: 19, httpStatus: 200, message: "All 6 L40S shards healthy" },
      ],
      releases: [
        { name: "embedding-router-r083", revision: "49ab8d3", phase: "Complete", pipeline: "gpu-canary", target: "gpu-pool-b", createdAt: iso(64), policiesPassed: 4, policiesTotal: 4, summary: "Roll out FP8 quantized BGE-M3 weights" },
      ],
    },
    {
      namespace: "ml-platform",
      name: "feature-store",
      project: "ai-serving",
      phase: "Healthy",
      health: "Healthy",
      sync: "Synced",
      outOfSync: 0,
      currentStage: "prod-us-west",
      strategy: "Rolling · Auto",
      revision: "d53c11a",
      releaseRef: "feature-store-r209",
      owner: "team-ml-platform",
      onCall: "#oncall-ml",
      tier: 2,
      sourceType: "git",
      sourceRepo: "github.com/paprikacd/ml-serving",
      sourcePath: "deploy/feature-store/overlays/prod",
      cluster: "vke-gpu-us-west",
      sloTarget: 99.9,
      sloActual: 99.96,
      lifecycle: [
        { id: "source", label: "Source", state: "succeeded", duration: "2s", detail: "git d53c11a fetched" },
        { id: "build", label: "Build", state: "succeeded", duration: "41s", detail: "feast-online-server:v1.9.3" },
        { id: "test", label: "Test", state: "succeeded", duration: "29s", detail: "Feature parity tests passed" },
        { id: "render", label: "Render", state: "succeeded", duration: "2s", detail: "9 manifests rendered" },
        { id: "deploy", label: "Deploy", state: "succeeded", duration: "21s", detail: "8/8 online serving pods healthy" },
        { id: "verify", label: "Verify", state: "succeeded", duration: "3m", detail: "P99 Redis lookup 1.6ms" },
      ],
      resources: [
        { kind: "Deployment", name: "feature-store-api", namespace: "ml-platform", health: "Healthy", syncStatus: "Synced", ready: 8, total: 8, message: "Serving 48M hydrated feature vectors" },
        { kind: "Service", name: "feature-store", namespace: "ml-platform", health: "Healthy", syncStatus: "Synced", message: "ClusterIP 10.96.61.5 active" },
      ],
      healthChecks: [
        { name: "redis-online-lookup", kind: "HTTP", target: "GET http://feature-store.ml-platform:6566/health", interval: "30s", status: "Healthy", latencyMs: 6, httpStatus: 200, message: "Online Redis cluster latency 1.6ms" },
      ],
      releases: [
        { name: "feature-store-r209", revision: "d53c11a", phase: "Complete", pipeline: "prod-rolling", target: "prod-us-west", createdAt: iso(130), policiesPassed: 4, policiesTotal: 4, summary: "Add user session recency embeddings v3" },
      ],
    },
    {
      namespace: "edge-routing",
      name: "cdn-origin-shield",
      project: "platform-edge",
      phase: "Healthy",
      health: "Healthy",
      sync: "Synced",
      outOfSync: 0,
      currentStage: "prod-global",
      strategy: "Blue-Green",
      revision: "88f4c02",
      releaseRef: "cdn-origin-shield-r301",
      owner: "team-edge",
      onCall: "#oncall-edge",
      tier: 1,
      sourceType: "oci",
      sourceRepo: "oci://ghcr.io/paprikacd/charts/origin-shield",
      sourcePath: "v4.2.0",
      cluster: "vke-prod-us-east",
      sloTarget: 99.99,
      sloActual: 99.99,
      lifecycle: [
        { id: "source", label: "Source", state: "succeeded", duration: "2s", detail: "OCI chart v4.2.0 verified" },
        { id: "build", label: "Build", state: "succeeded", duration: "16s", detail: "WAF ruleset v44 compiled" },
        { id: "test", label: "Test", state: "succeeded", duration: "22s", detail: "Origin cache-hit replay passed" },
        { id: "render", label: "Render", state: "succeeded", duration: "2s", detail: "8 manifests rendered" },
        { id: "deploy", label: "Deploy", state: "succeeded", duration: "24s", detail: "Global POP shield cutover complete" },
        { id: "verify", label: "Verify", state: "succeeded", duration: "3m", detail: "Cache hit ratio 96.4%" },
      ],
      resources: [
        { kind: "Deployment", name: "origin-shield-varnish", namespace: "edge-routing", health: "Healthy", syncStatus: "Synced", ready: 8, total: 8, message: "Cache hit ratio 96.4% · WAF v44 active" },
        { kind: "Service", name: "origin-shield-lb", namespace: "edge-routing", health: "Healthy", syncStatus: "Synced", message: "Anycast ingress healthy" },
        { kind: "Ingress", name: "origin-shield-edge", namespace: "edge-routing", health: "Healthy", syncStatus: "Synced", message: "TLS 1.3 strict · HSTS enabled" },
      ],
      healthChecks: [
        { name: "origin-shield-pop", kind: "HTTP", target: "GET https://shield.paprika.dev/healthz", interval: "15s", status: "Healthy", latencyMs: 9, httpStatus: 200, message: "All global POPs serving cleanly" },
      ],
      releases: [
        { name: "cdn-origin-shield-r301", revision: "88f4c02", phase: "Complete", pipeline: "edge-bluegreen", target: "prod-global", createdAt: iso(82), policiesPassed: 5, policiesTotal: 5, summary: "Push WAF bot-mitigation ruleset v44" },
      ],
    },
  ]
}

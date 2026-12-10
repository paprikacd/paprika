import {
  CheckFinding,
  CheckReport,
  Severity,
  Source,
} from "../gen/paprika/insights/v1/checks_pb"
import {
  DashboardRevision,
  DashboardRevisionList,
  RevisionAuthor,
  RevisionSource,
} from "../gen/paprika/insights/v1/revisions_pb"
import {
  InsightsHTTPError,
  InsightsManagedError,
  InsightsQueryError,
  type InsightsClient,
  type ManagedRecord,
  type ObserveConnection,
  type ProviderCatalog,
  type ProviderConfig,
  type ProviderMetadata,
  type QueryCallOptions,
  type StarterSummary,
} from "../client"
import { exampleDashboard, exampleMetadata, exampleQuery } from "../example"
import {
  repositoryExamples,
  repositoryWorkspaceMetadata,
  repositoryWorkspaceProviders,
  repositoryWorkspaceQueries,
  repositoryWorkspaceQuery,
} from "../repository-workspace"
import type {
  Dashboard,
  Provider,
  QueryRequest,
  QueryResult,
  SavedQuery,
  SavedQueryEntry,
} from "../schema"
import type { DashboardBundle } from "../workspace-transfer"
import {
  applyScenarioAndOverrides,
  createRng,
  findMatchingOverride,
  hashString,
  synthesizeCustomQueryResult,
} from "./prng"
import {
  DEFAULT_MOCK_CONFIG,
  type MockEngineConfig,
  type MockTraceEntry,
} from "./types"

interface StoredRevision {
  number: number
  etag: string
  dashboard: Dashboard
  createdAtUnixMs: number
  source: RevisionSource
  message: string
  restoredFrom: number
}

interface PersistedMockWorkspace {
  version: 1
  dashboards: Dashboard[]
  savedQueries: SavedQuery[]
  providers: ProviderConfig[]
  managed: Record<string, ManagedRecord>
}

const STORAGE_KEY = "paprika-insights-mfe-mock-workspace-v12"
const MAX_TRACE_ENTRIES = 120

function deepClone<T>(value: T): T {
  return JSON.parse(JSON.stringify(value)) as T
}

function computeETag(payload: unknown): string {
  const serialized = JSON.stringify(payload)
  const h1 = hashString(serialized).toString(16).padStart(8, "0")
  const h2 = hashString(`${serialized.length}:${serialized}`).toString(16).padStart(8, "0")
  return `"mock-${h1}${h2}"`
}

function delayWithAbort(ms: number, signal?: AbortSignal): Promise<void> {
  if (signal?.aborted) {
    return Promise.reject(new DOMException("Aborted", "AbortError"))
  }
  if (ms <= 0) return Promise.resolve()
  return new Promise((resolve, reject) => {
    const timer = setTimeout(() => {
      cleanup()
      resolve()
    }, ms)
    const onAbort = () => {
      clearTimeout(timer)
      cleanup()
      reject(new DOMException("Aborted", "AbortError"))
    }
    const cleanup = () => {
      signal?.removeEventListener("abort", onAbort)
    }
    signal?.addEventListener("abort", onAbort, { once: true })
  })
}

function seedDashboards(): Dashboard[] {
  const all = [
    exampleDashboard,
    ...repositoryExamples.flatMap((entry) => entry.sample.dashboards),
  ]
  return [...new Map(all.map((d) => [d.id, deepClone(d)])).values()]
}

function seedProviderConfigs(): ProviderConfig[] {
  return [
    {
      id: "example-prometheus",
      name: "Prometheus · Mock Cluster",
      type: "prometheus",
      url: "https://prometheus.mock.paprika.local:9090",
      managed: false,
      etag: '"prov-prom-1"',
    },
    {
      id: "example-tempo",
      name: "Tempo · Mock Tracing",
      type: "tempo",
      url: "https://tempo.mock.paprika.local:3200",
      managed: false,
      etag: '"prov-tempo-1"',
    },
  ]
}

function seedManagedRecords(dashboards: Dashboard[]): Record<string, ManagedRecord> {
  const k8s = dashboards.find((d) => d.id === "example-paprika-kubernetes-cluster")
  if (!k8s) return {}
  return {
    [k8s.id]: {
      manager: "terraform",
      source: "infra/observability/dashboards/kubernetes-cluster.tf",
      appliedAt: "2026-11-28T14:22:00Z",
    },
  }
}

function buildCheckReport(dashboard: Dashboard, validProviderIds: Set<string>): CheckReport {
  const issues: CheckFinding[] = []

  if (!dashboard.title.trim()) {
    issues.push(
      new CheckFinding({
        ruleId: "schema.title.required",
        severity: Severity.ERROR,
        source: Source.SCHEMA,
        widgetId: "",
        pointer: "/title",
        message: "Dashboard title cannot be empty.",
        fix: "Provide a descriptive title before saving.",
      }),
    )
  }

  dashboard.widgets.forEach((widget, idx) => {
    if (!widget.title.trim()) {
      issues.push(
        new CheckFinding({
          ruleId: "lint.widget.title",
          severity: Severity.WARNING,
          source: Source.LINT,
          widgetId: widget.id,
          pointer: `/widgets/${idx}/title`,
          message: `Widget "${widget.id}" has an empty title.`,
          fix: "Add a short metric-focused title for scanability.",
        }),
      )
    }
    if (!widget.query.trim() && !widget.queryRef) {
      issues.push(
        new CheckFinding({
          ruleId: "lint.widget.empty_query",
          severity: Severity.WARNING,
          source: Source.LINT,
          widgetId: widget.id,
          pointer: `/widgets/${idx}/query`,
          message: `Widget "${widget.title || widget.id}" has no query or saved query reference.`,
          fix: "Enter a PromQL/TraceQL expression or attach a saved query.",
        }),
      )
    }
    if (widget.providerId && !validProviderIds.has(widget.providerId)) {
      issues.push(
        new CheckFinding({
          ruleId: "data.provider.unknown",
          severity: Severity.WARNING,
          source: Source.DATA,
          widgetId: widget.id,
          pointer: `/widgets/${idx}/providerId`,
          message: `Provider "${widget.providerId}" is not in the active mock catalog.`,
          fix: "Remap the widget to a configured provider.",
        }),
      )
    }
  })

  const errorCount = issues.filter((f) => f.severity === Severity.ERROR).length
  const warningCount = issues.filter((f) => f.severity === Severity.WARNING).length
  const infoCount = issues.filter((f) => f.severity === Severity.INFO).length

  return new CheckReport({
    issues: issues.slice(0, 32),
    total: issues.length,
    truncated: issues.length > 32,
    errorCount,
    warningCount,
    infoCount,
  })
}

export interface MockInsightsEngineOptions {
  initialConfig?: Partial<MockEngineConfig>
  storage?: Pick<Storage, "getItem" | "setItem" | "removeItem"> | null
}

/**
 * Rock-solid, stateful, deterministic mock implementation of the full Paprika `InsightsClient`
 * contract. Supports realistic telemetry scenarios, seeded PRNG, fault injection, revision history,
 * ETag optimistic concurrency, managed dashboards, query overrides, and live request tracing.
 */
export class MockInsightsEngine {
  private config: MockEngineConfig
  private storage: Pick<Storage, "getItem" | "setItem" | "removeItem"> | null
  private dashboards = new Map<string, { dashboard: Dashboard; etag: string }>()
  private revisions = new Map<string, StoredRevision[]>()
  private savedQueries = new Map<string, { query: SavedQuery; etag: string }>()
  private providerConfigs = new Map<string, ProviderConfig>()
  private managedRecords = new Map<string, ManagedRecord>()
  private traceLog: MockTraceEntry[] = []
  private traceCounter = 0
  private listeners = new Set<() => void>()

  readonly client: InsightsClient

  constructor(options: MockInsightsEngineOptions = {}) {
    this.config = { ...DEFAULT_MOCK_CONFIG, ...options.initialConfig }
    this.storage =
      options.storage !== undefined
        ? options.storage
        : typeof window !== "undefined"
          ? window.localStorage
          : null

    this.hydrateWorkspace()
    this.client = this.createClient()
  }

  subscribe(listener: () => void): () => void {
    this.listeners.add(listener)
    return () => {
      this.listeners.delete(listener)
    }
  }

  private emit(): void {
    for (const listener of this.listeners) {
      listener()
    }
  }

  getConfig(): MockEngineConfig {
    return this.config
  }

  updateConfig(patch: Partial<MockEngineConfig>): MockEngineConfig {
    this.config = { ...this.config, ...patch }
    this.emit()
    return this.config
  }

  getTraceLog(): readonly MockTraceEntry[] {
    return this.traceLog
  }

  clearTraceLog(): void {
    this.traceLog = []
    this.emit()
  }

  resetWorkspace(): void {
    try {
      this.storage?.removeItem(STORAGE_KEY)
    } catch {
      // Ignore restricted storage errors.
    }
    this.seedFreshWorkspace()
    this.traceLog = []
    this.emit()
  }

  exportConfigJson(): string {
    return JSON.stringify(this.config, null, 2)
  }

  getDashboardSummaries(): { id: string; title: string; folder?: string; widgetCount: number }[] {
    return [...this.dashboards.values()].map(({ dashboard }) => ({
      id: dashboard.id,
      title: dashboard.title,
      folder: dashboard.folder,
      widgetCount: dashboard.widgets.length,
    }))
  }

  private hydrateWorkspace(): void {
    if (this.storage) {
      try {
        const raw = this.storage.getItem(STORAGE_KEY)
        if (raw) {
          const parsed = JSON.parse(raw) as PersistedMockWorkspace
          if (parsed?.version === 1 && Array.isArray(parsed.dashboards) && parsed.dashboards.length > 0) {
            this.loadFromSnapshot(parsed)
            return
          }
        }
      } catch {
        // Fall through to clean seed.
      }
    }
    this.seedFreshWorkspace()
  }

  private loadFromSnapshot(snapshot: PersistedMockWorkspace): void {
    this.dashboards.clear()
    this.revisions.clear()
    this.savedQueries.clear()
    this.providerConfigs.clear()
    this.managedRecords.clear()

    const baselineTime = Date.now() - 3600_000
    for (const dashboard of snapshot.dashboards) {
      const cloned = deepClone(dashboard)
      const etag = computeETag(cloned)
      this.dashboards.set(cloned.id, { dashboard: cloned, etag })
      this.revisions.set(cloned.id, [
        {
          number: 1,
          etag,
          dashboard: deepClone(cloned),
          createdAtUnixMs: baselineTime,
          source: RevisionSource.BASELINE,
          message: "Initial mock workspace seed",
          restoredFrom: 0,
        },
      ])
    }
    for (const sq of snapshot.savedQueries) {
      const cloned = deepClone(sq)
      this.savedQueries.set(cloned.id, { query: cloned, etag: computeETag(cloned) })
    }
    for (const prov of snapshot.providers) {
      this.providerConfigs.set(prov.id, deepClone(prov))
    }
    for (const [id, rec] of Object.entries(snapshot.managed ?? {})) {
      this.managedRecords.set(id, deepClone(rec))
    }
  }

  private seedFreshWorkspace(): void {
    const dashboards = seedDashboards()
    const savedQueries = repositoryWorkspaceQueries.map((q) => deepClone(q))
    const providers = seedProviderConfigs()
    const managed = seedManagedRecords(dashboards)
    this.loadFromSnapshot({
      version: 1,
      dashboards,
      savedQueries,
      providers,
      managed,
    })
  }

  private persistWorkspace(): void {
    if (!this.storage) return
    try {
      const snapshot: PersistedMockWorkspace = {
        version: 1,
        dashboards: [...this.dashboards.values()].map((d) => d.dashboard),
        savedQueries: [...this.savedQueries.values()].map((q) => q.query),
        providers: [...this.providerConfigs.values()],
        managed: Object.fromEntries(this.managedRecords.entries()),
      }
      this.storage.setItem(STORAGE_KEY, JSON.stringify(snapshot))
    } catch {
      // Quota or private browsing restrictions should never break mock operations.
    }
  }

  private recordTrace(entry: Omit<MockTraceEntry, "id" | "timestamp">): void {
    this.traceCounter += 1
    const full: MockTraceEntry = {
      id: `trace-${this.traceCounter}`,
      timestamp: Date.now(),
      ...entry,
    }
    this.traceLog = [full, ...this.traceLog].slice(0, MAX_TRACE_ENTRIES)
    this.emit()
  }

  private computeDelay(key: string): number {
    const base = Math.max(0, this.config.latencyMs)
    const jitter = Math.max(0, this.config.jitterMs)
    if (base === 0 && jitter === 0) return 0
    const rng = createRng(hashString(`${this.config.seed}:delay:${key}:${this.traceCounter}`))
    return Math.round(base + (rng() * 2 - 1) * jitter)
  }

  private allProviders(): Provider[] {
    const merged = new Map<string, Provider>()
    for (const p of repositoryWorkspaceProviders) {
      merged.set(p.id, { ...p })
    }
    for (const cfg of this.providerConfigs.values()) {
      merged.set(cfg.id, {
        id: cfg.id,
        name: cfg.name,
        type: cfg.type,
        capabilities: cfg.type === "tempo" ? ["traces"] : ["metrics"],
      })
    }
    return [...merged.values()]
  }

  private maybeInjectQueryFault(request: QueryRequest): void {
    const { faultMode, faultRate, seed } = this.config
    if (faultMode === "none") return

    if (faultMode === "rate-limit-429") {
      throw new InsightsQueryError(
        "Mock gateway rate limit exceeded (429). Retry after backoff.",
        429,
        "2",
        "rate_limited",
        undefined,
        "budget",
      )
    }
    if (faultMode === "auth-401") {
      throw new InsightsQueryError(
        "Mock session expired (401). Sign in again to query live providers.",
        401,
        null,
        "forbidden",
      )
    }
    if (faultMode === "timeout") {
      throw new InsightsQueryError(
        "Mock provider query timed out after deadline.",
        504,
        null,
        "timeout",
      )
    }
    if (faultMode === "partial-failure") {
      const ratio = (hashString(`${seed}:fault:${request.providerId}:${request.query}`) % 1000) / 1000
      if (ratio < faultRate) {
        throw new InsightsQueryError(
          `Injected partial query failure for ${request.providerId}.`,
          502,
          null,
          "provider_error",
        )
      }
    }
  }

  private createClient(): InsightsClient {
    return {
      providers: async (signal?: AbortSignal): Promise<Provider[]> => {
        const started = performance.now()
        await delayWithAbort(this.computeDelay("providers"), signal)
        const list = this.allProviders()
        this.recordTrace({
          operation: "providers",
          durationMs: Math.round(performance.now() - started),
          status: "ok",
          summary: `${list.length} providers`,
        })
        return list
      },

      providerCatalog: async (signal?: AbortSignal): Promise<ProviderCatalog> => {
        const started = performance.now()
        await delayWithAbort(this.computeDelay("providerCatalog"), signal)
        const providers = this.allProviders()
        const catalog: ProviderCatalog = { providers }

        if (this.config.includeUnsupportedProvider) {
          catalog.unsupportedProviders = [
            {
              name: "Datadog · Enterprise Shared",
              type: "datadog",
              typeLabel: "Datadog",
              reason: "unsupported_provider_type",
              message: "Shared provider type is listed in Observe but not yet queryable in Insights.",
            },
          ]
        }

        if (this.config.catalogMode !== "healthy") {
          catalog.sharedCatalog =
            this.config.catalogMode === "busy"
              ? {
                  status: "busy",
                  code: 429,
                  message: "Shared Observe catalog is momentarily busy; showing local providers.",
                  retryAfter: 3,
                }
              : this.config.catalogMode === "forbidden"
                ? {
                    status: "forbidden",
                    code: 403,
                    message: "Current session lacks permission to list shared Observe providers.",
                  }
                : {
                    status: "unavailable",
                    code: 503,
                    message: "Shared Observe catalog gateway is currently unreachable.",
                  }
        }

        this.recordTrace({
          operation: "providers",
          durationMs: Math.round(performance.now() - started),
          status: "ok",
          summary: `${providers.length} providers · catalog ${this.config.catalogMode}`,
        })
        return catalog
      },

      observeConnection: async (signal?: AbortSignal): Promise<ObserveConnection> => {
        const started = performance.now()
        await delayWithAbort(this.computeDelay("observe"), signal)
        const connected = this.config.catalogMode === "healthy"
        const conn: ObserveConnection = {
          configured: true,
          connected,
          transport: "mcp",
          protocolVersion: "2025-03-26",
          providerCount: this.allProviders().length,
          tools: [
            { name: "insights_query_metrics", description: "Run bounded PromQL range and instant queries." },
            { name: "insights_query_traces", description: "Search distributed Tempo traces by duration and service." },
            { name: "insights_list_dashboards", description: "Enumerate workspace dashboards and ownership state." },
            { name: "insights_validate_dashboard", description: "Dry-run schema, lint, and provider checks." },
            { name: "insights_save_dashboard", description: "Persist a dashboard revision with ETag guard." },
          ],
        }
        this.recordTrace({
          operation: "observe",
          durationMs: Math.round(performance.now() - started),
          status: "ok",
          summary: connected ? `MCP connected · ${conn.tools.length} tools` : "MCP degraded",
        })
        return conn
      },

      list: async (signal?: AbortSignal): Promise<Dashboard[]> => {
        const started = performance.now()
        await delayWithAbort(this.computeDelay("list"), signal)
        const items = [...this.dashboards.values()].map((entry) => deepClone(entry.dashboard))
        this.recordTrace({
          operation: "list",
          durationMs: Math.round(performance.now() - started),
          status: "ok",
          summary: `${items.length} dashboards`,
        })
        return items
      },

      managed: async (signal?: AbortSignal): Promise<Record<string, ManagedRecord>> => {
        await delayWithAbort(this.computeDelay("managed"), signal)
        return deepClone(Object.fromEntries(this.managedRecords.entries()))
      },

      release: async (id: string): Promise<void> => {
        await delayWithAbort(this.computeDelay(`release:${id}`))
        this.managedRecords.delete(id)
        this.persistWorkspace()
        this.emit()
      },

      get: async (id: string, signal?: AbortSignal): Promise<{ dashboard: Dashboard; etag?: string }> => {
        const started = performance.now()
        await delayWithAbort(this.computeDelay(`get:${id}`), signal)
        const found = this.dashboards.get(id)
        if (!found) {
          const err = new InsightsHTTPError(`Dashboard "${id}" not found.`, 404, null)
          this.recordTrace({
            operation: "get",
            durationMs: Math.round(performance.now() - started),
            status: "error",
            summary: `404 ${id}`,
            error: err.message,
          })
          throw err
        }
        this.recordTrace({
          operation: "get",
          durationMs: Math.round(performance.now() - started),
          status: "ok",
          summary: `${found.dashboard.title} (${found.dashboard.widgets.length} widgets)`,
        })
        return { dashboard: deepClone(found.dashboard), etag: found.etag }
      },

      validate: async (document: Dashboard, signal?: AbortSignal): Promise<CheckReport> => {
        const started = performance.now()
        await delayWithAbort(this.computeDelay(`validate:${document.id}`), signal)
        const report = buildCheckReport(
          document,
          new Set(this.allProviders().map((p) => p.id)),
        )
        this.recordTrace({
          operation: "validate",
          durationMs: Math.round(performance.now() - started),
          status: "ok",
          summary: `${report.errorCount} errors · ${report.warningCount} warnings`,
        })
        return report
      },

      save: async (dashboard: Dashboard, etag?: string): Promise<string | undefined> => {
        const res = await this.client.saveChecked!(dashboard, etag)
        return res.etag
      },

      saveChecked: async (
        dashboard: Dashboard,
        etag?: string,
      ): Promise<{ etag?: string; checks?: CheckReport }> => {
        const started = performance.now()
        await delayWithAbort(this.computeDelay(`save:${dashboard.id}`))

        const managed = this.managedRecords.get(dashboard.id)
        if (managed) {
          throw new InsightsManagedError(
            `Dashboard "${dashboard.title}" is managed by ${managed.manager} (${managed.source}). Release ownership to edit in the console.`,
            managed,
          )
        }

        const existing = this.dashboards.get(dashboard.id)
        if (existing && etag && existing.etag !== etag) {
          throw new InsightsHTTPError(
            "This dashboard changed since you opened it. Reload to review the latest revision before saving.",
            412,
            null,
          )
        }

        const checks = buildCheckReport(
          dashboard,
          new Set(this.allProviders().map((p) => p.id)),
        )
        if (checks.errorCount > 0) {
          throw new InsightsHTTPError(
            checks.issues[0]?.message ?? "Dashboard validation failed.",
            400,
            null,
            checks,
          )
        }

        const cloned = deepClone(dashboard)
        const nextEtag = computeETag({ cloned, ts: Date.now() })
        this.dashboards.set(cloned.id, { dashboard: cloned, etag: nextEtag })

        const history = this.revisions.get(cloned.id) ?? []
        const nextNum = (history[history.length - 1]?.number ?? 0) + 1
        history.push({
          number: nextNum,
          etag: nextEtag,
          dashboard: deepClone(cloned),
          createdAtUnixMs: Date.now(),
          source: RevisionSource.UI,
          message: `Saved ${cloned.title} (${cloned.widgets.length} widgets)`,
          restoredFrom: 0,
        })
        this.revisions.set(cloned.id, history.slice(-25))
        this.persistWorkspace()

        this.recordTrace({
          operation: "saveChecked",
          durationMs: Math.round(performance.now() - started),
          status: "ok",
          summary: `Saved rev #${nextNum} · ${checks.warningCount} warnings`,
        })
        return { etag: nextEtag, checks }
      },

      remove: async (id: string): Promise<void> => {
        const started = performance.now()
        await delayWithAbort(this.computeDelay(`remove:${id}`))
        this.dashboards.delete(id)
        this.revisions.delete(id)
        this.managedRecords.delete(id)
        this.persistWorkspace()
        this.recordTrace({
          operation: "remove",
          durationMs: Math.round(performance.now() - started),
          status: "ok",
          summary: `Deleted ${id}`,
        })
      },

      listRevisions: async (id: string, signal?: AbortSignal): Promise<DashboardRevisionList> => {
        const started = performance.now()
        await delayWithAbort(this.computeDelay(`revisions:${id}`), signal)
        const history = this.revisions.get(id) ?? []
        const current = this.dashboards.get(id)
        const list = new DashboardRevisionList({
          dashboardId: id,
          retentionLimit: 25,
          currentEtag: current?.etag ?? "",
          revisions: [...history].reverse().map(
            (rev) =>
              new DashboardRevision({
                number: rev.number,
                etag: rev.etag,
                author: new RevisionAuthor({ subject: "local-dev", name: "MFE Sandbox Operator" }),
                source: rev.source,
                message: rev.message,
                createdAtUnixMs: BigInt(rev.createdAtUnixMs),
                sizeBytes: JSON.stringify(rev.dashboard).length,
                widgetCount: rev.dashboard.widgets.length,
                title: rev.dashboard.title,
                restoredFrom: rev.restoredFrom,
              }),
          ),
        })
        this.recordTrace({
          operation: "revisions",
          durationMs: Math.round(performance.now() - started),
          status: "ok",
          summary: `${history.length} revisions for ${id}`,
        })
        return list
      },

      getRevision: async (
        id: string,
        revision: number,
        signal?: AbortSignal,
      ): Promise<{ dashboard: Dashboard; etag?: string }> => {
        await delayWithAbort(this.computeDelay(`getRev:${id}:${revision}`), signal)
        const found = (this.revisions.get(id) ?? []).find((r) => r.number === revision)
        if (!found) {
          throw new InsightsHTTPError(`Revision #${revision} not found for "${id}".`, 404, null)
        }
        return { dashboard: deepClone(found.dashboard), etag: found.etag }
      },

      restoreRevision: async (
        id: string,
        revision: number,
        etag: string,
        message?: string,
      ): Promise<{ dashboard: Dashboard; etag?: string; revision: number }> => {
        const started = performance.now()
        await delayWithAbort(this.computeDelay(`restore:${id}:${revision}`))
        const current = this.dashboards.get(id)
        if (current && etag && current.etag !== etag) {
          throw new InsightsHTTPError("Dashboard changed since history was opened. Reload and retry.", 412, null)
        }
        const history = this.revisions.get(id) ?? []
        const target = history.find((r) => r.number === revision)
        if (!target) {
          throw new InsightsHTTPError(`Revision #${revision} not found.`, 404, null)
        }
        const restored = deepClone(target.dashboard)
        const nextEtag = computeETag({ restored, ts: Date.now() })
        const nextNum = (history[history.length - 1]?.number ?? 0) + 1
        history.push({
          number: nextNum,
          etag: nextEtag,
          dashboard: deepClone(restored),
          createdAtUnixMs: Date.now(),
          source: RevisionSource.RESTORE,
          message: message || `Restored from revision #${revision}`,
          restoredFrom: revision,
        })
        this.dashboards.set(id, { dashboard: restored, etag: nextEtag })
        this.revisions.set(id, history.slice(-25))
        this.persistWorkspace()
        this.recordTrace({
          operation: "restore",
          durationMs: Math.round(performance.now() - started),
          status: "ok",
          summary: `Restored rev #${revision} as #${nextNum}`,
        })
        return { dashboard: deepClone(restored), etag: nextEtag, revision: nextNum }
      },

      listSavedQueries: async (signal?: AbortSignal): Promise<SavedQueryEntry[]> => {
        const started = performance.now()
        await delayWithAbort(this.computeDelay("savedQueries"), signal)
        const entries: SavedQueryEntry[] = [...this.savedQueries.values()].map(({ query, etag }) => ({
          ...deepClone(query),
          etag,
        }))
        this.recordTrace({
          operation: "savedQueries",
          durationMs: Math.round(performance.now() - started),
          status: "ok",
          summary: `${entries.length} saved queries`,
        })
        return entries
      },

      getSavedQuery: async (id: string): Promise<{ query: SavedQuery; etag?: string }> => {
        await delayWithAbort(this.computeDelay(`getSQ:${id}`))
        const found = this.savedQueries.get(id)
        if (!found) throw new InsightsHTTPError(`Saved query "${id}" not found.`, 404, null)
        return { query: deepClone(found.query), etag: found.etag }
      },

      saveSavedQuery: async (query: SavedQuery, etag?: string): Promise<string | undefined> => {
        await delayWithAbort(this.computeDelay(`saveSQ:${query.id}`))
        const existing = this.savedQueries.get(query.id)
        if (existing && etag && existing.etag !== etag) {
          throw new InsightsHTTPError("Saved query changed in another tab. Reload before saving.", 412, null)
        }
        const cloned = deepClone(query)
        const nextEtag = computeETag({ cloned, ts: Date.now() })
        this.savedQueries.set(cloned.id, { query: cloned, etag: nextEtag })
        this.persistWorkspace()
        return nextEtag
      },

      removeSavedQuery: async (id: string): Promise<void> => {
        await delayWithAbort(this.computeDelay(`removeSQ:${id}`))
        this.savedQueries.delete(id)
        this.persistWorkspace()
      },

      listStarters: async (signal?: AbortSignal): Promise<StarterSummary[]> => {
        const started = performance.now()
        await delayWithAbort(this.computeDelay("starters"), signal)
        const starters: StarterSummary[] = repositoryExamples.flatMap((entry) =>
          entry.sample.dashboards.slice(0, 1).map((d) => ({
            id: entry.id,
            title: entry.title,
            description: entry.description,
            widgetCount: d.widgets.length,
            variables: (d.variables ?? []).map((v) => v.name),
            providers: [...new Set(entry.providers.flatMap((p) => p.capabilities))],
            tiles: d.widgets.map((w) => ({
              type: w.type,
              x: w.layout.x,
              y: w.layout.y,
              w: w.layout.w,
              h: w.layout.h,
            })),
          })),
        )
        this.recordTrace({
          operation: "starters",
          durationMs: Math.round(performance.now() - started),
          status: "ok",
          summary: `${starters.length} starters`,
        })
        return starters
      },

      getStarter: async (id: string, signal?: AbortSignal): Promise<DashboardBundle> => {
        await delayWithAbort(this.computeDelay(`starter:${id}`), signal)
        const found = repositoryExamples.find((entry) => entry.id === id)
        if (!found) throw new InsightsHTTPError(`Starter "${id}" not found.`, 404, null)
        return deepClone(found.sample)
      },

      providerConfigs: async (signal?: AbortSignal): Promise<ProviderConfig[]> => {
        await delayWithAbort(this.computeDelay("providerConfigs"), signal)
        return [...this.providerConfigs.values()].map((c) => deepClone(c))
      },

      saveProvider: async (config: ProviderConfig): Promise<void> => {
        await delayWithAbort(this.computeDelay(`saveProvider:${config.id}`))
        this.providerConfigs.set(config.id, { ...deepClone(config), etag: computeETag(config) })
        this.persistWorkspace()
        this.emit()
      },

      removeProvider: async (id: string): Promise<void> => {
        await delayWithAbort(this.computeDelay(`removeProvider:${id}`))
        this.providerConfigs.delete(id)
        this.persistWorkspace()
        this.emit()
      },

      testProvider: async (
        id: string,
        signal?: AbortSignal,
      ): Promise<{ ok: boolean; durationMs: number; message: string }> => {
        const delay = Math.max(45, this.computeDelay(`test:${id}`))
        await delayWithAbort(delay, signal)
        if (this.config.faultMode === "timeout") {
          return { ok: false, durationMs: delay, message: "Connection timed out (mock fault active)." }
        }
        return {
          ok: true,
          durationMs: delay,
          message: `Mock provider "${id}" responded cleanly (${this.config.scenario} scenario).`,
        }
      },

      metadata: async (id, options, signal): Promise<ProviderMetadata> => {
        const started = performance.now()
        await delayWithAbort(this.computeDelay(`meta:${id}:${options.kind}`), signal)
        try {
          const base = await repositoryWorkspaceMetadata(id, options, signal)
          this.recordTrace({
            operation: "metadata",
            providerId: id,
            kind: options.kind,
            durationMs: Math.round(performance.now() - started),
            status: "ok",
            summary: `${options.kind} · ${base.values.length} values`,
          })
          return base
        } catch {
          // Fallback metadata for newly added custom mock providers
          const fallback = await exampleMetadata("example-prometheus", options, signal)
          this.recordTrace({
            operation: "metadata",
            providerId: id,
            kind: options.kind,
            durationMs: Math.round(performance.now() - started),
            status: "ok",
            summary: `${options.kind} (fallback) · ${fallback.values.length} values`,
          })
          return fallback
        }
      },

      query: async (
        request: QueryRequest,
        signal: AbortSignal,
        _options?: QueryCallOptions,
      ): Promise<QueryResult> => {
        const started = performance.now()
        try {
          await delayWithAbort(this.computeDelay(`query:${request.query}`), signal)
          this.maybeInjectQueryFault(request)

          const override = findMatchingOverride(request.query, this.config.overrides)
          if (override?.mode === "error") {
            throw new InsightsQueryError(
              override.errorMessage || `Mock rule error for "${override.match}".`,
              502,
              null,
              "provider_error",
            )
          }

          let base: QueryResult
          const useRepoCatalog =
            request.kind === "records" || request.query.includes("paprika_example_")
          const useExampleAdapter =
            request.kind === "traces" ||
            request.query.includes("http_requests_total") ||
            request.query.includes("http_request_duration_seconds") ||
            /^\s*up\s*(?:\{[\s\S]*\})?\s*$/.test(request.query)

          if (useRepoCatalog) {
            base = await repositoryWorkspaceQuery(request, signal)
          } else if (useExampleAdapter) {
            base = await exampleQuery(request, signal)
          } else {
            base = synthesizeCustomQueryResult(request, this.config.seed)
          }

          const finalResult = applyScenarioAndOverrides(
            base,
            request,
            this.config.scenario,
            this.config.seed,
            override,
          )

          const summary = finalResult.series
            ? `${finalResult.series.length} series · ${finalResult.series[0]?.points.length ?? 0} pts`
            : finalResult.traces
              ? `${finalResult.traces.length} traces`
              : finalResult.records
                ? `${finalResult.records.rows.length} rows`
                : "empty result"

          this.recordTrace({
            operation: "query",
            providerId: request.providerId,
            query: request.query,
            kind: request.kind,
            durationMs: Math.round(performance.now() - started),
            status: "ok",
            summary,
            responsePreview: finalResult.series
              ? {
                  seriesCount: finalResult.series.length,
                  sampleSeries: finalResult.series.slice(0, 3).map((s) => ({
                    name: s.name,
                    latest: s.points[s.points.length - 1]?.value,
                  })),
                }
              : finalResult.traces
                ? { traceCount: finalResult.traces.length, traces: finalResult.traces.slice(0, 3) }
                : finalResult.records
                  ? { rowCount: finalResult.records.rows.length, columns: finalResult.records.columns.map((c) => c.label ?? c.key) }
                  : {},
          })

          return finalResult
        } catch (err) {
          const isAbort = err instanceof DOMException && err.name === "AbortError"
          this.recordTrace({
            operation: "query",
            providerId: request.providerId,
            query: request.query,
            kind: request.kind,
            durationMs: Math.round(performance.now() - started),
            status: isAbort ? "aborted" : "error",
            summary: isAbort ? "Aborted" : err instanceof Error ? err.message : "Query error",
            error: err instanceof Error ? err.message : String(err),
          })
          throw err
        }
      },
    }
  }
}

export function createMockInsightsEngine(options?: MockInsightsEngineOptions): MockInsightsEngine {
  return new MockInsightsEngine(options)
}

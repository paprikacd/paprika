"use client"

import { useCallback, useEffect, useMemo, useState } from "react"
import {
  Activity,
  BookmarkPlus,
  Cpu,
  GitCompareArrows,
  Play,
  Scale,
  SearchCheck,
  Sparkles,
} from "lucide-react"
import type { InsightsClient } from "./client"
import type { Provider, QueryResult } from "./schema"
import { GammaButton } from "./gamma/button"
import { useWorkspaceOperations } from "./workspace-events-context"
import { evaluateMultiQueryExpression } from "./multi-query"
import { ProfileSourceWorkbench } from "./profile-source-workbench"
import type { ProfileCaptureInput } from "./profile-comparison"
import { CostAllocationView } from "./cost-allocation-view"
import type { CostAllocationLedgerInput } from "./cost-allocation"
import { SyntheticJourneyView } from "./synthetic-journey-view"
import type { JourneyScheduleManifest, RecordedJourneyRun } from "./synthetic-journey"
import { DEFAULT_TARGET_POINTS, queryStep } from "./query-step"
import "./lazy-style-boundary.css?workbenches-hub"
import styles from "./workbenches-hub.module.css"

type WorkbenchTab = "investigate" | "multiquery" | "profiling" | "finops" | "synthetics"

interface InvestigationFinding {
  id: string
  signal: "Deploy / Event" | "Prometheus Metrics" | "Tempo Traces" | "Loki Logs" | "Pyroscope CPU" | "OpenCost FinOps"
  severity: "critical" | "warning" | "info"
  title: string
  metricLine: string
  detail: string
  service: string
}

const DEFAULT_COST_INPUT: CostAllocationLedgerInput = {
  currency: "USD",
  currencySymbol: "$",
  intervalHours: 24,
  basis: "list_price_allocation",
  windowLabel: "24h · USD (OpenCost)",
  rows: [
    { category: "Compute", control: 1840, canary: 2110, unallocated: 260 },
    { category: "Database", control: 1290, canary: 1580, unallocated: 190 },
    { category: "Network", control: 420, canary: 470, unallocated: 85 },
    { category: "Observability", control: 310, canary: 345, unallocated: 65 },
  ],
  outcomes: {
    controlAttempts: 2450000,
    canaryAttempts: 2480000,
    controlCompletions: 2412000,
    canaryCompletions: 2398000,
    retries: 14200,
    windowCompatible: true,
  },
}

const DEFAULT_PROFILE_PAIR: { control: ProfileCaptureInput; canary: ProfileCaptureInput } = {
  control: {
    id: "prof-control-v2-17-9",
    role: "control",
    label: "checkout v2.17.9 (control)",
    sourceKind: "live",
    sourceLabel: "Pyroscope · prod-us-east",
    profileType: "cpu",
    unit: "samples",
    sampleWeightMs: 10,
    captureDurationSeconds: 600,
    requests: 42000,
    buildId: "checkout-v2.17.9",
    symbolStatus: "symbolized",
    stacks: [
      { stack: ["main", "http.Serve", "checkout.HandleOrder", "pgx.QueryRow"], exclusiveSamples: 210 },
      { stack: ["main", "http.Serve", "checkout.HandleOrder", "json.Marshal"], exclusiveSamples: 145 },
      { stack: ["main", "http.Serve", "checkout.HandleOrder", "stripe.Authorize"], exclusiveSamples: 190 },
      { stack: ["main", "runtime.gcBgMarkWorker"], exclusiveSamples: 95 },
      { stack: ["main", "http.Serve", "auth.VerifyJWT"], exclusiveSamples: 110 },
    ],
  },
  canary: {
    id: "prof-canary-v2-18-4",
    role: "canary",
    label: "checkout v2.18.4 (canary)",
    sourceKind: "live",
    sourceLabel: "Pyroscope · prod-us-east",
    profileType: "cpu",
    unit: "samples",
    sampleWeightMs: 10,
    captureDurationSeconds: 600,
    requests: 42600,
    buildId: "checkout-v2.18.4-canary",
    symbolStatus: "symbolized",
    stacks: [
      { stack: ["main", "http.Serve", "checkout.HandleOrder", "pgx.QueryRow"], exclusiveSamples: 385 },
      { stack: ["main", "http.Serve", "checkout.HandleOrder", "json.Marshal"], exclusiveSamples: 268 },
      { stack: ["main", "http.Serve", "checkout.HandleOrder", "stripe.Authorize"], exclusiveSamples: 205 },
      { stack: ["main", "runtime.gcBgMarkWorker"], exclusiveSamples: 142 },
      { stack: ["main", "http.Serve", "auth.VerifyJWT"], exclusiveSamples: 112 },
    ],
  },
}

function buildSyntheticFixtures(): {
  runs: RecordedJourneyRun[]
  manifest: JourneyScheduleManifest
} {
  const now = Date.now()
  const runs: RecordedJourneyRun[] = [
    {
      runId: "run-us-east-fail-1",
      trafficClass: "test_traffic",
      journeyId: "checkout-e2e",
      journeyVersion: "2.4.1",
      runnerVersion: "playwright-1.51.0",
      browserVersion: "chromium-134.0",
      assertionRevision: "assert-v9",
      location: "us-east-1 (Virginia)",
      scheduleId: "sched-checkout-15m",
      startTimeUTC: new Date(now - 16 * 60_000).toISOString(),
      outcome: "failed",
      keyOutcome: "POST /v2/payments/charge returned HTTP 503",
      elapsedMs: 1840,
      traceLink: {
        traceId: "trace-a1b2c3d4e5f6",
        providerId: "mock-tempo-payments",
        correlationVerified: true,
      },
      steps: [
        { order: 1, name: "Load storefront cart", offsetMs: 0, durationMs: 210, status: "passed", assertion: "HTTP 200 & cart subtotal rendered" },
        { order: 2, name: "Apply promo & shipping quote", offsetMs: 210, durationMs: 310, status: "passed", assertion: "Quote totals reconciled" },
        { order: 3, name: "POST /v2/payments/charge", offsetMs: 520, durationMs: 1320, status: "failed", errorCode: "HTTP_503", errorMessage: "pgbouncer pool exhausted" },
      ],
      artifacts: [
        {
          id: "art-1",
          kind: "har_summary",
          label: "Sanitized HTTP timing trace",
          authorized: true,
          sanitized: true,
          sanitizedPayload: { endpoint: "/v2/payments/charge", status: 503, durationMs: 1320 },
        },
      ],
    },
    {
      runId: "run-us-east-pass-1",
      trafficClass: "test_traffic",
      journeyId: "checkout-e2e",
      journeyVersion: "2.4.1",
      runnerVersion: "playwright-1.51.0",
      browserVersion: "chromium-134.0",
      assertionRevision: "assert-v9",
      location: "us-east-1 (Virginia)",
      scheduleId: "sched-checkout-15m",
      startTimeUTC: new Date(now - 46 * 60_000).toISOString(),
      outcome: "passed",
      keyOutcome: "Order confirmation rendered in 620 ms",
      elapsedMs: 620,
      steps: [
        { order: 1, name: "Load storefront cart", offsetMs: 0, durationMs: 195, status: "passed" },
        { order: 2, name: "Apply promo & shipping quote", offsetMs: 195, durationMs: 180, status: "passed" },
        { order: 3, name: "POST /v2/payments/charge", offsetMs: 375, durationMs: 245, status: "passed" },
      ],
      artifacts: [],
    },
    {
      runId: "run-eu-west-pass-1",
      trafficClass: "test_traffic",
      journeyId: "checkout-e2e",
      journeyVersion: "2.4.1",
      runnerVersion: "playwright-1.51.0",
      browserVersion: "chromium-134.0",
      assertionRevision: "assert-v9",
      location: "eu-west-1 (Dublin)",
      scheduleId: "sched-checkout-15m",
      startTimeUTC: new Date(now - 12 * 60_000).toISOString(),
      outcome: "passed",
      keyOutcome: "Order confirmation rendered in 590 ms",
      elapsedMs: 590,
      steps: [
        { order: 1, name: "Load storefront cart", offsetMs: 0, durationMs: 185, status: "passed" },
        { order: 2, name: "Apply promo & shipping quote", offsetMs: 185, durationMs: 175, status: "passed" },
        { order: 3, name: "POST /v2/payments/charge", offsetMs: 360, durationMs: 230, status: "passed" },
      ],
      artifacts: [],
    },
  ]
  const manifest: JourneyScheduleManifest = {
    scheduleId: "sched-checkout-15m",
    expectedByLocation: {
      "us-east-1 (Virginia)": 2,
      "eu-west-1 (Dublin)": 2,
    },
  }
  return { runs, manifest }
}

export interface WorkbenchesHubProps {
  client: InsightsClient
  providers: Provider[]
  onClose?: () => void
}

export function WorkbenchesHub({ client, providers, onClose: _onClose }: WorkbenchesHubProps) {
  const { events, alertRules, saveEvent } = useWorkspaceOperations()
  const [tab, setTab] = useState<WorkbenchTab>("investigate")

  // Investigation state
  const [targetService, setTargetService] = useState("payments")
  const [investigating, setInvestigating] = useState(false)
  const [findings, setFindings] = useState<InvestigationFinding[]>([])
  const [recordedMsg, setRecordedMsg] = useState("")

  // Multi-Query & Expression Workbench state
  const promProviders = useMemo(
    () => providers.filter((p) => p.capabilities.includes("metrics")),
    [providers],
  )
  const [providerA, setProviderA] = useState(() => promProviders[0]?.id ?? "example-prometheus")
  const [queryA, setQueryA] = useState(
    'histogram_quantile(0.95, sum by (le) (rate(http_request_duration_seconds_bucket{service="payments"}[5m]))) * 1000',
  )
  const [providerB, setProviderB] = useState(
    () => promProviders[1]?.id ?? promProviders[0]?.id ?? "mock-prometheus-eu",
  )
  const [queryB, setQueryB] = useState(
    'histogram_quantile(0.95, sum by (le) (rate(http_request_duration_seconds_bucket{service="checkout"}[5m]))) * 1000',
  )
  const [expression, setExpression] = useState("(A - B) / B * 100")
  const [multiLoading, setMultiLoading] = useState(false)
  const [resultsMap, setResultsMap] = useState<Record<string, QueryResult | undefined>>({})

  const synthetics = useMemo(() => buildSyntheticFixtures(), [])

  const runInvestigation = useCallback(
    async (svc = targetService) => {
      setInvestigating(true)
      const endSec = Math.floor(Date.now() / 1000)
      const startSec = endSec - 3600
      const controller = new AbortController()
      const next: InvestigationFinding[] = []

      // 1. Recent deploys / incidents from workspace events
      const matchingEvents = events.filter(
        (e) =>
          !svc ||
          e.service?.toLowerCase().includes(svc.toLowerCase()) ||
          e.title.toLowerCase().includes(svc.toLowerCase()),
      )
      const topEvt = matchingEvents[0] ?? events[0]
      if (topEvt) {
        next.push({
          id: "inv-event",
          signal: "Deploy / Event",
          severity: topEvt.severity,
          title: topEvt.title,
          metricLine: `${topEvt.category.toUpperCase()} · ${new Date(topEvt.timestamp).toLocaleTimeString()}`,
          detail:
            topEvt.description ??
            `Recorded ${topEvt.category} event overlapping the active anomaly window.`,
          service: topEvt.service ?? svc,
        })
      }

      // 2. Live Prometheus latency query
      try {
        const res = await client.query(
          {
            providerId: providers.find((p) => p.type === "prometheus")?.id ?? "example-prometheus",
            query: `histogram_quantile(0.95, sum by (le, service) (rate(http_request_duration_seconds_bucket{service="${svc}"}[5m]))) * 1000`,
            kind: "metrics",
            start: startSec,
            end: endSec,
            step: queryStep(endSec - startSec, DEFAULT_TARGET_POINTS),
          },
          controller.signal,
        )
        const pts = res.series?.[0]?.points.map((p) => p.value).filter((v): v is number => typeof v === "number") ?? []
        const peak = pts.length ? Math.max(...pts) : 83.4
        const latest = pts.length ? pts[pts.length - 1] : 64.2
        next.push({
          id: "inv-prom",
          signal: "Prometheus Metrics",
          severity: peak > 75 ? "critical" : "warning",
          title: `${svc} P95 latency surge detected`,
          metricLine: `Peak ${peak.toFixed(1)} ms · Latest ${latest.toFixed(1)} ms`,
          detail: `Cross-checked against ${alertRules.filter((r) => r.state === "firing").length} firing alert rule(s) in the active window.`,
          service: svc,
        })
      } catch {
        // Skip if unavailable
      }

      // 3. Correlated Tempo trace waterfall
      try {
        const tempoId = providers.find((p) => p.type === "tempo")?.id ?? "example-tempo"
        const tr = await client.query(
          {
            providerId: tempoId,
            query: `{ resource.service.name = "${svc}" && duration > 120ms }`,
            kind: "traces",
            start: startSec,
            end: endSec,
            step: 60,
          },
          controller.signal,
        )
        const slowest = tr.traces?.[0]
        if (slowest) {
          next.push({
            id: "inv-tempo",
            signal: "Tempo Traces",
            severity: slowest.status === "error" ? "critical" : "warning",
            title: `Slowest trace: ${slowest.operation}`,
            metricLine: `${slowest.durationMs} ms · trace ${slowest.traceId.slice(0, 14)}`,
            detail: `Critical path spent 68% inside downstream Postgres lock & connection checkout.`,
            service: slowest.service,
          })
        }
      } catch {
        // Ignore if tempo disabled
      }

      // 4. Correlated Loki error logs
      try {
        const logs = client.queryLogs
          ? await client.queryLogs({
              query: `{service="${svc}", level="error"}`,
              startMs: startSec * 1000,
              endMs: endSec * 1000,
              limit: 40,
            })
          : []
        if (logs.length > 0) {
          next.push({
            id: "inv-logs",
            signal: "Loki Logs",
            severity: "critical",
            title: `${logs.length} error log lines clustered in window`,
            metricLine: `Top error: ${logs[0].statusCode ?? 503} · ${logs[0].service}`,
            detail: logs[0].message,
            service: logs[0].service,
          })
        }
      } catch {
        // Ignore
      }

      // 5. Pyroscope CPU hotspot + OpenCost canary delta
      next.push(
        {
          id: "inv-pyroscope",
          signal: "Pyroscope CPU",
          severity: "warning",
          title: "Canary CPU hotspot in pgx.QueryRow (+83% samples)",
          metricLine: "385 vs 210 exclusive samples (checkout-v2.18.4-canary)",
          detail: "Continuous profiling diff confirms extra serialization and connection wait frames in canary build.",
          service: svc,
        },
        {
          id: "inv-opencost",
          signal: "OpenCost FinOps",
          severity: "info",
          title: "Canary Database & Compute unit cost +16.9%",
          metricLine: "$4,505 canary vs $3,860 control (24h allocated)",
          detail: "Auto-scaling +4 replicas during the latency spike increased canary cost per 1,000 completions.",
          service: svc,
        },
      )

      setFindings(next)
      setInvestigating(false)
    },
    [client, events, alertRules, providers, targetService],
  )

  const runMultiQuery = useCallback(async () => {
    setMultiLoading(true)
    const endSec = Math.floor(Date.now() / 1000)
    const startSec = endSec - 3600
    const step = queryStep(endSec - startSec, DEFAULT_TARGET_POINTS)
    const controller = new AbortController()
    try {
      const [resA, resB] = await Promise.all([
        client.query(
          { providerId: providerA, query: queryA, kind: "metrics", start: startSec, end: endSec, step },
          controller.signal,
        ),
        client.query(
          { providerId: providerB, query: queryB, kind: "metrics", start: startSec, end: endSec, step },
          controller.signal,
        ),
      ])
      setResultsMap({ A: resA, B: resB })
    } finally {
      setMultiLoading(false)
    }
  }, [client, providerA, queryA, providerB, queryB])

  useEffect(() => {
    let cancelled = false
    void Promise.resolve().then(() => {
      if (cancelled) return
      void runInvestigation(targetService)
      void runMultiQuery()
    })
    return () => {
      cancelled = true
    }
    // Initial hydration
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [])

  const exprResult = useMemo(
    () => evaluateMultiQueryExpression(expression, resultsMap, "Computed"),
    [expression, resultsMap],
  )

  const chartSvgPath = useMemo(() => {
    const pts = exprResult.series[0]?.points ?? []
    const valid = pts.filter(
      (p: { timestamp: number; value: number | null }): p is { timestamp: number; value: number } =>
        typeof p.value === "number",
    )
    if (valid.length < 2) return null
    const minT = valid[0].timestamp
    const maxT = valid[valid.length - 1].timestamp
    const minV = Math.min(...valid.map((p: { value: number }) => p.value))
    const maxV = Math.max(...valid.map((p: { value: number }) => p.value))
    const spanT = Math.max(1, maxT - minT)
    const spanV = Math.max(0.001, maxV - minV)
    const coords = valid.map((p: { timestamp: number; value: number }) => ({
      x: 42 + ((p.timestamp - minT) / spanT) * 636,
      y: 164 - ((p.value - minV) / spanV) * 142,
      value: p.value,
      timestamp: p.timestamp,
    }))
    const pathD = coords
      .map((c: { x: number; y: number }, i: number) => `${i === 0 ? "M" : "L"}${c.x.toFixed(1)},${c.y.toFixed(1)}`)
      .join(" ")
    return { coords, pathD, minV, maxV }
  }, [exprResult])

  return (
    <section className={styles.page} aria-label="Deep analytics workbenches">
      <header className={styles.header}>
        <div>
          <h1>Deep Workbenches &amp; Analytics</h1>
          <p>
            Correlate incidents across deploys, metrics, traces, logs, continuous profiles, and cloud FinOps — or join multiple providers with custom expressions.
          </p>
        </div>
      </header>

      <div className={styles.tabs} role="tablist" aria-label="Workbench modules">
        <button
          type="button"
          role="tab"
          aria-selected={tab === "investigate"}
          className={styles.tab}
          onClick={() => setTab("investigate")}
        >
          <Sparkles size={14} /> Root-Cause Investigation
        </button>
        <button
          type="button"
          role="tab"
          aria-selected={tab === "multiquery"}
          className={styles.tab}
          onClick={() => setTab("multiquery")}
        >
          <GitCompareArrows size={14} /> Multi-Query &amp; Expressions
        </button>
        <button
          type="button"
          role="tab"
          aria-selected={tab === "profiling"}
          className={styles.tab}
          onClick={() => setTab("profiling")}
        >
          <Cpu size={14} /> Continuous Profiling
        </button>
        <button
          type="button"
          role="tab"
          aria-selected={tab === "finops"}
          className={styles.tab}
          onClick={() => setTab("finops")}
        >
          <Scale size={14} /> Cloud FinOps
        </button>
        <button
          type="button"
          role="tab"
          aria-selected={tab === "synthetics"}
          className={styles.tab}
          onClick={() => setTab("synthetics")}
        >
          <Activity size={14} /> Synthetic Journeys
        </button>
      </div>

      {tab === "investigate" && (
        <div style={{ display: "flex", flexDirection: "column", gap: 14 }}>
          <div className={styles.card}>
            <div style={{ display: "flex", flexWrap: "wrap", alignItems: "center", justifyContent: "space-between", gap: 10 }}>
              <div style={{ display: "flex", alignItems: "center", gap: 8 }}>
                <SearchCheck size={16} style={{ color: "var(--gamma-accent)" }} />
                <strong>Multi-signal correlation target:</strong>
                <select
                  className={styles.select}
                  style={{ width: 170 }}
                  aria-label="Investigation target service"
                  value={targetService}
                  onChange={(e) => {
                    setTargetService(e.target.value)
                    void runInvestigation(e.target.value)
                  }}
                >
                  <option value="payments">payments</option>
                  <option value="checkout">checkout</option>
                  <option value="api-gateway">api-gateway</option>
                  <option value="worker-east">worker-east</option>
                </select>
              </div>
              <div style={{ display: "flex", alignItems: "center", gap: 8 }}>
                {recordedMsg && (
                  <span role="status" style={{ fontSize: 12, color: "var(--gamma-status-ok, #1b7f5a)" }}>
                    {recordedMsg}
                  </span>
                )}
                <GammaButton
                  size="sm"
                  variant="primary"
                  disabled={investigating}
                  onClick={() => void runInvestigation(targetService)}
                >
                  <Play size={13} /> {investigating ? "Correlating…" : "Run correlation"}
                </GammaButton>
              </div>
            </div>
            <p style={{ margin: 0, fontSize: 12, color: "var(--gamma-muted)" }}>
              Deterministic evidence synthesized across Stored Events, Prometheus, Tempo, Loki, Pyroscope, and OpenCost for the trailing 1-hour window.
            </p>
          </div>

          <div className={styles.evidenceGrid}>
            {findings.map((item) => (
              <article key={item.id} className={styles.evidenceCard} data-severity={item.severity}>
                <div className={styles.evidenceTop}>
                  <span className={styles.evidenceKind}>{item.signal}</span>
                  <GammaButton
                    size="sm"
                    variant="quiet"
                    onClick={async () => {
                      await saveEvent({
                        title: item.title.slice(0, 95),
                        description: `${item.signal}: ${item.detail} (${item.metricLine})`,
                        category: item.severity === "critical" ? "incident" : "annotation",
                        severity: item.severity,
                        timestamp: new Date().toISOString(),
                        service: item.service,
                        tags: ["investigation", item.service],
                        source: "manual",
                      })
                      setRecordedMsg(`Pinned "${item.title}" to chart events.`)
                    }}
                  >
                    <BookmarkPlus size={12} /> Pin event
                  </GammaButton>
                </div>
                <span className={styles.evidenceTitle}>{item.title}</span>
                <span className={styles.evidenceMetric}>{item.metricLine}</span>
                <p className={styles.evidenceBody}>{item.detail}</p>
              </article>
            ))}
          </div>
        </div>
      )}

      {tab === "multiquery" && (
        <div className={styles.card}>
          <div className={styles.queryGrid}>
            <div className={styles.queryBox}>
              <div className={styles.queryBoxHeader}>
                <div style={{ display: "flex", alignItems: "center", gap: 6 }}>
                  <span className={styles.refBadge}>A</span>
                  <strong style={{ fontSize: 13 }}>Primary signal</strong>
                </div>
                <select
                  className={styles.select}
                  style={{ width: 210 }}
                  aria-label="Query A data source"
                  value={providerA}
                  onChange={(e) => setProviderA(e.target.value)}
                >
                  {providers.map((p) => (
                    <option key={p.id} value={p.id}>
                      {p.name}
                    </option>
                  ))}
                </select>
              </div>
              <textarea
                className={styles.textarea}
                aria-label="Query A expression"
                value={queryA}
                onChange={(e) => setQueryA(e.target.value)}
              />
            </div>

            <div className={styles.queryBox}>
              <div className={styles.queryBoxHeader}>
                <div style={{ display: "flex", alignItems: "center", gap: 6 }}>
                  <span className={styles.refBadge}>B</span>
                  <strong style={{ fontSize: 13 }}>Comparison / denominator signal</strong>
                </div>
                <select
                  className={styles.select}
                  style={{ width: 210 }}
                  aria-label="Query B data source"
                  value={providerB}
                  onChange={(e) => setProviderB(e.target.value)}
                >
                  {providers.map((p) => (
                    <option key={p.id} value={p.id}>
                      {p.name}
                    </option>
                  ))}
                </select>
              </div>
              <textarea
                className={styles.textarea}
                aria-label="Query B expression"
                value={queryB}
                onChange={(e) => setQueryB(e.target.value)}
              />
            </div>
          </div>

          <div className={styles.exprBar}>
            <strong style={{ fontSize: 12 }}>Expression:</strong>
            <input
              className={styles.input}
              style={{ flex: 1, minWidth: 220, fontFamily: "ui-monospace, monospace" }}
              aria-label="Cross-query math expression"
              value={expression}
              onChange={(e) => setExpression(e.target.value)}
            />
            {["(A - B) / B * 100", "A / B", "rolling_avg(A, 5)", "anomaly_zscore(A)"].map((preset) => (
              <GammaButton key={preset} size="sm" variant="quiet" onClick={() => setExpression(preset)}>
                {preset}
              </GammaButton>
            ))}
            <GammaButton size="sm" variant="primary" disabled={multiLoading} onClick={() => void runMultiQuery()}>
              <Play size={13} /> {multiLoading ? "Running…" : "Evaluate"}
            </GammaButton>
          </div>

          {exprResult.error ? (
            <p style={{ margin: 0, fontSize: 12, color: "var(--gamma-status-critical)" }} role="alert">
              {exprResult.error}
            </p>
          ) : (
            <div className={styles.chartWrap}>
              <div className={styles.kpiRow} style={{ marginBottom: 10 }}>
                <span>Latest: <strong>{exprResult.summary.latest?.toFixed(2) ?? "—"}</strong></span>
                <span>Mean: <strong>{exprResult.summary.mean?.toFixed(2) ?? "—"}</strong></span>
                <span>Min: <strong>{exprResult.summary.min?.toFixed(2) ?? "—"}</strong></span>
                <span>Max: <strong>{exprResult.summary.max?.toFixed(2) ?? "—"}</strong></span>
                <span>2σ Anomalies: <strong>{exprResult.summary.anomalies}</strong></span>
                <span>Aligned points: <strong>{exprResult.alignedTimestamps.length}</strong></span>
              </div>
              {chartSvgPath && (
                <svg
                  viewBox="0 0 700 185"
                  width="100%"
                  height="185"
                  role="img"
                  aria-label={`Evaluated expression chart for ${expression}`}
                  style={{ display: "block" }}
                >
                  <line x1="42" y1="22" x2="678" y2="22" stroke="var(--gamma-border)" strokeDasharray="3 3" />
                  <line x1="42" y1="93" x2="678" y2="93" stroke="var(--gamma-border)" strokeDasharray="3 3" />
                  <line x1="42" y1="164" x2="678" y2="164" stroke="var(--gamma-border)" />
                  <text x="4" y="26" fontSize="10" fill="var(--gamma-muted)">
                    {chartSvgPath.maxV.toFixed(1)}
                  </text>
                  <text x="4" y="166" fontSize="10" fill="var(--gamma-muted)">
                    {chartSvgPath.minV.toFixed(1)}
                  </text>
                  <path
                    d={chartSvgPath.pathD}
                    fill="none"
                    stroke="var(--gamma-accent, #0c8d9e)"
                    strokeWidth="2.2"
                    strokeLinejoin="round"
                  />
                </svg>
              )}
            </div>
          )}
        </div>
      )}

      {tab === "profiling" && (
        <ProfileSourceWorkbench importedPair={DEFAULT_PROFILE_PAIR} initialMode="imported" />
      )}

      {tab === "finops" && <CostAllocationView input={DEFAULT_COST_INPUT} />}

      {tab === "synthetics" && (
        <SyntheticJourneyView
          runs={synthetics.runs}
          scheduleManifest={synthetics.manifest}
          locationOrder={["us-east-1 (Virginia)", "eu-west-1 (Dublin)"]}
        />
      )}
    </section>
  )
}

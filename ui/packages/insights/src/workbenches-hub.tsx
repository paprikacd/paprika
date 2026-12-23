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
import {
  createGatewayProfileFetcher,
  type LiveProfileFetcher,
  type LiveProfilePairRequest,
} from "./profile-source"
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

  const isDemoMode = useMemo(
    () =>
      providers.length > 0 &&
      providers.every(
        (p) => p.id.startsWith("example-") || p.id.startsWith("mock-") || p.type === "mock",
      ),
    [providers],
  )

  const promProviders = useMemo(
    () => providers.filter((p) => p.capabilities.includes("metrics")),
    [providers],
  )
  const tempoProvider = useMemo(() => providers.find((p) => p.type === "tempo"), [providers])
  const pyroscopeProvider = useMemo(() => providers.find((p) => p.type === "pyroscope"), [providers])
  const opencostProvider = useMemo(() => providers.find((p) => p.type === "opencost"), [providers])
  const uptimeProvider = useMemo(() => providers.find((p) => p.type === "uptime"), [providers])

  // Investigation state
  const [targetService, setTargetService] = useState(() => (isDemoMode ? "payments" : ""))
  const [investigating, setInvestigating] = useState(false)
  const [findings, setFindings] = useState<InvestigationFinding[]>([])
  const [recordedMsg, setRecordedMsg] = useState("")

  // Multi-Query & Expression Workbench state
  const [providerA, setProviderA] = useState(() => promProviders[0]?.id ?? "")
  const [queryA, setQueryA] = useState(() =>
    isDemoMode
      ? 'histogram_quantile(0.95, sum by (le) (rate(http_request_duration_seconds_bucket{service="payments"}[5m]))) * 1000'
      : "up",
  )
  const [providerB, setProviderB] = useState(() => promProviders[1]?.id ?? promProviders[0]?.id ?? "")
  const [queryB, setQueryB] = useState(() =>
    isDemoMode
      ? 'histogram_quantile(0.95, sum by (le) (rate(http_request_duration_seconds_bucket{service="checkout"}[5m]))) * 1000'
      : "up",
  )
  const [expression, setExpression] = useState("(A - B) / B * 100")
  const [multiLoading, setMultiLoading] = useState(false)
  const [resultsMap, setResultsMap] = useState<Record<string, QueryResult | undefined>>({})

  // Live Continuous Profiling (F07) selectors
  const [controlProfileSelector, setControlProfileSelector] = useState(
    'process_cpu:cpu:nanoseconds:cpu:nanoseconds{cohort="control"}',
  )
  const [canaryProfileSelector, setCanaryProfileSelector] = useState(
    'process_cpu:cpu:nanoseconds:cpu:nanoseconds{cohort="canary"}',
  )

  const liveProfileFetcher = useMemo<LiveProfileFetcher | undefined>(() => {
    if (!pyroscopeProvider) return undefined
    if (client.compareProfiles) {
      const compare = client.compareProfiles
      return async (req, signal) => {
        const res = await compare(req, signal)
        return { control: res.control, canary: res.canary }
      }
    }
    return createGatewayProfileFetcher(client)
  }, [client, pyroscopeProvider])

  const liveProfileRequest = useMemo<LiveProfilePairRequest | undefined>(() => {
    if (!pyroscopeProvider) return undefined
    const end = new Date()
    const start = new Date(end.getTime() - 15 * 60_000)
    return {
      providerId: pyroscopeProvider.id,
      service: targetService.trim() || pyroscopeProvider.name,
      environment: "live",
      controlSelector: controlProfileSelector,
      canarySelector: canaryProfileSelector,
      rangeStartIso: start.toISOString(),
      rangeEndIso: end.toISOString(),
    }
  }, [pyroscopeProvider, targetService, controlProfileSelector, canaryProfileSelector])

  // Live OpenCost FinOps (F11) state
  const [liveCostInput, setLiveCostInput] = useState<CostAllocationLedgerInput | null>(null)
  const [liveCostLoading, setLiveCostLoading] = useState(false)
  const [liveCostError, setLiveCostError] = useState<string | null>(null)

  const loadLiveCost = useCallback(async () => {
    if (!opencostProvider) return
    setLiveCostLoading(true)
    setLiveCostError(null)
    const endSec = Math.floor(Date.now() / 1000)
    const startSec = endSec - 86_400
    const controller = new AbortController()
    try {
      const res = await client.query(
        {
          providerId: opencostProvider.id,
          kind: "records",
          query: "24h",
          start: startSec,
          end: endSec,
          step: 1,
        },
        controller.signal,
      )
      if (!res.records || res.records.rows.length === 0) {
        setLiveCostInput(null)
        setLiveCostError("OpenCost returned no allocation rows for the trailing 24h window.")
        return
      }
      if (!client.evaluateCostAllocation) {
        setLiveCostError("Cost allocation evaluation endpoint is unavailable on this client.")
        return
      }
      const ledger = await client.evaluateCostAllocation(
        {
          openCostFrame: res.records,
          windowLabel: `24h · ${opencostProvider.name}`,
          outcomes: {
            controlAttempts: 0,
            canaryAttempts: 0,
            controlCompletions: 0,
            canaryCompletions: 0,
            retries: 0,
            windowCompatible: false,
          },
        },
        controller.signal,
      )
      setLiveCostInput({
        currency: ledger.currency,
        currencySymbol: ledger.currency === "EUR" ? "€" : ledger.currency === "GBP" ? "£" : "$",
        intervalHours: ledger.intervalHours,
        basis: ledger.basis,
        windowLabel: ledger.windowLabel ?? `24h · ${opencostProvider.name}`,
        rows: ledger.rows.map((r) => ({
          category: r.category,
          control: r.control,
          canary: r.canary,
          unallocated: r.unallocated,
          allocationRule: r.allocationRule,
        })),
        outcomes: {
          controlAttempts: 0,
          canaryAttempts: 0,
          controlCompletions: 0,
          canaryCompletions: 0,
          retries: 0,
          windowCompatible: false,
        },
      })
    } catch (err) {
      setLiveCostInput(null)
      setLiveCostError(
        err instanceof Error && err.message ? err.message : "Failed to load live OpenCost allocations.",
      )
    } finally {
      setLiveCostLoading(false)
    }
  }, [client, opencostProvider])

  // Live Synthetic Journeys (F08) state
  const [liveRuns, setLiveRuns] = useState<RecordedJourneyRun[] | null>(null)
  const [liveRunsLoading, setLiveRunsLoading] = useState(false)
  const [liveRunsError, setLiveRunsError] = useState<string | null>(null)

  const loadLiveSynthetics = useCallback(async () => {
    if (!uptimeProvider) return
    setLiveRunsLoading(true)
    setLiveRunsError(null)
    const endSec = Math.floor(Date.now() / 1000)
    const startSec = endSec - 3600
    const controller = new AbortController()
    try {
      const res = await client.query(
        {
          providerId: uptimeProvider.id,
          kind: "records",
          query: JSON.stringify({ operation: "checks", args: { limit: 50 } }),
          start: startSec,
          end: endSec,
          step: 1,
        },
        controller.signal,
      )
      if (!res.records || res.records.rows.length === 0) {
        setLiveRuns([])
        return
      }
      const cols = new Map<string, number>()
      res.records.columns.forEach((c, idx) => cols.set(c.key, idx))
      const cellStr = (row: (string | number | boolean | null)[], ...keys: string[]) => {
        for (const k of keys) {
          const i = cols.get(k)
          if (i !== undefined && typeof row[i] === "string" && row[i]) return row[i] as string
        }
        return ""
      }
      const cellNum = (row: (string | number | boolean | null)[], ...keys: string[]) => {
        for (const k of keys) {
          const i = cols.get(k)
          if (i !== undefined && typeof row[i] === "number" && Number.isFinite(row[i])) return row[i] as number
        }
        return 0
      }
      const mapped: RecordedJourneyRun[] = res.records.rows.map((row, idx) => {
        const status = cellStr(row, "status", "outcome", "state").toLowerCase()
        const failed = status.includes("fail") || status.includes("down") || status.includes("error")
        const elapsedMs = Math.max(1, Math.round(cellNum(row, "latency_ms", "duration_ms", "response_time_ms") || 1))
        const name = cellStr(row, "name", "service_name", "service", "id") || `check-${idx + 1}`
        const location = cellStr(row, "region", "location", "probe") || "default"
        const startISO = cellStr(row, "checked_at", "timestamp", "time") || new Date(endSec * 1000).toISOString()
        return {
          runId: cellStr(row, "id", "run_id") || `uptime-${idx + 1}`,
          trafficClass: "test_traffic",
          journeyId: name,
          journeyVersion: "live",
          runnerVersion: uptimeProvider.name,
          browserVersion: "http-check",
          assertionRevision: "live",
          location,
          scheduleId: uptimeProvider.id,
          startTimeUTC: startISO,
          outcome: failed ? "failed" : "passed",
          keyOutcome: failed ? `Check ${name} reported ${status || "error"}` : `Check ${name} healthy (${elapsedMs} ms)`,
          elapsedMs,
          steps: [{ order: 1, name, offsetMs: 0, durationMs: elapsedMs, status: failed ? "failed" : "passed" }],
          artifacts: [],
        }
      })
      if (client.summarizeSyntheticJourneys && mapped.length > 0) {
        const summarized = await client.summarizeSyntheticJourneys({ runs: mapped }, controller.signal)
        setLiveRuns(summarized.validatedRuns)
      } else {
        setLiveRuns(mapped)
      }
    } catch (err) {
      setLiveRuns(null)
      setLiveRunsError(
        err instanceof Error && err.message ? err.message : "Failed to load live Uptime check runs.",
      )
    } finally {
      setLiveRunsLoading(false)
    }
  }, [client, uptimeProvider])

  const synthetics = useMemo(() => (isDemoMode ? buildSyntheticFixtures() : null), [isDemoMode])

  const selectTab = useCallback(
    (nextTab: WorkbenchTab) => {
      setTab(nextTab)
      if (nextTab === "finops" && opencostProvider && !liveCostInput && !liveCostLoading && !liveCostError) {
        void loadLiveCost()
      }
      if (nextTab === "synthetics" && uptimeProvider && liveRuns === null && !liveRunsLoading && !liveRunsError) {
        void loadLiveSynthetics()
      }
    },
    [
      opencostProvider,
      liveCostInput,
      liveCostLoading,
      liveCostError,
      loadLiveCost,
      uptimeProvider,
      liveRuns,
      liveRunsLoading,
      liveRunsError,
      loadLiveSynthetics,
    ],
  )

  const runInvestigation = useCallback(
    async (svc = targetService) => {
      setInvestigating(true)
      const trimmedSvc = svc.trim()
      const endSec = Math.floor(Date.now() / 1000)
      const startSec = endSec - 3600
      const controller = new AbortController()
      const next: InvestigationFinding[] = []

      // 1. Recent deploys / incidents from workspace events
      const matchingEvents = events.filter(
        (e) =>
          !trimmedSvc ||
          e.service?.toLowerCase().includes(trimmedSvc.toLowerCase()) ||
          e.title.toLowerCase().includes(trimmedSvc.toLowerCase()),
      )
      const topEvt = matchingEvents[0]
      if (topEvt) {
        next.push({
          id: "inv-event",
          signal: "Deploy / Event",
          severity: topEvt.severity,
          title: topEvt.title,
          metricLine: `${topEvt.category.toUpperCase()} · ${new Date(topEvt.timestamp).toLocaleTimeString()}`,
          detail:
            topEvt.description ??
            `Recorded ${topEvt.category} event overlapping the active window.`,
          service: topEvt.service ?? (trimmedSvc || "fleet"),
        })
      }

      // 2. Live Prometheus latency query (only when a Prometheus provider exists and returns data)
      const promProvider = providers.find((p) => p.type === "prometheus")
      if (promProvider) {
        try {
          const promExpr = trimmedSvc
            ? `histogram_quantile(0.95, sum by (le, service) (rate(http_request_duration_seconds_bucket{service="${trimmedSvc}"}[5m]))) * 1000`
            : "histogram_quantile(0.95, sum by (le) (rate(http_request_duration_seconds_bucket[5m]))) * 1000"
          const res = await client.query(
            {
              providerId: promProvider.id,
              query: promExpr,
              kind: "metrics",
              start: startSec,
              end: endSec,
              step: queryStep(endSec - startSec, DEFAULT_TARGET_POINTS),
            },
            controller.signal,
          )
          const pts =
            res.series?.[0]?.points
              .map((p) => p.value)
              .filter((v): v is number => typeof v === "number") ?? []
          if (pts.length > 0) {
            const peak = Math.max(...pts)
            const latest = pts[pts.length - 1]
            next.push({
              id: "inv-prom",
              signal: "Prometheus Metrics",
              severity: peak > 250 ? "critical" : peak > 100 ? "warning" : "info",
              title: `${trimmedSvc || "Fleet"} P95 HTTP latency observed`,
              metricLine: `Peak ${peak.toFixed(1)} ms · Latest ${latest.toFixed(1)} ms`,
              detail: `Observed ${pts.length} samples across ${alertRules.filter((r) => r.state === "firing").length} firing alert rule(s) in the trailing 1h window.`,
              service: trimmedSvc || "fleet",
            })
          }
        } catch {
          // Skip when metric series unavailable
        }
      }

      // 3. Correlated Tempo trace waterfall (only when a Tempo provider is configured)
      if (tempoProvider) {
        try {
          const traceExpr = trimmedSvc
            ? `{ resource.service.name = "${trimmedSvc}" && duration > 120ms }`
            : "{ duration > 120ms }"
          const tr = await client.query(
            {
              providerId: tempoProvider.id,
              query: traceExpr,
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
              detail: `Observed ${slowest.operation} on ${slowest.service} in ${slowest.durationMs} ms (status: ${slowest.status}).`,
              service: slowest.service,
            })
          }
        } catch {
          // Skip when Tempo unavailable
        }
      }

      // 4. Correlated Loki error logs
      if (client.queryLogs) {
        try {
          const logExpr = trimmedSvc
            ? `{service="${trimmedSvc}", level="error"}`
            : '{level="error"}'
          const logs = await client.queryLogs({
            query: logExpr,
            startMs: startSec * 1000,
            endMs: endSec * 1000,
            limit: 40,
          })
          if (logs.length > 0) {
            next.push({
              id: "inv-logs",
              signal: "Loki Logs",
              severity: "critical",
              title: `${logs.length} error log lines clustered in window`,
              metricLine: `Latest error · ${logs[0].service}`,
              detail: logs[0].message,
              service: logs[0].service,
            })
          }
        } catch {
          // Skip when no Loki provider is configured
        }
      }

      // 5. Demo-only synthetic Pyroscope/OpenCost findings (strictly gated to demo/mock mode)
      if (isDemoMode) {
        next.push(
          {
            id: "inv-pyroscope",
            signal: "Pyroscope CPU",
            severity: "warning",
            title: "Canary CPU hotspot in pgx.QueryRow (+83% samples)",
            metricLine: "385 vs 210 exclusive samples (checkout-v2.18.4-canary)",
            detail:
              "Continuous profiling diff confirms extra serialization and connection wait frames in canary build.",
            service: trimmedSvc || "payments",
          },
          {
            id: "inv-opencost",
            signal: "OpenCost FinOps",
            severity: "info",
            title: "Canary Database & Compute unit cost +16.9%",
            metricLine: "$4,505 canary vs $3,860 control (24h allocated)",
            detail:
              "Auto-scaling +4 replicas during the latency spike increased canary cost per 1,000 completions.",
            service: trimmedSvc || "payments",
          },
        )
      }

      setFindings(next)
      setInvestigating(false)
    },
    [client, events, alertRules, providers, tempoProvider, targetService, isDemoMode],
  )

  const runMultiQuery = useCallback(async () => {
    if (!providerA || !providerB) return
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
          onClick={() => selectTab("investigate")}
        >
          <Sparkles size={14} /> Root-Cause Investigation
        </button>
        <button
          type="button"
          role="tab"
          aria-selected={tab === "multiquery"}
          className={styles.tab}
          onClick={() => selectTab("multiquery")}
        >
          <GitCompareArrows size={14} /> Multi-Query &amp; Expressions
        </button>
        <button
          type="button"
          role="tab"
          aria-selected={tab === "profiling"}
          className={styles.tab}
          onClick={() => selectTab("profiling")}
        >
          <Cpu size={14} /> Continuous Profiling
        </button>
        <button
          type="button"
          role="tab"
          aria-selected={tab === "finops"}
          className={styles.tab}
          onClick={() => selectTab("finops")}
        >
          <Scale size={14} /> Cloud FinOps
        </button>
        <button
          type="button"
          role="tab"
          aria-selected={tab === "synthetics"}
          className={styles.tab}
          onClick={() => selectTab("synthetics")}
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
                <input
                  className={styles.input}
                  style={{ width: 200 }}
                  aria-label="Investigation target service"
                  placeholder="All services (or filter)"
                  value={targetService}
                  onChange={(e) => setTargetService(e.target.value)}
                />
              </div>
              <div style={{ display: "flex", alignItems: "center", gap: 8 }}>
                {recordedMsg && (
                  <span role="status" style={{ fontSize: 12, color: "var(--gamma-status-ok, #4b9864)" }}>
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

          {findings.length === 0 && !investigating ? (
            <div className={styles.card}>
              <p style={{ margin: 0, fontSize: 13, color: "var(--gamma-muted)" }}>
                No correlated anomalies observed in the trailing 1-hour window across your configured providers
                {targetService.trim() ? ` for service "${targetService.trim()}"` : ""}.
              </p>
            </div>
          ) : (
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
          )}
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
                    stroke="var(--gamma-accent, #0f1115)"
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
        <div style={{ display: "flex", flexDirection: "column", gap: 12 }}>
          {pyroscopeProvider && (
            <div className={styles.card}>
              <div style={{ display: "flex", flexWrap: "wrap", gap: 10, alignItems: "center" }}>
                <label style={{ display: "flex", flexDirection: "column", gap: 4, flex: 1, minWidth: 220, fontSize: 12 }}>
                  <span>Control Pyroscope selector ({pyroscopeProvider.name})</span>
                  <input
                    className={styles.input}
                    aria-label="Control profile selector"
                    value={controlProfileSelector}
                    onChange={(e) => setControlProfileSelector(e.target.value)}
                  />
                </label>
                <label style={{ display: "flex", flexDirection: "column", gap: 4, flex: 1, minWidth: 220, fontSize: 12 }}>
                  <span>Canary Pyroscope selector</span>
                  <input
                    className={styles.input}
                    aria-label="Canary profile selector"
                    value={canaryProfileSelector}
                    onChange={(e) => setCanaryProfileSelector(e.target.value)}
                  />
                </label>
              </div>
            </div>
          )}
          <ProfileSourceWorkbench
            liveFetcher={liveProfileFetcher}
            liveRequest={liveProfileRequest}
            importedPair={isDemoMode ? DEFAULT_PROFILE_PAIR : undefined}
            initialMode={pyroscopeProvider || !isDemoMode ? "live" : "imported"}
          />
        </div>
      )}

      {tab === "finops" &&
        (isDemoMode ? (
          <CostAllocationView input={DEFAULT_COST_INPUT} />
        ) : liveCostInput ? (
          <CostAllocationView input={liveCostInput} />
        ) : (
          <div className={styles.card}>
            <div style={{ display: "flex", alignItems: "center", justifyContent: "space-between", gap: 10 }}>
              <strong>Cloud FinOps (OpenCost)</strong>
              {opencostProvider && (
                <GammaButton size="sm" variant="primary" disabled={liveCostLoading} onClick={() => void loadLiveCost()}>
                  <Play size={13} /> {liveCostLoading ? "Loading…" : "Reload 24h allocation"}
                </GammaButton>
              )}
            </div>
            <p style={{ margin: 0, fontSize: 13, color: "var(--gamma-muted)" }}>
              {liveCostLoading
                ? "Fetching 24h Kubernetes cost allocations from OpenCost…"
                : liveCostError
                  ? liveCostError
                  : "No OpenCost provider is configured. Register an opencost ObservabilityProvider to evaluate live cohort unit economics."}
            </p>
          </div>
        ))}

      {tab === "synthetics" &&
        (isDemoMode && synthetics ? (
          <SyntheticJourneyView
            runs={synthetics.runs}
            scheduleManifest={synthetics.manifest}
            locationOrder={["us-east-1 (Virginia)", "eu-west-1 (Dublin)"]}
          />
        ) : liveRuns && liveRuns.length > 0 ? (
          <SyntheticJourneyView runs={liveRuns} />
        ) : (
          <div className={styles.card}>
            <div style={{ display: "flex", alignItems: "center", justifyContent: "space-between", gap: 10 }}>
              <strong>Synthetic Journeys &amp; Uptime</strong>
              {uptimeProvider && (
                <GammaButton size="sm" variant="primary" disabled={liveRunsLoading} onClick={() => void loadLiveSynthetics()}>
                  <Play size={13} /> {liveRunsLoading ? "Loading…" : "Reload checks"}
                </GammaButton>
              )}
            </div>
            <p style={{ margin: 0, fontSize: 13, color: "var(--gamma-muted)" }}>
              {liveRunsLoading
                ? "Fetching live Uptime checks…"
                : liveRunsError
                  ? liveRunsError
                  : uptimeProvider
                    ? "No synthetic journey check runs were returned for the trailing 1-hour window."
                    : "No Uptime or synthetic journey provider is configured. Register an uptime ObservabilityProvider to inspect live checks."}
            </p>
          </div>
        ))}
    </section>
  )
}

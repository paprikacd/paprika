"use client"

import { useCallback, useEffect, useMemo, useState } from "react"
import { createPromiseClient } from "@connectrpc/connect"

import { IntelligenceService } from "@/gen/paprika/intelligence/v1/intelligence_connect"
import type {
  AIWorkloadTraceWorkspace,
  MissionDashboardPlan,
  ResilienceRiskWorkspace,
} from "@/gen/paprika/intelligence/v1/intelligence_pb"
import { Blueprint, BoardHeader } from "@/components/ui/blueprint"
import { ConsoleButton } from "@/components/ui/console-button"
import { StatusPill } from "@/components/ui/status-chip"
import { createTransport } from "@/lib/transport"
import type { StatusTone } from "@/lib/status-tone"

interface ScopedProps {
  namespace: string
  project: string
}

function riskTone(kind: string): StatusTone {
  switch (kind) {
    case "observed_degradation":
    case "blocker":
    case "error":
      return "failed"
    case "inferred_risk":
    case "warning":
    case "degraded":
      return "degraded"
    case "ok":
      return "healthy"
    default:
      return "pending"
  }
}

export function MissionDashboardWorkbench({ namespace, project }: ScopedProps) {
  const client = useMemo(() => createPromiseClient(IntelligenceService, createTransport()), [])
  const [objective, setObjective] = useState("Investigate service latency and release health")
  const [plan, setPlan] = useState<MissionDashboardPlan | null>(null)
  const [busy, setBusy] = useState(false)
  const [errorBanner, setErrorBanner] = useState<string | null>(null)

  const compile = useCallback(
    async (obj: string) => {
      setBusy(true)
      try {
        const res = await client.compileMissionDashboard({
          namespace,
          project,
          objective: obj,
          requestedCapabilities: ["timeseries", "trace_waterfall", "diff_ledger"],
        })
        if (res.plan) setPlan(res.plan)
        setErrorBanner(null)
      } catch (err) {
        setErrorBanner(err instanceof Error ? err.message : "Failed to compile mission dashboard")
      } finally {
        setBusy(false)
      }
    },
    [client, namespace, project]
  )

  useEffect(() => {
    let cancelled = false
    async function load() {
      try {
        const res = await client.compileMissionDashboard({
          namespace,
          project,
          objective: "Investigate service latency and release health",
          requestedCapabilities: ["timeseries", "trace_waterfall", "diff_ledger"],
        })
        if (!cancelled && res.plan) setPlan(res.plan)
      } catch (err) {
        if (!cancelled) setErrorBanner(err instanceof Error ? err.message : "Failed to compile mission dashboard")
      }
    }
    void load()
    return () => {
      cancelled = true
    }
  }, [client, namespace, project])

  return (
    <div className="space-y-4">
      <Blueprint>
        <BoardHeader index="DISCOVERY · #274" title="Adaptive mission dashboards" meta="Draft compiler · Apply/Save safe" />
        <div className="space-y-3 p-4">
          <div className="flex flex-col gap-2 sm:flex-row sm:items-end">
            <label className="min-w-0 flex-1 space-y-1">
              <span className="block font-mono text-label font-semibold text-steel-700 uppercase">
                Investigation objective
              </span>
              <input
                type="text"
                value={objective}
                onChange={(e) => setObjective(e.target.value)}
                className="w-full border border-rule bg-card px-3 py-1.5 text-xs text-foreground"
              />
            </label>
            <ConsoleButton tone="primary" disabled={busy} onClick={() => void compile(objective)}>
              {busy ? "Compiling…" : "Compile editable draft"}
            </ConsoleButton>
          </div>
          {errorBanner ? <div role="alert" className="border border-red-300 bg-red-50 px-3 py-2 text-xs text-red-900">{errorBanner}</div> : null}
          {plan ? (
            <p className="border border-rule bg-inset/50 px-3 py-2 text-xs text-neutral-700">
              {plan.applySaveNotice} (draft_only={String(plan.draftOnly)}, auto_saved={String(plan.autoSaved)})
            </p>
          ) : null}
        </div>
      </Blueprint>

      {plan ? (
        <>
          <Blueprint>
            <BoardHeader index="DISCOVERED SOURCES & REPAIRS" title={plan.windowSummary} meta={`${plan.widgets.length} widgets · ${plan.repairs.length} repairs`} />
            <div className="grid gap-4 p-4 md:grid-cols-2">
              <div className="space-y-2 text-xs">
                <p className="font-mono text-label font-semibold text-steel-700 uppercase">Discovered fields</p>
                <ul className="space-y-1.5">
                  {plan.discoveredFields.map((f) => (
                    <li key={`${f.provider}-${f.fieldName}`} className="border border-rule bg-card p-2">
                      <div className="flex flex-wrap items-center justify-between gap-1">
                        <span className="font-mono font-semibold text-foreground">{f.fieldName}</span>
                        <StatusPill tone={f.available ? "healthy" : "missing"} label={f.available ? "available" : "missing"} />
                      </div>
                      <p className="font-mono text-[11px] text-neutral-600">{f.provider} · unit: {f.unit} · {f.population}</p>
                    </li>
                  ))}
                </ul>
              </div>
              <div className="space-y-2 text-xs">
                <p className="font-mono text-label font-semibold text-steel-700 uppercase">Actionable repairs &amp; evaluation</p>
                <div className="grid grid-cols-3 gap-2 font-mono text-[11px]">
                  <div className="border border-rule bg-inset/40 p-2">
                    <span className="block text-[10px] text-neutral-600">Completeness</span>
                    <span className="font-semibold">{((plan.evaluation?.completenessScore ?? 0) * 100).toFixed(0)}%</span>
                  </div>
                  <div className="border border-rule bg-inset/40 p-2">
                    <span className="block text-[10px] text-neutral-600">Binding accuracy</span>
                    <span className="font-semibold">{((plan.evaluation?.bindingCorrectnessScore ?? 0) * 100).toFixed(0)}%</span>
                  </div>
                  <div className="border border-rule bg-inset/40 p-2">
                    <span className="block text-[10px] text-neutral-600">Repair edits</span>
                    <span className="font-semibold">{plan.evaluation?.correctionEffortEdits ?? 0}</span>
                  </div>
                </div>
                <ul className="space-y-1.5">
                  {plan.repairs.map((r) => (
                    <li key={`${r.issueCode}-${r.summary}`} className="border border-amber-200 bg-amber-50/50 p-2">
                      <div className="flex items-center justify-between gap-2">
                        <span className="font-mono text-[11px] font-semibold uppercase">{r.issueCode}</span>
                        <StatusPill tone={riskTone(r.severity)} label={r.severity} />
                      </div>
                      <p className="mt-0.5 text-neutral-800">{r.summary}</p>
                      <p className="mt-0.5 font-mono text-[11px] text-steel-800">Repair: {r.repair}</p>
                    </li>
                  ))}
                </ul>
              </div>
            </div>
          </Blueprint>

          <Blueprint>
            <BoardHeader index="COMPILED CANONICAL DRAFT" title="Editable widget bindings & responsive priority" meta={plan.planId} />
            <div className="grid gap-3 p-4 md:grid-cols-2">
              {plan.widgets.map((w) => (
                <article key={w.widgetId} className="space-y-1.5 border border-rule bg-card p-3 text-xs">
                  <div className="flex flex-wrap items-center justify-between gap-1">
                    <span className="font-semibold text-foreground">{w.title}</span>
                    <div className="flex gap-1">
                      <StatusPill tone="progressing" label={w.rendererCapability} />
                      <StatusPill tone="pending" label={w.responsivePriority} />
                    </div>
                  </div>
                  <pre className="overflow-x-auto border border-rule bg-inset/40 p-2 font-mono text-[10px] whitespace-pre-wrap">{w.queryBinding}</pre>
                  <p className="font-mono text-[11px] text-neutral-600">
                    Unit: {w.unit} · Cohort: {w.population} · Source: {w.provenance}
                  </p>
                </article>
              ))}
            </div>
          </Blueprint>
        </>
      ) : (
        <div className="h-48 animate-pulse border border-rule bg-inset" />
      )}
    </div>
  )
}

export function ResilienceRiskWorkbench({ namespace, project }: ScopedProps) {
  const client = useMemo(() => createPromiseClient(IntelligenceService, createTransport()), [])
  const [ws, setWs] = useState<ResilienceRiskWorkspace | null>(null)
  const [errorBanner, setErrorBanner] = useState<string | null>(null)

  useEffect(() => {
    let cancelled = false
    async function load() {
      try {
        const res = await client.getResilienceRiskWorkspace({ namespace, project })
        if (!cancelled && res.workspace) setWs(res.workspace)
      } catch (err) {
        if (!cancelled) setErrorBanner(err instanceof Error ? err.message : "Failed to load resilience workspace")
      }
    }
    void load()
    return () => {
      cancelled = true
    }
  }, [client, namespace, project])

  if (!ws) return <div className="h-48 animate-pulse border border-rule bg-inset" />

  return (
    <div className="space-y-4">
      <Blueprint>
        <BoardHeader index="DISCOVERY · #275" title="Emerging resilience risks & bounded experiments" meta={`Autonomous dispatch blocked: ${String(ws.autonomousDispatchBlocked)}`} />
        <div className="space-y-3 p-4 text-xs">
          {errorBanner ? <div role="alert" className="border border-red-300 bg-red-50 px-3 py-2 text-red-900">{errorBanner}</div> : null}
          <p className="border border-rule bg-inset/50 p-3 text-neutral-700">{ws.noAutoRemediationNotice}</p>
          <div className="grid grid-cols-2 gap-2 font-mono sm:grid-cols-4">
            <div className="border border-rule bg-card p-2.5">
              <span className="block text-[10px] text-neutral-600 uppercase">False alarm rate</span>
              <span className="text-sm font-semibold">{((ws.evaluation?.falseAlarmRate ?? 0) * 100).toFixed(0)}%</span>
            </div>
            <div className="border border-rule bg-card p-2.5">
              <span className="block text-[10px] text-neutral-600 uppercase">Useful lead time</span>
              <span className="text-sm font-semibold">{ws.evaluation?.usefulLeadTimeMinutes ?? 0} min</span>
            </div>
            <div className="border border-rule bg-card p-2.5">
              <span className="block text-[10px] text-neutral-600 uppercase">Operator burden</span>
              <span className="text-sm font-semibold">{(ws.evaluation?.operatorBurdenScore ?? 0).toFixed(2)}</span>
            </div>
            <div className="border border-rule bg-card p-2.5">
              <span className="block text-[10px] text-neutral-600 uppercase">Verified experiments</span>
              <span className="text-sm font-semibold">{ws.evaluation?.verifiedExperimentsCount ?? 0}/{ws.evaluation?.evaluatedScenarios ?? 0}</span>
            </div>
          </div>
        </div>
      </Blueprint>

      <Blueprint>
        <BoardHeader index="RANKED CONCERNS" title="Reused #233 capacity, #236 drift & #242 preflight evidence" meta={`${ws.concerns.length} concerns`} />
        <div className="space-y-3 p-4 text-xs">
          {ws.concerns.length === 0 ? (
            <p className="border border-rule bg-inset/40 p-4 text-neutral-600">
              No active resilience concerns observed in this scope across {ws.evaluation?.evaluatedScenarios ?? 0} evaluated resource(s).
            </p>
          ) : null}
          {ws.concerns.map((c) => (
            <article key={c.concernId} className="space-y-2 border border-rule bg-card p-3">
              <div className="flex flex-wrap items-center justify-between gap-2">
                <h3 className="font-semibold text-foreground">#{c.rank} {c.title}</h3>
                <div className="flex flex-wrap gap-1">
                  <StatusPill tone={riskTone(c.epistemicKind)} label={c.epistemicKind.replace("_", " ")} />
                  <StatusPill tone="pending" label={c.riskClass.replace("_", " ")} />
                </div>
              </div>
              <p className="font-mono text-[11px] text-neutral-600">
                Target: {c.targetResource} · Owner: {c.sourceOwner} · Coverage: {c.coverageSummary} · Freshness: {c.freshnessSeconds}s
              </p>
              <p className="text-neutral-800">{c.rankingRationale}</p>
              <div className="grid gap-2 md:grid-cols-2">
                <div className="border border-rule bg-inset/40 p-2">
                  <p className="font-mono text-[10px] font-semibold text-foreground uppercase">Supporting evidence</p>
                  <ul className="mt-1 list-disc pl-4 text-[11px] text-neutral-700">
                    {c.supportingEvidence.map((s) => <li key={s}>{s}</li>)}
                  </ul>
                </div>
                <div className="border border-rule bg-inset/40 p-2">
                  <p className="font-mono text-[10px] font-semibold text-amber-900 uppercase">Contradicting / mitigating</p>
                  <ul className="mt-1 list-disc pl-4 text-[11px] text-neutral-700">
                    {c.contradictingEvidence.map((s) => <li key={s}>{s}</li>)}
                  </ul>
                </div>
              </div>
              <p className="border border-rule bg-inset/60 p-2 font-mono text-[11px] text-steel-900">
                Bounded next experiment: {c.proposedExperiment} ({c.targetBoundPlanRef} · {c.autonomousActionPolicy})
              </p>
            </article>
          ))}
        </div>
      </Blueprint>
    </div>
  )
}

export function AIWorkloadTraceWorkbench({ namespace, project }: ScopedProps) {
  const client = useMemo(() => createPromiseClient(IntelligenceService, createTransport()), [])
  const [ws, setWs] = useState<AIWorkloadTraceWorkspace | null>(null)
  const [errorBanner, setErrorBanner] = useState<string | null>(null)

  useEffect(() => {
    let cancelled = false
    async function load() {
      try {
        const res = await client.getAIWorkloadTraceFixture({ namespace, project })
        if (!cancelled && res.workspace) setWs(res.workspace)
      } catch (err) {
        if (!cancelled) setErrorBanner(err instanceof Error ? err.message : "Failed to load AI workload trace")
      }
    }
    void load()
    return () => {
      cancelled = true
    }
  }, [client, namespace, project])

  if (!ws) return <div className="h-48 animate-pulse border border-rule bg-inset" />

  return (
    <div className="space-y-4">
      <Blueprint>
        <BoardHeader index="DISCOVERY · #276" title="AI workload tracing — retrieval, models, tools, cost & outcomes" meta={ws.traceId ? `${ws.traceId} · ${ws.application}` : "Uninstrumented"} />
        <div className="space-y-3 p-4 text-xs">
          {errorBanner ? <div role="alert" className="border border-red-300 bg-red-50 px-3 py-2 text-red-900">{errorBanner}</div> : null}
          <div className="grid gap-2 border border-rule bg-inset/50 p-3 md:grid-cols-2">
            <p><span className="font-mono font-semibold uppercase">Privacy &amp; retention: </span>{ws.privacyNotice}</p>
            <p><span className="font-mono font-semibold uppercase">Distinct axes: </span>{ws.missingMetricNote}</p>
          </div>
          <div className="grid grid-cols-1 gap-2 font-mono sm:grid-cols-3">
            <div className="border border-rule bg-card p-2.5">
              <span className="block text-[10px] text-neutral-600 uppercase">Measured latency</span>
              <span className="text-sm font-semibold text-foreground">{ws.spans.length > 0 ? `${ws.totalLatencyMs} ms` : "Unavailable"}</span>
            </div>
            <div className="border border-rule bg-card p-2.5">
              <span className="block text-[10px] text-neutral-600 uppercase">Billed cost</span>
              <span className="text-sm font-semibold text-foreground">{ws.costAvailable ? `$${ws.billedCostUsd.toFixed(4)}` : "Unavailable"}</span>
            </div>
            <div className="border border-rule bg-card p-2.5">
              <span className="block text-[10px] text-neutral-600 uppercase">Evaluated quality</span>
              <span className="text-sm font-semibold text-foreground">{ws.evalAvailable ? `${ws.evalScore.toFixed(2)} groundedness` : "Unavailable"}</span>
            </div>
          </div>
        </div>
      </Blueprint>

      <Blueprint>
        <BoardHeader index="SPAN WATERFALL" title="Retrieval → Model → Tool → Synthesis" meta={`Raw prompts: ${String(ws.privacyPolicy?.rawPromptsCaptured ?? false)}`} />
        <div className="overflow-x-auto p-4">
          <table className="w-full border-collapse text-left text-xs">
            <thead>
              <tr className="border-b border-rule font-mono text-[11px] text-neutral-600">
                <th className="py-1.5 pr-3">Span / Stage</th>
                <th className="py-1.5 pr-3">Revisions</th>
                <th className="py-1.5 pr-3">Latency</th>
                <th className="py-1.5 pr-3">Usage / Cost</th>
                <th className="py-1.5">Evaluation</th>
              </tr>
            </thead>
            <tbody>
              {ws.spans.length === 0 ? (
                <tr>
                  <td colSpan={5} className="py-4 text-center text-neutral-600">
                    No GenAI trace spans captured in this scope yet. Connect an OTel GenAI trace source to inspect live model, retrieval, and tool spans.
                  </td>
                </tr>
              ) : null}
              {ws.spans.map((sp) => (
                <tr key={sp.spanId} className="border-b border-rule/50">
                  <td className="py-1.5 pr-3">
                    <span className="font-mono font-semibold text-foreground">{sp.name}</span>
                    <span className="block font-mono text-[10px] text-neutral-500">{sp.stageKind} · parent: {sp.parentSpanId || "root"}</span>
                  </td>
                  <td className="py-1.5 pr-3 font-mono text-[11px]">
                    {[sp.modelRevision, sp.promptRevision, sp.servingRevision].filter(Boolean).join(" · ")}
                  </td>
                  <td className="py-1.5 pr-3 font-mono font-semibold">{sp.latencyMs} {sp.latencyUnit}</td>
                  <td className="py-1.5 pr-3 font-mono text-[11px]">
                    {sp.costAvailable ? `${sp.inputTokens}→${sp.outputTokens} tok ($${sp.billedCostUsd.toFixed(4)})` : "Unavailable (not 0)"}
                  </td>
                  <td className="py-1.5 font-mono text-[11px]">
                    {sp.evalAvailable ? sp.evalLabel : <StatusPill tone="missing" label={sp.evalLabel || "unavailable"} />}
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      </Blueprint>

      <Blueprint>
        <BoardHeader index="COHORT COMPARISON & ADAPTER GAPS" title="Compatible revision cohorts" meta={`${ws.privacyPolicy?.retentionDays ?? 14}d retention`} />
        <div className="space-y-3 p-4 text-xs">
          <div className="overflow-x-auto">
            <table className="w-full border-collapse text-left font-mono text-xs">
              <thead>
                <tr className="border-b border-rule text-[11px] text-neutral-600">
                  <th className="py-1.5 pr-3">Cohort</th>
                  <th className="py-1.5 pr-3">Latency p95</th>
                  <th className="py-1.5 pr-3">Avg cost</th>
                  <th className="py-1.5">Eval avg (coverage)</th>
                </tr>
              </thead>
              <tbody>
                {ws.cohortComparisons.map((c) => (
                  <tr key={c.cohortLabel} className="border-b border-rule/50">
                    <td className="py-1.5 pr-3 font-semibold text-foreground">{c.cohortLabel} ({c.requestCount} req)</td>
                    <td className="py-1.5 pr-3">{c.latencyP95Ms} ms</td>
                    <td className="py-1.5 pr-3">${c.avgCostUsd.toFixed(4)} ({c.costCoveragePct}%)</td>
                    <td className="py-1.5">{c.evalScoreAvg.toFixed(2)} ({c.evalCoveragePct}%)</td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
          <div className="border border-rule bg-inset/40 p-3">
            <p className="font-mono text-[10px] font-semibold text-steel-700 uppercase">Source &amp; adapter gap analysis</p>
            <ul className="mt-1 list-disc space-y-1 pl-4 text-neutral-700">
              {ws.adapterGaps.map((g) => <li key={g}>{g}</li>)}
            </ul>
          </div>
        </div>
      </Blueprint>
    </div>
  )
}

"use client"

import { useCallback, useEffect, useMemo, useState } from "react"
import { createPromiseClient } from "@connectrpc/connect"
import {
  CheckCircle2,
  Clock,
  GitBranch,
  Layers,
  Lock,
  Pause,
  Play,
  ShieldAlert,
  XCircle,
} from "lucide-react"

import { PaprikaService } from "@/gen/paprika/v1/api_connect"
import type {
  WorkflowRunDetail,
  WorkflowRunSummary,
  WorkflowWaitRecordProto,
} from "@/gen/paprika/v1/api_pb"
import { Blueprint, BoardHeader } from "@/components/ui/blueprint"
import { ConsoleButton } from "@/components/ui/console-button"
import { EmptyState } from "@/components/ui/empty-state"
import { StatusPill } from "@/components/ui/status-chip"
import { createTransport } from "@/lib/transport"
import type { StatusTone } from "@/lib/status-tone"
import { RunInspectorDrawer } from "./run-inspector-drawer"

export interface WorkflowRunClient {
  listWorkflowRuns: (req: {
    namespace?: string
    project?: string
    phase?: string
  }) => Promise<{
    runs: WorkflowRunSummary[]
    versionPinNotice: string
    replayBoundaryNotice: string
    cancellationBoundaryNotice: string
  }>
  getWorkflowRun: (req: {
    namespace?: string
    project?: string
    runId: string
  }) => Promise<{
    run?: WorkflowRunDetail
    versionPinNotice: string
    replayBoundaryNotice: string
    cancellationBoundaryNotice: string
  }>
  holdWorkflowRun: (req: {
    namespace?: string
    project?: string
    runId: string
    reason?: string
  }) => Promise<{ run?: WorkflowRunDetail }>
  resumeWorkflowRun: (req: {
    namespace?: string
    project?: string
    runId: string
  }) => Promise<{ run?: WorkflowRunDetail }>
  resumeWorkflowWait: (req: {
    namespace?: string
    project?: string
    runId: string
    waitId?: string
    resumeToken?: string
    correlationKey?: string
    resolutionJson?: string
    decisionReceiptRef?: string
    expectedFenceEpoch?: bigint
  }) => Promise<{ run?: WorkflowRunDetail }>
  cancelWorkflowRun: (req: {
    namespace?: string
    project?: string
    runId: string
    reason?: string
  }) => Promise<{ run?: WorkflowRunDetail }>
}

function defaultClient(): WorkflowRunClient {
  return createPromiseClient(PaprikaService, createTransport()) as unknown as WorkflowRunClient
}

function phaseTone(phase: string): StatusTone {
  switch (phase) {
    case "succeeded":
    case "completed":
    case "passed":
    case "resumed":
      return "healthy"
    case "waiting":
    case "paused":
    case "pending":
    case "uncertain":
      return "degraded"
    case "running":
    case "started":
      return "progressing"
    case "failed":
    case "cancelled":
    case "aborted":
    case "fenced_stale":
      return "failed"
    default:
      return "unknown"
  }
}

function formatTs(ms: bigint | number | undefined): string {
  const num = typeof ms === "bigint" ? Number(ms) : ms ?? 0
  if (!num) return "—"
  try {
    return new Date(num).toISOString().replace("T", " ").slice(0, 19) + " UTC"
  } catch {
    return "—"
  }
}

export function WorkflowRunsPanel({
  namespace = "paprika-system",
  project = "default",
  client: injectedClient,
}: {
  namespace?: string
  project?: string
  client?: WorkflowRunClient
}) {
  const api = useMemo(() => injectedClient ?? defaultClient(), [injectedClient])

  const [runs, setRuns] = useState<WorkflowRunSummary[]>([])
  const [selectedRunId, setSelectedRunId] = useState<string>("")
  const [detail, setDetail] = useState<WorkflowRunDetail | null>(null)
  const [selectedStep, setSelectedStep] = useState<string>("")
  const [pinNotice, setPinNotice] = useState(
    "Pinned workflow, action, agent/model, and implementation versions remain immutable for this run; newer drafts do not alter historical runs."
  )
  const [replayNotice, setReplayNotice] = useState(
    "History replay resumes strictly from persisted decisions and completed step results and never reissues tool, model, or external-effect calls."
  )
  const [cancelNotice, setCancelNotice] = useState(
    "Cancellation stops new scheduling and records in-flight operations and uncertain outcomes separately from rollback or compensation."
  )
  const [banner, setBanner] = useState<{ tone: StatusTone; text: string } | null>(null)
  const [busy, setBusy] = useState(false)
  const [loading, setLoading] = useState(true)
  const [error, setError] = useState<string | null>(null)

  const loadList = useCallback(async () => {
    const resp = await api.listWorkflowRuns({ namespace, project })
    setRuns(resp.runs)
    if (resp.versionPinNotice) setPinNotice(resp.versionPinNotice)
    if (resp.replayBoundaryNotice) setReplayNotice(resp.replayBoundaryNotice)
    if (resp.cancellationBoundaryNotice) setCancelNotice(resp.cancellationBoundaryNotice)
    return resp.runs
  }, [api, namespace, project])

  const loadRunDetail = useCallback(
    async (runId: string) => {
      if (!runId) return
      const resp = await api.getWorkflowRun({ namespace, project, runId })
      if (resp.run) {
        setDetail(resp.run)
        if (resp.run.invocations.length > 0) {
          const waiting = resp.run.invocations.find((i) => i.status === "waiting")
          setSelectedStep(waiting?.stepName ?? resp.run.invocations[0].stepName)
        }
      }
    },
    [api, namespace, project]
  )

  useEffect(() => {
    let cancelled = false
    async function init() {
      try {
        const list = await loadList()
        if (cancelled) return
        setLoading(false)
        setError(null)
        if (list.length > 0) {
          setSelectedRunId(list[0].runId)
          await loadRunDetail(list[0].runId)
        }
      } catch (err) {
        if (!cancelled) {
          setLoading(false)
          setError(err instanceof Error ? err.message : "Failed to load workflow runs")
        }
      }
    }
    void init()
    return () => {
      cancelled = true
    }
  }, [loadList, loadRunDetail])

  const handleSelectRun = async (runId: string) => {
    setSelectedRunId(runId)
    setBanner(null)
    try {
      await loadRunDetail(runId)
    } catch (err) {
      setError(err instanceof Error ? err.message : "Failed to load workflow run")
    }
  }

  const handleTogglePause = async () => {
    if (!detail) return
    setBusy(true)
    setBanner(null)
    try {
      const resp = detail.paused
        ? await api.resumeWorkflowRun({ namespace: detail.namespace || namespace, project: detail.project || project, runId: detail.runId })
        : await api.holdWorkflowRun({
            namespace: detail.namespace || namespace,
            project: detail.project || project,
            runId: detail.runId,
            reason: "Paused by operator in console",
          })
      if (resp.run) {
        setDetail(resp.run)
        setBanner({
          tone: resp.run.paused ? "degraded" : "healthy",
          text: resp.run.paused
            ? "Scheduling paused — new steps will not start until resumed."
            : "Scheduling resumed from persisted state without reissuing completed calls.",
        })
        await loadList()
      }
    } catch (err) {
      setBanner({ tone: "failed", text: err instanceof Error ? err.message : "Failed to update scheduling state" })
    } finally {
      setBusy(false)
    }
  }

  const handleResumeWait = async (wait: WorkflowWaitRecordProto) => {
    if (!detail) return
    setBusy(true)
    setBanner(null)
    try {
      const resp = await api.resumeWorkflowWait({
        namespace: detail.namespace || namespace,
        project: detail.project || project,
        runId: detail.runId,
        waitId: wait.waitId,
        resumeToken: wait.resumeToken,
        resolutionJson: JSON.stringify({ approved: true, resumedVia: "console" }),
        expectedFenceEpoch: detail.lease?.fenceEpoch ?? BigInt(1),
      })
      if (resp.run) {
        setDetail(resp.run)
        setBanner({
          tone: "healthy",
          text: `Consumed single-use resume token for ${wait.waitId} under fence epoch ${String(detail.lease?.fenceEpoch ?? 1)}.`,
        })
        await loadList()
      }
    } catch (err) {
      setBanner({ tone: "failed", text: err instanceof Error ? err.message : "Failed to resume wait" })
    } finally {
      setBusy(false)
    }
  }

  const handleCancelRun = async () => {
    if (!detail) return
    setBusy(true)
    setBanner(null)
    try {
      const resp = await api.cancelWorkflowRun({
        namespace: detail.namespace || namespace,
        project: detail.project || project,
        runId: detail.runId,
        reason: "Cancelled by operator in console",
      })
      if (resp.run) {
        setDetail(resp.run)
        setBanner({
          tone: "failed",
          text: `Run cancelled. Rollback/compensation remains ${resp.run.cancellation?.rollbackCompensation || "not_started"} and is tracked separately.`,
        })
        await loadList()
      }
    } catch (err) {
      setBanner({ tone: "failed", text: err instanceof Error ? err.message : "Failed to cancel run" })
    } finally {
      setBusy(false)
    }
  }

  if (loading) {
    return (
      <div className="space-y-4">
        <p className="sr-only" role="status">Loading durable workflow runs</p>
        <div className="h-48 animate-pulse border border-rule bg-inset" />
      </div>
    )
  }

  const selectedInvocation = detail?.invocations.find((i) => i.stepName === selectedStep) ?? detail?.invocations[0]
  const activeWaits = (detail?.waits ?? []).filter((w) => w.status === "waiting")
  const isTerminal = detail ? ["succeeded", "failed", "cancelled"].includes(detail.phase) : false

  return (
    <div className="space-y-4">
      {error ? (
        <div role="alert" className="border border-status-failed-line bg-status-failed-fill px-4 py-3 text-console text-status-failed-text">
          {error}
        </div>
      ) : null}

      {runs.length === 0 ? (
        <Blueprint>
          <BoardHeader index="01" title="Durable workflow runs" meta="0 runs in scope" />
          <EmptyState
            compact
            icon={Layers}
            title="No durable workflow runs recorded in this scope"
            description="Durable runs appear here once submitted via workflow triggers or `paprika runs`. Pinned versions, 4-tier execution identities, waits, and causal journal entries persist across controller restarts."
          />
        </Blueprint>
      ) : (
        <div className="flex flex-col gap-4 lg:flex-row lg:items-start">
          {/* 01 · Durable Run Catalogue */}
          <Blueprint className="w-full lg:w-72 lg:shrink-0">
            <BoardHeader index="01" title="Durable runs" meta={`${runs.length} runs`} />
            <ul className="divide-y divide-rule-soft" aria-label="Durable workflow runs">
              {runs.map((r) => {
                const selected = r.runId === selectedRunId
                return (
                  <li key={r.runId}>
                    <button
                      type="button"
                      onClick={() => void handleSelectRun(r.runId)}
                      aria-current={selected ? "true" : undefined}
                      className={`w-full px-3.5 py-3 text-left transition-colors ${
                        selected ? "border-l-2 border-l-primary bg-inset" : "hover:bg-inset/70"
                      }`}
                    >
                      <div className="flex items-start justify-between gap-2">
                        <span className="font-cond text-name font-semibold text-foreground">
                          {r.workflowTitle || r.workflowId}
                        </span>
                        <StatusPill tone={phaseTone(r.phase)} label={r.phase} />
                      </div>
                      <p className="mt-0.5 font-mono text-meta text-neutral-600">
                        {r.runId} · v{r.workflowVersion}
                        {r.incidentId ? ` · ${r.incidentId}` : ""}
                      </p>
                      <div className="mt-1.5 flex flex-wrap items-center gap-1.5 font-mono text-meta text-neutral-700">
                        <span className="border border-rule bg-card px-1.5 py-px">
                          {r.completedSteps}/{r.totalSteps} steps
                        </span>
                        <span className="border border-rule bg-card px-1.5 py-px">
                          Epoch {String(r.fenceEpoch)}
                        </span>
                        {r.activeWaits > 0 ? (
                          <span className="border border-status-degraded-line bg-status-degraded-fill px-1.5 py-px text-status-degraded-text">
                            {r.activeWaits} wait
                          </span>
                        ) : null}
                      </div>
                    </button>
                  </li>
                )
              })}
            </ul>
          </Blueprint>

          {/* 02 · Durable Run Scheduling State & Inspector */}
          {detail ? (
            <div className="min-w-0 flex-1 space-y-4">
              <Blueprint>
                <div className="border-b border-rule bg-card px-4 py-3.5">
                  <div className="flex flex-wrap items-start justify-between gap-3">
                    <div className="min-w-0">
                      <div className="flex flex-wrap items-center gap-2">
                        <h2 className="font-cond text-title leading-tight font-semibold text-foreground">
                          {detail.pinnedWorkflow?.title || detail.pinnedWorkflow?.workflowId}
                        </h2>
                        <StatusPill tone={phaseTone(detail.phase)} label={detail.paused ? "Paused" : detail.phase} />
                        <span className="inline-flex items-center gap-1 border border-rule bg-inset px-2 py-0.5 font-mono text-meta text-foreground">
                          <Lock className="size-3 text-steel-700" aria-hidden />
                          Workflow v{detail.pinnedWorkflow?.version}
                        </span>
                        {detail.pinnedActions.map((act) => (
                          <span
                            key={`${act.actionId}@${act.version}`}
                            className="inline-flex items-center gap-1 border border-rule bg-inset px-2 py-0.5 font-mono text-meta text-steel-700"
                          >
                            {act.actionId} v{act.version}
                          </span>
                        ))}
                      </div>
                      <p className="mt-1 font-mono text-meta text-neutral-600">
                        {detail.runId} · Scope: {detail.scopeLabel || `${detail.namespace}/${detail.application}`}
                        {detail.trigger?.incidentId ? ` · ${detail.trigger.incidentId}` : ""}
                        {detail.lease ? ` · Fence epoch ${String(detail.lease.fenceEpoch)} (${detail.lease.workerId})` : ""}
                      </p>
                      <p className="mt-1 text-meta text-neutral-600">{pinNotice}</p>
                    </div>

                    <div className="flex flex-wrap items-center gap-2">
                      <ConsoleButton
                        tone="secondary"
                        disabled={busy || isTerminal}
                        onClick={() => void handleTogglePause()}
                      >
                        {detail.paused ? <Play className="size-3.5" aria-hidden /> : <Pause className="size-3.5" aria-hidden />}
                        {detail.paused ? "Resume scheduling" : "Pause scheduling"}
                      </ConsoleButton>
                      <ConsoleButton
                        tone="destructive"
                        disabled={busy || isTerminal}
                        onClick={() => void handleCancelRun()}
                      >
                        <XCircle className="size-3.5" aria-hidden />
                        Cancel run
                      </ConsoleButton>
                    </div>
                  </div>

                  {/* Trigger Dedup, Concurrency & Replay Guarantee Strip */}
                  <div className="mt-3 grid grid-cols-1 gap-px border border-rule bg-rule sm:grid-cols-2 xl:grid-cols-4">
                    <div className="bg-inset p-2.5">
                      <span className="block font-mono text-kicker text-neutral-600 uppercase">Trigger & dedup</span>
                      <p className="mt-0.5 truncate font-mono text-meta font-semibold text-foreground">
                        {detail.trigger?.sourceEventId} / {detail.trigger?.triggerId}
                      </p>
                      <p className="font-mono text-meta text-neutral-600">
                        Coalescing: {detail.triggerPolicy?.incidentCoalescing || "none"} ({detail.coalescedTriggers.length} coalesced)
                      </p>
                    </div>
                    <div className="bg-inset p-2.5">
                      <span className="block font-mono text-kicker text-neutral-600 uppercase">Concurrency lock</span>
                      <p className="mt-0.5 truncate font-mono text-meta font-semibold text-foreground">
                        {detail.triggerPolicy?.resourceConcurrency || "allow"}
                      </p>
                      <p className="truncate font-mono text-meta text-neutral-600">
                        {detail.triggerPolicy?.resourceLockKey || "No resource lock"}
                      </p>
                    </div>
                    <div className="bg-inset p-2.5">
                      <span className="block font-mono text-kicker text-neutral-600 uppercase">Pinned agent / model</span>
                      <p className="mt-0.5 truncate font-mono text-meta font-semibold text-foreground">
                        {detail.pinnedAgent ? `${detail.pinnedAgent.modelId} (${detail.pinnedAgent.agentId})` : "No agent step"}
                      </p>
                      <p className="font-mono text-meta text-neutral-600">
                        {detail.pinnedAgent ? `Budget cap: ${detail.pinnedAgent.maxCalls} calls · ${detail.pinnedAgent.toolPolicyVersion}` : "Deterministic actions only"}
                      </p>
                    </div>
                    <div className="bg-inset p-2.5">
                      <span className="block font-mono text-kicker text-neutral-600 uppercase">History replay safety</span>
                      <p className="mt-0.5 font-mono text-meta font-semibold text-status-healthy-text">
                        Reissued calls: {detail.replayPlan?.reissuedCallCount ?? 0}
                      </p>
                      <p className="font-mono text-meta text-neutral-600">
                        Completed: {detail.replayPlan?.alreadyCompletedSteps.length ?? 0} · Next: {detail.replayPlan?.nextSchedulableSteps.length ?? 0}
                      </p>
                    </div>
                  </div>

                  {banner ? (
                    <div
                      role="status"
                      className={`mt-3 border px-3 py-2 text-note ${
                        banner.tone === "healthy"
                          ? "border-status-healthy-line bg-status-healthy-fill text-status-healthy-text"
                          : banner.tone === "degraded"
                            ? "border-status-degraded-line bg-status-degraded-fill text-status-degraded-text"
                            : "border-status-failed-line bg-status-failed-fill text-status-failed-text"
                      }`}
                    >
                      {banner.text}
                    </div>
                  ) : null}

                  {detail.cancellation ? (
                    <div role="alert" className="mt-3 space-y-1.5 border border-status-failed-line bg-status-failed-fill p-3 text-note text-status-failed-text">
                      <p className="font-mono text-meta font-semibold uppercase">
                        Cancelled by {detail.cancellation.cancelledBy} · Rollback/compensation: {detail.cancellation.rollbackCompensation}
                      </p>
                      <p>{detail.cancellation.reason || cancelNotice}</p>
                      {detail.cancellation.uncertainOutcomes.length > 0 ? (
                        <ul className="list-disc pl-4 font-mono text-meta">
                          {detail.cancellation.uncertainOutcomes.map((u) => (
                            <li key={u.logicalEffectId}>
                              Uncertain external effect on <strong>{u.stepName}</strong> ({u.logicalEffectId}) — reconcile target before rollback or retry.
                            </li>
                          ))}
                        </ul>
                      ) : null}
                      <p className="text-meta">{detail.cancellation.rollbackBoundaryNotice}</p>
                    </div>
                  ) : null}
                </div>

                {/* Main Split: Ordered Steps & 4-Tier Identities + Active Wait / Step Inspector */}
                <div className="grid grid-cols-1 gap-4 p-4 xl:grid-cols-3">
                  {/* Steps & 4-Tier Identities (2 cols) */}
                  <div className="space-y-3 xl:col-span-2">
                    <div className="border border-rule bg-card">
                      <div className="flex flex-wrap items-center justify-between gap-2 border-b border-rule bg-inset px-3 py-2">
                        <span className="font-mono text-kicker font-semibold tracking-[0.14em] text-steel-700 uppercase">
                          Step invocations & 4-tier execution identities
                        </span>
                        <span className="font-mono text-meta text-neutral-600">{replayNotice.slice(0, 56)}…</span>
                      </div>
                      <ul className="divide-y divide-rule-soft" aria-label="Workflow step invocations">
                        {detail.invocations.map((inv) => {
                          const isSelected = selectedInvocation?.stepName === inv.stepName
                          return (
                            <li key={inv.invocationId}>
                              <button
                                type="button"
                                onClick={() => setSelectedStep(inv.stepName)}
                                aria-pressed={isSelected}
                                className={`flex w-full flex-col gap-1 px-3.5 py-2.5 text-left transition-colors ${
                                  isSelected ? "bg-inset" : "hover:bg-inset/60"
                                }`}
                              >
                                <div className="flex flex-wrap items-center justify-between gap-2">
                                  <span className="font-mono text-note font-semibold text-foreground">
                                    {inv.stepName}
                                    <span className="ml-2 font-normal text-neutral-600">({inv.kind})</span>
                                  </span>
                                  <StatusPill tone={phaseTone(inv.status)} label={inv.status} />
                                </div>
                                <div className="flex flex-wrap gap-x-3 gap-y-0.5 font-mono text-meta text-neutral-600">
                                  <span>inv: {inv.invocationId}</span>
                                  <span className="break-all">effect: {inv.logicalEffectId}</span>
                                  <span>attempts: {inv.attempts.length}</span>
                                </div>
                              </button>
                            </li>
                          )
                        })}
                      </ul>
                    </div>

                    {/* 3-Valued Branch Decisions & Fan-In Gates */}
                    <div className="grid grid-cols-1 gap-3 md:grid-cols-2">
                      <div className="border border-rule bg-card p-3">
                        <h3 className="flex items-center gap-1.5 font-mono text-kicker font-semibold tracking-[0.14em] text-steel-700 uppercase">
                          <GitBranch className="size-3.5" aria-hidden />
                          3-valued condition decisions
                        </h3>
                        {detail.conditions.length === 0 ? (
                          <p className="mt-2 text-meta text-neutral-600">No condition decisions recorded yet.</p>
                        ) : (
                          <ul className="mt-2 space-y-2">
                            {detail.conditions.map((c) => (
                              <li key={c.stepName} className="border border-rule-soft bg-inset p-2 font-mono text-meta">
                                <div className="flex items-center justify-between gap-2">
                                  <span className="font-semibold text-foreground">{c.stepName}</span>
                                  <StatusPill
                                    tone={c.outcome === "true" ? "healthy" : c.outcome === "unknown" ? "degraded" : "unknown"}
                                    label={c.outcome}
                                  />
                                </div>
                                <p className="mt-1 text-neutral-700">{c.expression}</p>
                                <p className="text-neutral-600">Path → {c.evaluatedPath}</p>
                                {c.missingInputs.length > 0 ? (
                                  <p className="text-status-degraded-text">Missing: {c.missingInputs.join(", ")}</p>
                                ) : null}
                              </li>
                            ))}
                          </ul>
                        )}
                      </div>

                      <div className="border border-rule bg-card p-3">
                        <h3 className="font-mono text-kicker font-semibold tracking-[0.14em] text-steel-700 uppercase">
                          Required & optional fan-in states
                        </h3>
                        {detail.fanIns.length === 0 ? (
                          <p className="mt-2 text-meta text-neutral-600">No multi-branch fan-in merges declared.</p>
                        ) : (
                          <ul className="mt-2 space-y-2">
                            {detail.fanIns.map((fi) => (
                              <li key={fi.stepName} className="border border-rule-soft bg-inset p-2 font-mono text-meta">
                                <div className="flex items-center justify-between gap-2">
                                  <span className="font-semibold text-foreground">{fi.stepName}</span>
                                  <StatusPill tone={fi.satisfied ? "healthy" : "degraded"} label={fi.satisfied ? "Satisfied" : "Pending"} />
                                </div>
                                <p className="mt-1 text-neutral-700">
                                  Required: {Object.keys(fi.completedRequired).length}/{fi.requiredInputs.length} · Optional: {Object.keys(fi.completedOptional).length}/{fi.optionalInputs.length}
                                </p>
                                {fi.failedOptional.length > 0 ? (
                                  <p className="text-status-degraded-text">
                                    Optional failed (non-blocking): {fi.failedOptional.join(", ")}
                                  </p>
                                ) : null}
                                {fi.blockedReason ? <p className="text-neutral-600">{fi.blockedReason}</p> : null}
                              </li>
                            ))}
                          </ul>
                        )}
                      </div>
                    </div>
                  </div>

                  {/* Right Column: Active Resumable Waits + Selected Step Attempts */}
                  <div className="space-y-3">
                    <div className="border border-rule bg-card p-3.5">
                      <h3 className="flex items-center gap-1.5 font-mono text-kicker font-semibold tracking-[0.14em] text-steel-700 uppercase">
                        <Clock className="size-3.5" aria-hidden />
                        Resumable waits ({activeWaits.length} active)
                      </h3>
                      {detail.waits.length === 0 ? (
                        <p className="mt-2 text-meta text-neutral-600">No waits opened on this run.</p>
                      ) : (
                        <div className="mt-2 space-y-2.5">
                          {detail.waits.map((w) => (
                            <div key={w.waitId} className="space-y-2 border border-rule bg-inset p-2.5 font-mono text-meta">
                              <div className="flex items-center justify-between gap-2">
                                <span className="font-semibold text-foreground">{w.stepName}</span>
                                <StatusPill tone={phaseTone(w.status)} label={w.status} />
                              </div>
                              <p className="text-neutral-700">
                                Kind: {w.kind} · ID: {w.waitId}
                              </p>
                              {w.correlationKey ? <p className="text-neutral-700">Correlation: {w.correlationKey}</p> : null}
                              {w.timerDeadlineUnixMs ? <p className="text-neutral-700">Deadline: {formatTs(w.timerDeadlineUnixMs)}</p> : null}
                              {w.payloadJson ? (
                                <pre className="max-h-32 overflow-auto border border-rule bg-card p-2 text-meta text-foreground">
                                  {w.payloadJson}
                                </pre>
                              ) : null}
                              {w.status === "waiting" ? (
                                <ConsoleButton
                                  tone="primary"
                                  disabled={busy || isTerminal}
                                  onClick={() => void handleResumeWait(w)}
                                  className="w-full"
                                >
                                  <CheckCircle2 className="size-3.5" aria-hidden />
                                  Approve & consume resume token
                                </ConsoleButton>
                              ) : (
                                <p className="text-neutral-600">
                                  Consumed by {w.consumedBy || "system"} · {formatTs(w.consumedAtUnixMs)}
                                </p>
                              )}
                            </div>
                          ))}
                        </div>
                      )}
                    </div>

                    {selectedInvocation ? (
                      <div className="border border-rule bg-card p-3.5">
                        <h3 className="font-mono text-kicker font-semibold tracking-[0.14em] text-steel-700 uppercase">
                          Step inspector · {selectedInvocation.stepName}
                        </h3>
                        <p className="mt-1 break-all font-mono text-meta text-neutral-600">
                          Logical effect: {selectedInvocation.logicalEffectId}
                        </p>
                        {selectedInvocation.completedResult ? (
                          <pre className="mt-2 max-h-40 overflow-auto border border-rule bg-inset p-2 font-mono text-meta text-foreground">
                            {selectedInvocation.completedResult}
                          </pre>
                        ) : null}
                        <div className="mt-2 space-y-1.5">
                          <p className="font-mono text-meta font-semibold text-neutral-700">
                            Attempts ({selectedInvocation.attempts.length})
                          </p>
                          {selectedInvocation.attempts.length === 0 ? (
                            <p className="text-meta text-neutral-600">No attempts dispatched yet.</p>
                          ) : (
                            selectedInvocation.attempts.map((a) => (
                              <div key={a.attemptId} className="border border-rule-soft bg-inset p-2 font-mono text-meta">
                                <div className="flex items-center justify-between gap-2">
                                  <span className="font-semibold text-foreground">#{a.attemptNumber} · {a.attemptId}</span>
                                  <StatusPill tone={phaseTone(a.status)} label={a.status} />
                                </div>
                                <p className="text-neutral-600">
                                  Worker: {a.workerId} · Epoch {String(a.fenceEpoch)}
                                </p>
                                {a.errorMessage ? (
                                  <p className="text-status-failed-text">{a.errorMessage}</p>
                                ) : null}
                              </div>
                            ))
                          )}
                        </div>
                      </div>
                    ) : null}
                  </div>
                </div>

                {/* Causal Run Event Ledger (#246 Journal Projection) */}
                <div className="border-t border-rule px-4 py-3.5">
                  <div className="flex flex-wrap items-center justify-between gap-2">
                    <h3 className="font-mono text-kicker font-semibold tracking-[0.14em] text-steel-700 uppercase">
                      Causal run event ledger (#246 journal projection)
                    </h3>
                    <span className="font-mono text-meta text-neutral-600">
                      {detail.journalEntries.length} recorded transitions
                    </span>
                  </div>
                  <div className="mt-2 overflow-x-auto border border-rule">
                    <table className="w-full border-collapse text-note">
                      <thead>
                        <tr className="border-b border-rule bg-inset text-left font-mono text-meta text-neutral-600">
                          <th className="px-3 py-1.5 font-normal">Time</th>
                          <th className="px-3 py-1.5 font-normal">Event</th>
                          <th className="px-3 py-1.5 font-normal">Status</th>
                          <th className="px-3 py-1.5 font-normal">Detail</th>
                        </tr>
                      </thead>
                      <tbody className="divide-y divide-rule-soft">
                        {detail.journalEntries.map((ev) => (
                          <tr key={ev.eventId}>
                            <td className="px-3 py-1.5 font-mono text-meta whitespace-nowrap text-neutral-600">
                              {formatTs(ev.occurredAtUnixMs)}
                            </td>
                            <td className="px-3 py-1.5 font-mono text-meta font-medium text-foreground">
                              {ev.title}
                            </td>
                            <td className="px-3 py-1.5">
                              <StatusPill tone={phaseTone(ev.status)} label={ev.status} />
                            </td>
                            <td className="px-3 py-1.5 font-mono text-meta text-neutral-700">
                              {ev.detail || ev.operation}
                              {!ev.projected ? (
                                <span className="ml-2 inline-flex items-center gap-1 text-status-degraded-text">
                                  <ShieldAlert className="size-3" aria-hidden />
                                  pending journal sync
                                </span>
                              ) : null}
                            </td>
                          </tr>
                        ))}
                      </tbody>
                    </table>
                  </div>
                </div>
              </Blueprint>

              {!injectedClient ? (
                <RunInspectorDrawer
                  namespace={detail.namespace || namespace}
                  project={detail.project || project}
                  runId={detail.runId}
                  onForkCreated={(forkedId) => {
                    void loadList().then(() => loadRunDetail(forkedId))
                  }}
                />
              ) : null}
            </div>
          ) : null}
        </div>
      )}
    </div>
  )
}

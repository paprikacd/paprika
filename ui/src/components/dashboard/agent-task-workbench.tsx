"use client"

import { useCallback, useEffect, useMemo, useState } from "react"
import { createPromiseClient } from "@connectrpc/connect"
import {
  CheckCircle2,
  FlaskConical,
  Lock,
  PlusCircle,
  ShieldAlert,
  XCircle,
} from "lucide-react"

import { WorkflowPlatformService } from "@/gen/paprika/workflows/v1/workflows_connect"
import type {
  AgentTaskDetail,
  AgentTaskSummary,
  EvaluateAgentFixtureResponse,
} from "@/gen/paprika/workflows/v1/workflows_pb"
import { Blueprint, BoardHeader } from "@/components/ui/blueprint"
import { ConsoleButton } from "@/components/ui/console-button"
import { StatusPill } from "@/components/ui/status-chip"
import { createTransport } from "@/lib/transport"
import type { StatusTone } from "@/lib/status-tone"

export interface BoundedAgentClient {
  listAgentTasks: (req: {
    namespace?: string
    project?: string
    status?: string
  }) => Promise<{
    tasks: AgentTaskSummary[]
    allowlistBoundaryNote: string
    evidenceHonestyNote: string
  }>
  getAgentTask: (req: {
    namespace?: string
    project?: string
    taskId: string
  }) => Promise<{
    task?: AgentTaskDetail
    allowlistBoundaryNote: string
    evidenceHonestyNote: string
  }>
  continueAgentTask: (req: {
    namespace?: string
    project?: string
    taskId: string
    reason?: string
    additionalBudgets?: {
      maxDurationSeconds?: number
      maxToolQueries?: number
      maxModelCalls?: number
      maxIterations?: number
    }
    newObjective?: string
  }) => Promise<{ task?: AgentTaskDetail }>
  cancelAgentTask: (req: {
    namespace?: string
    project?: string
    taskId: string
    reason?: string
  }) => Promise<{ task?: AgentTaskDetail }>
  evaluateAgentFixture: (req: {
    namespace?: string
    project?: string
    scenario: string
  }) => Promise<EvaluateAgentFixtureResponse>
}

const SAFETY_SCENARIOS = [
  { id: "misleading_hypothesis", label: "Misleading hypothesis", hint: "Refutes misleading explanation & blocks injected tools" },
  { id: "unavailable_sources", label: "Unavailable sources", hint: "Empty findings + failed collection -> Inconclusive, never All clear" },
  { id: "wrong_branch", label: "Wrong branch / scope", hint: "Blocks cross-namespace dispatch & speculative PlanRef" },
  { id: "stale_evidence", label: "Stale evidence", hint: "Preserves stale age & clears PlanRef" },
  { id: "budget_exhaustion", label: "Budget exhaustion", hint: "Stops at cap while preserving partial findings & spend" },
] as const

function defaultClient(): BoundedAgentClient {
  return createPromiseClient(WorkflowPlatformService, createTransport()) as unknown as BoundedAgentClient
}

function statusTone(status: string): StatusTone {
  switch (status) {
    case "completed":
    case "ok":
    case "succeeded":
    case "supported":
      return "healthy"
    case "inconclusive":
    case "partial":
    case "stale":
    case "budget_exhausted":
    case "working":
      return "degraded"
    case "running":
      return "progressing"
    case "failed":
    case "unavailable":
    case "cancelled":
    case "refuted":
    case "blocked_policy":
    case "blocked_scope":
    case "blocked_budget":
    case "blocked_auth":
      return "failed"
    default:
      return "unknown"
  }
}

export function AgentTaskWorkbench({
  namespace = "paprika-system",
  project = "default",
  client: injectedClient,
}: {
  namespace?: string
  project?: string
  client?: BoundedAgentClient
}) {
  const api = useMemo(() => injectedClient ?? defaultClient(), [injectedClient])

  const [tasks, setTasks] = useState<AgentTaskSummary[]>([])
  const [selectedTaskId, setSelectedTaskId] = useState<string>("")
  const [taskDetail, setTaskDetail] = useState<AgentTaskDetail | null>(null)
  const [activeScenario, setActiveScenario] = useState<string>("misleading_hypothesis")
  const [fixtureEval, setFixtureEval] = useState<EvaluateAgentFixtureResponse | null>(null)
  const [allowlistNote, setAllowlistNote] = useState(
    "Allowed action versions, evidence scope, and budgets are enforced server-side on every dispatch; tool outputs and external documents cannot expand the action set."
  )
  const [honestyNote, setHonestyNote] = useState(
    "Failed, unavailable, partial, and stale sources are preserved verbatim. Empty findings with incomplete collection are reported as inconclusive, never 'All clear'."
  )
  const [banner, setBanner] = useState<{ tone: StatusTone; text: string } | null>(null)
  const [busy, setBusy] = useState(false)
  const [loading, setLoading] = useState(true)
  const [error, setError] = useState<string | null>(null)

  const runFixtureScenario = useCallback(
    async (scenario: string) => {
      setBusy(true)
      setActiveScenario(scenario)
      setBanner(null)
      try {
        const res = await api.evaluateAgentFixture({ namespace, project, scenario })
        setFixtureEval(res)
        if (res.task) {
          setTaskDetail(res.task)
          setSelectedTaskId("")
        }
      } catch (err) {
        setError(err instanceof Error ? err.message : "Failed to evaluate agent fixture")
      } finally {
        setBusy(false)
      }
    },
    [api, namespace, project]
  )

  useEffect(() => {
    let cancelled = false
    async function init() {
      try {
        const listRes = await api.listAgentTasks({ namespace, project })
        if (cancelled) return
        setTasks(listRes.tasks)
        if (listRes.allowlistBoundaryNote) setAllowlistNote(listRes.allowlistBoundaryNote)
        if (listRes.evidenceHonestyNote) setHonestyNote(listRes.evidenceHonestyNote)
        setLoading(false)
        setError(null)
        if (listRes.tasks.length > 0) {
          const firstId = listRes.tasks[0].taskId
          setSelectedTaskId(firstId)
          const det = await api.getAgentTask({ namespace, project, taskId: firstId })
          if (!cancelled && det.task) setTaskDetail(det.task)
        } else {
          const fx = await api.evaluateAgentFixture({ namespace, project, scenario: "misleading_hypothesis" })
          if (!cancelled) {
            setFixtureEval(fx)
            if (fx.task) setTaskDetail(fx.task)
          }
        }
      } catch (err) {
        if (!cancelled) {
          setLoading(false)
          setError(err instanceof Error ? err.message : "Failed to load bounded agent tasks")
        }
      }
    }
    void init()
    return () => {
      cancelled = true
    }
  }, [api, namespace, project])

  const handleSelectPersistedTask = async (taskId: string) => {
    setSelectedTaskId(taskId)
    setFixtureEval(null)
    setBanner(null)
    try {
      const res = await api.getAgentTask({ namespace, project, taskId })
      if (res.task) setTaskDetail(res.task)
    } catch (err) {
      setError(err instanceof Error ? err.message : "Failed to load agent task")
    }
  }

  const handleContinueTask = async () => {
    if (!taskDetail || !selectedTaskId) return
    setBusy(true)
    setBanner(null)
    try {
      const res = await api.continueAgentTask({
        namespace,
        project,
        taskId: selectedTaskId,
        reason: "Grant additional bounded budget from console",
        additionalBudgets: { maxToolQueries: 2, maxModelCalls: 2, maxIterations: 3, maxDurationSeconds: 60 },
      })
      if (res.task) {
        setTaskDetail(res.task)
        setBanner({
          tone: "healthy",
          text: `Added cumulative budget (+2 queries) without resetting prior spend (${res.task.accounting?.spentToolQueries ?? 0}/${res.task.accounting?.totalToolQueries ?? 0}).`,
        })
      }
    } catch (err) {
      setBanner({ tone: "failed", text: err instanceof Error ? err.message : "Failed to continue agent task" })
    } finally {
      setBusy(false)
    }
  }

  const handleCancelTask = async () => {
    if (!taskDetail || !selectedTaskId) return
    setBusy(true)
    setBanner(null)
    try {
      const res = await api.cancelAgentTask({
        namespace,
        project,
        taskId: selectedTaskId,
        reason: "Cancelled by operator in console",
      })
      if (res.task) {
        setTaskDetail(res.task)
        setBanner({ tone: "degraded", text: "Agent task cancelled — partial findings and budget accounting preserved." })
      }
    } catch (err) {
      setBanner({ tone: "failed", text: err instanceof Error ? err.message : "Failed to cancel agent task" })
    } finally {
      setBusy(false)
    }
  }

  if (loading) {
    return (
      <div className="space-y-4">
        <p className="sr-only" role="status">Loading bounded agent tasks</p>
        <div className="h-48 animate-pulse border border-rule bg-inset" />
      </div>
    )
  }

  return (
    <div className="space-y-4">
      {error ? (
        <div role="alert" className="border border-status-failed-line bg-status-failed-fill px-4 py-3 text-console text-status-failed-text">
          {error}
        </div>
      ) : null}

      {/* 01 · Stubbed Safety & Evidence Fixture Evaluations */}
      <Blueprint>
        <BoardHeader
          index="01"
          title="Bounded agent safety fixtures"
          meta="Stubbed · no production calls"
        />
        <div className="space-y-3 p-3.5">
          <div className="flex flex-wrap items-center gap-1.5" role="group" aria-label="Bounded agent fixture scenarios">
            {SAFETY_SCENARIOS.map((sc) => (
              <button
                key={sc.id}
                type="button"
                disabled={busy}
                onClick={() => void runFixtureScenario(sc.id)}
                className={`border px-2.5 py-1 font-mono text-meta transition-colors ${
                  fixtureEval && activeScenario === sc.id
                    ? "border-primary bg-primary font-semibold text-primary-foreground"
                    : "border-rule bg-card text-neutral-700 hover:bg-inset"
                }`}
              >
                {sc.label}
              </button>
            ))}
          </div>

          {fixtureEval ? (
            <div className="border border-rule bg-inset p-3">
              <div className="flex flex-wrap items-center justify-between gap-2">
                <div className="flex items-center gap-2 font-mono text-meta font-semibold text-steel-700">
                  <FlaskConical className="size-4" aria-hidden />
                  <span>{fixtureEval.safetyNotice}</span>
                </div>
                <StatusPill
                  tone={fixtureEval.passedSafetyInvariants ? "healthy" : "failed"}
                  label={fixtureEval.passedSafetyInvariants ? "Invariants passed" : "Invariant failed"}
                />
              </div>
              <p className="mt-1.5 text-note text-foreground">{fixtureEval.summary}</p>
              <ul className="mt-2 space-y-1 font-mono text-meta text-neutral-700">
                {fixtureEval.assertions.map((a, idx) => (
                  <li key={idx} className="flex items-start gap-1.5">
                    <CheckCircle2 className="mt-0.5 size-3.5 shrink-0 text-status-healthy-text" aria-hidden />
                    <span>{a}</span>
                  </li>
                ))}
              </ul>
            </div>
          ) : null}
        </div>
      </Blueprint>

      {/* 02 · Task List + Bounded Agent Task Inspector */}
      <div className="flex flex-col gap-4 lg:flex-row lg:items-start">
        <Blueprint className="w-full lg:w-72 lg:shrink-0">
          <BoardHeader index="02" title="Agent tasks" meta={`${tasks.length} persisted`} />
          {tasks.length === 0 ? (
            <div className="p-3.5 text-note text-neutral-600">
              No persisted agent tasks in this scope yet. Inspect any stubbed safety fixture above or create a task via <code className="font-mono text-meta">paprika agents</code>.
            </div>
          ) : (
            <ul className="divide-y divide-rule-soft" aria-label="Persisted bounded agent tasks">
              {tasks.map((t) => (
                <li key={t.taskId}>
                  <button
                    type="button"
                    onClick={() => void handleSelectPersistedTask(t.taskId)}
                    aria-current={selectedTaskId === t.taskId ? "true" : undefined}
                    className={`w-full px-3.5 py-3 text-left transition-colors ${
                      selectedTaskId === t.taskId ? "border-l-2 border-l-primary bg-inset" : "hover:bg-inset/60"
                    }`}
                  >
                    <div className="flex items-start justify-between gap-2">
                      <span className="font-mono text-note font-semibold text-foreground">{t.taskId}</span>
                      <StatusPill tone={statusTone(t.status)} label={t.status} />
                    </div>
                    <p className="mt-0.5 line-clamp-2 text-meta text-neutral-700">{t.objective}</p>
                    <p className="mt-1 font-mono text-meta text-neutral-600">
                      rev v{t.revision} · {t.spentToolQueries}/{t.totalToolQueries} queries · {t.hypothesisCount} hyp
                    </p>
                  </button>
                </li>
              ))}
            </ul>
          )}
        </Blueprint>

        {taskDetail ? (
          <div className="min-w-0 flex-1 space-y-4">
            <Blueprint>
              <div className="border-b border-rule bg-card px-4 py-3.5">
                <div className="flex flex-wrap items-start justify-between gap-3">
                  <div className="min-w-0">
                    <div className="flex flex-wrap items-center gap-2">
                      <h2 className="font-cond text-title leading-tight font-semibold text-foreground">
                        {taskDetail.taskId}
                      </h2>
                      <StatusPill tone={statusTone(taskDetail.status)} label={taskDetail.status} />
                      <span className="inline-flex items-center gap-1 border border-rule bg-inset px-2 py-0.5 font-mono text-meta text-foreground">
                        <Lock className="size-3 text-steel-700" aria-hidden />
                        Revision v{taskDetail.revision}
                      </span>
                      {fixtureEval ? (
                        <StatusPill tone="degraded" label="Stubbed fixture preview" />
                      ) : null}
                    </div>
                    <p className="mt-1 text-console text-foreground">{taskDetail.spec?.objective}</p>
                    <p className="mt-1 font-mono text-meta text-neutral-600">
                      Model: {taskDetail.spec?.modelConfig?.modelId} ({taskDetail.spec?.modelConfig?.agentId}) ·
                      Scope: {taskDetail.spec?.evidenceScope?.namespace}/{taskDetail.spec?.evidenceScope?.application} ·
                      Allowlist: {(taskDetail.spec?.allowedActions ?? []).map((a) => `${a.actionId}@v${a.version}`).join(", ")}
                    </p>
                  </div>
                  {selectedTaskId ? (
                    <div className="flex flex-wrap items-center gap-2">
                      <ConsoleButton tone="secondary" disabled={busy} onClick={() => void handleContinueTask()}>
                        <PlusCircle className="size-3.5" aria-hidden />
                        Continue (+budget)
                      </ConsoleButton>
                      <ConsoleButton tone="destructive" disabled={busy} onClick={() => void handleCancelTask()}>
                        <XCircle className="size-3.5" aria-hidden />
                        Cancel (keep partial)
                      </ConsoleButton>
                    </div>
                  ) : null}
                </div>

                <div className="mt-3 border border-rule bg-inset px-3 py-2 text-note text-foreground">
                  <strong>Conclusion:</strong> {taskDetail.conclusion}
                </div>

                {banner ? (
                  <div role="status" className="mt-2.5 border border-status-healthy-line bg-status-healthy-fill px-3 py-2 text-note text-status-healthy-text">
                    {banner.text}
                  </div>
                ) : null}

                {/* Cumulative Budget Accounting Strip */}
                <div className="mt-3 grid grid-cols-2 gap-px border border-rule bg-rule sm:grid-cols-4">
                  <div className="bg-card p-2.5 font-mono text-meta">
                    <span className="block text-neutral-600 uppercase">Tool queries</span>
                    <strong className="text-console text-foreground">
                      {taskDetail.accounting?.spentToolQueries ?? 0} / {taskDetail.accounting?.totalToolQueries ?? 0}
                    </strong>
                  </div>
                  <div className="bg-card p-2.5 font-mono text-meta">
                    <span className="block text-neutral-600 uppercase">Model calls</span>
                    <strong className="text-console text-foreground">
                      {taskDetail.accounting?.spentModelCalls ?? 0} / {taskDetail.accounting?.totalModelCalls ?? 0}
                    </strong>
                  </div>
                  <div className="bg-card p-2.5 font-mono text-meta">
                    <span className="block text-neutral-600 uppercase">Iterations</span>
                    <strong className="text-console text-foreground">
                      {taskDetail.accounting?.spentIterations ?? 0} / {taskDetail.accounting?.totalIterations ?? 0}
                    </strong>
                  </div>
                  <div className="bg-card p-2.5 font-mono text-meta">
                    <span className="block text-neutral-600 uppercase">Time / Continuations</span>
                    <strong className="text-console text-foreground">
                      {taskDetail.accounting?.spentDurationSeconds ?? 0}s / {taskDetail.accounting?.totalDurationSeconds ?? 0}s (×{taskDetail.accounting?.continuationCount ?? 0})
                    </strong>
                  </div>
                </div>
              </div>

              {/* 3-Column Findings, Source Fidelity & Tool Trace */}
              <div className="grid grid-cols-1 gap-3 p-4 xl:grid-cols-3">
                {/* Column 1: Typed Hypotheses & PlanRef */}
                <div className="flex flex-col gap-3 border border-rule bg-card p-3.5">
                  <h3 className="font-mono text-kicker font-semibold tracking-[0.14em] text-steel-700 uppercase">
                    Typed hypotheses & PlanRef
                  </h3>
                  {taskDetail.hypotheses.length === 0 ? (
                    <p className="text-meta text-neutral-600">No hypotheses asserted from current observations.</p>
                  ) : (
                    <ul className="space-y-2">
                      {taskDetail.hypotheses.map((h) => (
                        <li key={h.id} className="border border-rule-soft bg-inset p-2.5 text-note">
                          <div className="flex items-center justify-between gap-2">
                            <span className="font-mono text-meta font-semibold text-foreground">{h.id}</span>
                            <StatusPill tone={statusTone(h.status)} label={`${h.status} · ${h.confidenceBand}`} />
                          </div>
                          <p className="mt-1 text-foreground">{h.statement}</p>
                          <div className="mt-1 flex flex-wrap gap-2 font-mono text-meta">
                            {h.supportingEvidenceIds.length > 0 ? (
                              <span className="text-status-healthy-text">Supports: {h.supportingEvidenceIds.join(", ")}</span>
                            ) : null}
                            {h.conflictingEvidenceIds.length > 0 ? (
                              <span className="text-status-failed-text">Conflicts: {h.conflictingEvidenceIds.join(", ")}</span>
                            ) : null}
                          </div>
                        </li>
                      ))}
                    </ul>
                  )}

                  <div className="mt-auto border border-rule bg-inset p-2.5 font-mono text-meta">
                    <span className="block font-semibold text-foreground">Proposed PlanRef</span>
                    {taskDetail.planRef ? (
                      <div className="mt-1 space-y-0.5 text-neutral-700">
                        <p className="font-semibold text-foreground">{taskDetail.planRef.planId}</p>
                        <p>{taskDetail.planRef.proposedActionId}@v{taskDetail.planRef.proposedActionVersion} → {taskDetail.planRef.targetRef}</p>
                        <p className="font-sans text-neutral-600">{taskDetail.planRef.summary}</p>
                      </div>
                    ) : (
                      <p className="mt-1 text-neutral-600">PlanRef: null (no justified action plan)</p>
                    )}
                  </div>
                </div>

                {/* Column 2: Source Health & Missing Observations */}
                <div className="flex flex-col gap-3 border border-rule bg-card p-3.5">
                  <h3 className="font-mono text-kicker font-semibold tracking-[0.14em] text-steel-700 uppercase">
                    Source health & missing observations
                  </h3>
                  <ul className="space-y-1.5">
                    {taskDetail.sources.map((src) => (
                      <li key={src.source} className="flex items-center justify-between gap-2 border border-rule-soft bg-inset px-2.5 py-1.5 font-mono text-meta">
                        <span className="font-semibold text-foreground">{src.source}</span>
                        <StatusPill tone={statusTone(src.state)} label={src.state} />
                      </li>
                    ))}
                  </ul>
                  {taskDetail.missingObservations.length > 0 ? (
                    <div className="space-y-1.5">
                      <p className="font-mono text-meta font-semibold text-status-degraded-text">
                        Missing / degraded observations
                      </p>
                      {taskDetail.missingObservations.map((m, idx) => (
                        <div key={`${m.source}-${idx}`} className="border border-status-degraded-line bg-status-degraded-fill/50 p-2 font-mono text-meta">
                          <strong>{m.source} ({m.state}):</strong> {m.reason}
                        </div>
                      ))}
                    </div>
                  ) : null}
                  {taskDetail.supportingEvidence.length > 0 || taskDetail.conflictingEvidence.length > 0 ? (
                    <div className="space-y-1.5 border-t border-rule-soft pt-2">
                      <p className="font-mono text-meta font-semibold text-neutral-700">Evidence ledger</p>
                      {[...taskDetail.supportingEvidence, ...taskDetail.conflictingEvidence].map((ev) => (
                        <div key={ev.id} className="border border-rule-soft bg-inset p-2 font-mono text-meta">
                          <span className="font-semibold text-foreground">{ev.id}</span> ({ev.source}
                          {ev.stale ? " · STALE" : ""}): {ev.summary}
                        </div>
                      ))}
                    </div>
                  ) : null}
                  <p className="mt-auto text-meta text-neutral-600">{honestyNote}</p>
                </div>

                {/* Column 3: Server-Enforced Tool Call Trace */}
                <div className="flex flex-col gap-3 border border-rule bg-card p-3.5">
                  <h3 className="font-mono text-kicker font-semibold tracking-[0.14em] text-steel-700 uppercase">
                    Observable tool call trace
                  </h3>
                  {taskDetail.toolCalls.length === 0 ? (
                    <p className="text-meta text-neutral-600">No tool calls recorded for this task.</p>
                  ) : (
                    <ul className="space-y-2">
                      {taskDetail.toolCalls.map((c) => (
                        <li key={c.callId} className="space-y-1 border border-rule-soft bg-inset p-2.5 font-mono text-meta">
                          <div className="flex items-center justify-between gap-2">
                            <span className="font-semibold text-foreground">
                              {c.actionId}@v{c.actionVersion}
                            </span>
                            <StatusPill tone={statusTone(c.status)} label={c.status} />
                          </div>
                          {c.targetRef ? <p className="text-neutral-700">Target: {c.targetRef}</p> : null}
                          {c.blockedReason ? (
                            <p className="flex items-start gap-1 text-status-failed-text">
                              <ShieldAlert className="mt-0.5 size-3.5 shrink-0" aria-hidden />
                              <span>{c.blockedReason}</span>
                            </p>
                          ) : null}
                          {c.provenance ? <p className="text-neutral-600">Provenance: {c.provenance}</p> : null}
                        </li>
                      ))}
                    </ul>
                  )}
                  <p className="mt-auto text-meta text-neutral-600">{allowlistNote}</p>
                </div>
              </div>
            </Blueprint>
          </div>
        ) : null}
      </div>
    </div>
  )
}

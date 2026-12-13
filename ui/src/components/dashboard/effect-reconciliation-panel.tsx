"use client"

import { useCallback, useEffect, useMemo, useState } from "react"
import { createPromiseClient } from "@connectrpc/connect"

import { WorkflowPlatformService } from "@/gen/paprika/workflows/v1/workflows_connect"
import type {
  EffectInvocationDetail,
  EffectInvocationSummary,
  EvaluateEffectSafetyScenarioResponse,
} from "@/gen/paprika/workflows/v1/workflows_pb"
import { Blueprint, BoardHeader } from "@/components/ui/blueprint"
import { ConsoleButton } from "@/components/ui/console-button"
import { StatusPill } from "@/components/ui/status-chip"
import { createTransport } from "@/lib/transport"
import type { StatusTone } from "@/lib/status-tone"

interface EffectReconciliationPanelProps {
  namespace: string
  project: string
}

const SAFETY_SCENARIOS = [
  { id: "crash_after_mutation_before_persistence", label: "Crash after mutation", hint: "Blocks blind retry & reconciles via operation-key receipt" },
  { id: "desired_state_without_attribution", label: "Unattributed desired state", hint: "Distinguishes target-at-desired from causal proof" },
  { id: "stale_review_after_wait", label: "Stale review after wait", hint: "Post-wait revalidation rejects drifted target/release" },
  { id: "concurrent_target_change", label: "Concurrent target change", hint: "Dispatch revalidation catches live revision & plan hash drift" },
  { id: "cancel_with_active_external_effect", label: "Cancel active + compensation", hint: "Preserves active effect separately from compensation receipt" },
] as const

function phaseTone(value: string): StatusTone {
  switch (value) {
    case "action_completed":
    case "completed":
    case "passed":
    case "recovered":
    case "attributed_to_this_invocation":
      return "healthy"
    case "outcome_unknown":
    case "reconciling":
    case "inconclusive":
    case "desired_state_unattributed":
    case "uncertain_preserved":
    case "cancelled_effect_active":
    case "cancelled_active":
      return "degraded"
    case "failed":
    case "not_recovered":
    case "conflict_stale_target":
      return "failed"
    default:
      return "pending"
  }
}

export function EffectReconciliationPanel({ namespace, project }: EffectReconciliationPanelProps) {
  const client = useMemo(() => createPromiseClient(WorkflowPlatformService, createTransport()), [])

  const [invocations, setInvocations] = useState<EffectInvocationSummary[]>([])
  const [selectedId, setSelectedId] = useState<string>("")
  const [detail, setDetail] = useState<EffectInvocationDetail | null>(null)
  const [scenarioResult, setScenarioResult] = useState<EvaluateEffectSafetyScenarioResponse | null>(null)
  const [loading, setLoading] = useState(true)
  const [busyAction, setBusyAction] = useState<string | null>(null)
  const [errorBanner, setErrorBanner] = useState<string | null>(null)
  const [statusNote, setStatusNote] = useState<string | null>(null)

  const [notices, setNotices] = useState({
    preflight: "Non-mutating preflight reuses #242 target-aware planning; legacy ApplyBundle DryRun is never treated as a guaranteed read-only planner.",
    attribution: "A target already at the desired value is distinguished from proof that this invocation caused it.",
    retry: "Transport retries reuse the invocation's operation key after reconciliation confirms non-application; a new user-requested execution always creates a fresh invocation and operation key (#244).",
    compensation: "Action completion, post-change verification, and incident recovery (recovered / not_recovered / inconclusive) are tracked separately. Compensation is a distinct action with its own operation key and receipt.",
    namespaceIsolation: "Kubernetes Job execution namespace is strictly isolated from the mutated target namespace.",
  })

  const [probeReceiptFound, setProbeReceiptFound] = useState(false)
  const [probeReceiptId, setProbeReceiptId] = useState("")
  const [probeTargetDesired, setProbeTargetDesired] = useState(true)
  const [probeConfirmedNotApplied, setProbeConfirmedNotApplied] = useState(false)

  const loadDetail = useCallback(
    async (invocationId: string) => {
      try {
        const res = await client.getEffectInvocation({ namespace, project, invocationId })
        if (res.invocation) {
          setDetail(res.invocation)
          setSelectedId(invocationId)
        }
        setErrorBanner(null)
      } catch (err) {
        setErrorBanner(err instanceof Error ? err.message : "Failed to load effect invocation")
      }
    },
    [client, namespace, project]
  )

  useEffect(() => {
    let cancelled = false
    async function loadInitial() {
      try {
        const res = await client.listEffectInvocations({ namespace, project })
        if (cancelled) return
        setInvocations(res.invocations)
        setNotices((prev) => ({
          preflight: res.preflightPlannerNotice || prev.preflight,
          attribution: res.attributionBoundaryNotice || prev.attribution,
          retry: res.retryDistinctionNotice || prev.retry,
          compensation: res.compensationBoundaryNotice || prev.compensation,
          namespaceIsolation: res.namespaceIsolationNotice || prev.namespaceIsolation,
        }))
        if (res.invocations.length > 0) {
          const first = res.invocations[0].invocationId
          const det = await client.getEffectInvocation({ namespace, project, invocationId: first })
          if (!cancelled && det.invocation) {
            setDetail(det.invocation)
            setSelectedId(first)
          }
        } else {
          setDetail(null)
        }
        setErrorBanner(null)
      } catch (err) {
        if (!cancelled) {
          setErrorBanner(err instanceof Error ? err.message : "Failed to list effect invocations")
        }
      } finally {
        if (!cancelled) setLoading(false)
      }
    }
    void loadInitial()
    return () => {
      cancelled = true
    }
  }, [client, namespace, project])

  const handleRunScenario = async (scenario: string) => {
    setBusyAction(scenario)
    setErrorBanner(null)
    try {
      const res = await client.evaluateEffectSafetyScenario({ namespace, project, scenario })
      setScenarioResult(res)
    } catch (err) {
      setErrorBanner(err instanceof Error ? err.message : "Failed to evaluate safety scenario")
    } finally {
      setBusyAction(null)
    }
  }

  const handleReconcile = async () => {
    if (!detail) return
    setBusyAction("reconcile")
    setErrorBanner(null)
    try {
      const res = await client.reconcileEffectInvocation({
        namespace,
        project,
        invocationId: detail.invocationId,
        providerReceiptFound: probeReceiptFound,
        providerReceiptId: probeReceiptId.trim(),
        providerReceiptOperationKey: probeReceiptFound ? detail.operationKey : "",
        providerConfirmedNotApplied: probeConfirmedNotApplied,
        targetAtDesiredValue: probeTargetDesired,
      })
      if (res.invocation) {
        setDetail(res.invocation)
      }
      if (res.decision) {
        setStatusNote(`Reconciled: attribution=${res.decision.attribution} · phase=${res.decision.resultingPhase}. ${res.decision.summary}`)
      }
    } catch (err) {
      setErrorBanner(err instanceof Error ? err.message : "Failed to reconcile uncertain effect")
    } finally {
      setBusyAction(null)
    }
  }

  const inspected = detail ?? scenarioResult?.invocation ?? null

  return (
    <div className="space-y-4">
      {errorBanner ? (
        <div role="alert" className="border border-rose-300 bg-rose-50 px-4 py-2.5 text-sm text-rose-900">
          {errorBanner}
        </div>
      ) : null}

      {statusNote ? (
        <div role="status" className="border border-emerald-300 bg-emerald-50 px-4 py-2.5 text-sm text-emerald-900">
          {statusNote}
        </div>
      ) : null}

      {/* Safety invariants & deterministic scenario verifier */}
      <Blueprint>
        <BoardHeader
          index="EFFECTS"
          title="Target-bound action dispatch & uncertain effect reconciliation"
          meta={
            <span className="font-mono text-meta text-neutral-600">
              {loading ? "Loading…" : `${invocations.length} persisted invocation(s) in ${namespace}/${project}`}
            </span>
          }
        />

        <div className="space-y-3 border-t border-rule p-4">
          <div className="grid grid-cols-1 gap-2 md:grid-cols-2">
            <p className="border border-rule bg-inset/40 px-3 py-2 font-mono text-[11px] text-neutral-700">
              {notices.preflight}
            </p>
            <p className="border border-rule bg-inset/40 px-3 py-2 font-mono text-[11px] text-neutral-700">
              {notices.attribution}
            </p>
          </div>

          <div>
            <p className="font-mono text-kicker font-semibold tracking-[0.08em] text-neutral-600 uppercase">
              Deterministic safety scenario verification (no live cluster mutation)
            </p>
            <div className="mt-2 flex flex-wrap gap-2">
              {SAFETY_SCENARIOS.map((sc) => (
                <ConsoleButton
                  key={sc.id}
                  tone={scenarioResult?.scenario === sc.id ? "primary" : "secondary"}
                  disabled={busyAction !== null}
                  onClick={() => void handleRunScenario(sc.id)}
                >
                  {busyAction === sc.id ? "Running…" : sc.label}
                </ConsoleButton>
              ))}
            </div>
          </div>

          {scenarioResult ? (
            <div data-testid="effect-safety-scenario" className="border border-indigo-200 bg-indigo-50/40 p-3 text-xs">
              <div className="flex flex-wrap items-center justify-between gap-2">
                <p className="font-mono font-semibold text-indigo-950">
                  Scenario: {scenarioResult.scenario}
                </p>
                <div className="flex flex-wrap gap-1.5">
                  <StatusPill
                    tone={scenarioResult.passedInvariants ? "healthy" : "failed"}
                    label={scenarioResult.passedInvariants ? "Invariants passed" : "Failed"}
                  />
                  <StatusPill
                    tone={scenarioResult.namespaceIsolated ? "healthy" : "failed"}
                    label={scenarioResult.namespaceIsolated ? "Job NS isolated" : "NS collision"}
                  />
                </div>
              </div>
              <p className="mt-1 text-neutral-800">{scenarioResult.summary}</p>
              <ul className="mt-2 space-y-1 font-mono text-[11px] text-neutral-700">
                {scenarioResult.assertions.map((a, idx) => (
                  <li key={idx}>✓ {a}</li>
                ))}
              </ul>
              {scenarioResult.compensation ? (
                <div className="mt-2.5 border border-emerald-300 bg-emerald-50/60 p-2 font-mono text-[11px] text-emerald-950">
                  Separate compensation receipt: <span className="font-semibold">{scenarioResult.compensation.invocationId}</span>{" "}
                  (opKey={scenarioResult.compensation.operationKey} · completion={scenarioResult.compensation.actionCompletion} · recovery={scenarioResult.compensation.recoveryOutcome})
                </div>
              ) : null}
            </div>
          ) : null}
        </div>
      </Blueprint>

      {/* Main 2-column ledger + detailed invocation inspector */}
      <div className="grid grid-cols-1 gap-4 lg:grid-cols-12">
        {/* Left: Persisted invocations */}
        <div className="min-w-0 lg:col-span-5">
          <Blueprint>
            <div className="p-4">
              <h2 className="font-mono text-kicker font-semibold tracking-[0.08em] text-neutral-600 uppercase">
                Persisted effect invocations ({invocations.length})
              </h2>
              {invocations.length === 0 ? (
                <p className="mt-2 text-xs text-neutral-600">
                  No live target-bound effect invocations persisted in <span className="font-mono">{namespace}/{project}</span>. Run any safety scenario above to inspect full reconciliation semantics without mutating a cluster.
                </p>
              ) : (
                <ul data-testid="effect-invocation-list" className="mt-2.5 divide-y divide-rule border border-rule">
                  {invocations.map((inv) => {
                    const selected = selectedId === inv.invocationId
                    return (
                      <li key={inv.invocationId} className={`p-3 ${selected ? "bg-primary/5" : "bg-card"}`}>
                        <div className="flex flex-col gap-1.5 sm:flex-row sm:items-center sm:justify-between">
                          <button
                            type="button"
                            onClick={() => void loadDetail(inv.invocationId)}
                            className="text-left font-mono text-xs font-semibold text-foreground underline-offset-2 hover:underline"
                          >
                            {inv.invocationId} · {inv.actionId}@v{inv.actionVersion}
                          </button>
                          <StatusPill tone={phaseTone(inv.phase)} label={inv.phase} />
                        </div>
                        <p className="mt-1 break-words font-mono text-[11px] text-neutral-600">
                          {inv.targetSummary} · opKey={inv.operationKey}
                        </p>
                        <div className="mt-1.5 flex flex-wrap gap-1.5">
                          <StatusPill tone={phaseTone(inv.attribution)} label={`attr:${inv.attribution}`} />
                          <StatusPill tone={phaseTone(inv.postChangeVerification)} label={`verify:${inv.postChangeVerification}`} />
                          <StatusPill tone={phaseTone(inv.recoveryOutcome)} label={`recovery:${inv.recoveryOutcome}`} />
                        </div>
                      </li>
                    )
                  })}
                </ul>
              )}
            </div>
          </Blueprint>
        </div>

        {/* Right: Detailed binding, attempts, receipts, reconciliation & retry classification */}
        <div className="min-w-0 lg:col-span-7">
          <Blueprint>
            <div data-testid="effect-invocation-inspector" className="p-4">
              <h2 className="font-mono text-kicker font-semibold tracking-[0.08em] text-neutral-600 uppercase">
                Effect binding, receipts &amp; reconciliation inspector
              </h2>
              {inspected ? (
                <div className="mt-3 space-y-3 text-xs">
                  <div className="flex flex-wrap items-start justify-between gap-2 border border-rule bg-inset/40 p-3">
                    <div className="min-w-0">
                      <p className="font-mono text-sm font-semibold text-foreground">
                        {inspected.invocationId} · {inspected.actionRef?.actionId}@v{inspected.actionRef?.version}
                      </p>
                      <p className="mt-0.5 break-all font-mono text-[11px] text-neutral-600">
                        Operation key: <span className="font-semibold text-foreground">{inspected.operationKey}</span> · intent persisted: {String(inspected.intentPersisted)}
                      </p>
                    </div>
                    <StatusPill tone={phaseTone(inspected.phase)} label={inspected.phase} />
                  </div>

                  {/* Three independent outcome axes */}
                  <div className="grid grid-cols-1 gap-2 sm:grid-cols-3">
                    <div className="border border-rule p-2.5">
                      <p className="font-mono text-[10px] text-neutral-600 uppercase">1. Action completion</p>
                      <div className="mt-1">
                        <StatusPill tone={phaseTone(inspected.actionCompletion)} label={inspected.actionCompletion} />
                      </div>
                      <p className="mt-1 font-mono text-[10px] text-neutral-600">
                        Attribution: {inspected.attribution}
                      </p>
                    </div>
                    <div className="border border-rule p-2.5">
                      <p className="font-mono text-[10px] text-neutral-600 uppercase">2. Post-change verification</p>
                      <div className="mt-1">
                        <StatusPill tone={phaseTone(inspected.postChangeVerification)} label={inspected.postChangeVerification} />
                      </div>
                      {inspected.verificationSummary ? (
                        <p className="mt-1 text-[11px] text-neutral-700">{inspected.verificationSummary}</p>
                      ) : null}
                    </div>
                    <div className="border border-rule p-2.5">
                      <p className="font-mono text-[10px] text-neutral-600 uppercase">3. Incident recovery</p>
                      <div className="mt-1">
                        <StatusPill tone={phaseTone(inspected.recoveryOutcome)} label={inspected.recoveryOutcome} />
                      </div>
                      {inspected.recoverySummary ? (
                        <p className="mt-1 text-[11px] text-neutral-700">{inspected.recoverySummary}</p>
                      ) : null}
                    </div>
                  </div>

                  {/* Target binding & Job namespace isolation */}
                  {inspected.binding ? (
                    <div className="border border-rule p-3">
                      <p className="font-mono text-[10px] font-semibold text-neutral-600 uppercase">
                        Bound target, plan hash &amp; namespace isolation
                      </p>
                      <dl className="mt-2 grid grid-cols-1 gap-x-4 gap-y-1.5 font-mono text-[11px] sm:grid-cols-2">
                        <div>
                          <dt className="text-neutral-500">Target</dt>
                          <dd className="break-all text-foreground">
                            {inspected.binding.targetCluster}/{inspected.binding.targetNamespace} {inspected.binding.targetKind}/{inspected.binding.targetName}
                          </dd>
                        </div>
                        <div>
                          <dt className="text-neutral-500">Bound revision &amp; plan hash</dt>
                          <dd className="break-all text-foreground">
                            {inspected.binding.resourceRevision} · {inspected.binding.planHash}
                          </dd>
                        </div>
                        <div>
                          <dt className="text-neutral-500">Job execution namespace</dt>
                          <dd className="text-foreground">
                            {inspected.binding.jobExecutionNamespace || "(native adapter)"}
                          </dd>
                        </div>
                        <div>
                          <dt className="text-neutral-500">Execution policy &amp; rollback</dt>
                          <dd className="break-all text-foreground">
                            {inspected.binding.executionPolicy}
                            {inspected.binding.rollbackBinding
                              ? ` · restore ${inspected.binding.rollbackBinding.restoreRelease}`
                              : ""}
                          </dd>
                        </div>
                      </dl>
                    </div>
                  ) : null}

                  {/* Retry classification (#244) */}
                  {inspected.retryClassification ? (
                    <div className="border border-rule bg-inset/30 p-3">
                      <div className="flex flex-wrap items-center justify-between gap-2">
                        <p className="font-mono text-[10px] font-semibold text-neutral-600 uppercase">
                          Retry classification (#244)
                        </p>
                        <StatusPill
                          tone={inspected.retryClassification.allowed ? "healthy" : "degraded"}
                          label={inspected.retryClassification.nextTriggerKind}
                        />
                      </div>
                      <p className="mt-1 text-neutral-800">{inspected.retryClassification.reason}</p>
                      <p className="mt-1 font-mono text-[10px] text-neutral-600">
                        Reuses operation key: {String(inspected.retryClassification.reusesOperationKey)} · remaining attempts: {inspected.retryClassification.remainingAttempts}
                      </p>
                    </div>
                  ) : null}

                  {/* Reconcile uncertain effect form for persisted live invocations */}
                  {detail && (detail.phase === "outcome_unknown" || detail.phase === "reconciling") ? (
                    <div className="space-y-2 border border-amber-300 bg-amber-50/50 p-3">
                      <p className="font-mono text-[10px] font-semibold text-amber-900 uppercase">
                        Reconcile uncertain outcome before retry
                      </p>
                      <div className="flex flex-wrap gap-3 text-[11px]">
                        <label className="inline-flex items-center gap-1.5">
                          <input
                            type="checkbox"
                            checked={probeReceiptFound}
                            onChange={(e) => setProbeReceiptFound(e.target.checked)}
                          />
                          Provider receipt matched opKey
                        </label>
                        <label className="inline-flex items-center gap-1.5">
                          <input
                            type="checkbox"
                            checked={probeTargetDesired}
                            onChange={(e) => setProbeTargetDesired(e.target.checked)}
                          />
                          Target at desired value
                        </label>
                        <label className="inline-flex items-center gap-1.5">
                          <input
                            type="checkbox"
                            checked={probeConfirmedNotApplied}
                            onChange={(e) => setProbeConfirmedNotApplied(e.target.checked)}
                          />
                          Provider confirmed not applied
                        </label>
                      </div>
                      <div className="flex flex-wrap items-center gap-2">
                        <input
                          type="text"
                          value={probeReceiptId}
                          onChange={(e) => setProbeReceiptId(e.target.value)}
                          placeholder="Provider receipt ID (optional)"
                          className="min-w-[180px] flex-1 border border-rule-strong bg-card px-2 py-1 font-mono text-[11px]"
                        />
                        <ConsoleButton
                          tone="primary"
                          disabled={busyAction !== null}
                          onClick={() => void handleReconcile()}
                        >
                          {busyAction === "reconcile" ? "Reconciling…" : "Run reconciliation"}
                        </ConsoleButton>
                      </div>
                    </div>
                  ) : null}

                  {/* Reconciliations & attempts history */}
                  {inspected.reconciliations.length > 0 ? (
                    <div className="border border-rule p-3">
                      <p className="font-mono text-[10px] font-semibold text-neutral-600 uppercase">
                        Reconciliation decisions ({inspected.reconciliations.length})
                      </p>
                      <ul className="mt-1.5 space-y-1.5">
                        {inspected.reconciliations.map((d, idx) => (
                          <li key={idx} className="border border-rule bg-inset/40 p-2 text-[11px]">
                            <span className="font-mono font-semibold">{d.attribution}</span> →{" "}
                            <span className="font-mono">{d.resultingPhase}</span> (safe_to_retry={String(d.safeToTransportRetry)})
                            <p className="mt-0.5 text-neutral-700">{d.summary}</p>
                          </li>
                        ))}
                      </ul>
                    </div>
                  ) : null}
                </div>
              ) : (
                <p className="mt-2 text-xs text-neutral-600">
                  Select a persisted invocation or run any deterministic safety scenario above to inspect target binding, operation keys, receipts, and reconciliation decisions.
                </p>
              )}

              <div className="mt-4 space-y-1 border-t border-rule pt-3 font-mono text-[11px] text-neutral-600">
                <p>{notices.retry}</p>
                <p>{notices.compensation}</p>
                <p>{notices.namespaceIsolation}</p>
              </div>
            </div>
          </Blueprint>
        </div>
      </div>
    </div>
  )
}

"use client"

import Link from "next/link"
import { useCallback, useEffect, useMemo, useState } from "react"
import { createPromiseClient } from "@connectrpc/connect"

import { IntelligenceService } from "@/gen/paprika/intelligence/v1/intelligence_connect"
import type {
  RecoveryCandidatePlan,
  RecoveryHandoffContract,
  RecoveryRehearsalWorkspace,
} from "@/gen/paprika/intelligence/v1/intelligence_pb"
import { Blueprint, BoardHeader } from "@/components/ui/blueprint"
import { ConsoleButton } from "@/components/ui/console-button"
import { StatusPill } from "@/components/ui/status-chip"
import { createTransport } from "@/lib/transport"
import type { StatusTone } from "@/lib/status-tone"

interface RecoveryRehearsalWorkbenchProps {
  namespace: string
  project: string
}

function assumptionTone(state: string): StatusTone {
  switch (state) {
    case "verified":
      return "healthy"
    case "to_verify":
      return "degraded"
    case "unknown":
      return "missing"
    default:
      return "failed"
  }
}

export function RecoveryRehearsalWorkbench({ namespace, project }: RecoveryRehearsalWorkbenchProps) {
  const client = useMemo(() => createPromiseClient(IntelligenceService, createTransport()), [])
  const [workspace, setWorkspace] = useState<RecoveryRehearsalWorkspace | null>(null)
  const [selectedPlanId, setSelectedPlanId] = useState<string>("")
  const [handoff, setHandoff] = useState<RecoveryHandoffContract | null>(null)
  const [busy, setBusy] = useState(false)
  const [errorBanner, setErrorBanner] = useState<string | null>(null)

  useEffect(() => {
    let cancelled = false
    async function load() {
      try {
        const res = await client.getRecoveryRehearsal({
          namespace,
          project,
          incidentCaseId: "",
          selectedPlanId: "",
        })
        if (!cancelled && res.workspace) {
          setWorkspace(res.workspace)
          setSelectedPlanId(res.workspace.selectedPlanId || res.workspace.candidates[0]?.planId || "")
        }
      } catch (err) {
        if (!cancelled) setErrorBanner(err instanceof Error ? err.message : "Failed to load recovery rehearsal")
      }
    }
    void load()
    return () => {
      cancelled = true
    }
  }, [client, namespace, project])

  const selectedPlan: RecoveryCandidatePlan | null = useMemo(
    () => workspace?.candidates.find((c) => c.planId === selectedPlanId) ?? workspace?.candidates[0] ?? null,
    [workspace, selectedPlanId]
  )

  const handlePrepareHandoff = useCallback(async () => {
    if (!selectedPlan) return
    setBusy(true)
    try {
      const res = await client.prepareRecoveryHandoff({
        namespace,
        project,
        incidentCaseId: workspace?.incidentCaseId ?? "",
        planId: selectedPlan.planId,
      })
      if (res.handoff) setHandoff(res.handoff)
      setErrorBanner(null)
    } catch (err) {
      setErrorBanner(err instanceof Error ? err.message : "Failed to prepare recovery handoff")
    } finally {
      setBusy(false)
    }
  }, [client, namespace, project, selectedPlan, workspace])

  if (!workspace) {
    return <div className="h-48 animate-pulse border border-rule bg-inset" />
  }

  return (
    <div className="space-y-4">
      <Blueprint>
        <BoardHeader
          title="Compare recovery plans with explicit assumptions"
          meta={`${workspace.incidentCaseId || "Live fleet"} · Rehearsal · no changes applied`}
        />
        <div className="space-y-3 p-4">
          <div className="flex flex-wrap items-center justify-between gap-2">
            <div className="flex flex-wrap items-center gap-2">
              <StatusPill tone="pending" label="Rehearsal · zero live effects" />
              <span className="font-mono text-note text-neutral-600">
                Effect dispatched: {String(workspace.effectDispatched)}
              </span>
            </div>
            <div className="flex flex-wrap gap-1.5">
              <ConsoleButton tone="primary" disabled={busy || !selectedPlan} onClick={() => void handlePrepareHandoff()}>
                {busy ? "Preparing…" : "Prepare #267 handoff"}
              </ConsoleButton>
              <Link
                href="/dashboard/pipelines/effects/"
                className="inline-flex min-h-9 items-center border border-rule bg-card px-3 font-mono text-meta text-foreground hover:bg-inset"
              >
                Open #267 Effect dispatch
              </Link>
            </div>
          </div>

          <div className="grid gap-2 border border-rule bg-inset/50 p-3 text-note text-neutral-700 md:grid-cols-2">
            <p>{workspace.noMutationNotice}</p>
            <p>{workspace.directionNotice}</p>
          </div>

          {errorBanner ? (
            <div role="alert" className="border border-status-failed-line bg-status-failed-fill px-3 py-2 text-note text-status-failed-text">
              {errorBanner}
            </div>
          ) : null}

          {handoff ? (
            <div role="status" className="space-y-1 border border-status-healthy-line bg-status-healthy-fill p-3 font-mono text-note text-status-healthy-text">
              <p className="font-semibold">
                Prepared handoff {handoff.handoffId} · {handoff.planId}@{handoff.planVersion} ({handoff.planHash})
              </p>
              <p>
                Target: {handoff.target?.cluster}/{handoff.target?.namespace} {handoff.target?.kind}/{handoff.target?.name} (rev {handoff.target?.resourceRevision}) · Effect dispatched: {String(handoff.effectDispatched)} · Revalidation required at dispatch: {String(handoff.revalidationRequiredAtDispatch)}
              </p>
            </div>
          ) : null}
        </div>
      </Blueprint>

      <div className="grid gap-4 lg:grid-cols-[260px_minmax(0,1fr)]">
        {/* Observed live baseline column */}
        <Blueprint>
          <BoardHeader title="Live fleet snapshot" meta={workspace.incidentCaseId || namespace || "fleet"} />
          <dl className="divide-y divide-rule p-3 text-note">
            {Object.entries(workspace.observedSummary).map(([k, v]) => (
              <div key={k} className="flex flex-wrap justify-between gap-1 py-1.5">
                <dt className="font-mono text-neutral-600">{k.replace(/_/g, " ")}</dt>
                <dd className="font-mono font-semibold text-foreground">{v}</dd>
              </div>
            ))}
          </dl>
        </Blueprint>

        {/* Modelled recovery candidates A / B / C */}
        <div className="min-w-0 space-y-4">
          <Blueprint>
            <BoardHeader title="Candidate recovery branches" meta="Select branch to inspect diff" />
            <div className="space-y-2.5 p-3">
              {workspace.candidates.length === 0 ? (
                <p className="border border-rule bg-inset/40 p-4 text-note text-neutral-600">
                  No degraded applications, active canary rollouts, or rollback candidates observed in this scope.
                </p>
              ) : null}
              {workspace.candidates.map((cand) => {
                const isSelected = selectedPlan?.planId === cand.planId
                return (
                  <button
                    key={cand.planId}
                    type="button"
                    aria-pressed={isSelected}
                    onClick={() => {
                      setSelectedPlanId(cand.planId)
                      setHandoff(null)
                    }}
                    className={`w-full border p-3 text-left transition-colors focus:outline-2 focus:outline-primary ${
                      isSelected ? "border-primary bg-primary/5" : "border-rule bg-card hover:bg-inset/50"
                    }`}
                  >
                    <div className="grid gap-2 md:grid-cols-[minmax(0,1fr)_minmax(0,1fr)_210px]">
                      <div>
                        <p className="font-mono text-note font-semibold text-foreground">
                          [{cand.branchCode}] {cand.title}
                        </p>
                        <p className="mt-1 font-mono text-meta text-steel-700">
                          {cand.changeSummary} · {cand.changeScope}
                        </p>
                        <p className="mt-0.5 font-mono text-meta text-neutral-500">
                          {cand.planVersion} · {cand.planHash}
                        </p>
                      </div>
                      <ul className="space-y-1 text-meta text-neutral-700">
                        {cand.assumptions.map((a) => (
                          <li key={a.assumptionId} className="flex items-center gap-1.5">
                            <StatusPill tone={assumptionTone(a.state)} label={a.state.replace("_", " ")} />
                            <span>{a.summary}</span>
                          </li>
                        ))}
                      </ul>
                      <div className="border-t border-rule pt-2 md:border-t-0 md:border-l md:pt-0 md:pl-3">
                        <p className="text-meta text-neutral-600">Expected direction</p>
                        <p className="text-note font-semibold text-foreground">{cand.expectedDirection}</p>
                        <p className="text-meta text-neutral-600">{cand.expectedCondition}</p>
                      </div>
                    </div>
                  </button>
                )
              })}
            </div>
          </Blueprint>

          {selectedPlan ? (
            <Blueprint>
              <BoardHeader
                title={selectedPlan.title}
                meta={`Branch ${selectedPlan.branchCode} · ${selectedPlan.target?.kind}/${selectedPlan.target?.name}`}
              />
              <div className="grid gap-4 p-4 md:grid-cols-2">
                <div className="space-y-3 text-note">
                  <div>
                    <p className="text-label font-semibold text-steel-700">Manifest diff</p>
                    <div className="mt-1.5 space-y-1 border border-rule bg-inset/40 p-2 font-mono">
                      {selectedPlan.manifestDiff.map((d) => (
                        <div key={d.key}>
                          <div className="bg-status-failed-fill px-2 py-0.5 text-status-failed-text">- {d.key}: {d.before}</div>
                          <div className="bg-status-healthy-fill px-2 py-0.5 text-status-healthy-text">+ {d.key}: {d.after}</div>
                        </div>
                      ))}
                    </div>
                  </div>
                  <div>
                    <p className="text-label font-semibold text-steel-700">Verification sequence</p>
                    <ol className="mt-1.5 space-y-1 font-mono text-meta text-neutral-800">
                      {selectedPlan.verificationSequence.map((step) => (
                        <li key={step} className="border border-rule bg-card px-2.5 py-1.5">{step}</li>
                      ))}
                    </ol>
                  </div>
                </div>

                <div className="space-y-3 text-note">
                  <div>
                    <p className="text-label font-semibold text-steel-700">Admission &amp; preflight (#241/#242/#233)</p>
                    <p className="mt-1 text-neutral-800">{selectedPlan.admissionEvidence}</p>
                    <p className="mt-1 text-meta text-neutral-600">{selectedPlan.preflightNotice}</p>
                    {selectedPlan.capacityNotice ? (
                      <p className="mt-1 border border-status-degraded-line bg-status-degraded-fill p-2 text-meta text-status-degraded-text">
                        {selectedPlan.capacityNotice}
                      </p>
                    ) : null}
                  </div>
                  <div>
                    <p className="text-label font-semibold text-steel-700">Assumptions &amp; resolving checks</p>
                    <ul className="mt-1.5 space-y-1.5">
                      {selectedPlan.assumptions.map((a) => (
                        <li key={a.assumptionId} className="border border-rule bg-card p-2">
                          <div className="flex flex-wrap items-center justify-between gap-1">
                            <span className="font-semibold text-foreground">{a.summary}</span>
                            <StatusPill tone={assumptionTone(a.state)} label={a.state.replace("_", " ")} />
                          </div>
                          <p className="mt-0.5 text-meta text-neutral-600">Check: {a.resolvingCheck}</p>
                        </li>
                      ))}
                    </ul>
                  </div>
                </div>
              </div>
            </Blueprint>
          ) : null}

          <Blueprint>
            <BoardHeader title="Rehearsal invariant verification" meta={`${workspace.fixtureScenarioChecks.length} checks`} />
            <div className="grid gap-2 p-3 sm:grid-cols-2">
              {workspace.fixtureScenarioChecks.map((sc) => (
                <div key={sc.scenarioId} className="border border-rule bg-card p-2.5 text-note">
                  <div className="flex items-center justify-between gap-2">
                    <span className="font-semibold text-foreground">{sc.title}</span>
                    <StatusPill tone={sc.passed ? "healthy" : "failed"} label={sc.passed ? "passed" : "failed"} />
                  </div>
                  <p className="mt-1 text-meta text-neutral-600">{sc.summary}</p>
                </div>
              ))}
            </div>
          </Blueprint>
        </div>
      </div>
    </div>
  )
}

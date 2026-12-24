"use client"

import Link from "next/link"
import { useCallback, useMemo, useState } from "react"
import { createPromiseClient } from "@connectrpc/connect"

import { IntelligenceService } from "@/gen/paprika/intelligence/v1/intelligence_connect"
import type {
  RecoveryCandidatePlan,
  RecoveryHandoffContract,
} from "@/gen/paprika/intelligence/v1/intelligence_pb"
import { LineState } from "@/components/line/line-state"
import { PageHead } from "@/components/line/page-head"
import { ConsoleButton, consoleButtonClass } from "@/components/ui/console-button"
import { StatusPill } from "@/components/ui/status-chip"
import { createTransport } from "@/lib/transport"

import { Id, Notice, plainWords } from "./page-bits"
import { assumedWords, RecoveryWays } from "./recovery-ways"
import { ReadState, useRead } from "./use-read"
import { ViewTabs } from "./view-tabs"

interface RecoveryRehearsalWorkbenchProps {
  namespace: string
  project: string
}

type Tab = "checks" | "rests" | "rehearsal"

const COUNT = ["No", "One", "Two", "Three", "Four"]

const MARKS: Record<string, "healthy" | "degraded" | "failed"> = {
  verified: "healthy",
  to_verify: "degraded",
  unknown: "degraded",
}

/** The figures of the moment, in the words of the page. A date is not one of them. */
function nowFigures(summary: Record<string, string>) {
  return Object.entries(summary)
    .filter(([key]) => !key.startsWith("snapshot"))
    .map(([key, value]) => ({ label: plainWords(key.replace(/_in_scope$/, "")).toLowerCase(), value }))
}

/** Ways out of what is wrong, each with what it takes for granted. Nothing is changed from here. */
export function RecoveryRehearsalWorkbench({ namespace, project }: RecoveryRehearsalWorkbenchProps) {
  const client = useMemo(() => createPromiseClient(IntelligenceService, createTransport()), [])
  const read = useCallback(
    async () =>
      (await client.getRecoveryRehearsal({ namespace, project, incidentCaseId: "", selectedPlanId: "" }))
        .workspace,
    [client, namespace, project]
  )
  const { value: workspace, loading, error, reload } = useRead(read, "Failed to load recovery rehearsal")
  const [chosenPlanId, setSelectedPlanId] = useState<string>("")
  const [tab, setTab] = useState<Tab>("checks")
  const [handoff, setHandoff] = useState<RecoveryHandoffContract | null>(null)
  const [busy, setBusy] = useState(false)
  const [errorBanner, setErrorBanner] = useState<string | null>(null)
  const selectedPlanId = chosenPlanId || workspace?.selectedPlanId || ""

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
    return (
      <>
        <PageHead title="Ways out" line={false} />
        <ReadState
          what="the ways out"
          loading={loading}
          error={error}
          onRetry={() => void reload()}
        />
      </>
    )
  }

  const effects = (
    <Link href="/dashboard/pipelines/effects/" className={consoleButtonClass()}>
      Effects
    </Link>
  )
  const now = nowFigures(workspace.observedSummary)

  if (!selectedPlan) {
    return (
      <>
        <PageHead
          title="Ways out"
          say="Nothing here needs one."
          line={false}
          actions={effects}
        />
        <LineState kind="empty" title="No way out is needed" className="mt-6">
          No application in reach is unwell or has drifted, and no canary is under way. When one is,
          the ways back are compared here before anybody uses one.
        </LineState>
        {now.length > 0 ? (
          <p className="pt-8 text-note text-muted-foreground">
            Looked at {now.map((item) => `${item.value} ${item.label}`).join(", ")}.
          </p>
        ) : null}
      </>
    )
  }

  const count = workspace.candidates.length
  const target = selectedPlan.target

  return (
    <div>
      <PageHead
        title={`${COUNT[count] ?? count} ${count === 1 ? "way" : "ways"} out`}
        say={
          <>
            {workspace.incidentCaseId ? `${workspace.incidentCaseId} on ${workspace.scope?.application}. ` : ""}
            {count === 1 ? "It is" : "They are"} only worked out so far. Nothing live was touched.
          </>
        }
        line={false}
        actions={
          <>
            {effects}
            <ConsoleButton
              tone="primary"
              disabled={busy || !selectedPlan.compatible}
              onClick={() => void handlePrepareHandoff()}
            >
              {busy ? "Preparing it" : "Prepare the handoff"}
            </ConsoleButton>
          </>
        }
      />

      <RecoveryWays
        now={now}
        plans={workspace.candidates}
        selected={selectedPlan.planId}
        onSelect={(planId) => {
          setSelectedPlanId(planId)
          setHandoff(null)
        }}
      />

      {errorBanner ? (
        <Notice tone="fail" className="pt-5">
          {errorBanner}
        </Notice>
      ) : null}
      {handoff ? (
        <Notice tone="good" className="pt-5">
          <b className="font-semibold">The handoff is ready: {handoff.handoffId}.</b> A person starts
          it under Effects, and it is checked again right before.{" "}
          <span className="text-note text-muted-foreground">
            {handoff.target?.kind} {handoff.target?.name} at{" "}
            <Id>{handoff.target?.resourceRevision}</Id>, plan <Id>{handoff.planHash}</Id>
          </span>
        </Notice>
      ) : null}

      <section aria-label={selectedPlan.title} className="mt-8 border-t-[5px] border-line pt-3">
        <div className="flex flex-wrap items-baseline gap-x-4 gap-y-1 pb-3">
          <h2 className="font-cond text-board leading-7 font-semibold">{selectedPlan.title}</h2>
          <span className="mr-auto text-(--text-secondary)">
            Changes {target?.kind} {target?.name}. {selectedPlan.changeScope}
          </span>
          <Id className="text-muted-foreground">
            {selectedPlan.planVersion}, {selectedPlan.planHash.slice(0, 19)}
          </Id>
        </div>
        <div className="grid items-start gap-x-10 gap-y-7 border-t border-rule pt-3 lg:grid-cols-2 xl:grid-cols-3">
          <div className="min-w-0">
            <h3 className="font-cond text-count leading-6 font-semibold">The exact change</h3>
            <div className="mt-2 bg-inset py-2.5 font-mono text-meta leading-5">
              {selectedPlan.manifestDiff.map((line) => (
                <div key={line.key}>
                  <div className="px-3.5 break-words text-diff-del-text line-through">
                    - {line.key}: {line.before}
                  </div>
                  <div className="bg-diff-add-bg px-3.5 break-words text-diff-add-text">
                    + {line.key}: {line.after}
                  </div>
                </div>
              ))}
            </div>
            <p className="pt-2 text-note text-muted-foreground">
              Nothing is applied from here. Effects does it, once a person starts it.
            </p>
          </div>

          <div className="min-w-0">
            <h3 className="font-cond text-count leading-6 font-semibold">In this order</h3>
            <ol className="pt-1">
              {selectedPlan.verificationSequence.map((step, index) => (
                <li key={step} className="relative flex gap-3 pt-2 pb-2">
                  {index < selectedPlan.verificationSequence.length - 1 ? (
                    <i aria-hidden="true" className="absolute top-8 -bottom-2 left-[11px] w-0.5 bg-ahead" />
                  ) : null}
                  <span
                    aria-hidden="true"
                    className="flex size-6 flex-none items-center justify-center rounded-full border-2 border-line text-note font-semibold"
                  >
                    {index + 1}
                  </span>
                  {step.replace(/^\d+\.\s*/, "")}
                </li>
              ))}
            </ol>
          </div>

          <div className="min-w-0 lg:max-xl:col-span-2">
            <ViewTabs
              label="About this way out"
              tabs={[
                { value: "checks" as const, label: "Safety checks" },
                { value: "rests" as const, label: "What it rests on", count: selectedPlan.assumptions.length },
                { value: "rehearsal" as const, label: "Rehearsal", count: workspace.fixtureScenarioChecks.length },
              ]}
              value={tab}
              onValueChange={setTab}
              className="-mt-2 mb-1 gap-5"
            />
            {tab === "checks" ? (
              <div className="grid gap-2.5">
                <p>{selectedPlan.admissionEvidence}</p>
                {selectedPlan.capacityNotice ? (
                  <p className="text-status-degraded-text">{selectedPlan.capacityNotice}</p>
                ) : null}
                {selectedPlan.openQuestion ? (
                  <p>
                    <b className="font-semibold">Still open:</b> {selectedPlan.openQuestion}
                  </p>
                ) : null}
                <p className="text-note text-muted-foreground">{selectedPlan.preflightNotice}</p>
              </div>
            ) : null}
            {tab === "rests" ? (
              <ul>
                {selectedPlan.assumptions.map((item) => (
                  <li key={item.assumptionId} className="border-b border-rule py-2 last:border-b-0">
                    <div className="flex items-baseline gap-4">
                      <b className="mr-auto font-medium">{item.summary}</b>
                      <StatusPill
                        tone={MARKS[item.state] ?? "failed"}
                        label={assumedWords(item.state).label}
                      />
                    </div>
                    <p className="text-note text-(--text-secondary)">To find out: {item.resolvingCheck}</p>
                  </li>
                ))}
                {selectedPlan.prerequisites.map((item) => (
                  <li key={item} className="border-b border-rule py-2 last:border-b-0">
                    First: {item}
                  </li>
                ))}
              </ul>
            ) : null}
            {tab === "rehearsal" ? (
              <>
                <ul>
                  {workspace.fixtureScenarioChecks.map((check) => (
                    <li key={check.scenarioId} className="border-b border-rule py-2 last:border-b-0">
                      <div className="flex items-baseline gap-4">
                        <b className="mr-auto font-medium">{check.title}</b>
                        <StatusPill
                          tone={check.passed ? "healthy" : "failed"}
                          label={check.passed ? "Held" : "Did not hold"}
                        />
                      </div>
                      <p className="text-note text-(--text-secondary)">{check.summary}</p>
                    </li>
                  ))}
                </ul>
                <p className="pt-3 text-note text-muted-foreground">
                  {workspace.noMutationNotice} {workspace.directionNotice}
                </p>
              </>
            ) : null}
          </div>
        </div>
      </section>
    </div>
  )
}

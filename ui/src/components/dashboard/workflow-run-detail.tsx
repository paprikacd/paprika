"use client"

import { useState } from "react"

import type {
  WorkflowRunDetail,
  WorkflowStepInvocationProto,
  WorkflowWaitRecordProto,
} from "@/gen/paprika/v1/api_pb"
import { Facts, Section } from "@/components/line/section"
import { ConsoleButton } from "@/components/ui/console-button"
import { StatusPill } from "@/components/ui/status-chip"
import { cn } from "@/lib/utils"

import { FlowTrack, type FlowStop } from "./flow-track"
import {
  Code,
  Id,
  More,
  Notice,
  plainWords,
  whenAt,
  workflowMark,
  workflowStation,
} from "./page-bits"
import { ViewTabs } from "./view-tabs"

const ENDED = ["succeeded", "failed", "cancelled"]

const WAITS_FOR: Record<string, string> = {
  human_review: "A person",
  timer: "A time",
  external_event: "Something outside",
}

type SideView = "journal" | "choices" | "setup"

/** One run: its steps on a line, the step you are at, and what you can do. */
export function WorkflowRunDetailView({
  detail,
  selectedStep,
  onSelectStep,
  banner,
  busy,
  notices,
  onTogglePause,
  onCancel,
  onResumeWait,
}: {
  detail: WorkflowRunDetail
  selectedStep: string
  onSelectStep: (stepName: string) => void
  banner: { tone: React.ComponentProps<typeof Notice>["tone"]; text: string } | null
  busy: boolean
  notices: { pin: string; replay: string; cancel: string }
  onTogglePause: () => void
  onCancel: () => void
  onResumeWait: (wait: WorkflowWaitRecordProto) => void
}) {
  const [view, setView] = useState<SideView>("journal")
  const ended = ENDED.includes(detail.phase)
  const invocation =
    detail.invocations.find((item) => item.stepName === selectedStep) ?? detail.invocations[0]
  const step = selectedStep || invocation?.stepName || ""
  const choices = detail.conditions.length + detail.fanIns.length

  return (
    <Section
      title={detail.pinnedWorkflow?.title || detail.pinnedWorkflow?.workflowId || detail.runId}
      meta={detail.scopeLabel || [detail.namespace, detail.application].filter(Boolean).join("/")}
      className="mt-8"
    >
      <FlowTrack
        label="Steps of this run"
        entry={false}
        stops={runStops(detail)}
        selected={step}
        onSelect={onSelectStep}
        className="mt-3"
      />

      {banner ? (
        <Notice tone={banner.tone} className="pt-4 font-medium">
          {banner.text}
        </Notice>
      ) : null}
      {detail.cancellation ? <Cancelled detail={detail} fallback={notices.cancel} /> : null}

      <div className="mt-6 grid items-start gap-x-10 gap-y-8 lg:grid-cols-2 xl:grid-cols-[minmax(0,1fr)_minmax(0,1.2fr)_minmax(0,0.9fr)]">
        <StepFacts
          detail={detail}
          name={step}
          invocation={invocation?.stepName === step ? invocation : undefined}
          busy={busy || ended}
          onResumeWait={onResumeWait}
        />

        <div className="min-w-0 border-t-2 border-line pt-1">
          <ViewTabs
            label="About this run"
            tabs={[
              { value: "journal", label: "Journal", count: detail.journalEntries.length },
              { value: "choices", label: "Choices and joins", count: choices },
              { value: "setup", label: "Setup" },
            ]}
            value={view}
            onValueChange={setView}
            className="gap-5"
          />
          {view === "journal" ? <Journal detail={detail} /> : null}
          {view === "choices" ? <Choices detail={detail} /> : null}
          {view === "setup" ? <Setup detail={detail} pinNotice={notices.pin} /> : null}
        </div>

        <Section title="With this run" className="lg:col-span-2 xl:col-span-1">
          <p className="pt-1 text-(--text-secondary)">
            {ended
              ? "It has ended. Nothing here can start it again."
              : detail.paused
                ? `Paused${detail.pausedBy ? ` by ${detail.pausedBy}` : ""}. No new step starts until it goes on.`
                : "Pausing lets what is running finish. No new step starts."}
          </p>
          <div className="flex flex-wrap gap-2.5 pt-3">
            <ConsoleButton disabled={busy || ended} onClick={onTogglePause}>
              {detail.paused ? "Go on" : "Pause"}
            </ConsoleButton>
            <ConsoleButton tone="destructive" disabled={busy || ended} onClick={onCancel}>
              Cancel run
            </ConsoleButton>
          </div>
          <p className="pt-4 text-note text-muted-foreground">
            {notices.replay} Calls made again so far: {detail.replayPlan?.reissuedCallCount ?? "not reported"}.
          </p>
        </Section>
      </div>
    </Section>
  )
}

/** The declared steps in order; an older run that kept none shows what it did. */
function runStops(detail: WorkflowRunDetail): FlowStop[] {
  const byStep = new Map(detail.invocations.map((item) => [item.stepName, item]))
  const steps =
    detail.steps.length > 0
      ? detail.steps.map((step) => ({
          name: step.name,
          kind: step.kind,
          after: [...step.dependsOn, ...step.optionalDepends],
        }))
      : detail.invocations.map((item, index) => ({
          name: item.stepName,
          kind: item.kind,
          after: index === 0 ? [] : [detail.invocations[index - 1].stepName],
        }))
  const left = new Set(detail.replayPlan?.skippedBranchSteps ?? [])
  return steps.map((step) => {
    const status = byStep.get(step.name)?.status ?? (left.has(step.name) ? "skipped" : "")
    const words = status ? plainWords(status) : "Not yet"
    return {
      id: step.name,
      label: plainWords(step.name),
      after: step.after,
      state: workflowStation(status),
      stateLabel: words,
      note: status === "completed" || !status ? step.kind : `${step.kind}, ${words.toLowerCase()}`,
    }
  })
}

function StepFacts({
  detail,
  name,
  invocation,
  busy,
  onResumeWait,
}: {
  detail: WorkflowRunDetail
  name: string
  invocation?: WorkflowStepInvocationProto
  busy: boolean
  onResumeWait: (wait: WorkflowWaitRecordProto) => void
}) {
  const waits = detail.waits.filter((wait) => wait.stepName === name)
  const others = detail.waits.filter((wait) => wait.status === "waiting" && wait.stepName !== name)
  return (
    <section
      aria-label={`Step ${plainWords(name)}`}
      className="min-w-0 border-t-2 border-line pt-3"
    >
      <div className="flex flex-wrap items-center gap-x-3">
        <h3 className="font-cond text-board leading-7 font-semibold break-words">
          {plainWords(name)}
        </h3>
        {invocation ? (
          <StatusPill
            tone={workflowMark(invocation.status)}
            label={plainWords(invocation.status)}
          />
        ) : null}
      </div>
      {!invocation ? (
        <p className="pt-1 text-(--text-secondary)">The run has not come to this step.</p>
      ) : null}

      {waits.map((wait) => (
        <div key={wait.waitId} className="pt-2.5">
          <Facts
            items={[
              { label: "Waits for", value: WAITS_FOR[wait.kind] ?? plainWords(wait.kind) },
              ...(whenAt(wait.timerDeadlineUnixMs)
                ? [{ label: "Open until", value: whenAt(wait.timerDeadlineUnixMs) }]
                : []),
              ...(wait.correlationKey
                ? [{ label: "About", value: <Id>{wait.correlationKey}</Id> }]
                : []),
              ...(wait.status === "waiting"
                ? []
                : [
                    {
                      label: plainWords(wait.status),
                      value:
                        [`by ${wait.consumedBy || "the system"}`, whenAt(wait.consumedAtUnixMs)]
                          .filter(Boolean)
                          .join(", "),
                    },
                  ]),
              { label: "Wait id", value: <Id>{wait.waitId}</Id> },
            ]}
          />
          {wait.payloadJson ? <Code className="mt-2.5 max-h-32">{wait.payloadJson}</Code> : null}
          {wait.status === "waiting" ? (
            <ConsoleButton
              tone="primary"
              disabled={busy}
              onClick={() => onResumeWait(wait)}
              className="mt-3"
            >
              Approve and go on
            </ConsoleButton>
          ) : null}
        </div>
      ))}

      {invocation ? (
        <>
          {invocation.completedResult ? (
            <Code className="mt-2.5 max-h-40">{invocation.completedResult}</Code>
          ) : null}
          <Facts
            className="pt-2.5"
            items={[
              {
                label: "Tries",
                value: invocation.attempts.length === 0 ? "None yet" : invocation.attempts.length,
              },
              { label: "Id", value: <Id>{invocation.invocationId}</Id> },
              { label: "Effect", value: <Id>{invocation.logicalEffectId}</Id> },
            ]}
          />
          {invocation.attempts.length > 0 ? (
            <ul className="pt-2">
              {invocation.attempts.map((attempt) => (
                <li key={attempt.attemptId} className="border-t border-rule py-2 text-note">
                  <span className="flex flex-wrap items-center gap-x-2.5">
                    <b className="font-medium">Try {attempt.attemptNumber}</b>
                    <StatusPill
                      tone={workflowMark(attempt.status)}
                      label={plainWords(attempt.status)}
                    />
                  </span>
                  <span className="block text-muted-foreground">
                    On {attempt.workerId}, turn {String(attempt.fenceEpoch)},{" "}
                    <Id>{attempt.attemptId}</Id>
                  </span>
                  {attempt.errorMessage ? (
                    <span className="block text-status-failed-text">{attempt.errorMessage}</span>
                  ) : null}
                </li>
              ))}
            </ul>
          ) : null}
        </>
      ) : null}
      {others.length > 0 ? (
        <p className="pt-2 text-note text-status-degraded-text">
          Also waiting: {others.map((wait) => plainWords(wait.stepName)).join(", ")}.
        </p>
      ) : null}
    </section>
  )
}

function Journal({ detail }: { detail: WorkflowRunDetail }) {
  if (detail.journalEntries.length === 0) {
    return <p className="pt-2 text-(--text-secondary)">Nothing is written down yet.</p>
  }
  return (
    <ol className="max-h-[420px] overflow-auto pt-2">
      {detail.journalEntries.map((entry, index) => {
        const mark = workflowMark(entry.status)
        return (
          <li key={entry.eventId} className="relative flex gap-3 pb-2.5 pl-6">
            {index < detail.journalEntries.length - 1 ? (
              <i aria-hidden="true" className="absolute top-2.5 -bottom-2 left-[5px] w-[3px] bg-line" />
            ) : null}
            <i
              aria-hidden="true"
              className={cn(
                "absolute top-[5px] left-0.5 size-[9px] rounded-full bg-line",
                mark === "degraded" && "bg-status-degraded-line",
                mark === "failed" && "bg-status-failed-text",
                mark === "live" && "bg-live",
                mark === "pending" && "border-2 border-line bg-background",
              )}
            />
            <time
              dateTime={
                entry.occurredAtUnixMs > BigInt(0)
                  ? new Date(Number(entry.occurredAtUnixMs)).toISOString()
                  : undefined
              }
              className="w-[104px] flex-none text-note text-muted-foreground tabular-nums"
            >
              {whenAt(entry.occurredAtUnixMs)}
            </time>
            <span className="min-w-0">
              {entry.title}
              <span className="block text-note text-muted-foreground">
                {[plainWords(entry.status), entry.detail || plainWords(entry.operation)]
                  .filter(Boolean)
                  .join(", ")}
                {entry.projected ? "" : ", not in the journal yet"}
              </span>
            </span>
          </li>
        )
      })}
    </ol>
  )
}

const ANSWERS: Record<string, string> = { true: "Yes", false: "No", unknown: "Can't tell" }

function Choices({ detail }: { detail: WorkflowRunDetail }) {
  if (detail.conditions.length + detail.fanIns.length === 0) {
    return (
      <p className="pt-2 text-(--text-secondary)">
        This run has no choice to show and no lines to join.
      </p>
    )
  }
  return (
    <>
      <ul className="pt-1">
        {detail.conditions.map((choice) => (
          <li key={choice.stepName} className="border-b border-rule py-2.5 last:border-b-0">
            <span className="flex flex-wrap items-center justify-between gap-x-3">
              <b className="font-cond text-count leading-6 font-semibold">
                {plainWords(choice.stepName)}
              </b>
              <StatusPill
                tone={choice.outcome === "unknown" ? "degraded" : "healthy"}
                label={ANSWERS[choice.outcome] ?? plainWords(choice.outcome)}
              />
            </span>
            <Id className="block text-(--text-secondary)">{choice.expression}</Id>
            <span className="block text-note text-muted-foreground">
              Went to {plainWords(choice.evaluatedPath)}
            </span>
            {choice.missingInputs.length > 0 ? (
              <span className="block text-note text-status-degraded-text">
                Missing: {choice.missingInputs.join(", ")}
              </span>
            ) : null}
          </li>
        ))}
        {detail.fanIns.map((join) => (
          <li key={join.stepName} className="border-b border-rule py-2.5 last:border-b-0">
            <span className="flex flex-wrap items-center justify-between gap-x-3">
              <b className="font-cond text-count leading-6 font-semibold">
                {plainWords(join.stepName)}
              </b>
              <StatusPill
                tone={join.satisfied ? "healthy" : "pending"}
                label={join.satisfied ? "All in" : "Waits for more"}
              />
            </span>
            <span className="block text-note text-(--text-secondary)">
              {Object.keys(join.completedRequired).length} of {join.requiredInputs.length} it needs
              {join.optionalInputs.length > 0
                ? `, ${Object.keys(join.completedOptional).length} of ${join.optionalInputs.length} it can do without`
                : ""}
            </span>
            {join.failedOptional.length > 0 ? (
              <span className="block text-note text-status-degraded-text">
                Went on without: {join.failedOptional.join(", ")}
              </span>
            ) : null}
            {join.blockedReason ? (
              <span className="block text-note text-muted-foreground">{join.blockedReason}</span>
            ) : null}
          </li>
        ))}
      </ul>
      <p className="pt-2 text-note text-muted-foreground">
        Missing proof counts as can&apos;t tell and takes its own way. It is never read as no.
      </p>
    </>
  )
}

function Setup({ detail, pinNotice }: { detail: WorkflowRunDetail; pinNotice: string }) {
  const { trigger, triggerPolicy, pinnedAgent, pinnedWorkflow, lease, replayPlan } = detail
  return (
    <>
      <Facts
        className="pt-3"
        items={[
          { label: "Workflow", value: `Version ${pinnedWorkflow?.version ?? "not reported"}` },
          {
            label: "Actions",
            value:
              detail.pinnedActions.length > 0
                ? detail.pinnedActions.map((action) => (
                    <Id key={action.actionId} className="block">
                      {action.actionId} v{action.version}
                    </Id>
                  ))
                : "None",
          },
          {
            label: "Agent",
            value: pinnedAgent
              ? `${pinnedAgent.agentId} on ${pinnedAgent.modelId}, ${pinnedAgent.maxCalls} calls at most, ${pinnedAgent.toolPolicyVersion}`
              : "None, only fixed actions",
          },
          ...(trigger
            ? [
                {
                  label: "Began because",
                  value: (
                    <>
                      <Id>{trigger.triggerId}</Id>
                      {trigger.incidentId ? `, for ${trigger.incidentId}` : ""}
                      {trigger.sourceEventId ? (
                        <>
                          , event <Id>{trigger.sourceEventId}</Id>
                        </>
                      ) : null}
                    </>
                  ),
                },
              ]
            : []),
          {
            label: "Same again",
            value: `${plainWords(triggerPolicy?.incidentCoalescing || "none")}, ${detail.coalescedTriggers.length} folded in`,
          },
          {
            label: "Two at once",
            value: (
              <>
                {plainWords(triggerPolicy?.resourceConcurrency || "allow")}
                {triggerPolicy?.resourceLockKey ? (
                  <Id className="block">{triggerPolicy.resourceLockKey}</Id>
                ) : (
                  ", nothing is locked"
                )}
              </>
            ),
          },
          ...(lease
            ? [{ label: "Held by", value: `${lease.workerId}, turn ${String(lease.fenceEpoch)}` }]
            : []),
          ...(replayPlan
            ? [
                {
                  label: "If it restarts",
                  value: `${replayPlan.alreadyCompletedSteps.length} steps stand, ${replayPlan.nextSchedulableSteps.length} can go next`,
                },
              ]
            : []),
          { label: "Run id", value: <Id>{detail.runId}</Id> },
        ]}
      />
      <p className="pt-3 text-note text-muted-foreground">{pinNotice}</p>
    </>
  )
}

function Cancelled({ detail, fallback }: { detail: WorkflowRunDetail; fallback: string }) {
  const record = detail.cancellation
  if (!record) return null
  return (
    <div role="alert" className="pt-4">
      <p className="font-medium">
        Cancelled by {record.cancelledBy || "somebody"}. Undoing it:{" "}
        {plainWords(record.rollbackCompensation || "not reported").toLowerCase()}.
      </p>
      <p className="text-(--text-secondary)">{record.reason || fallback}</p>
      {record.uncertainOutcomes.map((outcome) => (
        <p key={outcome.logicalEffectId} className="pt-1 text-status-degraded-text">
          Nobody knows if {plainWords(outcome.stepName).toLowerCase()} took effect. Look at the
          target before you undo or try again. <Id>{outcome.logicalEffectId}</Id>
        </p>
      ))}
      {record.rollbackBoundaryNotice ? (
        <More label="What undoing covers" className="pt-1">
          <p className="text-note text-(--text-secondary)">{record.rollbackBoundaryNotice}</p>
        </More>
      ) : null}
    </div>
  )
}

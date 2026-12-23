"use client"

import { ChevronDown } from "lucide-react"
import Link from "next/link"

import { LineEntry, SMALL_BUTTON, Track, useApplicationSay } from "@/components/dashboard/application-parts"
import { RunbookStep } from "@/components/dashboard/runbook-step"
import { runbookSay, signedWords, stepWords } from "@/components/dashboard/runbook-words"
import {
  useRunbookChecklist,
  type RunbookChecklistState,
  type RunbookEvidenceChecklistProps,
} from "@/components/dashboard/use-runbook-checklist"
import { LineState } from "@/components/line/line-state"
import { Section } from "@/components/line/section"
import { Station } from "@/components/line/station"
import { ConsoleButton, consoleButtonClass } from "@/components/ui/console-button"
import { StatusPill } from "@/components/ui/status-chip"
import {
  RunbookStepAttestationState,
  RunbookStepVerificationState,
  type RunbookChecklistDetail,
  type RunbookChecklistStep,
} from "@/gen/paprika/v1/api_pb"
import { cn } from "@/lib/utils"

export type { RunbookChecklistClient } from "@/components/dashboard/use-runbook-checklist"

/** A checklist walked step by step. Paprika's check and a person's name are kept apart. */
export function RunbookEvidenceChecklist(props: RunbookEvidenceChecklistProps) {
  const runbook = useRunbookChecklist(props)
  const { checklist, selectedStep, summaries } = runbook
  useApplicationSay(checklist ? runbookSay(checklist) : null)

  const messages = (
    <>
      {runbook.error && checklist ? (
        <p role="alert" className="pt-2 text-status-failed-text">
          {runbook.error}
        </p>
      ) : null}
      {runbook.notice ? (
        <p role="status" className="pt-2 text-note text-(--text-secondary)">
          {runbook.notice}
        </p>
      ) : null}
    </>
  )

  if (!checklist) {
    if (runbook.loading) return <LineState kind="loading" title="Reading its checklists" className="mt-6" />
    return (
      <div className="pt-6">
        {runbook.error ? (
          <LineState kind="error" title="The runbook could not be read">
            {runbook.error}
          </LineState>
        ) : (
          <LineState
            kind="empty"
            title="No checklist yet"
            action={
              runbook.createOpen ? undefined : (
                <ConsoleButton tone="primary" onClick={() => runbook.setCreateOpen(true)}>
                  New checklist
                </ConsoleButton>
              )
            }
          >
            Write down the steps for when something goes wrong here. Each one keeps its evidence, Paprika’s check, and the name of whoever looked.
          </LineState>
        )}
        {runbook.createOpen ? <NewChecklist runbook={runbook} /> : null}
      </div>
    )
  }

  return (
    <div className="pt-1">
      <div className="flex flex-wrap items-center gap-x-4 gap-y-2">
        <h2 className="min-w-0 font-cond text-board leading-7 font-semibold">
          {summaries.length > 1 ? (
            <span className="relative inline-flex max-w-full items-center">
              <select
                aria-label="Runbook checklists"
                value={checklist.checklistId}
                onChange={(e) => {
                  const chosen = summaries.find((c) => c.checklistId === e.target.value)
                  if (chosen) void runbook.loadChecklistById(chosen.checklistId, chosen.project)
                }}
                className="h-9 max-w-full cursor-pointer appearance-none truncate bg-background pr-7 font-cond text-board font-semibold focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring pointer-coarse:h-11"
              >
                {summaries.map((c) => (
                  <option key={c.checklistId} value={c.checklistId}>
                    {c.title}
                  </option>
                ))}
              </select>
              <ChevronDown aria-hidden="true" strokeWidth={1.75} className="pointer-events-none absolute right-0 size-5" />
            </span>
          ) : (
            checklist.title
          )}
        </h2>
        <p className="text-note break-all text-muted-foreground">
          {checklist.checklistId}, version {checklist.definitionVersion}, change {checklist.revision}
          {checklist.findingTitle ? `, for “${checklist.findingTitle}”` : ""}
          {checklist.owner ? `, owned by ${checklist.owner}` : ""}
        </p>
        <div className="ml-auto flex flex-wrap items-center gap-2">
          <Link href={runbook.existingResourceHref} className={cn(consoleButtonClass("quiet"), SMALL_BUTTON)}>
            See what it runs on
          </Link>
          <ConsoleButton className={SMALL_BUTTON} aria-expanded={runbook.createOpen} onClick={() => runbook.setCreateOpen((open) => !open)}>
            New checklist
          </ConsoleButton>
        </div>
      </div>
      {messages}
      {runbook.createOpen ? <NewChecklist runbook={runbook} /> : null}

      <Steps checklist={checklist} selected={selectedStep} onSelect={runbook.setSelectedStepId}>
        {selectedStep ? (
          <RunbookStep
            key={selectedStep.stepId}
            step={selectedStep}
            runbook={runbook}
            application={props.application}
            liveRevision={checklist.liveRevision || props.liveRevision || ""}
          />
        ) : null}
      </Steps>

      <div className="mt-10 flex flex-wrap items-baseline gap-x-7 gap-y-1.5 text-note text-(--text-secondary)">
        <StatusPill tone="healthy" label="Paprika checked it" />
        <span>
          <span className="mr-2 border-b border-ahead px-2 font-cond text-name font-semibold text-foreground italic">Name</span>A person signed it
        </span>
        <span className="ml-auto max-w-[72ch] text-muted-foreground">{checklist.scopeNotice}</span>
      </div>
    </div>
  )
}

/** The steps are stops with their number over them. The one you are on opens up under its own. */
function Steps({
  checklist,
  selected,
  onSelect,
  children,
}: {
  checklist: RunbookChecklistDetail
  selected: RunbookChecklistStep | null
  onSelect: (stepId: string) => void
  children: React.ReactNode
}) {
  const { steps } = checklist
  const done = (step?: RunbookChecklistStep) => step?.verificationState === RunbookStepVerificationState.VERIFIED
  return (
    <ol
      aria-label={checklist.title}
      className="list-none pt-2 lg:grid lg:grid-cols-(--steps)"
      style={{ "--steps": steps.map((step) => (step === selected ? "minmax(0,4.8fr)" : "minmax(0,1fr)")).join(" ") } as React.CSSProperties}
    >
      {steps.map((step, index) => {
        const on = step === selected
        const words = stepWords(step)
        const ahead = !done(step)
        const last = index === steps.length - 1
        return (
          <li key={step.stepId} className={cn("relative min-w-0 max-lg:pb-6 max-lg:pl-10", !last && "lg:pr-5")}>
            {index === 0 ? <LineEntry className="absolute top-[147px] -left-2 h-5 w-2 max-lg:hidden" /> : null}
            {/* Down the side on a phone, along the top on a wide screen. */}
            {last ? null : (
              <i
                aria-hidden="true"
                className={cn(
                  "absolute top-4 -bottom-4 left-[6.5px] w-[5px] lg:hidden",
                  ahead ? "border-x-[1.5px] border-line bg-background" : "bg-line",
                )}
              />
            )}
            <button
              type="button"
              aria-pressed={on}
              onClick={() => onSelect(step.stepId)}
              className="block w-full cursor-pointer text-left focus-visible:outline-2 focus-visible:-outline-offset-2 focus-visible:outline-ring"
            >
              <span
                aria-hidden="true"
                className={cn(
                  "flex items-end font-cond font-semibold tabular-nums max-lg:hidden lg:h-[136px]",
                  on ? "text-[150px] leading-[112px] tracking-[-3px]" : "text-[80px] leading-[74px] tracking-[-1.5px]",
                  !on && ahead && "text-muted-foreground",
                )}
              >
                {step.order}
              </span>
              <span aria-hidden="true" className="absolute top-0 left-0 flex items-center lg:relative lg:h-[42px]">
                {index === 0 ? <Track className="absolute top-[18.5px] -left-2 w-3 max-lg:hidden" /> : null}
                {last ? null : <Track kind={ahead ? "ahead" : "done"} className="absolute top-[18.5px] -right-5 left-2 max-lg:hidden" />}
                <Station state={words.station} className={cn(on && words.station === "live" && "lg:ml-1 lg:size-[26px]")} />
              </span>
              <span
                className={cn(
                  "block font-cond font-semibold break-words",
                  on ? "text-[26px] leading-8" : "text-count leading-7 lg:truncate",
                )}
                title={step.title}
              >
                <span className="lg:sr-only">{step.order}. </span>
                {step.title}
              </span>
              <span className="flex flex-wrap gap-x-3">
                <StatusPill tone={words.tone} label={words.label} />
                {!on && step.hasStaleEvidence ? <StatusPill tone="degraded" label="Old evidence" /> : null}
              </span>
            </button>
            {on ? (
              children
            ) : (
              <div className="pt-2 max-lg:flex max-lg:items-baseline max-lg:gap-2 lg:pt-4">
                <span className="block min-h-6 border-ahead font-cond text-count leading-6 font-semibold italic lg:max-w-[108px] lg:truncate lg:border-b">
                  {step.attestationState === RunbookStepAttestationState.ATTESTED ? step.attestedBy : ""}
                </span>
                <span className="block pt-1 text-note text-muted-foreground">{signedWords(step)}</span>
                {step.blockedReason ? <span className="block text-note text-status-failed-text">{step.blockedReason}</span> : null}
              </div>
            )}
          </li>
        )
      })}
    </ol>
  )
}

function NewChecklist({ runbook }: { runbook: RunbookChecklistState }) {
  return (
    <Section title="New checklist" className="mt-6 max-w-[720px]">
      <form
        aria-label="New checklist"
        className="flex flex-col gap-4 pt-2"
        onSubmit={(event) => {
          event.preventDefault()
          void runbook.handleCreateChecklist()
        }}
      >
        <label className="block text-note text-(--text-secondary)">
          What it is for
          <input
            type="text"
            value={runbook.newTitle}
            onChange={(e) => runbook.setNewTitle(e.target.value)}
            className="mt-1 h-9 w-full rounded-[4px] border border-input bg-card px-2.5 text-console text-foreground pointer-coarse:h-11"
          />
        </label>
        <label className="block text-note text-(--text-secondary)">
          Its steps in order, one on each line. A step that says rollback or approve waits for its owner.
          <textarea
            rows={6}
            value={runbook.newStepsText}
            onChange={(e) => runbook.setNewStepsText(e.target.value)}
            className="mt-1 w-full rounded-[4px] border border-input bg-card px-2.5 py-2 text-console leading-6 text-foreground"
          />
        </label>
        <div className="flex flex-wrap gap-2.5">
          <ConsoleButton type="submit" tone="primary" disabled={runbook.saving}>
            Make it
          </ConsoleButton>
          <ConsoleButton tone="quiet" onClick={() => runbook.setCreateOpen(false)}>
            Not now
          </ConsoleButton>
        </div>
      </form>
    </Section>
  )
}

import Link from "next/link"

import { Fold, SMALL_BUTTON, TEXT_LINK } from "@/components/dashboard/application-parts"
import { actionWords, clock, moment } from "@/components/dashboard/runbook-words"
import type { RunbookChecklistState } from "@/components/dashboard/use-runbook-checklist"
import { Facts } from "@/components/line/section"
import { ConsoleButton } from "@/components/ui/console-button"
import { CopyField } from "@/components/ui/copy-field"
import { StatusPill } from "@/components/ui/status-chip"
import {
  RunbookStepActionState,
  RunbookStepAttestationState,
  RunbookStepVerificationState,
  type RunbookChecklistStep,
  type RunbookStepEvidence,
} from "@/gen/paprika/v1/api_pb"
import { cn } from "@/lib/utils"

const FIELD = "h-9 w-full min-w-0 rounded-[4px] border border-input bg-card px-2.5 pointer-coarse:h-11"

/** The step you are on: what is known about it, the check, the signature, and what is running now. */
export function RunbookStep({
  step,
  runbook,
  application,
  liveRevision,
}: {
  step: RunbookChecklistStep
  runbook: RunbookChecklistState
  application: string
  liveRevision: string
}) {
  const [evidence, ...older] = step.evidence
  const { saving } = runbook
  const working = step.verificationState === RunbookStepVerificationState.IN_PROGRESS
  const checked = step.verificationState === RunbookStepVerificationState.VERIFIED
  return (
    <div
      role="group"
      aria-label={`Step ${step.order}, ${step.title}`}
      className="grid gap-x-12 gap-y-7 pt-5 xl:grid-cols-[minmax(0,1.3fr)_minmax(0,1fr)]"
    >
      <div className="min-w-0">
        {step.instruction && step.instruction !== step.title ? <p className="pb-3 text-name leading-6">{step.instruction}</p> : null}
        {step.verificationBlocked ? (
          <p className="pb-3 text-status-failed-text">
            {step.blockedReason || "Its owner has to say yes first"}. That cannot be skipped from here.
          </p>
        ) : null}
        {evidence ? (
          <Evidence evidence={evidence} />
        ) : (
          <p className="pb-1 text-(--text-secondary)">No evidence yet. Attach what you saw, or look at what is running.</p>
        )}
        {step.observedCondition && step.observedCondition !== evidence?.summary ? (
          <p className="pt-2 text-(--text-secondary)">{step.observedCondition}</p>
        ) : null}
        {older.length ? (
          <div className="pt-3">
            {older.map((item) => (
              <Fold key={item.evidenceId || String(item.capturedAtUnixMs)} title={item.summary || item.source} detail={`${item.source}, ${moment(item.capturedAtUnixMs)}`}>
                <Evidence evidence={item} />
              </Fold>
            ))}
          </div>
        ) : null}

        {runbook.attachOpen ? (
          <AttachEvidence runbook={runbook} step={step} application={application} liveRevision={liveRevision} />
        ) : (
          <div className="flex flex-wrap gap-2.5 pt-4">
            <ConsoleButton tone="primary" onClick={() => runbook.setAttachOpen(true)}>
              Attach evidence
            </ConsoleButton>
            {step.verificationBlocked || checked ? null : (
              <ConsoleButton
                disabled={saving}
                onClick={() => void runbook.handleUpdateVerification(RunbookStepVerificationState.VERIFIED)}
              >
                Mark as checked
              </ConsoleButton>
            )}
            {step.verificationBlocked || working ? null : (
              <ConsoleButton
                tone="quiet"
                disabled={saving}
                onClick={() => void runbook.handleUpdateVerification(RunbookStepVerificationState.IN_PROGRESS)}
              >
                Mark in progress
              </ConsoleButton>
            )}
          </div>
        )}
      </div>

      <div className="min-w-0">
        <Signature step={step} runbook={runbook} />

        <div className="flex flex-wrap items-baseline justify-between gap-x-3 pt-6">
          <h3 className="font-cond text-count leading-6 font-semibold">What is running now</h3>
          <button
            type="button"
            disabled={runbook.diagnosing}
            onClick={() => void runbook.handleDiagnosticRead()}
            className={cn(TEXT_LINK, "text-note")}
          >
            {runbook.diagnosing ? "Looking" : runbook.diagnosticResult ? "Look again" : "Look at it"}
          </button>
        </div>
        {runbook.diagnosticResult ? (
          <div role="status">
            <p className="text-note text-(--text-secondary)">
              {runbook.diagnosticResult.summary}
              {runbook.diagnosticResult.observedRevision ? (
                <>
                  , on commit <span className="font-mono">{runbook.diagnosticResult.observedRevision.slice(0, 12)}</span>
                </>
              ) : null}
            </p>
            {runbook.diagnosticResult.candidates.length === 0 ? (
              <p className="pt-1 text-note text-(--text-secondary)">Nothing stands out.</p>
            ) : (
              <ul>
                {runbook.diagnosticResult.candidates.map((candidate) => (
                  <li key={candidate.evidenceId} className="flex items-baseline gap-3 border-b border-rule py-2 last:border-b-0">
                    <span className="min-w-0 flex-1 text-note break-words">
                      {candidate.summary}
                      <span className="block text-muted-foreground">{candidate.source}</span>
                    </span>
                    <button
                      type="button"
                      disabled={saving}
                      aria-label={`Add it: ${candidate.summary}`}
                      onClick={() => void runbook.handleAttachCandidateEvidence(candidate)}
                      className={cn(TEXT_LINK, "flex-none text-note")}
                    >
                      Add it
                    </button>
                  </li>
                ))}
              </ul>
            )}
          </div>
        ) : (
          <p className="text-note text-(--text-secondary)">Reads the cluster and changes nothing. You choose what to keep.</p>
        )}

        <h3 className="pt-6 font-cond text-count leading-6 font-semibold">What was done</h3>
        <p className="text-note text-(--text-secondary)">
          {actionWords(step.actionState)}.{step.actionSummary ? ` ${step.actionSummary}` : ""}{" "}
          {step.actionState === RunbookStepActionState.LINKED_WORKFLOW && step.actionResourceUrl ? (
            <Link href={step.actionResourceUrl} className={TEXT_LINK}>
              Open it
            </Link>
          ) : null}
        </p>
        {step.owner || step.approvalResolved ? (
          <Facts
            className="pt-3 text-note"
            items={[
              ...(step.owner ? [{ label: "Owner", value: step.owner }] : []),
              ...(step.approvalResolved
                ? [{ label: "Allowed by", value: `${step.approvalResolvedBy || "its owner"}, ${moment(step.approvalResolvedAtUnixMs)}` }]
                : []),
            ]}
          />
        ) : null}
      </div>
    </div>
  )
}

function Evidence({ evidence }: { evidence: RunbookStepEvidence }) {
  return (
    <div className="min-w-0">
      {evidence.stale ? (
        <div className="pb-3">
          <StatusPill tone="degraded" label="This evidence is too old" className="text-[15px]" />
          <p className="text-(--text-secondary)">{evidence.staleReason}</p>
        </div>
      ) : null}
      {evidence.cohortMetrics.length ? (
        <ul aria-label={evidence.summary} className="grid gap-x-8 gap-y-3 pb-3 sm:grid-cols-2">
          {evidence.cohortMetrics.map((metric, index) => (
            <li key={`${index}-${metric.label}`}>
              <span className="block text-note text-(--text-secondary)">{metric.label || `Group ${index + 1}`}</span>
              <span className="block font-cond leading-10 font-semibold">
                <span className="text-[40px] tabular-nums">{metric.errorPercent.toFixed(1)}</span>
                <span className="text-name text-(--text-secondary)"> % failed</span>
              </span>
              <span className="block text-note text-(--text-secondary)">
                {Number(metric.failures).toLocaleString()} of {Number(metric.requests).toLocaleString()} requests
              </span>
            </li>
          ))}
        </ul>
      ) : (
        <p className="pb-3 text-name leading-6">{evidence.summary}</p>
      )}
      {evidence.detail ? <p className="pb-3 text-(--text-secondary)">{evidence.detail}</p> : null}
      <Facts
        items={[
          { label: "From", value: <span className="font-mono text-note break-all">{evidence.source}</span> },
          { label: "Covers", value: evidence.window || "the moment it was taken" },
          { label: "Taken", value: moment(evidence.capturedAtUnixMs) },
          { label: "On commit", value: evidence.revision ? <span className="font-mono text-note break-all">{evidence.revision}</span> : "not reported" },
          ...(evidence.attachedBy ? [{ label: "Added by", value: evidence.attachedBy }] : []),
          ...(evidence.evidenceId ? [{ label: "Proof", value: <CopyField value={evidence.evidenceId} label="proof id" /> }] : []),
        ]}
      />
      {evidence.resourceUrl ? (
        <Link href={evidence.resourceUrl} className={cn(TEXT_LINK, "mt-2 inline-block")}>
          See where it came from
        </Link>
      ) : null}
    </div>
  )
}

function AttachEvidence({
  runbook,
  step,
  application,
  liveRevision,
}: {
  runbook: RunbookChecklistState
  step: RunbookChecklistStep
  application: string
  liveRevision: string
}) {
  const { evidenceDraft: draft, setEvidenceDraft: set } = runbook
  return (
    <form
      aria-label={`Attach evidence to step ${step.order}`}
      className="mt-5 flex flex-col gap-3 border-l-[5px] border-line pl-4"
      onSubmit={(event) => {
        event.preventDefault()
        void runbook.handleAttachManualEvidence()
      }}
    >
      <label className="block text-note text-(--text-secondary)">
        What you saw
        <input type="text" value={draft.summary} onChange={(e) => set.summary(e.target.value)} className={cn(FIELD, "mt-1 text-console text-foreground")} />
      </label>
      <label className="block text-note text-(--text-secondary)">
        More about it (optional)
        <input type="text" value={draft.detail} onChange={(e) => set.detail(e.target.value)} className={cn(FIELD, "mt-1 text-console text-foreground")} />
      </label>
      <div className="grid gap-3 sm:grid-cols-2">
        <label className="block text-note text-(--text-secondary)">
          Where you saw it
          <input
            type="text"
            value={draft.source}
            onChange={(e) => set.source(e.target.value)}
            placeholder={`svc-${application}`}
            className={cn(FIELD, "mt-1 font-mono text-note text-foreground")}
          />
        </label>
        <label className="block text-note text-(--text-secondary)">
          The time it covers
          <input
            type="text"
            value={draft.window}
            onChange={(e) => set.window(e.target.value)}
            placeholder="current"
            className={cn(FIELD, "mt-1 text-console text-foreground")}
          />
        </label>
      </div>
      <p className="text-note text-muted-foreground">
        It is kept as it is, on commit <span className="font-mono">{liveRevision || "not known"}</span>.
      </p>
      <div className="flex flex-wrap gap-2.5">
        <ConsoleButton type="submit" tone="primary" disabled={runbook.saving || !draft.summary.trim()}>
          Keep it
        </ConsoleButton>
        <ConsoleButton tone="quiet" onClick={() => runbook.setAttachOpen(false)}>
          Not now
        </ConsoleButton>
      </div>
    </form>
  )
}

function Signature({ step, runbook }: { step: RunbookChecklistStep; runbook: RunbookChecklistState }) {
  const signed = step.attestationState === RunbookStepAttestationState.ATTESTED
  const turnedDown = step.attestationState === RunbookStepAttestationState.REJECTED
  return (
    <div>
      <p className="flex min-h-7 max-w-[220px] items-end border-b border-ahead font-cond text-[22px] leading-6 font-semibold italic">
        {signed ? step.attestedBy || "Signed" : ""}
      </p>
      <p className="pt-1.5 text-note text-(--text-secondary)">
        {signed
          ? `Signed ${clock(step.attestedAtUnixMs)}`.trim()
          : turnedDown
            ? "Someone turned it down. You can still sign it."
            : "Not signed. Your name says you looked, and leaves the check as it is."}
      </p>
      {step.attestationNote ? <p className="pt-1">{step.attestationNote}</p> : null}
      {signed ? null : (
        <div className="flex items-end gap-2.5 pt-2">
          <label className="min-w-0 flex-1 text-note text-(--text-secondary)">
            <span className="sr-only">A note with your name</span>
            <input
              type="text"
              value={runbook.attestNote}
              onChange={(e) => runbook.setAttestNote(e.target.value)}
              placeholder="A note, if you like"
              className={cn(FIELD, "h-[30px] text-note text-foreground")}
            />
          </label>
          <ConsoleButton className={SMALL_BUTTON} disabled={runbook.saving} onClick={() => void runbook.handleRecordAttestation()}>
            Sign
          </ConsoleButton>
        </div>
      )}
    </div>
  )
}

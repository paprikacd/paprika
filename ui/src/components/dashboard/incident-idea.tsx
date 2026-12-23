import Link from "next/link"

import type {
  Hypothesis,
  IncidentEvidenceRef,
  IncidentQualityMetrics,
} from "@/gen/paprika/intelligence/v1/intelligence_pb"
import { ConsoleButton, consoleButtonClass } from "@/components/ui/console-button"
import { StatusPill } from "@/components/ui/status-chip"

import { proofWords } from "./incident-model"
import { Id, plainFacts } from "./page-bits"

const LABEL = "pt-3 font-sans text-note font-normal text-muted-foreground"

/** One idea: what speaks for it, what speaks against it, and how to find out. */
export function IncidentIdea({
  idea,
  evidence,
  busy,
  onEvidence,
  onTest,
}: {
  idea: Hypothesis
  evidence: ReadonlyMap<string, IncidentEvidenceRef>
  busy: boolean
  onEvidence: (evidenceId: string, trigger: HTMLElement) => void
  onTest: () => void
}) {
  const next = idea.nextDiscriminatingTest
  return (
    <>
      <p className="text-[17px] leading-[25px] text-pretty">{idea.mechanismSummary}</p>
      <h3 className={LABEL}>Speaks for it</h3>
      <Claims
        ids={idea.supportingEvidenceIds}
        evidence={evidence}
        none="Nothing yet."
        onEvidence={onEvidence}
      />
      <h3 className={LABEL}>Speaks against it</h3>
      <Claims
        ids={idea.contradictingEvidenceIds}
        evidence={evidence}
        none="Nothing so far."
        onEvidence={onEvidence}
      />
      {idea.missingEvidence.length > 0 ? (
        <>
          <h3 className={LABEL}>Still missing</h3>
          <ul>
            {idea.missingEvidence.map((gap) => (
              <li key={gap.itemId} className="py-1">
                {gap.description}
                {gap.reason ? <span className="text-muted-foreground">. {gap.reason}</span> : null}
              </li>
            ))}
          </ul>
        </>
      ) : null}
      {idea.testExecutions.length > 0 ? (
        <>
          <h3 className={LABEL}>Tests under way</h3>
          <ul>
            {idea.testExecutions.map((test) => {
              const words = proofWords(test.status)
              return (
                <li key={test.executionId} className="border-b border-rule py-2 last:border-b-0">
                  <div className="flex items-baseline gap-4">
                    <Id className="mr-auto">
                      {test.actionId}@{test.actionVersion}
                    </Id>
                    <StatusPill tone={words.mark} label={words.label} />
                  </div>
                  <p className="text-note text-(--text-secondary)">
                    {test.resultSummary}{" "}
                    {test.countsAsSupport
                      ? `It counts as ${test.producedEvidenceId}.`
                      : "It does not count for the idea yet."}
                  </p>
                </li>
              )
            })}
          </ul>
        </>
      ) : null}
      {next ? (
        <div className="mt-3 border-t border-rule pt-3">
          <h3 className="font-cond text-count leading-6 font-semibold">{next.question}</h3>
          <p className="text-note text-(--text-secondary)">
            {next.expectedSignal ? `Expect: ${next.expectedSignal}. ` : ""}
            Runs{" "}
            <Id>
              {next.actionId}@{next.actionVersion}
            </Id>
          </p>
          <div className="flex flex-wrap gap-2.5 pt-3">
            <ConsoleButton disabled={busy} onClick={onTest}>
              {busy ? "Starting it" : "Run this test"}
            </ConsoleButton>
            <Link
              href="/dashboard/pipelines/intelligence/recovery/"
              className={consoleButtonClass("quiet")}
            >
              Ways out
            </Link>
          </div>
        </div>
      ) : null}
    </>
  )
}

function Claims({
  ids,
  evidence,
  none,
  onEvidence,
}: {
  ids: readonly string[]
  evidence: ReadonlyMap<string, IncidentEvidenceRef>
  none: string
  onEvidence: (evidenceId: string, trigger: HTMLElement) => void
}) {
  if (ids.length === 0) return <p className="py-1 text-(--text-secondary)">{none}</p>
  return (
    <ul>
      {ids.map((id) => {
        const item = evidence.get(id)
        return (
          <li key={id} className="border-b border-rule last:border-b-0">
            <button
              type="button"
              onClick={(event) => onEvidence(id, event.currentTarget)}
              className="group flex min-h-9 w-full cursor-pointer items-baseline gap-4 py-1.5 text-left pointer-coarse:min-h-11"
            >
              <b className="mr-auto min-w-0 font-cond text-[18px] leading-6 font-semibold group-hover:underline">
                {item?.title ?? id}
              </b>
              <span className="flex-none text-(--text-secondary) max-sm:hidden">
                {plainFacts(item?.displayValue ?? "")}
              </span>
            </button>
          </li>
        )
      })}
    </ul>
  )
}

/** How the practice case was read, held against what is known about it. */
export function IncidentQuality({ metrics }: { metrics: IncidentQualityMetrics }) {
  const rows: [string, string, boolean][] = [
    ["Claims with nothing behind them", String(metrics.unsupportedClaimsCount), metrics.unsupportedClaimsCount === 0],
    ["Contradictions it missed", String(metrics.missedContradictionsCount), metrics.missedContradictionsCount === 0],
    ["Open questions counted as proof", String(metrics.pendingPromotedAsSupportCount), metrics.pendingPromotedAsSupportCount === 0],
    ["Units mixed up", String(metrics.unitPreservationViolations), metrics.unitPreservationViolations === 0],
    ["Groups mixed up", String(metrics.populationMixViolations), metrics.populationMixViolations === 0],
    ["Versions follow each other", metrics.revisionIntegrityValid ? "Yes" : "No", metrics.revisionIntegrityValid],
  ]
  return (
    <>
      <p className="pb-2 text-(--text-secondary)">
        Paprika worked this case out by itself, and its {metrics.totalClaims} claims were held
        against the known answer.
      </p>
      <dl>
        {rows.map(([label, value, fine]) => (
          <div key={label} className="flex items-baseline gap-4 border-b border-rule py-2 last:border-b-0">
            <dt className="mr-auto">{label}</dt>
            <dd className={fine ? "font-medium tabular-nums" : "font-semibold text-status-failed-text tabular-nums"}>
              {value}
            </dd>
          </div>
        ))}
      </dl>
    </>
  )
}

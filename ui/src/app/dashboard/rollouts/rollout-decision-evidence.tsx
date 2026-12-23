"use client"

import { useId, useState } from "react"

import { Section } from "@/components/line/section"
import { ConsoleButton } from "@/components/ui/console-button"
import { StatusPill } from "@/components/ui/status-chip"
import {
  RolloutCheckOutcome,
  RolloutDecisionOutcome,
  type GetRolloutDecisionEvidenceResponse,
} from "@/gen/paprika/v1/api_pb"

import { CheckRow } from "./decision-check"
import {
  decisionAnswer,
  decisionOutcomeTone,
  formatResultSummary,
} from "./decision-format"
import { hasDecision } from "./decision-record"

/**
 * Whether the rollout may go on, and the checks that say so. It shows the
 * decision the control plane recorded or evaluated; it never makes one. There
 * is no hold or resume here, because the decision does not offer them.
 */
export function RolloutDecisionEvidenceBoard({
  evidence,
  isLoading = false,
  settled = false,
  onShowRecord,
  onAdvance,
  isAdvancing = false,
}: {
  evidence: GetRolloutDecisionEvidenceResponse | undefined
  isLoading?: boolean
  /** The rollout is over, so the question is no longer open. */
  settled?: boolean
  /** Opens the record: who decided, on what, and the older receipts. */
  onShowRecord?: () => void
  onAdvance?: () => Promise<void> | void
  isAdvancing?: boolean
}) {
  const detailId = useId()
  // The check a person opened or shut, for the receipt they did it on.
  const [picked, setPicked] = useState<{ receiptId: string; index: number } | null>(
    null,
  )
  const title = settled ? "The last decision" : "May it go on?"

  if (isLoading && !evidence) {
    return (
      <Section title={title}>
        <p role="status" className="py-2 text-label text-muted-foreground">
          Reading the checks behind the last decision…
        </p>
      </Section>
    )
  }
  if (!hasDecision(evidence) || !evidence.currentReceipt) return null

  const receipt = evidence.currentReceipt
  const checks = receipt.checks
  // When it may not go on, the check that says so is what people came to read.
  const openIndex =
    picked?.receiptId === receipt.id
      ? picked.index
      : receipt.outcome === RolloutDecisionOutcome.ALLOWED
        ? -1
        : checks.findIndex((check) => check.outcome !== RolloutCheckOutcome.PASS)
  const canAdvance = Boolean(evidence.advanceAvailable && onAdvance && !isAdvancing)
  const kept = evidence.receipts.length

  return (
    <Section
      title={title}
      aria-label="Rollout decision"
      actions={
        <StatusPill
          tone={decisionOutcomeTone(receipt.outcome)}
          label={
            checks.length > 0
              ? `${decisionAnswer(receipt.outcome)}, ${receipt.passedChecks} of ${checks.length} pass`
              : decisionAnswer(receipt.outcome)
          }
        />
      }
    >
      {checks.length === 0 ? (
        <p className="py-2 text-label text-muted-foreground">
          This decision has no checks attached to it.
        </p>
      ) : (
        <table className="w-full border-collapse">
          <caption className="sr-only">
            The checks behind this decision, what each one read and its limit.
          </caption>
          <thead className="sr-only">
            <tr>
              <th scope="col">Check</th>
              <th scope="col">Observed</th>
              <th scope="col">Limit</th>
            </tr>
          </thead>
          <tbody>
            {checks.map((check, index) => (
              <CheckRow
                key={`${check.name}-${index}`}
                check={check}
                policyId={receipt.policyId || evidence.livePolicyId}
                open={index === openIndex}
                detailId={`${detailId}-${index}`}
                onToggle={() =>
                  setPicked({
                    receiptId: receipt.id,
                    index: index === openIndex ? -1 : index,
                  })
                }
              />
            ))}
          </tbody>
        </table>
      )}

      <div className="flex flex-wrap items-center gap-x-3 gap-y-2 pt-3">
        <p className="mr-auto min-w-0 text-note text-muted-foreground">
          {formatResultSummary(receipt)}.{" "}
          {receipt.persisted ? "Kept as receipt " : "Worked out just now, as "}
          <span className="font-mono">{receipt.id || "a live reading"}</span>
        </p>
        {onShowRecord ? (
          <button
            type="button"
            onClick={onShowRecord}
            className="cursor-pointer border-0 bg-transparent p-0 text-note font-medium text-(--text-link) hover:underline focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring pointer-coarse:min-h-11"
          >
            {kept > 1 ? `Who decided, and all ${kept} receipts` : "Who decided"}
          </button>
        ) : null}
      </div>
      {settled ? null : (
        <div className="flex flex-wrap items-center gap-x-3 gap-y-2 pt-3">
          <ConsoleButton
            disabled={!canAdvance}
            onClick={() => {
              if (canAdvance && onAdvance) void onAdvance()
            }}
          >
            {isAdvancing ? "Moving on…" : "Advance rollout"}
          </ConsoleButton>
          {!evidence.advanceAvailable && evidence.advanceUnavailableReason ? (
            <span className="min-w-0 flex-1 text-note text-muted-foreground">
              {evidence.advanceUnavailableReason}
            </span>
          ) : null}
        </div>
      )}
    </Section>
  )
}

"use client"

import { Facts } from "@/components/line/section"
import { StatusPill } from "@/components/ui/status-chip"
import {
  DataState,
  type GetRolloutDecisionEvidenceResponse,
} from "@/gen/paprika/v1/api_pb"
import { cn } from "@/lib/utils"

import {
  authorityLabel,
  decisionOutcomeLabel,
  decisionOutcomeTone,
  formatUtcTimestamp,
  shortId,
} from "./decision-format"

/** Whether there is a decision to show at all. */
export function hasDecision(
  evidence: GetRolloutDecisionEvidenceResponse | undefined,
): evidence is GetRolloutDecisionEvidenceResponse {
  return Boolean(
    evidence?.currentReceipt && evidence.state !== DataState.NOT_CONFIGURED,
  )
}

/**
 * What the decision was about and who made it, then the receipts the control
 * plane still keeps. Picking an older one shows its checks in place of the
 * latest.
 */
export function DecisionRecord({
  evidence,
  selectedReceiptId = "",
  onSelectReceipt,
}: {
  evidence: GetRolloutDecisionEvidenceResponse
  selectedReceiptId?: string
  onSelectReceipt?: (receiptId: string) => void
}) {
  const receipt = evidence.currentReceipt
  if (!receipt) return null
  const receipts = evidence.receipts
  const release = receipt.releaseName || evidence.liveReleaseName
  const stage = receipt.stage || evidence.strategyType
  const policy = receipt.policyId || evidence.livePolicyId
  const decidedAt = formatUtcTimestamp(receipt.decidedAtUnixMs)

  return (
    <div className="flex flex-col gap-4">
      <Facts
        className="text-note"
        items={[
          ...(release
            ? [
                {
                  label: "Release",
                  value: (
                    <Identity
                      value={release}
                      sub={
                        receipt.releaseRevision
                          ? `rev ${shortId(receipt.releaseRevision)}`
                          : ""
                      }
                    />
                  ),
                },
              ]
            : []),
          ...(stage ? [{ label: "Stage", value: stage }] : []),
          ...(policy
            ? [
                {
                  label: "Policy",
                  value: (
                    <Identity
                      value={policy}
                      sub={
                        receipt.policyHash ? `sha256:${shortId(receipt.policyHash)}` : ""
                      }
                    />
                  ),
                },
              ]
            : []),
          {
            label: "Decision",
            value: (
              <StatusPill
                tone={decisionOutcomeTone(receipt.outcome)}
                label={decisionOutcomeLabel(receipt.outcome)}
              />
            ),
          },
          { label: "Decided by", value: authorityLabel(receipt.authority) },
          {
            label: "Actor",
            value: receipt.actor ? (
              <span className="font-mono">{receipt.actor}</span>
            ) : (
              "Not reported"
            ),
          },
          ...(decidedAt ? [{ label: "Decided at", value: decidedAt }] : []),
          {
            label: "Policy now",
            value: evidence.selectedMatchesLive
              ? "The same as this one"
              : "Has changed since, so this is history",
          },
        ]}
      />
      {receipts.length > 0 ? (
        <div>
          <h3 className="font-cond text-count leading-6 font-semibold">Receipts</h3>
          <ul aria-label="Kept decision receipts" className="mt-1">
            {receipts.map((item, index) => {
              const active = selectedReceiptId
                ? item.id === selectedReceiptId
                : index === 0
              return (
                <li key={item.id} className="border-b border-rule last:border-b-0">
                  <button
                    type="button"
                    aria-pressed={active}
                    onClick={() => onSelectReceipt?.(index === 0 ? "" : item.id)}
                    className={cn(
                      "flex w-full cursor-pointer flex-wrap items-center gap-x-3 gap-y-0.5 border-0 bg-transparent py-2 text-left text-note hover:bg-inset focus-visible:outline-2 focus-visible:-outline-offset-2 focus-visible:outline-ring pointer-coarse:min-h-11",
                      active && "bg-selected",
                    )}
                  >
                    <span className="font-mono">{item.id}</span>
                    <StatusPill
                      tone={decisionOutcomeTone(item.outcome)}
                      label={decisionOutcomeLabel(item.outcome)}
                    />
                    <span className="text-muted-foreground">
                      {[
                        authorityLabel(item.authority),
                        formatUtcTimestamp(item.decidedAtUnixMs),
                        index === 0 ? "latest" : "",
                      ]
                        .filter(Boolean)
                        .join(", ")}
                    </span>
                  </button>
                </li>
              )
            })}
          </ul>
          <p className="mt-2 text-note text-muted-foreground">{keptSay(evidence)}</p>
        </div>
      ) : null}
      <p className="text-note text-muted-foreground">
        {evidence.governanceNotice ||
          "Recorded decision for this release, stage, and policy. This is a stable, read-only record, not an authorization for a new action."}
      </p>
    </div>
  )
}

function keptSay(evidence: GetRolloutDecisionEvidenceResponse): string {
  const oldest = formatUtcTimestamp(evidence.oldestRetainedAtUnixMs)
  return [
    evidence.retentionLimit
      ? `${evidence.receipts.length} kept, of ${evidence.retentionLimit} at most.`
      : `${evidence.receipts.length} kept.`,
    evidence.evictedCount > BigInt(0)
      ? `${evidence.evictedCount} older ones are gone.`
      : "",
    oldest ? `The oldest is from ${oldest}.` : "",
  ]
    .filter(Boolean)
    .join(" ")
}

function Identity({ value, sub }: { value: string; sub: string }) {
  return (
    <>
      <span className="block font-mono break-all">{value}</span>
      {sub ? (
        <span className="block font-mono text-meta text-muted-foreground">{sub}</span>
      ) : null}
    </>
  )
}

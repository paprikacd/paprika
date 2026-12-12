"use client"

import {
  Activity,
  ArrowRight,
  Ban,
  ExternalLink,
  History,
  Lock,
  Search,
} from "lucide-react"
import { useMemo, useRef, useState } from "react"

import { Blueprint, BoardHeader } from "@/components/ui/blueprint"
import { Button } from "@/components/ui/button"
import { StatusPill } from "@/components/ui/status-chip"
import {
  DataState,
  RolloutCheckOutcome,
  RolloutDecisionAuthority,
  RolloutDecisionOutcome,
  type GetRolloutDecisionEvidenceResponse,
  type RolloutCheckEvidenceView,
  type RolloutDecisionReceiptView,
} from "@/gen/paprika/v1/api_pb"
import type { StatusTone } from "@/lib/status-tone"
import { cn } from "@/lib/utils"

interface RolloutDecisionEvidenceBoardProps {
  evidence: GetRolloutDecisionEvidenceResponse | undefined
  isLoading?: boolean
  selectedReceiptId?: string
  onSelectReceipt?: (receiptId: string) => void
  onAdvance?: () => Promise<void> | void
  isAdvancing?: boolean
}

export function RolloutDecisionEvidenceBoard({
  evidence,
  isLoading = false,
  selectedReceiptId = "",
  onSelectReceipt,
  onAdvance,
  isAdvancing = false,
}: RolloutDecisionEvidenceBoardProps) {
  const [selection, setSelection] = useState<{
    receiptId: string
    index: number
  } | null>(null)
  const [historyOpen, setHistoryOpen] = useState<boolean>(false)
  const [evidenceExpanded, setEvidenceExpanded] = useState<boolean>(false)
  const ledgerRef = useRef<HTMLDivElement>(null)
  const inspectorRef = useRef<HTMLDivElement>(null)

  const receipt = evidence?.currentReceipt
  const checks = useMemo(() => receipt?.checks ?? [], [receipt])

  const defaultCheckIndex = useMemo(() => {
    const firstNonPass = checks.findIndex(
      (c) => c.outcome !== RolloutCheckOutcome.PASS,
    )
    return firstNonPass >= 0 ? firstNonPass : 0
  }, [checks])

  const receiptKey = receipt?.id ?? ""
  const selectedCheckIndex =
    selection && selection.receiptId === receiptKey
      ? selection.index
      : defaultCheckIndex
  const selectCheck = (index: number) =>
    setSelection({ receiptId: receiptKey, index })

  if (isLoading && !evidence) {
    return (
      <Blueprint>
        <BoardHeader title="Rollout decision evidence" meta="Loading receipt" />
        <p className="px-3.5 py-4 text-note text-muted-foreground">
          Loading typed rollout gate evidence and recorded decision receipts…
        </p>
      </Blueprint>
    )
  }

  if (!evidence || evidence.state === DataState.NOT_CONFIGURED || !receipt) {
    return null
  }

  const activeIndex =
    selectedCheckIndex >= 0 && selectedCheckIndex < checks.length
      ? selectedCheckIndex
      : 0
  const selectedCheck = checks[activeIndex]
  const outcomeTone = decisionOutcomeTone(receipt.outcome)
  const outcomeLabel = decisionOutcomeLabel(receipt.outcome)
  const resultSummary = formatResultSummary(receipt)
  const receipts = evidence.receipts ?? []
  const canAdvance = Boolean(evidence.advanceAvailable && onAdvance && !isAdvancing)

  const handleInspectDecision = () => {
    setHistoryOpen((prev) => !prev)
    ledgerRef.current?.scrollIntoView({ behavior: "smooth", block: "nearest" })
  }

  const handleOpenCheckEvidence = () => {
    setEvidenceExpanded(true)
    inspectorRef.current?.scrollIntoView({ behavior: "smooth", block: "nearest" })
    inspectorRef.current?.focus()
  }

  return (
    <section aria-label="Rollout decision evidence" className="space-y-4">
      <Blueprint>
        <div className="flex flex-wrap items-center justify-between gap-3 border-b border-rule px-3.5 py-3">
          <div className="min-w-0">
            <div className="flex flex-wrap items-center gap-2">
              <h2 className="font-cond text-lg font-semibold tracking-[0.01em] text-foreground">
                Rollout decision evidence
              </h2>
              <span className="inline-flex items-center gap-1.5 rounded border border-rule bg-muted px-2 py-0.5 font-mono text-meta text-foreground">
                <Lock className="size-3 text-muted-foreground" aria-hidden="true" />
                {receipt.persisted ? "Recorded decision" : "Live evaluation"}
              </span>
            </div>
            <p className="mt-0.5 text-note text-muted-foreground">
              {receipt.id ? `Receipt ${receipt.id}` : "Live read-only assessment"}
              {receipt.decidedAtUnixMs
                ? ` · ${formatUtcTimestamp(receipt.decidedAtUnixMs)}`
                : ""}
            </p>
          </div>
          <div className="flex flex-wrap items-center gap-2">
            <Button
              type="button"
              size="sm"
              variant="default"
              className="text-primary-foreground"
              onClick={handleInspectDecision}
            >
              <Search className="size-3.5" aria-hidden="true" />
              Inspect decision
            </Button>
            <Button
              type="button"
              size="sm"
              variant="outline"
              onClick={handleOpenCheckEvidence}
            >
              <ExternalLink className="size-3.5" aria-hidden="true" />
              Open check evidence
            </Button>
          </div>
        </div>

        {/* Quiet rollout-stage summary strip */}
        <div className="grid grid-cols-1 divide-y divide-rule-soft bg-muted/40 sm:grid-cols-2 sm:divide-y-0 lg:grid-cols-5 lg:divide-x">
          <StripCell label="Release" value={receipt.releaseName || evidence.liveReleaseName || "—"} mono />
          <StripCell label="Stage" value={receipt.stage || evidence.strategyType || "—"} />
          <StripCell label="Policy" value={receipt.policyId || evidence.livePolicyId || "—"} mono />
          <div className="flex items-center gap-2 px-3.5 py-2.5">
            <span className="text-meta text-muted-foreground">Decision:</span>
            <StatusPill tone={outcomeTone} label={outcomeLabel} />
          </div>
          <StripCell label="Result" value={resultSummary} />
        </div>

        {/* Durable receipt selector drawer */}
        {historyOpen || receipts.length > 1 ? (
          <div className="border-t border-rule-soft bg-card px-3.5 py-2.5">
            <div className="flex flex-wrap items-center justify-between gap-2">
              <div className="flex items-center gap-1.5 font-mono text-kicker tracking-[0.12em] text-muted-foreground uppercase">
                <History className="size-3.5" aria-hidden="true" />
                Durable receipts ({receipts.length} retained
                {evidence.retentionLimit ? ` / cap ${evidence.retentionLimit}` : ""})
              </div>
              <span className="font-mono text-meta text-muted-foreground">
                {evidence.evictedCount > BigInt(0)
                  ? `${evidence.evictedCount.toString()} evicted · `
                  : ""}
                {evidence.oldestRetainedAtUnixMs
                  ? `oldest ${formatUtcTimestamp(evidence.oldestRetainedAtUnixMs)}`
                  : "bounded status retention"}
              </span>
            </div>
            {receipts.length > 0 ? (
              <div className="mt-2 flex flex-wrap gap-1.5" role="list" aria-label="Retained decision receipts">
                {receipts.slice(0, 8).map((item, idx) => {
                  const isActive = selectedReceiptId
                    ? item.id === selectedReceiptId
                    : idx === 0
                  return (
                    <button
                      key={item.id}
                      type="button"
                      onClick={() => onSelectReceipt?.(idx === 0 ? "" : item.id)}
                      className={cn(
                        "inline-flex items-center gap-1.5 rounded border px-2 py-1 text-left font-mono text-meta transition-colors",
                        isActive
                          ? "border-sky-600 bg-sky-50 font-semibold text-sky-950"
                          : "border-rule bg-card text-muted-foreground hover:bg-muted/60 hover:text-foreground",
                      )}
                    >
                      <span>{item.id}</span>
                      <span className="text-muted-foreground">·</span>
                      <span>{decisionOutcomeLabel(item.outcome)}</span>
                      <span className="text-muted-foreground">·</span>
                      <span>{authorityShortLabel(item.authority)}</span>
                      {idx === 0 ? (
                        <span className="rounded bg-muted px-1 text-[10px] text-foreground">
                          latest
                        </span>
                      ) : null}
                    </button>
                  )
                })}
              </div>
            ) : null}
          </div>
        ) : null}
      </Blueprint>

      {/* Main split: Context + Ledger on left, Selected Check Inspector on right */}
      <div className="grid gap-4 lg:grid-cols-12">
        <div ref={ledgerRef} className="min-w-0 space-y-4 lg:col-span-7">
          {/* ROLLOUT CONTEXT */}
          <Blueprint>
            <BoardHeader
              title="Rollout context"
              meta={
                evidence.selectedMatchesLive
                  ? "Matches live policy"
                  : "Historical snapshot"
              }
            />
            <div className="px-3.5 py-3">
              <dl className="grid grid-cols-1 gap-x-6 gap-y-2 sm:grid-cols-2">
                <ContextRow
                  label="Release"
                  value={receipt.releaseName || evidence.liveReleaseName || "—"}
                  sub={
                    receipt.releaseRevision
                      ? `rev ${shortId(receipt.releaseRevision)}`
                      : undefined
                  }
                  mono
                />
                <ContextRow
                  label="Stage"
                  value={receipt.stage || evidence.strategyType || "—"}
                />
                <ContextRow
                  label="Policy"
                  value={receipt.policyId || evidence.livePolicyId || "—"}
                  sub={
                    receipt.policyHash
                      ? `sha256:${shortId(receipt.policyHash)}`
                      : undefined
                  }
                  mono
                />
                <div className="flex items-center justify-between gap-3 border-b border-rule-soft pb-1.5">
                  <dt className="text-note text-muted-foreground">Decision</dt>
                  <dd className="flex min-w-0 items-center gap-1.5">
                    <StatusPill tone={outcomeTone} label={outcomeLabel} />
                  </dd>
                </div>
                <ContextRow
                  label="Authority"
                  value={authorityLabel(receipt.authority)}
                />
                <ContextRow
                  label="Actor"
                  value={receipt.actor || "rollout-controller"}
                  mono
                />
              </dl>
              <p className="mt-3 text-note italic text-muted-foreground">
                {evidence.governanceNotice ||
                  "Recorded decision for this release, stage, and policy. This is a stable, read-only record, not an authorization for a new action."}
              </p>
            </div>
          </Blueprint>

          {/* DECISION LEDGER */}
          <Blueprint>
            <BoardHeader
              title={`Decision ledger (${checks.length} ${checks.length === 1 ? "check" : "checks"})`}
              meta={formatCompactLedgerMeta(receipt)}
            />
            {checks.length === 0 ? (
              <p className="px-3.5 py-4 text-note text-muted-foreground">
                No check observations were attached to this decision receipt.
              </p>
            ) : (
              <>
                {/* Desktop table */}
                <div className="hidden overflow-x-auto sm:block">
                  <table className="w-full border-collapse">
                    <caption className="sr-only">
                      Typed rollout decision ledger
                    </caption>
                    <thead>
                      <tr className="border-b border-rule-strong bg-muted">
                        <th
                          scope="col"
                          className="h-7 px-3.5 text-left font-mono text-kicker font-normal tracking-[0.14em] text-muted-foreground"
                        >
                          CHECK
                        </th>
                        <th
                          scope="col"
                          className="h-7 px-3.5 text-left font-mono text-kicker font-normal tracking-[0.14em] text-muted-foreground"
                        >
                          THRESHOLD
                        </th>
                        <th
                          scope="col"
                          className="h-7 px-3.5 text-left font-mono text-kicker font-normal tracking-[0.14em] text-muted-foreground"
                        >
                          OBSERVED
                        </th>
                        <th
                          scope="col"
                          className="h-7 px-3.5 text-left font-mono text-kicker font-normal tracking-[0.14em] text-muted-foreground"
                        >
                          AUTHORITY
                        </th>
                        <th
                          scope="col"
                          className="h-7 px-3.5 text-right font-mono text-kicker font-normal tracking-[0.14em] text-muted-foreground"
                        >
                          DECISION
                        </th>
                      </tr>
                    </thead>
                    <tbody>
                      {checks.map((check, index) => {
                        const isSelected = index === activeIndex
                        return (
                          <tr
                            key={`${check.name}-${index}`}
                            onClick={() => selectCheck(index)}
                            className={cn(
                              "cursor-pointer border-b border-rule-soft transition-colors",
                              isSelected
                                ? "bg-sky-50/90"
                                : "hover:bg-muted/50",
                            )}
                          >
                            <td className="px-3.5 py-2.5">
                              <button
                                type="button"
                                onClick={(e) => {
                                  e.stopPropagation()
                                  selectCheck(index)
                                }}
                                aria-pressed={isSelected}
                                className="text-left font-cond text-label font-semibold text-foreground focus-visible:underline focus-visible:outline-none"
                              >
                                {check.name}
                              </button>
                            </td>
                            <td className="px-3.5 py-2.5 font-mono text-note whitespace-nowrap text-foreground">
                              {formatThreshold(check)}
                            </td>
                            <td className="px-3.5 py-2.5 font-mono text-note text-foreground">
                              {formatObservedLedger(check)}
                            </td>
                            <td className="px-3.5 py-2.5 whitespace-nowrap">
                              <AuthorityBadge authority={check.authority} />
                            </td>
                            <td className="px-3.5 py-2.5 text-right whitespace-nowrap">
                              <StatusPill
                                tone={checkOutcomeTone(check.outcome)}
                                label={checkOutcomeLabel(check.outcome)}
                              />
                            </td>
                          </tr>
                        )
                      })}
                    </tbody>
                  </table>
                </div>

                {/* Mobile stacked cards (390px overflow-safe) */}
                <div className="divide-y divide-rule-soft sm:hidden">
                  {checks.map((check, index) => {
                    const isSelected = index === activeIndex
                    return (
                      <button
                        key={`${check.name}-m-${index}`}
                        type="button"
                        onClick={() => selectCheck(index)}
                        aria-pressed={isSelected}
                        className={cn(
                          "block w-full px-3.5 py-3 text-left transition-colors",
                          isSelected ? "bg-sky-50/90" : "bg-card",
                        )}
                      >
                        <div className="flex items-center justify-between gap-2">
                          <span className="min-w-0 truncate font-cond text-label font-semibold text-foreground">
                            {check.name}
                          </span>
                          <StatusPill
                            tone={checkOutcomeTone(check.outcome)}
                            label={checkOutcomeLabel(check.outcome)}
                          />
                        </div>
                        <div className="mt-1.5 flex flex-wrap items-center justify-between gap-2 font-mono text-meta text-muted-foreground">
                          <span>Threshold: {formatThreshold(check)}</span>
                          <AuthorityBadge authority={check.authority} />
                        </div>
                        <p className="mt-1 break-words font-mono text-meta text-foreground">
                          Observed: {formatObservedLedger(check)}
                        </p>
                      </button>
                    )
                  })}
                </div>
              </>
            )}
          </Blueprint>

          {/* OVERALL BAR */}
          <Blueprint>
            <div className="flex flex-wrap items-center gap-3 px-3.5 py-2.5">
              <span className="font-mono text-kicker font-semibold tracking-[0.14em] text-foreground uppercase">
                Overall
              </span>
              <StatusPill tone={outcomeTone} label={outcomeLabel} />
              <span className="text-note text-muted-foreground">|</span>
              <span className="text-note text-foreground">{resultSummary}</span>
            </div>
          </Blueprint>

          {/* ADVANCE ROLLOUT BAR — NO unsupported Hold/Resume controls */}
          <div className="flex flex-wrap items-center gap-3">
            <Button
              type="button"
              size="sm"
              variant={canAdvance ? "default" : "outline"}
              disabled={!canAdvance}
              className={cn(
                canAdvance
                  ? "text-primary-foreground"
                  : "cursor-not-allowed bg-muted text-muted-foreground opacity-90",
              )}
              onClick={() => {
                if (canAdvance && onAdvance) {
                  void onAdvance()
                }
              }}
            >
              <ArrowRight className="size-3.5" aria-hidden="true" />
              {isAdvancing ? "Advancing…" : "Advance rollout"}
            </Button>
            {!evidence.advanceAvailable && evidence.advanceUnavailableReason ? (
              <span className="inline-flex items-center gap-1.5 text-note text-muted-foreground">
                <Ban className="size-3.5 shrink-0" aria-hidden="true" />
                {evidence.advanceUnavailableReason}
              </span>
            ) : null}
          </div>
        </div>

        {/* RIGHT RAIL: SELECTED CHECK INSPECTOR */}
        <div
          ref={inspectorRef}
          tabIndex={-1}
          className="min-w-0 focus:outline-none lg:col-span-5"
        >
          {selectedCheck ? (
            <SelectedCheckInspector
              check={selectedCheck}
              policyId={receipt.policyId || evidence.livePolicyId}
              expanded={evidenceExpanded}
            />
          ) : (
            <Blueprint>
              <BoardHeader title="Check details" meta="No check selected" />
              <p className="px-3.5 py-4 text-note text-muted-foreground">
                Select a check in the decision ledger to inspect typed bounds,
                freshness, sample eligibility, and authority.
              </p>
            </Blueprint>
          )}
        </div>
      </div>
    </section>
  )
}

function SelectedCheckInspector({
  check,
  policyId,
  expanded,
}: {
  check: RolloutCheckEvidenceView
  policyId: string
  expanded: boolean
}) {
  const sourceWindow = formatSourceWindow(check)
  const samplesCoverage = formatSamplesCoverage(check)
  const freshnessText = formatFreshness(check)
  const eligibilityText = check.eligible
    ? "Eligible"
    : `Ineligible${check.ineligibleReason ? ` — ${check.ineligibleReason}` : ""}`

  return (
    <Blueprint>
      <div className="flex items-start justify-between gap-3 border-b border-rule px-3.5 py-3">
        <div className="flex min-w-0 items-start gap-2.5">
          <Activity
            className="mt-0.5 size-4 shrink-0 text-foreground"
            aria-hidden="true"
          />
          <div className="min-w-0">
            <h3 className="truncate font-cond text-base font-semibold text-foreground">
              {check.name}
            </h3>
            <p className="text-meta text-muted-foreground">
              Decision check details
            </p>
          </div>
        </div>
        <AuthorityBadge authority={check.authority} />
      </div>

      <dl className="divide-y divide-rule-soft px-3.5 py-1">
        <InspectorRow label="Unit" value={check.unit || "—"} mono />
        <InspectorRow label="Threshold" value={formatThreshold(check)} mono />
        <InspectorRow label="Observed" value={formatObservedCompact(check)} mono />
        {check.baselineValue !== undefined ? (
          <InspectorRow
            label="Baseline"
            value={formatNumericUnit(check.baselineValue, check.unit)}
            mono
          />
        ) : null}
        <InspectorRow label="Source / window" value={sourceWindow} mono />
        <InspectorRow label="Samples / coverage" value={samplesCoverage} mono />
        <InspectorRow label="Freshness" value={freshnessText} mono />
        <InspectorRow label="Eligibility" value={eligibilityText} />
        <InspectorRow
          label="Decision authority"
          value={
            policyId
              ? `${authorityLabel(check.authority)} · ${policyId}`
              : authorityLabel(check.authority)
          }
          mono
        />
        <div className="flex items-center justify-between gap-3 py-2">
          <dt className="text-note text-muted-foreground">Decision</dt>
          <dd className="min-w-0">
            <StatusPill
              tone={checkOutcomeTone(check.outcome)}
              label={checkOutcomeLabel(check.outcome)}
            />
          </dd>
        </div>
        {expanded && check.observedAtUnixMs ? (
          <InspectorRow
            label="Observed at (UTC)"
            value={formatUtcTimestamp(check.observedAtUnixMs)}
            mono
          />
        ) : null}
      </dl>

      {/* CHECK SCHEMATIC */}
      <div className="border-t border-rule px-3.5 py-3">
        <h4 className="font-mono text-kicker font-semibold tracking-[0.14em] text-foreground uppercase">
          Check schematic
        </h4>
        <div className="mt-2 rounded border border-rule-soft bg-muted/40 p-2.5">
          <CheckSchematic check={check} />
        </div>
      </div>

      {/* EVIDENCE SUMMARY */}
      <div className="border-t border-rule px-3.5 py-3">
        <h4 className="font-mono text-kicker font-semibold tracking-[0.14em] text-foreground uppercase">
          Evidence summary
        </h4>
        <p className="mt-1.5 text-note leading-relaxed text-foreground">
          {check.summary ||
            check.ineligibleReason ||
            buildFallbackSummary(check)}
        </p>
      </div>
    </Blueprint>
  )
}

function CheckSchematic({ check }: { check: RolloutCheckEvidenceView }) {
  const hasThreshold = check.thresholdValue !== undefined
  const hasObserved = check.observedValue !== undefined

  if (!hasThreshold || !hasObserved) {
    return (
      <div className="py-3 text-center font-mono text-meta text-muted-foreground">
        Schematic unavailable — {checkOutcomeLabel(check.outcome).toLowerCase()}{" "}
        evidence has no comparable numeric bound.
      </div>
    )
  }

  const threshold = check.thresholdValue!
  const observed = check.observedValue!
  const scaleMax = Math.max(threshold * 1.4, observed * 1.15, 1)
  const thresholdX = clamp(24 + (threshold / scaleMax) * 272, 48, 256)
  const observedX = clamp(24 + (observed / scaleMax) * 272, 24, 296)

  const dotFill =
    check.outcome === RolloutCheckOutcome.PASS
      ? "#15803d"
      : check.outcome === RolloutCheckOutcome.FAIL
        ? "#dc2626"
        : "#b45309"

  return (
    <svg
      viewBox="0 0 320 68"
      className="h-[68px] w-full"
      role="img"
      aria-label={`Threshold ${formatThreshold(check)}, observed ${formatObservedCompact(check)}`}
    >
      <text
        x="8"
        y="14"
        fill="#64748b"
        fontSize="10"
        fontFamily="ui-monospace, monospace"
      >
        Schematic
      </text>
      <line
        x1="20"
        y1="36"
        x2="300"
        y2="36"
        stroke="#94a3b8"
        strokeWidth="1.5"
      />
      <line
        x1={thresholdX}
        y1="26"
        x2={thresholdX}
        y2="46"
        stroke="#0f172a"
        strokeWidth="2"
      />
      <circle cx={observedX} cy="36" r="5.5" fill={dotFill} />
      <text
        x={thresholdX}
        y="61"
        textAnchor="middle"
        fill="#334155"
        fontSize="10"
        fontFamily="ui-monospace, monospace"
      >
        {formatThreshold(check)}
      </text>
      {Math.abs(observedX - thresholdX) > 42 ? (
        <text
          x={observedX}
          y="61"
          textAnchor="middle"
          fill={dotFill}
          fontSize="10"
          fontWeight="600"
          fontFamily="ui-monospace, monospace"
        >
          {formatObservedCompact(check)}
        </text>
      ) : (
        <text
          x={observedX}
          y="22"
          textAnchor="middle"
          fill={dotFill}
          fontSize="10"
          fontWeight="600"
          fontFamily="ui-monospace, monospace"
        >
          {formatObservedCompact(check)}
        </text>
      )}
    </svg>
  )
}

function StripCell({
  label,
  value,
  mono = false,
}: {
  label: string
  value: string
  mono?: boolean
}) {
  return (
    <div className="flex min-w-0 items-center gap-1.5 px-3.5 py-2.5">
      <span className="shrink-0 text-meta text-muted-foreground">{label}:</span>
      <span
        className={cn(
          "min-w-0 truncate text-note font-medium text-foreground",
          mono && "font-mono",
        )}
      >
        {value}
      </span>
    </div>
  )
}

function ContextRow({
  label,
  value,
  sub,
  mono = false,
}: {
  label: string
  value: string
  sub?: string
  mono?: boolean
}) {
  return (
    <div className="flex items-baseline justify-between gap-3 border-b border-rule-soft pb-1.5">
      <dt className="shrink-0 text-note text-muted-foreground">{label}</dt>
      <dd className="min-w-0 text-right">
        <span
          className={cn(
            "block truncate text-note font-medium text-foreground",
            mono && "font-mono",
          )}
        >
          {value}
        </span>
        {sub ? (
          <span className="block truncate font-mono text-meta text-muted-foreground">
            {sub}
          </span>
        ) : null}
      </dd>
    </div>
  )
}

function InspectorRow({
  label,
  value,
  mono = false,
}: {
  label: string
  value: string
  mono?: boolean
}) {
  return (
    <div className="flex items-baseline justify-between gap-3 py-2">
      <dt className="shrink-0 text-note text-muted-foreground">{label}</dt>
      <dd
        className={cn(
          "min-w-0 break-words text-right text-note text-foreground",
          mono && "font-mono",
        )}
      >
        {value}
      </dd>
    </div>
  )
}

function AuthorityBadge({ authority }: { authority: RolloutDecisionAuthority }) {
  const label = authorityShortLabel(authority)
  const cls =
    authority === RolloutDecisionAuthority.HUMAN_APPROVAL
      ? "border-sky-300 bg-sky-50 text-sky-800"
      : authority === RolloutDecisionAuthority.DRY_RUN
        ? "border-amber-300 bg-amber-50 text-amber-800"
        : "border-rule bg-muted text-muted-foreground"
  return (
    <span
      className={cn(
        "inline-flex shrink-0 items-center rounded border px-1.5 py-0.5 font-mono text-[11px] leading-none",
        cls,
      )}
    >
      {label}
    </span>
  )
}

export function decisionOutcomeLabel(v: RolloutDecisionOutcome): string {
  switch (v) {
    case RolloutDecisionOutcome.ALLOWED:
      return "Allowed"
    case RolloutDecisionOutcome.BLOCKED:
      return "Blocked"
    case RolloutDecisionOutcome.ABORTED:
      return "Aborted"
    case RolloutDecisionOutcome.INCONCLUSIVE:
      return "Inconclusive"
    default:
      return "Unknown"
  }
}

export function decisionOutcomeTone(v: RolloutDecisionOutcome): StatusTone {
  switch (v) {
    case RolloutDecisionOutcome.ALLOWED:
      return "healthy"
    case RolloutDecisionOutcome.BLOCKED:
    case RolloutDecisionOutcome.ABORTED:
      return "failed"
    case RolloutDecisionOutcome.INCONCLUSIVE:
      return "degraded"
    default:
      return "unknown"
  }
}

export function checkOutcomeLabel(v: RolloutCheckOutcome): string {
  switch (v) {
    case RolloutCheckOutcome.PASS:
      return "Pass"
    case RolloutCheckOutcome.FAIL:
      return "Fail"
    case RolloutCheckOutcome.MISSING:
      return "Missing"
    case RolloutCheckOutcome.STALE:
      return "Stale"
    case RolloutCheckOutcome.PARTIAL:
      return "Partial"
    case RolloutCheckOutcome.ERROR:
      return "Error"
    case RolloutCheckOutcome.INCONCLUSIVE:
      return "Inconclusive"
    default:
      return "Unknown"
  }
}

export function checkOutcomeTone(v: RolloutCheckOutcome): StatusTone {
  switch (v) {
    case RolloutCheckOutcome.PASS:
      return "healthy"
    case RolloutCheckOutcome.FAIL:
    case RolloutCheckOutcome.ERROR:
      return "failed"
    case RolloutCheckOutcome.MISSING:
    case RolloutCheckOutcome.STALE:
    case RolloutCheckOutcome.PARTIAL:
    case RolloutCheckOutcome.INCONCLUSIVE:
      return "degraded"
    default:
      return "unknown"
  }
}

function authorityLabel(v: RolloutDecisionAuthority): string {
  switch (v) {
    case RolloutDecisionAuthority.AUTOMATED_CHECK:
      return "Automated check"
    case RolloutDecisionAuthority.HUMAN_APPROVAL:
      return "Human approval"
    case RolloutDecisionAuthority.DRY_RUN:
      return "Dry-run"
    default:
      return "Unknown"
  }
}

function authorityShortLabel(v: RolloutDecisionAuthority): string {
  switch (v) {
    case RolloutDecisionAuthority.AUTOMATED_CHECK:
      return "Auto"
    case RolloutDecisionAuthority.HUMAN_APPROVAL:
      return "Human"
    case RolloutDecisionAuthority.DRY_RUN:
      return "Dry-run"
    default:
      return "Unknown"
  }
}

function formatResultSummary(rec: RolloutDecisionReceiptView): string {
  const parts = [`${rec.passedChecks} passed`, `${rec.failedChecks} failed`]
  if (rec.ineligibleChecks > 0) {
    parts.push(`${rec.ineligibleChecks} ineligible`)
  }
  if (rec.dryRunChecks > 0) {
    parts.push(`${rec.dryRunChecks} dry-run`)
  }
  return parts.join(", ")
}

function formatCompactLedgerMeta(rec: RolloutDecisionReceiptView): string {
  const parts = [`${rec.passedChecks} pass`, `${rec.failedChecks} fail`]
  if (rec.ineligibleChecks > 0) {
    parts.push(`${rec.ineligibleChecks} inel.`)
  }
  return parts.join(" · ")
}

function formatOperator(op: string): string {
  switch (op) {
    case "<=":
      return "≤"
    case ">=":
      return "≥"
    default:
      return op || "≤"
  }
}

function formatNumericUnit(val: number, unit: string): string {
  const num = Number.isInteger(val) ? String(val) : String(Number(val.toFixed(3)))
  if (!unit) return num
  if (unit === "%") return `${num}%`
  return `${num} ${unit}`
}

function formatThreshold(check: RolloutCheckEvidenceView): string {
  if (check.thresholdValue !== undefined) {
    if (check.unit === "replicas") {
      const n = formatNumericUnit(check.thresholdValue, "")
      return `${n} / ${n}`
    }
    return `${formatOperator(check.thresholdOperator)} ${formatNumericUnit(check.thresholdValue, check.unit)}`
  }
  if (check.thresholdDisplay) {
    return check.thresholdDisplay
  }
  return "—"
}

function formatObservedCompact(check: RolloutCheckEvidenceView): string {
  if (check.observedValue === undefined) {
    return "Not observed"
  }
  if (check.unit === "replicas" && check.thresholdValue !== undefined) {
    return `${formatNumericUnit(check.observedValue, "")} / ${formatNumericUnit(check.thresholdValue, "")}`
  }
  return formatNumericUnit(check.observedValue, check.unit)
}

function formatObservedLedger(check: RolloutCheckEvidenceView): string {
  if (check.observedValue === undefined) {
    return "Not observed"
  }
  if (check.unit === "replicas" && check.thresholdValue !== undefined) {
    return `${formatNumericUnit(check.observedValue, "")} / ${formatNumericUnit(check.thresholdValue, "")}`
  }
  if (check.samples > BigInt(0) && check.failures > BigInt(0) && check.unit === "%") {
    return `${Number(check.failures).toLocaleString()} failures / ${Number(check.samples).toLocaleString()} requests = ${formatNumericUnit(check.observedValue, check.unit)}`
  }
  return formatNumericUnit(check.observedValue, check.unit)
}

function formatSourceWindow(check: RolloutCheckEvidenceView): string {
  const parts: string[] = []
  if (check.source) parts.push(check.source)
  if (check.windowSeconds > 0) {
    parts.push(
      check.windowSeconds >= 60 && check.windowSeconds % 60 === 0
        ? `${check.windowSeconds / 60}m rolling window`
        : `${check.windowSeconds}s window`,
    )
  } else if (check.source) {
    parts.push("point observation")
  }
  return parts.join(" · ") || "—"
}

function formatSamplesCoverage(check: RolloutCheckEvidenceView): string {
  const parts: string[] = []
  if (check.samples > BigInt(0)) {
    const sampleText = `${Number(check.samples).toLocaleString()} samples`
    parts.push(
      check.minSamples > BigInt(0)
        ? `${sampleText} (min ${Number(check.minSamples).toLocaleString()})`
        : sampleText,
    )
  }
  if (check.coveragePercent !== undefined) {
    const covText = `${formatNumericUnit(check.coveragePercent, "%")} coverage`
    parts.push(
      check.minCoveragePercent !== undefined
        ? `${covText} (min ${formatNumericUnit(check.minCoveragePercent, "%")})`
        : covText,
    )
  }
  return parts.join(" · ") || "Not reported"
}

function formatFreshness(check: RolloutCheckEvidenceView): string {
  if (check.freshnessSeconds === undefined) {
    return "Not reported"
  }
  const age = `${check.freshnessSeconds.toString()}s old`
  if (check.maxStalenessSeconds > 0) {
    return `${age} (max ${check.maxStalenessSeconds}s)`
  }
  return age
}

function formatUtcTimestamp(unixMs: bigint): string {
  const n = Number(unixMs)
  if (!Number.isFinite(n) || n <= 0) return ""
  return new Date(n).toISOString().replace(".000Z", "Z")
}

function shortId(v: string): string {
  return v.length > 10 ? v.slice(0, 10) : v
}

function clamp(value: number, min: number, max: number): number {
  return Math.min(Math.max(value, min), max)
}

function buildFallbackSummary(check: RolloutCheckEvidenceView): string {
  if (check.outcome === RolloutCheckOutcome.PASS) {
    return `Observed ${check.name.toLowerCase()} (${formatObservedCompact(check)}) met threshold (${formatThreshold(check)}).`
  }
  if (check.outcome === RolloutCheckOutcome.FAIL) {
    return `Observed ${check.name.toLowerCase()} (${formatObservedCompact(check)}) violated threshold (${formatThreshold(check)}).`
  }
  return `${check.name} reported ${checkOutcomeLabel(check.outcome)} and cannot silently become Pass.`
}

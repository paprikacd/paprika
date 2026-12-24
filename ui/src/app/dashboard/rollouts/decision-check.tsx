"use client"

import { ChevronDown } from "lucide-react"

import { Facts } from "@/components/line/section"
import { StatusGlyph } from "@/components/ui/status-chip"
import {
  RolloutCheckOutcome,
  type RolloutCheckEvidenceView,
} from "@/gen/paprika/v1/api_pb"
import { STATUS_TONES } from "@/lib/status-tone"
import { cn } from "@/lib/utils"

import {
  authorityLabel,
  buildFallbackSummary,
  checkOutcomeLabel,
  checkOutcomeTone,
  formatFreshness,
  formatNumericUnit,
  formatObservedCompact,
  formatObservedLedger,
  formatSamplesCoverage,
  formatSourceWindow,
  formatThreshold,
  formatUtcTimestamp,
} from "./decision-format"

/** One check in the decision. Pressing it opens what it is based on. */
export function CheckRow({
  check,
  policyId,
  open,
  detailId,
  onToggle,
}: {
  check: RolloutCheckEvidenceView
  policyId: string
  open: boolean
  detailId: string
  onToggle: () => void
}) {
  const tone = checkOutcomeTone(check.outcome)
  const passed = check.outcome === RolloutCheckOutcome.PASS
  return (
    <>
      <tr className={cn("hover:bg-inset", !open && "border-b border-rule")}>
        <th scope="row" className="py-1.5 pr-3 text-left font-normal">
          <button
            type="button"
            aria-expanded={open}
            aria-controls={open ? detailId : undefined}
            onClick={onToggle}
            className="flex min-h-7 w-full cursor-pointer items-center gap-2.5 border-0 bg-transparent p-0 text-left focus-visible:outline-2 focus-visible:outline-ring pointer-coarse:min-h-11"
          >
            <StatusGlyph tone={tone} label={checkOutcomeLabel(check.outcome)} />
            <span className="min-w-0">
              <span className="font-cond text-count leading-6 font-semibold">
                {check.name}
              </span>
              {passed && !check.dryRun ? null : (
                <span className={cn("ml-2 text-note", STATUS_TONES[tone].text)}>
                  {[
                    passed ? "" : checkOutcomeLabel(check.outcome),
                    check.dryRun ? "dry run" : "",
                  ]
                    .filter(Boolean)
                    .join(", ")}
                </span>
              )}
            </span>
            <ChevronDown
              aria-hidden="true"
              strokeWidth={1.75}
              className={cn(
                "ml-auto size-4 flex-none text-muted-foreground",
                open && "rotate-180",
              )}
            />
          </button>
        </th>
        <td className="py-1.5 pr-3 text-right font-cond text-count leading-6 font-semibold whitespace-nowrap tabular-nums">
          {check.observedValue === undefined ? "No data" : formatObservedCompact(check)}
        </td>
        <td className="py-1.5 text-right text-note whitespace-nowrap text-muted-foreground">
          {formatThreshold(check)}
        </td>
      </tr>
      {open ? (
        <tr className="border-b border-rule">
          <td id={detailId} colSpan={3} className="pt-0.5 pb-4 pl-[26px] text-note">
            <CheckDetail check={check} policyId={policyId} />
          </td>
        </tr>
      ) : null}
    </>
  )
}

function CheckDetail({
  check,
  policyId,
}: {
  check: RolloutCheckEvidenceView
  policyId: string
}) {
  const observedAt = check.observedAtUnixMs
    ? formatUtcTimestamp(check.observedAtUnixMs)
    : ""
  return (
    <div className="flex flex-col gap-3">
      <p className="text-(--text-secondary)">
        {check.summary || check.ineligibleReason || buildFallbackSummary(check)}
      </p>
      <Facts
        items={[
          { label: "Observed", value: formatObservedLedger(check) },
          { label: "Limit", value: formatThreshold(check) },
          ...(check.unit ? [{ label: "Unit", value: check.unit }] : []),
          ...(check.baselineValue !== undefined
            ? [
                {
                  label: "Baseline",
                  value: formatNumericUnit(check.baselineValue, check.unit),
                },
              ]
            : []),
          { label: "Read from", value: formatSourceWindow(check) },
          { label: "Samples", value: formatSamplesCoverage(check) },
          { label: "Age", value: formatFreshness(check) },
          ...(observedAt ? [{ label: "Read at", value: observedAt }] : []),
          {
            label: "Counts",
            value: check.eligible
              ? "Yes"
              : `No${check.ineligibleReason ? `, ${check.ineligibleReason}` : ""}`,
          },
          {
            label: "Decided by",
            value: policyId ? (
              <>
                {authorityLabel(check.authority)},{" "}
                <span className="font-mono">{policyId}</span>
              </>
            ) : (
              authorityLabel(check.authority)
            ),
          },
        ]}
      />
      <CheckSchematic check={check} />
    </div>
  )
}

/** Where the reading sits against its limit. */
function CheckSchematic({ check }: { check: RolloutCheckEvidenceView }) {
  const hasThreshold = check.thresholdValue !== undefined
  const hasObserved = check.observedValue !== undefined

  if (!hasThreshold || !hasObserved) {
    return (
      <p className="text-muted-foreground">
        There is no number to compare with the limit.
      </p>
    )
  }

  const threshold = check.thresholdValue!
  const observed = check.observedValue!
  const scaleMax = Math.max(threshold * 1.4, observed * 1.15, 1)
  const thresholdX = clamp(24 + (threshold / scaleMax) * 272, 48, 256)
  const observedX = clamp(24 + (observed / scaleMax) * 272, 24, 296)

  const dotFill =
    check.outcome === RolloutCheckOutcome.PASS
      ? "var(--status-healthy-text)"
      : check.outcome === RolloutCheckOutcome.FAIL
        ? "var(--status-failed-text)"
        : "var(--status-degraded-text)"

  return (
    <svg
      viewBox="0 8 320 58"
      className="block h-[62px] w-full max-w-[340px]"
      role="img"
      aria-label={`Limit ${formatThreshold(check)}, observed ${formatObservedCompact(check)}`}
    >
      <line
        x1="20"
        y1="36"
        x2="300"
        y2="36"
        stroke="var(--ahead)"
        strokeWidth="2"
      />
      <line
        x1={thresholdX}
        y1="26"
        x2={thresholdX}
        y2="46"
        stroke="var(--route-line)"
        strokeWidth="3"
      />
      <circle cx={observedX} cy="36" r="5.5" fill={dotFill} />
      <text
        x={thresholdX}
        y="62"
        textAnchor="middle"
        fill="var(--foreground)"
        fontSize="12"
        fontFamily="var(--font-mono)"
      >
        {formatThreshold(check)}
      </text>
      {Math.abs(observedX - thresholdX) > 42 ? (
        <text
          x={observedX}
          y="62"
          textAnchor="middle"
          fill={dotFill}
          fontSize="12"
          fontWeight="600"
          fontFamily="var(--font-mono)"
        >
          {formatObservedCompact(check)}
        </text>
      ) : (
        <text
          x={observedX}
          y="22"
          textAnchor="middle"
          fill={dotFill}
          fontSize="12"
          fontWeight="600"
          fontFamily="var(--font-mono)"
        >
          {formatObservedCompact(check)}
        </text>
      )}
    </svg>
  )
}

function clamp(value: number, min: number, max: number): number {
  return Math.min(Math.max(value, min), max)
}

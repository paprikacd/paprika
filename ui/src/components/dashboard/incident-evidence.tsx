import type { Ref } from "react"

import type { IncidentEvidenceRef } from "@/gen/paprika/intelligence/v1/intelligence_pb"
import { Facts } from "@/components/line/section"
import { ConsoleButton } from "@/components/ui/console-button"
import { StatusPill } from "@/components/ui/status-chip"

import { proofWords, utcTime } from "./incident-model"
import { Code, Id, plainWords } from "./page-bits"

/** One piece of evidence, exactly as it was read, in the units it was read in. */
export function IncidentEvidence({
  evidence,
  headingRef,
  onClose,
}: {
  evidence: IncidentEvidenceRef
  headingRef: Ref<HTMLHeadingElement>
  onClose: () => void
}) {
  const words = proofWords(evidence.state)
  return (
    <section
      aria-label={`Evidence ${evidence.evidenceId}`}
      className="grid min-w-0 content-start gap-3 border-t-2 border-line pt-3"
    >
      <div className="flex min-h-9 flex-wrap items-center gap-x-3 gap-y-1.5">
        <h2
          ref={headingRef}
          tabIndex={-1}
          className="mr-auto min-w-0 font-cond text-board leading-7 font-semibold outline-none"
        >
          {evidence.title}
        </h2>
        <ConsoleButton onClick={onClose}>Close</ConsoleButton>
      </div>
      <div className="flex flex-wrap gap-x-4 gap-y-1">
        <StatusPill tone={words.mark} label={words.label} />
        <span className="text-note text-muted-foreground">
          <Id>{evidence.evidenceId}</Id>, {plainWords(evidence.kind).toLowerCase()}
        </span>
      </div>
      <p className="text-name leading-[23px]">{evidence.summary}</p>
      {evidence.trace ? <Trace trace={evidence.trace} /> : null}
      {evidence.configDiff ? <ConfigDiff diff={evidence.configDiff} /> : null}
      {evidence.cohortComparison ? <Cohorts comparison={evidence.cohortComparison} /> : null}
      {evidence.queryReceipt ? <Receipt receipt={evidence.queryReceipt} /> : null}
      <Facts
        className="border-t border-rule pt-3 text-note"
        items={[
          { label: "Seen at", value: utcTime(evidence.observedAtUnixMs) ? `${utcTime(evidence.observedAtUnixMs)} UTC` : "" },
          { label: "Covers", value: evidence.population },
          { label: "Version", value: evidence.revision },
          {
            label: "Read from",
            value: evidence.sourceQueryIdentity ? <Id>{evidence.sourceQueryIdentity}</Id> : "",
          },
          { label: "Kept in", value: evidence.casebookId ? <Id>{evidence.casebookId}</Id> : "" },
        ].filter((item) => item.value)}
      />
    </section>
  )
}

function Trace({ trace }: { trace: NonNullable<IncidentEvidenceRef["trace"]> }) {
  return (
    <div>
      <p className="font-cond text-stat leading-8 font-semibold">
        {trace.highlightValue} {trace.highlightUnit}
        <span className="font-sans text-console font-normal text-(--text-secondary)">
          {" "}
          {trace.highlightLabel.toLowerCase()}, of {trace.totalDuration} {trace.totalUnit}
        </span>
      </p>
      <div aria-hidden="true" className="my-2 flex h-2 gap-px">
        {trace.segments.map((part) => (
          <i
            key={part.segmentId}
            style={{ width: `${Math.max(1, part.sharePct)}%` }}
            className={part.category === "wait" ? "bg-line" : "bg-ahead"}
          />
        ))}
      </div>
      <table className="w-full text-note">
        <thead className="sr-only">
          <tr>
            <th scope="col">Part</th>
            <th scope="col">Took</th>
            <th scope="col">Share</th>
          </tr>
        </thead>
        <tbody>
          {trace.segments.map((part) => (
            <tr key={part.segmentId} className="border-b border-rule last:border-b-0">
              <th scope="row" className="py-1.5 pr-3 text-left font-normal">
                {part.label}
              </th>
              <td className="py-1.5 pr-3 text-right font-medium whitespace-nowrap tabular-nums">
                {part.durationMs} {part.unit}
              </td>
              <td className="py-1.5 text-right text-muted-foreground tabular-nums">
                {part.sharePct.toFixed(1)}%
              </td>
            </tr>
          ))}
        </tbody>
      </table>
      <p className="pt-1.5 text-note text-muted-foreground">
        {trace.operation}, trace <Id>{trace.traceId}</Id>
        {trace.truncated ? ". Part of it was cut off." : ""} {trace.unavailableNote}
      </p>
    </div>
  )
}

function ConfigDiff({ diff }: { diff: NonNullable<IncidentEvidenceRef["configDiff"]> }) {
  return (
    <div>
      <p className="pb-1.5 text-note text-(--text-secondary)">
        <Id>{diff.targetResource}</Id>, {diff.baseRevision} to {diff.revision}
      </p>
      <div className="bg-inset py-2 font-mono text-meta leading-5">
        {diff.entries.map((entry) => (
          <div key={entry.key} title={entry.source || undefined}>
            <div className="px-3.5 break-words text-diff-del-text line-through">
              - {entry.key}: {entry.beforeValue}
            </div>
            <div className="bg-diff-add-bg px-3.5 break-words text-diff-add-text">
              + {entry.key}: {entry.afterValue}
            </div>
          </div>
        ))}
      </div>
      {diff.entries.some((entry) => entry.source) ? (
        <p className="pt-1.5 text-note text-muted-foreground">
          From {[...new Set(diff.entries.map((entry) => entry.source).filter(Boolean))].join(", ")}
        </p>
      ) : null}
    </div>
  )
}

function Cohorts({
  comparison,
}: {
  comparison: NonNullable<IncidentEvidenceRef["cohortComparison"]>
}) {
  const cell = "py-2 text-right whitespace-nowrap tabular-nums"
  return (
    <div className="relative overflow-x-auto">
      <table className="w-full text-note">
        <thead className="text-muted-foreground">
          <tr className="border-b border-rule-strong">
            <th scope="col" className="py-1.5 text-left font-medium">
              Who
            </th>
            <th scope="col" className="py-1.5 pl-3 text-right font-medium">
              Traffic
            </th>
            <th scope="col" className="py-1.5 pl-3 text-right font-medium">
              Slowest 5%
            </th>
            <th scope="col" className="py-1.5 pl-3 text-right font-medium">
              Errors
            </th>
          </tr>
        </thead>
        <tbody>
          {comparison.cohorts.map((row) => (
            <tr key={`${row.population}-${row.revision}`} className="border-b border-rule last:border-b-0">
              <th scope="row" className="py-2 text-left font-medium">
                {plainWords(row.population)}
                <span className="block font-normal text-muted-foreground">{row.revision}</span>
              </th>
              <td className={cell}>{row.trafficPct}%</td>
              <td className={`${cell} font-medium`}>
                {row.latencyP95} {row.latencyUnit}
              </td>
              <td className={cell}>
                {row.errorRate5xx}
                {row.errorRateUnit}
              </td>
            </tr>
          ))}
        </tbody>
      </table>
      <p className="pt-1.5 text-note text-muted-foreground">
        <Id>{comparison.metricName}</Id>
        {comparison.comparisonNote ? <span className="block">{comparison.comparisonNote}</span> : null}
      </p>
    </div>
  )
}

function Receipt({ receipt }: { receipt: NonNullable<IncidentEvidenceRef["queryReceipt"]> }) {
  return (
    <div className="grid gap-2">
      <Code>{receipt.query}</Code>
      <p className="text-note text-muted-foreground">
        {receipt.provider}, receipt <Id>{receipt.receiptId}</Id>, took {String(receipt.durationMs)} ms.{" "}
        {receipt.coverageSummary ? `Covers ${receipt.coverageSummary}.` : ""}
      </p>
    </div>
  )
}

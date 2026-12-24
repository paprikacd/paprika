"use client"

import Link from "next/link"
import { useEffect, useMemo, useRef, useState } from "react"

import { Section } from "@/components/line/section"
import { PickTabs } from "@/components/line/roster"
import { ConsoleButton } from "@/components/ui/console-button"
import { StatusPill } from "@/components/ui/status-chip"
import type { IncidentCapsule, IncidentCapsuleSummary } from "@/gen/paprika/stream/v1/stream_pb"
import { copyToClipboard } from "@/lib/clipboard"
import { Nothing, plural, textLinkClass } from "./parts"
import { formatBytes, formatClockMs, safeDrilldownHref, severityLabel, severityTone, signalShortLabel } from "./stream-model"

type Part = "all" | "before" | "after"
const SHOWN = 80

/** One recording: what probably caused it, and every signal around it. */
export function RecordingReader({ recording, summary, onClose }: { recording: IncidentCapsule; summary: IncidentCapsuleSummary; onClose: () => void }) {
  const [part, setPart] = useState<Part>("all")
  const [copied, setCopied] = useState(false)
  const heading = useRef<HTMLHeadingElement>(null)

  // It opens under the list, so take the reader to it.
  useEffect(() => heading.current?.focus(), [])

  const records = useMemo(() => recording.records.filter(({ timestampMs }) =>
    part === "all" || (part === "before") === (timestampMs <= summary.triggeredAtMs)), [part, recording.records, summary.triggeredAtMs])
  const links = recording.drilldowns.flatMap(({ label, href: raw }) => {
    const href = safeDrilldownHref(raw)
    return href ? [{ label, href }] : []
  })

  function copy() {
    void copyToClipboard(summary.brief).then(() => {
      setCopied(true)
      window.setTimeout(() => setCopied(false), 1500)
    }).catch(() => {})
  }

  return (
    <section aria-label="Recording" className="flex min-w-0 flex-col gap-6 border-t-2 border-line pt-3">
      <div className="flex flex-wrap items-start gap-x-4 gap-y-2">
        <div className="min-w-0 flex-[1_1_20rem]">
          <h2 ref={heading} tabIndex={-1} className="font-cond text-board leading-7 font-semibold [overflow-wrap:anywhere] outline-none">{summary.title}</h2>
          <p className="mt-1 text-name leading-[22px]">{summary.brief}</p>
          <p className="mt-1.5 flex flex-wrap items-center gap-x-4 gap-y-1 text-note text-muted-foreground tabular-nums">
            <StatusPill tone={severityTone(summary.severity)} label={severityLabel(summary.severity)} />
            <span>{formatClockMs(summary.windowStartMs).slice(0, 8)} to {formatClockMs(summary.windowEndMs).slice(0, 8)}</span>
            <span>{formatBytes(summary.compressedBytes)}</span>
            <span className="font-mono text-meta">{summary.id}</span>
          </p>
        </div>
        <div className="flex gap-2.5">
          <ConsoleButton onClick={copy} aria-live="polite">{copied ? "Copied" : "Copy the summary"}</ConsoleButton>
          <ConsoleButton tone="quiet" onClick={onClose}>Close</ConsoleButton>
        </div>
      </div>

      <div className="grid grid-cols-1 gap-x-10 gap-y-6 lg:grid-cols-2">
        <Section title="What changed before it" className="border-t-0 pt-0">
          {summary.suspectChanges.length === 0 ? <Nothing>No rollout or change was seen in the 15 minutes before.</Nothing> : (
            <ol>
              {summary.suspectChanges.map((change, index) => (
                <li key={`${change.timestampMs}-${index}`} className="border-b border-rule py-2 last:border-b-0">
                  <p className="flex flex-wrap items-baseline justify-between gap-x-4">
                    <b className="font-semibold">{[change.kind, change.revision].filter(Boolean).join(" ")}</b>
                    <span className="text-note text-muted-foreground tabular-nums">{Math.round(change.leadSeconds)} s before, {Math.round(change.confidence * 100)}% sure</span>
                  </p>
                  <p className="text-label text-(--text-secondary)">{change.summary}</p>
                </li>
              ))}
            </ol>
          )}
        </Section>
        <Section title="How it went" className="border-t-0 pt-0">
          {recording.causalEdges.length === 0 ? <Nothing>Not enough signals agree yet to say.</Nothing> : (
            <ol>
              {recording.causalEdges.map((edge, index) => (
                <li key={`${edge.fromStage}-${edge.toStage}-${index}`} className="border-b border-rule py-2 last:border-b-0">
                  <b className="font-semibold">{edge.fromStage}, then {edge.toStage}</b>
                  <p className="text-label text-(--text-secondary)">{edge.description}</p>
                </li>
              ))}
            </ol>
          )}
        </Section>
      </div>

      {recording.novelLogTemplates.length > 0 ? (
        <div>
          <h3 className="font-cond text-count leading-6 font-semibold">Log lines never seen before</h3>
          <ul>
            {recording.novelLogTemplates.slice(0, 3).map((line) => (
              <li key={line.hash} className="border-b border-rule py-2 font-mono text-meta leading-[18px] [overflow-wrap:anywhere] last:border-b-0">
                {line.sample} <span className="font-sans text-note text-muted-foreground">{plural(line.count, "time")}</span>
              </li>
            ))}
          </ul>
        </div>
      ) : null}

      {recording.resourceSnapshots.length > 0 ? (
        <div>
          <h3 className="font-cond text-count leading-6 font-semibold">State at the time</h3>
          <ul>
            {recording.resourceSnapshots.map((snapshot, index) => (
              <li key={`${snapshot.kind}-${snapshot.name}-${index}`} className="flex flex-wrap gap-x-4 border-b border-rule py-2 text-label last:border-b-0">
                <b className="font-semibold">{snapshot.kind} {snapshot.name}</b>
                <span className="text-(--text-secondary)">{[snapshot.phase, snapshot.health, snapshot.summary].filter(Boolean).join(", ")}</span>
              </li>
            ))}
          </ul>
        </div>
      ) : null}

      {links.length > 0 ? <p className="flex flex-wrap gap-x-5">{links.map((link) => <Link key={link.href} href={link.href} prefetch={false} className={textLinkClass}>{link.label}</Link>)}</p> : null}

      <div>
        <div className="flex flex-wrap items-center justify-between gap-x-6">
          <h3 className="font-cond text-count leading-6 font-semibold">Everything recorded</h3>
          <PickTabs<Part>
            label="Which part of the recording"
            options={[
              { value: "all", label: "All", count: recording.records.length },
              { value: "before", label: "Before", count: summary.preTriggerCount },
              { value: "after", label: "After", count: summary.postTriggerCount },
            ]}
            value={part}
            onValueChange={setPart}
          />
        </div>
        <ul aria-label="Everything recorded" className="max-h-[420px] overflow-y-auto">
          {records.slice(0, SHOWN).map((record, index) => (
            <li key={`${record.id}-${index}`} className="grid grid-cols-[66px_64px_minmax(0,1fr)] gap-x-3 border-b border-rule py-1.5 text-note last:border-b-0">
              <span className="text-muted-foreground tabular-nums">{formatClockMs(record.timestampMs).slice(0, 8)}</span>
              <span className="text-muted-foreground">{signalShortLabel(record.signal)}</span>
              <span className="min-w-0 [overflow-wrap:anywhere]">
                {record.summary}
                {record.traceId ? <span className="text-muted-foreground"> Trace {record.traceId.slice(0, 8)}</span> : null}
              </span>
            </li>
          ))}
        </ul>
        {records.length > SHOWN ? <p className="pt-2 text-note text-muted-foreground">The first {SHOWN} of {records.length} are shown.</p> : null}
      </div>
    </section>
  )
}

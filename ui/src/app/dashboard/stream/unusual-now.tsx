"use client"

import Link from "next/link"
import { memo, useState } from "react"

import { PickTabs } from "@/components/line/roster"
import { Facts, Section } from "@/components/line/section"
import { ConsoleButton } from "@/components/ui/console-button"
import { StatusGlyph } from "@/components/ui/status-chip"
import { AnomalyStatus, type AnomalyEvent } from "@/gen/paprika/stream/v1/stream_pb"
import { cn } from "@/lib/utils"
import { EntityName, Nothing, NotKnown, plural, TextButton, textLinkClass } from "./parts"
import { RelativeAge } from "./relative-age"
import {
  anomalyStatusLabel,
  entityFocusKey,
  formatClockMs,
  safeDrilldownHref,
  severityLabel,
  severityTone,
  signalShortLabel,
} from "./stream-model"

interface UnusualActions {
  onAcknowledge: (anomalyId: string) => void
  onResolve: (anomalyId: string) => void
  onPinEntity: (anomaly: AnomalyEvent) => void
  onFilterEntity: (entityKey: string) => void
}

/** What Paprika found odd in the stream, the worst first. */
export const UnusualNow = memo(function UnusualNow({
  known,
  anomalies,
  openCount,
  totalCount,
  showResolved,
  onShowResolved,
  highlightedId,
  busyAction,
  ...actions
}: {
  known: boolean
  /** What the current filters let through. */
  anomalies: readonly AnomalyEvent[]
  openCount: number
  totalCount: number
  showResolved: boolean
  onShowResolved: (show: boolean) => void
  highlightedId: string | null
  busyAction: string | null
} & UnusualActions) {
  return (
    <Section
      title="Unusual now"
      aria-label="Unusual now"
      actions={totalCount > openCount ? (
        <PickTabs
          label="Which to show"
          className="gap-4"
          options={[{ value: "open", label: "Open", count: openCount }, { value: "all", label: "All", count: totalCount }]}
          value={showResolved ? "all" : "open"}
          onValueChange={(value) => onShowResolved(value === "all")}
        />
      ) : null}
    >
      {!known ? <NotKnown /> : anomalies.length === 0 ? (
        <Nothing>
          {openCount > 0 && !showResolved
            ? `${plural(openCount, "unusual thing")} outside what you filter for.`
            : "Nothing. Crash loops, bursts of errors, odd metrics and slow traces show up here."}
        </Nothing>
      ) : (
        <ul>
          {anomalies.map((anomaly) => (
            <UnusualItem
              key={anomaly.id}
              anomaly={anomaly}
              highlighted={highlightedId === anomaly.id}
              busy={busyAction === `anomaly:${anomaly.id}`}
              {...actions}
            />
          ))}
        </ul>
      )}
    </Section>
  )
})

const UnusualItem = memo(function UnusualItem({ anomaly, highlighted, busy, onAcknowledge, onResolve, onPinEntity, onFilterEntity }: {
  anomaly: AnomalyEvent
  highlighted: boolean
  busy: boolean
} & UnusualActions) {
  const [open, setOpen] = useState<boolean | null>(null)
  const shown = open ?? highlighted
  const links = anomaly.drilldowns.flatMap((link) => {
    const href = safeDrilldownHref(link.href)
    return href ? [{ label: link.label, href }] : []
  })
  const resolved = anomaly.status === AnomalyStatus.RESOLVED
  const seen = anomaly.status === AnomalyStatus.ACKNOWLEDGED

  return (
    <li id={`anomaly-${anomaly.id}`} className={cn("border-b border-rule py-3 last:border-b-0", highlighted && "bg-selected")}>
      <div className="grid grid-cols-[16px_minmax(0,1fr)] gap-x-2">
        <StatusGlyph tone={resolved ? "healthy" : severityTone(anomaly.severity)} label={severityLabel(anomaly.severity)} className="mt-1" />
        <div className="min-w-0">
          <h3 className="font-cond text-[20px] leading-6 font-semibold [overflow-wrap:anywhere]">{anomaly.title}</h3>
          <p className="mt-0.5 text-label leading-5 text-(--text-secondary)">{anomaly.summary}</p>
          <p className="mt-0.5 text-note text-muted-foreground">
            {anomalyStatusLabel(anomaly.status)}, seen {plural(anomaly.occurrenceCount, "time")}
            <RelativeAge ms={anomaly.lastSeenMs} prefix=", last " />
          </p>
          <div className="mt-1.5 flex flex-wrap items-center gap-x-4 gap-y-1.5">
            {resolved ? null : <ConsoleButton disabled={busy} onClick={() => onResolve(anomaly.id)} aria-label={`Resolve ${anomaly.title}`}>Resolve</ConsoleButton>}
            {resolved || seen ? null : <TextButton disabled={busy} onClick={() => onAcknowledge(anomaly.id)} aria-label={`Mark ${anomaly.title} as seen`}>Mark as seen</TextButton>}
            <TextButton aria-expanded={shown} onClick={() => setOpen(!shown)}>{shown ? "Less" : "What we know"}</TextButton>
          </div>
        </div>
      </div>
      {shown ? <UnusualDetails anomaly={anomaly} links={links} busy={busy} onPinEntity={onPinEntity} onFilterEntity={onFilterEntity} /> : null}
    </li>
  )
})

function UnusualDetails({ anomaly, links, busy, onPinEntity, onFilterEntity }: {
  anomaly: AnomalyEvent
  links: { label: string; href: string }[]
  busy: boolean
} & Pick<UnusualActions, "onPinEntity" | "onFilterEntity">) {
  const metadata = Object.entries(anomaly.metadata ?? {})
  return (
    <div className="flex flex-col gap-3 pt-3 pl-6">
      {anomaly.causalityHint ? <p className="text-label leading-5">{anomaly.causalityHint}</p> : null}
      <Facts
        className="text-note"
        items={[
          { label: "About", value: <EntityName entity={anomaly.entity} /> },
          ...(anomaly.entity?.cluster ? [{ label: "Cluster", value: anomaly.entity.cluster }] : []),
          ...(anomaly.affectedSignals.length > 0 ? [{ label: "Seen in", value: [...new Set(anomaly.affectedSignals.map(signalShortLabel))].join(", ") }] : []),
          { label: "Found by", value: anomaly.detector },
          { label: "How sure", value: `${Math.round(anomaly.confidence * 100)}%` },
          ...metadata.map(([key, value]) => ({ label: key, value })),
        ]}
      />
      <div className="flex flex-wrap gap-x-4 gap-y-1">
        {links.map((link) => <Link key={link.href} href={link.href} prefetch={false} className={textLinkClass}>{link.label}</Link>)}
        <TextButton onClick={() => onFilterEntity(entityFocusKey(anomaly.entity))}>Only its signals</TextButton>
        <TextButton disabled={busy} onClick={() => onPinEntity(anomaly)}>Keep watching it</TextButton>
      </div>
      {anomaly.evidence.length > 0 ? (
        <div>
          <p className="text-note font-semibold">Evidence</p>
          <ol>
            {anomaly.evidence.map((item, index) => (
              <li key={`${item.timestampMs}-${item.signal}-${index}`} className="border-b border-rule py-2 text-note last:border-b-0">
                <span className="text-muted-foreground tabular-nums">
                  {[formatClockMs(item.timestampMs).slice(0, 8), signalShortLabel(item.signal), item.source].filter(Boolean).join(", ")}
                </span>
                <p>{item.summary}</p>
                {item.detail && item.detail !== item.summary ? <p className="break-all text-(--text-secondary)">{item.detail}</p> : null}
                {item.traceId ? <p className="break-all text-(--text-secondary)">Trace <span className="font-mono text-meta">{item.traceId}</span></p> : null}
              </li>
            ))}
          </ol>
        </div>
      ) : null}
    </div>
  )
}

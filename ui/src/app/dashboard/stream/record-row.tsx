"use client"

import { memo } from "react"

import { Station, type StationState } from "@/components/line/station"
import { StreamSeverity, StreamSignalKind, type StreamRecord } from "@/gen/paprika/stream/v1/stream_pb"
import { cn } from "@/lib/utils"
import { RecordDetails, toneText, type RecordActions } from "./record-details"
import { extractRecordMetadata } from "./stream-metadata"
import { getRecordDisplayMeta, severityLabel, signalShortLabel } from "./stream-model"

const rowStyle = { contain: "layout style" } as const

const isBad = (severity: StreamSeverity) => severity >= StreamSeverity.ERROR
const isOdd = (severity: StreamSeverity) => severity === StreamSeverity.WARNING

function stationFor(severity: StreamSeverity, newest: boolean): StationState {
  if (isBad(severity)) return "fail"
  if (isOdd(severity)) return "warn"
  return newest ? "live" : "open"
}

/**
 * One signal as a stop on the line. Each row draws its own piece of track, so
 * the line stays whole over a row that is hovered or open.
 */
export const StreamRecordRow = memo(function StreamRecordRow({
  rowKey,
  record,
  showCluster,
  expanded,
  newest,
  onToggleExpand,
  ...actions
}: {
  rowKey: string
  record: StreamRecord
  showCluster: boolean
  expanded: boolean
  /** The last thing that arrived, while the stream runs. */
  newest: boolean
  onToggleExpand: (rowKey: string) => void
} & RecordActions) {
  const { clock } = getRecordDisplayMeta(record)
  const meta = extractRecordMetadata(record)
  const { entity, severity } = record
  const name = entity?.application || entity?.name || entity?.pod || entity?.cluster || "The cluster"
  const place = [
    entity?.namespace,
    showCluster && entity?.cluster !== name && entity?.cluster,
    entity?.pod && entity.pod !== name && entity.pod,
  ].filter(Boolean).join(", ")

  return (
    <div style={rowStyle} className={cn("relative border-b border-rule", expanded && "bg-inset")}>
      <button
        type="button"
        onClick={() => onToggleExpand(rowKey)}
        aria-expanded={expanded}
        className="grid w-full cursor-pointer grid-cols-[26px_minmax(0,1fr)] items-center gap-x-2.5 py-2 pr-1 text-left -outline-offset-2 hover:bg-inset md:min-h-[57px] md:grid-cols-[26px_66px_58px_minmax(0,190px)_minmax(0,1fr)]"
      >
        <span aria-hidden="true" className="absolute top-0 -bottom-px left-[11px] w-[5px] bg-line" />
        <span className="relative row-span-3 flex size-[26px] items-center justify-center self-start md:row-span-1 md:self-center">
          <Station state={stationFor(severity, newest)} className={cn(newest && "size-3.5")} />
          <span className="sr-only">{severityLabel(severity)}</span>
        </span>
        <span className="flex gap-3 text-note text-muted-foreground md:contents">
          <time title={clock} className="tabular-nums md:text-label">{clock.slice(0, 8)}</time>
          <span className="md:text-label">{signalShortLabel(record.signal)}</span>
        </span>
        <span title={name} className="col-start-2 truncate font-cond text-[20px] leading-6 font-semibold md:col-auto">{name}</span>
        <span className="col-start-2 min-w-0 md:col-auto">
          <span className={cn("line-clamp-2 text-label leading-5 [overflow-wrap:anywhere]", isBad(severity) ? "font-medium text-status-failed-text" : isOdd(severity) ? "font-medium text-status-degraded-text" : "text-(--text-secondary)")}>
            {meta.cleanSummary}
          </span>
          <span className="flex flex-wrap gap-x-3 text-meta leading-[18px] text-muted-foreground">
            {place ? <span className="[overflow-wrap:anywhere]">{place}</span> : null}
            {record.coalescedCount > 1 ? <span title="Repeats of a quiet signal are kept as one" className="tabular-nums">{record.coalescedCount} times</span> : null}
            {record.anomalyId && record.signal !== StreamSignalKind.ANOMALY ? <span className="font-medium text-status-failed-text">Unusual</span> : null}
            {meta.inlineBadges.map((badge) => <span key={badge.key} title={badge.title} className={cn("tabular-nums", badge.tone === "error" || badge.tone === "warning" ? toneText(badge.tone) : null)}>{badge.label}</span>)}
          </span>
        </span>
      </button>
      {expanded ? <RecordDetails record={record} {...actions} /> : null}
    </div>
  )
})

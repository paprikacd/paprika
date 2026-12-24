import type { CSSProperties } from "react"

import { LineEntry } from "@/components/dashboard/application-parts"
import { clock } from "@/components/dashboard/casebook-words"
import { LANES, clockSeconds, isBad, laneOf, laneWords, ticksOf } from "@/components/dashboard/replay-words"
import {
  ReplayMode,
  ReplayTrackKind,
  type EvaluatedReplayRecord,
  type GetIncidentReplayResponse,
  type ReplayTrackGap,
} from "@/gen/paprika/v1/api_pb"
import { cn } from "@/lib/utils"

/** Turns a share of the window into a place right of the lane names. */
const place = (share: number) => `calc(var(--names) + (100% - var(--names)) * ${share})`
const percent = (share: number) => `${share * 100}%`

/** The saved time as a line with where you are on it, and under it what each lane showed. */
export function ReplayLine({
  data,
  playhead,
  seekPoints,
  selected,
  onSelect,
}: {
  data: GetIncidentReplayResponse
  playhead: bigint
  seekPoints: readonly bigint[]
  selected: string
  onSelect: (recordId: string) => void
}) {
  const start = Number(data.windowStartUnixMs)
  const end = Math.max(start + 1000, Number(data.windowEndExclusiveUnixMs))
  const share = (ms: number | bigint) => Math.max(0, Math.min(1, (Number(ms) - start) / (end - start)))
  const now = share(playhead)
  const knownThen = data.effectiveMode === ReplayMode.KNOWN_THEN
  /** Up to where a lane may be drawn. */
  const until = knownThen ? now : 1

  return (
    <section
      aria-label={`From ${clock(start)} to ${clock(end)}, now at ${clockSeconds(playhead)}`}
      style={{ "--names": "clamp(92px, 14%, 156px)" } as CSSProperties}
      className="relative mt-6 lg:-ml-2 lg:pl-2"
    >
      <div className="relative h-[34px] lg:-ml-2" aria-hidden="true">
        <LineEntry className="absolute top-[7px] left-0 h-5 w-2" />
        <i className="absolute top-[14.5px] left-0 h-[5px] bg-line" style={{ width: place(now) }} />
        <i className="absolute top-[14.5px] right-0 h-[5px] border-y-[1.5px] border-line" style={{ left: place(now) }} />
        {seekPoints.map((point) => {
          const past = point <= playhead
          return (
            <i
              key={String(point)}
              className={cn("absolute top-[11px] size-3 -translate-x-1/2 rounded-full", past ? "bg-line" : "border-2 border-ahead bg-background")}
              style={{ left: place(share(point)) }}
            />
          )
        })}
        <i
          className="absolute top-1.5 size-[22px] -translate-x-1/2 rounded-full bg-live shadow-[0_0_0_4px_var(--background)]"
          style={{ left: place(now) }}
        />
      </div>

      <div className="relative">
        <i aria-hidden="true" className="absolute -top-1 bottom-0 z-[1] w-[3px] -translate-x-1/2 bg-live" style={{ left: place(now) }} />
        {knownThen && now < 1 ? (
          <i
            aria-hidden="true"
            className="absolute inset-y-0 right-0 bg-[repeating-linear-gradient(135deg,var(--rule)_0_1px,transparent_1px_9px)]"
            style={{ left: place(now) }}
          />
        ) : null}
        {LANES.map((lane) => {
          const records = data.visibleRecords.filter((record) => laneOf(record) === lane.track)
          return (
            <div key={lane.title} className="relative grid grid-cols-[var(--names)_minmax(0,1fr)] border-b border-rule last:border-b-0">
              <div className="min-w-0 py-2 pr-3">
                <h3 className="font-cond text-count leading-6 font-semibold">{lane.title}</h3>
                <p className="text-note leading-[18px] break-words text-(--text-secondary)">{laneWords(records)}</p>
              </div>
              <div className={cn("relative", lane.track === ReplayTrackKind.METRIC ? "min-h-24" : "min-h-[54px]")}>
                {data.gaps
                  .filter((gap) => gap.track === lane.track)
                  .map((gap) => (
                    <Gap key={gap.gapId} gap={gap} from={share(gap.startUnixMs)} to={share(gap.endExclusiveUnixMs)} />
                  ))}
                {lane.track === ReplayTrackKind.METRIC ? (
                  <MetricLane records={records} share={share} />
                ) : lane.track === ReplayTrackKind.EVIDENCE ? null : (
                  <StretchLane records={records} share={share} until={until} />
                )}
                {records.map((record) => (
                  <Mark
                    key={record.record?.recordId}
                    record={record}
                    share={share}
                    lane={lane.track}
                    on={record.record?.recordId === selected}
                    onSelect={onSelect}
                  />
                ))}
              </div>
            </div>
          )
        })}
      </div>
      <div aria-hidden="true" className="relative h-7 text-note text-muted-foreground tabular-nums">
        {ticksOf(start, end).map((tick, index) => (
          <span
            key={tick}
            className={cn(
              "absolute top-1.5",
              share(tick) > 0.95 ? "-translate-x-full" : share(tick) > 0.02 && "-translate-x-1/2",
              index % 2 === 1 && "max-sm:hidden",
            )}
            style={{ left: place(share(tick)) }}
          >
            {clock(tick)}
          </span>
        ))}
      </div>
    </section>
  )
}

/** Where one signal said nothing. The other lanes are not touched by it. */
function Gap({ gap, from, to }: { gap: ReplayTrackGap; from: number; to: number }) {
  return (
    <span
      title={`${gap.signalName}: ${gap.reason}`}
      className="absolute inset-y-1.5 min-w-1.5 overflow-hidden border-x-2 border-dotted border-status-degraded-line px-1.5 text-note leading-[18px] text-status-degraded-text"
      style={{ left: percent(from), width: percent(Math.max(0, to - from)) }}
    >
      <span className="line-clamp-2">Nothing from {gap.signalName}</span>
    </span>
  )
}

/** Only the points that were saved, joined where there are at least two of a kind. */
function MetricLane({ records, share }: { records: readonly EvaluatedReplayRecord[]; share: (ms: bigint) => number }) {
  const { points, series } = metricPoints(records, share)
  return (
    <svg aria-hidden="true" viewBox="0 0 1000 100" preserveAspectRatio="none" className="absolute inset-0 size-full">
      {series.map((name) => {
        const own = points.filter((point) => point.series === name)
        return own.length > 1 ? (
          <polyline
            key={name}
            fill="none"
            stroke="var(--route-line)"
            strokeWidth="2.2"
            vectorEffect="non-scaling-stroke"
            points={own.map((point) => `${point.at * 1000},${point.y * 100}`).join(" ")}
          />
        ) : null
      })}
    </svg>
  )
}

function metricPoints(records: readonly EvaluatedReplayRecord[], share: (ms: bigint) => number) {
  const valued = records.filter((record) => record.record?.hasValue)
  const values = valued.map((record) => record.record?.value ?? 0)
  const low = Math.min(...values)
  const high = Math.max(...values)
  const points = valued.map((record) => ({
    id: record.record?.recordId ?? "",
    series: record.record?.trackLabel || record.record?.title || "",
    at: share(record.placedAtUnixMs),
    y: high === low ? 0.5 : 0.85 - (((record.record?.value ?? 0) - low) / (high - low)) * 0.7,
  }))
  return { points, series: [...new Set(points.map((point) => point.series))] }
}

/** Each state lasts until the next one was known. */
function StretchLane({
  records,
  share,
  until,
}: {
  records: readonly EvaluatedReplayRecord[]
  share: (ms: bigint) => number
  until: number
}) {
  return records.map((record, index) => {
    const from = share(record.placedAtUnixMs)
    const next = records[index + 1]
    const to = Math.min(until, next ? share(next.placedAtUnixMs) : until)
    return (
      <i
        key={record.record?.recordId}
        aria-hidden="true"
        className={cn("absolute bottom-2.5", isBad(record.record?.status) ? "h-1.5 bg-status-degraded-line" : "h-2.5 bg-line")}
        style={{ left: percent(from), width: percent(Math.max(0, to - from)) }}
      />
    )
  })
}

/** A mark to press with a pointer. The list below names the same events for the keyboard. */
function Mark({
  record,
  share,
  lane,
  on,
  onSelect,
}: {
  record: EvaluatedReplayRecord
  share: (ms: bigint) => number
  lane: ReplayTrackKind
  on: boolean
  onSelect: (recordId: string) => void
}) {
  const own = record.record
  if (!own || (lane === ReplayTrackKind.METRIC && !on)) return null
  const bad = isBad(own.status)
  const evidence = lane === ReplayTrackKind.EVIDENCE
  const at = share(evidence ? own.occurredAtUnixMs || record.placedAtUnixMs : record.placedAtUnixMs)
  const heard = own.paprikaReceivedAtUnixMs > BigInt(0) ? share(own.paprikaReceivedAtUnixMs) : at
  return (
    <>
      {evidence && heard > at ? (
        <i
          aria-hidden="true"
          className={cn("absolute top-[17px] h-0 border-t-[3px] border-dotted", bad ? "border-status-degraded-line" : "border-ahead")}
          style={{ left: percent(at), width: percent(heard - at) }}
        />
      ) : null}
      <button
        type="button"
        tabIndex={-1}
        aria-hidden="true"
        title={own.title}
        onClick={() => onSelect(own.recordId)}
        className={cn(
          "absolute top-2.5 size-[15px] -translate-x-1/2 cursor-pointer rounded-full border-[3.5px]",
          bad ? "border-status-degraded-line" : "border-line",
          on ? (bad ? "bg-status-degraded-line" : "bg-line") : "bg-background",
        )}
        style={{ left: percent(at) }}
      />
    </>
  )
}

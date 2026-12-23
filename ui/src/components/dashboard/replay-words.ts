import { counted } from "@/components/dashboard/application-parts"
import { day } from "@/components/dashboard/casebook-words"
import {
  DataState,
  ReplayEventStatus,
  ReplayTrackKind,
  type EvaluatedReplayRecord,
  type GetIncidentReplayResponse,
} from "@/gen/paprika/v1/api_pb"

export function clockSeconds(ms: bigint | number | undefined): string {
  const n = Number(ms ?? 0)
  if (!Number.isFinite(n) || n <= 0) return "not recorded"
  return new Date(n).toLocaleTimeString([], { hour: "2-digit", minute: "2-digit", second: "2-digit", hour12: false })
}

export const LANES: readonly { track: ReplayTrackKind; title: string }[] = [
  { track: ReplayTrackKind.METRIC, title: "Metric" },
  { track: ReplayTrackKind.SERVICE, title: "Service" },
  { track: ReplayTrackKind.DEPLOYMENT, title: "Deployment" },
  { track: ReplayTrackKind.EVIDENCE, title: "Evidence" },
]

/** Anything the server did not place on a lane is evidence. */
export const laneOf = (record: EvaluatedReplayRecord): ReplayTrackKind =>
  record.record?.track || ReplayTrackKind.EVIDENCE

export const isBad = (status: ReplayEventStatus | undefined) =>
  status === ReplayEventStatus.FAILURE || status === ReplayEventStatus.DEGRADED

/** The last thing known on a lane, under its name. */
export function laneWords(records: readonly EvaluatedReplayRecord[]): string {
  const last = records[records.length - 1]?.record
  if (!last) return "Nothing so far"
  if (last.hasValue) return `${last.value.toLocaleString(undefined, { maximumFractionDigits: 2 })}${last.units ? ` ${last.units}` : ""}`
  return last.title
}

export function lateWords(record: EvaluatedReplayRecord): string {
  const seconds = Number(record.arrivalLagSeconds)
  if (!record.lateArrival) return ""
  if (seconds <= 0) return record.lateArrivalLabel || "Arrived late"
  return seconds < 90 ? `Arrived ${seconds} s late` : `Arrived ${counted(Math.round(seconds / 60), "minute")} late`
}

/** What is played back, and from when. */
export function replaySay(data: GetIncidentReplayResponse): string | null {
  if (data.state !== DataState.OK) return null
  const minutes = Math.round(Number(data.windowEndExclusiveUnixMs - data.windowStartUnixMs) / 60_000)
  const moments = data.visibleRecords.length + data.hiddenFutureCount
  return `${counted(Math.max(1, minutes), "minute")} from ${day(data.windowStartUnixMs)}, played back from what was saved: ${counted(moments, "event")}.`
}

/** Round times to write under the lanes. */
export function ticksOf(start: number, end: number, count = 6): number[] {
  const steps = [15, 30, 60, 120, 300, 600, 900, 1800, 3600, 7200, 14_400, 43_200, 86_400].map((s) => s * 1000)
  const step = steps.find((size) => (end - start) / size <= count) ?? (end - start) / count
  const ticks: number[] = []
  for (let at = Math.ceil(start / step) * step; at <= end; at += step) ticks.push(at)
  return ticks
}

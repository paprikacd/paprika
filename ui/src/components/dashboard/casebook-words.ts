import { counted } from "@/components/dashboard/application-parts"
import {
  CasebookCaptureState,
  CasebookEvidenceKind,
  CasebookNoteKind,
  CasebookSignalState,
  type CasebookDetail,
  type CasebookEvidenceItem,
  type CasebookSignalManifest,
} from "@/gen/paprika/v1/api_pb"
import type { StatusTone } from "@/lib/status-tone"

const usable = (unixMs: bigint | number | undefined) => {
  const ms = Number(unixMs ?? 0)
  return Number.isFinite(ms) && ms > 0 ? new Date(ms) : null
}

export function clock(unixMs: bigint | number | undefined): string {
  return usable(unixMs)?.toLocaleTimeString([], { hour: "2-digit", minute: "2-digit", hour12: false }) ?? "not reported"
}

export function day(unixMs: bigint | number | undefined): string {
  return usable(unixMs)?.toLocaleDateString([], { day: "numeric", month: "short" }) ?? ""
}

const utc = (unixMs: bigint | number | undefined) => usable(unixMs)?.toISOString().slice(11, 16) ?? ""

/** A stretch of time where you are, and in UTC for whoever reads it elsewhere. */
export function covers(start: bigint | undefined, end: bigint | undefined): string {
  if (!usable(start) || !usable(end)) return "not reported"
  return `${clock(start)} to ${clock(end)}, ${day(start)} (${utc(start)} to ${utc(end)} UTC)`
}

export function evidenceKind(kind: CasebookEvidenceKind): string {
  switch (kind) {
    case CasebookEvidenceKind.METRIC_OBSERVATION:
      return "Metric"
    case CasebookEvidenceKind.TRACE:
      return "Traces"
    case CasebookEvidenceKind.LOG:
      return "Logs"
    case CasebookEvidenceKind.EVENT:
      return "Event"
    default:
      return "Finding"
  }
}

export function noteKind(kind: CasebookNoteKind): string {
  switch (kind) {
    case CasebookNoteKind.CANDIDATE_EXPLANATION:
      return "Maybe"
    case CasebookNoteKind.NEXT_ACTION:
      return "Next"
    default:
      return "Seen"
  }
}

export function captureTone(state: CasebookCaptureState | undefined): StatusTone {
  switch (state) {
    case CasebookCaptureState.COMPLETE:
      return "healthy"
    case CasebookCaptureState.PARTIAL:
      return "degraded"
    case CasebookCaptureState.INCOMPATIBLE:
    case CasebookCaptureState.DEGRADED:
      return "failed"
    default:
      return "unknown"
  }
}

const caught = (state: CasebookSignalState | undefined) =>
  state === CasebookSignalState.CAPTURED || state === CasebookSignalState.TRUNCATED

export interface Kept {
  tone: StatusTone
  label: string
  detail?: string
}

/** What the capture holds of each kind, and why a kind is not there. */
export function keptOf(manifest: CasebookSignalManifest | undefined): Kept[] {
  if (!manifest) return []
  const missing = (what: string, reason: string): Kept => ({
    tone: "degraded",
    label: `No ${what}`,
    detail: reason || "Paprika could not reach them then",
  })
  const { metricTimestamps, metricSeries, metricCohorts } = manifest
  return [
    caught(manifest.metricsState) || manifest.metricObservations > 0
      ? {
          tone: "healthy",
          label: counted(manifest.metricObservations, "point"),
          detail:
            metricTimestamps > 0 && metricSeries > 0
              ? `${counted(metricTimestamps, "moment")}, ${metricSeries} series, ${counted(Math.max(1, metricCohorts), "group")}`
              : undefined,
        }
      : missing("metrics", manifest.metricsReason),
    caught(manifest.tracesState) || manifest.traceCount > 0
      ? { tone: "healthy", label: counted(manifest.traceCount, "trace") }
      : missing("traces", manifest.tracesReason),
    caught(manifest.logsState)
      ? { tone: "healthy", label: `${counted(manifest.logCount, "log line")}` }
      : missing("logs", manifest.logsReason),
    ...(manifest.findingCount > 0 ? [{ tone: "healthy" as const, label: counted(manifest.findingCount, "finding") }] : []),
  ]
}

/** How much time is held still, and what it shows. */
export function casebookSay(detail: CasebookDetail): string {
  const { capture } = detail
  if (!capture) return "This case holds no capture."
  const minutes = Math.round(Number(capture.windowEndExclusiveUnixMs - capture.windowStartUnixMs) / 60_000)
  const items = counted(capture.items.length, "piece of evidence", "pieces of evidence")
  const held = minutes > 0 ? `${counted(minutes, "minute")} from ${day(capture.windowStartUnixMs)}, held as they were: ${items}.` : `Held as it was: ${items}.`
  return capture.captureState === CasebookCaptureState.PARTIAL ? `${held} Not everything could be captured.` : held
}

export interface PlacedEvidence {
  item: CasebookEvidenceItem
  /** How far through the window it lies, 0 to 1. */
  at: number
}

const GAP = 0.09

/** Evidence on the line by when it was seen, nudged apart so no two stops cover each other. */
export function placeEvidence(items: readonly CasebookEvidenceItem[], start: bigint, end: bigint): PlacedEvidence[] {
  const length = Number(end - start)
  const placed = items
    .map((item) => {
      const seen = item.selectedTimeUnixMs || item.capturedAtUnixMs
      const at = length > 0 && seen ? Number(seen - start) / length : 0.5
      return { item, at: Math.max(0.04, Math.min(0.96, at)) }
    })
    .sort((a, b) => a.at - b.at)
  const gap = Math.min(GAP, 0.92 / Math.max(1, placed.length))
  for (let index = placed.length - 2; index >= 0; index -= 1) {
    placed[index].at = Math.min(placed[index].at, placed[index + 1].at - gap)
  }
  for (let index = 0; index < placed.length; index += 1) {
    placed[index].at = Math.max(placed[index].at, index ? placed[index - 1].at + gap : 0.04)
  }
  return placed
}

export interface EvidenceCurve {
  name: string
  points: { at: number; value: number }[]
}

/** The saved points of one item as curves, one for each series and group. */
export function curvesOf(item: CasebookEvidenceItem | undefined, start: bigint, end: bigint): EvidenceCurve[] {
  const length = Number(end - start)
  if (!item || length <= 0) return []
  const curves = new Map<string, EvidenceCurve>()
  for (const point of item.points) {
    if (!point.hasValue || !Number.isFinite(point.value)) continue
    const name = [point.series, point.cohort].filter(Boolean).join(", ") || point.label || evidenceKind(item.kind)
    const curve = curves.get(name) ?? { name, points: [] }
    curve.points.push({ at: Number(point.occurredAtUnixMs - start) / length, value: point.value })
    curves.set(name, curve)
  }
  return [...curves.values()]
    .filter((curve) => curve.points.length > 1)
    .map((curve) => ({ ...curve, points: curve.points.sort((a, b) => a.at - b.at) }))
}

import type { EvidenceCoverageCell, EvidenceCoverageMatrix, EvidenceCoverageState, EvidenceCoverageTrack } from "../evidence-coverage"

/** Each state as what it tells the reader. None of them stands for another: silence is not an outage, and a failed query is not silence. */
export const COVERAGE_WORDS: Record<EvidenceCoverageState, string> = {
  received: "All here",
  partial: "Partly here",
  sampled: "Only some are kept",
  zero_valued: "Here, and zero",
  no_data: "Nothing came, nothing was due",
  missing_expected: "Should be here",
  stale: "Stopped",
  failed: "The query failed",
  uninstrumented: "Not collected",
}

export function clockUTC(ms: number): string {
  return new Date(ms).toISOString().slice(11, 16)
}

export const spanUTC = (startMs: number, endMs: number) => `${clockUTC(startMs)} to ${clockUTC(endMs)}`

export function expectationWords(track: EvidenceCoverageTrack): string {
  switch (track.expectation.kind) {
    case "expected_bins":
      return `Due every step, ${track.receivedBins} of ${track.expectedBins} came`
    case "expected_heartbeat":
      return `A heartbeat every step, ${track.receivedBins} of ${track.expectedBins} came`
    case "event_driven":
      return "Only when something happens"
    case "none":
      return "Nothing is due at set times"
  }
}

function joined(parts: readonly string[]): string {
  return parts.length < 2 ? (parts[0] ?? "") : `${parts.slice(0, -1).join(", ")} and ${parts.at(-1)}`
}

/** What is known, in one sentence: what is missing first, then what could not be asked, then what is never collected. */
export function coverageSentence(matrix: EvidenceCoverageMatrix): string {
  const holes = matrix.tracks
    .filter((track) => track.missingExpectedIntervals.length > 0)
    .map((track) => `${track.service} ${track.signal} ${track.missingExpectedIntervals.length === 1 ? "has a hole" : `has ${track.missingExpectedIntervals.length} holes`}`)
  const failed = matrix.tracks.filter((track) => track.cells.some((cell) => cell.state === "failed")).map((track) => `${track.service} ${track.signal}`)
  const never = [...new Set(matrix.tracks.filter((track) => track.instrumentation === "uninstrumented").map((track) => track.service))]
  const parts = [
    holes.length ? joined(holes) : "",
    failed.length ? `asking for ${joined(failed)} failed` : "",
    never.length ? `${joined(never)} ${never.length === 1 ? "is" : "are"} not collected at all` : "",
  ].filter(Boolean)
  if (parts.length === 0) return "Everything that was due is here."
  return `We can see most of it, but ${joined(parts)}.`
}

export interface CoverageStretch {
  key: string
  track: EvidenceCoverageTrack
  startMs: number
  endMs: number
  state: EvidenceCoverageCell["state"]
}

/** Neighbouring steps in the same state, as one stretch. */
export function coverageStretches(matrix: EvidenceCoverageMatrix): CoverageStretch[] {
  const out: CoverageStretch[] = []
  for (const track of matrix.tracks) {
    for (const cell of track.cells) {
      const last = out.at(-1)
      if (last && last.track.id === track.id && last.state === cell.state && last.endMs === cell.startMs) last.endMs = cell.endMs
      else out.push({ key: `${track.id}:${cell.startMs}`, track, startMs: cell.startMs, endMs: cell.endMs, state: cell.state })
    }
  }
  return out
}

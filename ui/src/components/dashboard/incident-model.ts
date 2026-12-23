import type { StationState } from "@/components/line/station"
import type { MarkTone } from "@/components/ui/status-chip"
import type {
  Hypothesis,
  HypothesisRevision,
  IncidentCaseDetail,
} from "@/gen/paprika/intelligence/v1/intelligence_pb"

import type { FlowStop, FlowTie } from "./flow-track"
import { plainFacts, plainWords } from "./page-bits"

/** A case is told in one clock for everybody who reads it. */
export function utcTime(unixMs: bigint | number): string {
  const ms = Number(unixMs)
  if (!ms) return ""
  const at = new Date(ms)
  return `${String(at.getUTCHours()).padStart(2, "0")}:${String(at.getUTCMinutes()).padStart(2, "0")}`
}

const PROOF: Record<string, { mark: MarkTone; label: string }> = {
  observed: { mark: "healthy", label: "Seen" },
  completed: { mark: "healthy", label: "Done" },
  inferred: { mark: "degraded", label: "Worked out" },
  pending: { mark: "pending", label: "Not back yet" },
  missing: { mark: "missing", label: "Missing" },
  disproved: { mark: "failed", label: "Ruled out" },
  failed: { mark: "failed", label: "Failed" },
}

export function proofWords(state: string) {
  return PROOF[state] ?? { mark: "pending" as const, label: plainWords(state || "not known") }
}

export interface IdeaWords {
  mark: MarkTone
  station: StationState
  label: string
}

/** How an idea stood at one version of the case, or stands now. */
export function ideaStanding(
  idea: Hypothesis,
  version: HypothesisRevision | null,
  latest = false,
): IdeaWords {
  const then = version?.hypothesisStates.find((item) => item.hypothesisId === idea.hypothesisId)
  const state = then?.state || idea.state
  const support = then?.supportLevel || idea.supportLevel
  if (version && !latest && version.hypothesisStates.length > 0 && !then) {
    return { mark: "pending", station: "next", label: "Not thought of yet" }
  }
  if (state === "disproved") return { mark: "failed", station: "fail", label: "Ruled out" }
  if (support === "leading") {
    return { mark: "degraded", station: "live", label: "Our best reading, not proven" }
  }
  if (support === "weak_support") return { mark: "degraded", station: "next", label: "Little speaks for it" }
  if (state === "observed") return { mark: "healthy", station: "done", label: "Seen" }
  return { mark: "pending", station: "next", label: "Not tested" }
}

export const EVENT = "event:"
export const IDEA = "idea:"

/** What happened, in order, and the ideas it leads to, the best one first. */
export function storyStops(
  incident: IncidentCaseDetail,
  version: HypothesisRevision | null,
): FlowStop[] {
  const known = new Set(version?.knownEvidenceIds ?? [])
  const latest = version?.revision === incident.revisions.at(-1)?.revision
  const events = incident.timeline.map((event, index): FlowStop => {
    const seen = !event.evidenceId || !version || known.has(event.evidenceId)
    return {
      id: EVENT + event.eventId,
      label: event.title,
      after: index === 0 ? [] : [EVENT + incident.timeline[index - 1].eventId],
      state: seen ? "done" : "next",
      stateLabel: seen ? "" : "not known yet",
      note: plainFacts([event.timeLabel, event.detail].filter(Boolean).join(", ")),
    }
  })
  const last = events.at(-1)?.id
  const ideas = [...incident.hypotheses]
    .sort((a, b) => a.rank - b.rank)
    .map((idea): FlowStop => {
      const standing = ideaStanding(idea, version, latest)
      return {
        id: IDEA + idea.hypothesisId,
        label: idea.title,
        after: last ? [last] : [],
        state: standing.station,
        stateLabel: standing.label,
        note: standing.label,
      }
    })
  return [...events, ...ideas]
}

/** How the pieces of evidence lead to one another. */
export function claimStops(
  incident: IncidentCaseDetail,
  version: HypothesisRevision | null,
): { stops: FlowStop[]; tieOf: (from: string | null, to: string) => FlowTie } {
  const known = new Set(version?.knownEvidenceIds ?? [])
  const ties = new Map<string, FlowTie>()
  for (const edge of incident.canvasEdges) {
    ties.set(
      `${edge.fromNodeId}>${edge.toNodeId}`,
      edge.relationKind === "inferred_mechanism" || edge.relationKind === "contradiction"
        ? "dotted"
        : "solid",
    )
  }
  return {
    stops: incident.canvasNodes.map((node) => ({
      id: node.nodeId,
      label: node.title,
      after: incident.canvasEdges
        .filter((edge) => edge.toNodeId === node.nodeId)
        .map((edge) => edge.fromNodeId),
      state: !version || known.has(node.evidenceId) ? "done" : "next",
      stateLabel: proofWords(node.state).label,
      note: plainFacts([node.primaryReading, node.secondaryReading].filter(Boolean).join(", ")),
    })),
    tieOf: (from, to) => (from === null ? "solid" : (ties.get(`${from}>${to}`) ?? "solid")),
  }
}

/** Every tie in words, for who does not read it from the drawing. */
export function claimTies(incident: IncidentCaseDetail) {
  const name = new Map(incident.canvasNodes.map((node) => [node.nodeId, node.title]))
  return incident.canvasEdges.map((edge) => ({
    id: edge.edgeId,
    from: name.get(edge.fromNodeId) ?? edge.fromNodeId,
    to: name.get(edge.toNodeId) ?? edge.toNodeId,
    label: edge.label,
    kind:
      edge.relationKind === "contradiction"
        ? "speaks against it"
        : edge.relationKind === "inferred_mechanism"
          ? "worked out"
          : "seen",
  }))
}

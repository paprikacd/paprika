import type { StationState } from "@/components/line/station"
import type { MarkTone } from "@/components/ui/status-chip"
import type {
  AtlasDependencyEdge,
  AtlasServiceNode,
} from "@/gen/paprika/intelligence/v1/intelligence_pb"

import type { FlowStop, FlowTie } from "./flow-track"
import { plainFacts, plainWords } from "./page-bits"

const HEARD: Record<string, { mark: MarkTone; station: StationState; label: string }> = {
  observed: { mark: "healthy", station: "done", label: "Heard from" },
  partial: { mark: "degraded", station: "warn", label: "Partly" },
  unknown: { mark: "missing", station: "next", label: "Not heard from" },
}

export const heardWords = (state: string) => HEARD[state] ?? HEARD.unknown

export function edgeTie(edge: AtlasDependencyEdge): FlowTie {
  if (edge.lineStyle === "solid" || edge.lineStyle === "dashed" || edge.lineStyle === "dotted") {
    return edge.lineStyle
  }
  return edge.kind === "observed_call" ? "solid" : edge.kind === "inferred_impact" ? "dotted" : "dashed"
}

const KINDS: Record<string, string> = {
  observed_call: "Seen",
  declared_dependency: "Only written down",
  inferred_impact: "A guess",
}

export const kindWords = (kind: string) => KINDS[kind] ?? plainWords(kind)

/** A drawing holds this many before the names stop being readable. */
export const MOST_DRAWN = 12

/**
 * The part of the map worth drawing: all of it when it is small, otherwise the
 * chosen one, whatever was not heard from properly, and what those talk to.
 */
export function atlasPart(
  nodes: readonly AtlasServiceNode[],
  edges: readonly AtlasDependencyEdge[],
  chosen: string,
  most = MOST_DRAWN,
): AtlasServiceNode[] {
  if (nodes.length <= most) return [...nodes]
  const keep = new Set<string>()
  const add = (id: string) => {
    if (keep.size < most) keep.add(id)
  }
  if (nodes.some((node) => node.serviceId === chosen)) add(chosen)
  for (const edge of edges) {
    if (edge.fromServiceId === chosen) add(edge.toServiceId)
    if (edge.toServiceId === chosen && keep.size < most / 2) add(edge.fromServiceId)
  }
  const troubled = nodes.filter((node) => node.telemetryState !== "observed")
  for (const node of [...troubled, ...nodes]) {
    if (keep.size >= most) break
    add(node.serviceId)
    for (const edge of edges) if (edge.fromServiceId === node.serviceId) add(edge.toServiceId)
  }
  return nodes.filter((node) => keep.has(node.serviceId))
}

export function atlasStops(
  part: readonly AtlasServiceNode[],
  edges: readonly AtlasDependencyEdge[],
): { stops: FlowStop[]; tieOf: (from: string | null, to: string) => FlowTie } {
  const ties = new Map(
    edges.map((edge) => [`${edge.fromServiceId}>${edge.toServiceId}`, edgeTie(edge)] as const),
  )
  // Two ties between the same pair: what was seen says more than a guess.
  for (const edge of edges) {
    if (edgeTie(edge) === "solid") ties.set(`${edge.fromServiceId}>${edge.toServiceId}`, "solid")
  }
  return {
    stops: part.map((node) => {
      const words = heardWords(node.telemetryState)
      return {
        id: node.serviceId,
        label: node.name,
        after: edges.filter((edge) => edge.toServiceId === node.serviceId).map((edge) => edge.fromServiceId),
        state: words.station,
        stateLabel: words.label,
        note: plainFacts(node.primaryReading),
      }
    }),
    tieOf: (from, to) => (from === null ? "solid" : (ties.get(`${from}>${to}`) ?? "solid")),
  }
}

import type { FleetFacetBucket, FleetFacetDimension } from "@/lib/fleet-client"
import type { FleetQueryPatch, FleetQueryState } from "@/lib/fleet-query"

/** The filters the page itself offers; project and cluster are the top bar's. */
export const NO_FILTERS = {
  health: [],
  sync: [],
  release: [],
  rollout: [],
  stages: [],
  sources: [],
} satisfies FleetQueryPatch

export function filterCount(state: FleetQueryState): number {
  return (Object.keys(NO_FILTERS) as (keyof typeof NO_FILTERS)[]).reduce(
    (count, field) => count + state[field].length,
    0,
  )
}

const WORDS: Record<string, string> = {
  "sync:synced": "Same as Git",
  "sync:out_of_sync": "Differs from Git",
  "sync:unknown": "Not compared",
  "source_type:oci": "OCI",
  "source_type:s3": "S3",
}

/** `awaiting_approval` is what the index says; people read words. */
export function facetWords(dimension: FleetFacetDimension, value: string): string {
  const known = WORDS[`${dimension}:${value}`]
  if (known) return known
  const spaced = value.replaceAll("_", " ")
  return spaced.charAt(0).toUpperCase() + spaced.slice(1)
}

type ViewFilter = Partial<
  Pick<FleetQueryState, "health" | "sync" | "release">
>

export interface QuickView {
  id: string
  label: string
  filter: ViewFilter
}

export const QUICK_VIEWS: readonly QuickView[] = [
  { id: "all", label: "All", filter: {} },
  {
    id: "unhealthy",
    label: "Unhealthy",
    filter: { health: ["degraded", "failed", "missing"] },
  },
  { id: "differs", label: "Differs from Git", filter: { sync: ["out_of_sync"] } },
  { id: "moving", label: "Moving", filter: { health: ["progressing"] } },
  {
    id: "approval",
    label: "Waits for approval",
    filter: { release: ["awaiting_approval"] },
  },
]

export function isQuickView(state: FleetQueryState, view: QuickView): boolean {
  const wanted: FleetQueryPatch = { ...NO_FILTERS, ...view.filter }
  return (Object.keys(NO_FILTERS) as (keyof typeof NO_FILTERS)[]).every((field) => {
    const have: readonly string[] = state[field]
    const want: readonly string[] = wanted[field] ?? []
    return have.length === want.length && want.every((value) => have.includes(value))
  })
}

/**
 * How many applications a quick view holds, from facets read with no filter
 * on. Every quick view filters one dimension, whose values are disjoint, so
 * their counts add up. `undefined` when the facets are not there yet.
 */
export function quickViewCount(
  view: QuickView,
  facets: readonly FleetFacetBucket[] | undefined,
): bigint | undefined {
  if (!facets) return undefined
  const [field, values] = Object.entries(view.filter)[0] ?? []
  return sumOf(
    facets,
    (field ?? "health") as FleetFacetDimension,
    values as readonly string[] | undefined,
  )
}

/** The state of what is on the page, in one sentence. */
export function fleetSentence({
  total,
  loaded,
  facets,
  state,
}: {
  total: bigint
  loaded: number | undefined
  facets: readonly FleetFacetBucket[]
  state: FleetQueryState
}): string {
  const many = `${total.toLocaleString()} ${total === BigInt(1) ? "application" : "applications"}`
  const narrowed = filterCount(state) > 0 || state.q !== ""
  const start = narrowed ? `${many} ${total === BigInt(1) ? "matches" : "match"}` : many
  // A facet count ignores its own filter, so with one on it is about more than the page.
  const parts =
    state.health.length > 0 || total === BigInt(0)
      ? []
      : [
          phrase(sumOf(facets, "health", ["degraded", "failed", "missing"]), "unhealthy"),
          phrase(sumOf(facets, "health", ["progressing"]), "moving"),
        ].filter(Boolean)
  const known = sumOf(facets, "health", undefined) > BigInt(0)
  const health =
    parts.length > 0
      ? `. ${parts.join(" and ")}.`
      : known && state.health.length === 0 && allHealthy(facets, total)
        ? ". All of them are healthy."
        : "."
  const more =
    loaded !== undefined && BigInt(loaded) < total
      ? ` ${loaded.toLocaleString()} are loaded so far.`
      : ""
  return `${start}${health}${more}`
}

function phrase(count: bigint, word: string): string {
  if (count === BigInt(0)) return ""
  return `${count.toLocaleString()} ${count === BigInt(1) ? "is" : "are"} ${word}`
}

function allHealthy(facets: readonly FleetFacetBucket[], total: bigint): boolean {
  return sumOf(facets, "health", ["healthy"]) === total
}

function sumOf(
  facets: readonly FleetFacetBucket[],
  dimension: FleetFacetDimension,
  values: readonly string[] | undefined,
): bigint {
  return facets
    .filter(
      (facet) =>
        facet.dimension === dimension &&
        (values === undefined || values.includes(facet.value ?? "")),
    )
    .reduce((sum, facet) => sum + facet.count, BigInt(0))
}

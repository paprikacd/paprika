"use client"

import { Check, ListFilter } from "lucide-react"
import { useEffect, useRef, useState } from "react"

import { NO_FILTERS, facetWords, filterCount } from "@/components/fleet/fleet-words"
import { ConsoleButton } from "@/components/ui/console-button"
import { SearchField } from "@/components/ui/search-field"
import type { FleetFacetBucket, FleetFacetDimension } from "@/lib/fleet-client"
import {
  FLEET_HEALTH_VALUES,
  FLEET_RELEASE_VALUES,
  FLEET_ROLLOUT_VALUES,
  FLEET_SOURCE_VALUES,
  FLEET_SYNC_VALUES,
  type FleetQueryPatch,
  type FleetQueryState,
} from "@/lib/fleet-query"
import { cn } from "@/lib/utils"

type ChipField = "health" | "sync" | "stages" | "sources" | "release" | "rollout"

interface FacetDimensionSpec {
  dimension: FleetFacetDimension
  field: ChipField
  title: string
  values?: readonly string[]
}

/**
 * Ordered by how often an operator reaches for them. Project and cluster are
 * deliberately absent: they are scope, and scope lives in the top bar.
 * Namespace is absent too: one entry per namespace is unbounded at fleet
 * scale, and the URL still carries `namespace=` for a deep link.
 */
const FACET_DIMENSIONS: readonly FacetDimensionSpec[] = [
  { dimension: "health", title: "Health", field: "health", values: FLEET_HEALTH_VALUES },
  { dimension: "sync", title: "Compared with Git", field: "sync", values: FLEET_SYNC_VALUES },
  { dimension: "rollout", title: "Rollout", field: "rollout", values: FLEET_ROLLOUT_VALUES },
  { dimension: "release", title: "Release", field: "release", values: FLEET_RELEASE_VALUES },
  { dimension: "stage", title: "Stage", field: "stages" },
  { dimension: "source_type", title: "Source", field: "sources", values: FLEET_SOURCE_VALUES },
]

/** Keeps a column bounded however many buckets the index reports. */
const CHIPS_PER_DIMENSION = 6

interface FacetChip {
  id: string
  field: ChipField
  value: string
  label: string
  count: bigint
  selected: boolean
}

/** Opens the filters, and says how many are on while they are out of sight. */
export function FilterButton({
  state,
  open,
  controls,
  onToggle,
}: {
  state: FleetQueryState
  open: boolean
  controls: string
  onToggle: () => void
}) {
  const active = filterCount(state)
  return (
    <ConsoleButton aria-expanded={open} aria-controls={controls} onClick={onToggle}>
      <ListFilter aria-hidden="true" strokeWidth={1.75} className="size-4" />
      Filter
      {active > 0 ? (
        <span className="text-muted-foreground tabular-nums">
          {active}
          <span className="sr-only"> on</span>
        </span>
      ) : null}
    </ConsoleButton>
  )
}

/**
 * Every filter, a column for each kind. An entry is one server-counted bucket,
 * so a value nobody has cannot appear and a count is never a guess: it is how
 * many applications picking the entry would show.
 */
export function FilterPanel({
  id,
  state,
  facets,
  onPatch,
}: {
  id?: string
  state: FleetQueryState
  facets: readonly FleetFacetBucket[]
  onPatch: (patch: FleetQueryPatch) => void
}) {
  const chips = facetChips(state, facets)
  const active = filterCount(state)

  return (
    <div
      id={id}
      role="group"
      aria-label="Filters"
      className="border-b border-rule pt-4 pb-4"
    >
      {chips.length === 0 ? (
        <p className="text-(--text-secondary)">There is nothing to filter by here.</p>
      ) : (
        <div className="grid grid-cols-2 gap-x-8 gap-y-5 md:grid-cols-3 xl:grid-cols-6">
          {FACET_DIMENSIONS.map((spec) => {
            const own = chips.filter((chip) => chip.field === spec.field)
            if (own.length === 0) return null
            return (
              <div key={spec.dimension} className="min-w-0">
                <h2 className="pb-1 font-sans text-note font-medium text-muted-foreground">
                  {spec.title}
                </h2>
                {own.map((chip) => (
                  <FilterEntry
                    key={chip.id}
                    chip={chip}
                    onToggle={() => onPatch(toggleFacet(state, chip.field, chip.value))}
                  />
                ))}
              </div>
            )
          })}
        </div>
      )}
      {active > 0 ? (
        <button
          type="button"
          onClick={() => onPatch(NO_FILTERS)}
          className="mt-3 cursor-pointer text-note font-medium text-(--text-link) hover:underline pointer-coarse:min-h-11"
        >
          Clear {active} filter{active === 1 ? "" : "s"}
        </button>
      ) : null}
    </div>
  )
}

function FilterEntry({ chip, onToggle }: { chip: FacetChip; onToggle: () => void }) {
  return (
    <button
      type="button"
      aria-pressed={chip.selected}
      aria-label={`${chip.label}, ${chip.count.toString()} applications`}
      onClick={onToggle}
      className={cn(
        "-ml-2 flex h-[30px] w-[calc(100%+1rem)] cursor-pointer items-center gap-2 rounded-[4px] px-2 text-left focus-visible:outline-2 focus-visible:-outline-offset-2 focus-visible:outline-ring pointer-coarse:h-11",
        chip.selected ? "bg-selected font-medium" : "hover:bg-inset",
      )}
    >
      <span className="min-w-0 truncate">{chip.label}</span>
      {chip.selected ? (
        <Check aria-hidden="true" strokeWidth={2} className="size-3.5 flex-none" />
      ) : null}
      <span aria-hidden className="ml-auto text-note text-muted-foreground tabular-nums">
        {chip.count.toString()}
      </span>
    </button>
  )
}

/**
 * The field keeps its own draft so typing is not interrupted by the URL
 * round-trip, and re-seeds when the query changes underneath it: the top bar
 * writes the same `q`.
 */
export function FleetSearch({
  value,
  onPatch,
  className,
}: {
  value: string
  onPatch: (patch: FleetQueryPatch) => void
  className?: string
}) {
  const [draft, setDraft] = useState(value)
  const [committed, setCommitted] = useState(value)
  const timer = useRef<number | undefined>(undefined)

  if (value !== committed) {
    setCommitted(value)
    setDraft(value)
  }

  useEffect(() => () => window.clearTimeout(timer.current), [])

  const schedule = (next: string) => {
    setDraft(next)
    window.clearTimeout(timer.current)
    timer.current = window.setTimeout(() => {
      const search = next.trim()
      if (search === value) return
      setCommitted(search)
      onPatch({ q: search })
    }, 250)
  }

  return (
    <SearchField
      label="Filter applications by name, project, cluster or revision"
      hideLabel
      value={draft}
      onChange={schedule}
      placeholder="Find by name, cluster or commit"
      className={className}
    />
  )
}

function facetChips(
  state: FleetQueryState,
  facets: readonly FleetFacetBucket[],
): FacetChip[] {
  const chips: FacetChip[] = []
  for (const spec of FACET_DIMENSIONS) {
    const selected = new Set<string>(state[spec.field] as readonly string[])
    const buckets = facets
      .filter((facet) => facet.dimension === spec.dimension)
      .map((facet) => ({ value: facet.value ?? "", facet }))
      .filter(({ value }) => value.length > 0)
      .filter(({ value }) => !spec.values || spec.values.includes(value))

    // Selected buckets always render, whatever their rank, so a filter can
    // always be switched off where it was switched on.
    const ordered = [
      ...buckets.filter(({ value }) => selected.has(value)),
      ...buckets
        .filter(({ value }) => !selected.has(value))
        .sort((left, right) => Number(right.facet.count - left.facet.count))
        .slice(0, CHIPS_PER_DIMENSION),
    ]

    for (const { value, facet } of ordered) {
      chips.push({
        id: `${spec.dimension}:${value}`,
        field: spec.field,
        value,
        label: spec.values ? facetWords(spec.dimension, value) : facet.label || value,
        count: facet.count,
        selected: selected.has(value),
      })
    }
  }
  return chips
}

function toggleFacet(
  state: FleetQueryState,
  field: ChipField,
  value: string,
): FleetQueryPatch {
  const current = state[field] as readonly string[]
  const next = current.includes(value)
    ? current.filter((entry) => entry !== value)
    : [...current, value]
  return { [field]: next } as FleetQueryPatch
}

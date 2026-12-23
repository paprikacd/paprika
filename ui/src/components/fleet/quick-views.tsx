"use client"

import { keepPreviousData, useQuery } from "@tanstack/react-query"
import { useMemo } from "react"

import {
  NO_FILTERS,
  QUICK_VIEWS,
  filterCount,
  isQuickView,
  quickViewCount,
} from "@/components/fleet/fleet-words"
import { queryApplications, type FleetFacetBucket } from "@/lib/fleet-client"
import {
  mergeFleetQuery,
  serializeFleetQuery,
  type FleetQueryPatch,
  type FleetQueryState,
} from "@/lib/fleet-query"
import { cn } from "@/lib/utils"

/**
 * The lists people come here for, each with its count. The counts say what the
 * list would hold, so they come from facets read with no filter on: the page's
 * own when nothing is filtered, and one small query of their own while the
 * page is filtered or still reading.
 */
export function QuickViews({
  state,
  facets,
  onPatch,
}: {
  state: FleetQueryState
  /** The page's facets, once they belong to this state. */
  facets: readonly FleetFacetBucket[] | undefined
  onPatch: (patch: FleetQueryPatch) => void
}) {
  const filtered = filterCount(state) > 0
  const base = useMemo(
    () =>
      mergeFleetQuery(state, {
        ...NO_FILTERS,
        view: "table",
        zoom: "",
        selected: null,
      }),
    [state],
  )
  const own = useQuery({
    queryKey: ["fleet", "quick-views", serializeFleetQuery(base).toString()],
    queryFn: async ({ signal }) =>
      (await queryApplications(base, { pageSize: 1, signal })).facets,
    staleTime: 30_000,
    placeholderData: keepPreviousData,
    retry: false,
  })
  const counted = (filtered ? undefined : facets) ?? own.data

  return (
    <div
      role="group"
      aria-label="Quick views"
      className="flex min-w-0 gap-x-6 overflow-x-auto [scrollbar-width:none]"
    >
      {QUICK_VIEWS.map((view) => {
        const active = isQuickView(state, view)
        const count = quickViewCount(view, counted)
        if (view.id !== "all" && !active && count === BigInt(0)) return null
        return (
          <button
            key={view.id}
            type="button"
            aria-pressed={active}
            onClick={() => onPatch({ ...NO_FILTERS, ...view.filter })}
            className={cn(
              "relative inline-flex h-10 flex-none cursor-pointer items-center gap-1.5 text-[15px] whitespace-nowrap focus-visible:outline-2 focus-visible:-outline-offset-2 focus-visible:outline-ring pointer-coarse:h-11",
              active
                ? "font-semibold text-foreground after:absolute after:inset-x-0 after:bottom-1 after:h-[3px] after:bg-line"
                : "font-medium text-(--text-secondary) hover:text-foreground",
            )}
          >
            {view.label}
            {count === undefined ? null : (
              <span className="font-medium text-muted-foreground tabular-nums">
                {count.toLocaleString()}
              </span>
            )}
          </button>
        )
      })}
    </div>
  )
}

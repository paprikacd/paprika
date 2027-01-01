"use client"

import { X } from "lucide-react"
import Link from "next/link"
import { usePathname, useSearchParams } from "next/navigation"
import { useCallback, useEffect, useId, useMemo, useRef, useState } from "react"

import { ApplicationTable } from "@/components/fleet/application-table"
import { AttentionQueue } from "@/components/fleet/attention-queue"
import { useDataSources, type DataSourceMap } from "@/components/fleet/data-sources"
import {
  FilterButton,
  FilterPanel,
  FleetSearch,
} from "@/components/fleet/facet-toolbar"
import { FleetMatrix } from "@/components/fleet/fleet-matrix"
import { FleetStateNotice } from "@/components/fleet/fleet-states"
import { FleetTreemap } from "@/components/fleet/fleet-treemap"
import type { GroupDimension } from "@/components/fleet/fleet-rows"
import { fleetSentence } from "@/components/fleet/fleet-words"
import { GroupSelect } from "@/components/fleet/group-select"
import { QuickViews } from "@/components/fleet/quick-views"
import { usePublishConsoleScope } from "@/components/layout/console-header"
import { ConsoleButton } from "@/components/ui/console-button"
import { Seg } from "@/components/ui/seg"
import { useConnection } from "@/lib/connection-context"
import { useRouter } from "@/lib/console-router"
import { applicationURL } from "@/lib/application-url"
import type { FleetApplicationSummary, FleetFacetBucket } from "@/lib/fleet-client"
import { prefetchApplicationDetail } from "@/lib/prefetch"
import { getBrowserQueryClient } from "@/lib/query-provider"
import {
  createFleetFocusCoordinator,
  type FleetFocusCoordinator,
  type FleetFocusTarget,
} from "@/lib/fleet-focus"
import {
  mergeFleetQuery,
  parseFleetQuery,
  reconcileFleetQuery,
  serializeFleetQuery,
  type FleetFacetAvailability,
  type FleetGroup,
  type FleetQueryPatch,
  type FleetQueryState,
  type FleetView as FleetViewName,
  type NamespacedKey,
} from "@/lib/fleet-query"
import { FLEET_REFRESH_INTERVAL_MS, useFleetRefresh } from "@/lib/fleet-refresh"
import { useFleetData, type FleetPresentationData } from "@/lib/use-fleet-data"
import { LineRule } from "@/components/line/line-link"
import { PageHead } from "@/components/line/page-head"

const canvasPresentations: readonly FleetViewName[] = ["treemap", "matrix"]

/**
 * The accessible names are spelled out because a lone "Treemap" does not say
 * what the control does. `e2e/fleet-scale.spec.ts` also drives the fleet by
 * these names, so they are part of the contract.
 */
const VIEW_OPTIONS: readonly {
  value: FleetViewName
  label: string
  ariaLabel: string
}[] = [
  { value: "table", label: "Table", ariaLabel: "Show Table view" },
  { value: "queue", label: "Queue", ariaLabel: "Show Queue view" },
  { value: "treemap", label: "Treemap", ariaLabel: "Show Treemap view" },
  { value: "matrix", label: "Matrix", ariaLabel: "Show Matrix view" },
]

/** The matrix draws stage rows once the grouping is already a cluster axis. */
function rowsForGroup(group: FleetGroup): FleetGroup {
  return group === "cluster" || group === "stage" ? "stage" : group
}

export function FleetView() {
  const router = useRouter()
  const pathname = usePathname()
  const searchParams = useSearchParams()
  const rawQuery = searchParams.toString()
  const parsed = useMemo(() => parseFleetQuery(rawQuery), [rawQuery])
  const fleet = useFleetData(parsed.state)
  const { sources } = useDataSources()
  const { reportRequestOutcome } = useConnection()
  const [focusMessage, setFocusMessage] = useState("")
  const [queryNotice, setQueryNotice] = useState("")
  // `group` is a URL enum with no "none" member, so whether the table groups at
  // all is a view preference held here. A link that names a group turns it on.
  const [grouped, setGrouped] = useState(() => searchParams.has("group"))
  const [filtering, setFiltering] = useState(false)
  const filtersId = useId()
  const headingRef = useRef<HTMLHeadingElement>(null)
  const lastCanonicalReplace = useRef("")
  const treemapTargets = useRef(new Map<string, HTMLElement>())
  const [focusCoordinator] = useState(() =>
    createFleetFocusCoordinator({ announce: setFocusMessage }),
  )

  useFleetRefresh(fleet.refresh, {
    onRequestOutcome: reportRequestOutcome,
    refreshOnMount: false,
  })

  useEffect(() => {
    if (fleet.status === "loading" || fleet.status === "stale") return
    reportRequestOutcome(
      fleet.status === "ready" ||
        fleet.status === "empty" ||
        fleet.status === "partial",
    )
  }, [fleet.status, reportRequestOutcome])

  const replaceState = useCallback(
    (state: FleetQueryState) => {
      const query = serializeFleetQuery(state).toString()
      router.replace(query ? `${pathname}?${query}` : pathname, { scroll: false })
    },
    [pathname, router],
  )

  const patchState = useCallback(
    (patch: FleetQueryPatch) => {
      replaceState(mergeFleetQuery(parsed.state, patch))
    },
    [parsed.state, replaceState],
  )

  const hasSettledData =
    fleet.currentData !== undefined &&
    (fleet.status === "ready" || fleet.status === "empty" || fleet.status === "partial")
  const fleetReadyTotal =
    hasSettledData && fleet.currentData
      ? presentationTotal(fleet.currentData).toString()
      : undefined
  const settledFacets = useMemo(
    () => (hasSettledData ? presentationFacets(fleet.currentData) : undefined),
    [fleet.currentData, hasSettledData],
  )
  const availability = useMemo(
    () => (settledFacets ? facetAvailability(settledFacets) : {}),
    [settledFacets],
  )
  const reconciliation = useMemo(
    () => reconcileFleetQuery(parsed.state, availability),
    [availability, parsed.state],
  )
  const derivedQueryNotice = useMemo(
    () =>
      [...parsed.notices, ...reconciliation.notices]
        .map((notice) => notice.message)
        .join(" "),
    [parsed.notices, reconciliation.notices],
  )

  useEffect(() => {
    if (!derivedQueryNotice) return
    // The notice explains an automatic URL correction and must survive the
    // resulting navigation until the operator explicitly dismisses it.
    // eslint-disable-next-line react-hooks/set-state-in-effect
    setQueryNotice((current) =>
      current === derivedQueryNotice ? current : derivedQueryNotice,
    )
  }, [derivedQueryNotice])

  useEffect(() => {
    const canonical = serializeFleetQuery(reconciliation.state).toString()
    if (canonical === rawQuery) {
      lastCanonicalReplace.current = ""
      return
    }
    const replacementKey = `${rawQuery}\n${canonical}`
    if (lastCanonicalReplace.current === replacementKey) return
    lastCanonicalReplace.current = replacementKey
    replaceState(reconciliation.state)
  }, [rawQuery, reconciliation, replaceState])

  const getResultsHeadingTarget = useCallback(
    (): FleetFocusTarget | null => headingRef.current,
    [],
  )

  useEffect(() => {
    const cleanups = canvasPresentations.map((presentation) =>
      focusCoordinator.registerAdapter(presentation, {
        resolveApplicationTarget: (identity) =>
          presentation === "treemap"
            ? treemapTargets.current.get(identityKey(identity)) ?? null
            : null,
        resolveResultsHeadingTarget: getResultsHeadingTarget,
      }),
    )
    return () => cleanups.forEach((cleanup) => cleanup())
  }, [focusCoordinator, getResultsHeadingTarget])

  useEffect(() => {
    void focusCoordinator.activatePresentation(parsed.state.view)
  }, [focusCoordinator, parsed.state.view])

  const focusedApplications = useMemo(() => {
    if (fleet.currentData?.kind !== "applications") return undefined
    return fleet.currentData.applications
      .map((application) => application.identity)
      .filter((identity): identity is NamespacedKey => Boolean(identity))
  }, [fleet.currentData])

  useEffect(() => {
    if (focusedApplications) void focusCoordinator.updateResults(focusedApplications)
  }, [focusCoordinator, focusedApplications])

  const warmApplication = useCallback(
    (identity: NamespacedKey) => {
      let seedSummary: FleetApplicationSummary | undefined
      let indexGeneration: bigint | undefined
      if (fleet.displayData?.kind === "applications") {
        seedSummary = fleet.displayData.applications.find(
          (app) =>
            app.identity?.namespace === identity.namespace &&
            app.identity.name === identity.name,
        )
        indexGeneration = fleet.displayData.indexGeneration
      }
      prefetchApplicationDetail(
        getBrowserQueryClient(),
        identity.namespace,
        identity.name,
        { seedSummary, indexGeneration },
      )
    },
    [fleet.displayData],
  )

  const selectApplication = useCallback(
    (identity: NamespacedKey) => {
      warmApplication(identity)
      router.push(applicationURL(identity))
    },
    [router, warmApplication],
  )
  const trackApplicationFocus = useCallback(
    (identity: NamespacedKey | null) => {
      if (identity) warmApplication(identity)
      focusCoordinator.trackFocusedApplication(identity)
    },
    [focusCoordinator, warmApplication],
  )
  const registerTreemapTarget = useCallback(
    (identity: NamespacedKey, target: HTMLElement | null) => {
      const key = identityKey(identity)
      if (target) treemapTargets.current.set(key, target)
      else treemapTargets.current.delete(key)
    },
    [],
  )

  // Freshness is recorded when a settled result arrives, so the console header
  // reports the age of real data rather than the age of the component.
  const settledData = hasSettledData ? fleet.currentData : undefined
  const [refreshedAt, setRefreshedAt] = useState<number>()
  useEffect(() => {
    if (!settledData) return
    // Synchronising with the wall clock, which React cannot derive. The fleet
    // hook does not surface react-query's `dataUpdatedAt`; once it does, this
    // becomes a plain read.
    // eslint-disable-next-line react-hooks/set-state-in-effect
    setRefreshedAt(Date.now())
  }, [settledData])

  const displayFacets = useMemo(
    () => presentationFacets(fleet.displayData),
    [fleet.displayData],
  )
  usePublishConsoleScope({
    facets: displayFacets as FleetFacetBucket[],
    indexGeneration: fleet.displayData
      ? presentationGeneration(fleet.displayData)
      : undefined,
    refreshedAt,
    isRefreshing: fleet.status === "loading" || fleet.status === "stale",
    intervalMs: FLEET_REFRESH_INTERVAL_MS,
  })

  const { view } = parsed.state
  const group: GroupDimension =
    view === "table" && !grouped ? "none" : parsed.state.group
  const loaded =
    fleet.displayData?.kind === "applications"
      ? fleet.displayData.applications.length
      : undefined
  const total = fleet.displayData ? presentationTotal(fleet.displayData) : undefined
  const say =
    total === undefined
      ? undefined
      : fleetSentence({ total, loaded, facets: displayFacets, state: parsed.state })

  return (
    <section
      aria-labelledby="applications-title"
      aria-busy={fleet.status === "loading" || fleet.status === "stale"}
      data-fleet-ready={fleetReadyTotal}
      className="min-w-0 bg-background"
    >
      <PageHead
        title="Applications"
        titleProps={{ ref: headingRef, id: "applications-title", tabIndex: -1 }}
        say={say}
        line={false}
        actions={
          <>
            <FleetSearch
              value={parsed.state.q}
              onPatch={patchState}
              className="w-full sm:w-62"
            />
            <FilterButton
              state={parsed.state}
              open={filtering}
              controls={filtersId}
              onToggle={() => setFiltering((current) => !current)}
            />
            <GroupSelect
              view={view}
              group={group}
              rows={parsed.state.rows}
              onChange={(next) => {
                setGrouped(next !== "none")
                if (next !== "none") {
                  patchState({ group: next, rows: rowsForGroup(next) })
                }
              }}
            />
          </>
        }
      />

      <div className="mt-3 mb-1.5 flex flex-wrap items-center justify-between gap-x-6 gap-y-2">
        <QuickViews
          state={parsed.state}
          facets={settledFacets}
          onPatch={patchState}
        />
        <span data-preserve-fleet-focus="true" className="max-w-full">
          <Seg
            label="View"
            options={VIEW_OPTIONS}
            value={view}
            onValueChange={(next) => patchState({ view: next })}
          />
        </span>
      </div>
      <LineRule />

      {filtering ? (
        <FilterPanel
          id={filtersId}
          state={parsed.state}
          facets={displayFacets}
          onPatch={patchState}
        />
      ) : null}

      {queryNotice ? (
        <div
          role="status"
          aria-label="Fleet query notice"
          aria-live="polite"
          className="flex items-center justify-between gap-3 border-b border-rule text-status-degraded-text"
        >
          <span className="py-2">{queryNotice}</span>
          <button
            type="button"
            aria-label="Dismiss fleet query notice"
            onClick={() => setQueryNotice("")}
            className="flex min-h-11 min-w-11 shrink-0 cursor-pointer items-center justify-center self-stretch rounded-[4px] hover:bg-inset"
          >
            <X aria-hidden="true" className="size-4" />
          </button>
        </div>
      ) : null}

      <FleetStateNotice status={fleet.status} />

      {fleet.displayData ? (
        <FleetPresentation
          data={fleet.displayData}
          group={group}
          sources={sources}
          now={refreshedAt}
          onSelectApplication={selectApplication}
          onFocusedApplication={trackApplicationFocus}
          state={parsed.state}
          onPatch={patchState}
          focusCoordinator={focusCoordinator}
          getResultsHeadingTarget={getResultsHeadingTarget}
          registerTreemapTarget={registerTreemapTarget}
        />
      ) : null}

      <FleetFooter
        loaded={loaded}
        total={total}
        hasMore={fleet.hasMore}
        isLoadingMore={fleet.isLoadingMore}
        onLoadMore={fleet.loadMore}
        opensInPlace={view === "table" && loaded !== undefined}
      />

      {focusMessage ? (
        <p
          role="status"
          aria-label="Fleet focus updates"
          aria-live="assertive"
          aria-atomic="true"
          className="sr-only"
        >
          {focusMessage}
        </p>
      ) : null}
    </section>
  )
}

/**
 * One line under every presentation: what is loaded against what the index
 * holds, and the way to the rest and to the pages next door.
 */
function FleetFooter({
  loaded,
  total,
  hasMore,
  isLoadingMore,
  onLoadMore,
  opensInPlace,
}: {
  loaded: number | undefined
  total: bigint | undefined
  hasMore: boolean
  isLoadingMore: boolean
  onLoadMore: () => void | Promise<void>
  opensInPlace: boolean
}) {
  return (
    <div
      data-testid="fleet-load-more-sentinel"
      className="flex flex-wrap items-center gap-x-5 gap-y-2 border-t border-rule pt-3 text-note text-muted-foreground"
    >
      <p className="tabular-nums">
        {total === undefined
          ? "Waiting for the fleet index"
          : loaded === undefined
            ? `${total.toString()} indexed`
            : `${loaded.toLocaleString()} loaded / ${total.toString()} indexed`}
        {!opensInPlace ? null : (
          <span className="max-md:hidden">
            . On a row, the right arrow opens it in place.
          </span>
        )}
      </p>
      {loaded !== undefined && hasMore ? (
        <ConsoleButton
          disabled={isLoadingMore}
          onClick={() => void onLoadMore()}
          aria-label="Load 100 more applications"
          className="h-[30px] px-3 text-note"
        >
          {isLoadingMore ? "Loading the next 100" : "Load the next 100"}
        </ConsoleButton>
      ) : null}
      <span className="flex gap-5 sm:ml-auto">
        <Link href="/dashboard/applicationsets/">Application sets</Link>
        <Link href="/dashboard/map/">Fleet map</Link>
      </span>
    </div>
  )
}

function FleetPresentation({
  data,
  group,
  sources,
  now,
  onSelectApplication,
  onFocusedApplication,
  state,
  onPatch,
  focusCoordinator,
  getResultsHeadingTarget,
  registerTreemapTarget,
}: {
  data: FleetPresentationData
  group: GroupDimension
  sources: DataSourceMap | undefined
  now: number | undefined
  onSelectApplication: (identity: NamespacedKey) => void
  onFocusedApplication: (identity: NamespacedKey | null) => void
  state: FleetQueryState
  onPatch: (patch: FleetQueryPatch) => void
  focusCoordinator: FleetFocusCoordinator
  getResultsHeadingTarget: () => FleetFocusTarget | null
  registerTreemapTarget: (identity: NamespacedKey, target: HTMLElement | null) => void
}) {
  switch (data.kind) {
    case "applications": {
      const props = {
        applications: data.applications,
        total: data.total,
        onSelectApplication,
        onFocusedApplication,
        focusCoordinator,
        getResultsHeadingTarget,
        sources,
        now,
      }
      return data.view === "queue" ? (
        <AttentionQueue {...props} />
      ) : (
        <ApplicationTable {...props} group={group} />
      )
    }
    case "map":
      return (
        <FleetTreemap
          result={data.result}
          zoom={state.zoom}
          size={state.size}
          selected={state.selected}
          onZoomChange={(zoom) => onPatch({ zoom })}
          onSelectApplication={onSelectApplication}
          onFocusedApplication={onFocusedApplication}
          registerTarget={registerTreemapTarget}
        />
      )
    case "matrix":
      return (
        <FleetMatrix
          result={data.result}
          meta={`${data.result.total.toLocaleString()} applications, index ${data.result.indexGeneration.toString()}`}
        />
      )
  }
}

function facetAvailability(facets: readonly FleetFacetBucket[]): FleetFacetAvailability {
  const objects = (dimension: "project" | "cluster") =>
    uniqueObjects(
      facets
        .filter((facet) => facet.dimension === dimension)
        .map((facet) => facet.object)
        .filter((value): value is NamespacedKey => Boolean(value)),
    )
  const values = (dimension: FleetFacetBucket["dimension"]) =>
    [
      ...new Set(
        facets
          .filter((facet) => facet.dimension === dimension)
          .map((facet) => facet.value)
          .filter((value): value is string => Boolean(value)),
      ),
    ]

  return {
    projects: objects("project"),
    clusters: objects("cluster"),
    stages: values("stage"),
    namespaces: values("namespace"),
    health: values("health") as FleetFacetAvailability["health"],
    sync: values("sync") as FleetFacetAvailability["sync"],
    release: values("release") as FleetFacetAvailability["release"],
    rollout: values("rollout") as FleetFacetAvailability["rollout"],
    sources: values("source_type") as FleetFacetAvailability["sources"],
  }
}

function presentationFacets(
  data: FleetPresentationData | undefined,
): readonly FleetFacetBucket[] {
  if (!data) return []
  return data.kind === "applications" ? data.facets : data.result.facets
}

function presentationTotal(data: FleetPresentationData): bigint {
  return data.kind === "applications" ? data.total : data.result.total
}

function presentationGeneration(data: FleetPresentationData): bigint {
  return data.kind === "applications"
    ? data.indexGeneration
    : data.result.indexGeneration
}

function uniqueObjects(values: readonly NamespacedKey[]): NamespacedKey[] {
  const unique = new Map<string, NamespacedKey>()
  values.forEach((value) => unique.set(identityKey(value), { ...value }))
  return [...unique.values()]
}

function identityKey(identity: NamespacedKey): string {
  return `${identity.namespace}/${identity.name}`
}

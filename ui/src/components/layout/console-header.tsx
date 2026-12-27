"use client"

import { Popover } from "@base-ui/react/popover"
import { Select } from "@base-ui/react/select"
import { ChevronDown } from "lucide-react"
import { usePathname, useSearchParams } from "next/navigation"
import {
  createContext,
  useContext,
  useEffect,
  useMemo,
  useRef,
  useState,
  type ReactNode,
} from "react"

import { AlertsBell } from "@/components/layout/alerts-bell"
import { ConsoleCommand } from "@/components/layout/console-command"
import { navigationPosition } from "@/components/layout/navigation"
import { usePublishedCrumbs } from "@/components/layout/page-crumbs"
import { ThemeToggle } from "@/components/layout/theme-toggle"
import {
  BreadcrumbTrail,
  type BreadcrumbTrailItem,
} from "@/components/ui/breadcrumb-trail"
import { SearchField } from "@/components/ui/search-field"
import { Tooltip } from "@/components/ui/tooltip"
import { useConnection } from "@/lib/connection-context"
import { useRouter } from "@/lib/console-router"
import type {
  FleetFacetBucket,
  FleetFacetDimension,
} from "@/lib/fleet-client"
import {
  mergeFleetQuery,
  parseFleetQuery,
  serializeFleetQueryPreserving,
  type FleetQueryPatch,
  type FleetQueryState,
} from "@/lib/fleet-query"
import { cn } from "@/lib/utils"

/**
 * Pages know the fleet-wide facet counts and the index generation; the header
 * lives above them in the shell. This lets a page publish what it has learned
 * so the scope bar can show real option counts instead of a bare list.
 */
export interface ConsoleScopeSignals {
  facets?: FleetFacetBucket[]
  indexGeneration?: bigint
  /** Epoch ms of the last successful fetch. */
  refreshedAt?: number
  isRefreshing?: boolean
  /** Poll cadence in ms for the active view. */
  intervalMs?: number
}

const ScopeSignalsContext = createContext<{
  signals: ConsoleScopeSignals
  publish: (signals: ConsoleScopeSignals) => void
}>({ signals: {}, publish: () => {} })

export function ConsoleScopeProvider({ children }: { children: ReactNode }) {
  const [signals, setSignals] = useState<ConsoleScopeSignals>({})
  const value = useMemo(
    () => ({ signals, publish: setSignals }),
    [signals]
  )
  return (
    <ScopeSignalsContext.Provider value={value}>
      {children}
    </ScopeSignalsContext.Provider>
  )
}

/** Called by a page once its fleet query resolves. */
export function usePublishConsoleScope(signals: ConsoleScopeSignals) {
  const { publish } = useContext(ScopeSignalsContext)
  const {
    facets,
    indexGeneration,
    refreshedAt,
    isRefreshing,
    intervalMs,
  } = signals
  useEffect(() => {
    publish({ facets, indexGeneration, refreshedAt, isRefreshing, intervalMs })
  }, [publish, facets, indexGeneration, refreshedAt, isRefreshing, intervalMs])
}

const SCOPES = [
  {
    key: "project" as const,
    label: "Project",
    dimension: "project" as const,
  },
  {
    key: "cluster" as const,
    label: "Cluster",
    dimension: "cluster" as const,
  },
  {
    key: "stage" as const,
    label: "Stage",
    dimension: "stage" as const,
  },
]

// Sentinel for the unscoped option. Select needs a non-empty value, and
// this cannot collide with a "namespace/name" key or a stage label.
const ALL = "__all__"

/** Matches the facet toolbar, so the two search affordances feel the same. */
const SEARCH_DEBOUNCE_MS = 250

export function ConsoleHeader() {
  const router = useRouter()
  const pathname = usePathname()
  const searchParams = useSearchParams()
  const { signals } = useContext(ScopeSignalsContext)
  const crumbs = usePublishedCrumbs()
  // Insights asks its own sources at its own pace, by dashboard: neither the fleet's scope nor its polling is about it,
  // and both would write over names its address uses.
  const fleetPage = navigationPosition(pathname).item?.label !== "Insights"
  const workloadSearchInInventory = pathname.replace(/\/$/, "") === "/dashboard/workloads"

  const raw = searchParams.toString()
  const state = useMemo(() => parseFleetQuery(raw).state, [raw])

  const apply = (patch: FleetQueryPatch) => {
    // Preserve parameters this header does not own — detail routes are keyed
    // by `?namespace=&name=`, and dropping `name` would navigate the operator
    // off the object they were looking at.
    const next = serializeFleetQueryPreserving(
      mergeFleetQuery(state, patch),
      raw,
    )
    const query = next.toString()
    router.replace(query ? `${pathname}?${query}` : pathname, { scroll: false })
  }

  // Typing must not put a history entry and a refetch on every keystroke.
  // 250ms matches the debounce the facet toolbar uses.
  const searchTimer = useRef<number | undefined>(undefined)
  useEffect(() => () => window.clearTimeout(searchTimer.current), [])
  const applySearch = (q: string) => {
    window.clearTimeout(searchTimer.current)
    searchTimer.current = window.setTimeout(() => apply({ q }), SEARCH_DEBOUNCE_MS)
  }

  const selection = scopeSelection(state)
  const anyScope = SCOPES.some((scope) => selection[scope.key] !== ALL)

  return (
    <header className="sticky top-14 z-30 flex min-h-12 items-center gap-1 bg-background px-4 lg:top-0 lg:h-header lg:pr-8 lg:pl-10">
      <BreadcrumbTrail
        items={trail(pathname, raw, crumbs)}
        className="mr-auto min-w-0"
      />
      {fleetPage ? <FreshnessIndicator signals={signals} /> : null}
      {fleetPage ? (
      <Popover.Root>
        <Popover.Trigger
          aria-label={`Fleet scope, ${anyScope ? scopeSummary(selection) : "all projects"}`}
          className="inline-flex h-9 max-w-[16rem] flex-none cursor-pointer items-center gap-2 rounded-[4px] px-3.5 max-sm:max-w-[7.75rem] max-sm:gap-1 max-sm:px-2 font-medium hover:bg-inset data-[popup-open]:bg-inset pointer-coarse:h-11"
        >
          <span className="truncate">
            {anyScope ? scopeSummary(selection) : "All projects"}
          </span>
          <ChevronDown className="size-4 flex-none" strokeWidth={1.75} aria-hidden="true" />
        </Popover.Trigger>
        <Popover.Portal>
          <Popover.Positioner align="end" sideOffset={6} className="z-[70]">
            <Popover.Popup
              aria-label="Fleet scope"
              className="grid w-[300px] gap-3.5 rounded-[6px] border border-rule bg-popover p-4 shadow-popover outline-none"
            >
              <p className="text-note text-muted-foreground">
                What you pick here holds on every page.
              </p>
              {SCOPES.map((scope) => (
                <ScopeSelect
                  key={scope.key}
                  label={scope.label}
                  value={selection[scope.key]}
                  options={facetOptions(signals.facets, scope.dimension)}
                  onChange={(value) => apply(scopePatch(scope.key, value))}
                />
              ))}
              {workloadSearchInInventory ? null : (
                <SearchField
                  hideLabel
                  label="Search applications, resources, revisions and runs"
                  defaultValue={state.q}
                  onChange={applySearch}
                  placeholder="Name, revision or run"
                />
              )}
              {anyScope ? (
                <button
                  type="button"
                  onClick={() => apply({ projects: [], clusters: [], stages: [] })}
                  className="cursor-pointer justify-self-start font-medium text-(--text-link) hover:underline"
                >
                  Clear, show everything
                </button>
              ) : null}
            </Popover.Popup>
          </Popover.Positioner>
        </Popover.Portal>
      </Popover.Root>
      ) : null}
      <ConsoleCommand />
      <ThemeToggle />
      <AlertsBell />
    </header>
  )
}

/** Overview, then the menu's stop, then whatever the page adds. */
function trail(
  pathname: string,
  search: string,
  crumbs: readonly BreadcrumbTrailItem[],
): BreadcrumbTrailItem[] {
  const { item, stop } = navigationPosition(pathname, search)
  const items: BreadcrumbTrailItem[] = [{ label: "Overview", href: "/dashboard/" }]
  if (item && item.href !== "/dashboard/") {
    items.push({ label: item.label, href: item.href })
  }
  // The first smaller stop is the item itself under another name.
  if (stop && stop.href !== item?.href) {
    items.push({ label: stop.label, href: stop.href })
  }
  return [...items, ...crumbs]
}

/**
 * The design shows `live · 12s` beside a pulsing dot. The console has no push
 * channel — it polls — so this reports the real cadence and the age of the
 * last successful fetch rather than implying a live stream.
 */
function FreshnessIndicator({ signals }: { signals: ConsoleScopeSignals }) {
  const { refreshedAt, isRefreshing, intervalMs, indexGeneration } = signals
  const [now, setNow] = useState(() => Date.now())

  useEffect(() => {
    const timer = setInterval(() => setNow(Date.now()), 1000)
    return () => clearInterval(timer)
  }, [])

  const { online, streamStatus } = useConnection()
  const age = refreshedAt ? Math.max(0, Math.round((now - refreshedAt) / 1000)) : null
  const cadence = intervalMs ? `${Math.round(intervalMs / 1000)}s` : null

  const detail = [
    !online
      ? "Browser is offline; live updates and polling are paused."
      : streamStatus === "live"
        ? "Authorized live fleet stream connected."
        : streamStatus === "reconnecting"
          ? "Reconnecting live fleet stream; bounded polling remains active."
          : cadence
            ? `The console polls every ${cadence}.`
            : "The console polls on demand.",
    age === null
      ? "No refresh has completed yet."
      : `Last successful refresh ${formatAge(age)} ago.`,
    indexGeneration !== undefined
      ? `Index generation ${indexGeneration.toString()}.`
      : null,
  ]
    .filter(Boolean)
    .join(" ")

  const statusLabel = !online
    ? "offline"
    : isRefreshing
      ? "refreshing"
      : streamStatus === "live"
        ? "live"
        : streamStatus === "reconnecting"
          ? "reconnecting"
          : age === null
            ? cadence
              ? `polling · ${cadence}`
              : "polling"
            : `polled ${formatAge(age)} ago`

  return (
    <Tooltip content={detail}>
      <span
        tabIndex={0}
        className="hidden items-center gap-[7px] rounded-[4px] px-2 text-note whitespace-nowrap text-muted-foreground sm:inline-flex"
      >
        <span
          className={cn(
            "size-[7px] rounded-full",
            !online
              ? "bg-status-degraded-text"
              : streamStatus === "live"
                ? "bg-status-healthy-line"
                : "bg-ahead",
            (isRefreshing || streamStatus === "live") && "motion-safe:animate-[var(--animate-blip)]"
          )}
          aria-hidden="true"
        />
        {statusLabel}
      </span>
    </Tooltip>
  )
}

function formatAge(seconds: number): string {
  if (seconds < 60) return `${seconds}s`
  const minutes = Math.floor(seconds / 60)
  if (minutes < 60) return `${minutes}m`
  return `${Math.floor(minutes / 60)}h`
}

function ScopeSelect({
  label,
  value,
  options,
  onChange,
}: {
  label: string
  value: string
  options: { value: string; label: string; count?: bigint }[]
  onChange: (value: string) => void
}) {
  const all = [{ value: ALL, label: "All" }, ...options]
  const current = all.find((option) => option.value === value)

  return (
    <Select.Root
      value={value}
      onValueChange={(next) => onChange(next ?? ALL)}
    >
      <div className="grid gap-1.5">
        <Select.Label className="text-note font-medium">{label}</Select.Label>
        <Select.Trigger className="flex h-9 min-w-0 cursor-pointer items-center gap-2 rounded-[4px] border border-input bg-card px-3 hover:bg-inset data-[popup-open]:bg-inset pointer-coarse:h-11">
          <span className="min-w-0 flex-1 truncate text-left">
            {current?.label ?? "All"}
          </span>
          <Select.Icon>
            <ChevronDown className="size-4 text-muted-foreground" strokeWidth={1.75} aria-hidden="true" />
          </Select.Icon>
        </Select.Trigger>
      </div>
      <Select.Portal>
        <Select.Positioner align="start" sideOffset={4} alignItemWithTrigger={false} className="z-[80]">
          <Select.Popup className="max-h-80 min-w-[var(--anchor-width)] overflow-y-auto rounded-[6px] border border-rule bg-popover p-1.5 shadow-dropdown">
            {all.map((option) => (
              <Select.Item
                key={option.value}
                value={option.value}
                className="flex cursor-pointer items-center justify-between gap-4 rounded-[4px] px-2.5 py-1.5 data-[highlighted]:bg-inset data-[selected]:font-semibold"
              >
                <Select.ItemText>{option.label}</Select.ItemText>
                {option.count !== undefined ? (
                  <span className="text-note font-normal text-muted-foreground tabular-nums">
                    {option.count.toString()}
                  </span>
                ) : null}
              </Select.Item>
            ))}
          </Select.Popup>
        </Select.Positioner>
      </Select.Portal>
    </Select.Root>
  )
}

function facetOptions(
  facets: FleetFacetBucket[] | undefined,
  dimension: FleetFacetDimension
) {
  return (facets ?? [])
    .filter((bucket) => bucket.dimension === dimension)
    .map((bucket) => ({
      value: bucket.object
        ? `${bucket.object.namespace}/${bucket.object.name}`
        : (bucket.value ?? bucket.label),
      label: bucket.label,
      count: bucket.count,
    }))
}

function scopeSelection(state: FleetQueryState): Record<string, string> {
  return {
    project: state.projects[0]
      ? `${state.projects[0].namespace}/${state.projects[0].name}`
      : ALL,
    cluster: state.clusters[0]
      ? `${state.clusters[0].namespace}/${state.clusters[0].name}`
      : ALL,
    stage: state.stages[0] ?? ALL,
  }
}

function scopePatch(key: string, value: string): FleetQueryPatch {
  if (key === "stage") {
    return { stages: value === ALL ? [] : [value] }
  }
  const objects =
    value === ALL
      ? []
      : [
          {
            namespace: value.split("/")[0] ?? "",
            name: value.split("/").slice(1).join("/"),
          },
        ]
  return key === "project" ? { projects: objects } : { clusters: objects }
}

function scopeSummary(selection: Record<string, string>): string {
  const parts = SCOPES.filter((scope) => selection[scope.key] !== ALL).map(
    (scope) => {
      const raw = selection[scope.key]
      return raw.includes("/") ? raw.split("/").slice(1).join("/") : raw
    }
  )
  return parts.join(" · ")
}

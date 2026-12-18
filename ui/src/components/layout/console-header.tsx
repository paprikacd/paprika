"use client"

import { Select } from "@base-ui/react/select"
import { ChevronDown, SlidersHorizontal } from "lucide-react"
import { usePathname, useRouter, useSearchParams } from "next/navigation"
import {
  createContext,
  useContext,
  useEffect,
  useMemo,
  useRef,
  useState,
  type ReactNode,
} from "react"

import { ConsoleCommand } from "@/components/layout/console-command"
import { SearchField } from "@/components/ui/search-field"
import { Tooltip } from "@/components/ui/tooltip"
import { useConnection } from "@/lib/connection-context"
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
  const [scopeOpen, setScopeOpen] = useState(false)
  const scopeToggle = useRef<HTMLButtonElement>(null)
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
    <header className="sticky top-14 z-30 flex flex-wrap items-center border-b border-rule bg-card sm:min-h-header sm:flex-nowrap lg:top-0">
      <button
        ref={scopeToggle} type="button" aria-expanded={scopeOpen} aria-controls="console-scope-filters"
        onClick={() => setScopeOpen(open => !open)}
        className="inline-flex min-h-11 items-center gap-2 px-3 text-sm font-semibold text-steel-800 sm:hidden"
      >
        <SlidersHorizontal size={15} aria-hidden />Fleet scope{anyScope && <span aria-label="Active filters"> · filtered</span>}
      </button>
      <div
        id="console-scope-filters"
        className={cn("order-last min-w-0 basis-full flex-wrap items-stretch gap-y-1 border-t border-rule bg-card sm:order-none sm:flex sm:min-h-header sm:flex-1 sm:basis-auto sm:flex-nowrap sm:border-t-0",
          scopeOpen ? "flex" : "hidden")}
        onKeyDown={event => {
          if (event.key === "Escape" && scopeOpen && !event.defaultPrevented) {
            setScopeOpen(false)
            scopeToggle.current?.focus()
          }
        }}
      >
        {SCOPES.map((scope) => (
          <ScopeSelect
            key={scope.key}
            label={scope.label}
            value={selection[scope.key]}
            options={facetOptions(signals.facets, scope.dimension)}
            onChange={(value) => apply(scopePatch(scope.key, value))}
          />
        ))}

        {anyScope ? (
          <button
            type="button"
            onClick={() =>
              apply({ projects: [], clusters: [], stages: [] })
            }
            className="flex min-h-11 min-w-0 max-w-full items-center gap-1.5 overflow-hidden border-r border-rule px-3 text-note text-ellipsis whitespace-nowrap sm:min-h-header sm:max-w-48 text-steel-700 hover:bg-foreground/[0.04]"
          >
            {scopeSummary(selection)} · clear
          </button>
        ) : null}

        {!workloadSearchInInventory && <SearchField
          variant="bar"
          hideLabel
          label="Search applications, resources, revisions and runs"
          defaultValue={state.q}
          onChange={applySearch}
          placeholder="Search apps, resources, revisions, runs…"
          className="flex min-h-11 min-w-0 basis-full items-stretch px-3.5 sm:min-h-0 sm:flex-1 sm:basis-auto"
        />}
      </div>
      <div className="ml-auto flex flex-none items-center border-l border-rule px-2 sm:min-h-header">
        <ConsoleCommand />
      </div>

      <FreshnessIndicator signals={signals} />
    </header>
  )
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
    <div className="flex items-center gap-3 border-l border-rule px-3.5">
      <span className="inline-flex items-center gap-1.5">
        <span
          className={cn(
            "size-1.5",
            !online
              ? "bg-status-degraded-text"
              : streamStatus === "live"
                ? "bg-status-healthy-text"
                : "bg-primary",
            (isRefreshing || streamStatus === "live") && "motion-safe:animate-[var(--animate-blip)]"
          )}
          aria-hidden="true"
        />
        <Tooltip content={detail}>
          <span
            tabIndex={0}
            className="font-mono text-meta text-muted-foreground focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring"
          >
            {statusLabel}
          </span>
        </Tooltip>
      </span>
      {indexGeneration !== undefined ? (
        <span className="font-mono text-meta text-neutral-600">
          gen {indexGeneration.toString()}
        </span>
      ) : null}
    </div>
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
      <Select.Trigger className="flex min-h-11 min-w-0 max-w-full flex-1 items-center gap-1.5 border-r border-rule px-2.5 sm:min-h-header sm:max-w-48 sm:flex-initial sm:gap-2 sm:px-3 hover:bg-foreground/[0.04] data-[popup-open]:bg-inset">
        <span className="font-mono text-kicker tracking-[0.12em] text-neutral-600 uppercase">
          {label}
        </span>
        <span className="min-w-0 truncate font-cond text-label font-semibold tracking-[0.02em]">
          {current?.label ?? "All"}
        </span>
        <Select.Icon>
          <ChevronDown
            className="size-3 text-neutral-600"
            strokeWidth={1.5}
            aria-hidden="true"
          />
        </Select.Icon>
      </Select.Trigger>
      <Select.Portal>
        <Select.Positioner align="start" sideOffset={0}>
          <Select.Popup className="z-[80] max-h-80 min-w-[220px] overflow-y-auto border border-rule-strong bg-card shadow-dropdown">
            {all.map((option) => (
              <Select.Item
                key={option.value}
                value={option.value}
                className="flex cursor-pointer items-center justify-between gap-4 px-3 py-1.5 text-console data-[highlighted]:bg-inset data-[selected]:bg-selected"
              >
                <Select.ItemText>{option.label}</Select.ItemText>
                {option.count !== undefined ? (
                  <span className="font-mono text-meta text-neutral-600">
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

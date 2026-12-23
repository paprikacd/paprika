"use client"

import Link from "next/link"
import { usePathname, useSearchParams } from "next/navigation"
import { ListFilter } from "lucide-react"
import { Suspense, useCallback, useId, useMemo, useState } from "react"

import {
  DataClass,
  type Pipeline,
  type PipelineRunSummary,
} from "@/gen/paprika/v1/api_pb"
import { ViewTabs } from "@/components/dashboard/view-tabs"
import { LineRule } from "@/components/line/line-link"
import { LineState } from "@/components/line/line-state"
import { PageHead, PageLoading } from "@/components/line/page-head"
import { ConsoleButton, consoleButtonClass } from "@/components/ui/console-button"
import { SearchField } from "@/components/ui/search-field"
import { usePublishConsoleScope } from "@/components/layout/console-header"
import { useConnection } from "@/lib/connection-context"
import { useRouter } from "@/lib/console-router"
import { parseFleetQuery } from "@/lib/fleet-query"
import { FLEET_REFRESH_INTERVAL_MS, useFleetRefresh } from "@/lib/fleet-refresh"

import { pipelineApi, useDataSources } from "./pipeline-data"
import {
  availabilityOf,
  classAvailability,
  formatDuration,
  hasNumerics,
  indexRuns,
  isTerminalPhase,
  pipelineKey,
  pipelinesSentence,
  pipelineStartedAtMs,
  stepProgress,
  usualDurationMs,
} from "./pipeline-model"
import { PipelineTable, type SortColumn, type SortDirection } from "./pipeline-table"

/**
 * `ListPipelines` is unpaginated, so the page — not the server — is what
 * stands between a pathological namespace and an unusable DOM. The cap is
 * declared rather than implied, and the shortfall is stated on screen.
 */
const MAX_ROWS = 500

/** One history page, indexed client-side, rather than one RPC per pipeline. */
const RUN_HISTORY_PAGE_SIZE = 200

type PhaseFilter = "all" | "Running" | "Succeeded" | "Failed" | "Cancelled" | "Pending"

const PHASE_FILTERS: readonly { value: PhaseFilter; label: string }[] = [
  { value: "all", label: "All" },
  { value: "Running", label: "Running" },
  { value: "Succeeded", label: "Finished" },
  { value: "Failed", label: "Failed" },
  { value: "Cancelled", label: "Cancelled" },
  { value: "Pending", label: "Waiting" },
]

function normalizedPhase(phase: string): string {
  return phase && phase.length > 0 ? phase : "Pending"
}

export default function PipelinesPage() {
  return (
    <Suspense fallback={<PageLoading title="Pipelines">Reading the pipelines</PageLoading>}>
      <PipelinesList />
    </Suspense>
  )
}

function PipelinesList() {
  const searchParams = useSearchParams()
  const router = useRouter()
  const pathname = usePathname()
  const raw = searchParams.toString()
  const query = useMemo(() => parseFleetQuery(raw).state, [raw])
  const { reportRequestOutcome } = useConnection()

  // The scope bar owns the namespace filter, but the list is the one place
  // that says "nothing matched" — so it offers the way out.
  const clearScope = useCallback(() => {
    const params = new URLSearchParams(raw)
    params.delete("namespace")
    const next = params.toString()
    router.replace(next ? `${pathname}?${next}` : pathname, { scroll: false })
  }, [pathname, raw, router])

  const [pipelines, setPipelines] = useState<Pipeline[] | null>(null)
  const [runs, setRuns] = useState<readonly PipelineRunSummary[]>([])
  const [error, setError] = useState<string | null>(null)
  const [refreshedAt, setRefreshedAt] = useState<number | undefined>(undefined)
  const [phaseFilter, setPhaseFilter] = useState<PhaseFilter>("all")
  const [namespaceFilter, setNamespaceFilter] = useState<string>("all")
  const [projectFilter, setProjectFilter] = useState<string>("")
  const [searchInput, setSearchInput] = useState<string>("")
  const [sortColumn, setSortColumn] = useState<SortColumn>("started")
  const [sortDirection, setSortDirection] = useState<SortDirection>("desc")
  const [selectedKeys, setSelectedKeys] = useState<ReadonlySet<string>>(() => new Set())
  const [bulkCancelConfirming, setBulkCancelConfirming] = useState(false)
  const [bulkCancelling, setBulkCancelling] = useState(false)
  const [bulkStatus, setBulkStatus] = useState<string | null>(null)
  const [filtersOpen, setFiltersOpen] = useState(false)
  const nsFilterId = useId()
  const projectFilterId = useId()

  const dataSources = useDataSources()
  const runsClass = classAvailability(dataSources, DataClass.PIPELINE_RUNS)
  const runsHaveNumbers = hasNumerics(runsClass)

  // `ListPipelines` takes a single project; the scope bar allows several.
  // Narrowing server-side is only correct when the scope is unambiguous.
  const scopeProject = query.projects.length === 1 ? query.projects[0].name : ""
  const project = projectFilter.trim() || scopeProject
  const namespace = query.namespaces.length === 1 ? query.namespaces[0] : undefined

  const refresh = useCallback(async () => {
    try {
      const response = await pipelineApi().listPipelines({ project, namespace })
      setPipelines(response.pipelines)
      setError(null)
      setRefreshedAt(Date.now())
    } catch (err) {
      setError(err instanceof Error ? err.message : "Failed to load pipelines")
      throw err
    }
  }, [project, namespace])

  useFleetRefresh(refresh, { onRequestOutcome: reportRequestOutcome })

  // Run history is a separate, separately-gated request: it only fires once
  // the capability probe says PIPELINE_RUNS can answer with real numbers.
  const refreshRuns = useCallback(async () => {
    if (!runsHaveNumbers) {
      setRuns([])
      return
    }
    try {
      const history = await pipelineApi().listPipelineRuns({
        namespace,
        pageSize: RUN_HISTORY_PAGE_SIZE,
      })
      setRuns(hasNumerics(availabilityOf(history.state)) ? history.runs : [])
    } catch {
      setRuns([])
    }
  }, [namespace, runsHaveNumbers])

  useFleetRefresh(refreshRuns, { enabled: runsHaveNumbers })

  usePublishConsoleScope({
    refreshedAt,
    isRefreshing: pipelines === null && error === null,
    intervalMs: FLEET_REFRESH_INTERVAL_MS,
  })

  const runsByPipeline = useMemo(() => indexRuns(runs), [runs])

  const distinctNamespaces = useMemo(() => {
    if (!pipelines) return []
    return [...new Set(pipelines.map((p) => p.namespace).filter(Boolean))].sort((a, b) =>
      a.localeCompare(b)
    )
  }, [pipelines])

  const phaseCounts = useMemo(() => {
    const counts: Record<PhaseFilter, number> = {
      all: pipelines?.length ?? 0,
      Running: 0,
      Succeeded: 0,
      Failed: 0,
      Cancelled: 0,
      Pending: 0,
    }
    for (const p of pipelines ?? []) {
      const ph = normalizedPhase(p.phase) as PhaseFilter
      if (ph in counts) counts[ph]++
    }
    return counts
  }, [pipelines])

  const matched = useMemo(() => {
    if (!pipelines) return []
    const needle = (searchInput.trim() || query.q.trim()).toLowerCase()
    const filtered = pipelines.filter((pipeline) => {
      if (phaseFilter !== "all" && normalizedPhase(pipeline.phase) !== phaseFilter) {
        return false
      }
      if (namespaceFilter !== "all" && pipeline.namespace !== namespaceFilter) {
        return false
      }
      if (
        needle &&
        !pipeline.name.toLowerCase().includes(needle) &&
        !pipeline.namespace.toLowerCase().includes(needle)
      ) {
        return false
      }
      return true
    })

    const dir = sortDirection === "asc" ? 1 : -1
    return [...filtered].sort((a, b) => {
      let cmp = 0
      switch (sortColumn) {
        case "name":
          cmp = a.name.localeCompare(b.name) || a.namespace.localeCompare(b.namespace)
          break
        case "phase":
          cmp = normalizedPhase(a.phase).localeCompare(normalizedPhase(b.phase))
          break
        case "steps": {
          const pa = stepProgress(a)
          const pb = stepProgress(b)
          cmp = pa.done - pb.done || pa.total - pb.total
          break
        }
        case "started": {
          const ta = pipelineStartedAtMs(a) ?? 0
          const tb = pipelineStartedAtMs(b) ?? 0
          cmp = ta - tb
          break
        }
      }
      return cmp !== 0 ? cmp * dir : a.name.localeCompare(b.name)
    })
  }, [pipelines, query.q, searchInput, phaseFilter, namespaceFilter, sortColumn, sortDirection])

  const rows = matched.slice(0, MAX_ROWS)
  const hidden = matched.length - rows.length

  const activeRows = useMemo(
    () => rows.filter((p) => !isTerminalPhase(p.phase)),
    [rows]
  )
  const selectedActiveRows = useMemo(
    () => activeRows.filter((p) => selectedKeys.has(pipelineKey(p.namespace, p.name))),
    [activeRows, selectedKeys]
  )
  const allActiveSelected =
    activeRows.length > 0 && selectedActiveRows.length === activeRows.length

  const toggleSort = (column: SortColumn) => {
    if (sortColumn === column) {
      setSortDirection((prev) => (prev === "asc" ? "desc" : "asc"))
    } else {
      setSortColumn(column)
      setSortDirection(column === "started" ? "desc" : "asc")
    }
  }

  const toggleRowSelection = (key: string) => {
    setBulkCancelConfirming(false)
    setSelectedKeys((prev) => {
      const next = new Set(prev)
      if (next.has(key)) next.delete(key)
      else next.add(key)
      return next
    })
  }

  const toggleSelectAllActive = () => {
    setBulkCancelConfirming(false)
    if (allActiveSelected) {
      setSelectedKeys(new Set())
    } else {
      setSelectedKeys(new Set(activeRows.map((p) => pipelineKey(p.namespace, p.name))))
    }
  }

  const handleBulkCancel = async () => {
    if (selectedActiveRows.length === 0) return
    setBulkCancelling(true)
    setBulkStatus(null)
    try {
      const results = await Promise.allSettled(
        selectedActiveRows.map((p) =>
          pipelineApi().cancelPipeline({ namespace: p.namespace, name: p.name })
        )
      )
      const succeeded = results.filter((r) => r.status === "fulfilled").length
      const failed = results.length - succeeded
      setBulkStatus(
        failed === 0
          ? `Cancelled ${succeeded} ${succeeded === 1 ? "pipeline" : "pipelines"}.`
          : `Cancelled ${succeeded} of ${results.length} pipelines (${failed} failed).`
      )
      setSelectedKeys(new Set())
      setBulkCancelConfirming(false)
      await refresh()
    } catch {
      setBulkStatus("Bulk cancel failed.")
    } finally {
      setBulkCancelling(false)
    }
  }

  const narrowed =
    phaseFilter !== "all" ||
    namespaceFilter !== "all" ||
    searchInput.trim() !== "" ||
    projectFilter.trim() !== ""
  const clearFilters = () => {
    setPhaseFilter("all")
    setNamespaceFilter("all")
    setSearchInput("")
    setProjectFilter("")
  }
  const filtersOn =
    (namespaceFilter !== "all" ? 1 : 0) + (projectFilter.trim() !== "" ? 1 : 0)
  const usual = usualDurationMs(runs)

  const actions = (
    <>
      <Link href="/dashboard/pipelines/runs/" className={consoleButtonClass("quiet")}>
        Runs
      </Link>
      <Link href="/dashboard/pipelines/studio/" className={consoleButtonClass("quiet")}>
        Studio
      </Link>
      <Link href="/dashboard/pipelines/editor/" className={consoleButtonClass()}>
        New pipeline
      </Link>
    </>
  )

  if (pipelines === null) {
    return (
      <>
        <PageHead title="Pipelines" actions={actions} line={false} />
        {error ? (
          <LineState
            kind="error"
            title="The pipelines did not load."
            className="mt-6"
            action={
              <ConsoleButton onClick={() => void refresh().catch(() => {})}>
                Try again
              </ConsoleButton>
            }
          >
            {error}
          </LineState>
        ) : (
          <LineState kind="loading" title="Reading the pipelines" className="mt-6" />
        )}
      </>
    )
  }

  return (
    <div>
      <PageHead
        title="Pipelines"
        say={pipelinesSentence(pipelines, runs)}
        actions={actions}
        line={false}
      />

      <div className="mt-3.5 mb-2 flex flex-wrap items-center gap-x-6 gap-y-2">
        <ViewTabs
          label="Filter pipelines by state"
          tabs={PHASE_FILTERS.map((filter) => ({
            ...filter,
            count: phaseCounts[filter.value],
          }))}
          value={phaseFilter}
          onValueChange={setPhaseFilter}
        />
        <div className="flex min-w-0 flex-1 items-center justify-end gap-2.5">
          <ConsoleButton
            tone="quiet"
            aria-expanded={filtersOpen || filtersOn > 0}
            aria-controls={`${nsFilterId}-panel`}
            onClick={() => setFiltersOpen((open) => !open)}
          >
            <ListFilter aria-hidden className="size-4" />
            {filtersOn > 0 ? `Filter, ${filtersOn} on` : "Filter"}
          </ConsoleButton>
          <SearchField
            label="Search pipelines"
            hideLabel
            placeholder="Name or namespace"
            value={searchInput}
            onChange={setSearchInput}
            className="w-[220px] max-w-full"
          />
        </div>
      </div>
      {filtersOpen || filtersOn > 0 ? (
        <div
          id={`${nsFilterId}-panel`}
          className="mb-3 flex flex-wrap items-end gap-x-5 gap-y-3"
        >
          <label htmlFor={nsFilterId} className="grid gap-1.5 text-note font-medium">
            Namespace
            <select
              id={nsFilterId}
              value={namespaceFilter}
              onChange={(e) => setNamespaceFilter(e.target.value)}
              className="h-9 min-w-44 rounded-[4px] border border-input bg-card px-2.5 text-console font-normal pointer-coarse:h-11"
            >
              <option value="all">All namespaces</option>
              {distinctNamespaces.map((ns) => (
                <option key={ns} value={ns}>
                  {ns}
                </option>
              ))}
            </select>
          </label>
          <label htmlFor={projectFilterId} className="grid gap-1.5 text-note font-medium">
            Project
            <input
              id={projectFilterId}
              type="text"
              value={projectFilter}
              onChange={(e) => setProjectFilter(e.target.value)}
              className="h-9 w-44 rounded-[4px] border border-input bg-card px-2.5 text-console font-normal pointer-coarse:h-11"
            />
          </label>
          {filtersOn > 0 ? (
            <ConsoleButton tone="quiet" onClick={clearFilters}>
              Clear filters
            </ConsoleButton>
          ) : null}
        </div>
      ) : null}

      {error ? (
        <p role="status" aria-live="polite" className="mb-2 text-note text-status-degraded-text">
          These are the last pipelines that loaded. The refresh failed: {error}
        </p>
      ) : null}

      {selectedActiveRows.length > 0 ? (
        <div
          data-testid="bulk-cancel-bar"
          className="mb-2 flex flex-wrap items-center gap-2.5 text-console"
        >
          <span className="mr-auto font-medium">
            {selectedActiveRows.length} active{" "}
            {selectedActiveRows.length === 1 ? "pipeline" : "pipelines"} selected
          </span>
          {bulkCancelConfirming ? (
            <>
              <ConsoleButton
                tone="destructive"
                disabled={bulkCancelling}
                onClick={() => void handleBulkCancel()}
              >
                {bulkCancelling
                  ? "Cancelling"
                  : `Yes, cancel ${selectedActiveRows.length === 1 ? "it" : `all ${selectedActiveRows.length}`}`}
              </ConsoleButton>
              <ConsoleButton
                disabled={bulkCancelling}
                onClick={() => setBulkCancelConfirming(false)}
              >
                Keep running
              </ConsoleButton>
            </>
          ) : (
            <>
              <ConsoleButton
                tone="destructive"
                onClick={() => setBulkCancelConfirming(true)}
              >
                Cancel selected
              </ConsoleButton>
              <ConsoleButton tone="quiet" onClick={() => setSelectedKeys(new Set())}>
                Clear
              </ConsoleButton>
            </>
          )}
        </div>
      ) : null}

      {bulkStatus ? (
        <p role="status" aria-live="polite" className="mb-2 text-console">
          {bulkStatus}
        </p>
      ) : null}

      {rows.length === 0 ? (
        <LineState
          kind="empty"
          title={narrowed ? "No pipeline matches" : "No pipelines here"}
          className="mt-3"
          action={
            narrowed ? (
              <ConsoleButton onClick={clearFilters}>Clear filters</ConsoleButton>
            ) : query.namespaces.length > 0 ? (
              <ConsoleButton onClick={clearScope}>Clear the namespace scope</ConsoleButton>
            ) : (
              <Link href="/dashboard/pipelines/editor/" className={consoleButtonClass()}>
                Write the first one
              </Link>
            )
          }
        >
          {narrowed
            ? "Try another state, namespace or name."
            : query.namespaces.length > 0
              ? "Nothing in the selected namespaces has a pipeline."
              : "No pipeline has been registered in this control plane yet."}
        </LineState>
      ) : (
        <>
          <LineRule />
          <PipelineTable
            rows={rows}
            runs={runsByPipeline}
            runsClass={runsClass}
            nowMs={refreshedAt ?? 0}
            sort={{ column: sortColumn, direction: sortDirection }}
            onSort={toggleSort}
            selectedKeys={selectedKeys}
            onToggleRow={toggleRowSelection}
            allActiveSelected={allActiveSelected}
            onToggleAll={toggleSelectAllActive}
          />
        </>
      )}

      <div className="mt-6 flex flex-wrap items-baseline gap-x-5 gap-y-2 text-note text-muted-foreground">
        <p className="mr-auto">
          {matched.length} of {pipelines.length}.
          {usual === null || runs.length < 2
            ? null
            : ` Half of the last ${runs.length} runs took ${formatDuration(usual)} or less.`}
          {hidden > 0
            ? ` ${hidden} more are not listed. Narrow the list to see them.`
            : null}
        </p>
        <Link href="/dashboard/pipelines/actions/">Actions</Link>
        <Link href="/dashboard/pipelines/effects/">Effects</Link>
        <Link href="/dashboard/pipelines/agents/">Agents</Link>
      </div>
    </div>
  )
}

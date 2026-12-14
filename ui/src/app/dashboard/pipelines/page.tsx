"use client"

import Link from "next/link"
import { usePathname, useRouter, useSearchParams } from "next/navigation"
import { ArrowUpDown, Search, Workflow, XCircle } from "lucide-react"
import { Suspense, useCallback, useId, useMemo, useState } from "react"

import {
  DataClass,
  type Pipeline,
  type PipelineRunSummary,
} from "@/gen/paprika/v1/api_pb"
import { Blueprint, BoardHeader } from "@/components/ui/blueprint"
import { ConsoleButton } from "@/components/ui/console-button"
import { EmptyState } from "@/components/ui/empty-state"
import { StatusGlyph, StatusPill } from "@/components/ui/status-chip"
import { usePublishConsoleScope } from "@/components/layout/console-header"
import { useConnection } from "@/lib/connection-context"
import { parseFleetQuery } from "@/lib/fleet-query"
import { FLEET_REFRESH_INTERVAL_MS, useFleetRefresh } from "@/lib/fleet-refresh"

import { pipelineApi, useDataSources } from "./pipeline-data"
import {
  availabilityOf,
  classAvailability,
  hasNumerics,
  indexLatestRuns,
  isRenderable,
  isTerminalPhase,
  lastRunLabel,
  phaseLabel,
  phaseTone,
  pipelineKey,
  pipelineStartedAtMs,
  stepProgress,
} from "./pipeline-model"
import { cn } from "@/lib/utils"

/**
 * `ListPipelines` is unpaginated, so the page — not the server — is what
 * stands between a pathological namespace and an unusable DOM. The cap is
 * declared rather than implied, and the shortfall is stated on screen.
 */
const MAX_ROWS = 500

/** One history page, indexed client-side, rather than one RPC per pipeline. */
const RUN_HISTORY_PAGE_SIZE = 200

type PhaseFilter = "all" | "Running" | "Succeeded" | "Failed" | "Cancelled" | "Pending"
type SortColumn = "name" | "phase" | "steps" | "started"
type SortDirection = "asc" | "desc"

const PHASE_FILTER_CHIPS: readonly { id: PhaseFilter; label: string }[] = [
  { id: "all", label: "All" },
  { id: "Running", label: "Running" },
  { id: "Succeeded", label: "Succeeded" },
  { id: "Failed", label: "Failed" },
  { id: "Cancelled", label: "Cancelled" },
  { id: "Pending", label: "Pending" },
]

function normalizedPhase(phase: string): string {
  return phase && phase.length > 0 ? phase : "Pending"
}

export default function PipelinesPage() {
  return (
    <Suspense fallback={<PipelinesSkeleton />}>
      <PipelinesList />
    </Suspense>
  )
}

function PipelinesSkeleton() {
  return (
    <div className="px-[22px] py-[18px]">
      <div className="h-64 animate-pulse bg-inset" />
    </div>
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
  const searchId = useId()
  const nsFilterId = useId()
  const projectFilterId = useId()

  const dataSources = useDataSources()
  const runsClass = classAvailability(dataSources, DataClass.PIPELINE_RUNS)
  const runsColumnVisible = isRenderable(runsClass)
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

  const latestRuns = useMemo(() => indexLatestRuns(runs), [runs])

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

  return (
    <div>
      <div className="border-b border-rule bg-card px-[22px] pt-4">
        <p className="font-mono text-kicker tracking-[0.14em] text-steel-600 uppercase">
          Delivery
        </p>
        <h1 className="mt-1 font-cond text-title leading-none font-semibold tracking-[0.01em]">
          Pipelines
        </h1>
        <nav aria-label="Pipeline workspace views" className="mt-3 flex flex-wrap gap-1">
          <Link
            href="/dashboard/pipelines/"
            aria-current="page"
            className="border-b-2 border-primary px-3 py-1.5 font-mono text-meta font-semibold tracking-[0.06em] text-foreground uppercase"
          >
            Pipelines
          </Link>
          <Link
            href="/dashboard/pipelines/editor/"
            className="border-b-2 border-transparent px-3 py-1.5 font-mono text-meta tracking-[0.06em] text-neutral-600 uppercase hover:text-foreground"
          >
            YAML Editor
          </Link>
          <Link
            href="/dashboard/pipelines/studio/"
            className="border-b-2 border-transparent px-3 py-1.5 font-mono text-meta tracking-[0.06em] text-neutral-600 uppercase hover:text-foreground"
          >
            Studio
          </Link>
          <Link
            href="/dashboard/pipelines/actions/"
            className="border-b-2 border-transparent px-3 py-1.5 font-mono text-meta tracking-[0.06em] text-neutral-600 uppercase hover:text-foreground"
          >
            Actions
          </Link>
          <Link
            href="/dashboard/pipelines/runs/"
            className="border-b-2 border-transparent px-3 py-1.5 font-mono text-meta tracking-[0.06em] text-neutral-600 uppercase hover:text-foreground"
          >
            Runs
          </Link>
          <Link
            href="/dashboard/pipelines/effects/"
            className="border-b-2 border-transparent px-3 py-1.5 font-mono text-meta tracking-[0.06em] text-neutral-600 uppercase hover:text-foreground"
          >
            Effects
          </Link>
          <Link
            href="/dashboard/pipelines/agents/"
            className="border-b-2 border-transparent px-3 py-1.5 font-mono text-meta tracking-[0.06em] text-neutral-600 uppercase hover:text-foreground"
          >
            Agents
          </Link>
          <Link
            href="/dashboard/pipelines/intelligence/"
            className="border-b-2 border-transparent px-3 py-1.5 font-mono text-meta tracking-[0.06em] text-neutral-600 uppercase hover:text-foreground"
          >
            Intelligence
          </Link>
        </nav>
      </div>

      <div className="px-[22px] pt-[18px] pb-8">
        {error && !pipelines ? (
          <div
            role="alert"
            className="border border-status-failed-line bg-status-failed-fill px-4 py-3 text-console text-status-failed-text"
          >
            {error}
          </div>
        ) : null}

        {error && pipelines ? (
          <div
            role="status"
            aria-live="polite"
            className="mb-3 border border-status-degraded-line bg-status-degraded-fill px-4 py-2 text-note text-status-degraded-text"
          >
            Showing the last loaded pipelines. Refresh failed: {error}
          </div>
        ) : null}

        {pipelines === null && !error ? (
          <>
            <p className="sr-only" role="status">
              Loading pipelines
            </p>
            <PipelinesSkeleton />
          </>
        ) : null}

        {pipelines !== null ? (
          <Blueprint>
            <BoardHeader
              title="Pipelines"
              meta={`${matched.length} of ${pipelines.length} in scope`}
            />

            <div className="flex flex-wrap items-center justify-between gap-2 border-b border-rule bg-card px-3.5 py-2">
              <div
                role="group"
                aria-label="Filter pipelines by phase"
                className="flex flex-wrap items-center gap-1.5"
              >
                {PHASE_FILTER_CHIPS.map((chip) => {
                  const active = phaseFilter === chip.id
                  return (
                    <button
                      key={chip.id}
                      type="button"
                      aria-pressed={active}
                      onClick={() => setPhaseFilter(chip.id)}
                      className={cn(
                        "inline-flex items-center gap-1.5 rounded-[2px] border px-2 py-0.5 text-note",
                        active
                          ? "border-primary bg-selected text-steel-800"
                          : "border-rule bg-card text-neutral-700 hover:bg-inset"
                      )}
                    >
                      <span>{chip.label}</span>
                      <span className="font-mono text-kicker opacity-65">
                        {phaseCounts[chip.id]}
                      </span>
                    </button>
                  )
                })}
              </div>

              <div className="flex flex-wrap items-center gap-2">
                <div className="relative flex items-center">
                  <Search
                    aria-hidden
                    className="pointer-events-none absolute left-2 size-3.5 text-neutral-500"
                  />
                  <label htmlFor={searchId} className="sr-only">
                    Search pipelines
                  </label>
                  <input
                    id={searchId}
                    type="search"
                    value={searchInput}
                    onChange={(e) => setSearchInput(e.target.value)}
                    placeholder="Search pipelines…"
                    className="h-7 w-44 border border-rule bg-inset pr-2 pl-7 text-note text-foreground placeholder:text-neutral-500"
                  />
                </div>

                {distinctNamespaces.length > 0 ? (
                  <>
                    <label htmlFor={nsFilterId} className="sr-only">
                      Filter by namespace
                    </label>
                    <select
                      id={nsFilterId}
                      aria-label="Filter by namespace"
                      value={namespaceFilter}
                      onChange={(e) => setNamespaceFilter(e.target.value)}
                      className="h-7 border border-rule bg-inset px-2 font-mono text-meta text-foreground"
                    >
                      <option value="all">All namespaces</option>
                      {distinctNamespaces.map((ns) => (
                        <option key={ns} value={ns}>
                          ns/{ns}
                        </option>
                      ))}
                    </select>
                  </>
                ) : null}

                <label htmlFor={projectFilterId} className="sr-only">
                  Filter by project
                </label>
                <input
                  id={projectFilterId}
                  type="text"
                  aria-label="Filter by project"
                  value={projectFilter}
                  onChange={(e) => setProjectFilter(e.target.value)}
                  placeholder="Project…"
                  className="h-7 w-32 border border-rule bg-inset px-2 font-mono text-meta text-foreground placeholder:text-neutral-500"
                />
              </div>
            </div>

            {selectedActiveRows.length > 0 ? (
              <div
                data-testid="bulk-cancel-bar"
                className="flex flex-wrap items-center justify-between gap-2 border-b border-status-degraded-line bg-status-degraded-fill px-3.5 py-2 text-note"
              >
                <span className="font-mono text-meta font-semibold text-status-degraded-text">
                  {selectedActiveRows.length} active{" "}
                  {selectedActiveRows.length === 1 ? "pipeline" : "pipelines"} selected
                </span>
                <div className="flex flex-wrap items-center gap-2">
                  {bulkCancelConfirming ? (
                    <>
                      <ConsoleButton
                        tone="destructive"
                        disabled={bulkCancelling}
                        onClick={() => void handleBulkCancel()}
                      >
                        {bulkCancelling
                          ? "Cancelling…"
                          : `Confirm cancel (${selectedActiveRows.length})`}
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
                        <XCircle aria-hidden className="mr-1 size-3.5" />
                        Cancel selected
                      </ConsoleButton>
                      <ConsoleButton onClick={() => setSelectedKeys(new Set())}>
                        Clear
                      </ConsoleButton>
                    </>
                  )}
                </div>
              </div>
            ) : null}

            {bulkStatus ? (
              <div
                role="status"
                aria-live="polite"
                className="border-b border-rule bg-inset px-3.5 py-2 text-note text-neutral-800"
              >
                {bulkStatus}
              </div>
            ) : null}

            {rows.length === 0 ? (
              <EmptyState
                compact
                icon={Workflow}
                title="No pipelines match this scope"
                description={
                  phaseFilter !== "all" || namespaceFilter !== "all" || searchInput.trim() !== ""
                    ? "Try clearing the active phase, namespace, or search filters."
                    : query.namespaces.length > 0
                      ? "Nothing in the selected namespaces has a pipeline."
                      : "No pipeline has been registered in this control plane yet."
                }
                action={
                  phaseFilter !== "all" ||
                  namespaceFilter !== "all" ||
                  searchInput.trim() !== "" ||
                  projectFilter.trim() !== "" ? (
                    <ConsoleButton
                      onClick={() => {
                        setPhaseFilter("all")
                        setNamespaceFilter("all")
                        setSearchInput("")
                        setProjectFilter("")
                      }}
                    >
                      Clear filters
                    </ConsoleButton>
                  ) : query.namespaces.length > 0 ? (
                    <ConsoleButton onClick={clearScope}>Clear the namespace scope</ConsoleButton>
                  ) : undefined
                }
              />
            ) : (
              <div className="overflow-x-auto">
                <table className="w-full border-collapse text-console">
                <caption className="sr-only">
                  Pipelines in the current scope
                </caption>
                <thead>
                  <tr className="border-b border-rule bg-inset text-left">
                    <th scope="col" className="w-8 py-1.5 pl-3.5">
                      <input
                        type="checkbox"
                        aria-label="Select all active pipelines"
                        disabled={activeRows.length === 0}
                        checked={allActiveSelected}
                        onChange={toggleSelectAllActive}
                        className="size-3.5 accent-primary disabled:opacity-40"
                      />
                    </th>
                    <th scope="col" className="w-7 py-1.5">
                      <span className="sr-only">State</span>
                    </th>
                    <th
                      scope="col"
                      aria-sort={
                        sortColumn === "name"
                          ? sortDirection === "asc"
                            ? "ascending"
                            : "descending"
                          : "none"
                      }
                      className="py-1.5 pr-3 font-mono text-kicker font-normal tracking-[0.14em] text-neutral-600 uppercase"
                    >
                      <button
                        type="button"
                        onClick={() => toggleSort("name")}
                        className="inline-flex items-center gap-1 uppercase hover:text-foreground"
                      >
                        Pipeline
                        <ArrowUpDown aria-hidden className="size-3 opacity-60" />
                      </button>
                    </th>
                    <th
                      scope="col"
                      aria-sort={
                        sortColumn === "phase"
                          ? sortDirection === "asc"
                            ? "ascending"
                            : "descending"
                          : "none"
                      }
                      className="py-1.5 pr-3 font-mono text-kicker font-normal tracking-[0.14em] text-neutral-600 uppercase"
                    >
                      <button
                        type="button"
                        onClick={() => toggleSort("phase")}
                        className="inline-flex items-center gap-1 uppercase hover:text-foreground"
                      >
                        Phase
                        <ArrowUpDown aria-hidden className="size-3 opacity-60" />
                      </button>
                    </th>
                    <th
                      scope="col"
                      aria-sort={
                        sortColumn === "steps"
                          ? sortDirection === "asc"
                            ? "ascending"
                            : "descending"
                          : "none"
                      }
                      className="py-1.5 pr-3 font-mono text-kicker font-normal tracking-[0.14em] text-neutral-600 uppercase"
                    >
                      <button
                        type="button"
                        onClick={() => toggleSort("steps")}
                        className="inline-flex items-center gap-1 uppercase hover:text-foreground"
                      >
                        Steps
                        <ArrowUpDown aria-hidden className="size-3 opacity-60" />
                      </button>
                    </th>
                    <th
                      scope="col"
                      aria-sort={
                        sortColumn === "started"
                          ? sortDirection === "asc"
                            ? "ascending"
                            : "descending"
                          : "none"
                      }
                      className="py-1.5 pr-3 font-mono text-kicker font-normal tracking-[0.14em] text-neutral-600 uppercase"
                    >
                      <button
                        type="button"
                        onClick={() => toggleSort("started")}
                        className="inline-flex items-center gap-1 uppercase hover:text-foreground"
                      >
                        Started
                        <ArrowUpDown aria-hidden className="size-3 opacity-60" />
                      </button>
                    </th>
                    {runsColumnVisible ? (
                      <th
                        scope="col"
                        className="py-1.5 pr-3.5 font-mono text-kicker font-normal tracking-[0.14em] text-neutral-600 uppercase"
                      >
                        Last run
                      </th>
                    ) : null}
                  </tr>
                </thead>
                <tbody>
                  {rows.map((pipeline) => {
                    const key = pipelineKey(pipeline.namespace, pipeline.name)
                    const progress = stepProgress(pipeline)
                    const tone = phaseTone(pipeline.phase)
                    const active = !isTerminalPhase(pipeline.phase)
                    const startedMs = pipelineStartedAtMs(pipeline)
                    const run = latestRuns.get(key)
                    const lastRun = runsHaveNumbers ? lastRunLabel(run) : null
                    return (
                      <tr
                        key={key}
                        className="border-b border-rule-soft even:bg-zebra hover:bg-inset"
                      >
                        <td className="py-2 pl-3.5">
                          <input
                            type="checkbox"
                            aria-label={`Select pipeline ${pipeline.name}`}
                            disabled={!active}
                            checked={active && selectedKeys.has(key)}
                            onChange={() => toggleRowSelection(key)}
                            className="size-3.5 accent-primary disabled:opacity-30"
                          />
                        </td>
                        <td className="py-2">
                          <StatusGlyph
                            tone={tone}
                            label={phaseLabel(pipeline.phase)}
                          />
                        </td>
                        <th scope="row" className="py-2 pr-3 text-left font-normal">
                          <Link
                            href={`/dashboard/pipelines/detail/?namespace=${encodeURIComponent(pipeline.namespace)}&name=${encodeURIComponent(pipeline.name)}`}
                            className="font-cond text-name font-semibold hover:underline"
                          >
                            {pipeline.name}
                          </Link>
                          <span className="block font-mono text-meta text-neutral-600">
                            {pipeline.namespace}
                          </span>
                        </th>
                        <td className="py-2 pr-3">
                          <StatusPill tone={tone} label={phaseLabel(pipeline.phase)} />
                        </td>
                        <td className="py-2 pr-3 font-mono text-note tabular-nums">
                          {progress.total > 0
                            ? `${progress.done}/${progress.total}`
                            : ""}
                        </td>
                        <td className="py-2 pr-3 font-mono text-meta text-neutral-600 whitespace-nowrap">
                          {startedMs ? new Date(startedMs).toLocaleString() : "—"}
                        </td>
                        {runsColumnVisible ? (
                          <td className="py-2 pr-3.5 font-mono text-note text-neutral-700">
                            {lastRun ?? (
                              <span className="text-neutral-500">
                                {runsClass.kind === "unavailable"
                                  ? runsClass.reason
                                  : "No run recorded"}
                              </span>
                            )}
                          </td>
                        ) : null}
                      </tr>
                    )
                  })}
                </tbody>
                </table>
              </div>
            )}
            {hidden > 0 ? (
              <p
                role="status"
                className="border-t border-rule px-3.5 py-1.5 font-mono text-meta text-neutral-700"
              >
                {hidden} further pipelines not listed — narrow the scope to see them
              </p>
            ) : null}
          </Blueprint>
        ) : null}
      </div>
    </div>
  )
}

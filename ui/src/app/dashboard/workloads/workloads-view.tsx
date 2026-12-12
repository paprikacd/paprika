"use client"

import { useQuery, useQueryClient } from "@tanstack/react-query"
import { Plus, RefreshCw } from "lucide-react"
import { useSearchParams } from "next/navigation"
import { useLayoutEffect, useMemo, useRef, useState } from "react"

import { usePublishConsoleScope } from "@/components/layout/console-header"
import { Blueprint, BoardHeader } from "@/components/ui/blueprint"
import { BreadcrumbTrail } from "@/components/ui/breadcrumb-trail"
import { ConsoleButton } from "@/components/ui/console-button"
import { EmptyState } from "@/components/ui/empty-state"
import { SearchField } from "@/components/ui/search-field"
import { StatusPill } from "@/components/ui/status-chip"
import type { Workload } from "@/gen/paprika/v1/workloads_pb"
import { getFleetClient } from "@/lib/fleet-client"
import { parseFleetQuery } from "@/lib/fleet-query"
import { FLEET_REFRESH_INTERVAL_MS, FOCUSED_REFRESH_INTERVAL_MS } from "@/lib/fleet-refresh"
import { useMediaQuery } from "@/lib/use-media-query"
import { cn } from "@/lib/utils"
import { PageBand } from "../rollouts/rollout-chrome"
import { workloadInventoryInterval, type WorkloadObservation } from "./workload-observation"
import { WorkloadDetail } from "./workload-detail"
import { WorkloadForm, type WorkloadAction } from "./workload-form"
import { placement, projectFacets, tone, type WorkloadClient } from "./workload-model"

const empty: Workload[] = []
const phases = ["Pending", "Provisioning", "Ready", "Degraded", "Failed", "Terminating"]
const selectStyle = "h-[34px] min-w-0 max-w-full border border-rule bg-card px-2 text-sm pointer-coarse:h-11"
const needsAttention = (w: Workload) => w.phase === "Failed" || w.phase === "Degraded"

function inventoryInterval(workloads: Workload[] = empty) {
  return workloads.some(w => !w.phase || ["Pending", "Provisioning", "Terminating"].includes(w.phase))
    ? FOCUSED_REFRESH_INTERVAL_MS : FLEET_REFRESH_INTERVAL_MS
}

function setSearch(value: string) {
  const url = new URL(window.location.href)
  if (value) url.searchParams.set("q", value)
  else url.searchParams.delete("q")
  window.history.replaceState(null, "", url)
}

export function WorkloadsView({ client = getFleetClient() }: { client?: WorkloadClient } = {}) {
  const params = useSearchParams()
  const namespace = params.get("namespace") ?? ""
  const scope = parseFleetQuery(params.toString()).state
  const qc = useQueryClient()
  const [observation, setObservation] = useState<WorkloadObservation>()
  const listInterval = (workloads: Workload[] | undefined, failed: boolean) => workloadInventoryInterval(
    observation, workloads?.find(item => item.uid === observation?.uid)?.phase, inventoryInterval(workloads), failed,
  )
  const list = useQuery({
    queryKey: ["workloads", "inventory", namespace],
    queryFn: ({ signal }) => client.listWorkloads({ namespace }, { signal }),
    refetchInterval: query => listInterval(query.state.data?.workloads, query.state.status === "error"), retry: false,
  })
  const items = list.isSuccess ? list.data.workloads : empty
  const facets = useMemo(() => projectFacets(items), [items])
  usePublishConsoleScope({ facets, refreshedAt: list.dataUpdatedAt || undefined, isRefreshing: list.isFetching, intervalMs: listInterval(items, list.isError) })
  const [phase, setPhase] = useState("")
  const [provider, setProvider] = useState("")
  const [selectedUid, setSelectedUid] = useState("")
  const [inspecting, setInspecting] = useState(false)
  const [action, setAction] = useState<WorkloadAction | null>(null)
  const [notice, setNotice] = useState("")
  const narrow = useMediaQuery("(max-width: 1279px)")
  const selection = useRef<HTMLButtonElement>(null)
  const inventory = useRef<HTMLDivElement>(null)
  const inspector = useRef<HTMLDivElement>(null)
  const focusAfterChange = useRef<"inventory" | "inspector" | null>(null)
  const listScroll = useRef(0)

  const unsupportedScope = scope.clusters.length > 0 || scope.stages.length > 0
  const scoped = unsupportedScope ? empty : items.filter(w => !scope.projects.length || scope.projects.some(p => p.namespace === w.namespace && p.name === w.project))
  const term = scope.q.trim().toLowerCase()
  const filtered = scoped.filter(w =>
    (!phase || (phase === "attention" ? needsAttention(w) : w.phase === phase)) &&
    (!provider || w.adapter === provider) &&
    (!term || [w.name, w.namespace, w.project, w.adapter, w.image, w.region].some(x => x.toLowerCase().includes(term)))
  )
  const providers = [...new Set(scoped.map(w => w.adapter).filter(Boolean))].sort()
  const selected = filtered.find(w => w.uid === selectedUid) ?? filtered[0]
  const detailOnly = narrow && inspecting && !!selected && selected.uid === selectedUid

  useLayoutEffect(() => {
    if (detailOnly && focusAfterChange.current === "inspector") {
      inspector.current?.focus({ preventScroll: true })
      window.scrollTo(0, 0)
      focusAfterChange.current = null
    } else if (!detailOnly && focusAfterChange.current === "inventory") {
      window.scrollTo(0, listScroll.current)
      const target = selection.current ?? inventory.current
      target?.focus({ preventScroll: true })
      focusAfterChange.current = null
    }
  }, [detailOnly])

  function openWorkload(w: Workload) {
    if (narrow) {
      listScroll.current = window.scrollY
      focusAfterChange.current = "inspector"
    }
    setSelectedUid(w.uid)
    setInspecting(true)
  }
  function backToInventory() {
    focusAfterChange.current = "inventory"
    setInspecting(false)
  }
  function clearFilters() {
    setPhase("")
    setProvider("")
    setSearch("")
  }
  const refresh = () => void qc.invalidateQueries({ queryKey: ["workloads"] })
  const count = (value: number) => list.isSuccess ? value : "—"
  const counts = [
    ["Workloads", count(scoped.length)], ["Ready", count(scoped.filter(w => w.phase === "Ready").length)],
    ["Needs attention", count(scoped.filter(needsAttention).length)], ["With usage samples", count(scoped.filter(w => w.usage).length)],
  ] as const

  return <div className="min-w-0">
    {!detailOnly && <PageBand
      breadcrumb={<BreadcrumbTrail items={[{ label: "Fleet", href: "/dashboard/" }, ...(namespace ? [{ label: namespace }] : []), { label: "Workloads" }]}/>}
      title="Workloads"
      subline={<dl aria-label="Workload counts" className="flex flex-wrap items-baseline gap-x-4 gap-y-1 font-sans text-sm">
        {counts.map(([label, value]) => <div key={label} className="inline-flex flex-row-reverse items-baseline gap-1">
          <dt>{label === "Needs attention" && list.isSuccess ? <button
            className="text-steel-700 underline decoration-dotted underline-offset-4 hover:decoration-solid"
            aria-pressed={phase === "attention"} onClick={() => setPhase(phase === "attention" ? "" : "attention")}>{label}</button> : label}</dt>
          <dd className="font-semibold text-foreground tabular-nums">{value}</dd>
        </div>)}
      </dl>}
      actions={<>
        <ConsoleButton aria-label="Refresh workloads" onClick={refresh}><RefreshCw size={14} aria-hidden/></ConsoleButton>
        <ConsoleButton tone="primary" onClick={() => setAction({ kind: "create", namespace: scope.projects[0]?.namespace || namespace, project: scope.projects[0]?.name ?? "" })}><Plus size={15} aria-hidden/>Create workload</ConsoleButton>
      </>}
    />}
    <div className="space-y-4 px-4 pt-[18px] pb-8 sm:px-[22px]">
      {notice && <p role="status" className="border-l-2 border-status-healthy-line bg-card px-3 py-2 text-sm">{notice}</p>}
      <div className="grid items-start gap-4 xl:grid-cols-[minmax(0,1.15fr)_minmax(21rem,1fr)]">
        {!detailOnly && <div ref={inventory} tabIndex={-1} className="min-w-0">
          <Blueprint>
            <BoardHeader title="Workload inventory" meta={list.isSuccess ? `${filtered.length} of ${scoped.length}` : undefined}/>
            <div className="grid grid-cols-2 gap-2 border-b border-rule p-3 sm:flex sm:flex-wrap sm:items-center">
              <SearchField label="Filter workloads" hideLabel placeholder="Filter workloads…" value={params.get("q") ?? ""} onChange={setSearch}
                className="col-span-2 sm:min-w-36 sm:flex-1 pointer-coarse:[&_[data-slot=search-field]]:h-11"/>
              <select aria-label="Filter by phase" className={selectStyle} value={phase} onChange={e => setPhase(e.target.value)}>
                <option value="">All phases</option><option value="attention">Needs attention</option>{phases.map(x => <option key={x}>{x}</option>)}
              </select>
              <select aria-label="Filter by provider" className={selectStyle} value={provider} onChange={e => setProvider(e.target.value)}>
                <option value="">All providers</option>{providers.map(x => <option key={x}>{x}</option>)}
              </select>
            </div>
            {list.isError ? <div role="alert" className="p-4"><strong>Inventory unavailable</strong><p className="mt-1 break-words text-sm">{list.error.message}</p><ConsoleButton className="mt-3" onClick={refresh}>Retry inventory</ConsoleButton></div>
              : list.isPending ? <p role="status" className="min-h-24 p-4 text-sm">Loading workload inventory…</p>
              : !filtered.length ? <EmptyState compact title={unsupportedScope ? "Clear cluster or stage scope to see compute workloads." : scoped.length ? "No workloads match these filters." : "No workloads in this scope."}
                action={scoped.length > 0 ? <ConsoleButton onClick={clearFilters}>Clear inventory filters</ConsoleButton> : undefined}/>
              : <table aria-label="Workload inventory" className="w-full table-fixed text-left">
                <thead className="border-b border-rule bg-inset text-xs text-muted-foreground"><tr>
                  <th scope="col" className="w-[65%] px-3 py-2 font-medium sm:w-[46%]">Workload / project</th>
                  <th scope="col" className="hidden px-2 py-2 font-medium sm:table-cell">Provider</th>
                  <th scope="col" className="px-3 py-2 text-right font-medium">Phase</th>
                </tr></thead>
                <tbody className="divide-y divide-rule">{filtered.map(w => {
                  const active = narrow ? w.uid === selectedUid : w.uid === selected?.uid
                  return <tr key={w.uid} className={cn("relative hover:bg-scope-active focus-within:bg-scope-active", active ? "bg-selected" : "even:bg-zebra")}>
                    <td className={cn("border-l-2 px-3", active ? "border-l-steel-600" : "border-l-transparent")}>
                      <button ref={w.uid === selectedUid ? selection : undefined} aria-label={w.name} aria-pressed={active} onClick={() => openWorkload(w)}
                        className="flex min-h-11 w-full flex-col items-start justify-center gap-0.5 py-2.5 text-left [overflow-wrap:anywhere] after:absolute after:inset-0 hover:cursor-pointer focus-visible:outline-none focus-visible:after:outline-2 focus-visible:after:-outline-offset-2 focus-visible:after:outline-ring">
                        <span className="text-sm font-semibold text-steel-800">{w.name}</span>
                        <span className="font-mono text-xs text-muted-foreground">{namespace === w.namespace ? w.project : `${w.namespace}/${w.project}`}</span>
                        <span className="text-xs text-muted-foreground sm:hidden">{placement(w)}</span>
                      </button>
                    </td>
                    <td className="hidden px-2 text-sm [overflow-wrap:anywhere] sm:table-cell">{placement(w)}{w.region && <p className="font-mono text-xs text-muted-foreground">{w.region}</p>}</td>
                    <td className="px-3 text-right"><StatusPill tone={tone(w.phase)} label={w.phase}/></td>
                  </tr>
                })}</tbody>
              </table>}
          </Blueprint>
        </div>}
        {selected && (!narrow || detailOnly) && <div ref={inspector} tabIndex={-1} role="region" aria-label={`Inspect ${selected.name}`} className="min-w-0 outline-none">
          <Blueprint><WorkloadDetail key={selected.uid} target={selected} client={client} observation={selected.uid === observation?.uid ? observation : undefined} onAction={setAction} onBack={backToInventory}/></Blueprint>
        </div>}
      </div>
    </div>
    {action && <WorkloadForm action={action} client={client} onClose={() => setAction(null)} onSuccess={(message, uid, runName) => {
      if (uid) {
        setSelectedUid(uid)
        const until = Date.now() + FOCUSED_REFRESH_INTERVAL_MS
        setObservation(runName ? { kind: "run", uid, name: runName, until } : { kind: "create", uid, until })
      }
      setNotice(message)
      setAction(null)
      refresh()
    }}/>}
  </div>
}

"use client"

import { useQuery, useQueryClient } from "@tanstack/react-query"
import { Activity, CircleAlert, Cpu, Layers3, Plus, RefreshCw } from "lucide-react"
import { useSearchParams } from "next/navigation"
import { useMemo, useRef, useState } from "react"

import { usePublishConsoleScope } from "@/components/layout/console-header"
import { Blueprint, BoardHeader } from "@/components/ui/blueprint"
import { ConsoleButton } from "@/components/ui/console-button"
import { SearchField } from "@/components/ui/search-field"
import { StatusPill } from "@/components/ui/status-chip"
import type { Workload } from "@/gen/paprika/v1/workloads_pb"
import { getFleetClient } from "@/lib/fleet-client"
import { parseFleetQuery } from "@/lib/fleet-query"
import { FLEET_REFRESH_INTERVAL_MS } from "@/lib/fleet-refresh"
import { WorkloadDetail } from "./workload-detail"
import { WorkloadForm, type WorkloadAction } from "./workload-form"
import { placement, projectFacets, tone, type WorkloadClient } from "./workload-model"

const empty: Workload[] = []
const selectStyle = "min-w-0 max-w-full border border-rule bg-card px-2 py-1.5 text-sm"
const phases = ["Pending", "Provisioning", "Ready", "Degraded", "Failed", "Terminating"]

export function WorkloadsView({ client = getFleetClient() }: { client?: WorkloadClient } = {}) {
  const params = useSearchParams()
  const namespace = params.get("namespace") ?? ""
  const scope = parseFleetQuery(params.toString()).state
  const qc = useQueryClient()
  const list = useQuery({
    queryKey: ["workloads", "inventory", namespace], queryFn: ({ signal }) => client.listWorkloads({ namespace }, { signal }),
    refetchInterval: FLEET_REFRESH_INTERVAL_MS, retry: false,
  })
  const items = !list.isError && list.data ? list.data.workloads : empty
  const facets = useMemo(() => projectFacets(items), [items])
  usePublishConsoleScope({ facets, refreshedAt: list.dataUpdatedAt || undefined, isRefreshing: list.isFetching, intervalMs: FLEET_REFRESH_INTERVAL_MS })
  const [search, setSearch] = useState("")
  const [phase, setPhase] = useState("")
  const [provider, setProvider] = useState("")
  const [selectedUid, setSelectedUid] = useState("")
  const [action, setAction] = useState<WorkloadAction | null>(null)
  const [notice, setNotice] = useState("")
  const inventory = useRef<HTMLDivElement>(null)
  const details = useRef<HTMLDivElement>(null)
  const unsupportedScope = scope.clusters.length > 0 || scope.stages.length > 0
  const scoped = unsupportedScope ? empty : items.filter(w => !scope.projects.length || scope.projects.some(p => p.namespace === w.namespace && p.name === w.project))
  const terms = [scope.q, search].map(x => x.trim().toLowerCase()).filter(Boolean)
  const filtered = scoped.filter(w => (!phase || w.phase === phase) && (!provider || w.adapter === provider) &&
    terms.every(term => [w.name, w.namespace, w.project, w.adapter, w.image, w.region].some(x => x.toLowerCase().includes(term))))
  const selected = filtered.find(w => w.uid === selectedUid) ?? filtered[0]
  const providers = [...new Set(scoped.map(w => w.adapter).filter(Boolean))].sort()
  const refresh = () => void qc.invalidateQueries({ queryKey: ["workloads"] })
  const metrics = [
    { label: "Workloads", count: scoped.length, icon: Layers3, text: "text-steel-700" },
    { label: "Ready", count: scoped.filter(w => w.phase === "Ready").length, icon: Cpu, text: "text-status-healthy-text" },
    { label: "Needs attention", count: scoped.filter(w => ["Failed", "Degraded"].includes(w.phase)).length, icon: CircleAlert, text: "text-status-degraded-text" },
    { label: "With usage samples", count: scoped.filter(w => w.usage).length, icon: Activity, text: "text-steel-700" },
  ]
  const selectWorkload = (uid: string) => {
    setSelectedUid(uid)
    if (window.matchMedia("(max-width: 1279px)").matches) {
      details.current?.focus({ preventScroll: true })
      details.current?.scrollIntoView({ block: "start" })
    }
  }
  return <div className="min-w-0">
    <div className="flex flex-wrap items-center justify-between gap-3 border-b border-rule bg-card px-4 py-4 sm:px-[22px]">
      <div><p className="mb-1 font-mono text-meta text-muted-foreground">Fleet / Compute</p>
        <h1 className="font-cond text-title leading-none font-semibold">Workloads</h1>
        <p className="mt-1.5 text-sm text-muted-foreground">Inspect sandbox instances, resource usage, and execution history.</p></div>
      <div className="flex gap-2"><ConsoleButton aria-label="Refresh workloads" onClick={refresh}><RefreshCw size={14}/></ConsoleButton>
        <ConsoleButton tone="primary" onClick={() => setAction({ kind: "create", namespace: scope.projects[0]?.namespace || namespace, project: scope.projects[0]?.name ?? "" })}><Plus size={15}/>Create workload</ConsoleButton></div>
    </div>
    <div className="space-y-4 p-4 sm:px-[22px]">
      {notice && <p role="status" className="border-l-2 border-status-healthy-line bg-card px-3 py-2 text-sm">{notice}</p>}
      <dl aria-label="Workload counts" className="grid grid-cols-2 gap-px border border-rule bg-rule lg:grid-cols-4">
        {metrics.map(m => <div key={m.label} className="flex min-w-0 items-center justify-between gap-2 bg-card px-3 py-3 sm:px-4">
          <div><dt className="text-sm font-medium text-muted-foreground">{m.label}</dt><dd className="mt-1 font-cond text-3xl leading-none font-semibold tabular-nums">{list.isSuccess ? m.count : "—"}</dd></div>
          <m.icon aria-hidden size={19} strokeWidth={1.5} className={m.text}/></div>)}
      </dl>
      <div className="grid items-start gap-4 xl:grid-cols-[minmax(0,1.3fr)_minmax(21rem,1fr)]">
        <div ref={inventory} tabIndex={-1} className="min-w-0 scroll-mt-3">
          <Blueprint><BoardHeader title="Workload inventory" meta={list.isSuccess ? `${filtered.length} of ${scoped.length}` : undefined}/>
            <div className="flex flex-wrap items-center gap-2 border-b border-rule p-3">
              <SearchField label="Filter workloads" hideLabel placeholder="Filter workloads…" value={search} onChange={setSearch} className="min-w-[9rem] flex-1"/>
              <select aria-label="Filter by phase" className={selectStyle} value={phase} onChange={e => setPhase(e.target.value)}><option value="">All phases</option>{phases.map(x => <option key={x}>{x}</option>)}</select>
              <select aria-label="Filter by provider" className={selectStyle} value={provider} onChange={e => setProvider(e.target.value)}><option value="">All providers</option>{providers.map(x => <option key={x}>{x}</option>)}</select>
            </div>
            {list.isError ? <div role="alert" className="p-4"><strong>Inventory unavailable</strong><p className="mt-1 break-words text-sm">{list.error.message}</p><ConsoleButton className="mt-3" onClick={refresh}>Retry inventory</ConsoleButton></div>
              : list.isPending ? <p role="status" className="p-4 text-sm">Loading workload inventory…</p>
              : !filtered.length ? <p className="p-5 text-sm text-muted-foreground">{unsupportedScope ? "Clear cluster or stage scope to see compute workloads." : scoped.length ? "No workloads match these filters." : "No workloads in this scope."}</p>
              : <table className="w-full table-fixed text-left"><thead className="border-b border-rule bg-inset text-xs text-muted-foreground"><tr>
                <th className="w-[52%] px-3 py-2 font-medium sm:w-[45%]">Workload / project</th><th className="hidden px-2 py-2 font-medium sm:table-cell">Provider</th><th className="px-3 py-2 text-right font-medium">Phase</th>
              </tr></thead><tbody className="divide-y divide-rule">{filtered.map(w => <tr key={w.uid} className={w.uid === selected?.uid ? "bg-selected" : "even:bg-zebra"}>
                <td className="border-l-2 px-3 py-2.5 [overflow-wrap:anywhere]" style={{ borderLeftColor: w.uid === selected?.uid ? "var(--primary)" : "transparent" }}>
                  <button className="text-left text-sm font-semibold text-steel-800 hover:underline focus-visible:underline" aria-pressed={w.uid === selected?.uid} onClick={() => selectWorkload(w.uid)}>{w.name}</button>
                  <p className="mt-0.5 font-mono text-xs text-muted-foreground">{w.namespace}/{w.project}</p></td>
                <td className="hidden break-all px-2 text-sm sm:table-cell">{placement(w)}{w.region && <p className="font-mono text-xs text-muted-foreground">{w.region}</p>}</td>
                <td className="px-3 text-right"><StatusPill tone={tone(w.phase)} label={w.phase}/></td>
              </tr>)}</tbody></table>}
          </Blueprint>
        </div>
        <div ref={details} tabIndex={-1} className="min-w-0 scroll-mt-3">
          {selected && <Blueprint><WorkloadDetail key={selected.uid} target={selected} client={client} onAction={setAction} onBack={() => { inventory.current?.focus({ preventScroll: true }); inventory.current?.scrollIntoView({ block: "start" }) }}/></Blueprint>}
        </div>
      </div>
    </div>
    {action && <WorkloadForm action={action} client={client} onClose={() => setAction(null)} onSuccess={(message, uid) => {
      if (uid) setSelectedUid(uid)
      setNotice(message); setAction(null); refresh()
    }}/>}
  </div>
}

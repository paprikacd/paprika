"use client"

import { keepPreviousData, useQuery, useQueryClient } from "@tanstack/react-query"
import { Plus, RefreshCw } from "lucide-react"
import Link from "next/link"
import { useSearchParams } from "next/navigation"
import { useMemo, useState } from "react"

import { usePublishConsoleScope } from "@/components/layout/console-header"
import { LineRule } from "@/components/line/line-link"
import { LineState } from "@/components/line/line-state"
import { PageHead } from "@/components/line/page-head"
import { PickTabs, RosterTools } from "@/components/line/roster"
import { useReturnFocus } from "@/components/line/use-return-focus"
import { ConsoleButton, consoleButtonClass } from "@/components/ui/console-button"
import { SearchField } from "@/components/ui/search-field"
import type { Workload } from "@/gen/paprika/v1/workloads_pb"
import { getFleetClient } from "@/lib/fleet-client"
import { parseFleetQuery } from "@/lib/fleet-query"
import { FLEET_REFRESH_INTERVAL_MS, FOCUSED_REFRESH_INTERVAL_MS } from "@/lib/fleet-refresh"
import { QUERY_STALE_TIME } from "@/lib/query-provider"
import { providerName } from "../compute/compute-model"
import { ageText } from "../compute/machine-model"
import { inTrouble, phaseWord, workloadsSay } from "./life"
import { WorkloadDetail } from "./workload-detail"
import { WorkloadForm, type WorkloadAction } from "./workload-form"
import { projectFacets, type WorkloadClient } from "./workload-model"
import { workloadInventoryInterval, type WorkloadObservation } from "./workload-observation"
import { WorkloadTable } from "./workload-table"

const empty: Workload[] = []
const phases = ["Pending", "Provisioning", "Ready", "Degraded", "Failed", "Terminating"]
const selectStyle = "h-[34px] min-w-0 max-w-full rounded-[4px] border border-rule-strong bg-card px-2 text-console pointer-coarse:h-11"
// Trouble first, then what is on its way, then what is well.
const order = ["Failed", "Degraded", "Provisioning", "Pending", "Ready", "Terminating"]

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
    staleTime: QUERY_STALE_TIME.LIVE_DETAIL_MS,
    placeholderData: keepPreviousData,
    refetchInterval: query => listInterval(query.state.data?.workloads, query.state.status === "error"), retry: false,
  })
  const items = list.isSuccess ? list.data.workloads : empty
  const facets = useMemo(() => projectFacets(items), [items])
  usePublishConsoleScope({ facets, refreshedAt: list.dataUpdatedAt || undefined, isRefreshing: list.isFetching, intervalMs: listInterval(items, list.isError) })
  const [phase, setPhase] = useState("")
  const [provider, setProvider] = useState("")
  const [action, setAction] = useState<WorkloadAction | null>(null)
  // What the last action did, and the workload it was about.
  const [notice, setNotice] = useState({ text: "", uid: "" })
  const opened = params.get("workload") ?? ""
  useReturnFocus(opened)

  function hrefFor(uid: string) {
    const next = new URLSearchParams(params.toString())
    if (uid) next.set("workload", uid)
    else next.delete("workload")
    const query = next.toString()
    return "/dashboard/workloads/" + (query ? "?" + query : "")
  }
  const refresh = () => void qc.invalidateQueries({ queryKey: ["workloads"] })
  const form = action && <WorkloadForm action={action} client={client} onClose={() => setAction(null)} onSuccess={(message, uid, runName) => {
    if (uid) {
      const until = Date.now() + FOCUSED_REFRESH_INTERVAL_MS
      setObservation(runName ? { kind: "run", uid, name: runName, until } : { kind: "create", uid, until })
    }
    setNotice({ text: message, uid: uid ?? (action.kind === "create" ? "" : action.target.uid) })
    setAction(null)
    refresh()
  }}/>

  const target = items.find(item => item.uid === opened)
  const said = notice.text && (!opened || notice.uid === opened) ? <p role="status" className="pt-3 font-medium">{notice.text}</p> : null
  if (opened && list.isSuccess) {
    return <>
      {target
        ? <WorkloadDetail key={target.uid} target={target} client={client} observation={target.uid === observation?.uid ? observation : undefined} notice={said} back={hrefFor("")} onAction={setAction}/>
        : <>
          <PageHead title="Workload" crumbs={[{ label: "Workload" }]} line={false} actions={<Link href={hrefFor("")} className={consoleButtonClass()}>All workloads</Link>}/>
          {said}
          <LineState kind="empty" title="This workload is not here any more" className="mt-6">It has ended, or it is in a namespace you are not looking at.</LineState>
        </>}
      {form}
    </>
  }

  const unsupportedScope = scope.clusters.length > 0 || scope.stages.length > 0
  const scoped = unsupportedScope ? empty : items.filter(w => !scope.projects.length || scope.projects.some(p => p.namespace === w.namespace && p.name === w.project))
  const term = scope.q.trim().toLowerCase()
  const filtered = scoped.filter(w =>
    (!phase || (phase === "attention" ? inTrouble(w) : w.phase === phase)) &&
    (!provider || w.adapter === provider) &&
    (!term || [w.name, w.namespace, w.project, w.adapter, w.image, w.region].some(x => x.toLowerCase().includes(term)))
  ).sort((a, b) => order.indexOf(a.phase) - order.indexOf(b.phase) || a.name.localeCompare(b.name))
  const providers = [...new Set(scoped.map(w => w.adapter).filter(Boolean))].sort()
  const measured = scoped.filter(w => w.usage)
  const oldest = Math.min(...measured.map(w => Date.parse(w.usage?.observedAt ?? "")).filter(Number.isFinite))
  function clearFilters() {
    setPhase("")
    setProvider("")
    setSearch("")
  }

  return <div className="min-w-0">
    <PageHead
      title="Workloads"
      line={false}
      say={list.isSuccess && !unsupportedScope ? workloadsSay(scoped) : undefined}
      actions={<>
        <Link href={`/dashboard/compute/${namespace && `?namespace=${encodeURIComponent(namespace)}`}`} className={consoleButtonClass("quiet")}>The machines under them</Link>
        <ConsoleButton aria-label="Refresh workloads" className="w-9 px-0 pointer-coarse:w-11 pointer-coarse:px-0" onClick={refresh}><RefreshCw size={15} aria-hidden/></ConsoleButton>
        <ConsoleButton tone="primary" onClick={() => setAction({ kind: "create", namespace: scope.projects[0]?.namespace || namespace, project: scope.projects[0]?.name ?? "" })}><Plus size={15} aria-hidden/>Create workload</ConsoleButton>
      </>}
    />
    {said}
    {list.isError ? <LineState kind="error" title="The workloads could not be read" className="mt-6" action={<ConsoleButton onClick={refresh}>Try again</ConsoleButton>}>{list.error.message}</LineState>
      : list.isPending ? <LineState kind="loading" title="Reading workloads" className="mt-6"/>
      : <>
        <RosterTools>
          <PickTabs label="Workloads by state" className="mr-auto" value={phase} onValueChange={setPhase} options={[
            { value: "", label: "All", count: scoped.length },
            { value: "attention", label: "In trouble", count: scoped.filter(inTrouble).length },
            { value: "Ready", label: "Ready", count: scoped.filter(w => w.phase === "Ready").length },
          ]}/>
          <select aria-label="Filter by phase" className={selectStyle} value={phase} onChange={e => setPhase(e.target.value)}>
            <option value="">Any state</option><option value="attention">In trouble</option>{phases.map(x => <option key={x} value={x}>{phaseWord(x)}</option>)}
          </select>
          <select aria-label="Filter by provider" className={selectStyle} value={provider} onChange={e => setProvider(e.target.value)}>
            <option value="">Any provider</option>{providers.map(x => <option key={x} value={x}>{providerName(x)}</option>)}
          </select>
          <SearchField label="Filter workloads" hideLabel placeholder="Name, project or image" value={params.get("q") ?? ""} onChange={setSearch} className="w-full sm:w-[220px]"/>
        </RosterTools>
        {!filtered.length ? <LineState kind="empty" title={unsupportedScope ? "Workloads have no cluster or stage" : scoped.length ? "No workloads match these filters" : "No workloads in this scope"} className="mt-1"
          action={scoped.length > 0 ? <ConsoleButton onClick={clearFilters}>Clear the filters</ConsoleButton> : undefined}>
          {unsupportedScope ? "Clear the cluster or stage at the top of the page to see them." : scoped.length ? undefined : "Create one to run commands in a sandbox."}
        </LineState> : <>
          <LineRule/>
          <WorkloadTable items={filtered} now={list.dataUpdatedAt} namespace={namespace} hrefFor={hrefFor}/>
          <p className="pt-5 text-note text-muted-foreground">
            {filtered.length} of {scoped.length}. {measured.length === 0 ? "None has a reading." : `${measured.length} ${measured.length === 1 ? "has" : "have"} a reading${Number.isFinite(oldest) ? `, up to ${ageText(Math.max(0, list.dataUpdatedAt - oldest))} old` : ""}.`} Use is a share of what each one asked for.
          </p>
        </>}
      </>}
    {form}
  </div>
}

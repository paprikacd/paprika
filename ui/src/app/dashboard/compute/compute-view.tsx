"use client"

import { RefreshCw } from "lucide-react"
import Link from "next/link"
import { useState } from "react"

import { LineRule } from "@/components/line/line-link"
import { LineState } from "@/components/line/line-state"
import { PageHead, PageLoading } from "@/components/line/page-head"
import { PickTabs, RosterTools } from "@/components/line/roster"
import { useReturnFocus } from "@/components/line/use-return-focus"
import { ConsoleButton, consoleButtonClass } from "@/components/ui/console-button"
import { SearchField } from "@/components/ui/search-field"
import { Seg } from "@/components/ui/seg"
import { providerName, runtimes } from "./compute-model"
import { ComputePodDetail } from "./compute-pod-detail"
import { computeHref, setRoute, useComputeRoute } from "./compute-route"
import { MachineDetail } from "./machine-detail"
import { machinesSay, needsLook, sortMachines } from "./machine-model"
import { MachineTable, PodTable } from "./machine-tables"
import { NamespaceField } from "./namespace-field"
import { useInventory } from "./use-compute"

const manyNames: Record<string, string> = { sandbox: "Sandboxes", instance: "Instances" }

export function ComputeView() {
  const route = useComputeRoute()
  const { namespace } = route
  const inventory = useInventory(namespace)
  const [search, setSearch] = useState("")
  useReturnFocus(route.pod || route.machine)

  if (inventory.isPending) return <PageLoading title="Compute">Reading machines</PageLoading>
  const refresh = () => void inventory.refetch()
  if (inventory.isError) {
    return <>
      <PageHead title="Compute" line={false}/>
      <LineState kind="error" title="The machines could not be read" className="mt-6"
        action={<ConsoleButton onClick={refresh}>Try again</ConsoleButton>}>{inventory.error.message}</LineState>
    </>
  }

  const { workers, pods } = inventory.data
  const now = inventory.dataUpdatedAt
  const back = computeHref({ namespace, runtime: route.runtime ?? undefined, provider: route.provider, attention: route.attention, pods: route.pods })
  const missing = (what: string, name: string) => <>
    <PageHead title={name || what} crumbs={[{ label: name || what }]} line={false}
      actions={<Link href={back} className={consoleButtonClass()}>All machines</Link>}/>
    <LineState kind="empty" title={`This ${what.toLowerCase()} is not here any more`} className="mt-6">
      It has gone, or it is in a namespace you are not looking at.
    </LineState>
  </>
  if (route.pod) {
    const pod = pods.find(item => item.uid === route.pod)
    return pod ? <ComputePodDetail key={pod.uid} target={pod} pods={pods} namespace={namespace} tab={route.tab} back={back}/> : missing("Pod", "")
  }
  if (route.machine) {
    const machine = workers.find(item => item.name === route.machine)
    return machine
      ? <MachineDetail key={machine.name} worker={machine} pods={pods} now={now} namespace={namespace} back={back} onRefresh={refresh} refreshing={inventory.isFetching}/>
      : missing("Machine", route.machine)
  }

  const look = workers.filter(worker => needsLook(worker, now))
  const lookNames = new Set(look.map(worker => worker.name))
  const listed = route.pods ? pods : workers
  const reported = new Set([...workers, ...pods].map(item => item.runtime))
  const choices = runtimes.filter(item => reported.has(item.id) || route.runtime === item.id)
  const selected = route.attention ? "look" : route.runtime === null ? "all" : "runtime:" + route.runtime
  const inView = (item: { runtime: string; provider: string }) => (route.runtime === null || item.runtime === route.runtime) &&
    (!route.provider || item.provider === route.provider)
  const term = search.trim().toLowerCase()
  const matches = (...words: string[]) => !term || words.some(word => word.toLowerCase().includes(term))
  const machines = sortMachines(workers, now).filter(worker => inView(worker) &&
    (!route.attention || lookNames.has(worker.name)) && matches(worker.name, worker.provider, worker.runtime))
  const visiblePods = pods.filter(pod => inView(pod) &&
    (!route.attention || lookNames.has(pod.worker)) && matches(pod.name, pod.namespace, pod.worker, pod.provider))

  function pick(value: string) {
    setRoute({ attention: value === "look", runtime: value.startsWith("runtime:") ? value.slice(8) : null, provider: null })
  }

  return <>
    <PageHead
      title="Compute"
      line={false}
      say={machinesSay(workers, now)}
      actions={<>
        <Link href={computeHref({ namespace }, "providers/")} className={consoleButtonClass("quiet")}>Compare providers</Link>
        <Link href={`/dashboard/workloads/${namespace && `?namespace=${encodeURIComponent(namespace)}`}`} className={consoleButtonClass()}>What runs on them</Link>
        <ConsoleButton aria-label="Refresh compute inventory" className="w-9 px-0 pointer-coarse:w-11 pointer-coarse:px-0" onClick={refresh}><RefreshCw size={15} aria-hidden/></ConsoleButton>
      </>}
    />
    <RosterTools>
      <PickTabs label="Compute runtime" value={selected} onValueChange={pick} className="mr-auto" options={[
        { value: "all", label: "All", count: listed.length },
        ...(workers.length ? [{ value: "look", label: "Needs a look", count: route.pods ? pods.filter(pod => lookNames.has(pod.worker)).length : look.length }] : []),
        ...choices.map(item => ({ value: "runtime:" + item.id, label: manyNames[item.id] ?? item.name, count: listed.filter(entry => entry.runtime === item.id).length })),
      ]}/>
      <NamespaceField key={namespace} namespace={namespace}/>
      <Seg label="Show" value={route.pods ? "pods" : "machines"} onValueChange={value => setRoute({ pods: value === "pods" })}
        options={[{ value: "machines", label: "Machines" }, { value: "pods", label: "Pods" }]}/>
      <SearchField label={route.pods ? "Filter pods" : "Filter machines"} hideLabel placeholder="Name or provider" value={search} onChange={setSearch} className="w-full sm:w-[180px]"/>
    </RosterTools>
    <LineRule/>
    {route.provider && <p className="flex flex-wrap items-center gap-x-3 pt-3 text-(--text-secondary)">
      Only {providerName(route.provider)}.
      <button type="button" className="cursor-pointer font-medium text-(--text-link) hover:underline pointer-coarse:min-h-11" onClick={() => setRoute({ provider: null })}>Show every provider</button>
    </p>}
    {route.pods
      ? <PodTable pods={visiblePods} namespace={namespace} empty={emptyWords(route.attention, "pods", !!term)}/>
      : <MachineTable workers={machines} now={now} namespace={namespace} empty={emptyWords(route.attention, "machines", !!term)}/>}
    <p className="flex flex-wrap gap-x-6 gap-y-2 pt-5 text-note text-muted-foreground">
      <span className="mr-auto max-w-[70ch]">A Kubernetes machine is measured against what it can hand out, a sandbox machine against its whole size.</span>
      <Link href={computeHref({ namespace }, "sandboxes/")} className="font-medium">Sandbox machines and their places</Link>
    </p>
  </>
}

function emptyWords(attention: boolean, noun: string, filtered: boolean) {
  if (filtered) return `No ${noun} match this filter.`
  return attention ? noun === "machines" ? "No machine needs a look." : "No pods on a machine that needs a look." : `No ${noun} reported here.`
}

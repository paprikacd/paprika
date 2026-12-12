"use client"

import { useQuery } from "@tanstack/react-query"
import { RefreshCw } from "lucide-react"
import Link from "next/link"
import { useSearchParams } from "next/navigation"
import { useEffect, useRef, useState, type FormEvent } from "react"

import { Blueprint, BoardHeader } from "@/components/ui/blueprint"
import { BreadcrumbTrail } from "@/components/ui/breadcrumb-trail"
import { ConsoleButton } from "@/components/ui/console-button"
import { StatusPill } from "@/components/ui/status-chip"
import type { ComputePod } from "@/gen/paprika/v1/workloads_pb"
import { getFleetClient } from "@/lib/fleet-client"
import { FOCUSED_REFRESH_INTERVAL_MS } from "@/lib/fleet-refresh"
import { PageBand } from "../rollouts/rollout-chrome"
import { charge, cpu, memory, timestamp, tone } from "../workloads/workload-model"
import { agentName, hostedSandboxProviders, providerName, runtimes } from "./compute-model"
import { ComputePodDetail } from "./compute-pod-detail"
import { ComputeVMDetail, ComputeVMRow, vmNeedsAttention } from "./compute-vm"
import { ProviderComparison, ProviderMark } from "./provider-comparison"
import { startupDuration } from "./provider-evidence"

const boardId = (mode: string, provider: string) => "compute-" + encodeURIComponent(JSON.stringify([mode, provider]))

function NamespacePicker({ namespace }: {namespace: string}) {
  const [input, setInput] = useState(namespace)
  function submit(event: FormEvent) {
    event.preventDefault()
    const name = input.trim()
    const url = new URL(window.location.href)
    if (name) url.searchParams.set("namespace", name)
    else url.searchParams.delete("namespace")
    window.history.replaceState(null, "", url)
  }
  return <form onSubmit={submit} className="flex flex-wrap items-end gap-2">
    <label className="grid gap-1 text-xs font-medium">Namespace
      <input placeholder="All namespaces" pattern="[a-z0-9]([a-z0-9\-]{0,61}[a-z0-9])?" maxLength={63} value={input}
        onChange={event => setInput(event.target.value)} className="h-9 w-48 border border-rule bg-card px-2 font-mono text-sm" />
    </label>
    <ConsoleButton type="submit">Show namespace</ConsoleButton>
  </form>
}

export function ComputeView() {
  const namespace = useSearchParams().get("namespace") || ""
  return <ComputeInventory key={namespace} namespace={namespace} />
}

function ComputeInventory({namespace}: {namespace: string}) {
  const [openTrace, setOpenTrace] = useState(false)
  const [runtime, setRuntime] = useState<string | null>(null)
  const [sandboxProvider, setSandboxProvider] = useState("")
  const [selected, setSelected] = useState("")
  const [selectedVM, setSelectedVM] = useState("")
  const vmPanel = useRef<HTMLElement>(null)
  const [attentionOnly, setAttentionOnly] = useState(false)
  const inventory = useQuery({
    queryKey: ["compute", "inventory", namespace],
    queryFn: ({ signal }) => getFleetClient().listCompute({ namespace }, { signal }),
    refetchInterval: FOCUSED_REFRESH_INTERVAL_MS, retry: false,
  })
  const showCharges = runtime === null && !attentionOnly
  const charges = useQuery({
    queryKey: ["workloads", "inventory", namespace],
    queryFn: ({signal}) => getFleetClient().listWorkloads({ namespace }, { signal }),
    enabled: showCharges && inventory.isSuccess,
    refetchInterval: FOCUSED_REFRESH_INTERVAL_MS, retry: false,
  })
  const allWorkers = inventory.data?.workers ?? []
  const allPods = inventory.data?.pods ?? []
  const vms = allWorkers.filter(worker => worker.vm || worker.runtime === "sandbox")
  const attention = vms.filter(vmNeedsAttention)
  const workerNames = new Set(attention.map(worker => worker.name))
  const workers = attentionOnly ? attention : allWorkers
  const pods = attentionOnly ? allPods.filter(pod => workerNames.has(pod.worker)) : allPods
  const reported = new Set([...allWorkers.map(w => w.runtime), ...allPods.map(p => p.runtime)])
  const runtimeChoices = runtimes.filter(item => item.id !== "" || reported.has(""))
  const visibleRuntimes = runtimeChoices.filter(item => runtime === null ? reported.has(item.id) : runtime === item.id)
  const inScope = (item: {runtime: string}) => runtime === null || item.runtime === runtime
  const visible = (item: {runtime: string; provider: string}) => inScope(item) &&
    (item.runtime !== "sandbox" || !sandboxProvider || item.provider === sandboxProvider)
  const pod = pods.find(p => p.uid === selected && visible(p))
  const vm = workers.find(w => w.name === selectedVM && visible(w))
  const visibleVM = vm?.name
  useEffect(() => {
    if (visibleVM && window.matchMedia("(max-width: 1279px)").matches) vmPanel.current?.focus()
  }, [visibleVM])
  function inspect(mode: string, provider: string) {
    selectSandboxProvider(mode === "sandbox" ? provider : "")
    requestAnimationFrame(() => document.getElementById(boardId(mode, provider))?.focus())
  }
  function selectPod(uid: string, trace = false) {
    setOpenTrace(trace)
    if (trace) setSandboxProvider("")
    requestAnimationFrame(() => document.getElementById("compute-pod-detail")?.focus())
    setSelectedVM("")
    setSelected(uid)
  }
  function selectVM(name: string) {
    setSelected("")
    setSelectedVM(name)
  }
  function selectSandboxProvider(provider: string) {
    setSandboxProvider(provider)
    setSelected("")
    setSelectedVM("")
  }
  return <>
    <PageBand
      title="Compute"
      breadcrumb={<BreadcrumbTrail items={[{ label: "Fleet", href: "/dashboard/" }, { label: "Compute" }]}/>}
      subline="Workers and containers by runtime and provider"
      actions={<ConsoleButton aria-label="Refresh compute inventory" onClick={() => {void inventory.refetch(); if (showCharges) void charges.refetch()}}><RefreshCw size={14} aria-hidden/></ConsoleButton>}
    />
    <div className="space-y-4 px-4 pb-8 pt-5 sm:px-[22px]">
      <div className="flex flex-wrap items-end justify-between gap-3">
        <NamespacePicker key={namespace} namespace={namespace}/>
        <Link href="/dashboard/workloads/" className="text-sm font-semibold text-steel-700 underline underline-offset-4">Sandbox workloads</Link>
      </div>
      {inventory.isPending && <p role="status">Loading compute inventory…</p>}
      {inventory.isError && <p role="alert" className="text-sm text-status-failed-text">{inventory.error.message}</p>}
      {inventory.isSuccess && <>
        <div className="flex flex-wrap items-center justify-between gap-3 border-b border-rule pb-3">
          <div role="group" aria-label="Compute runtime" className="flex flex-wrap gap-2">
            <ConsoleButton tone={runtime === null ? "primary" : undefined} aria-pressed={runtime === null} onClick={() => {setRuntime(null); setAttentionOnly(false); selectSandboxProvider("")}}>All runtimes</ConsoleButton>
            {runtimeChoices.map(item => <ConsoleButton key={item.id} tone={runtime === item.id ? "primary" : undefined} aria-pressed={runtime === item.id} onClick={() => { setRuntime(item.id); setAttentionOnly(false); selectSandboxProvider("") }}>{item.name}</ConsoleButton>)}
          </div>
          {vms.length > 0 && <ConsoleButton aria-pressed={attentionOnly} tone={attentionOnly ? "primary" : undefined} onClick={() => {setAttentionOnly(!attentionOnly); setRuntime(null); selectSandboxProvider("")}}>
            VMs needing attention ({attention.length})
          </ConsoleButton>}
        </div>
        <ProviderComparison workers={workers.filter(inScope)} pods={pods.filter(inScope)}
          workloads={showCharges && charges.isSuccess ? charges.data.workloads : undefined}
          chargeError={showCharges && charges.isError} observedAt={inventory.dataUpdatedAt}
          chargesAt={showCharges && charges.isSuccess ? charges.dataUpdatedAt : undefined}
          namespace={namespace} runtime={runtime} attentionOnly={attentionOnly}
          onInspect={inspect} onPod={uid => {setSandboxProvider(""); selectPod(uid)}} onTrace={uid => selectPod(uid, true)}/>
        {visibleRuntimes.length === 0 && <p className="text-sm text-muted-foreground">No compute workers or Pods match this view.</p>}
        <div className={pod || vm ? "grid min-w-0 items-start gap-4 xl:grid-cols-[minmax(0,1.25fr)_minmax(22rem,1fr)]" : "min-w-0"}>
          <div className="min-w-0 space-y-4">
            {attentionOnly && !attention.length && <p className="text-sm text-muted-foreground">No registered VMs need attention.</p>}
            {visibleRuntimes.map(group => {
              const runtimeWorkers = workers.filter(w => w.runtime === group.id)
              const runtimePods = pods.filter(p => p.runtime === group.id)
              const reportedProviders = Array.from(new Set([...runtimeWorkers.map(w => w.provider), ...runtimePods.map(p => p.provider)])).sort()
              const showSandboxProviders = group.id === "sandbox" && !attentionOnly
              const providers = showSandboxProviders && sandboxProvider ? reportedProviders.filter(provider => provider === sandboxProvider) : reportedProviders
              if (attentionOnly && providers.length === 0) return null
              return <section key={group.id} aria-label={group.name} className="space-y-3">
                <h2 className="font-cond text-xl font-semibold">{group.name}</h2>
                {showSandboxProviders && <div role="group" aria-label="Sandbox providers" className="flex flex-wrap gap-2">
                  <ConsoleButton aria-pressed={!sandboxProvider} tone={!sandboxProvider ? "primary" : undefined} onClick={() => selectSandboxProvider("")}>All providers</ConsoleButton>
                  {Array.from(new Set([...hostedSandboxProviders, ...reportedProviders.filter(Boolean)])).map(provider => {
                    const workerCount = runtimeWorkers.filter(worker => worker.provider === provider).length
                    return <ConsoleButton key={provider} aria-pressed={sandboxProvider === provider}
                      className="gap-2" tone={sandboxProvider === provider ? "primary" : undefined} onClick={() => selectSandboxProvider(provider)}>
                      <ProviderMark provider={provider}/>
                      {providerName(provider)}
                      <span className="tabular-nums opacity-80">{workerCount} {workerCount === 1 ? "worker" : "workers"}</span>
                    </ConsoleButton>
                  })}
                </div>}
                {providers.length === 0 && <p className="text-sm text-muted-foreground">{showSandboxProviders && sandboxProvider
                  ? `No ${providerName(sandboxProvider)} workers or Pods registered in this view.`
                  : "No workers or Pods reported for this runtime."}</p>}
                {providers.map(provider => {
                  const groupWorkers = runtimeWorkers.filter(w => w.provider === provider)
                  const groupPods = runtimePods.filter(p => p.provider === provider)
                  const label = providerName(provider)
                  const ready = groupWorkers.filter(w => w.health === "Ready").length
                  return <Blueprint key={provider} className="scroll-mt-28" tabIndex={-1} id={boardId(group.id, provider)}>
                    <BoardHeader title={label} meta={`${ready}/${groupWorkers.length} workers ready · ${groupPods.length} ${groupPods.length === 1 ? "Pod" : "Pods"}`}/>
                    {groupWorkers.length > 0 && <ul aria-label={`${group.name} ${label} workers`} className="divide-y divide-rule">
                      {groupWorkers.map(worker => worker.vm || group.id === "sandbox"
                        ? <ComputeVMRow key={worker.name} worker={worker} selected={worker.name === selectedVM} onSelect={() => selectVM(worker.name)}/>
                        : <li key={worker.name} className="space-y-1 px-3 py-2.5">
                        <div className="flex flex-wrap items-center justify-between gap-2">
                          <strong className="break-all text-sm">{worker.name}</strong>
                          <StatusPill tone={worker.health === "Not ready" ? "degraded" : tone(worker.health)} label={worker.health}/>
                        </div>
                        <dl className="grid gap-x-4 gap-y-1 text-xs sm:grid-cols-2">
                          <div><dt className="inline text-muted-foreground">Allocatable </dt><dd className="inline">{cpu(worker.allocatableCpuMillicores)} · {memory(worker.allocatableMemoryBytes)} · {worker.allocatablePods} Pods</dd></div>
                          <div><dt className="inline text-muted-foreground">{group.id === "kubernetes" ? "Node usage" : "Worker VM usage"} </dt><dd className="inline">{cpu(worker.usage?.cpuMillicores)} · {memory(worker.usage?.memoryBytes)}</dd></div>
                          {worker.hourlyRate && <div><dt className="inline text-muted-foreground">Rate / hour </dt><dd className="inline">{charge(worker.hourlyRate)}</dd></div>}
                          {worker.assignedPods !== undefined && <div><dt className="inline text-muted-foreground">Assigned Pods </dt><dd className="inline">{worker.assignedPods}/{worker.allocatablePods}</dd></div>}
                          {worker.workerAgent && <div><dt className="inline text-muted-foreground">Worker agent </dt><dd className="inline">{agentName(worker.workerAgent)}</dd></div>}
                          <div><dt className="inline text-muted-foreground">Heartbeat </dt><dd className="inline">{timestamp(worker.heartbeatAt)}</dd></div>
                          {worker.usage && <div><dt className="inline text-muted-foreground">Sample </dt><dd className="inline">{timestamp(worker.usage.observedAt)}</dd></div>}
                          {worker.health !== "Ready" && worker.reason && <div><dt className="inline text-muted-foreground">Reason </dt><dd className="inline break-all">{worker.reason}</dd></div>}
                        </dl>
                      </li>)}
                    </ul>}
                    {groupPods.length ? <ul aria-label={`${group.name} ${label} Pods`} className="divide-y divide-rule border-t border-rule">
                      {groupPods.map(item => <PodRow key={item.uid} item={item} showNamespace={!namespace} selected={item.uid === selected} onSelect={selectPod}/>)}
                    </ul> : <p className="border-t border-rule px-3 py-3 text-sm text-muted-foreground">No Pods in this namespace.</p>}
                  </Blueprint>
                })}
              </section>
            })}
          </div>
          {pod && <Blueprint id="compute-pod-detail" className="scroll-mt-28" tabIndex={-1}><ComputePodDetail key={pod.uid + String(openTrace)} initialTab={openTrace ? "Trace" : "Containers"} target={pod} onClose={() => setSelected("")}/></Blueprint>}
          {vm && <Blueprint id="compute-vm-detail" ref={vmPanel} tabIndex={-1} aria-label={`VM details for ${vm.name}`}><ComputeVMDetail worker={vm}
            pods={pods.filter(item => item.worker === vm.name && item.runtime === vm.runtime && item.provider === vm.provider)} onClose={() => {
              setSelectedVM("")
              document.getElementById(`compute-vm-${vm.name}`)?.focus()
            }} onSelectPod={selectPod}/></Blueprint>}
        </div>
      </>}
    </div>
  </>
}

function PodRow({ item, showNamespace, selected, onSelect }: {item: ComputePod; showNamespace: boolean; selected: boolean; onSelect: (uid: string) => void}) {
  return <li><button aria-pressed={selected} onClick={() => onSelect(item.uid)}
    className="flex w-full flex-wrap items-center justify-between gap-x-4 gap-y-1 px-3 py-3 text-left hover:bg-inset aria-pressed:bg-inset">
    <span className="min-w-0 break-all"><strong className="block text-sm">{showNamespace && `${item.namespace}/`}{item.name}</strong>
      <span className="text-xs text-muted-foreground">{item.worker || "Awaiting placement"} · {item.containers.length} {item.containers.length === 1 ? "container" : "containers"}{item.startupMillis !== undefined && " · Started in " + startupDuration(Number(item.startupMillis))}</span></span>
    <StatusPill tone={tone(item.ready ? "Ready" : item.phase)} label={item.ready ? "Ready" : item.phase}/>
  </button></li>
}

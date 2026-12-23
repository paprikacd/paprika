"use client"

import { RefreshCw } from "lucide-react"
import Link from "next/link"
import { useMemo, useState } from "react"

import { LineState } from "@/components/line/line-state"
import { PageHead, PageLoading } from "@/components/line/page-head"
import { Section } from "@/components/line/section"
import { ConsoleButton, consoleButtonClass } from "@/components/ui/console-button"
import { Seg } from "@/components/ui/seg"
import type { ComputePod } from "@/gen/paprika/v1/workloads_pb"
import { providerName, runtimes } from "../compute-model"
import { computeHref, setRoute, useComputeRoute } from "../compute-route"
import { plural } from "../machine-model"
import { NamespaceField } from "../namespace-field"
import { chargesByAdapter, providerEvidence, startupDuration, type ProviderEvidence } from "../provider-evidence"
import { startupMs, startupSteps } from "../startup-steps"
import { useCharges, useInventory } from "../use-compute"
import { ByController, Charges, Figures } from "./comparison-tables"
import { lanes, type Metric } from "./race"
import { RaceDrawing } from "./race-drawing"

const title = "Compare providers"

function exportReport(report: object) {
  const data = JSON.stringify(report, (_, v) => typeof v === "bigint" ? v.toString() : v, 2)
  const url = URL.createObjectURL(new Blob([data], { type: "application/json" }))
  const link = document.createElement("a")
  link.href = url
  link.download = "paprika-compute.json"
  link.click()
  setTimeout(() => URL.revokeObjectURL(url), 1000)
}

export function ProvidersView() {
  const { namespace, runtime } = useComputeRoute()
  const [metric, setMetric] = useState<Metric>("startup")
  const [picked, setPicked] = useState("")
  const inventory = useInventory(namespace)
  // The charges are for sandboxes only, so they go when another runtime is picked.
  const showCharges = runtime === null
  const charges = useCharges(namespace, showCharges && inventory.isSuccess)
  const observedAt = inventory.dataUpdatedAt
  const { workers, pods } = useMemo(() => {
    const inScope = (item: { runtime: string }) => runtime === null || item.runtime === runtime
    return { workers: (inventory.data?.workers ?? []).filter(inScope), pods: (inventory.data?.pods ?? []).filter(inScope) }
  }, [inventory.data, runtime])
  const rows = useMemo(() => providerEvidence(workers, pods, observedAt), [workers, pods, observedAt])
  const byAdapter = useMemo(() => showCharges && charges.isSuccess ? chargesByAdapter(charges.data.workloads) : undefined, [charges.isSuccess, charges.data, showCharges])

  if (inventory.isPending) return <PageLoading title={title}>Reading machines</PageLoading>
  const refresh = () => { void inventory.refetch(); if (showCharges) void charges.refetch() }
  if (inventory.isError) {
    return <>
      <PageHead title={title} line={false}/>
      <LineState kind="error" title="The machines could not be read" className="mt-6"
        action={<ConsoleButton onClick={refresh}>Try again</ConsoleButton>}>{inventory.error.message}</LineState>
    </>
  }
  const reported = new Set([...inventory.data.workers, ...inventory.data.pods].map(item => item.runtime))
  const timed = pods.filter(pod => startupMs(pod) !== undefined).sort((a, b) => Number(startupMs(b)) - Number(startupMs(a)))
  const selected = timed.find(pod => pod.uid === picked) ?? timed[0]
  const chargesAt = showCharges && charges.isSuccess ? charges.dataUpdatedAt : undefined
  const chargeError = showCharges && charges.isError

  return <>
    <PageHead title={title} line={false} say={compareSay(rows, timed, namespace)} actions={<>
      <ConsoleButton tone="quiet" onClick={refresh} disabled={inventory.isFetching}><RefreshCw size={15} aria-hidden/>As of {new Date(observedAt).toLocaleTimeString(undefined, { hour: "2-digit", minute: "2-digit" })}</ConsoleButton>
      <Link href={computeHref({ namespace })} className={consoleButtonClass("quiet")}>All machines</Link>
      <ConsoleButton aria-label="Download comparison as JSON" onClick={() => exportReport({
        namespace: namespace || null, runtime, observedAt: new Date(observedAt).toISOString(),
        population: "current inventory", startupMethod: "creation to last first app container start, nearest rank",
        workersByProvider: rows, sandboxChargesByAdapter: byAdapter,
        chargesObservedAt: chargesAt ? new Date(chargesAt).toISOString() : undefined, chargeError,
      })}>Get it as JSON</ConsoleButton>
    </>}/>
    <div className="flex flex-wrap items-center gap-2.5 pt-3.5 pb-3">
      <span className="text-note text-muted-foreground">Race on</span>
      <Seg label="Compare providers by" value={metric} onValueChange={setMetric}
        options={[{ value: "startup", label: "Start time" }, { value: "cpu", label: "Processor" }, { value: "memory", label: "Memory" }]}/>
      <span className="text-note text-muted-foreground sm:pl-2.5">among</span>
      <Seg label="Compute runtime" value={runtime === null ? "all" : "runtime:" + runtime} onValueChange={value => setRoute({ runtime: value === "all" ? null : value.slice(8) })}
        options={[{ value: "all", label: "Everything" }, ...runtimes.filter(item => item.id !== "" || reported.has("")).map(item => ({ value: "runtime:" + item.id, label: item.name }))]}/>
      <NamespaceField key={namespace} namespace={namespace} className="sm:ml-auto"/>
    </div>
    {rows.length === 0 && !byAdapter?.length ? <LineState kind="empty" title="Nothing to compare here">
      {namespace ? "No machine or pod in this view has reported. Try another namespace." : "Providers show up here once a machine registers with Paprika."}
    </LineState> : <section aria-label="Provider comparison">
      <RaceDrawing lanes={lanes(rows, pods, metric)} metric={metric} selected={metric === "startup" ? selected?.uid ?? "" : ""} onSelect={setPicked}/>
      {metric === "startup" ? <p className="flex flex-wrap gap-x-5 gap-y-1 pt-4 text-note text-muted-foreground">
        <span className="inline-flex items-center gap-2"><i aria-hidden="true" className="h-1.5 w-5 bg-chart-5"/>finding a place</span>
        <span className="inline-flex items-center gap-2"><i aria-hidden="true" className="h-1.5 w-5 bg-line"/>after that, until every container started</span>
        <span>Pods that are here now, first start only. Kubernetes may round both times to the same second.</span>
      </p> : <p className="pt-4 text-note text-muted-foreground">The latest reading of whole machines. On shared machines it includes other namespaces.</p>}
      <div className="mt-6 grid gap-10 lg:grid-cols-[minmax(0,4fr)_minmax(0,6.4fr)_minmax(0,3.6fr)]">
        {selected ? <Picked pod={selected} timed={timed} namespace={namespace}/> : <Section title="Start times"><p className="text-muted-foreground">No pod in this view was timed.</p></Section>}
        <ByController rows={rows} namespace={namespace}/>
        {showCharges ? <Charges charges={byAdapter} failed={chargeError} at={chargesAt} namespace={namespace}/> : <Section title="Charged so far"><p className="text-muted-foreground">Only sandboxes are charged. Pick Everything to see it.</p></Section>}
      </div>
      <Figures rows={rows} namespace={namespace}/>
    </section>}
  </>
}

function compareSay(rows: ProviderEvidence[], timed: ComputePod[], namespace: string) {
  const providers = new Set(rows.map(row => row.provider)).size
  const total = rows.reduce((sum, row) => sum + row.pods, 0)
  const first = `${plural(total, "pod")} on ${plural(providers, "provider")}${namespace && ` in ${namespace}`}.`
  if (!timed.length) return `${first} None of them were timed.`
  const half = timed[timed.length - Math.ceil(timed.length / 2)]
  const slowest = timed[0]
  return `${first} Half started within ${startupDuration(startupMs(half))}, and the slowest took ${startupDuration(startupMs(slowest))}, on ${providerName(slowest.provider)}.`
}

function Picked({ pod, timed, namespace }: { pod: ComputePod; timed: ComputePod[]; namespace: string }) {
  const steps = startupSteps(pod)
  const total = startupMs(pod) ?? 0
  const [figure, unit] = startupDuration(total).split(" ")
  return <Section title={<span className="[overflow-wrap:anywhere]">{pod.name}</span>} actions={<Link href={computeHref({ namespace, pod: pod.uid })} className="text-note font-medium">Open the pod</Link>}>
    <p className="pt-1.5 font-cond text-figure leading-[42px] font-semibold tracking-[-0.6px]">{figure}<small className="ml-1 text-[17px] leading-5 font-medium tracking-normal text-muted-foreground">{unit} from asked for to started</small></p>
    <div aria-hidden="true" className="mt-3 flex h-3.5">{steps.map((step, index) => <i key={step.name} className={steps.length > 1 && index === 0 ? "bg-chart-5" : "bg-line"} style={{ width: `${total ? (100 * (step.to - step.from)) / total : 100}%` }}/>)}</div>
    {steps.length > 1 && <dl className="flex justify-between gap-6 pt-2">{steps.map((step, index) => <div key={step.name} className={`flex flex-col-reverse border-l-4 pl-2.5 ${index ? "border-line" : "border-chart-5"}`}>
      <dt className="text-note text-(--text-secondary)">{step.name.toLowerCase()}</dt><dd className="font-cond text-count leading-[22px] font-semibold">{startupDuration(step.to - step.from)}</dd>
    </div>)}</dl>}
    <p className="pt-3 text-note text-(--text-secondary)">{pod.worker ? <>On <Link href={computeHref({ namespace, machine: pod.worker })}>{pod.worker}</Link>.</> : "Not on a machine yet."}{timed.length > 1 && timed[0].uid === pod.uid && ` It is the slowest of ${timed.length}.`}</p>
  </Section>
}

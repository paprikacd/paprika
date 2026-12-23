"use client"

import { RefreshCw } from "lucide-react"
import Link from "next/link"
import { useState } from "react"

import { LineState } from "@/components/line/line-state"
import { PageHead, PageLoading } from "@/components/line/page-head"
import { Facts, Section } from "@/components/line/section"
import { ConsoleButton, consoleButtonClass } from "@/components/ui/console-button"
import { Seg } from "@/components/ui/seg"
import { StatusPill } from "@/components/ui/status-chip"
import type { ComputeWorker, Workload } from "@/gen/paprika/v1/workloads_pb"
import { charge, cpu, memory, timestamp } from "../../workloads/workload-model"
import { agentName, hostedSandboxProviders, providerName } from "../compute-model"
import { computeHref, setRoute, useComputeRoute } from "../compute-route"
import { ageOf, ageText, machineMark, machinesSay, machineUse, needsLook, places, plural, providerMark, sortMachines } from "../machine-model"
import { PodList } from "../machine-tables"
import { NamespaceField } from "../namespace-field"
import { chargesByAdapter, priceTotals } from "../provider-evidence"
import { useCharges, useInventory } from "../use-compute"
import { Berths } from "./berths"

const title = "Sandbox machines"

export function SandboxesView() {
  const { namespace, provider, attention } = useComputeRoute()
  const inventory = useInventory(namespace)
  const charges = useCharges(namespace, inventory.isSuccess)
  const [picked, setPicked] = useState("")

  if (inventory.isPending) return <PageLoading title={title}>Reading machines</PageLoading>
  const refresh = () => { void inventory.refetch(); void charges.refetch() }
  if (inventory.isError) {
    return <>
      <PageHead title={title} line={false}/>
      <LineState kind="error" title="The machines could not be read" className="mt-6"
        action={<ConsoleButton onClick={refresh}>Try again</ConsoleButton>}>{inventory.error.message}</LineState>
    </>
  }
  const now = inventory.dataUpdatedAt
  const all = sortMachines(inventory.data.workers.filter(worker => worker.runtime === "sandbox"), now)
  const pods = inventory.data.pods
  const look = all.filter(worker => needsLook(worker, now))
  const shown = all.filter(worker => (!provider || worker.provider === provider) && (!attention || needsLook(worker, now)))
  const selected = shown.find(worker => worker.name === picked) ?? shown[0]
  const providers = [...new Set([...hostedSandboxProviders, ...all.map(worker => worker.provider)])]
  const rooms = all.map(worker => places(worker, pods))
  const known = rooms.filter(room => room.used !== undefined)
  const count = (key: "used" | "total") => known.reduce((sum, room) => sum + (room[key] ?? 0), 0)

  return <>
    <PageHead title={title} line={false}
      say={<>{machinesSay(all, now)}{known.length > 0 && ` ${count("used")} of ${count("total")} places are taken${known.length < all.length ? ` on the ${known.length} that say` : ""}.`}</>}
      actions={<>
        <ConsoleButton tone="quiet" onClick={refresh} disabled={inventory.isFetching}><RefreshCw size={15} aria-hidden/>As of {new Date(now).toLocaleTimeString(undefined, { hour: "2-digit", minute: "2-digit" })}</ConsoleButton>
        <Link href={computeHref({ namespace }, "providers/")} className={consoleButtonClass("quiet")}>Compare providers</Link>
        <Link href={`/dashboard/workloads/${namespace && `?namespace=${encodeURIComponent(namespace)}`}`} className={consoleButtonClass()}>What runs on them</Link>
      </>}/>
    <div className="flex flex-wrap items-center gap-2.5 pt-3.5 pb-5">
      <Seg label="Sandbox providers" value={provider} onValueChange={value => setRoute({ provider: value })} options={[
        { value: "", label: "All", hint: String(all.length) },
        ...providers.map(value => ({ value, label: providerName(value), hint: String(all.filter(worker => worker.provider === value).length) })),
      ]}/>
      {(look.length > 0 || attention) && <ConsoleButton aria-pressed={attention} onClick={() => setRoute({ attention: !attention })} className="h-[30px]">Needs a look {look.length}</ConsoleButton>}
      <NamespaceField key={namespace} namespace={namespace} className="sm:ml-auto"/>
      <Link href={computeHref({ namespace, runtime: "sandbox" })} className={consoleButtonClass()}>As a table</Link>
    </div>
    {!shown.length ? <LineState kind="empty" title={all.length ? "No machine here matches" : "No sandbox machine is registered"}>
      {all.length ? provider && !attention ? `${providerName(provider)} has no machine registered here.` : "Pick another provider, or all of them." : "A machine shows up here when it registers with Paprika."}
    </LineState> : <>
      <Berths machines={shown} pods={pods} now={now} namespace={namespace} selected={selected?.name ?? ""} onSelect={setPicked}/>
      <div className="mt-6 grid gap-10 lg:grid-cols-[minmax(0,5fr)_minmax(0,4fr)_minmax(0,3.6fr)]">
        {selected && <Picked worker={selected} now={now} namespace={namespace}/>}
        {selected && <Section title={`${plural(places(selected, pods).here.length, "pod")} on it`} actions={<Link href={computeHref({ namespace, runtime: "sandbox", pods: true })} className="text-note font-medium">All sandbox pods</Link>}>
          <PodList pods={places(selected, pods).here} namespace={namespace} label={`Pods on ${selected.name}`} empty="Nothing runs on it that you can see here."/>
        </Section>}
        <Cost machines={all} workloads={charges.isSuccess ? charges.data.workloads : undefined} failed={charges.isError}/>
      </div>
    </>}
  </>
}

function Picked({ worker, now, namespace }: { worker: ComputeWorker; now: number; namespace: string }) {
  const mark = machineMark(worker, now)
  const use = machineUse(worker, now)
  const age = ageOf(worker.usage?.observedAt, now)
  const provider = providerMark(worker, now)
  return <Section title={worker.name} actions={<>
    <StatusPill {...mark}/>
    <Link href={computeHref({ namespace, machine: worker.name })} className="text-note font-medium">Open it</Link>
  </>}>
    {worker.reason && worker.health !== "Ready" && <p className="pb-3 text-name leading-6">{worker.reason === "HeartbeatExpired"
      ? "It should have called in by now. Until it does, nobody can say how its pods are." : worker.reason}</p>}
    <Facts className="pt-1" items={[
      ...(provider ? [{ label: "Provider says", value: provider.label }] : []),
      { label: "Last heard", value: <>{timestamp(worker.heartbeatAt)}{worker.workerAgent && `, through ${agentName(worker.workerAgent)}`}</> },
      { label: "Can hold", value: `${cpu(worker.allocatableCpuMillicores)}, ${memory(worker.allocatableMemoryBytes)}, ${plural(worker.allocatablePods, "pod")}` },
      { label: "Uses now", value: use.fresh ? `${cpu(use.cpu.used)}, ${memory(use.memory.used)}` : age === undefined ? "No reading yet" : `Unknown. The last reading is ${ageText(age)} old` },
      ...(worker.vm?.instanceId ? [{ label: "Instance", value: <span className="font-mono text-note break-all">{worker.vm.instanceId}</span> }] : []),
    ]}/>
  </Section>
}

function Cost({ machines, workloads, failed }: { machines: ComputeWorker[]; workloads?: Workload[]; failed: boolean }) {
  const total = priceTotals(machines.map(worker => worker.hourlyRate))
  const charged = new Map(chargesByAdapter(workloads ?? []).map(row => [row.adapter, row]))
  const names = [...new Set([...machines.map(worker => worker.provider), ...charged.keys()])].sort()
  const money = (amounts: { currency: string; amountMicros: bigint }[]) => amounts.map(amount => <span key={amount.currency} className="block">{charge(amount)}</span>)
  return <Section title="What they cost">
    {total.amounts.length > 0
      ? <p className="flex flex-wrap items-baseline gap-x-2 pt-1 font-cond text-figure leading-[42px] font-semibold tracking-[-0.6px]">{total.amounts.map(charge).join(" and ")}
        <small className="text-[17px] leading-5 font-medium tracking-normal text-muted-foreground">an hour{total.samples < total.total && `, for the ${total.samples} of ${total.total} with a price`}</small></p>
      : <p className="pt-1 text-muted-foreground">No machine here has a price.</p>}
    <table className="mt-2 w-full border-separate border-spacing-0 text-left [&_td]:h-9 [&_td]:border-b [&_td]:border-rule [&_td]:text-right [&_td]:tabular-nums [&_tbody_th]:border-b [&_tbody_th]:border-rule [&_tr:last-child>*]:border-b-0">
      <thead className="text-note text-muted-foreground [&_th]:h-9 [&_th]:border-b [&_th]:border-rule-strong [&_th]:font-medium"><tr>
        <th scope="col">Provider</th><th scope="col" className="text-right">An hour</th><th scope="col" className="text-right">Charged so far</th>
      </tr></thead>
      <tbody>{names.map(name => {
        const rate = priceTotals(machines.filter(worker => worker.provider === name).map(worker => worker.hourlyRate))
        const so = charged.get(name)
        return <tr key={name}>
          <th scope="row" className="font-normal">{name ? providerName(name) : "No place yet"}</th>
          <td>{rate.samples ? money(rate.amounts) : <span className="text-muted-foreground">No price</span>}</td>
          <td>{so?.samples ? <>{money(so.amounts)}{so.samples < so.total && <span className="block text-note text-muted-foreground">{so.samples} of {so.total}</span>}</> : <span className="text-muted-foreground">Not reported</span>}</td>
        </tr>
      })}</tbody>
    </table>
    <p className="pt-2.5 text-note text-muted-foreground">{failed ? "What the sandboxes were charged could not be read. " : "The charge is for the sandboxes, over their whole life. "}The price is for the machines.</p>
  </Section>
}

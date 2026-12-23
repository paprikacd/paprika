"use client"

import { RefreshCw } from "lucide-react"
import Link from "next/link"
import { useState } from "react"

import { PageBody, PageHead } from "@/components/line/page-head"
import { PickTabs, UseBar } from "@/components/line/roster"
import { Facts, Section } from "@/components/line/section"
import { ConsoleButton, consoleButtonClass } from "@/components/ui/console-button"
import type { ComputePod, ComputeWorker } from "@/gen/paprika/v1/workloads_pb"
import { charge, cpu, memory, timestamp } from "../workloads/workload-model"
import { agentName, providerName, runtimeName } from "./compute-model"
import { computeHref } from "./compute-route"
import { LastWord } from "./last-word"
import { machineMark, machineUse, places, plural, providerMark, type MachineUse } from "./machine-model"
import { PodList } from "./machine-tables"

const focusOnOpen = (heading: HTMLHeadingElement | null) => { heading?.focus({ preventScroll: true }) }

export function MachineDetail({ worker, pods, now, namespace, back, onRefresh, refreshing }: {
  worker: ComputeWorker; pods: ComputePod[]; now: number; namespace: string; back: string; onRefresh: () => void; refreshing: boolean
}) {
  const [tab, setTab] = useState<"pods" | "about">("pods")
  const { vm } = worker
  const use = machineUse(worker, now)
  const mark = machineMark(worker, now)
  const provider = providerMark(worker, now)
  const room = places(worker, pods)
  const name = providerName(worker.provider)
  const canHold = `${cpu(worker.allocatableCpuMillicores)}, ${memory(worker.allocatableMemoryBytes)} and ${plural(worker.allocatablePods, "pod")}`

  const about = [
    ["Price", worker.hourlyRate && `${charge(worker.hourlyRate)} an hour`],
    ["Provider", name],
    ["Runs as", runtimeName(worker.runtime)],
    ["Can hold", canHold],
    ["Instance ID", vm?.instanceId && <span className="font-mono text-note">{vm.instanceId}</span>],
    ["Agent on it", worker.workerAgent && agentName(worker.workerAgent)],
    ["Build profile", vm?.buildProfile],
    ["Scratch disk", vm?.scratchEnabled && "On"],
    ["Booted", vm?.bootedAt && timestamp(vm.bootedAt)],
    ["Heartbeat", timestamp(worker.heartbeatAt)],
    ["Inside read", timestamp(worker.usage?.observedAt ?? "")],
    [`${name} read`, vm?.providerObservedAt && timestamp(vm.providerObservedAt)],
    ["Micropod and containerd", worker.agentUsage && `${cpu(worker.agentUsage.cpuMillicores)}, ${memory(worker.agentUsage.memoryBytes)} RSS`],
  ] as const

  return <>
    <PageHead
      title={worker.name}
      titleProps={{ ref: focusOnOpen, tabIndex: -1 }}
      crumbs={[{ label: worker.name }]}
      line={false}
      say={detailSay(worker, provider?.label)}
      actions={<>
        <Link href={back} className={consoleButtonClass("quiet")}>All machines</Link>
        <ConsoleButton onClick={onRefresh} disabled={refreshing}><RefreshCw size={15} aria-hidden/>Ask again</ConsoleButton>
      </>}
    />
    <LastWord worker={worker} now={now}/>
    <PageBody className="gap-10 lg:grid lg:grid-cols-[minmax(0,3.8fr)_minmax(0,5fr)_minmax(0,4.2fr)] [&>[data-slot=section]:first-child]:border-t-2 [&>[data-slot=section]:first-child]:pt-3">
      <Section title={provider ? "Two stories" : "How it is"}>
        {provider && <Story who={`${name} says`} what={provider.label} tone={provider.tone === "healthy" ? undefined : provider.tone}/>}
        <Story who={provider ? "The machine says" : "State"} what={mark.tone === "healthy" || worker.health === "Ready" ? "Ready" : mark.label} tone={worker.health === "Ready" ? undefined : "degraded"}>
          {worker.health !== "Ready" && worker.reason && worker.reason !== "HeartbeatExpired" && <span className="[overflow-wrap:anywhere]">{worker.reason}. </span>}
          {worker.usage && !use.fresh && `When it last reported, it used ${cpu(worker.usage.cpuMillicores)} and ${memory(worker.usage.memoryBytes)}.`}
        </Story>
      </Section>
      <Section title="How full it is">
        <Fullness label="Processor" use={use.cpu} format={cpu} of={vm ? undefined : "it can hand out"}/>
        <Fullness label="Memory" use={use.memory} format={memory} of={vm ? undefined : "it can hand out"}/>
        {vm ? <Fullness label="Disk" use={use.disk} format={memory}/> : <p className="pt-3 text-note text-muted-foreground">Disk is not measured on this machine.</p>}
      </Section>
      <Section aria-label="Assigned workloads" actions={<PickTabs label="Machine views" value={tab} onValueChange={setTab}
        options={[{ value: "pods", label: "On it", count: room.used ?? room.here.length }, { value: "about", label: "About it" }]}/>}>
        {tab === "pods" ? <>
          <p className="pt-1 text-note text-(--text-secondary)">
            {room.used === undefined ? `It has not said how many of its ${room.total} places are taken.` : `${room.used} of ${plural(room.total, "place")} taken.`} It can hold {cpu(worker.allocatableCpuMillicores)} and {memory(worker.allocatableMemoryBytes)}.
            {room.hidden > 0 && ` ${plural(room.hidden, "pod")} on it ${room.hidden === 1 ? "is" : "are"} in namespaces not shown here.`}
          </p>
          <PodList pods={room.here} namespace={namespace} label={`Pods on ${worker.name}`} empty="No pods to show on this machine."/>
          <p className="pt-2.5 text-note font-medium"><Link href={computeHref({ namespace, runtime: worker.runtime, pods: true })}>All {runtimeName(worker.runtime).toLowerCase()} pods</Link></p>
        </> : <Facts className="pt-2" items={about.flatMap(([label, value]) => value ? [{ label, value }] : [])}/>}
      </Section>
    </PageBody>
  </>
}

function detailSay(worker: ComputeWorker, provider?: string) {
  const name = providerName(worker.provider)
  if (worker.health === "Ready") {
    return provider && provider !== "Running, healthy" ? `The machine is ready. ${name} says: ${provider.toLowerCase()}.` : `Ready, and heard from. ${name} provides it.`
  }
  const own = worker.reason === "HeartbeatExpired" ? "The machine itself has stopped talking." : `The machine is ${worker.health.toLowerCase() || "silent"}.`
  return provider ? `${name} says: ${provider.toLowerCase()}. ${own}` : own
}

function Story({ who, what, tone, children }: { who: string; what: string; tone?: string; children?: React.ReactNode }) {
  return <div className="border-b border-rule py-3 last:border-b-0">
    <p className="text-note text-muted-foreground">{who}</p>
    <p className={`font-cond text-[34px] leading-10 font-semibold ${tone === "failed" ? "text-status-failed-text" : tone === "degraded" ? "text-status-degraded-text" : ""}`}>{what}</p>
    {children && <p className="text-note text-(--text-secondary)">{children}</p>}
  </div>
}

function Fullness({ label, use, format, of = "" }: { label: string; use: MachineUse; format: (value?: bigint) => string; of?: string }) {
  return <div className="pt-3.5">
    <p className="mb-1.5 flex flex-wrap items-baseline justify-between gap-x-4">
      <span className="font-cond text-count leading-6 font-semibold">{label}</span>
      <span className="text-(--text-secondary) tabular-nums">{use.used === undefined ? "No reading" : format(use.used)}{use.total !== undefined && `, of ${format(use.total)}`}{of && ` ${of}`}</span>
    </p>
    <UseBar percent={use.percent} missing=""/>
  </div>
}

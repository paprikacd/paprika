import Link from "next/link"

import { Roster, RosterCell, RosterHead, RosterName, rosterNameClass, RosterRow, UseBar } from "@/components/line/roster"
import { openerId } from "@/components/line/use-return-focus"
import { StatusPill } from "@/components/ui/status-chip"
import type { ComputePod, ComputeWorker } from "@/gen/paprika/v1/workloads_pb"
import { charge } from "../workloads/workload-model"
import { providerName, runtimeName } from "./compute-model"
import { computeHref } from "./compute-route"
import { machineMark, machineUse, plural, podMark } from "./machine-model"
import { startupDuration } from "./provider-evidence"

const None = ({ children }: { children: string }) => <p className="py-6 text-(--text-secondary)">{children}</p>

const podCount = (worker: ComputeWorker) => worker.assignedPods === undefined
  ? `room for ${worker.allocatablePods}` : `${worker.assignedPods} of ${worker.allocatablePods}`

export function MachineTable({ workers, now, namespace, empty }: { workers: ComputeWorker[]; now: number; namespace: string; empty: string }) {
  if (!workers.length) return <None>{empty}</None>
  return <Roster label="Machines">
    <thead><tr>
      <RosterHead className="md:w-[19%]">Machine</RosterHead>
      <RosterHead wide className="w-[15%]">Provider</RosterHead>
      <RosterHead className="max-md:text-right md:w-[14%]">State</RosterHead>
      <RosterHead wide className="w-[12%]">Processor</RosterHead>
      <RosterHead wide className="w-[12%]">Memory</RosterHead>
      <RosterHead wide className="w-[12%]">Disk</RosterHead>
      <RosterHead wide end>Pods</RosterHead>
      <RosterHead wide end>An hour</RosterHead>
    </tr></thead>
    <tbody>{workers.map(worker => {
      const use = machineUse(worker, now)
      const mark = machineMark(worker, now)
      return <RosterRow key={worker.name}>
        <RosterName note={<>{providerName(worker.provider)}, {runtimeName(worker.runtime).toLowerCase()}. {use.cpu.percent !== undefined && `Processor ${use.cpu.percent}%. `}{use.memory.percent !== undefined && `Memory ${use.memory.percent}%.`}</>}>
          <Link id={openerId(worker.name)} href={computeHref({ namespace, machine: worker.name })} className={rosterNameClass}>{worker.name}</Link>
        </RosterName>
        <RosterCell wide><span className="text-foreground">{providerName(worker.provider)}</span> {runtimeName(worker.runtime)}</RosterCell>
        <RosterCell className="max-md:text-right"><StatusPill {...mark} className="whitespace-normal"/></RosterCell>
        <RosterCell wide><UseBar percent={use.cpu.percent}/></RosterCell>
        <RosterCell wide><UseBar percent={use.memory.percent}/></RosterCell>
        <RosterCell wide><UseBar percent={use.disk.percent} missing={worker.vm ? "No reading" : "Not measured"}/></RosterCell>
        <RosterCell wide end className="whitespace-nowrap">{podCount(worker)}</RosterCell>
        <RosterCell wide end className="whitespace-nowrap">{worker.hourlyRate ? charge(worker.hourlyRate) : <span className="text-muted-foreground">No price</span>}</RosterCell>
      </RosterRow>
    })}</tbody>
  </Roster>
}

export function PodTable({ pods, namespace, empty }: { pods: ComputePod[]; namespace: string; empty: string }) {
  if (!pods.length) return <None>{empty}</None>
  return <Roster label="Pods">
    <thead><tr>
      <RosterHead className="md:w-[28%]">Pod</RosterHead>
      <RosterHead wide>Namespace</RosterHead>
      <RosterHead wide>Machine</RosterHead>
      <RosterHead wide>Provider</RosterHead>
      <RosterHead className="max-md:text-right">State</RosterHead>
      <RosterHead wide end>Containers</RosterHead>
      <RosterHead wide end>Started in</RosterHead>
    </tr></thead>
    <tbody>{pods.map(pod => <RosterRow key={pod.uid}>
      <RosterName note={`${pod.namespace}, ${pod.worker || "no machine yet"}`}>
        <Link id={openerId(pod.uid)} href={computeHref({ namespace, pod: pod.uid })} className={rosterNameClass}>{pod.name}</Link>
      </RosterName>
      <RosterCell wide>{pod.namespace}</RosterCell>
      <RosterCell wide className="[overflow-wrap:anywhere]">{pod.worker
        ? <Link href={computeHref({ namespace, machine: pod.worker })} className="text-(--text-secondary)">{pod.worker}</Link>
        : <span className="text-muted-foreground">Waiting for a place</span>}</RosterCell>
      <RosterCell wide>{providerName(pod.provider)}</RosterCell>
      <RosterCell className="max-md:text-right"><StatusPill {...podMark(pod)}/></RosterCell>
      <RosterCell wide end>{pod.containers.length}</RosterCell>
      <RosterCell wide end>{pod.startupMillis === undefined ? <span className="text-muted-foreground">Not timed</span> : startupDuration(Number(pod.startupMillis))}</RosterCell>
    </RosterRow>)}</tbody>
  </Roster>
}

/** The pods on one machine, short enough for a column. */
export function PodList({ pods, namespace, label, empty }: { pods: ComputePod[]; namespace: string; label: string; empty: string }) {
  if (!pods.length) return <p className="pt-2 text-muted-foreground">{empty}</p>
  return <ul aria-label={label}>{pods.map(pod => <li key={pod.uid} className="flex items-start gap-3 border-b border-rule py-2.5 last:border-b-0">
    <div className="mr-auto min-w-0">
      <Link href={computeHref({ namespace, pod: pod.uid })} className="font-cond text-count leading-6 font-semibold text-foreground [overflow-wrap:anywhere] pointer-coarse:py-2.5">{pod.name}</Link>
      <p className="text-note leading-[18px] text-(--text-secondary)">
        {pod.namespace}, {plural(pod.containers.length, "container")}.{pod.startupMillis !== undefined && ` Started in ${startupDuration(Number(pod.startupMillis))}.`}{pod.reason && ` ${pod.reason}`}
      </p>
    </div>
    <StatusPill {...podMark(pod)} className="mt-0.5"/>
  </li>)}</ul>
}

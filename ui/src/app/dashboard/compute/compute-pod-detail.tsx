"use client"

import { useQuery } from "@tanstack/react-query"
import Link from "next/link"
import { useState } from "react"

import { PageBody, PageHead } from "@/components/line/page-head"
import { PickTabs } from "@/components/line/roster"
import { Facts, Section } from "@/components/line/section"
import { ConsoleButton, consoleButtonClass } from "@/components/ui/console-button"
import { StatusPill } from "@/components/ui/status-chip"
import type { ComputePod } from "@/gen/paprika/v1/workloads_pb"
import { getFleetClient } from "@/lib/fleet-client"
import { FOCUSED_REFRESH_INTERVAL_MS } from "@/lib/fleet-refresh"
import { cn } from "@/lib/utils"
import { cpu, memory, timestamp } from "../workloads/workload-model"
import { agentName, providerName, runtimeName } from "./compute-model"
import { computeHref, setRoute } from "./compute-route"
import { ComputeTrace, selectClass } from "./compute-trace"
import { plural, podMark } from "./machine-model"
import { PodStartup } from "./pod-startup"
import { startupDuration } from "./provider-evidence"
import { peersOf, startupMs } from "./startup-steps"

const tabs = ["Containers", "Logs", "Trace"] as const
type Tab = typeof tabs[number]
const focusOnOpen = (heading: HTMLHeadingElement | null) => { heading?.focus({ preventScroll: true }) }

export function ComputePodDetail({ target, pods, namespace: scope, tab: asked, back }: {
  target: ComputePod; pods: ComputePod[]; namespace: string; tab: string; back: string
}) {
  const tab: Tab = tabs.find(item => item.toLowerCase() === asked) ?? "Containers"
  const [container, setContainer] = useState(target.containers[0]?.name ?? "")
  const { namespace, name, uid } = target
  const detail = useQuery({
    queryKey: ["compute", "pod", namespace, name, uid],
    queryFn: ({signal}) => getFleetClient().getComputePod({ namespace, name, uid }, {signal}),
    refetchInterval: FOCUSED_REFRESH_INTERVAL_MS, retry: false,
  })
  const logs = useQuery({
    queryKey: ["compute", "logs", namespace, name, uid, container],
    queryFn: ({signal}) => getFleetClient().getComputePod({ namespace, name, uid, logContainer: container }, {signal}),
    enabled: tab === "Logs" && !!container,
    refetchInterval: FOCUSED_REFRESH_INTERVAL_MS, retry: false,
  })
  const pod = detail.data?.pod ?? target
  const timed = startupMs(pod) !== undefined
  const ready = pod.containers.filter(item => item.ready).length
  const peers = peersOf(pod, pods)

  return <>
    <PageHead
      title={name}
      titleProps={{ ref: focusOnOpen, tabIndex: -1 }}
      crumbs={[{ label: name }]}
      line={!timed}
      say={<>{podSay(pod, peers)}{pod.reason && <span className="block [overflow-wrap:anywhere]">{pod.reason}</span>}</>}
      actions={<>
        <Link href={back} className={consoleButtonClass("quiet")}>All of compute</Link>
        {pod.worker && <Link href={computeHref({ namespace: scope, machine: pod.worker })} className={consoleButtonClass()}>Open its machine</Link>}
      </>}
    />
    {timed ? <PodStartup pod={pod}/> : <p className="pt-3 text-muted-foreground">Its start has not been timed.</p>}
    {detail.isError && <p role="alert" className="pt-4 text-status-failed-text">{detail.error.message}</p>}
    <PageBody className="gap-10 lg:grid lg:grid-cols-[minmax(0,6fr)_minmax(0,4.2fr)_minmax(0,3.6fr)] [&>[data-slot=section]:first-child]:border-t-2 [&>[data-slot=section]:first-child]:pt-3">
      <Section aria-label={tab} actions={<PickTabs label="Pod views" value={tab} onValueChange={value => setRoute({ tab: value.toLowerCase() })}
        options={tabs.map(value => ({ value, label: value, count: value === "Containers" ? pod.containers.length : undefined }))}/>}>
        {tab === "Containers" && <ul>{pod.containers.map(item => <li key={item.name} className="border-b border-rule py-3 last:border-b-0">
          <div className="flex flex-wrap items-baseline justify-between gap-3">
            <h3 className="font-cond text-count font-semibold">{item.name}</h3>
            <StatusPill label={item.ready ? "Ready" : "Not ready"} tone={item.ready ? "healthy" : "pending"}/>
          </div>
          <p className="pb-2 font-mono text-note break-all text-(--text-secondary)">{item.image}</p>
          <Facts items={[
            { label: "Processor", value: cpu(item.usage?.cpuMillicores) },
            { label: "Memory", value: memory(item.usage?.memoryBytes) },
            { label: "Restarts", value: item.restartCount },
            { label: "Read at", value: timestamp(item.usage?.observedAt ?? "") },
            ...(item.containerId ? [{ label: "ID", value: <span className="font-mono text-note break-all">{item.containerId}</span> }] : []),
          ]}/>
        </li>)}</ul>}
        {tab === "Logs" && <div className="space-y-3 pt-2">
          <div className="flex flex-wrap items-center gap-3">
            <label className="flex items-center gap-2 text-muted-foreground">Container
              <select className={selectClass} value={container} onChange={event => setContainer(event.target.value)}>
                {pod.containers.map(c => <option key={c.name}>{c.name}</option>)}
              </select>
            </label>
            <ConsoleButton disabled={!container} onClick={() => void logs.refetch()}>Refresh logs</ConsoleButton>
          </div>
          {logs.isFetching && !logs.data && <p role="status" className="text-muted-foreground">Reading the log</p>}
          {logs.isError && <p role="alert" className="text-status-failed-text">{logs.error.message}</p>}
          {logs.data?.logsState === "available" && <pre aria-label="Container logs" tabIndex={0} className="max-h-96 overflow-auto bg-inset px-[18px] py-3.5 font-mono text-note leading-[22px] break-words whitespace-pre-wrap text-log-text">{logs.data.logTail || "No log lines yet."}</pre>}
          {logs.data && logs.data.logsState !== "available" && <p className="text-muted-foreground">The log cannot be read right now.</p>}
        </div>}
        {tab === "Trace" && <div className="space-y-3 pt-2">{pod.traceId
          ? <ComputeTrace key={pod.traceId} traceId={pod.traceId} createdAt={pod.createdAt}/>
          : <p className="text-muted-foreground">No provisioning trace was recorded for this pod.</p>}</div>}
      </Section>
      <Section title={peers.length > 1 ? `Against the other ${peers.length - 1}` : "Against others"}
        actions={<Link href={computeHref({ namespace: scope }, "providers/")} className="text-note font-medium">Compare providers</Link>}>
        <Peers pod={pod} peers={peers}/>
      </Section>
      <Section title="About it">
        <Facts className="pt-1" items={[
          { label: "Lives on", value: pod.worker ? <><Link href={computeHref({ namespace: scope, machine: pod.worker })}>{pod.worker}</Link>, {providerName(pod.provider)}</> : "Waiting for a place" },
          { label: "Runs as", value: runtimeName(pod.runtime) },
          { label: "Started by", value: pod.controllerKind || "No controller" },
          { label: "Containers", value: `${ready} of ${pod.containers.length} ready` },
          { label: "Namespace", value: namespace },
          { label: "Asked for", value: timestamp(pod.createdAt) },
          ...(pod.workerAgent ? [{ label: "Worker agent", value: agentName(pod.workerAgent) }] : []),
          { label: "ID", value: <span className="font-mono text-note break-all">{uid}</span> },
        ]}/>
      </Section>
    </PageBody>
  </>
}

function podSay(pod: ComputePod, peers: ComputePod[]) {
  const mark = podMark(pod)
  const where = pod.worker ? ` on ${pod.worker}` : ""
  const first = `${mark.label}${where}.`
  const place = peers.findIndex(item => item.uid === pod.uid)
  if (peers.length < 3 || place < 0) return first
  if (place === peers.length - 1) return `${first} It was the slowest of ${peers.length} to start.`
  if (place === 0) return `${first} It was the quickest of ${peers.length} to start.`
  return first
}

function Peers({ pod, peers }: { pod: ComputePod; peers: ComputePod[] }) {
  if (peers.length < 2) return <p className="text-muted-foreground">No other pod like it was timed here.</p>
  const max = Number(startupMs(peers[peers.length - 1])) || 1
  // Keep this one in the list, with its nearest neighbours.
  const place = Math.max(0, peers.findIndex(item => item.uid === pod.uid))
  const start = Math.max(0, Math.min(place - 5, peers.length - 7))
  const shown = peers.slice(start, start + 7)
  const half = peers[Math.ceil(peers.length / 2) - 1]
  return <>
    <ul>{shown.map(item => {
      const own = item.uid === pod.uid
      const ms = Number(startupMs(item))
      return <li key={item.uid} className={cn("grid h-8 grid-cols-[minmax(0,1.5fr)_minmax(0,1fr)_64px] items-center gap-3 border-b border-rule", own ? "font-semibold" : "text-(--text-secondary)")}>
        <span className="truncate" title={item.name}>{own ? "This one" : item.name}</span>
        <span aria-hidden="true" className="relative mr-1.5 h-3"><i className={cn("absolute top-1/2 -translate-x-1/2 -translate-y-1/2 rounded-full", own ? "size-3.5 bg-line" : "size-2.5 bg-ahead")} style={{ left: `${(100 * ms) / max}%` }}/></span>
        <span className="text-right tabular-nums">{startupDuration(ms)}</span>
      </li>
    })}</ul>
    <p className="pt-2.5 text-note text-(--text-secondary)">Half of them needed {startupDuration(startupMs(half))} or less. {plural(peers.length, "pod")} with the same provider and the same kind of owner {peers.length === 1 ? "was" : "were"} timed.</p>
  </>
}

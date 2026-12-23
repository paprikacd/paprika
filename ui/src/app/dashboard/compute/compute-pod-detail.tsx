"use client"

import { useQuery } from "@tanstack/react-query"
import { useCallback, useState } from "react"
import { TraceFetcherProvider, TraceWaterfall } from "@paprika/insights-ui/trace"

import { BoardHeader } from "@/components/ui/blueprint"
import { ConsoleButton } from "@/components/ui/console-button"
import { StatusPill } from "@/components/ui/status-chip"
import type { ComputePod } from "@/gen/paprika/v1/workloads_pb"
import { getFleetClient } from "@/lib/fleet-client"
import { FOCUSED_REFRESH_INTERVAL_MS } from "@/lib/fleet-refresh"
import { consoleInsightsClient } from "@/lib/insights-console-client"
import { cpu, memory, timestamp, tone } from "../workloads/workload-model"

import { startupDuration } from "./provider-evidence"
import { agentName, providerName, runtimeName } from "./compute-model"

const tabs = ["Containers", "Logs", "Trace"] as const
type Tab = typeof tabs[number]

export function ComputePodDetail({ target, onClose, initialTab = "Containers" }: { target: ComputePod; onClose: () => void; initialTab?: Tab }) {
  const [tab, setTab] = useState<Tab>(initialTab)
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
  const phase = pod.ready ? "Ready" : pod.phase
  return <>
    <BoardHeader title={name} meta={namespace} />
    <div className="flex flex-wrap items-center justify-between gap-2 px-3 py-2.5">
      <StatusPill label={phase} tone={tone(phase)}/>
      <span className="break-all text-sm">{runtimeName(pod.runtime)}{pod.runtime && ` · ${providerName(pod.provider)}`}{pod.worker && ` · ${pod.worker}`}</span>
      <ConsoleButton onClick={onClose}>Close</ConsoleButton>
    </div>
    {pod.startupMillis !== undefined && <p className="px-3 pb-2 text-note text-muted-foreground">
      {pod.controllerKind && pod.controllerKind + " · "}Startup {startupDuration(Number(pod.startupMillis))}
      {pod.scheduledMillis !== undefined && pod.scheduledMillis <= pod.startupMillis && <>
        {" · To scheduled "}{startupDuration(Number(pod.scheduledMillis))}
        {" · After placement "}{startupDuration(Number(pod.startupMillis - pod.scheduledMillis))}
      </>}
    </p>}
    {pod.workerAgent && <p className="px-3 pb-2 text-sm text-muted-foreground">Worker agent {agentName(pod.workerAgent)}</p>}
    {pod.reason && <p className="px-3 pb-2 text-sm text-muted-foreground">{pod.reason}</p>}
    {detail.isError && <p role="alert" className="px-3 text-sm text-status-failed-text">{detail.error.message}</p>}
    <div role="group" aria-label="Pod views" className="flex flex-wrap gap-2 border-y border-rule px-3 py-2">
      {tabs.map(label => <ConsoleButton key={label} tone={label === tab ? "primary" : undefined} aria-pressed={label === tab} onClick={() => setTab(label)}>{label}</ConsoleButton>)}
    </div>
    <section aria-label={tab} className="min-w-0 space-y-3 px-3 py-3">
      {tab === "Containers" && <ul className="divide-y divide-rule">
        {pod.containers.map(item => <li key={item.name} className="space-y-1 py-2">
          <div className="flex flex-wrap justify-between gap-2"><strong>{item.name}</strong><StatusPill label={item.ready ? "Ready" : "Not ready"} tone={item.ready ? "healthy" : "pending"}/></div>
          <p className="break-all font-mono text-note">{item.image}</p>
          <dl className="grid grid-cols-2 gap-1 text-sm">
            <div><dt className="text-muted-foreground">CPU</dt><dd>{cpu(item.usage?.cpuMillicores)}</dd></div>
            <div><dt className="text-muted-foreground">Memory</dt><dd>{memory(item.usage?.memoryBytes)}</dd></div>
            <div><dt className="text-muted-foreground">Restarts</dt><dd>{item.restartCount}</dd></div>
            <div><dt className="text-muted-foreground">Sample</dt><dd>{timestamp(item.usage?.observedAt ?? "")}</dd></div>
          </dl>
          {item.containerId && <p className="break-all font-mono text-note text-muted-foreground">{item.containerId}</p>}
        </li>)}
      </ul>}
      {tab === "Logs" && <>
        <div className="flex flex-wrap items-center gap-2">
          <label className="flex items-center gap-2 text-sm">Container<select className="border border-rule bg-card p-1" value={container} onChange={event => setContainer(event.target.value)}>
            {pod.containers.map(c => <option key={c.name}>{c.name}</option>)}
          </select></label>
          <ConsoleButton disabled={!container} onClick={() => void logs.refetch()}>Refresh logs</ConsoleButton>
        </div>
        {logs.isFetching && !logs.data && <p role="status" className="text-sm">Loading logs…</p>}
        {logs.isError && <p role="alert" className="text-sm text-status-failed-text">{logs.error.message}</p>}
        {logs.data?.logsState === "available" && <pre aria-label="Container logs" className="max-h-96 overflow-auto whitespace-pre-wrap break-words border border-rule bg-inset p-3 text-note">{logs.data.logTail || "No log lines yet."}</pre>}
        {logs.data && logs.data.logsState !== "available" && <p className="text-sm text-muted-foreground">Logs are currently unavailable.</p>}
      </>}
      {tab === "Trace" && (pod.traceId ? <ComputeTrace key={pod.traceId} traceId={pod.traceId} createdAt={pod.createdAt}/> : <p className="text-sm text-muted-foreground">No provisioning trace has been recorded for this Pod.</p>)}
    </section>
  </>
}

function ComputeTrace({ traceId, createdAt }: {traceId: string; createdAt: string}) {
  const catalogue = useQuery({
    queryKey: ["compute", "trace-providers"],
    queryFn: ({ signal }) => consoleInsightsClient.providers(signal),
    retry: false,
  })
  const sources = catalogue.data?.filter(provider => provider.capabilities.includes("traces")) ?? []
  const [chosen, setChosen] = useState("")
  const [revision, setRevision] = useState(0)
  const providerId = chosen || sources[0]?.id || ""
  return <>
    <p className="break-all font-mono text-note">{traceId}</p>
    {catalogue.isPending && <p role="status" className="text-sm">Loading trace sources…</p>}
    {catalogue.isError && <p role="alert" className="text-sm text-status-failed-text">{catalogue.error.message}</p>}
    {catalogue.isSuccess && !providerId && <p className="text-sm">Connect a trace source in Insights to open this waterfall.</p>}
    {sources.length > 1 && <label className="flex items-center gap-2 text-sm">Trace source
      <select className="border border-rule bg-card p-1" value={providerId} onChange={event => setChosen(event.target.value)}>
        {sources.map(source => <option value={source.id} key={source.id}>{source.name}</option>)}
      </select>
    </label>}
    {providerId && <>
      <ConsoleButton onClick={() => setRevision(value => value + 1)}>Refresh trace</ConsoleButton>
      <ComputeTraceWaterfall key={revision} traceId={traceId} providerId={providerId} createdAt={createdAt}/>
    </>}
  </>
}

function ComputeTraceWaterfall({ traceId, providerId, createdAt }: {traceId: string; providerId: string; createdAt: string}) {
  const fetchTrace = useCallback((id: string, signal: AbortSignal) => {
    const end = Math.floor(Date.now() / 1000)
    const created = Math.floor(new Date(createdAt).getTime() / 1000)
    const start = Math.max(end - 30 * 86400, Math.min(end - 60, (Number.isFinite(created) ? created : end) - 60))
    return consoleInsightsClient.query({ providerId, kind: "traces", traceId: id, query: "{}", start, end, step: 60 }, signal)
  }, [providerId, createdAt])
  return <TraceFetcherProvider fetchTrace={fetchTrace}><TraceWaterfall traceId={traceId}/></TraceFetcherProvider>
}

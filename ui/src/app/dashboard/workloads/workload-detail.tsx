"use client"

import { useState, type ReactNode } from "react"
import { useQuery } from "@tanstack/react-query"
import { ArrowLeft, CircleAlert, Play, Square } from "lucide-react"

import { ConsoleButton } from "@/components/ui/console-button"
import { StatusPill } from "@/components/ui/status-chip"
import type { Workload } from "@/gen/paprika/v1/workloads_pb"
import { workloadDetailInterval, type WorkloadObservation } from "./workload-observation"
import type { WorkloadAction } from "./workload-form"
import { charge, cpu, memory, placement, timestamp, tone, unreported, type WorkloadClient } from "./workload-model"

function Facts({ rows }: { rows: [string, ReactNode][] }) {
  return <dl className="divide-y divide-rule">{rows.map(([label, value]) =>
    <div key={label} className="grid grid-cols-[minmax(6rem,0.85fr)_minmax(0,1.5fr)] gap-3 py-2">
      <dt className="text-sm text-muted-foreground">{label}</dt>
      <dd className="break-words text-right font-mono text-note [overflow-wrap:anywhere]">{value}</dd>
    </div>)}</dl>
}

export function WorkloadDetail({ target, client, observation, onAction, onBack }: {
  target: Workload; client: WorkloadClient; observation?: WorkloadObservation; onAction: (action: WorkloadAction) => void; onBack: () => void
}) {
  const [tab, setTab] = useState<"Overview" | "Runs" | "Placement">("Overview")
  const { namespace, name, uid } = target
  const detail = useQuery({
    queryKey: ["workloads", "detail", namespace, name, uid],
    queryFn: ({ signal }) => client.getWorkload({ namespace, name, uid }, { signal }),
    refetchInterval: query => workloadDetailInterval(observation, query.state.data, query.state.status === "error"), retry: false,
  })
  const result = detail.isError ? undefined : detail.data
  const item = result?.workload
  const adverse = item && (item.phase === "Failed" || item.phase === "Degraded")
    ? result?.conditions.find(c => c.type === "Ready" && (c.status === "False" || c.status === "Unknown"))
      ?? result?.conditions.find(c => ["Failed", "Degraded"].includes(c.type) && c.status === "True")
    : undefined
  const otherConditions = result?.conditions.filter(c => c !== adverse) ?? []
  return <>
    <div className="border-b border-rule px-4 py-3">
      <button onClick={onBack} className="mb-1 inline-flex min-h-11 items-center gap-1.5 text-sm font-medium text-steel-700 xl:hidden"><ArrowLeft size={15} aria-hidden/>Inventory</button>
      <div className="flex flex-wrap items-center justify-between gap-2">
        <h2 className="min-w-0 font-cond text-2xl leading-tight font-semibold [overflow-wrap:anywhere]">{name}</h2>
        {item && <StatusPill tone={tone(item.phase)} label={item.phase}/>}
      </div>
      <p className="mt-1 font-mono text-note text-muted-foreground [overflow-wrap:anywhere]">{namespace} / {target.project}</p>
      {item && result && <div className="mt-3 flex flex-wrap items-center gap-2">
        {result.canManage ? <>
          <ConsoleButton disabled={item.phase !== "Ready"} onClick={() => onAction({ kind: "run", target: item })}><Play size={13} aria-hidden/>Submit a run</ConsoleButton>
          <ConsoleButton tone="destructive" disabled={item.phase === "Terminating"} onClick={() => onAction({ kind: "terminate", target: item })}><Square size={12} aria-hidden/>Terminate</ConsoleButton>
        </> : <span className="text-sm text-muted-foreground">Read-only access</span>}
      </div>}
    </div>
    {adverse && <section aria-label="Readiness condition" className="border-b border-rule px-4 py-3">
      <div className={`flex items-baseline gap-2 ${item?.phase === "Degraded" ? "text-status-degraded-text" : "text-status-failed-text"}`}>
        <CircleAlert size={15} aria-hidden className="shrink-0 self-center"/>
        <h3 className="font-cond text-lg leading-tight font-semibold [overflow-wrap:anywhere]">{adverse.reason || adverse.type}</h3>
      </div>
      {adverse.message && <p className="mt-1 text-sm [overflow-wrap:anywhere]">{adverse.message}</p>}
      <p className="mt-1 text-note text-muted-foreground">{adverse.type} · {adverse.status} · {timestamp(adverse.lastTransitionTime)}</p>
    </section>}
    {detail.isError ? <div role="alert" className="p-4"><p className="break-words text-sm text-status-failed-text">{detail.error.message}</p><ConsoleButton className="mt-2" onClick={() => void detail.refetch()}>Retry details</ConsoleButton></div>
      : !item || !result ? <p role="status" className="p-4 text-sm">Loading workload details…</p>
      : <>
        <div aria-label="Workload views" role="group" className="flex flex-wrap gap-x-4 border-b border-rule px-4">
          {(["Overview", "Runs", "Placement"] as const).map(x => <button key={x} aria-pressed={tab === x} onClick={() => setTab(x)}
            className={`inline-flex min-h-11 items-center border-b-2 py-2 text-sm font-semibold ${tab === x ? "border-primary text-foreground" : "border-transparent text-muted-foreground"}`}>{x}{x === "Runs" ? ` (${result.totalRuns})` : ""}</button>)}
        </div>
        <div className="px-4 py-3">
          {tab === "Overview" && <>
            <h3 className="font-cond text-lg font-semibold">Resource usage</h3>
            <p className="mt-0.5 mb-2 text-note text-muted-foreground">{item.usage ? `Provider sample · ${timestamp(item.usage.observedAt)}` : "Awaiting a provider sample."}</p>
            <table aria-label="Requested and measured resources" className="w-full table-fixed text-left text-sm">
              <thead className="border-y border-rule bg-inset text-note text-muted-foreground"><tr><th className="p-2 font-medium">Resource</th><th className="p-2 font-medium">Requested</th><th className="p-2 font-medium">Measured</th></tr></thead>
              <tbody className="divide-y divide-rule"><tr><th className="p-2 font-medium">CPU</th><td className="break-words p-2 font-mono text-note">{item.requestedCpu}</td><td className="break-words p-2 font-mono text-note tabular-nums">{cpu(item.usage?.cpuMillicores)}</td></tr>
                <tr><th className="p-2 font-medium">Memory</th><td className="break-words p-2 font-mono text-note">{item.requestedMemory}</td><td className="break-words p-2 font-mono text-note tabular-nums">{memory(item.usage?.memoryBytes)}</td></tr></tbody>
            </table>
            <Facts rows={[["Accrued charge", charge(item.usage?.accruedCharge)]]}/>
            {(otherConditions.length > 0 || !adverse) && <h3 className="mt-4 font-cond text-lg font-semibold">Conditions</h3>}
            {otherConditions.length ? <ul className="mt-1 divide-y divide-rule">{otherConditions.map(c =>
              <li key={c.type} className="py-2"><div className="flex flex-wrap items-baseline justify-between gap-1 text-sm"><strong>{c.type} · {c.status}</strong><span className="text-note text-muted-foreground">{timestamp(c.lastTransitionTime)}</span></div>
                <p className="mt-1 break-words text-sm">{c.reason}{c.reason && c.message ? " · " : ""}{c.message}</p></li>)}</ul>
              : !adverse && <p className="py-1 text-sm text-muted-foreground">No conditions reported.</p>}
            {result.runs[0] && <div className="mt-4">
              <h3 className="font-cond text-lg font-semibold">Last run</h3>
              <button onClick={() => setTab("Runs")} className="flex min-h-11 w-full flex-wrap items-center gap-2 text-left text-sm hover:underline">
                <span className="mr-auto font-medium text-steel-800 [overflow-wrap:anywhere]">{result.runs[0].name}</span>
                <StatusPill tone={tone(result.runs[0].phase)} label={result.runs[0].phase}/>
                {result.runs[0].exitCode !== undefined && <span className="font-mono text-note">Exit {result.runs[0].exitCode}</span>}
              </button>
            </div>}
            <details className="mt-3 border-t border-rule">
              <summary className="cursor-pointer py-2 text-sm font-medium text-steel-700">Lifetime</summary>
              <Facts rows={[["Created", timestamp(item.createdAt)], ["Expires", timestamp(item.expiresAt)]]}/>
            </details>
          </>}
          {tab === "Placement" && <><h3 className="font-cond text-lg font-semibold">Runtime binding</h3><Facts rows={[
            ["Provider", placement(item)], ["Region", item.region || unreported], ["Instance ID", item.providerId || unreported],
            ["Provider selector", item.placementSelector || "Project placement"], ["Image", item.image], ["Network egress", item.egressPolicy || unreported],
            ["Capabilities", item.capabilities.length ? item.capabilities.join(", ") : unreported], ["Last heartbeat", timestamp(item.heartbeatAt)],
            ["Workload UID", item.uid],
          ]}/></>}
          {tab === "Runs" && <><h3 className="font-cond text-lg font-semibold">Execution history</h3>
            {result.runs.length ? <><p className="mt-1 text-note text-muted-foreground">Showing {result.runs.length} of {result.totalRuns}, newest first.</p>
              <ul className="mt-2 divide-y divide-rule">{result.runs.map(run => <li key={run.name} className="py-2.5">
                <div className="flex flex-wrap items-center justify-between gap-2"><strong className="break-all text-sm">{run.name}</strong><StatusPill tone={tone(run.phase)} label={run.phase}/></div>
                <p className="mt-1 text-note text-muted-foreground">{timestamp(run.finishedAt || run.startedAt || run.createdAt)}{run.attempt > 0 ? ` · Attempt ${run.attempt}` : ""}{run.exitCode !== undefined ? ` · Exit ${run.exitCode}` : ""}</p>
                {run.outcomeReason && <p className="mt-1 break-words text-sm">{run.outcomeReason}{run.outcomeMessage ? ` · ${run.outcomeMessage}` : ""}</p>}
                {run.artifactRefs.length > 0 && <p className="mt-1 break-all text-note">Artifacts · {run.artifactRefs.join(", ")}</p>}
              </li>)}</ul></> : <p className="py-2 text-sm text-muted-foreground">No runs recorded for this workload instance.</p>}
          </>}
        </div>
      </>}
  </>
}

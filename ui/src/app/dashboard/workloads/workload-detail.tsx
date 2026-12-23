"use client"

import { useQuery } from "@tanstack/react-query"
import { Play, Square } from "lucide-react"
import Link from "next/link"
import { useState, type ReactNode } from "react"

import { LineState } from "@/components/line/line-state"
import { PageHead } from "@/components/line/page-head"
import { PickTabs, UseBar } from "@/components/line/roster"
import { Facts, Section } from "@/components/line/section"
import { ConsoleButton, consoleButtonClass } from "@/components/ui/console-button"
import type { GetWorkloadResponse } from "@/gen/paprika/v1/api_pb"
import type { Workload } from "@/gen/paprika/v1/workloads_pb"
import { cn } from "@/lib/utils"
import { inTrouble, phaseWord, shareOfRequest } from "./life"
import type { WorkloadAction } from "./workload-form"
import { WorkloadLife } from "./workload-life"
import { charge, cpu, memory, placement, timestamp, unreported, type WorkloadClient } from "./workload-model"
import { workloadDetailInterval, type WorkloadObservation } from "./workload-observation"
import { RunDetail, RunTable } from "./workload-runs"

const focusOnOpen = (heading: HTMLHeadingElement | null) => { heading?.focus({ preventScroll: true }) }

export function WorkloadDetail({ target, client, observation, notice, back, onAction }: {
  target: Workload; client: WorkloadClient; observation?: WorkloadObservation; notice: ReactNode; back: string; onAction: (action: WorkloadAction) => void
}) {
  const [picked, setPicked] = useState("")
  const { namespace, name, uid } = target
  const detail = useQuery({
    queryKey: ["workloads", "detail", namespace, name, uid],
    queryFn: ({ signal }) => client.getWorkload({ namespace, name, uid }, { signal }),
    refetchInterval: query => workloadDetailInterval(observation, query.state.data, query.state.status === "error"), retry: false,
  })
  const result = detail.isError ? undefined : detail.data
  const item = result?.workload
  const now = detail.dataUpdatedAt
  const adverse = item && inTrouble(item)
    ? result?.conditions.find(c => c.type === "Ready" && (c.status === "False" || c.status === "Unknown"))
      ?? result?.conditions.find(c => ["Failed", "Degraded"].includes(c.type) && c.status === "True")
    : undefined
  const run = result?.runs.find(entry => entry.name === picked) ?? result?.runs[0]

  return <>
    <PageHead
      title={name}
      titleProps={{ ref: focusOnOpen, tabIndex: -1 }}
      crumbs={[{ label: name }]}
      line={!!result && !item?.createdAt}
      say={item && result ? detailSay(item, result) : `${namespace}, ${target.project}`}
      actions={<>
        <Link href={back} className={consoleButtonClass("quiet")}>All workloads</Link>
        {item && result && (result.canManage ? <>
          <ConsoleButton tone="destructive" disabled={item.phase === "Terminating"} onClick={() => onAction({ kind: "terminate", target: item })}><Square size={12} aria-hidden/>Terminate</ConsoleButton>
          <ConsoleButton tone="primary" disabled={item.phase !== "Ready"} onClick={() => onAction({ kind: "run", target: item })}><Play size={13} aria-hidden/>Submit a run</ConsoleButton>
        </> : <span className="text-muted-foreground">You can look, not change</span>)}
      </>}
    />
    {notice}
    {detail.isError ? <LineState kind="error" title="This workload could not be read" className="mt-6"
      action={<ConsoleButton onClick={() => void detail.refetch()}>Try again</ConsoleButton>}>{detail.error.message}</LineState>
      : !item || !result ? <LineState kind="loading" title="Reading the workload" className="mt-6"/>
      : <>
        {adverse && <section aria-label="Readiness condition" className="pt-4">
          <h2 className={cn("font-cond text-board leading-7 font-semibold [overflow-wrap:anywhere]", item.phase === "Degraded" ? "text-status-degraded-text" : "text-status-failed-text")}>{adverse.reason || adverse.type}</h2>
          {adverse.message && <p className="max-w-[80ch] text-name leading-[22px] [overflow-wrap:anywhere]">{adverse.message}</p>}
          <p className="text-note text-muted-foreground">{adverse.type} is {adverse.status.toLowerCase()} since {timestamp(adverse.lastTransitionTime)}</p>
        </section>}
        <WorkloadLife workload={item} runs={result.runs} now={now} selected={run?.name} onSelect={setPicked}/>
        <div className="mt-6 grid gap-10 lg:grid-cols-[minmax(0,5.6fr)_minmax(0,4fr)_minmax(0,4fr)]">
          <RunTable runs={result.runs} total={result.totalRuns} now={now} selected={run?.name} onSelect={setPicked}/>
          {run ? <RunDetail run={run} now={now}/> : null}
          <Sides item={item} result={result}/>
        </div>
      </>}
  </>
}

function detailSay(item: Workload, { runs, totalRuns }: GetWorkloadResponse) {
  const place = item.adapter ? ` on ${placement(item)}` : ""
  const state = item.phase === "Ready" ? "It is ready" : item.phase === "Failed" ? "It failed" : item.phase === "Degraded" ? "It is in trouble" : `It is ${phaseWord(item.phase).toLowerCase()}`
  const failed = runs.filter(run => run.phase === "Failed").length
  const history = totalRuns === 0 ? "nothing has run on it yet"
    : runs.length < totalRuns ? `${failed} of its newest ${runs.length} runs failed`
    : failed ? `${failed} of its ${totalRuns} ${totalRuns === 1 ? "run" : "runs"} failed` : totalRuns === 1 ? "its one run did not fail" : `none of its ${totalRuns} runs failed`
  return `A sandbox for ${item.project} in ${item.namespace}${place}. ${state}, and ${history}.`
}

type Side = "use" | "setup" | "conditions"

function Sides({ item, result }: { item: Workload; result: GetWorkloadResponse }) {
  const [side, setSide] = useState<Side>("use")
  const share = shareOfRequest(item)
  const { usage } = item
  return <Section aria-label="About this workload" actions={<PickTabs label="Workload views" value={side} onValueChange={setSide} options={[
    { value: "use", label: "Uses" }, { value: "setup", label: "Setup" }, { value: "conditions", label: "Conditions", count: result.conditions.length },
  ]}/>}>
    {side === "use" && <>
      <p className="pt-2 font-cond text-figure leading-[42px] font-semibold tracking-[-0.6px]">
        {usage?.accruedCharge ? charge(usage.accruedCharge) : <span className="text-board tracking-normal text-muted-foreground">Charge not reported</span>}
        {usage?.accruedCharge && <small className="ml-1.5 text-[17px] leading-5 font-medium tracking-normal text-muted-foreground">so far</small>}
      </p>
      <Use label="Processor" measured={cpu(usage?.cpuMillicores)} asked={item.requestedCpu} percent={share.cpu}/>
      <Use label="Memory" measured={memory(usage?.memoryBytes)} asked={item.requestedMemory} percent={share.memory}/>
      <p className="pt-3 text-note text-muted-foreground">{usage ? `${placement(item)} measured this ${timestamp(usage.observedAt)}.` : "Waiting for the first reading from its provider."} <Link href="/dashboard/compute/providers/">Compare providers</Link></p>
    </>}
    {side === "setup" && <Facts className="pt-2" items={[
      { label: "Image", value: <span className="font-mono text-note [overflow-wrap:anywhere]">{item.image}</span> },
      { label: "Provider", value: placement(item) },
      { label: "Region", value: item.region || unreported },
      { label: "Instance ID", value: <span className="font-mono text-note [overflow-wrap:anywhere]">{item.providerId || unreported}</span> },
      { label: "Placed by", value: item.placementSelector || "The project's own rules" },
      { label: "Internet", value: item.egressPolicy || unreported },
      { label: "It can", value: item.capabilities.length ? item.capabilities.join(", ") : unreported },
      { label: "Last heartbeat", value: timestamp(item.heartbeatAt) },
      { label: "Created", value: timestamp(item.createdAt) },
      { label: "Ends", value: timestamp(item.expiresAt) },
      { label: "Workload UID", value: <span className="font-mono text-note [overflow-wrap:anywhere]">{item.uid}</span> },
    ]}/>}
    {side === "conditions" && (result.conditions.length ? <ul>{result.conditions.map(c => <li key={c.type} className="border-b border-rule py-2.5 last:border-b-0">
      <p className="flex flex-wrap items-baseline justify-between gap-x-3"><strong className="font-medium">{c.type} is {c.status.toLowerCase()}</strong><span className="text-note text-muted-foreground">{timestamp(c.lastTransitionTime)}</span></p>
      <p className="text-note text-(--text-secondary) [overflow-wrap:anywhere]">{[c.reason, c.message].filter(Boolean).join(". ")}</p>
    </li>)}</ul> : <p className="pt-2 text-muted-foreground">No conditions reported.</p>)}
  </Section>
}

function Use({ label, measured, asked, percent }: { label: string; measured: string; asked: string; percent?: number }) {
  return <div role="group" aria-label={label} className="pt-3.5">
    <p className="mb-1.5 flex flex-wrap items-baseline justify-between gap-x-4">
      <span className="font-cond text-count leading-6 font-semibold">{label}</span>
      <span className="text-(--text-secondary) tabular-nums"><span>{measured}</span>{asked && <>, asked for <span>{asked}</span></>}</span>
    </p>
    {percent !== undefined && <UseBar percent={percent}/>}
  </div>
}

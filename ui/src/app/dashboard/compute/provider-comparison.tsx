"use client"

import { useMemo, useState } from "react"
import { ArrowDownToLine, GitFork } from "lucide-react"

import { Blueprint } from "@/components/ui/blueprint"
import { ConsoleButton } from "@/components/ui/console-button"
import type { ComputePod, ComputeWorker, Workload } from "@/gen/paprika/v1/workloads_pb"
import { charge, cpu, memory, timestamp } from "../workloads/workload-model"
import { hostedSandboxProviders, providerName, runtimeName } from "./compute-model"
import { chargesByAdapter, providerEvidence, startupDuration, type ProviderEvidence } from "./provider-evidence"
import styles from "./provider-comparison.module.css"

type Metric = "Startup" | "CPU" | "Memory"
type PriceSet = ProviderEvidence["rate"]

export function ProviderMark({ provider }: { provider: string }) {
  if (!hostedSandboxProviders.some(id => id === provider)) return null
  // eslint-disable-next-line @next/next/no-img-element -- Small bundled provider marks, no external request.
  return <img src={`${process.env.NEXT_PUBLIC_BASE_PATH ?? ""}/brands/${provider}.png`} alt="" width={18} height={18} className="shrink-0 rounded-[4px] bg-card" />
}

function Prices({ data }: { data: PriceSet }) {
  return <div className={styles.prices}>
    {data.amounts.map(amount => <strong key={amount.currency}>{charge(amount)}</strong>)}
    {!data.samples && <span>Not reported</span>}
    {data.samples > 0 && data.samples !== data.total && <small>{data.samples}/{data.total} priced</small>}
  </div>
}

function metricValue(row: ProviderEvidence, metric: Metric) {
  if (metric === "Startup") return row.startup.p95Ms
  const usage = metric === "CPU" ? row.cpu : row.memory
  // Compare complete totals only. Keep partial readings available as text.
  return usage.value !== undefined && usage.samples === usage.total ? Number(usage.value) : undefined
}

function Reading({ row, metric, max }: { row: ProviderEvidence; metric: Metric; max: number }) {
  const value = metricValue(row, metric)
  const { p50Ms, p95Ms, samples } = row.startup
  const usage = metric === "CPU" ? row.cpu : row.memory
  const scale = (n: number) => max > 0 ? 100 * n / max + "%" : "0%"
  return <div className={styles.reading}>
    <small className={styles.mobileLabel}>{metric === "Startup" ? "Startup · p50 / p95" : "Worker " + metric.toLowerCase()}</small>
    <div className={styles.numbers}>
      {metric === "Startup" ? <>
        <strong>{samples ? `${startupDuration(p50Ms)} / ${startupDuration(p95Ms)}` : "No timing"}</strong>
        <small>{samples}/{row.pods} timed</small>
      </> : <>
        <strong>{metric === "CPU" ? cpu(usage.value) : memory(usage.value)}</strong>
        <small>{usage.samples}/{usage.total} sampled</small>
      </>}
    </div>
    {value !== undefined && <div className={styles.track} aria-hidden>
      <div style={{ width: scale(value) }} />
      {metric === "Startup" && p50Ms !== undefined && <i style={{ left: scale(p50Ms) }} />}
    </div>}
  </div>
}

function exportReport(report: object) {
  const data = JSON.stringify(report, (_, v) => typeof v === "bigint" ? v.toString() : v, 2)
  const url = URL.createObjectURL(new Blob([data], { type: "application/json" }))
  const link = document.createElement("a")
  link.href = url
  link.download = "paprika-compute.json"
  link.click()
  setTimeout(() => URL.revokeObjectURL(url), 1000)
}

interface Props {
  workers: ComputeWorker[]
  pods: ComputePod[]
  workloads?: Workload[]
  chargeError: boolean
  chargesAt?: number
  observedAt: number
  namespace: string
  runtime: string | null
  attentionOnly: boolean
  onTrace: (uid: string) => void
  onPod: (uid: string) => void
  onInspect: (runtime: string, provider: string) => void
}

export function ProviderComparison({ workers, pods, workloads, chargeError, chargesAt, observedAt, namespace, runtime, attentionOnly, onInspect, onTrace, onPod }: Props) {
  const [metric, setMetric] = useState<Metric>("Startup")
  const rows = useMemo(() => providerEvidence(workers, pods, observedAt), [workers, pods, observedAt])
  const charges = useMemo(() => workloads && chargesByAdapter(workloads), [workloads])
  const max = rows.reduce((n, row) => Math.max(n, metricValue(row, metric) ?? 0), 0)
  if (!rows.length && !charges?.length && !chargeError) return null
  return <Blueprint aria-label="Provider comparison" className={styles.board}>
    <header>
      <div><h2 className="font-cond text-xl font-semibold">Provider comparison</h2>
        <small>Inventory as of {timestamp(new Date(observedAt).toISOString())}</small></div>
      <div className="flex flex-wrap items-center gap-2">
        <div role="group" aria-label="Compare providers by" className="flex">
          {(["Startup", "CPU", "Memory"] as const).map(name => <ConsoleButton key={name} aria-pressed={metric === name}
            tone={metric === name ? "primary" : undefined} onClick={() => setMetric(name)}>{name}</ConsoleButton>)}
        </div>
        <ConsoleButton title="Download comparison as JSON" aria-label="Download comparison as JSON" onClick={() => exportReport({
          namespace: namespace || null, runtime, attentionOnly, observedAt: new Date(observedAt).toISOString(),
          population: "current inventory", startupMethod: "creation to last first app container start, nearest rank",
          workersByProvider: rows, sandboxChargesByAdapter: charges,
          chargesObservedAt: chargesAt ? new Date(chargesAt).toISOString() : undefined, chargeError,
        })}><ArrowDownToLine size={15} aria-hidden /></ConsoleButton>
      </div>
    </header>
    {rows.length > 0 && <>
      <div className={styles.heading} aria-hidden>
        <span>Provider / runtime</span><span>Workers</span><span>Pods</span>
        <span>{metric === "Startup" ? "Startup · p50 / p95" : "Worker " + metric.toLowerCase()}</span>
        <span>Rate / hour</span><span>Traces</span>
      </div>
      <ul>
        {rows.map(row => <li key={JSON.stringify([row.provider, row.runtime])} className={styles.row}>
          <button className={styles.identity} onClick={() => onInspect(row.runtime, row.provider)}
            aria-label={`Inspect ${providerName(row.provider)} ${runtimeName(row.runtime)} inventory`}>
            <ProviderMark provider={row.provider}/>
            <span><strong>{providerName(row.provider)}</strong><small>{runtimeName(row.runtime)}</small></span>
          </button>
          <span><strong>{row.ready}/{row.workers}</strong><small>ready</small></span>
          <span><strong>{row.pods}</strong><small>{row.failed ? row.failed+" failed" : "Pods"}</small></span>
          <Reading row={row} max={max} metric={metric}/>
          <div><small className={styles.mobileLabel}>Rate / hour</small><Prices data={row.rate}/></div>
          {row.latest ? <button className={styles.trace} title={`Open latest trace · ${row.latest.namespace}/${row.latest.name}`}
            aria-label={`Open latest ${providerName(row.provider)} trace for ${row.latest.name}`} onClick={() => row.latest && onTrace(row.latest.uid)}>
            <GitFork size={14} aria-hidden/>{row.traced}/{row.pods}</button> : <span className="text-muted-foreground">No trace</span>}
        </li>)}
      </ul>
      <p className={styles.note}>{metric === "Startup"
        ? "Current Pods only. Creation to the first start of all app containers, excluding restarts. The tick marks p50 and the bar ends at p95. Kubernetes may round timestamps to the same second."
        : "Latest whole-worker samples. Partial totals show coverage and are excluded from the bars. Usage includes other namespaces on shared nodes."}
        {" "}Rates cover whole workers. Trace counts indicate recorded IDs.</p>
    </>}
    {metric === "Startup" && rows.some(row => row.startup.samples) && <details className="border-t border-rule px-4 py-3">
      <summary className="cursor-pointer font-semibold text-steel-700">Startup by controller</summary>
      <p className="my-2 text-note text-muted-foreground">Stage p95s use Pods with a scheduling timestamp. Each percentile is independent. Select a slow Pod to inspect it.</p>
      <div className="overflow-x-auto">
        <table className="w-full min-w-[46rem] text-left text-note">
          <caption className="sr-only">Current Pod startup by provider, runtime and controller</caption>
          <thead><tr>{["Provider / runtime", "Controller", "Timed", "Startup p50 / p95", "With stages", "To scheduled p95", "After placement p95", "Slowest Pod"].map(title =>
            <th key={title} scope="col" className="px-1 py-2 font-medium text-muted-foreground">{title}</th>)}</tr></thead>
          <tbody>{rows.flatMap(row => row.byController.map(group =>
            <tr key={JSON.stringify([row.runtime, row.provider, group.controller])} className="border-t border-rule">
              <th scope="row" className="px-1 py-2 font-semibold">{providerName(row.provider)}<small>{runtimeName(row.runtime)}</small></th>
              <td className="px-1">{group.controller || "Unreported"}</td>
              <td className="px-1">{group.startup.samples}/{group.pods}</td>
              <td className="px-1">{startupDuration(group.startup.p50Ms)} / {startupDuration(group.startup.p95Ms)}</td>
              <td className="px-1">{group.scheduled.samples}</td>
              <td className="px-1">{startupDuration(group.scheduled.p95Ms)}</td>
              <td className="px-1">{startupDuration(group.afterPlacement.p95Ms)}</td>
              <td className="max-w-44 px-1">{group.slowest ? <button className="cursor-pointer break-all text-left text-steel-700 underline underline-offset-2"
                onClick={() => group.slowest && onPod(group.slowest.uid)}>{group.slowest.name} · {startupDuration(group.slowest.startupMs)}</button> : "—"}</td>
            </tr>))}</tbody>
        </table>
      </div>
    </details>}
    {chargeError ? <p role="status" className={styles.note}>Sandbox charges unavailable. Worker rates are independent.</p> :
      charges && charges.length > 0 && <div className={styles.bills}>
        <strong>Accrued charges</strong>
        {charges.map(group => <div key={group.adapter}><span>{group.adapter ? providerName(group.adapter) : "Unbound"}</span><Prices data={group}/></div>)}
        <small>Cumulative charges for visible Sandboxes by adapter{chargesAt ? " as of " + timestamp(new Date(chargesAt).toISOString()) : ""}.</small>
      </div>}
  </Blueprint>
}

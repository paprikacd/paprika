import Link from "next/link"

import { Roster, RosterCell, RosterHead, RosterRow } from "@/components/line/roster"
import { Section } from "@/components/line/section"
import { charge, cpu, memory, timestamp } from "../../workloads/workload-model"
import { providerName, runtimeName } from "../compute-model"
import { computeHref } from "../compute-route"
import { startupDuration, type chargesByAdapter, type ProviderEvidence } from "../provider-evidence"

type PriceSet = ProviderEvidence["rate"]

function Prices({ data }: { data: PriceSet }) {
  if (!data.samples) return <span className="text-muted-foreground">Not reported</span>
  return <>
    {data.amounts.map(amount => <span key={amount.currency} className="block whitespace-nowrap text-foreground">{charge(amount)}</span>)}
    {data.samples !== data.total && <small className="block text-meta text-muted-foreground">{data.samples} of {data.total} priced</small>}
  </>
}

const cellPad = "pr-3 whitespace-nowrap"
const rowName = "border-b border-rule py-1.5 pr-3 text-left font-normal"

export function ByController({ rows, namespace }: { rows: ProviderEvidence[]; namespace: string }) {
  const groups = rows.flatMap(row => row.byController.map(group => ({ row, group })))
  return <Section title="By what started them">
    {groups.length === 0 ? <p className="text-muted-foreground">No pods in this view.</p> : <div role="region" aria-label="Start times, scrolls sideways" tabIndex={0} className="overflow-x-auto">
      <Roster label="Start times by what started the pod" className="text-note">
        <thead><tr>
          <RosterHead className={cellPad}>Controller</RosterHead><RosterHead end className={cellPad}>Timed</RosterHead><RosterHead end className={cellPad}>Half by</RosterHead>
          <RosterHead end className={cellPad}>95% by</RosterHead><RosterHead end className={cellPad}>Placed</RosterHead><RosterHead end className={cellPad}>Then</RosterHead><RosterHead>Slowest</RosterHead>
        </tr></thead>
        <tbody>{groups.map(({ row, group }) => <RosterRow key={JSON.stringify([row.runtime, row.provider, group.controller])}>
          <th scope="row" className={rowName}><b className="block font-cond text-count leading-6 font-semibold">{group.controller || "Not reported"}</b><span className="text-muted-foreground">{providerName(row.provider)}, {runtimeName(row.runtime)}</span></th>
          <RosterCell end className={cellPad}>{group.startup.samples} of {group.pods}</RosterCell>
          <RosterCell end className={cellPad}>{startupDuration(group.startup.p50Ms)}</RosterCell>
          <RosterCell end className={`${cellPad} font-semibold text-foreground`}>{startupDuration(group.startup.p95Ms)}</RosterCell>
          <RosterCell end className={cellPad}>{startupDuration(group.scheduled.p95Ms)}</RosterCell>
          <RosterCell end className={cellPad}>{startupDuration(group.afterPlacement.p95Ms)}</RosterCell>
          <RosterCell>{group.slowest ? <Link href={computeHref({ namespace, pod: group.slowest.uid })} aria-label={`${group.slowest.name} · ${startupDuration(group.slowest.startupMs)}`}>{group.slowest.name}</Link> : "—"}</RosterCell>
        </RosterRow>)}</tbody>
      </Roster>
    </div>}
    <p className="pt-2.5 text-note text-muted-foreground">Placed and Then are the 95% marks of the pods with a placement time ({groups.reduce((sum, { group }) => sum + group.scheduled.samples, 0)} here). Each mark stands alone, so they do not add up.</p>
  </Section>
}

export function Charges({ charges, failed, at, namespace }: { charges?: ReturnType<typeof chargesByAdapter>; failed: boolean; at?: number; namespace: string }) {
  return <Section title="Charged so far">
    {failed ? <p role="status" className="text-(--text-secondary)">The sandbox charges could not be read. The prices of the machines are not affected.</p>
      : !charges ? <p className="text-muted-foreground">Reading the charges</p>
      : charges.length === 0 ? <p className="text-muted-foreground">No sandbox in this view.</p>
      : <>
        <dl>{charges.map(group => <div key={group.adapter} className="flex items-baseline justify-between gap-4 border-b border-rule py-2 last:border-b-0">
          <dt>{group.adapter ? providerName(group.adapter) : "No place yet"}</dt><dd className="text-right tabular-nums"><Prices data={group}/></dd>
        </div>)}</dl>
        <p className="pt-2 text-note text-muted-foreground">Each sandbox over its whole life, added up by provider{at ? `, as of ${timestamp(new Date(at).toISOString())}` : ""}.</p>
      </>}
    <p className="flex flex-wrap gap-x-5 gap-y-1 pt-2.5 text-note font-medium">
      <Link href={`/dashboard/workloads/${namespace && `?namespace=${encodeURIComponent(namespace)}`}`}>The sandboxes</Link>
      <Link href={computeHref({ namespace }, "sandboxes/")}>Their machines</Link>
    </p>
  </Section>
}

/** Every figure behind the drawing, with how much of it was reported. */
export function Figures({ rows, namespace }: { rows: ProviderEvidence[]; namespace: string }) {
  if (!rows.length) return null
  const coverage = (samples: number, total: number, word: string) => <small className="block text-meta text-muted-foreground">{samples} of {total} {word}</small>
  return <Section title="All the figures" className="mt-10">
    <div role="region" aria-label="All the figures, scrolls sideways" tabIndex={0} className="overflow-x-auto">
      <Roster label="Providers and their figures" className="min-w-[56rem]">
        <thead><tr>
          <RosterHead>Provider</RosterHead><RosterHead end>Machines ready</RosterHead><RosterHead end>Pods</RosterHead><RosterHead end>Started, half / 95%</RosterHead>
          <RosterHead end>Processor</RosterHead><RosterHead end>Memory</RosterHead><RosterHead end>An hour</RosterHead><RosterHead end>Traces</RosterHead>
        </tr></thead>
        <tbody>{rows.map(row => <RosterRow key={JSON.stringify([row.provider, row.runtime])}>
          <th scope="row" className={rowName}>
            <Link href={computeHref({ namespace, runtime: row.runtime, provider: row.provider })} aria-label={`Inspect ${providerName(row.provider)} ${runtimeName(row.runtime)} inventory`} className="font-cond text-count leading-6 font-semibold text-foreground">{providerName(row.provider)}</Link>
            <span className="block text-note text-muted-foreground">{runtimeName(row.runtime)}</span>
          </th>
          <RosterCell end>{row.ready} of {row.workers}</RosterCell>
          <RosterCell end>{row.pods}{row.failed > 0 && <small className="block text-meta text-status-failed-text">{row.failed} failed</small>}</RosterCell>
          <RosterCell end><span className="block whitespace-nowrap">{row.startup.samples ? `${startupDuration(row.startup.p50Ms)} / ${startupDuration(row.startup.p95Ms)}` : "No timing"}</span>{coverage(row.startup.samples, row.pods, "timed")}</RosterCell>
          <RosterCell end><span className="block">{cpu(row.cpu.value)}</span>{coverage(row.cpu.samples, row.cpu.total, "read")}</RosterCell>
          <RosterCell end><span className="block">{memory(row.memory.value)}</span>{coverage(row.memory.samples, row.memory.total, "read")}</RosterCell>
          <RosterCell end><Prices data={row.rate}/></RosterCell>
          <RosterCell end>{row.latest ? <Link href={computeHref({ namespace, pod: row.latest.uid, tab: "trace" })} title={`${row.latest.namespace}/${row.latest.name}`}
            aria-label={`Open latest ${providerName(row.provider)} trace for ${row.latest.name}`} className="font-medium whitespace-nowrap">{row.traced} of {row.pods}</Link> : <span className="text-muted-foreground">No trace</span>}</RosterCell>
        </RosterRow>)}</tbody>
      </Roster>
    </div>
  </Section>
}

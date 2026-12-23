"use client"

import { useQuery } from "@tanstack/react-query"
import { RefreshCw } from "lucide-react"

import { LineState } from "@/components/line/line-state"
import { Roster, RosterCell, RosterHead, RosterName, RosterRow } from "@/components/line/roster"
import { Section } from "@/components/line/section"
import { StatusPill } from "@/components/ui/status-chip"
import { useAuth } from "@/lib/auth-context"
import { PageBody, PageHead } from "@/components/line/page-head"
import { ConsoleButton } from "@/components/ui/console-button"

type Series = [number, number][]
type Check = { name: string; state: "healthy" | "failing"; ms?: number }
type Bucket = { name: string; bytes: number | null; objects: number | null; at: string | null; operations: number; internalErrors: number }
type Snapshot = {
  observedAt: number
  checks: Check[]
  backend: {
    requests: Series | null; latency: Series | null; errors: number | null; memory: number | null;
    scratch: number | null; jobs: number | null; worker: number | null; traces: number | null; alerts: string[] | null
  }
  storage: { state: "ok" | "stale" | "unavailable"; buckets: Bucket[] }
  vercel: {
    state: "ok" | "unavailable"; from?: string; to?: string; cost?: number;
    rows: Array<{ name: string; quantity: number; unit: string; cost: number }>
  }
}
const numeric = new Intl.NumberFormat(undefined, { maximumFractionDigits: 2 })
const dollars = new Intl.NumberFormat("en-US", { style: "currency", currency: "USD", minimumFractionDigits: 2, maximumFractionDigits: 4 })
const amount = (value: number | null | undefined) => value == null ? "—" : numeric.format(value)
const gib = (value: number | null) => value == null ? "—" : numeric.format(value / 1024 ** 3) + " GiB"
const last = (series: Series | null) => series?.at(-1)?.[1] ?? null
const date = (value?: string | null) => value ? new Intl.DateTimeFormat(undefined, {
  month: "short", day: "numeric", hour: "numeric", minute: "2-digit",
}).format(new Date(value)) : "—"

function Metric({ label, value, description }: { label: string; value: string; description: string }) {
  return <div className="min-w-0">
    <dt className="text-note text-muted-foreground">{label}</dt>
    <dd className="pt-1 font-cond text-figure leading-[42px] font-semibold tracking-[-0.6px] tabular-nums">{value}</dd>
    <dd className="text-note text-(--text-secondary)">{description}</dd>
  </div>
}

function Trend({ title, data, scale = 1, suffix }: { title: string; data: Series | null; scale?: number; suffix: string }) {
  const max = Math.max(0, ...(data ?? []).map(point => point[1] * scale))
  const latest = last(data)
  return <figure className="min-w-0">
    <figcaption className="flex items-baseline justify-between gap-2">
      <span className="font-cond text-count leading-6 font-semibold">{title}</span>
      <span className="text-(--text-secondary) tabular-nums">{latest == null ? "—" : amount(latest * scale) + suffix}</span>
    </figcaption>
    {data?.length ? <>
      <div role="img" aria-label={title + " over the last 24 hours"} className="mt-3 flex h-20 items-end gap-px border-b border-rule-strong">
        {data.map(([at, value]) => <div key={at} className="grow bg-chart-2"
          title={date(new Date(at * 1000).toISOString()) + ", " + amount(value * scale) + suffix}
          style={{ height: max > 0 ? Math.max(2, value * scale / max * 100) + "%" : 2 }} />)}
      </div>
      <div aria-hidden="true" className="mt-1 flex justify-between text-meta text-muted-foreground"><span>24 hours ago</span><span>now</span></div>
    </> : <p className="pt-3 text-note text-muted-foreground">No reading in the last 24 hours.</p>}
  </figure>
}

type HealthRow = Omit<Check, "state"> & { state: Check["state"] | "unknown" }

function healthRows({ checks, backend }: Pick<Snapshot, "checks" | "backend">): HealthRow[] {
  const targets: [string, number | null][] = [
    ["Prometheus worker scrape", backend.worker],
    ["Tempo trace receiver", backend.traces],
  ]
  return [
    ...checks,
    ...targets.map(([name, value]) => ({
      name, state: value == null ? "unknown" as const : value === 1 ? "healthy" as const : "failing" as const,
    })),
  ]
}

function Health({ rows, alerts }: { rows: HealthRow[]; alerts: string[] | null }) {
  return <Section title="Health" meta={alerts == null ? "Alerts could not be read" : alerts.length === 0 ? "No alert is firing" : `${alerts.length} ${alerts.length === 1 ? "alert is" : "alerts are"} firing`}>
    <ul>{rows.map(row => <li key={row.name} className="flex items-center justify-between gap-3 border-b border-rule py-2 last:border-b-0">
      <span>{row.name}</span>
      <div className="flex items-center gap-3">
        {row.ms != null && <span className="text-note text-muted-foreground tabular-nums">{amount(row.ms)} ms</span>}
        <StatusPill tone={row.state === "failing" ? "failed" : row.state} label={row.state === "failing" ? "Failing" : row.state === "healthy" ? "Healthy" : "Unknown"} />
      </div>
    </li>)}</ul>
    {!!alerts?.length && <ul aria-label="Firing alerts" className="pt-2 text-status-failed-text">
      {alerts.map(alert => <li key={alert}>{alert}</li>)}
    </ul>}
  </Section>
}

function Storage({ storage }: Pick<Snapshot, "storage">) {
  return <Section title="Cloud storage" meta={storage.state === "stale" ? "The last reading Cloudflare gave" : "Cloudflare R2, last 24 hours"}>
    {storage.buckets.length === 0 ? <p className="text-muted-foreground">Cloudflare gave no storage reading.</p> :
      <div className="overflow-x-auto">
        <Roster label="Storage buckets" className="whitespace-nowrap">
          <thead><tr>
            {["Bucket", "Stored", "Objects", "Operations", "Internal errors", "Read at"].map((label, index) => <RosterHead key={label} end={index > 0}>{label}</RosterHead>)}
          </tr></thead>
          <tbody>{storage.buckets.map(row => <RosterRow key={row.name}>
            <RosterName><span className="font-cond text-count font-semibold">{row.name}</span></RosterName>
            {[gib(row.bytes), amount(row.objects), amount(row.operations), amount(row.internalErrors), date(row.at)].map((value, index) => <RosterCell key={index} end>{value}</RosterCell>)}
          </RosterRow>)}</tbody>
        </Roster>
      </div>}
  </Section>
}

function Vercel({ vercel }: Pick<Snapshot, "vercel">) {
  return <Section title="Vercel usage" meta={vercel.to ? `${date(vercel.from)} to ${date(vercel.to)}` : "No billing export"}>
    {vercel.state === "unavailable" ? <p className="text-muted-foreground">No project usage export is connected.</p> : <>
      <p className="pt-1 font-cond text-figure leading-[42px] font-semibold tracking-[-0.6px] tabular-nums">{vercel.cost == null ? "—" : dollars.format(vercel.cost)}<small className="ml-1.5 text-[17px] font-medium tracking-normal text-muted-foreground">USD</small></p>
      <div className="overflow-x-auto">
        <Roster label="Vercel services" className="whitespace-nowrap">
          <thead><tr><RosterHead>Service</RosterHead><RosterHead end>Usage</RosterHead><RosterHead end>Cost</RosterHead></tr></thead>
          <tbody>{vercel.rows.map(row => <RosterRow key={row.name}>
            <RosterName>{row.name}</RosterName><RosterCell end>{amount(row.quantity)} {row.unit}</RosterCell><RosterCell end>{dollars.format(row.cost)}</RosterCell>
          </RosterRow>)}</tbody>
        </Roster>
      </div>
    </>}
  </Section>
}

function healthSay(rows: HealthRow[], alerts: string[] | null) {
  const failing = rows.filter(row => row.state === "failing").length
  const unknown = rows.filter(row => row.state === "unknown").length
  const first = failing ? `${failing} of ${rows.length} checks ${failing === 1 ? "is" : "are"} failing` : unknown ? `Nothing is failing, but ${unknown} of ${rows.length} checks did not answer` : `All ${rows.length} checks pass`
  return `${first}${alerts?.length ? `, and ${alerts.length} ${alerts.length === 1 ? "alert is" : "alerts are"} firing` : ""}.`
}

export function UsageDashboard() {
  const { idToken, isLoading } = useAuth()
  const usage = useQuery({
    queryKey: ["console", "tautau-observability"],
    enabled: !!idToken,
    refetchInterval: 60_000,
    queryFn: async ({ signal }): Promise<Snapshot> => {
      const response = await fetch((process.env.NEXT_PUBLIC_BASE_PATH || "") + "/api/observability/tautau",
        { signal, headers: { Authorization: "Bearer " + idToken }, cache: "no-store" })
      if (response.status === 401 || response.status === 403) throw Error("Observability access is required to view tautau.")
      if (!response.ok) throw Error("The usage collector is unavailable.")
      return response.json()
    },
  })
  const snapshot = usage.data
  const stale = !!snapshot && (usage.isError || usage.dataUpdatedAt / 1000 - snapshot.observedAt > 180)
  const rows = snapshot ? healthRows(snapshot) : []
  const refresh = <ConsoleButton disabled={usage.isFetching || !idToken} onClick={() => void usage.refetch()}>
    <RefreshCw size={15} aria-hidden="true" className={usage.isFetching ? "motion-safe:animate-spin" : undefined} /> Refresh
  </ConsoleButton>
  return <>
    <PageHead
      title="tautau"
      line={!!snapshot}
      say={snapshot ? healthSay(rows, snapshot.backend.alerts) : "Production usage and health."}
      crumbs={[{ label: "tautau" }]}
      actions={<>
        {snapshot && <span role="status" className={stale ? "text-note text-status-degraded-text" : "text-note text-muted-foreground"}>{stale ? "Old, from " : "Read at "}{date(new Date(snapshot.observedAt * 1000).toISOString())}</span>}
        {refresh}
      </>}
    />
    {snapshot ? <PageBody className="gap-9">
      <dl className="grid grid-cols-2 gap-x-10 gap-y-6 lg:grid-cols-4">
        <Metric label="API latency" value={last(snapshot.backend.latency) == null ? "—" : amount(last(snapshot.backend.latency)! * 1000) + " ms"} description="95th percentile, over five minutes" />
        <Metric label="Server errors" value={amount(snapshot.backend.errors)} description="Backend answers, last 15 minutes" />
        <Metric label="Worker memory" value={snapshot.backend.memory == null ? "—" : amount(snapshot.backend.memory * 100) + "%"} description="Of the limit it was given" />
        <Metric label="Scratch space" value={gib(snapshot.backend.scratch)} description="Free on the media worker" />
      </dl>
      <div className="grid items-start gap-10 xl:grid-cols-[1.6fr_1fr]">
        <Section title="Backend API" meta={snapshot.backend.jobs == null ? undefined : amount(snapshot.backend.jobs) + " active jobs"}>
          <div className="grid gap-x-10 gap-y-6 pt-2 sm:grid-cols-2">
            <Trend title="Requests per second" data={snapshot.backend.requests} suffix="/s" />
            <Trend title="95th percentile latency" data={snapshot.backend.latency} scale={1000} suffix=" ms" />
          </div>
        </Section>
        <Health rows={rows} alerts={snapshot.backend.alerts} />
      </div>
      <Storage storage={snapshot.storage} />
      <Vercel vercel={snapshot.vercel} />
    </PageBody> : usage.isError ? <LineState kind="error" title="The signals could not be read" className="mt-6">{usage.error.message}</LineState>
      : isLoading || idToken ? <LineState kind="loading" title="Reading production signals" className="mt-6"/>
      : <LineState kind="empty" title="Sign in to see production signals" className="mt-6"/>}
  </>
}

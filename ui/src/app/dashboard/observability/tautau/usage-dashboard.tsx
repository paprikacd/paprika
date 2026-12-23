"use client"

import { useQuery } from "@tanstack/react-query"
import Link from "next/link"
import { RefreshCw } from "lucide-react"

import { Blueprint, BoardHeader } from "@/components/ui/blueprint"
import { StatusPill } from "@/components/ui/status-chip"
import { useAuth } from "@/lib/auth-context"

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
  return <div className="min-w-0 p-4">
    <dt className="text-note text-muted-foreground">{label}</dt>
    <dd className="mt-1 font-cond text-2xl font-semibold tabular-nums">{value}</dd>
    <p className="mt-1 text-meta text-muted-foreground">{description}</p>
  </div>
}

function Trend({ title, data, scale = 1, suffix }: { title: string; data: Series | null; scale?: number; suffix: string }) {
  const max = Math.max(0, ...(data ?? []).map(point => point[1] * scale))
  const latest = last(data)
  return <figure className="min-w-0 p-4">
    <figcaption className="flex items-baseline justify-between gap-2 text-note">
      <span className="font-semibold">{title}</span>
      <span className="font-mono tabular-nums text-muted-foreground">{latest == null ? "—" : amount(latest * scale) + suffix}</span>
    </figcaption>
    {data?.length ? <>
      <div role="img" aria-label={title + " over the last 24 hours"} className="mt-4 flex h-20 items-end gap-px border-b border-rule">
        {data.map(([at, value]) => <div key={at} className="grow rounded-t-sm bg-steel-600 dark:bg-steel-400"
          title={date(new Date(at * 1000).toISOString()) + " · " + amount(value * scale) + suffix}
          style={{ height: max > 0 ? Math.max(2, value * scale / max * 100) + "%" : 2 }} />)}
      </div>
      <div aria-hidden="true" className="mt-1 flex justify-between text-meta text-muted-foreground"><span>24 hours ago</span><span>Now</span></div>
    </> : <p className="mt-4 text-note text-muted-foreground">No samples in the last 24 hours.</p>}
  </figure>
}

function Health({ checks, backend }: Pick<Snapshot, "checks" | "backend">) {
  const targets: [string, number | null][] = [
    ["Prometheus worker scrape", backend.worker],
    ["Tempo trace receiver", backend.traces],
  ]
  const rows: (Omit<Check, "state"> & { state: Check["state"] | "unknown" })[] = [
    ...checks,
    ...targets.map(([name, value]) => ({
      name, state: value == null ? "unknown" as const : value === 1 ? "healthy" as const : "failing" as const,
    })),
  ]
  return <Blueprint>
    <BoardHeader title="Health" meta={backend.alerts == null ? "Alert status unavailable" : backend.alerts.length === 0 ? "No firing alerts" : backend.alerts.length + " firing alerts"} />
    <ul className="divide-y divide-rule-soft">
      {rows.map(row => <li key={row.name} className="flex items-center justify-between gap-2 px-4 py-2.5 text-note">
        <span>{row.name}</span>
        <div className="flex items-center gap-2">
          {row.ms != null && <span className="font-mono text-meta text-muted-foreground">{amount(row.ms)} ms</span>}
          <StatusPill tone={row.state === "failing" ? "failed" : row.state} label={row.state === "failing" ? "Failing" : row.state === "healthy" ? "Healthy" : "Unknown"} />
        </div>
      </li>)}
    </ul>
    {!!backend.alerts?.length && <ul aria-label="Firing alerts" className="border-t border-rule px-4 py-2 text-note text-status-failed-text">
      {backend.alerts.map(alert => <li key={alert}>{alert}</li>)}
    </ul>}
  </Blueprint>
}

function Storage({ storage }: Pick<Snapshot, "storage">) {
  return <Blueprint>
    <BoardHeader title="Cloud storage" meta={storage.state === "stale" ? "Last successful Cloudflare sample" : "Cloudflare R2 · last 24 hours"} />
    {storage.buckets.length === 0 ? <p className="p-4 text-note text-muted-foreground">Cloudflare storage data is unavailable.</p> :
      <div className="overflow-x-auto">
        <table className="w-full whitespace-nowrap text-left text-note">
          <thead className="bg-muted text-meta text-muted-foreground"><tr>
            {["Bucket", "Stored", "Objects", "Operations", "Internal errors", "Sample"].map(label => <th key={label} scope="col" className="px-4 py-2">{label}</th>)}
          </tr></thead>
          <tbody className="divide-y divide-rule-soft">
            {storage.buckets.map(row => <tr key={row.name}>
              <th scope="row" className="px-4 py-3 font-medium">{row.name}</th>
              {[gib(row.bytes), amount(row.objects), amount(row.operations), amount(row.internalErrors), date(row.at)].map((value, index) =>
                <td key={index} className="px-4 py-3 tabular-nums">{value}</td>)}
            </tr>)}
          </tbody>
        </table>
      </div>}
  </Blueprint>
}

function Vercel({ vercel }: Pick<Snapshot, "vercel">) {
  return <Blueprint>
    <BoardHeader title="Vercel usage" meta={vercel.to ? "Billing export · through " + date(vercel.to) : "Billing export unavailable"} />
    {vercel.state === "unavailable" ? <p className="p-4 text-note text-muted-foreground">No project usage export is connected.</p> :
      <div className="overflow-x-auto">
        <details className="group" open>
          <summary className="flex cursor-pointer list-none items-center justify-between gap-3 border-b border-rule px-4 py-3 text-note">
            <span>{date(vercel.from)} to {date(vercel.to)}</span>
            <strong className="font-mono tabular-nums">{vercel.cost == null ? "—" : dollars.format(vercel.cost)} USD</strong>
          </summary>
          <table className="w-full whitespace-nowrap text-left text-note">
            <thead className="bg-muted text-meta text-muted-foreground"><tr>
              {["Service", "Usage", "Cost"].map(label => <th key={label} scope="col" className="px-4 py-2">{label}</th>)}
            </tr></thead>
            <tbody className="divide-y divide-rule-soft">
              {vercel.rows.map(row => <tr key={row.name}>
                <th scope="row" className="px-4 py-2.5 font-medium">{row.name}</th>
                <td className="px-4 py-2.5 tabular-nums">{amount(row.quantity)} {row.unit}</td>
                <td className="px-4 py-2.5 tabular-nums">{dollars.format(row.cost)}</td>
              </tr>)}
            </tbody>
          </table>
        </details>
      </div>}
  </Blueprint>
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
  return <main className="mx-auto max-w-screen-2xl space-y-4 px-5 pb-8 pt-4">
    <header className="flex flex-wrap items-end justify-between gap-3 border-b border-rule pb-4">
      <div>
        <Link href="/dashboard/observability/" className="text-note text-muted-foreground underline underline-offset-4">Observability</Link>
        <h1 className="mt-1 font-cond text-title font-semibold leading-none">tautau</h1>
        <p className="mt-2 text-note text-muted-foreground">Production usage and health</p>
      </div>
      <div className="flex items-center gap-3">
        {snapshot && <span role="status" className="text-meta text-muted-foreground">{stale ? "Last known data · " : "Checked "}{date(new Date(snapshot.observedAt * 1000).toISOString())}</span>}
        <button type="button" disabled={usage.isFetching || !idToken} onClick={() => void usage.refetch()}
          className="inline-flex h-10 items-center gap-2 rounded-md border border-rule bg-background px-3 text-note hover:bg-muted disabled:opacity-50">
          <RefreshCw size={15} aria-hidden="true" className={usage.isFetching ? "motion-safe:animate-spin" : undefined} /> Refresh
        </button>
      </div>
    </header>
    {snapshot ? <>
      <dl className="grid grid-cols-2 divide-x divide-rule rounded-lg border border-rule bg-card lg:grid-cols-4">
        <Metric label="API latency" value={last(snapshot.backend.latency) == null ? "—" : amount(last(snapshot.backend.latency)! * 1000) + " ms"} description="95th percentile · five-minute window" />
        <Metric label="Server errors" value={amount(snapshot.backend.errors)} description="Backend responses · last 15 minutes" />
        <Metric label="Worker memory" value={snapshot.backend.memory == null ? "—" : amount(snapshot.backend.memory * 100) + "%"} description="Share of configured memory limit" />
        <Metric label="Scratch space" value={gib(snapshot.backend.scratch)} description="Free on the media worker" />
      </dl>
      <div className="grid items-start gap-4 xl:grid-cols-[1.3fr_1fr]">
        <Blueprint>
          <BoardHeader title="Backend API" meta={snapshot.backend.jobs == null ? undefined : amount(snapshot.backend.jobs) + " active jobs"} />
          <div className="grid divide-y divide-rule sm:grid-cols-2 sm:divide-x sm:divide-y-0">
            <Trend title="Requests per second" data={snapshot.backend.requests} suffix="/s" />
            <Trend title="95th percentile latency" data={snapshot.backend.latency} scale={1000} suffix=" ms" />
          </div>
        </Blueprint>
        <Health checks={snapshot.checks} backend={snapshot.backend} />
      </div>
      <Storage storage={snapshot.storage} />
      <Vercel vercel={snapshot.vercel} />
    </> : <div className="rounded-lg border border-rule bg-card p-6 text-note text-muted-foreground" role={usage.isError ? "alert" : "status"}>
      {usage.isError ? usage.error.message : isLoading || idToken ? "Loading production signals…" : "Sign in to view production signals."}
    </div>}
  </main>
}

"use client"

import type { PromiseClient } from "@connectrpc/connect"
import { keepPreviousData, useQuery, type UseQueryResult } from "@tanstack/react-query"
import Link from "next/link"
import { useMemo, useState, useSyncExternalStore } from "react"

import { ProviderLibrary, useProviderTypes } from "@/app/dashboard/observability/provider-library"
import { LineRule } from "@/components/line/line-link"
import { PageHead } from "@/components/line/page-head"
import { PickTabs, Roster, RosterCell, RosterHead, RosterName, RosterRow, RosterTools } from "@/components/line/roster"
import { Section } from "@/components/line/section"
import { ConsoleButton, consoleButtonClass } from "@/components/ui/console-button"
import { SearchField } from "@/components/ui/search-field"
import { Seg } from "@/components/ui/seg"
import { StatusPill } from "@/components/ui/status-chip"
import type { PaprikaService } from "@/gen/paprika/v1/api_connect"
import { DataState } from "@/gen/paprika/v1/api_pb"
import { getFleetClient } from "@/lib/fleet-client"
import { QUERY_STALE_TIME } from "@/lib/query-provider"
import type { StatusTone } from "@/lib/status-tone"
import { cn } from "@/lib/utils"

/**
 * Where Paprika reads signals from.
 *
 * The sources are ObservabilityProvider records on the API server's own
 * cluster, so the list works whether or not the observability gateway is
 * there. The kinds of source and the count of what agents asked come from the
 * gateway. Each of those says so in the server's own words when it is missing.
 */

export type ObservabilityClient = Pick<
  PromiseClient<typeof PaprikaService>,
  | "listObservabilityProviders"
  | "getObservabilityUsage"
  | "listObservabilityProviderTypes"
  | "getObservabilityProviderType"
  | "validateObservabilityProvider"
  | "createObservabilityProvider"
>

export interface ObservabilityViewProps {
  client?: ObservabilityClient
}

const counter = new Intl.NumberFormat("en-US")

function subscribeToNothing() {
  return () => {}
}

export function ObservabilityView({ client }: ObservabilityViewProps) {
  const resolved = useMemo(() => client ?? getFleetClient(), [client])

  const providers = useQuery({
    queryKey: ["console", "observability-providers"],
    queryFn: async ({ signal }) =>
      resolved.listObservabilityProviders({}, { signal }),
    staleTime: QUERY_STALE_TIME.STANDARD_MS,
    placeholderData: keepPreviousData,
  })

  const usage = useQuery({
    queryKey: ["console", "observability-usage"],
    queryFn: async ({ signal }) => resolved.getObservabilityUsage({}, { signal }),
    staleTime: QUERY_STALE_TIME.STANDARD_MS,
    placeholderData: keepPreviousData,
  })

  // This page is statically prerendered, so the server pass and the client's
  // first hydration render must agree: the server snapshot renders no origin
  // (no footer), and React swaps in the client snapshot after hydration.
  const gatewayOrigin = useSyncExternalStore(
    subscribeToNothing,
    () => window.location.origin,
    () => "",
  )

  const [adding, setAdding] = useState(false)
  const [pick, setPick] = useState<SourcePick>("all")
  const [search, setSearch] = useState("")
  const kinds = useProviderTypes(resolved)
  const kindCount = kinds.data?.state === DataState.OK ? kinds.data.types.length : undefined

  const items = providers.data?.items ?? []
  const term = search.trim().toLowerCase()
  const shown = items.filter(item => (pick === "all" || pickOf(item) === pick) &&
    (!term || [item.name, item.namespace, item.type, item.endpoint].some(word => word.toLowerCase().includes(term))))

  return <>
    <PageHead
      title="Observability"
      line={false}
      say={providers.isSuccess ? providersSay(items) : undefined}
      actions={<>
        {items.some((item) => item.namespace === "tautau" && item.name === "tautau-podcast-prometheus") &&
          <Link href="/dashboard/observability/tautau/" className={consoleButtonClass()}>tautau usage and health</Link>}
        <ConsoleButton tone="primary" onClick={() => setAdding(true)}>Add a source</ConsoleButton>
      </>}
    />
    <RosterTools>
      {adding ? <p className="mr-auto text-name text-(--text-secondary)">Pick what you want Paprika to read from.</p>
        : <PickTabs label="Sources by state" className="mr-auto" value={pick} onValueChange={setPick} options={[
          { value: "all", label: "All", count: providers.isSuccess ? items.length : undefined },
          { value: "fix", label: "Needs a fix", count: providers.isSuccess ? items.filter(item => pickOf(item) === "fix").length : undefined },
          { value: "working", label: "Working", count: providers.isSuccess ? items.filter(item => pickOf(item) === "working").length : undefined },
        ]}/>}
      <Seg label="Show" value={adding ? "kinds" : "yours"} onValueChange={value => setAdding(value === "kinds")}
        options={[{ value: "yours", label: "Yours" }, { value: "kinds", label: kindCount === undefined ? "Kinds" : `${counter.format(kindCount)} ${kindCount === 1 ? "kind" : "kinds"}` }]}/>
      {!adding && <SearchField label="Filter sources" hideLabel placeholder="Name or kind" value={search} onChange={setSearch} className="w-full sm:w-[200px]"/>}
    </RosterTools>
    <LineRule/>
    {adding ? <ProviderLibrary client={resolved} onDone={() => setAdding(false)}/>
      : providers.isPending ? <p role="status" aria-live="polite" className="py-6 text-muted-foreground">Reading the sources</p>
      : providers.isError ? <div role="alert" className="py-6 text-(--text-secondary)">The sources could not be read. They may well be there. <ConsoleButton className="ml-2" onClick={() => void providers.refetch()}>Try again</ConsoleButton></div>
      : items.length === 0 ? <p role="status" className="max-w-[80ch] py-6 text-(--text-secondary)">
        No source yet. Add one here, apply an ObservabilityProvider manifest, or annotate a Service
        with <code className="font-mono text-note">observability.paprika.io/discover=true</code>.
      </p>
      : shown.length === 0 ? <p className="py-6 text-(--text-secondary)">No sources match this filter.</p>
      : <SourceTable items={shown}/>}
    {providers.isSuccess && !adding && <p className="pt-4 text-note text-muted-foreground">{counter.format(shown.length)} of {counter.format(providers.data.total)}, index generation {providers.data.indexGeneration.toString()}</p>}
    <ToolUsage usage={usage} origin={gatewayOrigin}/>
  </>
}

type Provider = Awaited<ReturnType<ObservabilityClient["listObservabilityProviders"]>>["items"][number]
type SourcePick = "all" | "fix" | "working" | "other"

/** Error, refused and not configured are the reader's to fix. The rest just is not on. */
function pickOf(item: Provider): SourcePick {
  if (item.state === "OK") return "working"
  return ["Error", "Forbidden", "NotConfigured"].includes(item.state) ? "fix" : "other"
}

export function providersSay(items: readonly Provider[]) {
  if (!items.length) return "Paprika reads signals from nowhere yet."
  const working = items.filter(item => pickOf(item) === "working").length
  const broken = items.filter(item => pickOf(item) === "fix").length
  const first = `${counter.format(items.length)} ${items.length === 1 ? "place" : "places"} Paprika reads signals from.`
  if (working === items.length) return `${first} ${items.length === 1 ? "It works" : "All of them work"}.`
  return `${first} ${counter.format(working)} ${working === 1 ? "works" : "work"}${broken ? `, and ${counter.format(broken)} ${broken === 1 ? "needs" : "need"} a fix from you` : ""}.`
}

const columns = ["metrics", "logs", "traces"]

function SourceTable({ items }: { items: Provider[] }) {
  return <Roster label="Observability providers">
    <thead><tr>
      <RosterHead className="md:w-[21%]">Source</RosterHead><RosterHead wide>Kind</RosterHead><RosterHead className="max-md:text-right md:w-[19%]">State</RosterHead>
      {columns.map(signal => <RosterHead key={signal} wide className="capitalize">{signal}</RosterHead>)}
      <RosterHead wide>Other</RosterHead><RosterHead wide className="w-[20%]">Reached at</RosterHead>
    </tr></thead>
    <tbody>{items.map(item => {
      const other = item.signals.filter(signal => !columns.includes(signal))
      return <RosterRow key={`${item.namespace}/${item.name}`}>
        <RosterName note={`${item.type || "unknown"}. ${item.signals.join(", ") || "Signals not reported"}.`}>
          <span className="font-cond text-[20px] leading-6 font-semibold [overflow-wrap:anywhere]">{item.name}</span>
          <span className="block text-note text-muted-foreground">{item.namespace}{item.discovered && <>, <span>found by itself</span></>}</span>
        </RosterName>
        <RosterCell wide>{item.type || "unknown"}</RosterCell>
        <RosterCell className="max-md:text-right"><StatusPill tone={providerStateTone(item.state)} label={providerStateLabel(item.state)}/>
          {item.state !== "OK" && item.reason ? <span className="block text-note text-muted-foreground [overflow-wrap:anywhere]">{item.reason}</span> : null}</RosterCell>
        {columns.map(signal => <RosterCell key={signal} wide>{item.signals.includes(signal)
          ? <><i aria-hidden="true" className="block size-3.5 rounded-full border-[4.5px] border-line"/><span className="sr-only">Yes</span></>
          : <><i aria-hidden="true" className="block h-0.5 w-3.5 bg-ahead"/><span className="sr-only">No</span></>}</RosterCell>)}
        <RosterCell wide>{item.signals.length === 0 ? "not reported" : other.join(", ")}</RosterCell>
        <RosterCell wide className="font-mono text-meta [overflow-wrap:anywhere]">{item.endpoint || "not reported"}</RosterCell>
      </RosterRow>
    })}</tbody>
  </Roster>
}

/**
 * How often agents used these sources. The gateway counts it, so when the
 * gateway cannot be asked its own sentence is shown and no count is.
 */
function ToolUsage({ usage, origin }: { usage: UseQueryResult<Awaited<ReturnType<ObservabilityClient["getObservabilityUsage"]>>>; origin: string }) {
  const { data } = usage
  const counted = data?.state === DataState.OK ? data.tools : undefined
  return <Section title="What agents asked" className="mt-9 max-w-[860px]" meta={counted ? `${counter.format(totalCalls(counted))} calls` : undefined}>
    {usage.isPending ? <p role="status" aria-live="polite" className="py-2 text-muted-foreground">Reading what agents asked</p>
      : usage.isError ? <p role="alert" className="py-2 text-(--text-secondary)">What agents asked could not be read.</p>
      : !counted ? <div role="status" className="py-1 text-(--text-secondary)">
        <p>{data?.unavailableReason || "What agents asked is not counted on this server."}</p>
        <p className="pt-1 text-note text-muted-foreground">No count is shown, because none is known.</p>
      </div>
      : counted.length === 0 ? <p role="status" className="py-2 text-(--text-secondary)">No agent has asked anything yet.</p>
      : <Roster label="Observability tool usage">
        <thead><tr><RosterHead>Tool</RosterHead><RosterHead end>Calls</RosterHead><RosterHead end>Errors</RosterHead><RosterHead end>Error share</RosterHead></tr></thead>
        <tbody>{counted.map(tool => <RosterRow key={tool.name}>
          <th scope="row" className="h-9 border-b border-rule pr-4 text-left font-mono text-note font-normal [overflow-wrap:anywhere]">{tool.name}</th>
          <RosterCell end className="h-9">{counter.format(tool.calls)}</RosterCell>
          <RosterCell end className={cn("h-9", tool.errors > 0 ? "font-semibold text-status-failed-text" : "text-muted-foreground")}>{counter.format(tool.errors)}</RosterCell>
          <RosterCell end className="h-9">{errorShare(tool.calls, tool.errors)}</RosterCell>
        </RosterRow>)}</tbody>
      </Roster>}
    {counted?.length && origin ? <p className="pt-2.5 text-note text-muted-foreground [overflow-wrap:anywhere]">Gateway MCP endpoint: {origin}/observe/mcp</p> : null}
  </Section>
}

/**
 * The provider state arrives in the CR status's own vocabulary, not an enum,
 * so the mapping is an explicit switch: a state word the console has never
 * seen lands on `unknown`, never on a guessed tone.
 */
function providerStateTone(state: string): StatusTone {
  switch (state) {
    case "OK":
      return "healthy"
    case "Error":
      return "failed"
    case "Forbidden":
      return "degraded"
    case "NotConfigured":
    case "NotAvailable":
      return "pending"
    default:
      return "unknown"
  }
}

function providerStateLabel(state: string): string {
  switch (state) {
    case "OK":
      return "Working"
    case "Error":
      return "Error"
    case "Forbidden":
      return "Forbidden"
    case "NotConfigured":
      return "Not configured"
    case "NotAvailable":
      return "Not available"
    case "":
      return "Unknown"
    default:
      return state
  }
}

function totalCalls(tools: { calls: bigint }[]): bigint {
  return tools.reduce((sum, tool) => sum + tool.calls, BigInt(0))
}

function errorShare(calls: bigint, errors: bigint): string {
  if (calls === BigInt(0)) return "—"
  return `${((Number(errors) / Number(calls)) * 100).toFixed(1)}%`
}

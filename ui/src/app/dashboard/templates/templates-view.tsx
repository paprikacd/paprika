"use client"

import type { PromiseClient } from "@connectrpc/connect"
import { useQuery } from "@tanstack/react-query"
import Link from "next/link"
import { useSearchParams } from "next/navigation"
import { useCallback, useMemo, useState } from "react"

import { usePublishConsoleScope } from "@/components/layout/console-header"
import { LineRule } from "@/components/line/line-link"
import { LineState } from "@/components/line/line-state"
import { PageHead } from "@/components/line/page-head"
import { PickTabs, Roster, RosterCell, RosterHead, RosterName, rosterNameClass, RosterRow, RosterTools } from "@/components/line/roster"
import { ConsoleButton, consoleButtonClass } from "@/components/ui/console-button"
import { SearchField } from "@/components/ui/search-field"
import { StatusPill } from "@/components/ui/status-chip"
import type { PaprikaService } from "@/gen/paprika/v1/api_connect"
import type { ApplicationSet } from "@/gen/paprika/v1/api_pb"
import { getFleetClient } from "@/lib/fleet-client"
import { parseFleetQuery } from "@/lib/fleet-query"
import { FLEET_REFRESH_INTERVAL_MS, useFleetRefresh } from "@/lib/fleet-refresh"
import { useConnection } from "@/lib/connection-context"
import type { StatusTone } from "@/lib/status-tone"

/**
 * Templates — the design's name for ApplicationSets, the generators that fan
 * one definition out into many applications.
 *
 * `ListApplicationSets` returns four fields per set: name, namespace, the
 * number of applications it has generated, and a phase derived from its Ready
 * condition. That is all this page shows. The set's generators, its template
 * and its per-application status live on the detail record, which each row
 * links to.
 *
 * The scope bar does not apply here: the RPC filters by namespace only, and
 * the fleet index this console usually scopes against does not carry
 * ApplicationSets at all. The page therefore publishes empty scope signals
 * rather than leaving another view's index generation on screen.
 */

export type TemplatesClient = Pick<
  PromiseClient<typeof PaprikaService>,
  "listApplicationSets"
>

export interface TemplatesViewProps {
  client?: TemplatesClient
}

const MAX_LISTED_SETS = 200

const counter = new Intl.NumberFormat("en-US")

export function TemplatesView({ client }: TemplatesViewProps) {
  const resolved = useMemo(() => client ?? getFleetClient(), [client])
  const searchParams = useSearchParams()
  const { reportRequestOutcome } = useConnection()

  const raw = searchParams.toString()
  // One selected namespace is a filter the RPC can honour. Several is not, so
  // the page asks for everything the caller may see rather than silently
  // answering for one of them.
  const namespace = useMemo(() => {
    const namespaces = parseFleetQuery(raw).state.namespaces
    return namespaces.length === 1 ? namespaces[0] : undefined
  }, [raw])

  usePublishConsoleScope({ intervalMs: FLEET_REFRESH_INTERVAL_MS })

  const sets = useQuery({
    queryKey: ["console", "applicationsets", namespace ?? ""],
    queryFn: async ({ signal }) => {
      const response = await resolved.listApplicationSets(
        namespace ? { namespace } : {},
        { signal }
      )
      return response.applicationsets
    },
  })

  const refetch = sets.refetch
  useFleetRefresh(
    useCallback(() => refetch(), [refetch]),
    { onRequestOutcome: reportRequestOutcome, refreshOnMount: false }
  )

  const [phase, setPhase] = useState("")
  const [search, setSearch] = useState("")
  const rows = sets.data ?? []
  const term = search.trim().toLowerCase()
  const shown = rows.filter(set => (!phase || set.phase === phase) && (!term || `${set.namespace}/${set.name}`.toLowerCase().includes(term)))
  const phases = [...new Set(rows.map(set => set.phase))].sort((a, b) => phaseLabel(a).localeCompare(phaseLabel(b)))
  const scoped = namespace ? ` Only the ${namespace} namespace is shown.` : ""

  return <>
    <PageHead title="Templates" line={false} say={sets.isSuccess ? templatesSay(rows) + scoped : `One definition, many applications.${scoped}`}
      actions={<Link href="/dashboard/applicationsets/" className={consoleButtonClass()}>All sets</Link>}/>
    {sets.isPending ? <LineState kind="loading" title="Reading the sets" className="mt-6"/>
      : sets.isError ? <LineState kind="error" title="The sets could not be read" className="mt-6"
        action={<ConsoleButton onClick={() => void refetch()}>Try again</ConsoleButton>}>They may well be there. This page cannot tell.</LineState>
      : rows.length === 0 ? <LineState kind="empty" title="No set is visible in this scope" className="mt-6">Create an ApplicationSet, and one template makes many applications.</LineState>
      : <>
        <RosterTools>
          <PickTabs label="Sets by state" className="mr-auto" value={phase} onValueChange={setPhase} options={[
            { value: "", label: "All", count: rows.length },
            ...phases.filter(Boolean).map(value => ({ value, label: phaseLabel(value), count: rows.filter(set => set.phase === value).length })),
          ]}/>
          <SearchField label="Filter sets" hideLabel placeholder="Name or namespace" value={search} onChange={setSearch} className="w-full sm:w-[220px]"/>
        </RosterTools>
        <LineRule/>
        {shown.length === 0 ? <p className="py-6 text-(--text-secondary)">No sets match this filter.</p> : <Roster label="ApplicationSets">
          <thead><tr><RosterHead className="md:w-[38%]">Set</RosterHead><RosterHead wide>Namespace</RosterHead><RosterHead className="max-md:text-right">State</RosterHead><RosterHead end>Makes</RosterHead></tr></thead>
          <tbody>{shown.slice(0, MAX_LISTED_SETS).map(set => <RosterRow key={`${set.namespace}/${set.name}`}>
            <RosterName note={set.namespace}><Link href={detailHref(set)} className={rosterNameClass}>{set.name}</Link></RosterName>
            <RosterCell wide className="font-mono text-note">{set.namespace}</RosterCell>
            <RosterCell className="max-md:text-right"><StatusPill tone={phaseTone(set.phase)} label={phaseLabel(set.phase)}/></RosterCell>
            <RosterCell end className="font-cond text-count font-semibold text-foreground">{counter.format(set.applications)}</RosterCell>
          </RosterRow>)}</tbody>
        </Roster>}
        <p className="pt-5 text-note text-muted-foreground">{counter.format(Math.min(shown.length, MAX_LISTED_SETS))} of {counter.format(rows.length)} sets</p>
      </>}
  </>
}

export function templatesSay(rows: readonly ApplicationSet[]) {
  const made = rows.reduce((total, set) => total + set.applications, 0)
  const waiting = rows.filter(set => set.phase === "NotReady").length
  if (!rows.length) return "One definition, many applications."
  return `One definition, many applications. ${counter.format(rows.length)} ${rows.length === 1 ? "set makes" : "sets make"} ${counter.format(made)} ${made === 1 ? "application" : "applications"}.${waiting ? ` ${counter.format(waiting)} ${waiting === 1 ? "is" : "are"} not ready.` : ""}`
}

function detailHref(set: ApplicationSet): string {
  const params = new URLSearchParams({
    namespace: set.namespace,
    name: set.name,
  })
  return `/dashboard/applicationsets/detail/?${params.toString()}`
}

/**
 * The server sends a phase string derived from the Ready condition. Anything
 * it does not recognise is reported verbatim under the unknown tone rather
 * than being forced into a state the console made up.
 */
function phaseTone(phase: string): StatusTone {
  switch (phase) {
    case "Ready":
      return "healthy"
    case "NotReady":
      return "degraded"
    default:
      return "unknown"
  }
}

function phaseLabel(phase: string): string {
  switch (phase) {
    case "Ready":
      return "Ready"
    case "NotReady":
      return "Not ready"
    default:
      return phase || "Unknown"
  }
}

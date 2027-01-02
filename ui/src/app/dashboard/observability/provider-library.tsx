"use client"

import { keepPreviousData, useQuery, useQueryClient } from "@tanstack/react-query"
import { useState } from "react"

import type { ObservabilityClient } from "@/app/dashboard/observability/observability-view"
import { ConsoleButton } from "@/components/ui/console-button"
import { DataState } from "@/gen/paprika/v1/api_pb"
import { QUERY_STALE_TIME } from "@/lib/query-provider"
import { ProviderSetup } from "./provider-setup"

/**
 * The kinds of source the gateway can read, and the way to add one.
 *
 * The list is gateway data. When `ListObservabilityProviderTypes` answers with
 * a state other than OK, the server's own sentence is shown: an empty library
 * and a gateway that cannot be reached are different things.
 */

export function useProviderTypes(client: ObservabilityClient) {
  return useQuery({
    queryKey: ["console", "observability-provider-types"],
    queryFn: async ({ signal }) => client.listObservabilityProviderTypes({}, { signal }),
    staleTime: QUERY_STALE_TIME.STATIC_META_MS,
    placeholderData: keepPreviousData,
  })
}

export function ProviderLibrary({ client, onDone }: { client: ObservabilityClient; onDone: () => void }) {
  const [selected, setSelected] = useState("")
  const queryClient = useQueryClient()
  const types = useProviderTypes(client)
  const entries = types.data?.types ?? []

  async function handleCreated() {
    // The new source lands on the API server's cluster, so read the list again
    // before it comes back into view.
    await queryClient.invalidateQueries({ queryKey: ["console", "observability-providers"] })
    setSelected("")
    onDone()
  }

  if (selected) {
    return <>
      <ConsoleButton tone="quiet" className="mt-3 -ml-3.5" onClick={() => setSelected("")}>Back to all kinds</ConsoleButton>
      <ProviderSetup key={selected} client={client} type={selected} onCreated={handleCreated}/>
    </>
  }
  if (types.isPending) return <p role="status" aria-live="polite" className="py-6 text-muted-foreground">Reading the kinds of source</p>
  if (types.isError) return <p role="alert" className="py-6 text-(--text-secondary)">The kinds of source could not be read. They may well be there.</p>
  if (types.data.state !== DataState.OK) {
    return <p role="status" className="py-6 text-(--text-secondary)">{types.data.unavailableReason || "The kinds of source are not available on this server."}</p>
  }
  if (!entries.length) return <p role="status" className="py-6 text-(--text-secondary)">The gateway did not name any kind of source.</p>
  return <ul aria-label="Provider library" className="grid gap-x-10 md:grid-cols-2">
    {entries.map(entry => <li key={entry.type} className="flex items-start gap-4 border-b border-rule py-3">
      <div className="mr-auto min-w-0">
        <h3 className="font-cond text-[20px] leading-6 font-semibold">{entry.displayName}</h3>
        <p className="text-(--text-secondary)">{entry.summary}</p>
        <p className="text-note text-muted-foreground">{entry.vendor}, {entry.category}. Reads {entry.signals.length ? entry.signals.join(", ") : "signals it has not named"}.</p>
      </div>
      <ConsoleButton aria-label={`Set up ${entry.displayName}`} onClick={() => setSelected(entry.type)}>Set up</ConsoleButton>
    </li>)}
  </ul>
}

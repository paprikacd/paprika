"use client"

import { useQuery } from "@tanstack/react-query"
import { useSearchParams } from "next/navigation"
import { useMemo, useState } from "react"

import { ApplicationDiff } from "@/components/dashboard/drift/application-diff"
import {
  defaultDriftClient,
  type SyncDiffWorkbenchClient,
} from "@/components/dashboard/drift/client"
import { FleetDriftReview } from "@/components/dashboard/fleet-drift-review"
import { usePublishConsoleScope } from "@/components/layout/console-header"
import { Seg } from "@/components/ui/seg"
import {
  parseFleetQuery,
  serializeFleetQuery,
  type FleetQueryState,
} from "@/lib/fleet-query"
import { ApplicationAccessProvider } from "@/lib/access"
import { useRouter } from "@/lib/console-router"

export { ruleMatchesResource } from "@/components/dashboard/drift/model"
export type { SyncDiffWorkbenchClient }

type DiffScope = "application" | "fleet"

function diffHref(params: URLSearchParams): string {
  const query = params.toString()
  return query ? `/dashboard/diff/?${query}` : "/dashboard/diff/"
}

/**
 * What differs from Git, for one application or for all of them. The URL holds
 * which: `view=fleet`, or `namespace` and `name`.
 */
export function SyncDiffWorkbench({
  client = defaultDriftClient,
}: {
  client?: SyncDiffWorkbenchClient
}) {
  const router = useRouter()
  const searchParams = useSearchParams()
  const raw = searchParams.toString()
  const viewParam = searchParams.get("view") ?? ""
  const [appliedViewParam, setAppliedViewParam] = useState(viewParam)
  const [view, setView] = useState<DiffScope>(
    viewParam === "fleet" ? "fleet" : "application",
  )
  if (viewParam !== appliedViewParam) {
    setAppliedViewParam(viewParam)
    if (viewParam === "fleet" || viewParam === "application") setView(viewParam)
  }

  const scope = useMemo<FleetQueryState>(
    () => ({ ...parseFleetQuery(raw).state, sync: ["out_of_sync"] }),
    [raw],
  )
  // Keyed on the scope, not the raw query string: changing which object is
  // selected must not refetch the application list.
  const scopeKey = useMemo(() => serializeFleetQuery(scope).toString(), [scope])
  const applications = useQuery({
    queryKey: ["diff", "applications", scopeKey],
    queryFn: () => client.queryApplications(scope),
  })

  usePublishConsoleScope({
    facets: applications.data?.facets,
    indexGeneration: applications.data?.indexGeneration,
    refreshedAt: applications.dataUpdatedAt || undefined,
    isRefreshing: applications.isFetching,
  })

  /** Shows one application; an empty key shows none. */
  const pick = (application: string) => {
    const params = new URLSearchParams(raw)
    params.delete("view")
    if (application === "") {
      params.delete("namespace")
      params.delete("name")
    } else {
      const [namespace, ...rest] = application.split("/")
      params.set("namespace", namespace)
      params.set("name", rest.join("/"))
    }
    setView("application")
    router.replace(diffHref(params), { scroll: false })
  }

  const scopeSwitch = (
    <Seg
      label="What to compare"
      options={[
        { value: "application" as const, label: "One application" },
        { value: "fleet" as const, label: "Everywhere" },
      ]}
      value={view}
      onValueChange={(next) => {
        setView(next)
        const params = new URLSearchParams(raw)
        if (next === "fleet") params.set("view", "fleet")
        else params.delete("view")
        router.replace(diffHref(params), { scroll: false })
      }}
    />
  )

  if (view === "fleet") {
    return (
      <FleetDriftReview
        scopeSwitch={scopeSwitch}
        onOpenApplication={(namespace, name) => pick(`${namespace}/${name}`)}
      />
    )
  }
  const namespace = searchParams.get("namespace") ?? ""
  const name = searchParams.get("name") ?? ""
  return (
    <ApplicationAccessProvider namespace={namespace} name={name}>
      <ApplicationDiff
        client={client}
        namespace={namespace}
        name={name}
        applications={applications}
        scopeSwitch={scopeSwitch}
        onPick={pick}
      />
    </ApplicationAccessProvider>
  )
}

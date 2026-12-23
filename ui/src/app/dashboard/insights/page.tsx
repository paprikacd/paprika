"use client"

import dynamic from "next/dynamic"
import Link from "next/link"
import { Suspense, useCallback, useEffect, useMemo, useState, useSyncExternalStore } from "react"
import { useSearchParams } from "next/navigation"
import { useLeave, useRegisterLeaveGuard } from "@/components/layout/leave-guard"
import { normalizePathname } from "@/components/layout/navigation"
import { usePageCrumbs, useStopNotes } from "@/components/layout/page-crumbs"
import { useLineRegistration } from "@/components/line/line-link"
import { applicationURL } from "@/lib/application-url"
import { useRouter } from "@/lib/console-router"
import { consoleInsightsClient as client } from "@/lib/insights-console-client"
import { getServerSessionSnapshot, getSessionSnapshot, subscribeSession } from "@/lib/browser-session"
import { sessionFetch } from "@/lib/session-request"
// Only the dependency-light entry is imported statically. The workspace loads below from ./app, not the root entry,
// whose export table would otherwise join the first view.
import {
  HostBridgeProvider,
  readEmbedRequest,
  readInsightsPanel,
  type HostLinkProps,
  type InsightsHostBridge,
  type InsightsPanel,
  type InsightsPlace,
} from "@paprika/insights-ui/core"
import type { InsightsAppProps } from "@paprika/insights-ui/app"

const InsightsApp = dynamic(() => import("@paprika/insights-ui/app"), {
  ssr: false,
  loading: () => <p className="p-10 text-sm text-muted-foreground">Opening Insights…</p>,
})

type AppRef = NonNullable<InsightsAppProps["applications"]>[number]
type AppSummary = NonNullable<InsightsAppProps["applicationSummaries"]>[number]

/** The places that show applications beside what they read, so they need the fleet's list of them. */
const FLEET_PLACES: readonly (InsightsPanel | null)[] = ["alerts", "logs", "workbenches", "events"]
const ALERTS_STOP = "/dashboard/insights/?panel=alerts"

function parseAppRefParam(raw: string | null): AppRef | null {
  if (!raw) return null
  const trimmed = raw.trim()
  const slash = trimmed.indexOf("/")
  if (slash <= 0 || slash >= trimmed.length - 1) return null
  return { namespace: trimmed.slice(0, slash).trim(), name: trimmed.slice(slash + 1).trim() }
}

type QueryAppJSON = {
  identity?: { namespace?: string; name?: string }
  project?: { name?: string }
  health?: string
  sync?: string
  driftCount?: number
  currentStage?: string
  currentClusterLabel?: string
  sourceType?: string
  sourceRevision?: string
  releaseState?: string
  rolloutState?: string
}

function mapFleetHealth(raw?: string): AppSummary["health"] {
  switch (raw) {
    case "FLEET_HEALTH_DEGRADED":
      return "Degraded"
    case "FLEET_HEALTH_FAILED":
      return "Failed"
    case "FLEET_HEALTH_PROGRESSING":
      return "Progressing"
    case "FLEET_HEALTH_HEALTHY":
      return "Healthy"
    default:
      return "Unknown"
  }
}

function mapFleetSync(raw?: string): AppSummary["sync"] {
  switch (raw) {
    case "FLEET_SYNC_STATE_SYNCED":
      return "Synced"
    case "FLEET_SYNC_STATE_OUT_OF_SYNC":
      return "OutOfSync"
    default:
      return "Unknown"
  }
}

function mapSourceType(raw?: string): AppSummary["sourceType"] {
  if (raw === "FLEET_SOURCE_TYPE_OCI") return "oci"
  if (raw === "FLEET_SOURCE_TYPE_HELM") return "helm"
  return "git"
}

function toAppSummary(row: QueryAppJSON): AppSummary | null {
  const namespace = row.identity?.namespace?.trim()
  const name = row.identity?.name?.trim()
  if (!namespace || !name) return null
  const health = mapFleetHealth(row.health)
  const sync = mapFleetSync(row.sync)
  return {
    namespace,
    name,
    project: row.project?.name || "default",
    phase: health,
    health,
    sync,
    outOfSync: row.driftCount ?? 0,
    currentStage: row.currentStage || "production",
    strategy: row.rolloutState && row.rolloutState !== "FLEET_ROLLOUT_STATE_UNSPECIFIED"
      ? row.rolloutState.replace(/^FLEET_ROLLOUT_STATE_/, "").toLowerCase()
      : "Rolling",
    revision: row.sourceRevision || "main",
    releaseRef: `${name}-rel-current`,
    owner: `${row.project?.name || namespace}-sre`,
    onCall: `#oncall-${row.project?.name || namespace}`,
    tier: 1,
    sourceType: mapSourceType(row.sourceType),
    sourceRepo: "",
    sourcePath: `deploy/${name}`,
    cluster: row.currentClusterLabel || "in-cluster",
    sloTarget: 99.9,
    sloActual: health === "Degraded" || health === "Failed" ? 91.8 : 99.96,
    lifecycle: [],
    resources: [],
    healthChecks: [],
    releases: [],
  }
}

/** Everything the page takes from its address. */
function readAddress(search: string) {
  const params = new URLSearchParams(search)
  return {
    example: params.get("example") === "1",
    // An application page frames one widget: the workspace around it does not load.
    embed: readEmbedRequest(search),
    // view=charts opens the chart browser: every chart type on sample data, with no workspace behind it.
    view: params.get("view") === "charts" ? ("charts" as const) : undefined,
    panel: readInsightsPanel(search),
    alertApp: params.get("app"),
    alertId: params.get("alert")?.trim() || null,
  }
}

/** The page's address, kept in step with the menu, with Back and Forward, and with what the workspace writes itself. */
function useAddress() {
  const search = useSearchParams().toString()
  const [address, setAddress] = useState(search)
  useEffect(() => {
    // Two writes in a row arrive one after the other. The first is already history, so it is not followed.
    queueMicrotask(() => {
      if (new URLSearchParams(window.location.search).toString() === search) setAddress(search)
    })
  }, [search])
  return useMemo(() => readAddress(address), [address])
}

/**
 * The bridge's paths are browser paths, so they carry the build's base path. next/link and the router add the base path
 * themselves, so it comes off before a path reaches them.
 */
function routerPath(href: string): string {
  const base = process.env.NEXT_PUBLIC_BASE_PATH ?? ""
  if (!base || (href !== base && !href.startsWith(`${base}/`))) return href
  return href.slice(base.length) || "/"
}

function ConsoleLink({ href, ...rest }: HostLinkProps) {
  return <Link href={routerPath(href)} {...rest} />
}

export default function InsightsPage() {
  // The address is only known in the browser, so the prerendered page leaves this part out.
  return <Suspense fallback={null}><InsightsAtAddress /></Suspense>
}

function InsightsAtAddress() {
  const router = useRouter()
  const address = useAddress()
  const leave = useLeave()
  const registerLeave = useRegisterLeaveGuard()
  const registerLineEntry = useLineRegistration()
  const session = useSyncExternalStore(subscribeSession, getSessionSnapshot, getServerSessionSnapshot)
  // Saved snapshots belong to the signed-in identity; the object is kept stable so the workspace reads it once.
  // The owner is the identity key whatever the session's status: an expired stored token publishes "loading" with the key set,
  // and the workspace reads the owner once, so waiting for "authenticated" would leave snapshots off for the whole session.
  const cache = useMemo(() => ({ snapshotOwner: session.identityKey ?? undefined }), [session.identityKey])
  const [fleetApps, setFleetApps] = useState<{ refs: AppRef[]; summaries: AppSummary[] }>({ refs: [], summaries: [] })
  const [place, setPlace] = useState<InsightsPlace | null>(null)
  const [firing, setFiring] = useState(0)
  // A public demo build (the landing site's copy of the console) names the page a visitor goes back to. That site is
  // static files with no API, so the sample workspace is the only one there is: the demo always opens in example mode.
  const demoHome = process.env.NEXT_PUBLIC_PAPRIKA_DEMO_HOME ?? ""
  // The sample workspace stays until the page is left: the menu's stops do not name it.
  const [sample, setSample] = useState(demoHome !== "" || address.example)
  if (address.example && !sample) setSample(true)
  // The console draws the menu and the bar, except around the public demo and a framed widget.
  const hosted = demoHome === "" && !address.embed
  const { view } = address
  const alertApp = useMemo(() => parseAppRefParam(address.alertApp), [address.alertApp])
  usePageCrumbs(place && !view ? place.trail.map((label) => ({ label })) : [])
  useStopNotes(firing > 0 ? { [ALERTS_STOP]: `${firing} firing` } : {})
  // The demo has no control plane to dry-run a dashboard against. Without validate the import review shows no server
  // checks, instead of a check that fails.
  const insightsClient = useMemo(() => (demoHome ? { ...client, validate: undefined } : client), [demoHome])
  const bridge = useMemo<InsightsHostBridge>(() => {
    const base = process.env.NEXT_PUBLIC_BASE_PATH ?? ""
    return {
      basePath: `${base}/dashboard/insights/`,
      observabilityPath: `${base}/dashboard/observability/`,
      demoHome,
      // Without a base path, next/link takes the bridge's paths as they are.
      LinkComponent: base ? ConsoleLink : Link,
      onNavigate: (href) => leave(href, () => router.push(routerPath(href))),
      ...(hosted
        ? {
            hostMenu: true,
            registerLineEntry,
            registerLeaveGuard: (mayLeave) =>
              registerLeave({
                mayLeave,
                // Every place of the workspace keeps its unsaved work. The chart types are a page of their own.
                stays: (url) =>
                  normalizePathname(routerPath(url.pathname)) === "/dashboard/insights" && url.searchParams.get("view") !== "charts",
              }),
          }
        : {}),
    }
  }, [demoHome, hosted, leave, registerLeave, registerLineEntry, router])
  const fleetPanelNeeded = FLEET_PLACES.includes(address.panel ?? place?.panel ?? null)
  useEffect(() => {
    if (sample || address.embed || view || !fleetPanelNeeded) return
    const controller = new AbortController()
    void sessionFetch(
      "/paprika.v1.PaprikaService/QueryApplications",
      {
        method: "POST",
        headers: { "Content-Type": "application/json", Accept: "application/json" },
        body: JSON.stringify({ pageSize: 200 }),
        signal: controller.signal,
      },
      true,
    )
      .then(async (resp) => {
        if (!resp.ok) return
        const body = (await resp.json()) as { applications?: QueryAppJSON[] }
        const summaries = (body.applications ?? [])
          .map(toAppSummary)
          .filter((item): item is AppSummary => item !== null)
        const refs: AppRef[] = summaries.map((s) => ({ namespace: s.namespace, name: s.name }))
        if (!controller.signal.aborted) setFleetApps({ refs, summaries })
      })
      .catch(() => {})
    return () => controller.abort()
  }, [sample, address.embed, view, fleetPanelNeeded, session.identityKey, session.identityEpoch])
  // The workspace says where it is; the address follows, so the menu does too. No state is passed: Next takes a write
  // that carries its own state for its own, and would not pass it on to the menu.
  const handleRouteSync = useCallback<NonNullable<InsightsAppProps["onRouteSync"]>>((route) => {
    // The chart types are a page beside the workspace. Once the address is theirs, a last word from the workspace is late.
    if (readAddress(window.location.search).view) return
    if (route.panel !== readInsightsPanel(window.location.search)) {
      window.history.pushState(null, "", route.address)
      return
    }
    const params = new URLSearchParams(window.location.search)
    // The menu's stops do not name the sample workspace; the address does, so that it opens again on reload.
    if (new URL(route.address, window.location.href).searchParams.has("example") && !params.has("example")) {
      window.history.replaceState(null, "", route.address)
      return
    }
    if ((params.get("alert") ?? null) === route.alertId) return
    if (route.alertId) params.set("alert", route.alertId)
    else params.delete("alert")
    const search = params.toString()
    window.history.replaceState(null, "", `${window.location.pathname}${search ? `?${search}` : ""}`)
  }, [])
  return (
    <HostBridgeProvider bridge={bridge}>
      {/* What stays on screen above the page: the console's bar, and on a phone its menu bar as well. */}
      <div className={hosted ? "[--insights-host-top:104px] lg:[--insights-host-top:68px]" : "contents"}>
      <InsightsApp
        key={JSON.stringify([session.identityKey, session.identityEpoch])}
        client={insightsClient}
        cache={cache}
        initialExample={sample}
        embed={address.embed}
        view={view}
        applications={fleetApps.refs.length > 0 ? fleetApps.refs : undefined}
        applicationSummaries={fleetApps.summaries.length > 0 ? fleetApps.summaries : undefined}
        initialPanel={address.panel}
        initialAlertApp={alertApp}
        initialAlertId={address.alertId}
        onRouteSync={handleRouteSync}
        onPlaceChange={setPlace}
        onFiringAlerts={setFiring}
        onOpenApplication={(ref) => {
          const href = applicationURL(ref)
          leave(href, () => router.push(href))
        }}
        // A renewed token is a new revision: a banner waiting on sign-in reloads its sources.
        sessionRevision={session.revision}
        // Stable across token renewals; variable values are cached per principal.
        principal={JSON.stringify([session.identityKey, session.identityEpoch])}
        onBack={() => { if (demoHome) window.location.assign(demoHome); else router.push("/dashboard/") }}
      />
      </div>
    </HostBridgeProvider>
  )
}

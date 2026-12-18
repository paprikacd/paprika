"use client"

import dynamic from "next/dynamic"
import Link from "next/link"
import { useCallback, useEffect, useMemo, useState, useSyncExternalStore } from "react"
import { useRouter } from "next/navigation"
import { applicationURL } from "@/lib/application-url"
import { consoleInsightsClient as client } from "@/lib/insights-console-client"
import { getServerSessionSnapshot, getSessionSnapshot, subscribeSession } from "@/lib/browser-session"
import { sessionFetch } from "@/lib/session-request"
// Only the dependency-light entry is imported statically. The workspace loads below from ./app, not the root entry,
// whose export table would otherwise join the first view.
import {
  HostBridgeProvider,
  readEmbedRequest,
  type EmbedRequest,
  type HostLinkProps,
  type InsightsHostBridge,
} from "@paprika/insights-ui/core"
import type { InsightsAppProps } from "@paprika/insights-ui/app"

const InsightsApp = dynamic(() => import("@paprika/insights-ui/app"), {
  ssr: false,
  loading: () => <p className="p-10 text-sm text-muted-foreground">Opening Insights…</p>,
})

type InitialPanel = NonNullable<InsightsAppProps["initialPanel"]>
type AppRef = NonNullable<InsightsAppProps["applications"]>[number]
type AppSummary = NonNullable<InsightsAppProps["applicationSummaries"]>[number]

const VALID_PANELS = new Set<InitialPanel>(["alerts", "logs", "workbenches", "events"])

function parseInitialPanel(raw: string | null): InitialPanel | null {
  if (!raw) return null
  const normalized = raw.trim().toLowerCase() as InitialPanel
  return VALID_PANELS.has(normalized) ? normalized : null
}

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
  const router = useRouter()
  const session = useSyncExternalStore(subscribeSession, getSessionSnapshot, getServerSessionSnapshot)
  // Saved snapshots belong to the signed-in identity; the object is kept stable so the workspace reads it once.
  // The owner is the identity key whatever the session's status: an expired stored token publishes "loading" with the key set,
  // and the workspace reads the owner once, so waiting for "authenticated" would leave snapshots off for the whole session.
  const cache = useMemo(() => ({ snapshotOwner: session.identityKey ?? undefined }), [session.identityKey])
  const [start, setStart] = useState<{
    example: boolean
    embed: EmbedRequest | null
    view?: "charts"
    panel: InitialPanel | null
    alertApp: AppRef | null
    alertId: string | null
  } | null>(null)
  const [fleetApps, setFleetApps] = useState<{ refs: AppRef[]; summaries: AppSummary[] }>({ refs: [], summaries: [] })
  const [fleetPanelActive, setFleetPanelActive] = useState(false)
  // A public demo build (the landing site's copy of the console) names the page a visitor goes back to. That site is
  // static files with no API, so the sample workspace is the only one there is: the demo always opens in example mode.
  const demoHome = process.env.NEXT_PUBLIC_PAPRIKA_DEMO_HOME ?? ""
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
      onNavigate: (href) => router.push(routerPath(href)),
    }
  }, [demoHome, router])
  useEffect(() => {
    queueMicrotask(() => {
      const search = window.location.search
      const params = new URLSearchParams(search)
      // view=charts opens the chart browser: every chart type on sample data, with no workspace behind it.
      setStart({
        example: demoHome !== "" || params.get("example") === "1",
        embed: readEmbedRequest(search),
        view: params.get("view") === "charts" ? "charts" : undefined,
        panel: parseInitialPanel(params.get("panel")),
        alertApp: parseAppRefParam(params.get("app")),
        alertId: params.get("alert")?.trim() || null,
      })
    })
  }, [demoHome])
  const fleetPanelNeeded = Boolean(start && (start.panel !== null || fleetPanelActive))
  useEffect(() => {
    if (!start || start.example || start.embed || start.view === "charts" || !fleetPanelNeeded) return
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
  }, [start, fleetPanelNeeded, session.identityKey, session.identityEpoch])
  const handleRouteSync = useCallback<NonNullable<InsightsAppProps["onRouteSync"]>>((route) => {
    if (route.panel) setFleetPanelActive(true)
    if (typeof window === "undefined") return
    const params = new URLSearchParams(window.location.search)
    if (route.panel) {
      params.set("panel", route.panel)
    } else {
      params.delete("panel")
    }
    if (route.alertId) {
      params.set("alert", route.alertId)
    } else {
      params.delete("alert")
    }
    const qs = params.toString()
    const nextURL = `${window.location.pathname}${qs ? `?${qs}` : ""}`
    if (`${window.location.pathname}${window.location.search}` !== nextURL) {
      window.history.replaceState(window.history.state, "", nextURL)
    }
  }, [])
  if (start === null) return null
  return (
    <HostBridgeProvider bridge={bridge}>
      <InsightsApp
        key={JSON.stringify([session.identityKey, session.identityEpoch])}
        client={insightsClient}
        cache={cache}
        initialExample={start.example}
        // An application page frames one widget: the workspace around it does not load.
        embed={start.embed}
        view={start.view}
        applications={fleetApps.refs.length > 0 ? fleetApps.refs : undefined}
        applicationSummaries={fleetApps.summaries.length > 0 ? fleetApps.summaries : undefined}
        initialPanel={start.panel}
        initialAlertApp={start.alertApp}
        initialAlertId={start.alertId}
        onRouteSync={handleRouteSync}
        onOpenApplication={(ref) => router.push(applicationURL(ref))}
        // A renewed token is a new revision: a banner waiting on sign-in reloads its sources.
        sessionRevision={session.revision}
        // Stable across token renewals; variable values are cached per principal.
        principal={JSON.stringify([session.identityKey, session.identityEpoch])}
        onBack={() => { if (demoHome) window.location.assign(demoHome); else router.push("/dashboard/") }}
      />
    </HostBridgeProvider>
  )
}

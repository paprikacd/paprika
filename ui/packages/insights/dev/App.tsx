import { useCallback, useEffect, useMemo, useState, useSyncExternalStore } from "react"
import { createMockInsightsEngine, type MockEngineConfig, type MockInsightsEngine } from "../src/mock"
import type { InsightsHostBridge } from "../src/core"
import type { Dashboard } from "../src/schema"
import {
  createSeededPaprikaApplications,
  sameApplicationRef,
  type ApplicationRef,
  type PaprikaApplicationSummary,
} from "../src/application-unification"
import {
  WorkspaceOperationsProvider,
  useWorkspaceOperations,
} from "../src/workspace-events-context"
import {
  buildFocusedDashboardSearch,
  computeIncidentFocusWindow,
  resolveEventTargets,
  type FocusableEventLike,
} from "../src/incident-focus"
import { EmbedSandboxView } from "./host/EmbedSandboxView"
import type { HostViewId } from "./host/HostTopBar"
import { InsightsMicroFrontend } from "./host/InsightsMicroFrontend"
import { IntegrationGuideView } from "./host/IntegrationGuideView"
import { MockWorkbenchDrawer } from "./host/MockWorkbenchDrawer"
import { PaprikaConsoleHeader } from "./host/PaprikaConsoleHeader"
import { PaprikaSidebar } from "./host/PaprikaSidebar"
import { PaprikaAppsView, type AppDetailTab } from "./host/PaprikaAppsView"
import { PaprikaAppDetailView } from "./host/PaprikaAppDetailView"
import {
  buildHostHref,
  createDefaultHostRoute,
  parseDashboardVarsFromSearch,
  parseHostLocation,
  routeToInsightsInitialView,
  type HostRouteState,
  type WorkspacePanelSlug,
} from "./host/host-routes"

function readInitialRoute(): HostRouteState {
  if (typeof window === "undefined") return createDefaultHostRoute()
  return parseHostLocation(window.location.pathname, window.location.search)
}

export default function App() {
  const [engine] = useState(() => createMockInsightsEngine())

  return (
    <WorkspaceOperationsProvider client={engine.client}>
      <PaprikaHostShell engine={engine} />
    </WorkspaceOperationsProvider>
  )
}

function PaprikaHostShell({ engine }: { engine: MockInsightsEngine }) {
  const { saveEvent, alertRules, events } = useWorkspaceOperations()

  const [route, setRoute] = useState<HostRouteState>(readInitialRoute)
  const [applications, setApplications] = useState<PaprikaApplicationSummary[]>(() =>
    createSeededPaprikaApplications(),
  )
  const [dashboards, setDashboards] = useState<Dashboard[]>([])
  const [mockDrawerOpen, setMockDrawerOpen] = useState(false)
  const [remountEpoch, setRemountEpoch] = useState(0)
  const [hostNotice, setHostNotice] = useState<string | null>(null)

  const activeView = route.view
  const selectedAppRef = route.appRef
  const selectedAppTab = route.appTab
  const workspaceInitialPanel = route.workspacePanel
  const workspaceAlertApp = route.alertApp
  const workspaceAlertId = route.alertId

  const commitRoute = useCallback(
    (next: HostRouteState, mode: "push" | "replace" = "push", remount = false) => {
      setRoute(next)
      if (typeof window !== "undefined") {
        const nextHref = buildHostHref(next)
        const currentHref = `${window.location.pathname}${window.location.search}`
        if (nextHref !== currentHref) {
          if (mode === "push") {
            window.history.pushState(null, "", nextHref)
          } else {
            window.history.replaceState(null, "", nextHref)
          }
        }
      }
      if (remount) {
        setRemountEpoch((n) => n + 1)
      }
    },
    [],
  )

  // Canonicalize legacy query-string URLs (e.g. `/?hostView=applications&app=paprika-prod%2Forders-worker`)
  // into clean path slugs (`/apps/paprika-prod/orders-worker`) on initial load.
  useEffect(() => {
    if (typeof window === "undefined") return
    const initial = parseHostLocation(window.location.pathname, window.location.search)
    const canonical = buildHostHref(initial)
    const current = `${window.location.pathname}${window.location.search}`
    if (canonical !== current) {
      window.history.replaceState(null, "", canonical)
    }
  }, [])

  // Support browser Back / Forward across clean path slugs.
  useEffect(() => {
    if (typeof window === "undefined") return
    const onPopState = () => {
      const parsed = parseHostLocation(window.location.pathname, window.location.search)
      setRoute(parsed)
      if (parsed.view === "workspace") {
        setRemountEpoch((n) => n + 1)
      }
    }
    window.addEventListener("popstate", onPopState)
    return () => window.removeEventListener("popstate", onPopState)
  }, [])

  const subscribe = useCallback((listener: () => void) => engine.subscribe(listener), [engine])
  const config = useSyncExternalStore(
    subscribe,
    () => engine.getConfig(),
    () => engine.getConfig(),
  )
  const traces = useSyncExternalStore(
    subscribe,
    () => engine.getTraceLog(),
    () => engine.getTraceLog(),
  )

  const refreshDashboards = useCallback(async () => {
    try {
      const list = await engine.client.list()
      setDashboards(list)
    } catch {
      // Keep previous list if mock client is simulating an outage.
    }
  }, [engine])

  useEffect(() => {
    let cancelled = false
    void engine.client
      .list()
      .then((list) => {
        if (!cancelled) setDashboards(list)
      })
      .catch(() => {
        // Keep previous list if mock client is simulating an outage.
      })
    return () => {
      cancelled = true
    }
  }, [engine, remountEpoch, activeView])

  const handleUpdateConfig = useCallback(
    (patch: Partial<MockEngineConfig>, triggerRequery = false) => {
      engine.updateConfig(patch)
      if (triggerRequery) {
        setRemountEpoch((n) => n + 1)
      }
    },
    [engine],
  )

  const handleTriggerRequery = useCallback(() => {
    setRemountEpoch((n) => n + 1)
  }, [])

  const handleResetWorkspace = useCallback(() => {
    engine.resetWorkspace()
    setApplications(createSeededPaprikaApplications())
    setRemountEpoch((n) => n + 1)
    setHostNotice("Mock workspace restored to clean seeded fixtures.")
  }, [engine])

  useEffect(() => {
    if (!hostNotice) return
    const timer = setTimeout(() => setHostNotice(null), 4000)
    return () => clearTimeout(timer)
  }, [hostNotice])

  const navigateFromHref = useCallback(
    (href: string) => {
      if (typeof window === "undefined") return false
      try {
        const url = new URL(href, window.location.origin)
        const parsed = parseHostLocation(url.pathname, url.search)
        if (url.searchParams.has("dashboard") || parsed.view === "workspace" || parsed.view === "applications") {
          commitRoute(parsed, "push", parsed.view === "workspace")
          return true
        }
      } catch {
        // Fall through
      }
      return false
    },
    [commitRoute],
  )

  const hostBridge = useMemo<InsightsHostBridge>(
    () => ({
      basePath: "/insights",
      observabilityPath: "/dashboard/observability/",
      onNavigate: (href) => {
        if (navigateFromHref(href)) return
        setHostNotice(`Host bridge intercepted route navigation to ${href}`)
      },
    }),
    [navigateFromHref],
  )

  const workspaceInitialView = useMemo(
    () => routeToInsightsInitialView(route),
    [route],
  )

  const workspaceHostBridge = useMemo<InsightsHostBridge>(
    () => ({
      ...hostBridge,
      routing: "memory",
      initialView: workspaceInitialView,
    }),
    [hostBridge, workspaceInitialView],
  )

  const handleSelectView = useCallback(
    (nextView: HostViewId) => {
      const next: HostRouteState = {
        ...createDefaultHostRoute(),
        view: nextView,
      }
      commitRoute(next, "push", nextView === "workspace")
    },
    [commitRoute],
  )

  const handleOpenApplication = useCallback(
    (ref: ApplicationRef, initialTab: AppDetailTab = "overview") => {
      commitRoute(
        {
          ...createDefaultHostRoute(),
          view: "applications",
          appRef: ref,
          appTab: initialTab,
        },
        "push",
      )
    },
    [commitRoute],
  )

  const handleChangeAppTab = useCallback(
    (nextTab: AppDetailTab) => {
      if (!selectedAppRef) return
      commitRoute(
        {
          ...createDefaultHostRoute(),
          view: "applications",
          appRef: selectedAppRef,
          appTab: nextTab,
        },
        "push",
      )
    },
    [commitRoute, selectedAppRef],
  )

  const handleOpenDashboardFromApp = useCallback(
    (dashboardId: string, variableSearch?: string) => {
      const vars = variableSearch ? parseDashboardVarsFromSearch(`?${variableSearch}`) : {}
      const params = variableSearch ? new URLSearchParams(variableSearch.replace(/^\?/, "")) : null
      const from = params?.get("from")?.trim() || undefined
      const to = params?.get("to")?.trim() || undefined
      const range = params?.get("range")?.trim() || undefined
      commitRoute(
        {
          ...createDefaultHostRoute(),
          view: "workspace",
          dashboardId,
          dashboardVars: vars,
          ...(from && to ? { from, to } : range ? { range } : {}),
        },
        "push",
        true,
      )
    },
    [commitRoute],
  )

  const handleOpenAlerts = useCallback(
    (app?: ApplicationRef, alertId?: string) => {
      commitRoute(
        {
          ...createDefaultHostRoute(),
          view: "workspace",
          workspacePanel: "alerts",
          alertApp: app ?? null,
          alertId: alertId ?? null,
        },
        "push",
        true,
      )
    },
    [commitRoute],
  )

  const handleOpenEvents = useCallback(() => {
    commitRoute(
      {
        ...createDefaultHostRoute(),
        view: "workspace",
        workspacePanel: "events",
      },
      "push",
      true,
    )
  }, [commitRoute])

  const handleWorkspaceRouteSync = useCallback(
    (info: {
      panel: WorkspacePanelSlug | null
      dashboardId: string
      variables: Record<string, string | string[]>
      alertId: string | null
      range?: string
      from?: string
      to?: string
      refresh?: string
    }) => {
      if (typeof window === "undefined") return
      const nextHref = buildHostHref({
        view: "workspace",
        workspacePanel: info.panel,
        dashboardId: info.panel ? null : info.dashboardId,
        dashboardVars: info.panel ? {} : info.variables,
        range: info.panel ? undefined : info.range,
        from: info.panel ? undefined : info.from,
        to: info.panel ? undefined : info.to,
        refresh: info.panel ? undefined : info.refresh,
        alertApp: info.panel === "alerts" ? workspaceAlertApp : null,
        alertId: info.panel === "alerts" ? info.alertId : null,
      })
      const currentHref = `${window.location.pathname}${window.location.search}`
      if (nextHref !== currentHref) {
        window.history.replaceState(null, "", nextHref)
      }
      setRoute((prev) => {
        if (prev.view !== "workspace") return prev
        const nextAlertId = info.panel === "alerts" ? info.alertId : null
        if (prev.workspacePanel === info.panel && prev.alertId === nextAlertId) return prev
        return {
          ...prev,
          workspacePanel: info.panel,
          alertId: nextAlertId,
        }
      })
    },
    [workspaceAlertApp],
  )

  const handleDeployRelease = useCallback(
    async (app: PaprikaApplicationSummary, kind: "sync" | "canary" | "rollback") => {
      const nextNum = app.releases.length + 1
      const nextRev =
        kind === "rollback"
          ? app.releases[1]?.revision ?? app.revision
          : `v4.19.${nextNum}`
      const nextReleaseName = `${app.name}-rel-${String(nextNum).padStart(2, "0")}`
      const nowIso = new Date().toISOString()

      const summaryText =
        kind === "sync"
          ? `Synced ${app.sourcePath} at ${nextRev} via Paprika Lens`
          : kind === "canary"
            ? `Started 25% canary rollout for ${nextRev}`
            : `Rolled back ${app.name} to last verified revision ${nextRev}`

      setApplications((current) =>
        current.map((entry) => {
          if (!sameApplicationRef(entry, app)) return entry
          return {
            ...entry,
            revision: nextRev,
            releaseRef: nextReleaseName,
            sync: "Synced",
            outOfSync: 0,
            health: kind === "canary" ? "Progressing" : "Healthy",
            phase: kind === "canary" ? "Canarying" : "Healthy",
            currentStage: kind === "canary" ? "Canary 25%" : "Production",
            releases: [
              {
                name: nextReleaseName,
                revision: nextRev,
                phase: kind === "canary" ? "Canarying" : kind === "rollback" ? "RolledBack" : "Complete",
                pipeline: "prod-progressive",
                target: entry.cluster,
                createdAt: nowIso,
                policiesPassed: 6,
                policiesTotal: 6,
                summary: summaryText,
              },
              ...entry.releases,
            ],
          }
        }),
      )

      await saveEvent({
        title:
          kind === "sync"
            ? `Deployed ${app.name} ${nextRev}`
            : kind === "canary"
              ? `Canary rollout ${app.name} ${nextRev} (25%)`
              : `Rollback ${app.name} → ${nextRev}`,
        description: summaryText,
        category: kind === "rollback" ? "release" : "deployment",
        severity: kind === "rollback" ? "warning" : "info",
        timestamp: nowIso,
        application: { namespace: app.namespace, name: app.name },
        service: app.name,
        source: "deploy",
        author: "mfe-sandbox-operator",
        tags: [app.namespace, app.name, nextRev, kind],
      })
    },
    [saveEvent],
  )

  const handleAttachDashboard = useCallback(
    async (updatedDashboard: Dashboard) => {
      await engine.client.save(updatedDashboard)
      await refreshDashboards()
    },
    [engine, refreshDashboards],
  )

  const selectedApplication = useMemo(
    () => (selectedAppRef ? applications.find((app) => sameApplicationRef(app, selectedAppRef)) ?? null : null),
    [applications, selectedAppRef],
  )

  const applicationRefs = useMemo<ApplicationRef[]>(
    () => applications.map((app) => ({ namespace: app.namespace, name: app.name })),
    [applications],
  )

  const firingAlertCount = useMemo(
    () => alertRules.filter((rule) => rule.state === "firing").length,
    [alertRules],
  )

  const handleOpenEventDashboardFromHost = useCallback(
    (event: FocusableEventLike, explicitDashboardId?: string) => {
      const resolved = resolveEventTargets(event, dashboards, alertRules, applicationRefs)
      const target =
        (explicitDashboardId
          ? resolved.dashboards.find((d) => d.dashboard.id === explicitDashboardId)
          : undefined) ?? resolved.primaryDashboard
      if (!target) return
      const focusWindow = resolved.focusWindow ?? computeIncidentFocusWindow(event.timestamp, event.endTimestamp)
      const search = buildFocusedDashboardSearch(target.variables, focusWindow)
      handleOpenDashboardFromApp(target.dashboard.id, search)
    },
    [dashboards, alertRules, applicationRefs, handleOpenDashboardFromApp],
  )

  const handleOpenAlertFromHost = useCallback(
    (alertId: string, app?: ApplicationRef) => {
      handleOpenAlerts(app, alertId)
    },
    [handleOpenAlerts],
  )

  return (
    <WorkspaceOperationsProvider
      client={engine.client}
      dashboards={dashboards}
      applications={applicationRefs}
      onOpenEventDashboard={handleOpenEventDashboardFromHost}
      onOpenApplication={(ref) => handleOpenApplication(ref, "overview")}
      onOpenAlert={handleOpenAlertFromHost}
    >
    <div className="flex h-screen w-screen flex-col overflow-hidden bg-background text-foreground lg:flex-row">
      <PaprikaSidebar
        activeView={activeView}
        activeWorkspacePanel={workspaceInitialPanel}
        applicationCount={applications.length}
        firingAlertCount={firingAlertCount}
        eventCount={events.length}
        dashboardCount={dashboards.length}
        onSelectView={handleSelectView}
        onOpenAlerts={() => handleOpenAlerts()}
        onOpenEvents={handleOpenEvents}
      />

      <div className="flex min-h-0 min-w-0 flex-1 flex-col overflow-hidden">
        <PaprikaConsoleHeader
          activeView={activeView}
          activeWorkspacePanel={workspaceInitialPanel}
          selectedAppLabel={
            selectedApplication
              ? `${selectedApplication.namespace}/${selectedApplication.name}`
              : null
          }
          mockDrawerOpen={mockDrawerOpen}
          onToggleMockDrawer={() => setMockDrawerOpen((open) => !open)}
          onSelectApplications={() => handleSelectView("applications")}
        />

        {hostNotice && (
          <div
            role="status"
            className="flex shrink-0 items-center justify-between border-b border-status-progressing-line bg-status-progressing-fill px-5 py-1.5 text-note text-status-progressing-text"
          >
            <span>{hostNotice}</span>
            <button
              type="button"
              onClick={() => setHostNotice(null)}
              className="cursor-pointer font-mono text-meta underline-offset-2 hover:underline"
            >
              Dismiss
            </button>
          </div>
        )}

        <main className="relative min-h-0 flex-1 overflow-hidden">
          {activeView === "applications" &&
            (selectedApplication ? (
              <PaprikaAppDetailView
                key={`${selectedApplication.namespace}/${selectedApplication.name}`}
                application={selectedApplication}
                dashboards={dashboards}
                client={engine.client}
                hostBridge={hostBridge}
                initialTab={selectedAppTab}
                onTabChange={handleChangeAppTab}
                onBack={() => handleSelectView("applications")}
                onOpenDashboard={handleOpenDashboardFromApp}
                onOpenAlertsForApp={(ref, alertId) => handleOpenAlerts(ref, alertId)}
                onDeployRelease={handleDeployRelease}
                onAttachDashboard={handleAttachDashboard}
              />
            ) : (
              <PaprikaAppsView
                applications={applications}
                dashboards={dashboards}
                onSelectApplication={handleOpenApplication}
                onOpenDashboard={handleOpenDashboardFromApp}
                onOpenAlerts={handleOpenAlerts}
                onOpenWorkspace={() => handleSelectView("workspace")}
              />
            ))}

          {activeView === "workspace" && (
            <InsightsMicroFrontend
              key={`workspace-${remountEpoch}`}
              client={engine.client}
              initialExample={false}
              cache={{ seriesStore: false, snapshots: false }}
              principal="mfe-sandbox-operator"
              sessionRevision={remountEpoch}
              hostBridge={workspaceHostBridge}
              applications={applicationRefs}
              applicationSummaries={applications}
              initialPanel={workspaceInitialPanel}
              initialAlertApp={workspaceAlertApp}
              initialAlertId={workspaceAlertId}
              onRouteSync={handleWorkspaceRouteSync}
              style={{ ["--insights-viewport-height" as string]: "calc(100dvh - 42px)" }}
              onOpenApplication={(ref) => handleOpenApplication(ref, "overview")}
              onBack={() => handleSelectView("applications")}
            />
          )}

          {activeView === "charts" && (
            <InsightsMicroFrontend
              key={`charts-${remountEpoch}`}
              client={engine.client}
              view="charts"
              initialExample={false}
              cache={{ seriesStore: false, snapshots: false }}
              hostBridge={hostBridge}
              style={{ ["--insights-viewport-height" as string]: "calc(100dvh - 42px)" }}
            />
          )}

          {activeView === "embed" && (
            <EmbedSandboxView
              engine={engine}
              remountEpoch={remountEpoch}
              hostBridge={hostBridge}
            />
          )}
          {activeView === "integration" && (
            <IntegrationGuideView engine={engine} remountEpoch={remountEpoch} />
          )}
        </main>
      </div>

      <MockWorkbenchDrawer
        open={mockDrawerOpen}
        onClose={() => setMockDrawerOpen(false)}
        config={config}
        traces={traces}
        providers={engine.getProviderRoster()}
        onTestProvider={(id) => engine.client.testProvider(id)}
        onUpdateConfig={handleUpdateConfig}
        onTriggerRequery={handleTriggerRequery}
        onResetWorkspace={handleResetWorkspace}
        onClearTraces={() => engine.clearTraceLog()}
      />
    </div>
    </WorkspaceOperationsProvider>
  )
}

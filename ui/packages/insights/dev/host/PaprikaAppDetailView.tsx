import {
  BellRing,
  CalendarClock,
  ChartNoAxesCombined,
  ChevronRight,
  Plus,
} from "lucide-react"
import { useMemo, useState } from "react"
import type { InsightsClient, InsightsHostBridge } from "../../src/core"
import type { Dashboard } from "../../src/schema"
import { InsightsViewer } from "../../src/embed/viewer"
import {
  attachApplicationCoverage,
  buildApplicationObservabilitySummary,
  buildDashboardVariableSearch,
  formatApplicationRef,
  resolveDashboardVariablesForApplication,
  type ApplicationRef,
  type ApplicationResourceItem,
  type PaprikaApplicationSummary,
} from "../../src/application-unification"
import { useWorkspaceOperations } from "../../src/workspace-events-context"
import type {
  WorkspaceEventCategory,
  WorkspaceEventSeverity,
} from "../../src/workspace-events"
import type { AlertRule, AlertSeverity } from "../../src/alerting"
import {
  createAlertYamlTemplate,
  parseAlertRulesFromYaml,
  serializeAlertRulesToYaml,
  serializeAlertRuleToYaml,
} from "../../src/alert-yaml"
import { computeRuleRollupStats } from "../../src/alert-grouping"
import { AlertVisualBadge } from "../../src/alert-visual"
import { TagBadge } from "../../src/tag-badge"
import type { ObservationWindow } from "../../src/time-window"
import {
  buildFocusedDashboardSearch,
  computeIncidentFocusWindow,
  formatFocusWindowShort,
  resolveEventTargets,
} from "../../src/incident-focus"
import type { AppDetailTab } from "./PaprikaAppsView"
import {
  ActionButton,
  Blueprint,
  BoardHeader,
  BreadcrumbTrail,
  MicroButton,
  MorphTabList,
  RailHeader,
  STATUS_TONES,
  Seg,
  StatusGlyph,
  StatusPill,
  Tag,
  cn,
  phaseTone,
  type StatusTone,
} from "./PaprikaPrimitives"

export interface PaprikaAppDetailViewProps {
  application: PaprikaApplicationSummary
  dashboards: Dashboard[]
  client: InsightsClient
  hostBridge: InsightsHostBridge
  initialTab?: AppDetailTab
  onTabChange?: (tab: AppDetailTab) => void
  onBack: () => void
  onOpenDashboard: (dashboardId: string, variableSearch?: string) => void
  onOpenAlertsForApp: (ref: ApplicationRef, alertId?: string) => void
  onDeployRelease: (app: PaprikaApplicationSummary, kind: "sync" | "canary" | "rollback") => Promise<void>
  onAttachDashboard: (updatedDashboard: Dashboard) => Promise<void>
}

export function PaprikaAppDetailView({
  application,
  dashboards,
  client,
  hostBridge,
  initialTab = "overview",
  onTabChange,
  onBack,
  onOpenDashboard,
  onOpenAlertsForApp,
  onDeployRelease,
  onAttachDashboard,
}: PaprikaAppDetailViewProps) {
  // The dev host's sample applications always carry a goal.
  const { sloActual = 0, sloTarget = 0 } = application
  const {
    alertRules,
    events,
    saveAlertRule,
    evaluateAlertRule,
    silenceAlertRule,
    saveEvent,
  } = useWorkspaceOperations()

  const [tab, setTab] = useState<AppDetailTab>(initialTab)
  const [prevInitialTab, setPrevInitialTab] = useState<AppDetailTab>(initialTab)
  if (initialTab !== prevInitialTab) {
    setPrevInitialTab(initialTab)
    setTab(initialTab)
  }

  const selectTab = (next: AppDetailTab) => {
    setTab(next)
    onTabChange?.(next)
  }
  const [resourceView, setResourceView] = useState<"tree" | "graph">("tree")
  const [issuesOnly, setIssuesOnly] = useState(false)
  const [selectedResource, setSelectedResource] = useState<ApplicationResourceItem | null>(null)
  const [busyAction, setBusyAction] = useState<string | null>(null)
  const [notice, setNotice] = useState("")
  const [attachDashboardId, setAttachDashboardId] = useState("")

  // Inline event composer & focus inspection state
  const [showEventComposer, setShowEventComposer] = useState(false)
  const [selectedEventId, setSelectedEventId] = useState<string | null>(null)
  const [eventTitle, setEventTitle] = useState("")
  const [eventDescription, setEventDescription] = useState("")
  const [eventCategory, setEventCategory] = useState<WorkspaceEventCategory>("deployment")
  const [eventSeverity, setEventSeverity] = useState<WorkspaceEventSeverity>("info")

  // Inline alert rule composer & YAML config state
  const [showAlertComposer, setShowAlertComposer] = useState(false)
  const [alertViewMode, setAlertViewMode] = useState<"table" | "yaml">("table")
  const [alertYamlDraft, setAlertYamlDraft] = useState("")
  const [alertYamlInitializedFor, setAlertYamlInitializedFor] = useState<string>("")
  const [alertName, setAlertName] = useState("")
  const [alertQuery, setAlertQuery] = useState(
    `sum(rate(http_requests_total{service="${application.name}",code=~"5.."}[5m]))`,
  )
  const [alertThreshold, setAlertThreshold] = useState("1.5")
  const [alertSeverity, setAlertSeverity] = useState<AlertSeverity>("warning")

  const appRef = useMemo<ApplicationRef>(
    () => ({ namespace: application.namespace, name: application.name }),
    [application.namespace, application.name],
  )

  const summary = useMemo(
    () => buildApplicationObservabilitySummary(appRef, dashboards, alertRules, events),
    [alertRules, appRef, dashboards, events],
  )

  const firingCount = summary.firingAlerts.length
  const pendingCount = summary.pendingAlerts.length

  const unattachedDashboards = useMemo(
    () =>
      dashboards.filter(
        (candidate) => !summary.dashboards.some((bound) => bound.dashboard.id === candidate.id),
      ),
    [dashboards, summary.dashboards],
  )

  const healthTone = phaseTone(application.health)
  const syncTone = phaseTone(application.sync)
  const syncLabel =
    application.sync === "OutOfSync"
      ? `${application.outOfSync} drifted`
      : "In sync"

  const primaryBound = summary.dashboards[0]
  const primaryDashboard = primaryBound?.dashboard
  const primaryDashboardVars = primaryBound?.variables ?? {}

  const openScopedDashboard = (dashboard: Dashboard, focusWindow?: ObservationWindow) => {
    const vars = resolveDashboardVariablesForApplication(dashboard, appRef)
    onOpenDashboard(
      dashboard.id,
      focusWindow ? buildFocusedDashboardSearch(vars, focusWindow) : buildDashboardVariableSearch(vars),
    )
  }

  const selectedEvent = useMemo(
    () => (selectedEventId ? summary.events.find((e) => e.id === selectedEventId) : undefined),
    [selectedEventId, summary.events],
  )

  const selectedEventContext = useMemo(
    () => (selectedEvent ? resolveEventTargets(selectedEvent, dashboards, alertRules, [appRef]) : undefined),
    [alertRules, appRef, dashboards, selectedEvent],
  )

  const runDeploy = async (kind: "sync" | "canary" | "rollback", label: string) => {
    setBusyAction(kind)
    setNotice("")
    try {
      await onDeployRelease(application, kind)
      setNotice(`${label} accepted and recorded as a timeline event for ${formatApplicationRef(appRef)}.`)
    } finally {
      setBusyAction(null)
    }
  }

  const handleSaveEvent = async () => {
    const trimmed = eventTitle.trim()
    if (!trimmed) return
    setBusyAction("event")
    try {
      await saveEvent({
        title: trimmed,
        description: eventDescription.trim() || undefined,
        category: eventCategory,
        severity: eventSeverity,
        timestamp: new Date().toISOString(),
        application: appRef,
        service: application.name,
        source: "manual",
        author: "ops@paprika.local",
        tags: [application.namespace, application.name, application.revision],
      })
      setEventTitle("")
      setEventDescription("")
      setShowEventComposer(false)
      setNotice(`Recorded event "${trimmed}" — now visible on bound dashboard charts.`)
    } finally {
      setBusyAction(null)
    }
  }

  const handleSaveAlert = async () => {
    const trimmed = alertName.trim()
    const threshold = Number(alertThreshold)
    if (!trimmed || !Number.isFinite(threshold)) return
    setBusyAction("alert")
    try {
      await saveAlertRule({
        id: `alert-${application.name}-${Date.now()}`,
        state: "normal",
        name: trimmed,
        description: `Scoped to ${formatApplicationRef(appRef)}`,
        providerId: "mock-prometheus",
        query: alertQuery.trim() || `up{service="${application.name}"}`,
        kind: "metrics",
        operator: ">",
        threshold,
        forMinutes: 5,
        severity: alertSeverity,
        channels: ["slack", "pagerduty"],
        emitChartEvents: true,
        enabled: true,
        application: appRef,
        dashboardId: primaryDashboard?.id,
        service: application.name,
        labels: {
          service: application.name,
          namespace: application.namespace,
          team: application.owner,
        },
      })
      setAlertName("")
      setShowAlertComposer(false)
      setNotice(`Created alert rule "${trimmed}" bound to ${formatApplicationRef(appRef)}.`)
    } finally {
      setBusyAction(null)
    }
  }

  const parsedAlertYaml = useMemo(() => {
    if (!alertYamlDraft.trim()) {
      return { ok: true as const, rules: [] as AlertRule[], errors: [] as string[] }
    }
    const res = parseAlertRulesFromYaml(alertYamlDraft, {
      existingRules: alertRules,
      defaultProviderId: "example-prometheus",
    })
    return res.ok
      ? { ok: true as const, rules: res.rules, errors: [] as string[] }
      : { ok: false as const, rules: [] as AlertRule[], errors: res.errors }
  }, [alertRules, alertYamlDraft])

  const openAlertsYaml = (targetRule?: AlertRule | "template") => {
    selectTab("alerts")
    setAlertViewMode("yaml")
    setShowAlertComposer(false)
    setAlertYamlInitializedFor(formatApplicationRef(appRef))
    if (targetRule === "template") {
      setAlertYamlDraft(
        createAlertYamlTemplate({
          providerId: "example-prometheus",
          application: appRef,
          dashboardId: primaryDashboard?.id ?? "service-overview",
        }),
      )
      return
    }
    if (targetRule) {
      setAlertYamlDraft(serializeAlertRuleToYaml(targetRule))
      return
    }
    setAlertYamlDraft(
      summary.alerts.length > 0
        ? serializeAlertRulesToYaml(summary.alerts)
        : createAlertYamlTemplate({
            providerId: "example-prometheus",
            application: appRef,
            dashboardId: primaryDashboard?.id ?? "service-overview",
          }),
    )
  }

  const handleApplyAlertYaml = async () => {
    if (parsedAlertYaml.errors.length > 0 || parsedAlertYaml.rules.length === 0) return
    setBusyAction("yaml")
    setNotice("")
    try {
      const savedList: AlertRule[] = []
      for (const parsed of parsedAlertYaml.rules) {
        const boundRule: AlertRule = {
          ...parsed,
          application: parsed.application ?? appRef,
          dashboardId: parsed.dashboardId ?? primaryDashboard?.id,
        }
        const saved = await saveAlertRule(boundRule)
        savedList.push(saved)
      }
      for (const saved of savedList) {
        await evaluateAlertRule(saved)
      }
      setNotice(
        `Applied ${savedList.length} alert ${savedList.length === 1 ? "rule" : "rules"} from YAML for ${formatApplicationRef(appRef)}.`,
      )
    } finally {
      setBusyAction(null)
    }
  }

  const openLinkedDashboardById = (dashboardId: string, focusWindow?: ObservationWindow) => {
    const found = dashboards.find((d) => d.id === dashboardId)
    if (found) {
      openScopedDashboard(found, focusWindow)
      return
    }
    onOpenDashboard(dashboardId, focusWindow ? buildFocusedDashboardSearch({}, focusWindow) : undefined)
  }

  const handleAttachSelectedDashboard = async () => {
    const targetId = attachDashboardId || unattachedDashboards[0]?.id
    const target = unattachedDashboards.find((d) => d.id === targetId)
    if (!target) return
    setBusyAction("attach")
    try {
      const updated = attachApplicationCoverage(target, appRef)
      await onAttachDashboard(updated)
      setAttachDashboardId("")
      setNotice(`Attached dashboard "${target.title}" to ${formatApplicationRef(appRef)}.`)
    } finally {
      setBusyAction(null)
    }
  }

  const visibleResources = useMemo(
    () =>
      issuesOnly
        ? application.resources.filter(
            (r) => r.health !== "Healthy" || r.syncStatus !== "Synced",
          )
        : application.resources,
    [application.resources, issuesOnly],
  )
  const resourceIssueCount = useMemo(
    () =>
      application.resources.filter(
        (r) => r.health !== "Healthy" || r.syncStatus !== "Synced",
      ).length,
    [application.resources],
  )

  const promotionStages = useMemo(
    () => [
      {
        ring: 0,
        name: "dev",
        phase: "Healthy",
        release: application.releaseRef,
        revision: application.revision,
      },
      {
        ring: 1,
        name: "staging",
        phase: "Healthy",
        release: application.releaseRef,
        revision: application.revision,
      },
      {
        ring: 2,
        name: application.currentStage.toLowerCase(),
        phase: application.phase,
        release: application.releaseRef,
        revision: application.revision,
      },
      {
        ring: 3,
        name: "prod-global",
        phase: application.health === "Healthy" ? "Healthy" : "Pending",
        release: application.releases[1]?.name ?? application.releaseRef,
        revision: application.releases[1]?.revision ?? application.revision,
      },
    ],
    [application],
  )

  const tabs: Array<{ id: AppDetailTab; label: string; badge?: number; badgeTone?: StatusTone }> = [
    { id: "overview", label: "Overview" },
    {
      id: "resources",
      label: "Resources",
      badge: resourceIssueCount > 0 ? resourceIssueCount : undefined,
      badgeTone: "degraded",
    },
    { id: "health", label: "Health", badge: summary.dashboards.length },
    { id: "releases", label: "Releases", badge: application.releases.length },
    {
      id: "alerts",
      label: "Alerts",
      badge: firingCount > 0 ? firingCount : summary.alerts.length,
      badgeTone: firingCount > 0 ? "failed" : undefined,
    },
    { id: "events", label: "Events", badge: summary.events.length },
    { id: "policy", label: "Policy" },
  ]

  const previewWidgets = useMemo(() => {
    const all = primaryDashboard?.widgets ?? []
    const firstTwo = all.slice(0, 2)
    const summaryId = primaryBound?.summaryWidgetId
    const summaryWidget = summaryId ? all.find((w) => w.id === summaryId) : undefined
    if (summaryWidget && !firstTwo.some((w) => w.id === summaryWidget.id)) {
      return [...firstTwo, summaryWidget]
    }
    return firstTwo
  }, [primaryDashboard, primaryBound])

  return (
    <div className="h-full overflow-y-auto bg-background text-foreground">
      {/* Authentic Paprika Application Header Slab */}
      <div className="border-b border-rule bg-card px-5 pt-4">
        <div className="flex flex-wrap items-start justify-between gap-5">
          <div className="min-w-0">
            <BreadcrumbTrail
              items={[
                { label: "Applications", onClick: onBack },
                { label: application.project, onClick: onBack },
                { label: application.name },
              ]}
            />

            <div className="mt-1.5 flex flex-wrap items-center gap-3">
              <h1 className="font-cond text-title leading-none font-semibold tracking-[0.01em] text-foreground">
                {application.name}
              </h1>
              <StatusPill
                tone={healthTone}
                label={STATUS_TONES[healthTone].label}
                className="gap-1.5 text-note"
              />
              <StatusPill
                tone={syncTone}
                label={syncLabel}
                className="gap-1.5 text-note"
              />
              {firingCount > 0 ? (
                <button
                  type="button"
                  onClick={() => selectTab("alerts")}
                  className="inline-flex cursor-pointer items-center gap-1.5 rounded-[2px] border border-status-failed-line bg-status-failed-fill px-2 py-0.5 font-mono text-meta font-semibold text-status-failed-text hover:underline"
                >
                  <StatusGlyph tone="failed" />
                  <span>
                    {firingCount} firing alert{firingCount === 1 ? "" : "s"}
                  </span>
                </button>
              ) : null}
            </div>

            <ul className="mt-2 flex list-none flex-wrap gap-1.5">
              <Tag>owner: {application.owner}</Tag>
              <Tag>on-call: {application.onCall}</Tag>
              <Tag>tier: {application.tier}</Tag>
              <Tag>
                {application.sourceType} · {application.sourcePath}
              </Tag>
              <Tag>{application.currentStage}</Tag>
              <Tag>{application.cluster}</Tag>
            </ul>
          </div>

          <div className="flex flex-none flex-wrap items-center gap-1.5">
            <ActionButton
              busy={busyAction === "rollback"}
              onClick={() => void runDeploy("rollback", "Rollback")}
            >
              Review rollback
            </ActionButton>
            {primaryDashboard ? (
              <ActionButton onClick={() => openScopedDashboard(primaryDashboard)}>
                Metrics ↗
              </ActionButton>
            ) : null}
            <ActionButton
              busy={busyAction === "canary"}
              onClick={() => void runDeploy("canary", "Canary rollout")}
            >
              Canary 25%
            </ActionButton>
            <ActionButton
              primary
              busy={busyAction === "sync"}
              onClick={() => void runDeploy("sync", "Sync")}
            >
              Sync now
            </ActionButton>
          </div>
        </div>

        <MorphTabList
          tabs={tabs}
          value={tab}
          onValueChange={selectTab}
          label="Application sections"
          className="mt-3.5"
        />
      </div>

      {notice ? (
        <div
          role="status"
          className="flex items-center justify-between border-b border-rule bg-inset px-5 py-2 text-note text-foreground"
        >
          <span>{notice}</span>
          <button
            type="button"
            onClick={() => setNotice("")}
            className="cursor-pointer font-mono text-meta text-muted-foreground hover:text-foreground"
          >
            Dismiss
          </button>
        </div>
      ) : null}

      {/* Main Tab Panel */}
      <div className="flex flex-col gap-4 px-5 pt-4.5 pb-8">
        {tab === "overview" ? (
          <>
            {/* Authentic 6-cell Paprika DeliveryTimeline */}
            <Blueprint>
              <BoardHeader
                title={`Delivery timeline · ${application.releaseRef}`}
                meta={`${application.revision} · ${application.releases[0]?.summary ?? "Latest rollout"}`}
              />
              <ol className="grid list-none grid-cols-2 gap-px bg-rule md:grid-cols-3 xl:grid-cols-6">
                {application.lifecycle.map((phase) => {
                  const tone = phaseTone(phase.state)
                  const spec = STATUS_TONES[tone]
                  return (
                    <li
                      key={phase.id}
                      className={cn(
                        "px-3.5 pt-2.5 pb-3",
                        tone === "healthy" ? "bg-card" : spec.fill,
                      )}
                    >
                      <div className="flex items-center justify-between">
                        <StatusGlyph
                          tone={tone}
                          label={`${phase.label}: ${phase.state}`}
                        />
                        <span className="font-mono text-kicker tabular-nums text-neutral-600">
                          {phase.duration}
                        </span>
                      </div>
                      <p className="mt-1.5 font-cond text-label font-semibold tracking-[0.07em] uppercase">
                        {phase.label}
                      </p>
                      <p className="mt-0.5 text-note leading-[1.4] text-muted-foreground">
                        {phase.detail}
                      </p>
                    </li>
                  )
                })}
              </ol>
            </Blueprint>

            {/* Authentic 72% / 28% Paprika Split */}
            <div className="grid grid-cols-1 items-start gap-4 xl:grid-cols-[minmax(0,2.6fr)_minmax(280px,1fr)]">
              <div className="flex min-w-0 flex-col gap-4">
                {/* Resource Board */}
                <Blueprint>
                  <BoardHeader
                    title="Resource graph"
                    meta={`${application.resources.length} resources · ${resourceIssueCount} ${resourceIssueCount === 1 ? "issue" : "issues"} · ${application.outOfSync} drifted`}
                    actions={
                      <span className="flex items-center gap-2">
                        <MicroButton
                          pressed={issuesOnly}
                          onClick={() => setIssuesOnly((current) => !current)}
                        >
                          Issues only
                        </MicroButton>
                        <Seg<"graph" | "tree">
                          label="Resource view"
                          value={resourceView}
                          onValueChange={setResourceView}
                          options={[
                            { value: "graph", label: "Graph" },
                            { value: "tree", label: "Tree" },
                          ]}
                        />
                      </span>
                    }
                  />
                  {resourceView === "tree" ? (
                    <ResourceTableList
                      resources={visibleResources}
                      selected={selectedResource}
                      onSelect={setSelectedResource}
                    />
                  ) : (
                    <ResourceGraphGrid
                      appName={application.name}
                      resources={visibleResources}
                      selected={selectedResource}
                      onSelect={setSelectedResource}
                    />
                  )}
                  {selectedResource ? (
                    <div className="flex flex-wrap items-center justify-between gap-2 border-t border-rule bg-inset px-3.5 py-2">
                      <span className="font-mono text-meta text-foreground">
                        {selectedResource.kind}/{selectedResource.name} ({selectedResource.namespace}) —{" "}
                        {selectedResource.message || "Operating normally."}
                      </span>
                      <span className="flex items-center gap-1.5">
                        {primaryDashboard ? (
                          <MicroButton onClick={() => openScopedDashboard(primaryDashboard)}>
                            Inspect in {primaryDashboard.title} ↗
                          </MicroButton>
                        ) : null}
                        <MicroButton onClick={() => setSelectedResource(null)}>Close</MicroButton>
                      </span>
                    </div>
                  ) : null}
                </Blueprint>

                {/* Live Insights Signals Embedded Directly Inside Application Overview */}
                {primaryDashboard && primaryBound && previewWidgets.length > 0 ? (
                  <Blueprint>
                    <BoardHeader
                      title={`Insights · ${primaryDashboard.title}`}
                      meta={
                        Object.entries(primaryDashboardVars)
                          .map(([k, v]) => `${k}=${v}`)
                          .join(" · ") || `${summary.dashboards.length} bound dashboards`
                      }
                      actions={
                        <span className="flex items-center gap-1.5">
                          <MicroButton onClick={() => selectTab("health")}>
                            All dashboards ({summary.dashboards.length})
                          </MicroButton>
                          <MicroButton onClick={() => openScopedDashboard(primaryDashboard)}>
                            Open dashboard ↗
                          </MicroButton>
                        </span>
                      }
                    />
                    <div className="grid grid-cols-1 gap-px bg-rule lg:grid-cols-2">
                      {previewWidgets.map((widget, idx) => {
                        const isFullWidthSummary =
                          previewWidgets.length === 3 && idx === 2
                        return (
                          <div
                            key={widget.id}
                            className={cn(
                              "min-w-0 bg-card p-3",
                              isFullWidthSummary ? "min-h-[260px] lg:col-span-2" : "min-h-[200px]",
                            )}
                          >
                            <InsightsViewer
                              view="widget"
                              client={client}
                              dashboardId={primaryDashboard.id}
                              widgetId={widget.id}
                              initialView={primaryBound.variableSearch}
                              hostBridge={hostBridge}
                              enableDrilldowns
                            />
                          </div>
                        )
                      })}
                    </div>
                  </Blueprint>
                ) : null}
              </div>

              {/* Authentic Right Rail */}
              <div className="flex min-w-0 flex-col gap-3.5">
                {/* Drilldowns Rail — Unified Dashboards + Alerts */}
                <Blueprint>
                  <RailHeader title="Drilldowns" />
                  <ul className="list-none">
                    {summary.dashboards.map((bound) => (
                      <li key={bound.dashboard.id}>
                        <button
                          type="button"
                          onClick={() => openScopedDashboard(bound.dashboard)}
                          className="flex h-10 w-full cursor-pointer items-center gap-2 border-b border-rule-soft px-3 text-left text-chip text-foreground hover:bg-inset"
                        >
                          <ChartNoAxesCombined
                            className="size-3.5 shrink-0 text-steel-700"
                            strokeWidth={1.6}
                            aria-hidden="true"
                          />
                          <span className="flex-1 truncate">{bound.dashboard.title}</span>
                          <span aria-hidden className="font-mono text-meta text-neutral-600">
                            ↗
                          </span>
                        </button>
                      </li>
                    ))}
                    <li>
                      <button
                        type="button"
                        onClick={() => onOpenAlertsForApp(appRef)}
                        className="flex h-10 w-full cursor-pointer items-center gap-2 border-b border-rule-soft px-3 text-left text-chip text-foreground last:border-b-0 hover:bg-inset"
                      >
                        <BellRing
                          className="size-3.5 shrink-0 text-steel-700"
                          strokeWidth={1.6}
                          aria-hidden="true"
                        />
                        <span className="flex-1 truncate">
                          Alert rules ({summary.alerts.length})
                        </span>
                        <span aria-hidden className="font-mono text-meta text-neutral-600">
                          ↗
                        </span>
                      </button>
                    </li>
                  </ul>
                </Blueprint>

                {/* Unified Alerts Rail */}
                <Blueprint>
                  <RailHeader
                    title="Alerts"
                    badge={
                      firingCount > 0 ? (
                        <StatusPill tone="failed" label={`${firingCount} firing`} />
                      ) : (
                        <span className="font-mono text-meta text-muted-foreground">
                          {summary.alerts.length} rules
                        </span>
                      )
                    }
                  />
                  {summary.alerts.length === 0 ? (
                    <p className="px-3 py-3.5 text-note text-muted-foreground">
                      No alert rules scoped to this application.
                    </p>
                  ) : (
                    <ul className="divide-y divide-rule-soft">
                      {summary.alerts.map((rule) => {
                        const tone = phaseTone(rule.state)
                        const rollup = computeRuleRollupStats(rule)
                        const alertFocusWindow = computeIncidentFocusWindow(
                          rule.firingSince ?? rule.lastEvaluatedAt,
                        )
                        const targetDashId = rule.dashboardId ?? primaryDashboard?.id
                        const targetDash = targetDashId
                          ? dashboards.find((d) => d.id === targetDashId)
                          : undefined
                        return (
                          <li key={rule.id} className="px-3 py-2.5">
                            <div className="flex items-start justify-between gap-2">
                              <div className="flex min-w-0 items-start gap-2">
                                <AlertVisualBadge
                                  visual={rule.visual}
                                  severity={rule.severity}
                                  state={rule.state}
                                  size="sm"
                                />
                                <div className="min-w-0">
                                  <button
                                    type="button"
                                    onClick={() => onOpenAlertsForApp(appRef, rule.id)}
                                    className="block max-w-full cursor-pointer truncate text-left text-chip font-semibold text-foreground hover:text-primary hover:underline"
                                  >
                                    {rule.name}
                                  </button>
                                  <p className="mt-0.5 truncate font-mono text-kicker text-muted-foreground">
                                    {rule.operator} {rule.threshold}
                                    {rule.unit ? ` ${rule.unit}` : ""}
                                    {rule.lastValue !== undefined ? ` · now ${rule.lastValue}${rule.unit ? ` ${rule.unit}` : ""}` : ""}
                                    {rollup.totalOccurrences > 1 ? ` · ${rollup.totalOccurrences}× rolled up` : ""}
                                  </p>
                                  {rule.tags && rule.tags.length > 0 ? (
                                    <div className="mt-1 flex flex-wrap gap-1">
                                      {rule.tags.slice(0, 4).map((t) => (
                                        <TagBadge key={t} tag={t} size="xs" />
                                      ))}
                                    </div>
                                  ) : null}
                                </div>
                              </div>
                              <StatusPill tone={tone} label={rule.state} />
                            </div>
                            <div className="mt-2 flex flex-wrap items-center gap-1.5">
                              <MicroButton onClick={() => onOpenAlertsForApp(appRef, rule.id)}>
                                Focus alert ↗
                              </MicroButton>
                              {targetDashId ? (
                                <MicroButton
                                  onClick={() => openLinkedDashboardById(targetDashId, alertFocusWindow)}
                                >
                                  Focus {targetDash?.title ?? targetDashId} ↗
                                </MicroButton>
                              ) : null}
                              <MicroButton onClick={() => openAlertsYaml(rule)}>
                                YAML
                              </MicroButton>
                              <MicroButton onClick={() => void evaluateAlertRule(rule)}>
                                Evaluate
                              </MicroButton>
                              {rule.state === "firing" ? (
                                <MicroButton
                                  onClick={() => void silenceAlertRule(rule.id, 60)}
                                >
                                  Silence 1h
                                </MicroButton>
                              ) : null}
                            </div>
                          </li>
                        )
                      })}
                    </ul>
                  )}
                </Blueprint>

                {/* Unified Recent Events Rail */}
                <Blueprint>
                  <RailHeader
                    title="Recent events"
                    badge={
                      <MicroButton
                        onClick={() => {
                          selectTab("events")
                          setShowEventComposer(true)
                        }}
                      >
                        + Log event
                      </MicroButton>
                    }
                  />
                  {summary.events.length === 0 ? (
                    <p className="px-3 py-3.5 text-note text-muted-foreground">
                      No events recorded for this application yet.
                    </p>
                  ) : (
                    <ul className="divide-y divide-rule-soft">
                      {summary.events.slice(0, 4).map((ev) => {
                        const ctx = resolveEventTargets(ev, dashboards, alertRules, [appRef])
                        const primaryTarget = ctx.primaryDashboard
                        const primaryAlert = ctx.relatedAlerts[0]
                        return (
                          <li key={ev.id} className="px-3 py-2">
                            <div className="flex items-start gap-2">
                              <StatusGlyph
                                tone={phaseTone(ev.severity === "critical" ? "failed" : ev.severity === "warning" ? "degraded" : "healthy")}
                                className="mt-0.5"
                              />
                              <div className="min-w-0 flex-1">
                                <button
                                  type="button"
                                  onClick={() => {
                                    setSelectedEventId(ev.id)
                                    selectTab("events")
                                  }}
                                  className="block max-w-full cursor-pointer truncate text-left text-note font-medium text-foreground hover:text-primary hover:underline"
                                >
                                  {ev.title}
                                </button>
                                <p className="font-mono text-kicker text-muted-foreground">
                                  {ev.category} · {formatShortTime(ev.timestamp)}
                                </p>
                                {ev.tags && ev.tags.length > 0 ? (
                                  <div className="mt-1 flex flex-wrap gap-1">
                                    {ev.tags.slice(0, 3).map((t) => (
                                      <TagBadge key={t} tag={t} size="xs" />
                                    ))}
                                  </div>
                                ) : null}
                                <div className="mt-1.5 flex flex-wrap items-center gap-1">
                                  {primaryTarget ? (
                                    <MicroButton
                                      onClick={() =>
                                        openLinkedDashboardById(
                                          primaryTarget.dashboard.id,
                                          ctx.focusWindow,
                                        )
                                      }
                                    >
                                      Focus {primaryTarget.dashboard.title} ↗
                                    </MicroButton>
                                  ) : null}
                                  <MicroButton
                                    onClick={() => {
                                      setSelectedEventId(ev.id)
                                      selectTab("events")
                                    }}
                                  >
                                    Inspect
                                  </MicroButton>
                                  {primaryAlert ? (
                                    <MicroButton
                                      onClick={() => onOpenAlertsForApp(appRef, primaryAlert.id)}
                                    >
                                      Alert ↗
                                    </MicroButton>
                                  ) : null}
                                </div>
                              </div>
                            </div>
                          </li>
                        )
                      })}
                    </ul>
                  )}
                  <div className="border-t border-rule-soft px-3 py-1.5">
                    <button
                      type="button"
                      onClick={() => selectTab("events")}
                      className="cursor-pointer font-mono text-meta text-steel-700 hover:underline"
                    >
                      All {summary.events.length} events →
                    </button>
                  </div>
                </Blueprint>

                {/* Compact SLO Board */}
                <Blueprint>
                  <RailHeader
                    title="Service level objective"
                    badge={
                      <StatusPill
                        tone={sloActual >= sloTarget ? "healthy" : "degraded"}
                        label={
                          sloActual >= sloTarget
                            ? "Within budget"
                            : "Burning budget"
                        }
                      />
                    }
                  />
                  <dl className="grid grid-cols-[auto_minmax(0,1fr)] gap-x-2.5 px-3 pt-1 pb-2.5">
                    <dt className="border-b border-rule-faint py-1 text-note text-muted-foreground">
                      30d availability
                    </dt>
                    <dd className="border-b border-rule-faint py-1 text-right font-mono text-note font-semibold tabular-nums text-foreground">
                      {sloActual.toFixed(2)}%
                    </dd>
                    <dt className="py-1 text-note text-muted-foreground">Target</dt>
                    <dd className="py-1 text-right font-mono text-note tabular-nums text-muted-foreground">
                      {sloTarget.toFixed(2)}%
                    </dd>
                  </dl>
                </Blueprint>

                {/* Authentic Paprika SourceBoard */}
                <Blueprint>
                  <RailHeader title="Source" />
                  <dl className="grid grid-cols-[auto_minmax(0,1fr)] gap-x-2.5 px-3 pt-1 pb-2.5">
                    {[
                      ["Repository", application.sourceRepo],
                      ["Path", application.sourcePath],
                      ["Engine", application.sourceType],
                      ["Revision", application.revision],
                      ["Release", application.releaseRef],
                      ["Strategy", application.strategy],
                      ["Cluster", application.cluster],
                    ].map(([key, value]) => (
                      <div key={key} className="contents">
                        <dt className="border-b border-rule-faint py-1 text-note text-muted-foreground">
                          {key}
                        </dt>
                        <dd className="min-w-0 truncate border-b border-rule-faint py-1 text-right font-mono text-note text-foreground">
                          {value}
                        </dd>
                      </div>
                    ))}
                  </dl>
                </Blueprint>
              </div>
            </div>

            {/* Authentic Paprika PromotionStages */}
            <Blueprint>
              <BoardHeader
                title="Promotion stages"
                meta={`${promotionStages.length} rings`}
              />
              <ol className="grid list-none grid-cols-1 gap-px bg-rule sm:grid-cols-2 xl:grid-cols-4">
                {promotionStages.map((stage) => {
                  const tone = phaseTone(stage.phase)
                  const spec = STATUS_TONES[tone]
                  return (
                    <li
                      key={`${stage.ring}-${stage.name}`}
                      className={cn(
                        "px-3.5 pt-2.5 pb-3",
                        tone === "healthy" ? "bg-card" : spec.fill,
                      )}
                    >
                      <div className="flex items-center justify-between">
                        <span className="font-mono text-kicker tracking-[0.14em] text-neutral-600">
                          RING {stage.ring}
                        </span>
                        <StatusGlyph tone={tone} label={`${stage.name}: ${stage.phase}`} />
                      </div>
                      <p className="mt-1.5 font-cond text-board font-semibold tracking-[0.04em] uppercase">
                        {stage.name}
                      </p>
                      <p className="mt-0.5 font-mono text-meta text-neutral-600">
                        {stage.release}
                      </p>
                      <p className="mt-2 text-note text-muted-foreground">
                        {stage.phase} · {stage.revision}
                      </p>
                    </li>
                  )
                })}
              </ol>
            </Blueprint>
          </>
        ) : null}

        {tab === "resources" ? (
          <Blueprint>
            <BoardHeader
              title="Kubernetes resources"
              meta={`${application.resources.length} resources · ${resourceIssueCount} issues`}
              actions={
                <span className="flex items-center gap-2">
                  <MicroButton
                    pressed={issuesOnly}
                    onClick={() => setIssuesOnly((v) => !v)}
                  >
                    Issues only
                  </MicroButton>
                  <Seg<"graph" | "tree">
                    label="Resource view"
                    value={resourceView}
                    onValueChange={setResourceView}
                    options={[
                      { value: "graph", label: "Graph" },
                      { value: "tree", label: "Tree" },
                    ]}
                  />
                </span>
              }
            />
            {resourceView === "tree" ? (
              <ResourceTableList
                resources={visibleResources}
                selected={selectedResource}
                onSelect={setSelectedResource}
              />
            ) : (
              <ResourceGraphGrid
                appName={application.name}
                resources={visibleResources}
                selected={selectedResource}
                onSelect={setSelectedResource}
              />
            )}
          </Blueprint>
        ) : null}

        {tab === "health" ? (
          <div className="flex flex-col gap-4">
            {/* Bound Insights Dashboards (matches ApplicationDashboards in ui/src/app/dashboard/application/page.tsx) */}
            <Blueprint>
              <BoardHeader
                title="Insights dashboards"
                meta={`${summary.dashboards.length} bound to ${formatApplicationRef(appRef)}`}
                actions={
                  unattachedDashboards.length > 0 ? (
                    <span className="flex items-center gap-1.5">
                      <select
                        aria-label="Select dashboard to attach"
                        value={attachDashboardId || unattachedDashboards[0]?.id || ""}
                        onChange={(event) => setAttachDashboardId(event.target.value)}
                        className="h-[24px] border border-rule bg-card px-2 font-mono text-meta text-foreground"
                      >
                        {unattachedDashboards.map((d) => (
                          <option key={d.id} value={d.id}>
                            {d.title}
                          </option>
                        ))}
                      </select>
                      <MicroButton
                        disabled={busyAction === "attach"}
                        onClick={() => void handleAttachSelectedDashboard()}
                      >
                        <Plus className="size-3" /> Attach
                      </MicroButton>
                    </span>
                  ) : undefined
                }
              />
              {summary.dashboards.length === 0 ? (
                <p className="px-3.5 py-6 text-note text-muted-foreground">
                  No Insights dashboards cover this application yet. Attach one above.
                </p>
              ) : (
                <div className="divide-y divide-rule">
                  {summary.dashboards.map((bound) => {
                    const dash = bound.dashboard
                    const vars = bound.variables
                    const firstWidgets = dash.widgets.slice(0, 2)
                    return (
                      <div key={dash.id} className="p-3.5">
                        <div className="mb-2.5 flex flex-wrap items-center justify-between gap-2">
                          <div>
                            <h3 className="font-cond text-board font-semibold text-foreground">
                              {dash.title}
                            </h3>
                            <p className="font-mono text-meta text-muted-foreground">
                              {dash.widgets.length} panels
                              {Object.keys(vars).length > 0
                                ? ` · ${Object.entries(vars)
                                    .map(([k, v]) => `${k}=${v}`)
                                    .join(", ")}`
                                : ""}
                            </p>
                          </div>
                          <MicroButton onClick={() => openScopedDashboard(dash)}>
                            Open full dashboard ↗
                          </MicroButton>
                        </div>
                        {firstWidgets.length > 0 ? (
                          <div className="grid grid-cols-1 gap-3 lg:grid-cols-2">
                            {firstWidgets.map((widget) => (
                              <div key={widget.id} className="min-h-[240px] border border-rule bg-card p-2">
                                <InsightsViewer
                                  view="widget"
                                  client={client}
                                  dashboardId={dash.id}
                                  widgetId={widget.id}
                                  initialView={bound.variableSearch}
                                  hostBridge={hostBridge}
                                  enableDrilldowns
                                />
                              </div>
                            ))}
                          </div>
                        ) : null}
                      </div>
                    )
                  })}
                </div>
              )}
            </Blueprint>

            {/* Authentic ApplicationHealth checks */}
            <Blueprint>
              <BoardHeader
                title="Application checks"
                meta={`${application.healthChecks.length} checks`}
              />
              <ul className="divide-y divide-rule-soft">
                {application.healthChecks.map((check) => {
                  const tone = phaseTone(check.status)
                  return (
                    <li key={check.name}>
                      <details
                        className="group"
                        open={check.status !== "Healthy"}
                      >
                        <summary className="flex cursor-pointer list-none items-center justify-between gap-3 px-3.5 py-2.5 hover:bg-inset">
                          <div className="flex min-w-0 items-center gap-2.5">
                            <ChevronRight className="size-3.5 shrink-0 text-muted-foreground transition-transform group-open:rotate-90" />
                            <div className="min-w-0">
                              <p className="font-mono text-note font-medium text-foreground">
                                {check.name}
                              </p>
                              <p className="font-mono text-meta text-muted-foreground">
                                {check.kind} · {check.latencyMs}ms
                                {check.httpStatus ? ` · HTTP ${check.httpStatus}` : ""} · every{" "}
                                {check.interval}
                              </p>
                            </div>
                          </div>
                          <StatusPill tone={tone} label={check.status} />
                        </summary>
                        <div className="space-y-1.5 border-t border-rule-soft bg-inset/50 px-9 py-3">
                          <p className="font-mono text-meta text-foreground">{check.target}</p>
                          <p className="text-note text-muted-foreground">{check.message}</p>
                        </div>
                      </details>
                    </li>
                  )
                })}
              </ul>
            </Blueprint>
          </div>
        ) : null}

        {tab === "releases" ? (
          <Blueprint>
            <BoardHeader
              title="Release history"
              meta={`${application.releases.length} app-scoped releases`}
            />
            <div className="overflow-x-auto">
              <table className="w-full border-collapse text-chip">
                <thead>
                  <tr className="border-b border-rule-strong bg-muted text-left">
                    <Th>Release</Th>
                    <Th>Phase</Th>
                    <Th>Pipeline</Th>
                    <Th>Target</Th>
                    <Th>Created</Th>
                    <Th>Policies</Th>
                    <Th>Actions</Th>
                  </tr>
                </thead>
                <tbody>
                  {application.releases.map((rel) => {
                    const failing = rel.policiesPassed < rel.policiesTotal
                    return (
                      <tr
                        key={rel.name}
                        className={cn(
                          "border-b border-rule-soft even:bg-zebra",
                          rel.name === application.releaseRef &&
                            "bg-status-progressing-fill/45 shadow-[inset_3px_0_0_0_var(--color-primary)]",
                        )}
                      >
                        <td className="px-3.5 py-2 align-middle">
                          <span className="block font-semibold text-foreground">
                            {rel.name}
                          </span>
                          <span className="block font-mono text-meta text-muted-foreground">
                            {rel.revision} · {rel.summary}
                          </span>
                        </td>
                        <td className="px-3.5 py-2 align-middle">
                          <StatusPill tone={phaseTone(rel.phase)} label={rel.phase} />
                        </td>
                        <td className="px-3.5 py-2 align-middle font-mono text-note">
                          {rel.pipeline}
                        </td>
                        <td className="px-3.5 py-2 align-middle font-mono text-note">
                          {rel.target}
                        </td>
                        <td className="px-3.5 py-2 align-middle font-mono text-meta tabular-nums text-muted-foreground">
                          {formatShortTime(rel.createdAt)}
                        </td>
                        <td className="px-3.5 py-2 align-middle font-mono text-note tabular-nums">
                          <span
                            className={
                              failing
                                ? "text-status-failed-text"
                                : "text-status-healthy-text"
                            }
                          >
                            {rel.policiesPassed} / {rel.policiesTotal} passed
                          </span>
                        </td>
                        <td className="px-3.5 py-2 align-middle">
                          <MicroButton
                            disabled={
                              busyAction === "rollback" ||
                              rel.phase === "RolledBack" ||
                              rel.phase === "Superseded"
                            }
                            onClick={() => void runDeploy("rollback", `Rollback from ${rel.name}`)}
                          >
                            Review rollback
                          </MicroButton>
                        </td>
                      </tr>
                    )
                  })}
                </tbody>
              </table>
            </div>
          </Blueprint>
        ) : null}

        {tab === "alerts" ? (
          <Blueprint>
            <BoardHeader
              title="Application alert rules"
              meta={`${firingCount} firing · ${pendingCount} pending · ${summary.alerts.length} total`}
              actions={
                <span className="flex flex-wrap items-center gap-1.5">
                  <Seg<"table" | "yaml">
                    label="Alert configuration view"
                    value={alertViewMode}
                    onValueChange={(next) => {
                      if (next === "yaml") {
                        if (alertYamlInitializedFor !== formatApplicationRef(appRef) || !alertYamlDraft.trim()) {
                          openAlertsYaml()
                        } else {
                          setAlertViewMode("yaml")
                        }
                      } else {
                        setAlertViewMode("table")
                      }
                    }}
                    options={[
                      { value: "table", label: "Table" },
                      { value: "yaml", label: "YAML config" },
                    ]}
                  />
                  {alertViewMode === "table" ? (
                    <MicroButton
                      pressed={showAlertComposer}
                      onClick={() => setShowAlertComposer((v) => !v)}
                    >
                      + New alert rule
                    </MicroButton>
                  ) : (
                    <MicroButton onClick={() => openAlertsYaml("template")}>
                      + New YAML template
                    </MicroButton>
                  )}
                  <MicroButton onClick={() => onOpenAlertsForApp(appRef)}>
                    Open in Insights Alerts ↗
                  </MicroButton>
                </span>
              }
            />

            {alertViewMode === "yaml" ? (
              <div className="grid grid-cols-1 gap-px bg-rule xl:grid-cols-[minmax(0,1.6fr)_minmax(280px,1fr)]">
                <div className="flex flex-col gap-2.5 bg-card p-3.5">
                  <div className="flex flex-wrap items-center justify-between gap-2">
                    <span className="font-mono text-meta text-muted-foreground">
                      apiVersion: insights.paprika.io/v1alpha1 · links.application &amp; links.dashboard
                    </span>
                    <div className="flex items-center gap-1.5">
                      <MicroButton onClick={() => openAlertsYaml()}>
                        Load all ({summary.alerts.length})
                      </MicroButton>
                      <ActionButton
                        primary
                        busy={busyAction === "yaml"}
                        disabled={
                          parsedAlertYaml.errors.length > 0 || parsedAlertYaml.rules.length === 0
                        }
                        onClick={() => void handleApplyAlertYaml()}
                      >
                        Apply YAML ({parsedAlertYaml.rules.length})
                      </ActionButton>
                    </div>
                  </div>
                  <textarea
                    aria-label="Application alert YAML configuration"
                    spellCheck={false}
                    rows={18}
                    value={alertYamlDraft}
                    onChange={(e) => setAlertYamlDraft(e.target.value)}
                    className="w-full border border-rule bg-inset p-3 font-mono text-meta leading-relaxed text-foreground focus:border-ring focus:outline-none"
                  />
                  {parsedAlertYaml.errors.length > 0 ? (
                    <ul
                      role="alert"
                      className="space-y-1 border border-status-failed-line bg-status-failed-fill px-3 py-2 font-mono text-meta text-status-failed-text"
                    >
                      {parsedAlertYaml.errors.map((err, idx) => (
                        <li key={`${idx}-${err}`}>{err}</li>
                      ))}
                    </ul>
                  ) : null}
                </div>

                <div className="flex flex-col gap-2.5 bg-card p-3.5">
                  <div className="flex items-center justify-between border-b border-rule-soft pb-2">
                    <span className="font-cond text-label font-semibold tracking-[0.06em] uppercase text-foreground">
                      Parsed linkages ({parsedAlertYaml.rules.length})
                    </span>
                    <StatusPill
                      tone={parsedAlertYaml.errors.length === 0 ? "healthy" : "failed"}
                      label={
                        parsedAlertYaml.errors.length === 0
                          ? "Valid YAML"
                          : `${parsedAlertYaml.errors.length} error(s)`
                      }
                    />
                  </div>
                  {parsedAlertYaml.rules.length === 0 ? (
                    <p className="text-note text-muted-foreground">
                      Enter a valid AlertRule or AlertRuleList manifest to preview application and dashboard bindings.
                    </p>
                  ) : (
                    <ul className="divide-y divide-rule-soft">
                      {parsedAlertYaml.rules.map((rule) => {
                        const dash = rule.dashboardId
                          ? dashboards.find((d) => d.id === rule.dashboardId)
                          : undefined
                        return (
                          <li key={rule.id} className="py-2 first:pt-0">
                            <div className="flex items-center justify-between gap-2">
                              <span className="truncate text-chip font-semibold text-foreground">
                                {rule.name}
                              </span>
                              <span className="font-mono text-kicker uppercase text-muted-foreground">
                                {rule.severity}
                              </span>
                            </div>
                            <p className="mt-0.5 font-mono text-kicker text-muted-foreground">
                              {rule.operator} {rule.threshold}
                              {rule.unit ? ` ${rule.unit}` : ""} · for {rule.forMinutes}m
                            </p>
                            {rule.tags && rule.tags.length > 0 ? (
                              <div className="mt-1 flex flex-wrap gap-1">
                                {rule.tags.slice(0, 5).map((t) => (
                                  <TagBadge key={t} tag={t} size="xs" />
                                ))}
                              </div>
                            ) : null}
                            <div className="mt-1.5 flex flex-wrap items-center gap-1.5">
                              <span className="inline-flex items-center rounded-[2px] bg-inset px-2 py-[3px] font-mono text-meta text-muted-foreground">
                                app:{" "}
                                {rule.application
                                  ? formatApplicationRef(rule.application)
                                  : formatApplicationRef(appRef)}
                              </span>
                              {rule.dashboardId ? (
                                <MicroButton
                                  onClick={() =>
                                    openLinkedDashboardById(
                                      rule.dashboardId!,
                                      computeIncidentFocusWindow(rule.firingSince ?? rule.lastEvaluatedAt),
                                    )
                                  }
                                >
                                  Focus {dash?.title ?? rule.dashboardId}
                                  {rule.dashboardPanelId ? `#${rule.dashboardPanelId}` : ""} ↗
                                </MicroButton>
                              ) : null}
                            </div>
                          </li>
                        )
                      })}
                    </ul>
                  )}
                </div>
              </div>
            ) : (
              <>
                {showAlertComposer ? (
                  <div className="grid grid-cols-1 gap-2.5 border-b border-rule bg-inset p-3.5 md:grid-cols-4">
                    <input
                      type="text"
                      value={alertName}
                      onChange={(e) => setAlertName(e.target.value)}
                      placeholder="Alert name (e.g. Payments p99 latency)"
                      className="h-[30px] border border-rule bg-card px-2.5 text-note"
                    />
                    <input
                      type="text"
                      value={alertQuery}
                      onChange={(e) => setAlertQuery(e.target.value)}
                      placeholder="PromQL expression"
                      className="h-[30px] border border-rule bg-card px-2.5 font-mono text-meta md:col-span-2"
                    />
                    <div className="flex items-center gap-1.5">
                      <input
                        type="number"
                        step="0.1"
                        value={alertThreshold}
                        onChange={(e) => setAlertThreshold(e.target.value)}
                        aria-label="Threshold"
                        className="h-[30px] w-20 border border-rule bg-card px-2 font-mono text-meta"
                      />
                      <select
                        aria-label="Severity"
                        value={alertSeverity}
                        onChange={(e) => setAlertSeverity(e.target.value as AlertSeverity)}
                        className="h-[30px] border border-rule bg-card px-2 font-mono text-meta"
                      >
                        <option value="critical">critical</option>
                        <option value="warning">warning</option>
                        <option value="info">info</option>
                      </select>
                      <ActionButton
                        primary
                        busy={busyAction === "alert"}
                        onClick={() => void handleSaveAlert()}
                      >
                        Save
                      </ActionButton>
                    </div>
                  </div>
                ) : null}

                {summary.alerts.length === 0 ? (
                  <p className="px-3.5 py-6 text-note text-muted-foreground">
                    No alert rules are currently bound to {formatApplicationRef(appRef)}. Create one above or switch to YAML config.
                  </p>
                ) : (
                  <div className="overflow-x-auto">
                    <table className="w-full border-collapse text-chip">
                      <thead>
                        <tr className="border-b border-rule-strong bg-muted text-left">
                          <Th>Rule</Th>
                          <Th>State</Th>
                          <Th>Severity</Th>
                          <Th>Linked dashboard</Th>
                          <Th>Threshold</Th>
                          <Th>Actions</Th>
                        </tr>
                      </thead>
                      <tbody>
                        {summary.alerts.map((rule) => {
                          const linkedDash = rule.dashboardId
                            ? dashboards.find((d) => d.id === rule.dashboardId)
                            : undefined
                          const rollup = computeRuleRollupStats(rule)
                          const focusWindow = computeIncidentFocusWindow(
                            rule.firingSince ?? rule.lastEvaluatedAt,
                          )
                          const targetDashId = rule.dashboardId ?? primaryDashboard?.id
                          const targetDash = targetDashId
                            ? dashboards.find((d) => d.id === targetDashId)
                            : undefined
                          return (
                            <tr key={rule.id} className="border-b border-rule-soft even:bg-zebra">
                              <td className="px-3.5 py-2 align-middle">
                                <div className="flex items-start gap-2">
                                  <AlertVisualBadge
                                    visual={rule.visual}
                                    severity={rule.severity}
                                    state={rule.state}
                                    size="sm"
                                  />
                                  <div className="min-w-0">
                                    <button
                                      type="button"
                                      onClick={() => onOpenAlertsForApp(appRef, rule.id)}
                                      className="block cursor-pointer text-left font-semibold text-foreground hover:text-primary hover:underline"
                                    >
                                      {rule.name}
                                    </button>
                                    {rollup.totalOccurrences > 1 ? (
                                      <span className="block max-w-md truncate font-mono text-meta text-muted-foreground">
                                        {rollup.totalOccurrences}× rolled up ({rollup.suppressedDuplicates} deduped)
                                      </span>
                                    ) : null}
                                    {rule.tags && rule.tags.length > 0 ? (
                                      <div className="mt-1 flex flex-wrap gap-1">
                                        {rule.tags.slice(0, 5).map((t) => (
                                          <TagBadge key={t} tag={t} size="xs" />
                                        ))}
                                      </div>
                                    ) : (
                                      <span className="block max-w-md truncate font-mono text-meta text-muted-foreground">
                                        {rule.query}
                                      </span>
                                    )}
                                  </div>
                                </div>
                              </td>
                              <td className="px-3.5 py-2 align-middle">
                                <StatusPill tone={phaseTone(rule.state)} label={rule.state} />
                              </td>
                              <td className="px-3.5 py-2 align-middle font-mono text-meta uppercase">
                                {rule.severity}
                              </td>
                              <td className="px-3.5 py-2 align-middle">
                                {targetDashId ? (
                                  <MicroButton
                                    onClick={() => openLinkedDashboardById(targetDashId, focusWindow)}
                                  >
                                    Focus {targetDash?.title ?? linkedDash?.title ?? targetDashId}
                                    {rule.dashboardPanelId ? `#${rule.dashboardPanelId}` : ""} ↗
                                  </MicroButton>
                                ) : (
                                  <span className="font-mono text-meta text-muted-foreground">
                                    Unlinked
                                  </span>
                                )}
                              </td>
                              <td className="whitespace-nowrap px-3.5 py-2 align-middle font-mono text-meta tabular-nums">
                                {rule.operator} {rule.threshold}
                                {rule.unit ? ` ${rule.unit}` : ""}
                                {rule.lastValue !== undefined
                                  ? ` (now ${rule.lastValue}${rule.unit ? ` ${rule.unit}` : ""})`
                                  : ""}
                              </td>
                              <td className="px-3.5 py-2 align-middle">
                                <div className="flex flex-wrap items-center gap-1">
                                  <MicroButton onClick={() => onOpenAlertsForApp(appRef, rule.id)}>
                                    Focus alert
                                  </MicroButton>
                                  <MicroButton onClick={() => openAlertsYaml(rule)}>
                                    YAML
                                  </MicroButton>
                                  <MicroButton onClick={() => void evaluateAlertRule(rule)}>
                                    Eval
                                  </MicroButton>
                                  <MicroButton onClick={() => void silenceAlertRule(rule.id, 60)}>
                                    Silence
                                  </MicroButton>
                                </div>
                              </td>
                            </tr>
                          )
                        })}
                      </tbody>
                    </table>
                  </div>
                )}
              </>
            )}
          </Blueprint>
        ) : null}

        {tab === "events" ? (
          <Blueprint>
            <BoardHeader
              title="Unified event timeline"
              meta={`${summary.events.length} events shared with bound Insights charts`}
              actions={
                <MicroButton
                  pressed={showEventComposer}
                  onClick={() => setShowEventComposer((v) => !v)}
                >
                  + Record event
                </MicroButton>
              }
            />

            {showEventComposer ? (
              <div className="grid grid-cols-1 gap-2.5 border-b border-rule bg-inset p-3.5 md:grid-cols-4">
                <input
                  type="text"
                  value={eventTitle}
                  onChange={(e) => setEventTitle(e.target.value)}
                  placeholder="Event title (e.g. Scaled checkout workers to 12)"
                  className="h-[30px] border border-rule bg-card px-2.5 text-note md:col-span-2"
                />
                <input
                  type="text"
                  value={eventDescription}
                  onChange={(e) => setEventDescription(e.target.value)}
                  placeholder="Optional details"
                  className="h-[30px] border border-rule bg-card px-2.5 text-note"
                />
                <div className="flex items-center gap-1.5">
                  <select
                    aria-label="Event category"
                    value={eventCategory}
                    onChange={(e) => setEventCategory(e.target.value as WorkspaceEventCategory)}
                    className="h-[30px] border border-rule bg-card px-2 font-mono text-meta"
                  >
                    <option value="deployment">deployment</option>
                    <option value="release">release</option>
                    <option value="incident">incident</option>
                    <option value="maintenance">maintenance</option>
                    <option value="annotation">annotation</option>
                  </select>
                  <select
                    aria-label="Event severity"
                    value={eventSeverity}
                    onChange={(e) => setEventSeverity(e.target.value as WorkspaceEventSeverity)}
                    className="h-[30px] border border-rule bg-card px-2 font-mono text-meta"
                  >
                    <option value="info">info</option>
                    <option value="warning">warning</option>
                    <option value="critical">critical</option>
                  </select>
                  <ActionButton
                    primary
                    busy={busyAction === "event"}
                    onClick={() => void handleSaveEvent()}
                  >
                    Record
                  </ActionButton>
                </div>
              </div>
            ) : null}

            {selectedEvent && selectedEventContext ? (
              <div
                data-app-event-focus-view=""
                className="border-b border-rule bg-inset/75 px-4 py-3.5"
              >
                <div className="flex flex-wrap items-start justify-between gap-3">
                  <div className="min-w-0 flex-1">
                    <div className="flex flex-wrap items-center gap-2">
                      <span className="font-mono text-kicker tracking-[0.12em] uppercase text-muted-foreground">
                        Incident &amp; event focus
                      </span>
                      <StatusPill
                        tone={
                          selectedEvent.severity === "critical"
                            ? "failed"
                            : selectedEvent.severity === "warning"
                              ? "degraded"
                              : "progressing"
                        }
                        label={`${selectedEvent.category} · ${selectedEvent.severity}`}
                      />
                      {selectedEventContext.focusWindow ? (
                        <span className="font-mono text-meta text-muted-foreground">
                          Window {formatFocusWindowShort(selectedEventContext.focusWindow)}
                        </span>
                      ) : null}
                    </div>
                    <h3 className="mt-1 font-cond text-board font-semibold text-foreground">
                      {selectedEvent.title}
                    </h3>
                    {selectedEvent.description ? (
                      <p className="mt-1 text-note leading-relaxed text-muted-foreground">
                        {selectedEvent.description}
                      </p>
                    ) : null}
                    {selectedEvent.tags && selectedEvent.tags.length > 0 ? (
                      <div className="mt-2 flex flex-wrap gap-1.5">
                        {selectedEvent.tags.map((t) => (
                          <TagBadge key={t} tag={t} size="sm" showDot />
                        ))}
                      </div>
                    ) : null}
                  </div>
                  <div className="flex flex-none flex-wrap items-center gap-1.5">
                    {selectedEventContext.primaryDashboard ? (
                      <ActionButton
                        primary
                        onClick={() =>
                          openLinkedDashboardById(
                            selectedEventContext.primaryDashboard!.dashboard.id,
                            selectedEventContext.focusWindow,
                          )
                        }
                      >
                        Focus {selectedEventContext.primaryDashboard.dashboard.title} ↗
                      </ActionButton>
                    ) : null}
                    <MicroButton onClick={() => setSelectedEventId(null)}>
                      Close focus
                    </MicroButton>
                  </div>
                </div>

                <div className="mt-3 grid grid-cols-1 gap-3 border-t border-rule-soft pt-3 lg:grid-cols-2">
                  <div>
                    <p className="font-mono text-kicker tracking-[0.12em] uppercase text-muted-foreground">
                      Focused dashboard drilldowns ({selectedEventContext.dashboards.length})
                    </p>
                    <div className="mt-1.5 flex flex-wrap gap-1.5">
                      {selectedEventContext.dashboards.map((target) => {
                        const varsText = Object.entries(target.variables)
                          .map(([k, v]) => `${k}=${v}`)
                          .join(", ")
                        return (
                          <button
                            key={target.dashboard.id}
                            type="button"
                            onClick={() =>
                              openLinkedDashboardById(
                                target.dashboard.id,
                                selectedEventContext.focusWindow,
                              )
                            }
                            className="flex cursor-pointer flex-col items-start border border-rule bg-card px-2.5 py-1.5 text-left hover:bg-inset"
                          >
                            <span className="text-chip font-semibold text-foreground">
                              {target.dashboard.title} ↗
                            </span>
                            <span className="font-mono text-kicker text-muted-foreground">
                              {varsText || "all variables"}
                              {selectedEventContext.focusWindow
                                ? ` · ${formatFocusWindowShort(selectedEventContext.focusWindow)}`
                                : ""}
                            </span>
                          </button>
                        )
                      })}
                    </div>
                  </div>
                  <div>
                    <p className="font-mono text-kicker tracking-[0.12em] uppercase text-muted-foreground">
                      Correlated alert rules ({selectedEventContext.relatedAlerts.length})
                    </p>
                    {selectedEventContext.relatedAlerts.length === 0 ? (
                      <p className="mt-1.5 text-note text-muted-foreground">
                        No alert rules correlated with this event.
                      </p>
                    ) : (
                      <div className="mt-1.5 flex flex-wrap gap-1.5">
                        {selectedEventContext.relatedAlerts.map((rule) => (
                          <button
                            key={rule.id}
                            type="button"
                            onClick={() => onOpenAlertsForApp(appRef, rule.id)}
                            className="inline-flex cursor-pointer items-center gap-1.5 border border-rule bg-card px-2.5 py-1.5 text-chip font-medium text-foreground hover:bg-inset"
                          >
                            <StatusGlyph tone={phaseTone(rule.state)} label={rule.state} />
                            <span>{rule.name}</span>
                            <span aria-hidden className="font-mono text-meta text-muted-foreground">
                              ↗
                            </span>
                          </button>
                        ))}
                      </div>
                    )}
                  </div>
                </div>
              </div>
            ) : null}

            {summary.events.length === 0 ? (
              <p className="px-3.5 py-6 text-note text-muted-foreground">
                No events recorded yet. Events recorded here immediately overlay on bound Insights charts.
              </p>
            ) : (
              <ul className="divide-y divide-rule-soft">
                {summary.events.map((ev) => {
                  const ctx = resolveEventTargets(ev, dashboards, alertRules, [appRef])
                  const primaryTarget = ctx.primaryDashboard
                  const primaryAlert = ctx.relatedAlerts[0]
                  const isFocused = selectedEventId === ev.id
                  return (
                    <li
                      key={ev.id}
                      className={cn(
                        "flex flex-wrap items-start justify-between gap-3 px-3.5 py-2.5 even:bg-zebra",
                        isFocused && "bg-selected/70 shadow-[inset_3px_0_0_0_var(--color-primary)]",
                      )}
                    >
                      <div className="flex min-w-0 flex-1 items-start gap-2.5">
                        <CalendarClock
                          className="mt-0.5 size-3.5 shrink-0 text-muted-foreground"
                          strokeWidth={1.6}
                          aria-hidden="true"
                        />
                        <div className="min-w-0 flex-1">
                          <div className="flex flex-wrap items-center gap-2">
                            <button
                              type="button"
                              onClick={() =>
                                setSelectedEventId((cur) => (cur === ev.id ? null : ev.id))
                              }
                              className="cursor-pointer text-left font-semibold text-chip text-foreground hover:text-primary hover:underline"
                            >
                              {ev.title}
                            </button>
                            <StatusPill
                              tone={
                                ev.severity === "critical"
                                  ? "failed"
                                  : ev.severity === "warning"
                                    ? "degraded"
                                    : "progressing"
                              }
                              label={ev.category}
                            />
                            {primaryTarget ? (
                              <MicroButton
                                onClick={() =>
                                  openLinkedDashboardById(
                                    primaryTarget.dashboard.id,
                                    ctx.focusWindow,
                                  )
                                }
                              >
                                Focus {primaryTarget.dashboard.title} ↗
                              </MicroButton>
                            ) : null}
                            <MicroButton
                              pressed={isFocused}
                              onClick={() =>
                                setSelectedEventId((cur) => (cur === ev.id ? null : ev.id))
                              }
                            >
                              {isFocused ? "Hide focus" : "Inspect"}
                            </MicroButton>
                            {primaryAlert ? (
                              <MicroButton
                                onClick={() => onOpenAlertsForApp(appRef, primaryAlert.id)}
                              >
                                Alert ↗
                              </MicroButton>
                            ) : null}
                          </div>
                          {ev.description ? (
                            <p className="mt-0.5 text-note text-muted-foreground">
                              {ev.description}
                            </p>
                          ) : null}
                          {ev.tags && ev.tags.length > 0 ? (
                            <div className="mt-1.5 flex flex-wrap gap-1">
                              {ev.tags.map((t) => (
                                <TagBadge key={t} tag={t} size="xs" />
                              ))}
                            </div>
                          ) : null}
                        </div>
                      </div>
                      <div className="text-right font-mono text-meta text-muted-foreground">
                        <p>{formatShortTime(ev.timestamp)}</p>
                        {ctx.focusWindow ? (
                          <p className="text-kicker">
                            {formatFocusWindowShort(ctx.focusWindow)}
                          </p>
                        ) : null}
                        <p className="text-kicker">{ev.author || ev.source}</p>
                      </div>
                    </li>
                  )
                })}
              </ul>
            )}
          </Blueprint>
        ) : null}

        {tab === "policy" ? (
          <Blueprint>
            <BoardHeader
              title="Delivery policy & sync rules"
              meta={`${application.strategy} · ${application.cluster}`}
            />
            <dl className="grid grid-cols-1 gap-px bg-rule sm:grid-cols-3">
              <div className="bg-card px-3.5 py-3">
                <dt className="font-mono text-kicker tracking-[0.14em] text-muted-foreground uppercase">
                  Rollout strategy
                </dt>
                <dd className="mt-1 font-cond text-board font-semibold text-foreground">
                  {application.strategy}
                </dd>
              </div>
              <div className="bg-card px-3.5 py-3">
                <dt className="font-mono text-kicker tracking-[0.14em] text-muted-foreground uppercase">
                  Active policies
                </dt>
                <dd className="mt-1 font-mono text-note text-foreground">
                  {application.releases[0]?.policiesPassed ?? 0} /{" "}
                  {application.releases[0]?.policiesTotal ?? 0} gates passing
                </dd>
              </div>
              <div className="bg-card px-3.5 py-3">
                <dt className="font-mono text-kicker tracking-[0.14em] text-muted-foreground uppercase">
                  On-call escalation
                </dt>
                <dd className="mt-1 font-mono text-note text-foreground">
                  {application.owner} · {application.onCall}
                </dd>
              </div>
            </dl>
          </Blueprint>
        ) : null}
      </div>
    </div>
  )
}

function ResourceTableList({
  resources,
  selected,
  onSelect,
}: {
  resources: ApplicationResourceItem[]
  selected: ApplicationResourceItem | null
  onSelect: (res: ApplicationResourceItem) => void
}) {
  if (resources.length === 0) {
    return (
      <p className="px-3.5 py-5 text-note text-muted-foreground">
        No resources match this filter.
      </p>
    )
  }
  return (
    <div className="overflow-x-auto">
      <table className="w-full border-collapse text-chip">
        <thead>
          <tr className="border-b border-rule-strong bg-muted text-left">
            <Th>Resource</Th>
            <Th>Health</Th>
            <Th>Sync</Th>
            <Th>Ready</Th>
            <Th>Message</Th>
          </tr>
        </thead>
        <tbody>
          {resources.map((res) => {
            const isSelected =
              selected?.kind === res.kind && selected?.name === res.name
            return (
              <tr
                key={`${res.kind}/${res.name}`}
                onClick={() => onSelect(res)}
                className={cn(
                  "cursor-pointer border-b border-rule-soft even:bg-zebra hover:bg-inset",
                  isSelected && "bg-selected",
                )}
              >
                <td className="px-3.5 py-2 align-middle">
                  <span className="flex items-center gap-2">
                    <StatusGlyph tone={phaseTone(res.health)} label={res.health} />
                    <span>
                      <span className="block font-mono text-kicker text-muted-foreground uppercase">
                        {res.kind}
                      </span>
                      <span className="font-mono text-note text-foreground">{res.name}</span>
                    </span>
                  </span>
                </td>
                <td className="px-3.5 py-2 align-middle">
                  <StatusPill tone={phaseTone(res.health)} label={res.health} />
                </td>
                <td className="px-3.5 py-2 align-middle">
                  <StatusPill
                    tone={phaseTone(res.syncStatus)}
                    label={res.syncStatus === "OutOfSync" ? "Out of sync" : res.syncStatus}
                  />
                </td>
                <td className="px-3.5 py-2 align-middle font-mono text-note tabular-nums text-muted-foreground">
                  {res.total ? `${res.ready ?? 0}/${res.total}` : "—"}
                </td>
                <td className="px-3.5 py-2 align-middle text-note text-muted-foreground">
                  {res.message || "Ready"}
                </td>
              </tr>
            )
          })}
        </tbody>
      </table>
    </div>
  )
}

function ResourceGraphGrid({
  appName,
  resources,
  selected,
  onSelect,
}: {
  appName: string
  resources: ApplicationResourceItem[]
  selected: ApplicationResourceItem | null
  onSelect: (res: ApplicationResourceItem) => void
}) {
  return (
    <div className="bg-inset/45 p-4">
      <div className="flex flex-wrap items-start gap-4">
        <div className="border border-primary bg-card px-3 py-2">
          <span className="block font-mono text-kicker text-muted-foreground uppercase">
            Application
          </span>
          <span className="font-cond text-name font-semibold text-foreground">
            {appName}
          </span>
        </div>
        <div className="grid flex-1 grid-cols-1 gap-2.5 sm:grid-cols-2 lg:grid-cols-3">
          {resources.map((res) => {
            const tone = phaseTone(res.health)
            const isSelected =
              selected?.kind === res.kind && selected?.name === res.name
            return (
              <button
                key={`${res.kind}/${res.name}`}
                type="button"
                onClick={() => onSelect(res)}
                className={cn(
                  "cursor-pointer border px-3 py-2 text-left transition-colors hover:bg-inset",
                  isSelected
                    ? "border-primary bg-selected"
                    : "border-rule bg-card",
                )}
              >
                <div className="flex items-center justify-between gap-2">
                  <span className="font-mono text-kicker text-muted-foreground uppercase">
                    {res.kind}
                  </span>
                  <StatusGlyph tone={tone} label={res.health} />
                </div>
                <p className="mt-1 truncate font-mono text-note font-medium text-foreground">
                  {res.name}
                </p>
                <p className="mt-1 font-mono text-kicker text-muted-foreground">
                  {res.syncStatus}
                  {res.total ? ` · ${res.ready ?? 0}/${res.total} ready` : ""}
                </p>
              </button>
            )
          })}
        </div>
      </div>
    </div>
  )
}

function Th({ children }: { children: React.ReactNode }) {
  return (
    <th
      scope="col"
      className="px-3.5 py-1.5 font-mono text-kicker font-normal tracking-[0.14em] text-muted-foreground uppercase"
    >
      {children}
    </th>
  )
}

function formatShortTime(iso: string): string {
  const date = new Date(iso)
  if (Number.isNaN(date.getTime())) return iso
  const diffMs = Date.now() - date.getTime()
  if (diffMs >= 0 && diffMs < 60 * 60_000) {
    return `${Math.max(1, Math.round(diffMs / 60_000))}m ago`
  }
  if (diffMs >= 0 && diffMs < 24 * 60 * 60_000) {
    return `${Math.round(diffMs / (60 * 60_000))}h ago`
  }
  return date.toLocaleString(undefined, {
    month: "short",
    day: "numeric",
    hour: "2-digit",
    minute: "2-digit",
  })
}

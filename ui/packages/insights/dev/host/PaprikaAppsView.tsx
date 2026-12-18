import { ChevronDown, Search } from "lucide-react"
import { useMemo, useState } from "react"
import type { Dashboard } from "../../src/schema"
import {
  buildApplicationObservabilitySummary,
  buildDashboardVariableSearch,
  formatApplicationRef,
  resolveDashboardVariablesForApplication,
  type ApplicationLifecyclePhase,
  type ApplicationRef,
  type PaprikaApplicationSummary,
} from "../../src/application-unification"
import { useWorkspaceOperations } from "../../src/workspace-events-context"
import {
  buildFocusedDashboardSearch,
  computeIncidentFocusWindow,
} from "../../src/incident-focus"
import {
  ActionButton,
  Blueprint,
  MicroButton,
  STATUS_TONES,
  Seg,
  StatusGlyph,
  StatusPill,
  cn,
  phaseTone,
  toneRank,
  type StatusTone,
} from "./PaprikaPrimitives"

export type AppDetailTab =
  | "overview"
  | "resources"
  | "health"
  | "releases"
  | "alerts"
  | "events"
  | "policy"

export interface PaprikaAppsViewProps {
  applications: PaprikaApplicationSummary[]
  dashboards: Dashboard[]
  onSelectApplication: (ref: ApplicationRef, initialTab?: AppDetailTab) => void
  onOpenDashboard: (dashboardId: string, variableSearch?: string) => void
  onOpenAlerts: (app?: ApplicationRef) => void
  onOpenWorkspace: () => void
}

type PresentationMode = "table" | "queue"
type GroupMode = "project" | "none"
type HealthFilter = "all" | "attention" | "healthy"

interface EnrichedAppRow {
  app: PaprikaApplicationSummary
  ref: ApplicationRef
  healthTone: StatusTone
  syncTone: StatusTone
  firingCount: number
  pendingCount: number
  alertCount: number
  eventCount: number
  dashboardCount: number
  primaryDashboard?: Dashboard
  attentionReason: string
  attentionDetail: string
  impactRank: number
}

interface AppGroup {
  key: string
  label: string
  rows: EnrichedAppRow[]
  worst: StatusTone
  mix: Array<{ tone: StatusTone; count: number }>
}

const TABLE_GRID =
  "minmax(190px,1.3fr) 108px minmax(118px,0.9fr) 94px 104px 132px 88px 54px 56px 86px"
const QUEUE_GRID =
  "30px 16px minmax(170px,1.1fr) minmax(120px,0.85fr) 112px minmax(180px,1.3fr) 156px"

export function PaprikaAppsView({
  applications,
  dashboards,
  onSelectApplication,
  onOpenDashboard,
  onOpenAlerts,
  onOpenWorkspace,
}: PaprikaAppsViewProps) {
  const { alertRules, events } = useWorkspaceOperations()
  const [query, setQuery] = useState("")
  const [presentation, setPresentation] = useState<PresentationMode>("table")
  const [groupMode, setGroupMode] = useState<GroupMode>("project")
  const [healthFilter, setHealthFilter] = useState<HealthFilter>("all")
  const [closedGroups, setClosedGroups] = useState<ReadonlySet<string>>(() => new Set())

  const enrichedRows = useMemo<EnrichedAppRow[]>(() => {
    return applications.map((app) => {
      const ref: ApplicationRef = { namespace: app.namespace, name: app.name }
      const summary = buildApplicationObservabilitySummary(ref, dashboards, alertRules, events)
      const healthTone = phaseTone(app.health)
      const syncTone = phaseTone(app.sync)
      const firingRule = summary.firingAlerts[0]
      const degradedResource = app.resources.find((resource) => resource.health !== "Healthy")
      const attentionReason = firingRule
        ? `Alert firing: ${firingRule.name}`
        : app.health !== "Healthy"
          ? `${app.health}${degradedResource ? ` · ${degradedResource.kind}/${degradedResource.name}` : ""}`
          : app.sync !== "Synced"
            ? `${app.outOfSync} resource${app.outOfSync === 1 ? "" : "s"} out of sync`
            : "Healthy and synced"
      const attentionDetail = firingRule
        ? `${firingRule.lastValue !== undefined ? `value ${firingRule.lastValue}` : firingRule.query}`
        : degradedResource?.message ?? app.releases[0]?.summary ?? ""
      const impactRank =
        (summary.firingAlerts.length > 0 ? 0 : 10) +
        toneRank(healthTone) * 2 +
        (app.sync !== "Synced" ? 0 : 1)

      return {
        app,
        ref,
        healthTone,
        syncTone,
        firingCount: summary.firingAlerts.length,
        pendingCount: summary.pendingAlerts.length,
        alertCount: summary.alerts.length,
        eventCount: summary.events.length,
        dashboardCount: summary.dashboards.length,
        primaryDashboard: summary.dashboards[0]?.dashboard,
        attentionReason,
        attentionDetail,
        impactRank,
      }
    })
  }, [alertRules, applications, dashboards, events])

  const totals = useMemo(() => {
    const healthy = enrichedRows.filter((row) => row.healthTone === "healthy").length
    const attention = enrichedRows.filter(
      (row) => row.healthTone !== "healthy" || row.syncTone !== "healthy" || row.firingCount > 0,
    ).length
    const firingAlerts = enrichedRows.reduce((sum, row) => sum + row.firingCount, 0)
    const pendingAlerts = enrichedRows.reduce((sum, row) => sum + row.pendingCount, 0)
    const boundDashboards = dashboards.filter(
      (d) => (d.covers?.applications?.length ?? 0) > 0,
    ).length
    return {
      total: enrichedRows.length,
      healthy,
      attention,
      firingAlerts,
      pendingAlerts,
      eventsCount: events.length,
      boundDashboards,
    }
  }, [dashboards, enrichedRows, events.length])

  const activeLinkageChains = useMemo(() => {
    return alertRules
      .filter((rule) => rule.enabled && (rule.state === "firing" || rule.state === "pending") && rule.application)
      .slice(0, 4)
      .map((rule) => {
        const app = applications.find(
          (candidate) =>
            candidate.namespace === rule.application?.namespace &&
            candidate.name === rule.application?.name,
        )
        const dash = rule.dashboardId
          ? dashboards.find((candidate) => candidate.id === rule.dashboardId)
          : undefined
        return { rule, app, dash }
      })
  }, [alertRules, applications, dashboards])

  const filteredRows = useMemo(() => {
    const q = query.trim().toLowerCase()
    const matching = enrichedRows.filter((row) => {
      if (
        healthFilter === "attention" &&
        row.healthTone === "healthy" &&
        row.syncTone === "healthy" &&
        row.firingCount === 0
      ) {
        return false
      }
      if (
        healthFilter === "healthy" &&
        (row.healthTone !== "healthy" || row.firingCount > 0)
      ) {
        return false
      }
      if (!q) return true
      return (
        row.app.name.toLowerCase().includes(q) ||
        row.app.namespace.toLowerCase().includes(q) ||
        row.app.project.toLowerCase().includes(q) ||
        row.app.cluster.toLowerCase().includes(q) ||
        row.app.owner.toLowerCase().includes(q) ||
        row.attentionReason.toLowerCase().includes(q)
      )
    })
    return matching.sort(
      (a, b) => a.impactRank - b.impactRank || a.app.name.localeCompare(b.app.name),
    )
  }, [enrichedRows, healthFilter, query])

  const groups = useMemo<AppGroup[]>(() => {
    if (groupMode === "none") {
      return [
        {
          key: "__all__",
          label: "All applications",
          rows: filteredRows,
          worst: worstToneOf(filteredRows),
          mix: mixOf(filteredRows),
        },
      ]
    }
    const byProject = new Map<string, EnrichedAppRow[]>()
    for (const row of filteredRows) {
      const key = row.app.project || "default"
      const list = byProject.get(key)
      if (list) list.push(row)
      else byProject.set(key, [row])
    }
    return Array.from(byProject.entries())
      .map(([project, rows]) => ({
        key: project,
        label: project,
        rows,
        worst: worstToneOf(rows),
        mix: mixOf(rows),
      }))
      .sort(
        (a, b) =>
          toneRank(a.worst) - toneRank(b.worst) || a.label.localeCompare(b.label),
      )
  }, [filteredRows, groupMode])

  const toggleGroup = (key: string) => {
    setClosedGroups((current) => {
      const next = new Set(current)
      if (next.has(key)) next.delete(key)
      else next.add(key)
      return next
    })
  }

  const openPrimaryDashboard = (row: EnrichedAppRow) => {
    if (!row.primaryDashboard) {
      onOpenWorkspace()
      return
    }
    const vars = resolveDashboardVariablesForApplication(row.primaryDashboard, row.ref)
    onOpenDashboard(row.primaryDashboard.id, buildDashboardVariableSearch(vars))
  }

  return (
    <div className="flex h-full flex-col overflow-y-auto bg-background text-foreground">
      {/* Page Header Slab */}
      <div className="border-b border-rule bg-card px-5 pt-4 pb-3.5">
        <div className="flex flex-wrap items-start justify-between gap-4">
          <div className="min-w-0">
            <h1 className="font-cond text-title leading-none font-semibold tracking-[0.01em] text-foreground">
              Applications
            </h1>
            <p className="mt-1.5 text-note text-muted-foreground">
              Whole-fleet delivery status linked directly to Insights dashboards, alert rules, and recorded events.
            </p>
          </div>
          <div className="flex flex-wrap items-center gap-1.5">
            {totals.firingAlerts > 0 ? (
              <button
                type="button"
                onClick={() => onOpenAlerts()}
                className="inline-flex h-[30px] cursor-pointer items-center gap-1.5 border border-status-failed-line bg-status-failed-fill px-3 font-cond text-label font-semibold text-status-failed-text hover:underline"
              >
                <StatusGlyph tone="failed" />
                <span>
                  {totals.firingAlerts} firing alert{totals.firingAlerts === 1 ? "" : "s"}
                </span>
              </button>
            ) : (
              <ActionButton onClick={() => onOpenAlerts()}>Alerts</ActionButton>
            )}
            <ActionButton primary onClick={onOpenWorkspace}>
              Insights workspace ↗
            </ActionButton>
          </div>
        </div>

        {/* Whole-Fleet Instrument Strip (no decorative progress bars) */}
        <Blueprint className="mt-3.5">
          <dl className="grid grid-cols-2 gap-px bg-rule lg:grid-cols-4">
            <InstrumentCell
              kicker="WHOLE-FLEET APPLICATIONS"
              value={`${totals.healthy} / ${totals.total}`}
              detail={`${totals.attention} requiring attention`}
              tone={totals.attention > 0 ? "degraded" : "healthy"}
            />
            <InstrumentCell
              kicker="ACTIVE ALERTS"
              value={String(totals.firingAlerts)}
              detail={
                totals.pendingAlerts > 0
                  ? `${totals.pendingAlerts} pending evaluation`
                  : "No pending evaluations"
              }
              tone={totals.firingAlerts > 0 ? "failed" : "healthy"}
              onClick={() => onOpenAlerts()}
            />
            <InstrumentCell
              kicker="BOUND DASHBOARDS"
              value={String(totals.boundDashboards)}
              detail={`of ${dashboards.length} workspace dashboards`}
              tone="progressing"
              onClick={onOpenWorkspace}
            />
            <InstrumentCell
              kicker="RECORDED EVENTS"
              value={String(totals.eventsCount)}
              detail="Shared across apps and charts"
              tone="unknown"
            />
          </dl>
        </Blueprint>

        {/* Active Alert → Application → Dashboard Linkages Strip */}
        {activeLinkageChains.length > 0 ? (
          <Blueprint className="mt-2.5">
            <div className="flex flex-wrap items-center justify-between gap-2 border-b border-rule-soft bg-muted px-3 py-1.5">
              <span className="font-mono text-kicker tracking-[0.14em] uppercase text-muted-foreground">
                LIVE LINKAGES · ALERT → APPLICATION → DASHBOARD
              </span>
              <button
                type="button"
                onClick={() => onOpenAlerts()}
                className="cursor-pointer font-mono text-meta text-steel-700 hover:underline"
              >
                Configure alert rules (YAML) ↗
              </button>
            </div>
            <div className="grid grid-cols-1 gap-px bg-rule lg:grid-cols-2">
              {activeLinkageChains.map(({ rule, dash }) => {
                const appRef = rule.application!
                const tone: StatusTone = rule.state === "firing" ? "failed" : "degraded"
                return (
                  <div
                    key={rule.id}
                    className="flex flex-wrap items-center justify-between gap-2 bg-card px-3 py-2"
                  >
                    <div className="flex min-w-0 items-center gap-2">
                      <StatusGlyph tone={tone} label={rule.state} />
                      <button
                        type="button"
                        onClick={() => onSelectApplication(appRef, "alerts")}
                        className="cursor-pointer truncate text-note font-semibold text-foreground hover:underline"
                      >
                        {rule.name}
                      </button>
                      {rule.lastValue !== undefined ? (
                        <span className="shrink-0 font-mono text-kicker tabular-nums text-status-failed-text">
                          {rule.lastValue}
                          {rule.unit ? ` ${rule.unit}` : ""}
                        </span>
                      ) : null}
                    </div>
                    <div className="flex shrink-0 items-center gap-1.5 font-mono text-meta">
                      <MicroButton onClick={() => onSelectApplication(appRef, "overview")}>
                        {appRef.name}
                      </MicroButton>
                      <span aria-hidden className="text-neutral-500">
                        →
                      </span>
                      {rule.dashboardId ? (
                        <MicroButton
                          onClick={() => {
                            const focusWindow = computeIncidentFocusWindow(
                              rule.firingSince ?? rule.lastEvaluatedAt,
                            )
                            if (dash) {
                              const vars = resolveDashboardVariablesForApplication(dash, appRef)
                              onOpenDashboard(
                                dash.id,
                                buildFocusedDashboardSearch(vars, focusWindow),
                              )
                            } else {
                              onOpenDashboard(
                                rule.dashboardId!,
                                focusWindow ? buildFocusedDashboardSearch({}, focusWindow) : undefined,
                              )
                            }
                          }}
                        >
                          Focus {dash?.title ?? rule.dashboardId} ↗
                        </MicroButton>
                      ) : null}
                    </div>
                  </div>
                )
              })}
            </div>
          </Blueprint>
        ) : null}
      </div>

      {/* Filter & Presentation Bar */}
      <div className="flex flex-wrap items-center justify-between gap-2.5 border-b border-rule bg-card px-5 py-2">
        <div className="flex flex-wrap items-center gap-2">
          <label className="relative flex items-center">
            <Search
              className="pointer-events-none absolute left-2.5 size-3.5 text-muted-foreground"
              strokeWidth={1.6}
              aria-hidden="true"
            />
            <input
              type="search"
              value={query}
              onChange={(event) => setQuery(event.target.value)}
              placeholder="Filter applications, projects, clusters…"
              aria-label="Filter applications"
              className="h-[26px] w-64 border border-rule bg-card pr-2.5 pl-8 font-mono text-meta text-foreground placeholder:text-neutral-500 focus:border-ring focus:outline-none"
            />
          </label>
          <Seg<HealthFilter>
            label="Filter by health"
            value={healthFilter}
            onValueChange={setHealthFilter}
            options={[
              { value: "all", label: `All (${enrichedRows.length})` },
              { value: "attention", label: `Attention (${totals.attention})` },
              { value: "healthy", label: `Healthy (${totals.healthy})` },
            ]}
          />
        </div>

        <div className="flex flex-wrap items-center gap-2">
          {presentation === "table" ? (
            <Seg<GroupMode>
              label="Group applications"
              value={groupMode}
              onValueChange={setGroupMode}
              options={[
                { value: "project", label: "Group: Project" },
                { value: "none", label: "Flat" },
              ]}
            />
          ) : null}
          <Seg<PresentationMode>
            label="Fleet view"
            value={presentation}
            onValueChange={setPresentation}
            options={[
              { value: "table", label: "Table" },
              { value: "queue", label: "Attention queue" },
            ]}
          />
        </div>
      </div>

      {/* Fleet Table or Attention Queue */}
      <div className="flex-1 overflow-x-auto bg-background">
        {filteredRows.length === 0 ? (
          <div className="px-5 py-10 text-center">
            <p className="font-cond text-board font-semibold text-foreground">
              No applications match the active filter
            </p>
            <p className="mt-1 text-note text-muted-foreground">
              Clear your search text or switch back to All applications.
            </p>
            <div className="mt-3">
              <MicroButton
                onClick={() => {
                  setQuery("")
                  setHealthFilter("all")
                }}
              >
                Reset filters
              </MicroButton>
            </div>
          </div>
        ) : presentation === "table" ? (
          <section aria-label="Application inventory" className="min-w-[1040px]">
            <div
              role="row"
              className="sticky top-0 z-10 grid h-[30px] items-center gap-3 border-b border-rule-strong bg-muted px-5.5 font-mono text-kicker tracking-[0.14em] text-muted-foreground"
              style={{ gridTemplateColumns: TABLE_GRID }}
            >
              <span>APPLICATION</span>
              <span>PROJECT</span>
              <span>TARGET</span>
              <span>HEALTH</span>
              <span>SYNC</span>
              <span>LIFECYCLE</span>
              <span>ALERTS</span>
              <span className="text-right">EVENTS</span>
              <span className="text-right">BOARDS</span>
              <span className="text-right">ACTIONS</span>
            </div>

            {groups.map((group) => {
              const open = !closedGroups.has(group.key)
              const tone = STATUS_TONES[group.worst]
              return (
                <div key={group.key}>
                  {groupMode !== "none" ? (
                    <div
                      className={cn(
                        "flex h-10 items-center gap-3 border-y border-rule px-5.5",
                        tone.fill,
                      )}
                    >
                      <button
                        type="button"
                        aria-expanded={open}
                        aria-label={`${open ? "Collapse" : "Expand"} ${group.label}`}
                        onClick={() => toggleGroup(group.key)}
                        className="inline-flex size-5 cursor-pointer items-center justify-center rounded-[2px] border border-rule bg-card text-muted-foreground hover:bg-inset"
                      >
                        <ChevronDown
                          aria-hidden="true"
                          strokeWidth={1.5}
                          className={cn("size-3 transition-transform", !open && "-rotate-90")}
                        />
                      </button>
                      <StatusGlyph tone={group.worst} />
                      <span className="font-mono text-kicker tracking-[0.14em] text-neutral-600 uppercase">
                        PROJECT
                      </span>
                      <span className="font-cond text-board font-semibold tracking-[0.03em] text-foreground">
                        {group.label}
                      </span>
                      <span className="text-note text-muted-foreground">
                        {group.rows.length} {group.rows.length === 1 ? "application" : "applications"}
                      </span>
                      <span aria-hidden className="flex-1" />
                      <span
                        aria-hidden
                        className="flex h-2 w-40 shrink-0 gap-px"
                        title={group.mix
                          .map((seg) => `${STATUS_TONES[seg.tone].label} ${seg.count}`)
                          .join(" · ")}
                      >
                        {group.mix.map((seg) => (
                          <span
                            key={seg.tone}
                            className={STATUS_TONES[seg.tone].bar}
                            style={{ flex: seg.count }}
                          />
                        ))}
                      </span>
                    </div>
                  ) : null}

                  {(open || groupMode === "none") &&
                    group.rows.map((row, index) => (
                      <div
                        key={formatApplicationRef(row.ref)}
                        role="row"
                        tabIndex={0}
                        aria-label={formatApplicationRef(row.ref)}
                        onClick={() => onSelectApplication(row.ref, "overview")}
                        onKeyDown={(event) => {
                          if (event.target !== event.currentTarget) return
                          if (event.key === "Enter" || event.key === " ") {
                            event.preventDefault()
                            onSelectApplication(row.ref, "overview")
                          }
                        }}
                        className={cn(
                          "grid h-row cursor-pointer items-center gap-3 border-b border-rule-soft px-5.5 text-left transition-colors hover:bg-inset focus-visible:bg-inset",
                          index % 2 === 1 ? "bg-zebra" : "bg-card",
                        )}
                        style={{ gridTemplateColumns: TABLE_GRID }}
                      >
                        <span className="min-w-0">
                          <span className="flex items-center gap-1.5">
                            <StatusGlyph tone={row.healthTone} label={row.app.health} />
                            <button
                              type="button"
                              onClick={(event) => {
                                event.stopPropagation()
                                onSelectApplication(row.ref, "overview")
                              }}
                              className="cursor-pointer truncate font-cond text-name font-semibold tracking-[0.02em] text-foreground hover:underline"
                            >
                              {row.app.name}
                            </button>
                          </span>
                          <span
                            title={row.attentionDetail || undefined}
                            className="block truncate pl-4.5 font-mono text-meta text-neutral-600"
                          >
                            {formatApplicationRef(row.ref)}
                            {row.firingCount > 0
                              ? ` · ${row.attentionReason}`
                              : row.primaryDashboard
                                ? ` · ${row.primaryDashboard.title}`
                                : ""}
                          </span>
                        </span>

                        <span className="truncate font-mono text-note text-muted-foreground">
                          {row.app.project}
                        </span>

                        <span className="min-w-0">
                          <span className="block truncate font-cond text-label font-medium tracking-[0.02em] text-foreground">
                            {row.app.cluster}
                          </span>
                          <span className="block truncate font-mono text-meta text-neutral-600">
                            {row.app.currentStage}
                          </span>
                        </span>

                        <span>
                          <StatusPill tone={row.healthTone} label={row.app.health} />
                        </span>

                        <span>
                          <StatusPill
                            tone={row.syncTone}
                            label={row.app.sync === "OutOfSync" ? "Out of sync" : row.app.sync}
                          />
                        </span>

                        <span>
                          <LifecycleStrip phases={row.app.lifecycle} />
                        </span>

                        <span onClick={(event) => event.stopPropagation()}>
                          {row.firingCount > 0 ? (
                            <button
                              type="button"
                              onClick={() => onSelectApplication(row.ref, "alerts")}
                              className="cursor-pointer"
                              aria-label={`${row.firingCount} firing alerts for ${row.app.name}`}
                            >
                              <StatusPill
                                tone="failed"
                                label={`${row.firingCount} firing`}
                              />
                            </button>
                          ) : row.pendingCount > 0 ? (
                            <button
                              type="button"
                              onClick={() => onSelectApplication(row.ref, "alerts")}
                              className="cursor-pointer"
                              aria-label={`${row.pendingCount} pending alerts for ${row.app.name}`}
                            >
                              <StatusPill
                                tone="degraded"
                                label={`${row.pendingCount} pending`}
                              />
                            </button>
                          ) : (
                            <button
                              type="button"
                              onClick={() => onSelectApplication(row.ref, "alerts")}
                              className="cursor-pointer font-mono text-meta text-muted-foreground hover:text-foreground hover:underline"
                            >
                              {row.alertCount} ok
                            </button>
                          )}
                        </span>

                        <span
                          className="text-right"
                          onClick={(event) => event.stopPropagation()}
                        >
                          <button
                            type="button"
                            onClick={() => onSelectApplication(row.ref, "events")}
                            className="cursor-pointer font-mono text-note tabular-nums text-foreground hover:underline"
                            aria-label={`${row.eventCount} events for ${row.app.name}`}
                          >
                            {row.eventCount}
                          </button>
                        </span>

                        <span
                          className="text-right"
                          onClick={(event) => event.stopPropagation()}
                        >
                          <button
                            type="button"
                            onClick={() => onSelectApplication(row.ref, "health")}
                            className="cursor-pointer font-mono text-note tabular-nums text-steel-700 hover:underline"
                            aria-label={`${row.dashboardCount} dashboards for ${row.app.name}`}
                          >
                            {row.dashboardCount}
                          </button>
                        </span>

                        <span
                          className="flex items-center justify-end"
                          onClick={(event) => event.stopPropagation()}
                        >
                          <MicroButton onClick={() => openPrimaryDashboard(row)}>
                            Metrics ↗
                          </MicroButton>
                        </span>
                      </div>
                    ))}
                </div>
              )
            })}
          </section>
        ) : (
          <section aria-label="Attention queue" className="min-w-[920px]">
            <div
              role="row"
              className="sticky top-0 z-10 grid h-[30px] items-center gap-3 border-b border-rule-strong bg-muted px-5.5 font-mono text-kicker tracking-[0.14em] text-muted-foreground"
              style={{ gridTemplateColumns: QUEUE_GRID }}
            >
              <span>#</span>
              <span className="sr-only">Health</span>
              <span>APPLICATION</span>
              <span>TARGET</span>
              <span>PROJECT</span>
              <span>WHY</span>
              <span>ACTIONS</span>
            </div>

            {filteredRows.map((row, index) => {
              const effectiveTone: StatusTone =
                row.firingCount > 0 ? "failed" : row.healthTone
              const spec = STATUS_TONES[effectiveTone]
              const rank = String(index + 1).padStart(2, "0")
              return (
                <div
                  key={formatApplicationRef(row.ref)}
                  role="row"
                  tabIndex={0}
                  onClick={() => onSelectApplication(row.ref, "overview")}
                  onKeyDown={(event) => {
                    if (event.target !== event.currentTarget) return
                    if (event.key === "Enter" || event.key === " ") {
                      event.preventDefault()
                      onSelectApplication(row.ref, "overview")
                    }
                  }}
                  className={cn(
                    "relative grid h-row cursor-pointer items-center gap-3 border-b border-rule-soft px-5.5 hover:bg-inset focus-visible:bg-inset",
                    index < 3 && effectiveTone !== "healthy" ? spec.fill : "bg-card",
                  )}
                  style={{ gridTemplateColumns: QUEUE_GRID }}
                >
                  <span aria-hidden className={cn("absolute inset-y-0 left-0 w-1", spec.bar)} />
                  <span className="font-mono text-meta tabular-nums text-status-pending-text">
                    {rank}
                  </span>
                  <span>
                    <StatusGlyph tone={effectiveTone} label={row.app.health} />
                  </span>
                  <span className="min-w-0">
                    <span className="block truncate font-cond text-name font-semibold tracking-[0.02em] text-foreground">
                      {row.app.name}
                    </span>
                    <span className="block truncate font-mono text-meta text-neutral-600">
                      {formatApplicationRef(row.ref)}
                    </span>
                  </span>
                  <span className="truncate font-mono text-note text-neutral-800">
                    {row.app.cluster} · {row.app.currentStage}
                  </span>
                  <span className="truncate font-mono text-note text-muted-foreground">
                    {row.app.project}
                  </span>
                  <span
                    title={row.attentionDetail || undefined}
                    className="truncate text-reason text-muted-foreground"
                  >
                    <span className="font-medium text-foreground">{row.attentionReason}</span>
                    {row.attentionDetail ? (
                      <span className="text-neutral-600"> — {row.attentionDetail}</span>
                    ) : null}
                  </span>
                  <span
                    className="flex items-center gap-1.5"
                    onClick={(event) => event.stopPropagation()}
                  >
                    <MicroButton onClick={() => onSelectApplication(row.ref, "alerts")}>
                      Alerts ({row.alertCount})
                    </MicroButton>
                    <MicroButton onClick={() => openPrimaryDashboard(row)}>
                      Metrics ↗
                    </MicroButton>
                  </span>
                </div>
              )
            })}
          </section>
        )}
      </div>
    </div>
  )
}

function InstrumentCell({
  kicker,
  value,
  detail,
  tone,
  onClick,
}: {
  kicker: string
  value: string
  detail: string
  tone: StatusTone
  onClick?: () => void
}) {
  const inner = (
    <div className="flex h-full flex-col justify-between px-3.5 py-2.5 text-left">
      <dt className="flex items-center justify-between gap-2 font-mono text-kicker tracking-[0.14em] text-muted-foreground">
        <span>{kicker}</span>
        <StatusGlyph tone={tone} />
      </dt>
      <dd className="mt-1.5 flex items-baseline justify-between gap-2">
        <span className="font-cond text-title leading-none font-semibold tabular-nums text-foreground">
          {value}
        </span>
        <span className="truncate font-mono text-meta text-muted-foreground">{detail}</span>
      </dd>
    </div>
  )

  if (onClick) {
    return (
      <button
        type="button"
        onClick={onClick}
        className="block w-full cursor-pointer bg-card transition-colors hover:bg-inset"
      >
        {inner}
      </button>
    )
  }
  return <div className="bg-card">{inner}</div>
}

/**
 * Authentic 6-cell Paprika LifecycleStrip matching ui/src/components/fleet/application-table.tsx.
 */
function LifecycleStrip({ phases }: { phases: ApplicationLifecyclePhase[] }) {
  const labels = phases.map((phase) => `${phase.label}: ${phase.state}`)
  return (
    <span
      role="img"
      aria-label={`Lifecycle: ${labels.join(", ")}`}
      className="flex gap-0.5"
    >
      {phases.map((phase) => {
        const tone = phaseTone(phase.state)
        return (
          <span
            key={phase.id}
            title={`${phase.label}: ${phase.state} (${phase.duration}) — ${phase.detail}`}
            className={cn(
              "h-4 w-5 border",
              STATUS_TONES[tone].line,
              STATUS_TONES[tone].fill,
            )}
          />
        )
      })}
    </span>
  )
}

function worstToneOf(rows: readonly EnrichedAppRow[]): StatusTone {
  let worst: StatusTone = "healthy"
  for (const row of rows) {
    const candidate: StatusTone = row.firingCount > 0 ? "failed" : row.healthTone
    if (toneRank(candidate) < toneRank(worst)) worst = candidate
  }
  return worst
}

function mixOf(rows: readonly EnrichedAppRow[]): Array<{ tone: StatusTone; count: number }> {
  const counts = new Map<StatusTone, number>()
  for (const row of rows) {
    const tone: StatusTone = row.firingCount > 0 ? "failed" : row.healthTone
    counts.set(tone, (counts.get(tone) ?? 0) + 1)
  }
  return Array.from(counts.entries())
    .map(([tone, count]) => ({ tone, count }))
    .sort((a, b) => toneRank(a.tone) - toneRank(b.tone))
}

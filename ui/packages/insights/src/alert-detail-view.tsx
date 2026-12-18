"use client"

import { useEffect, useMemo, useState } from "react"
import {
  AlertCircle,
  AlertTriangle,
  ArrowLeft,
  ArrowUpRight,
  Bell,
  BellOff,
  BookOpen,
  Check,
  CheckCircle2,
  Clock,
  Copy,
  FileCode2,
  FlaskConical,
  GitBranch,
  Layers,
  LayoutDashboard,
  Pencil,
  Play,
  RefreshCw,
  Send,
  Sparkles,
} from "lucide-react"
import { GammaButton } from "./gamma/button"
import type { Dashboard, Provider } from "./schema"
import {
  buildApplicationObservabilitySummary,
  createSeededPaprikaApplications,
  eventMatchesApplication,
  formatApplicationRef,
  type ApplicationRef,
  type PaprikaApplicationSummary,
} from "./application-unification"
import {
  isAlertSilenced,
  type AlertChannel,
  type AlertOperator,
  type AlertRule,
  type AlertState,
} from "./alerting"
import { computeRuleRollupStats } from "./alert-grouping"
import {
  buildAlertNotificationPayload,
  type AlertNotificationPreview,
  type AlertRuleTestReport,
} from "./alert-testing"
import { AlertVisualBadge } from "./alert-visual"
import { useWorkspaceOperations } from "./workspace-events-context"
import { computeIncidentFocusWindow, formatFocusWindowShort } from "./incident-focus"
import { TagBadge } from "./tag-badge"
import type { ObservationWindow } from "./time-window"
import "./lazy-style-boundary.css?alert-detail-view"
import styles from "./alert-detail-view.module.css"

const ALL_CHANNELS: AlertChannel[] = ["slack", "pagerduty", "webhook", "email"]

const CHANNEL_LABELS: Record<AlertChannel, string> = {
  slack: "Slack",
  pagerduty: "PagerDuty",
  webhook: "Webhook",
  email: "Email",
}

function formatRelativeTime(iso?: string): string {
  if (!iso) return "—"
  const ms = Date.parse(iso)
  if (!Number.isFinite(ms)) return iso
  const diffMin = Math.round((Date.now() - ms) / 60_000)
  if (diffMin < 1) return "just now"
  if (diffMin < 60) return `${diffMin}m ago`
  const diffHr = Math.round(diffMin / 60)
  if (diffHr < 24) return `${diffHr}h ago`
  return new Date(ms).toLocaleDateString(undefined, { month: "short", day: "numeric" })
}

function stateLabel(state: AlertState): string {
  return state === "normal" ? "Healthy" : state.charAt(0).toUpperCase() + state.slice(1)
}

function phaseToneKey(phase: string): "healthy" | "warning" | "critical" {
  if (phase === "Failed" || phase === "Degraded" || phase === "RolledBack") return "critical"
  if (
    phase === "Progressing" ||
    phase === "Canarying" ||
    phase === "Pending" ||
    phase === "OutOfSync" ||
    phase === "Suspended"
  ) {
    return "warning"
  }
  return "healthy"
}

function DetailSparkline({
  values,
  threshold,
  operator,
  unit,
}: {
  values: number[]
  threshold: number
  operator: AlertOperator
  unit?: string
}) {
  if (values.length < 2) return null
  const width = 620
  const height = 76
  const padX = 4
  const padY = 8
  const all = [...values, threshold]
  const minVal = Math.min(...all)
  const maxVal = Math.max(...all)
  const span = maxVal - minVal || Math.max(Math.abs(threshold) * 0.2, 1)
  const yOf = (v: number) => padY + (1 - (v - minVal) / span) * (height - padY * 2)
  const xOf = (i: number) => padX + (i / Math.max(1, values.length - 1)) * (width - padX * 2)

  const path = values
    .map((v, i) => `${i === 0 ? "M" : "L"}${xOf(i).toFixed(1)},${yOf(v).toFixed(1)}`)
    .join(" ")
  const thresholdY = yOf(threshold)
  const isUpper = operator === ">" || operator === ">="
  const latest = values[values.length - 1]
  const latestBreached =
    operator === ">"
      ? latest > threshold
      : operator === ">="
        ? latest >= threshold
        : operator === "<"
          ? latest < threshold
          : latest <= threshold

  return (
    <div className={styles.sparklineCard}>
      <svg
        viewBox={`0 0 ${width} ${height}`}
        preserveAspectRatio="none"
        className={styles.sparklineSvg}
        role="img"
        aria-label={`Live signal preview against threshold ${operator} ${threshold}${unit ? ` ${unit}` : ""}`}
      >
        <rect
          x={padX}
          y={isUpper ? padY : thresholdY}
          width={width - padX * 2}
          height={Math.max(0, isUpper ? thresholdY - padY : height - padY - thresholdY)}
          className={styles.sparklineBreachZone}
        />
        <line
          x1={padX}
          x2={width - padX}
          y1={thresholdY}
          y2={thresholdY}
          vectorEffect="non-scaling-stroke"
          className={styles.sparklineThreshold}
        />
        <path
          d={path}
          vectorEffect="non-scaling-stroke"
          className={latestBreached ? styles.sparklineLineBreach : styles.sparklineLine}
        />
      </svg>
      <div className={styles.sparklineLegend}>
        <span>
          Threshold: {operator} {threshold}
          {unit ? ` ${unit}` : ""}
        </span>
        <span>
          Latest sample: {Number(latest.toFixed(2))}
          {unit ? ` ${unit}` : ""}
        </span>
      </div>
    </div>
  )
}

export interface AlertDetailViewProps {
  rule: AlertRule
  providers: Provider[]
  dashboards: readonly Dashboard[]
  applicationSummaries?: readonly PaprikaApplicationSummary[]
  initialReport?: AlertRuleTestReport
  onBack: () => void
  onEditRule: (rule: AlertRule) => void
  onOpenYaml: (rule: AlertRule) => void
  onOpenDryRun: (rule: AlertRule) => void
  onOpenApplication?: (ref: ApplicationRef) => void
  onOpenDashboard?: (
    dashboardId: string,
    app?: ApplicationRef,
    options?: {
      window?: ObservationWindow
      extraVariables?: Record<string, string>
      service?: string
    },
  ) => void
}

export function AlertDetailView({
  rule,
  providers,
  dashboards,
  applicationSummaries,
  initialReport,
  onBack,
  onEditRule,
  onOpenYaml,
  onOpenDryRun,
  onOpenApplication,
  onOpenDashboard,
}: AlertDetailViewProps) {
  const {
    events,
    evaluateAlertRule,
    silenceAlertRule,
    testAlertRule,
    saveEvent,
  } = useWorkspaceOperations()

  const [report, setReport] = useState<AlertRuleTestReport | null>(initialReport ?? null)
  const [runningEval, setRunningEval] = useState(false)
  const [checkedSteps, setCheckedSteps] = useState<Record<number, boolean>>({})
  const [copiedRunbook, setCopiedRunbook] = useState(false)
  const [activeChannel, setActiveChannel] = useState<AlertChannel>(rule.channels[0] ?? "slack")
  const [notifyPreview, setNotifyPreview] = useState<AlertNotificationPreview | null>(null)
  const [emittedMarker, setEmittedMarker] = useState(false)
  const [prevRuleSync, setPrevRuleSync] = useState<{ id: string; initialReport?: AlertRuleTestReport | null }>({
    id: rule.id,
    initialReport,
  })

  if (prevRuleSync.id !== rule.id || prevRuleSync.initialReport !== initialReport) {
    setPrevRuleSync({ id: rule.id, initialReport })
    setReport(initialReport ?? null)
    setCheckedSteps({})
    setNotifyPreview(null)
    setEmittedMarker(false)
    setActiveChannel(rule.channels[0] ?? "slack")
  }

  useEffect(() => {
    if (report) return
    let cancelled = false
    void testAlertRule(rule).then((res) => {
      if (!cancelled) setReport(res)
    })
    return () => {
      cancelled = true
    }
  }, [rule.id, report, testAlertRule, rule])

  const silenced = isAlertSilenced(rule) || rule.state === "silenced"
  const effectiveState: AlertState = silenced ? "silenced" : rule.state
  const provider = providers.find((p) => p.id === rule.providerId)
  const rollup = useMemo(() => computeRuleRollupStats(rule), [rule])

  const resolvedAppSummary = useMemo<PaprikaApplicationSummary | undefined>(() => {
    if (!rule.application) return undefined
    const pool =
      applicationSummaries && applicationSummaries.length > 0
        ? applicationSummaries
        : createSeededPaprikaApplications()
    return pool.find(
      (app) =>
        app.namespace === rule.application!.namespace && app.name === rule.application!.name,
    )
  }, [applicationSummaries, rule.application])

  const linkedDashboards = useMemo(() => {
    const bound = rule.application
      ? buildApplicationObservabilitySummary(rule.application, dashboards, [], []).dashboards
      : []
    const items: Array<{
      id: string
      title: string
      widgetCount: number
      isPrimary: boolean
      panelId?: string
      variables: Record<string, string>
    }> = []
    const seen = new Set<string>()

    if (rule.dashboardId) {
      const dash = dashboards.find((d) => d.id === rule.dashboardId)
      const matchingBound = bound.find((b) => b.dashboard.id === rule.dashboardId)
      seen.add(rule.dashboardId)
      items.push({
        id: rule.dashboardId,
        title: dash?.title ?? rule.dashboardId,
        widgetCount: dash?.widgets.length ?? 0,
        isPrimary: true,
        panelId: rule.dashboardPanelId,
        variables: matchingBound?.variables ?? {},
      })
    }

    for (const b of bound) {
      if (seen.has(b.dashboard.id)) continue
      seen.add(b.dashboard.id)
      items.push({
        id: b.dashboard.id,
        title: b.dashboard.title,
        widgetCount: b.dashboard.widgets.length,
        isPrimary: false,
        variables: b.variables,
      })
    }

    return items
  }, [dashboards, rule.application, rule.dashboardId, rule.dashboardPanelId])

  const alertFocusWindow = useMemo(
    () => computeIncidentFocusWindow(rule.firingSince ?? rule.lastEvaluatedAt),
    [rule.firingSince, rule.lastEvaluatedAt],
  )
  const alertFocusLabel = useMemo(() => formatFocusWindowShort(alertFocusWindow), [alertFocusWindow])
  const primaryDashboard = linkedDashboards[0]

  const appRecentEvents = useMemo(() => {
    if (!rule.application) return []
    return events.filter((ev) => eventMatchesApplication(ev, rule.application!)).slice(0, 5)
  }, [events, rule.application])

  const completedStepsCount = useMemo(
    () => Object.values(checkedSteps).filter(Boolean).length,
    [checkedSteps],
  )

  async function handleEvaluateNow() {
    setRunningEval(true)
    try {
      const [, freshReport] = await Promise.all([evaluateAlertRule(rule), testAlertRule(rule)])
      setReport(freshReport)
    } finally {
      setRunningEval(false)
    }
  }

  function handleCopyRunbookUrl() {
    if (!rule.runbookUrl || typeof navigator === "undefined" || !navigator.clipboard) return
    void navigator.clipboard.writeText(rule.runbookUrl)
    setCopiedRunbook(true)
    window.setTimeout(() => setCopiedRunbook(false), 1500)
  }

  async function handleEmitChartMarker() {
    await saveEvent({
      title: `Alert marker: ${rule.name}`,
      description: `Manually annotated from Alert Detail (${rule.operator} ${rule.threshold}${rule.unit ? ` ${rule.unit}` : ""}).`,
      category: "alert",
      severity: rule.severity,
      timestamp: new Date().toISOString(),
      application: rule.application,
      dashboardId: rule.dashboardId,
      service: rule.service,
      tags: ["alert-detail", rule.severity, ...(rule.tags ?? [])],
      source: "alert",
    })
    setEmittedMarker(true)
  }

  const unhealthyResources = useMemo(
    () =>
      (resolvedAppSummary?.resources ?? []).filter(
        (res) => res.health !== "Healthy" || res.syncStatus !== "Synced",
      ),
    [resolvedAppSummary],
  )

  return (
    <section className={styles.page} aria-label={`Alert details for ${rule.name}`}>
      <div className={styles.topBar}>
        <div className={styles.breadcrumbRow}>
          <GammaButton size="sm" variant="quiet" onClick={onBack}>
            <ArrowLeft size={13} aria-hidden="true" />
            All alert rules
          </GammaButton>
          <span className={styles.breadcrumbSep} aria-hidden="true">
            /
          </span>
          <span className={styles.ruleIdCode}>{rule.id}</span>
        </div>

        <div className={styles.heroActions}>
          {primaryDashboard && onOpenDashboard && (
            <GammaButton
              size="sm"
              variant="primary"
              title={`Open ${primaryDashboard.title} focused on ${alertFocusLabel ?? "alert window"}`}
              onClick={() =>
                onOpenDashboard(primaryDashboard.id, rule.application, {
                  window: alertFocusWindow,
                  service: rule.service,
                })
              }
            >
              <LayoutDashboard size={13} aria-hidden="true" />
              Focus {primaryDashboard.title}
              <ArrowUpRight size={12} aria-hidden="true" />
            </GammaButton>
          )}
          {rule.application && onOpenApplication && (
            <GammaButton
              size="sm"
              variant="secondary"
              onClick={() => onOpenApplication(rule.application!)}
            >
              <Layers size={13} aria-hidden="true" />
              {rule.application.name}
              <ArrowUpRight size={12} aria-hidden="true" />
            </GammaButton>
          )}
          <GammaButton
            size="sm"
            variant="secondary"
            disabled={runningEval}
            onClick={() => void handleEvaluateNow()}
          >
            <Play size={13} aria-hidden="true" />
            {runningEval ? "Evaluating…" : "Evaluate now"}
          </GammaButton>
          <GammaButton
            size="sm"
            variant="secondary"
            onClick={() => void silenceAlertRule(rule.id, silenced ? null : 60)}
          >
            {silenced ? <Bell size={13} aria-hidden="true" /> : <BellOff size={13} aria-hidden="true" />}
            {silenced ? "Unsilence" : "Silence 1h"}
          </GammaButton>
          <GammaButton size="sm" variant="quiet" onClick={() => onOpenDryRun(rule)}>
            <FlaskConical size={13} aria-hidden="true" />
            Dry-run
          </GammaButton>
          <GammaButton size="sm" variant="quiet" onClick={() => onOpenYaml(rule)}>
            <FileCode2 size={13} aria-hidden="true" />
            Edit YAML
          </GammaButton>
          <GammaButton size="sm" variant="secondary" onClick={() => onEditRule(rule)}>
            <Pencil size={13} aria-hidden="true" />
            Edit rule
          </GammaButton>
        </div>
      </div>

      {/* Hero Identity & Summary Strip */}
      <div className={styles.heroCard} data-state={effectiveState}>
        <div className={styles.heroTop}>
          <div className={styles.heroIdentity}>
            <AlertVisualBadge
              visual={rule.visual}
              severity={rule.severity}
              state={effectiveState}
              size="lg"
            />
            <div className={styles.heroTitles}>
              <div className={styles.heroHeadingLine}>
                <h1>{rule.name}</h1>
                <span className={styles.stateIndicator} data-state={effectiveState}>
                  {effectiveState === "firing" ? (
                    <AlertCircle size={13} aria-hidden="true" />
                  ) : effectiveState === "pending" ? (
                    <AlertTriangle size={13} aria-hidden="true" />
                  ) : effectiveState === "silenced" ? (
                    <BellOff size={13} aria-hidden="true" />
                  ) : (
                    <CheckCircle2 size={13} aria-hidden="true" />
                  )}
                  {stateLabel(effectiveState)}
                </span>
              </div>
              <div className={styles.heroSubline}>
                <span style={{ textTransform: "capitalize" }}>{rule.severity} severity</span>
                <span aria-hidden="true">·</span>
                <span>{provider?.name ?? rule.providerId}</span>
                {rule.owner && (
                  <>
                    <span aria-hidden="true">·</span>
                    <span>owner: {rule.owner}</span>
                  </>
                )}
                {rule.firingSince && effectiveState === "firing" && (
                  <>
                    <span aria-hidden="true">·</span>
                    <span>firing since {formatRelativeTime(rule.firingSince)}</span>
                  </>
                )}
              </div>
              {rule.tags && rule.tags.length > 0 && (
                <div className={styles.tagRow} aria-label="Alert tags">
                  {rule.tags.map((tag) => (
                    <TagBadge key={tag} tag={tag} size="sm" showDot />
                  ))}
                </div>
              )}
            </div>
          </div>
        </div>

        <div className={styles.summaryStrip}>
          <div className={styles.summaryCell}>
            <span className={styles.summaryLabel}>Observed vs threshold</span>
            <span
              className={styles.summaryValue}
              data-tone={
                effectiveState === "firing"
                  ? "critical"
                  : effectiveState === "pending"
                    ? "warning"
                    : "healthy"
              }
            >
              {rule.lastValue !== undefined
                ? `${rule.lastValue}${rule.unit ? ` ${rule.unit}` : ""}`
                : "—"}
            </span>
            <span className={styles.summarySub}>
              Rule: {rule.operator} {rule.threshold}
              {rule.unit ? ` ${rule.unit}` : ""} · for {rule.forMinutes}m
            </span>
          </div>

          <div className={styles.summaryCell}>
            <span className={styles.summaryLabel}>Repeated alert rollup</span>
            <span className={styles.summaryValue}>
              {rollup.totalOccurrences} occurrence{rollup.totalOccurrences === 1 ? "" : "s"}
            </span>
            <span className={styles.summarySub}>
              {rollup.activeInstances} active instance{rollup.activeInstances === 1 ? "" : "s"} ·{" "}
              {rollup.suppressedDuplicates} suppressed
            </span>
          </div>

          <div className={styles.summaryCell}>
            <span className={styles.summaryLabel}>History &amp; evaluation</span>
            <span className={styles.summaryValue}>
              {(rule.history ?? []).length} transitions
            </span>
            <span className={styles.summarySub}>
              Last evaluated {formatRelativeTime(rule.lastEvaluatedAt)}
            </span>
          </div>

          <div className={styles.summaryCell}>
            <span className={styles.summaryLabel}>Linked application</span>
            <span
              className={styles.summaryValue}
              data-tone={resolvedAppSummary ? phaseToneKey(resolvedAppSummary.health) : undefined}
            >
              {rule.application ? formatApplicationRef(rule.application) : "Workspace-level"}
            </span>
            <span className={styles.summarySub}>
              {resolvedAppSummary
                ? `${resolvedAppSummary.health} · ${resolvedAppSummary.sync} · ${resolvedAppSummary.releaseRef}`
                : `${linkedDashboards.length} linked dashboard${linkedDashboards.length === 1 ? "" : "s"}`}
            </span>
          </div>
        </div>
      </div>

      {/* Main 2-column detail grid */}
      <div className={styles.detailGrid}>
        <div className={styles.mainColumn}>
          {/* 1. Metadata, Description, Query & Live Signal */}
          <article className={styles.panel}>
            <header className={styles.panelHead}>
              <div className={styles.panelHeadTitle}>
                <h2>Alert metadata &amp; live evaluation</h2>
              </div>
              <GammaButton
                size="sm"
                variant="quiet"
                disabled={runningEval}
                onClick={() => void handleEvaluateNow()}
              >
                <RefreshCw size={12} aria-hidden="true" />
                Re-run query
              </GammaButton>
            </header>
            <div className={styles.panelBody}>
              <p className={styles.descriptionText}>
                {rule.description ||
                  `Evaluates ${rule.kind} telemetry on ${provider?.name ?? rule.providerId} against threshold ${rule.operator} ${rule.threshold}${rule.unit ? ` ${rule.unit}` : ""}.`}
              </p>

              <div className={styles.metaGrid}>
                <div className={styles.metaItem}>
                  <span className={styles.metaKey}>Data source</span>
                  <span className={styles.metaVal}>{provider?.name ?? rule.providerId}</span>
                </div>
                <div className={styles.metaItem}>
                  <span className={styles.metaKey}>Owner / Team</span>
                  <span className={styles.metaVal}>{rule.owner || rule.labels.team || "unassigned"}</span>
                </div>
                <div className={styles.metaItem}>
                  <span className={styles.metaKey}>Group / Rollup by</span>
                  <span className={styles.metaVal}>
                    {rule.grouping?.groupBy.length
                      ? rule.grouping.groupBy.join(", ")
                      : "service"}
                  </span>
                </div>
                <div className={styles.metaItem}>
                  <span className={styles.metaKey}>Deduplication</span>
                  <span className={styles.metaVal}>
                    {rule.grouping?.deduplicate !== false
                      ? `On · repeat ${rule.grouping?.repeatIntervalMinutes ?? 60}m`
                      : "Off"}
                  </span>
                </div>
              </div>

              <pre className={styles.queryCode}>{rule.query}</pre>

              {report && report.sparklineValues.length >= 2 && (
                <DetailSparkline
                  values={report.sparklineValues}
                  threshold={rule.threshold}
                  operator={rule.operator}
                  unit={rule.unit}
                />
              )}
            </div>
          </article>

          {/* 2. Repeated Occurrences & Rollup Breakdown */}
          <article className={styles.panel}>
            <header className={styles.panelHead}>
              <div className={styles.panelHeadTitle}>
                <h2>Repeated alert occurrences &amp; rollup</h2>
              </div>
              <span className={styles.panelMeta}>
                {rollup.totalOccurrences} triggers collapsed · {rollup.suppressedDuplicates} duplicates suppressed
              </span>
            </header>
            {(rule.occurrences ?? []).length === 0 ? (
              <div className={styles.panelBody}>
                <p className={styles.mutedText}>
                  No repeated sub-instances recorded yet. Grouping policy ({rule.grouping?.groupBy.join(", ") || "service"}) will collapse repeated triggers here automatically.
                </p>
              </div>
            ) : (
              <div className={styles.dataTableWrap}>
                <table className={styles.dataTable}>
                  <thead>
                    <tr>
                      <th>Instance / Series</th>
                      <th>Group labels</th>
                      <th>State</th>
                      <th className={styles.numCol}>Peak</th>
                      <th className={styles.numCol}>Repeats</th>
                      <th className={styles.numCol}>Suppressed</th>
                      <th className={styles.numCol}>Last seen</th>
                      {primaryDashboard && onOpenDashboard && <th className={styles.numCol}>Drilldown</th>}
                    </tr>
                  </thead>
                  <tbody>
                    {(rule.occurrences ?? []).map((occ) => (
                      <tr key={occ.id}>
                        <td className={styles.monoCell}>{occ.instance}</td>
                        <td className={styles.mutedText}>
                          {Object.entries(occ.labels)
                            .map(([k, v]) => `${k}=${v}`)
                            .join(" · ")}
                        </td>
                        <td>
                          <span className={styles.stateIndicator} data-state={occ.state}>
                            {stateLabel(occ.state)}
                          </span>
                        </td>
                        <td className={styles.numCol}>
                          {occ.value}
                          {rule.unit ? ` ${rule.unit}` : ""}
                        </td>
                        <td className={styles.numCol}>{occ.count}×</td>
                        <td className={styles.numCol}>
                          {occ.suppressedCount ?? Math.max(0, occ.count - 1)}
                        </td>
                        <td className={styles.numCol}>{formatRelativeTime(occ.lastSeenAt)}</td>
                        {primaryDashboard && onOpenDashboard && (
                          <td className={styles.numCol}>
                            <GammaButton
                              size="sm"
                              variant="quiet"
                              title={`Focus ${primaryDashboard.title} on ${occ.instance}`}
                              onClick={() =>
                                onOpenDashboard(primaryDashboard.id, rule.application, {
                                  window: computeIncidentFocusWindow(occ.lastSeenAt),
                                  extraVariables: { ...occ.labels, instance: occ.instance },
                                  service: occ.labels.service ?? rule.service,
                                })
                              }
                            >
                              Focus <ArrowUpRight size={11} aria-hidden="true" />
                            </GammaButton>
                          </td>
                        )}
                      </tr>
                    ))}
                  </tbody>
                </table>
              </div>
            )}
          </article>

          {/* 3. Alert State Transition History */}
          <article className={styles.panel}>
            <header className={styles.panelHead}>
              <div className={styles.panelHeadTitle}>
                <Clock size={14} aria-hidden="true" />
                <h2>Alert history</h2>
              </div>
              <span className={styles.panelMeta}>
                {(rule.history ?? []).length} recorded transition{(rule.history ?? []).length === 1 ? "" : "s"}
              </span>
            </header>
            {(rule.history ?? []).length === 0 ? (
              <div className={styles.panelBody}>
                <p className={styles.mutedText}>
                  No state transitions recorded yet. Run an evaluation or silence the rule to log history.
                </p>
              </div>
            ) : (
              <ul className={styles.historyList}>
                {(rule.history ?? []).map((entry) => {
                  const startMs = Date.parse(entry.timestamp)
                  const endIso =
                    Number.isFinite(startMs) && entry.durationMinutes
                      ? new Date(startMs + entry.durationMinutes * 60_000).toISOString()
                      : undefined
                  const entryWindow = computeIncidentFocusWindow(entry.timestamp, endIso)
                  return (
                    <li key={entry.id} className={styles.historyItem}>
                      <span className={styles.historyDot} data-state={entry.toState} aria-hidden="true" />
                      <div className={styles.historyBody}>
                        <div className={styles.historyTitle}>
                          <span className={styles.stateIndicator} data-state={entry.toState}>
                            {stateLabel(entry.fromState)} → {stateLabel(entry.toState)}
                          </span>
                          {entry.value !== undefined && (
                            <span className={styles.panelMeta}>
                              {entry.value}
                              {rule.unit ? ` ${rule.unit}` : ""}
                            </span>
                          )}
                          {entry.durationMinutes !== undefined && (
                            <span className={styles.panelMeta}>
                              duration {entry.durationMinutes}m
                            </span>
                          )}
                        </div>
                        <p className={styles.historySummary}>{entry.summary}</p>
                      </div>
                      <div className={styles.historyTime}>
                        <div>{formatRelativeTime(entry.timestamp)}</div>
                        {entry.actor && <div>{entry.actor}</div>}
                        {primaryDashboard && onOpenDashboard && entryWindow && (
                          <GammaButton
                            size="sm"
                            variant="quiet"
                            title={`Focus ${primaryDashboard.title} on ${formatFocusWindowShort(entryWindow) ?? "transition"}`}
                            onClick={() =>
                              onOpenDashboard(primaryDashboard.id, rule.application, {
                                window: entryWindow,
                                service: rule.service,
                              })
                            }
                          >
                            Focus <ArrowUpRight size={11} aria-hidden="true" />
                          </GammaButton>
                        )}
                      </div>
                    </li>
                  )
                })}
              </ul>
            )}
          </article>

          {/* 4. Linked Paprika Application Context & Deployments */}
          {rule.application && (
            <article className={styles.panel}>
              <header className={styles.panelHead}>
                <div className={styles.panelHeadTitle}>
                  <Layers size={14} aria-hidden="true" />
                  <h2>Application details &amp; deployments · {formatApplicationRef(rule.application)}</h2>
                </div>
                {onOpenApplication && (
                  <GammaButton
                    size="sm"
                    variant="secondary"
                    onClick={() => onOpenApplication(rule.application!)}
                  >
                    Open application
                    <ArrowUpRight size={12} aria-hidden="true" />
                  </GammaButton>
                )}
              </header>

              {resolvedAppSummary ? (
                <div className={styles.panelBody}>
                  <div className={styles.metaGrid}>
                    <div className={styles.metaItem}>
                      <span className={styles.metaKey}>Health / Sync</span>
                      <span className={styles.metaVal}>
                        {resolvedAppSummary.health} · {resolvedAppSummary.sync}
                      </span>
                    </div>
                    <div className={styles.metaItem}>
                      <span className={styles.metaKey}>Active Release</span>
                      <span className={styles.metaVal}>
                        {resolvedAppSummary.releaseRef} ({resolvedAppSummary.revision})
                      </span>
                    </div>
                    <div className={styles.metaItem}>
                      <span className={styles.metaKey}>Cluster / Stage</span>
                      <span className={styles.metaVal}>
                        {resolvedAppSummary.cluster} · {resolvedAppSummary.currentStage}
                      </span>
                    </div>
                    <div className={styles.metaItem}>
                      <span className={styles.metaKey}>30d SLO</span>
                      <span className={styles.metaVal}>
                        {resolvedAppSummary.sloActual.toFixed(2)}% / {resolvedAppSummary.sloTarget.toFixed(2)}%
                      </span>
                    </div>
                  </div>

                  {/* 6-step Delivery Pipeline */}
                  <div className={styles.subSectionLabel}>Delivery pipeline</div>
                  <div className={styles.lifecycleStrip}>
                    {resolvedAppSummary.lifecycle.map((step) => (
                      <div key={step.id} className={styles.lifecycleStep}>
                        <span className={styles.lifecycleLabel}>{step.label}</span>
                        <span
                          className={styles.lifecycleState}
                          data-tone={phaseToneKey(step.state)}
                        >
                          {step.state} · {step.duration}
                        </span>
                      </div>
                    ))}
                  </div>

                  {/* Recent Deployments / Releases */}
                  <div className={styles.subSectionLabel}>
                    Recent deployments &amp; releases ({resolvedAppSummary.releases.length})
                  </div>
                  <div className={styles.dataTableWrap}>
                    <table className={styles.dataTable}>
                      <thead>
                        <tr>
                          <th>Release</th>
                          <th>Phase</th>
                          <th>Pipeline</th>
                          <th>Target</th>
                          <th className={styles.numCol}>Policies</th>
                          <th className={styles.numCol}>Deployed</th>
                        </tr>
                      </thead>
                      <tbody>
                        {resolvedAppSummary.releases.map((rel) => (
                          <tr key={rel.name}>
                            <td>
                              <div className={styles.monoCell} style={{ fontWeight: 600 }}>
                                <GitBranch size={11} style={{ display: "inline", marginRight: 4 }} aria-hidden="true" />
                                {rel.name} · {rel.revision}
                              </div>
                              <div className={styles.mutedText}>{rel.summary}</div>
                            </td>
                            <td>
                              <span
                                className={styles.lifecycleState}
                                data-tone={phaseToneKey(rel.phase)}
                              >
                                {rel.phase}
                              </span>
                            </td>
                            <td className={styles.monoCell}>{rel.pipeline}</td>
                            <td className={styles.monoCell}>{rel.target}</td>
                            <td className={styles.numCol}>
                              {rel.policiesPassed}/{rel.policiesTotal}
                            </td>
                            <td className={styles.numCol}>{formatRelativeTime(rel.createdAt)}</td>
                          </tr>
                        ))}
                      </tbody>
                    </table>
                  </div>

                  {unhealthyResources.length > 0 && (
                    <>
                      <div className={styles.subSectionLabel}>
                        Degraded or drifted resources ({unhealthyResources.length})
                      </div>
                      <ul className={styles.appEventList}>
                        {unhealthyResources.map((res) => (
                          <li key={`${res.kind}/${res.name}`} className={styles.appEventRow}>
                            <span>
                              <strong className={styles.monoCell}>
                                {res.kind}/{res.name}
                              </strong>{" "}
                              <span className={styles.mutedText}>— {res.message || res.health}</span>
                            </span>
                            <span
                              className={styles.lifecycleState}
                              data-tone={phaseToneKey(res.health)}
                            >
                              {res.health} · {res.syncStatus}
                            </span>
                          </li>
                        ))}
                      </ul>
                    </>
                  )}

                  {appRecentEvents.length > 0 && (
                    <>
                      <div className={styles.subSectionLabel}>
                        Correlated application events ({appRecentEvents.length})
                      </div>
                      <ul className={styles.appEventList}>
                        {appRecentEvents.map((ev) => {
                          const targetDashId = ev.dashboardId ?? primaryDashboard?.id
                          const evWindow = computeIncidentFocusWindow(ev.timestamp, ev.endTimestamp)
                          return (
                            <li key={ev.id} className={styles.appEventRow}>
                              <div style={{ display: "flex", flexDirection: "column", gap: 4, minWidth: 0 }}>
                                <span>
                                  <strong>{ev.title}</strong>{" "}
                                  <span className={styles.mutedText}>({ev.category})</span>
                                </span>
                                {ev.tags.length > 0 && (
                                  <div style={{ display: "flex", flexWrap: "wrap", gap: 4 }}>
                                    {ev.tags.slice(0, 4).map((tag) => (
                                      <TagBadge key={tag} tag={tag} size="xs" />
                                    ))}
                                  </div>
                                )}
                              </div>
                              <div style={{ display: "flex", alignItems: "center", gap: 6, flexShrink: 0 }}>
                                <span className={styles.panelMeta}>
                                  {formatRelativeTime(ev.timestamp)}
                                </span>
                                {targetDashId && onOpenDashboard && (
                                  <GammaButton
                                    size="sm"
                                    variant="quiet"
                                    title={`Focus dashboard on ${ev.title}`}
                                    onClick={() =>
                                      onOpenDashboard(targetDashId, ev.application ?? rule.application, {
                                        window: evWindow,
                                        service: ev.service ?? rule.service,
                                      })
                                    }
                                  >
                                    Focus <ArrowUpRight size={11} aria-hidden="true" />
                                  </GammaButton>
                                )}
                              </div>
                            </li>
                          )
                        })}
                      </ul>
                    </>
                  )}
                </div>
              ) : (
                <div className={styles.panelBody}>
                  <p className={styles.mutedText}>
                    Bound to {formatApplicationRef(rule.application)}. Open the application page to inspect live cluster releases.
                  </p>
                </div>
              )}
            </article>
          )}
        </div>

        {/* Right Rail: Runbook, Linked Dashboards, Notification Routing */}
        <aside className={styles.railColumn} aria-label="Runbook, linked dashboards, and routing">
          {/* 1. Runbook & Remediation */}
          <article className={styles.panel}>
            <header className={styles.panelHead}>
              <div className={styles.panelHeadTitle}>
                <BookOpen size={14} aria-hidden="true" />
                <h2>Runbook &amp; triage steps</h2>
              </div>
              {rule.runbookSteps && rule.runbookSteps.length > 0 && (
                <span className={styles.panelMeta}>
                  {completedStepsCount}/{rule.runbookSteps.length} done
                </span>
              )}
            </header>
            <div className={styles.panelBody}>
              {rule.runbookUrl ? (
                <div className={styles.runbookLinkRow}>
                  <a
                    href={rule.runbookUrl}
                    target="_blank"
                    rel="noreferrer"
                    className={styles.runbookUrl}
                    title={rule.runbookUrl}
                  >
                    {rule.runbookUrl}
                  </a>
                  <GammaButton size="sm" variant="quiet" onClick={handleCopyRunbookUrl}>
                    {copiedRunbook ? <Check size={12} /> : <Copy size={12} />}
                    {copiedRunbook ? "Copied" : "Copy"}
                  </GammaButton>
                </div>
              ) : (
                <p className={styles.mutedText}>
                  No external runbook URL attached. Add <code>spec.runbook.url</code> in YAML or Edit rule.
                </p>
              )}

              {rule.runbookSteps && rule.runbookSteps.length > 0 ? (
                <ol className={styles.checklist}>
                  {rule.runbookSteps.map((step, idx) => {
                    const checked = Boolean(checkedSteps[idx])
                    return (
                      <li key={`${idx}-${step.slice(0, 16)}`}>
                        <label className={styles.checklistItem} data-checked={checked}>
                          <input
                            type="checkbox"
                            checked={checked}
                            onChange={(e) =>
                              setCheckedSteps((prev) => ({
                                ...prev,
                                [idx]: e.target.checked,
                              }))
                            }
                          />
                          <span>
                            <strong>{idx + 1}.</strong> {step}
                          </span>
                        </label>
                      </li>
                    )
                  })}
                </ol>
              ) : (
                <p className={styles.mutedText}>
                  No remediation checklist configured for this rule yet.
                </p>
              )}
            </div>
          </article>

          {/* 2. Linked Dashboards */}
          <article className={styles.panel}>
            <header className={styles.panelHead}>
              <div className={styles.panelHeadTitle}>
                <LayoutDashboard size={14} aria-hidden="true" />
                <h2>Linked dashboards</h2>
              </div>
              <span className={styles.panelMeta}>{linkedDashboards.length} bound</span>
            </header>
            <div className={styles.panelBody}>
              {linkedDashboards.length === 0 ? (
                <p className={styles.mutedText}>
                  No Insights dashboard linked yet. Set <code>spec.links.dashboard</code> to bind a triage board.
                </p>
              ) : (
                <div className={styles.dashboardList}>
                  {linkedDashboards.map((board) => (
                    <button
                      key={board.id}
                      type="button"
                      className={styles.dashboardRow}
                      data-primary={board.isPrimary}
                      onClick={() =>
                        onOpenDashboard?.(board.id, rule.application, {
                          window: alertFocusWindow,
                          service: rule.service,
                        })
                      }
                    >
                      <div style={{ minWidth: 0 }}>
                        <div className={styles.dashboardRowTitle}>
                          <span>{board.title}</span>
                          {board.isPrimary && (
                            <span className={styles.panelMeta}>· primary</span>
                          )}
                        </div>
                        <div className={styles.dashboardRowSub}>
                          {board.widgetCount} panels
                          {board.panelId ? ` · #${board.panelId}` : ""}
                          {Object.keys(board.variables).length > 0
                            ? ` · ${Object.entries(board.variables)
                                .map(([k, v]) => `${k}=${v}`)
                                .join(", ")}`
                            : ""}
                          {alertFocusLabel ? ` · focus ${alertFocusLabel}` : ""}
                        </div>
                      </div>
                      <ArrowUpRight size={14} aria-hidden="true" style={{ flexShrink: 0 }} />
                    </button>
                  ))}
                </div>
              )}
            </div>
          </article>

          {/* 3. Notification Routing & Test */}
          <article className={styles.panel}>
            <header className={styles.panelHead}>
              <div className={styles.panelHeadTitle}>
                <Sparkles size={14} aria-hidden="true" />
                <h2>Routing &amp; test delivery</h2>
              </div>
              <span className={styles.panelMeta}>
                overlay: {rule.emitChartEvents ? "on" : "off"}
              </span>
            </header>
            <div className={styles.panelBody}>
              <div className={styles.mutedText}>
                Active routes: <strong>{rule.channels.map((c) => CHANNEL_LABELS[c]).join(", ")}</strong>
              </div>
              <div className={styles.notifyChannelRow} role="group" aria-label="Test notification channel">
                {ALL_CHANNELS.map((ch) => (
                  <button
                    key={ch}
                    type="button"
                    className={styles.notifyChannelBtn}
                    data-active={activeChannel === ch}
                    onClick={() => setActiveChannel(ch)}
                  >
                    {CHANNEL_LABELS[ch]}
                  </button>
                ))}
              </div>
              <div className={styles.heroActions}>
                <GammaButton
                  size="sm"
                  variant="primary"
                  onClick={() => setNotifyPreview(buildAlertNotificationPayload(rule, activeChannel))}
                >
                  <Send size={12} aria-hidden="true" />
                  Test {CHANNEL_LABELS[activeChannel]}
                </GammaButton>
                <GammaButton
                  size="sm"
                  variant="secondary"
                  onClick={() => void handleEmitChartMarker()}
                >
                  {emittedMarker ? "Chart marker emitted" : "Emit chart marker"}
                </GammaButton>
              </div>
              {notifyPreview && (
                <pre className={styles.notifyCode}>
                  <code>{JSON.stringify(notifyPreview.payload, null, 2)}</code>
                </pre>
              )}
            </div>
          </article>
        </aside>
      </div>
    </section>
  )
}

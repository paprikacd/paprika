"use client"

import { useEffect, useMemo, useState, type FormEvent } from "react"
import {
  AlertCircle,
  AlertTriangle,
  ArrowUpRight,
  Bell,
  BellOff,
  BookOpen,
  Check,
  CheckCircle2,
  ChevronDown,
  ChevronRight,
  ChevronUp,
  Copy,
  FileCode2,
  FlaskConical,
  Layers,
  LayoutDashboard,
  Pencil,
  Play,
  Plus,
  RefreshCw,
  Search,
  Send,
  Tag,
  Trash2,
} from "lucide-react"
import { GammaButton } from "./gamma/button"
import type { Dashboard, Provider } from "./schema"
import { useWorkspaceOperations } from "./workspace-events-context"
import {
  alertRuleMatchesApplication,
  formatApplicationRef,
  parseApplicationRef,
  type ApplicationRef,
  type PaprikaApplicationSummary,
} from "./application-unification"
import {
  ALERT_ICON_NAMES,
  isAlertSilenced,
  validateAlertRuleDraft,
  type AlertChannel,
  type AlertIconName,
  type AlertOperator,
  type AlertRule,
  type AlertSeverity,
  type AlertState,
  type AlertVisualConfig,
} from "./alerting"
import {
  collectAlertTagCounts,
  computeFleetRollupSummary,
  computeRuleRollupStats,
  groupAlertRules,
  type AlertGroupByMode,
} from "./alert-grouping"
import {
  buildAlertNotificationPayload,
  buildDryRunFromRule,
  type AlertNotificationPreview,
  type AlertRuleTestReport,
} from "./alert-testing"
import { RuleDryRunView } from "./rule-dryrun-view"
import {
  createAlertYamlTemplate,
  parseAlertRulesFromYaml,
  serializeAlertRulesToYaml,
  serializeAlertRuleToYaml,
} from "./alert-yaml"
import {
  ALERT_EMOJI_PRESETS,
  ALERT_ICON_LABELS,
  AlertVisualBadge,
} from "./alert-visual"
import { AlertDetailView } from "./alert-detail-view"
import { computeIncidentFocusWindow } from "./incident-focus"
import { TagBadge } from "./tag-badge"
import type { ObservationWindow } from "./time-window"
import "./lazy-style-boundary.css?alerting-view"
import styles from "./alerting-view.module.css"

const ALL_CHANNELS: AlertChannel[] = ["slack", "pagerduty", "webhook", "email"]

const CHANNEL_LABELS: Record<AlertChannel, string> = {
  slack: "Slack",
  pagerduty: "PagerDuty",
  webhook: "Webhook",
  email: "Email",
}

const GROUP_MODE_OPTIONS: Array<{ id: AlertGroupByMode; label: string }> = [
  { id: "none", label: "Flat" },
  { id: "application", label: "By Application" },
  { id: "severity", label: "By Severity" },
  { id: "team", label: "By Team" },
  { id: "tag", label: "By Tag" },
]

function ThresholdSparkline({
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
  if (values.length < 2) {
    return (
      <div className={styles.sparklineEmpty}>
        Not enough time-series points for sparkline preview.
      </div>
    )
  }
  const width = 560
  const height = 68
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
    <div className={styles.sparklineWrap}>
      <svg
        viewBox={`0 0 ${width} ${height}`}
        preserveAspectRatio="none"
        className={styles.sparklineSvg}
        role="img"
        aria-label={`Evaluation sparkline with threshold ${operator} ${threshold}${unit ? ` ${unit}` : ""}`}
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
          Latest: {Number(latest.toFixed(2))}
          {unit ? ` ${unit}` : ""}
        </span>
      </div>
    </div>
  )
}

function EvaluationReportBlock({
  report,
  operator,
  threshold,
  unit,
}: {
  report: AlertRuleTestReport
  operator: AlertOperator
  threshold: number
  unit?: string
}) {
  return (
    <div className={styles.evalBlock} data-breached={report.outcome.breached}>
      <div className={styles.evalHead}>
        <span className={styles.evalStatus} data-state={report.error ? "error" : report.outcome.state}>
          {report.error ? (
            <AlertCircle size={13} aria-hidden="true" />
          ) : report.outcome.breached ? (
            <AlertTriangle size={13} aria-hidden="true" />
          ) : (
            <CheckCircle2 size={13} aria-hidden="true" />
          )}
          {report.error ? "Query failed" : report.outcome.summary}
        </span>
        <span className={styles.evalMeta}>
          {report.seriesBreakdown.length} series · {report.durationMs} ms
        </span>
      </div>

      {report.error ? (
        <p className={styles.errorBox}>{report.error}</p>
      ) : (
        <>
          {report.sparklineValues.length >= 2 && (
            <ThresholdSparkline
              values={report.sparklineValues}
              threshold={threshold}
              operator={operator}
              unit={unit}
            />
          )}
          {report.seriesBreakdown.length > 0 && (
            <table className={styles.breakdownTable}>
              <thead>
                <tr>
                  <th>Series</th>
                  <th className={styles.numCol}>Observed</th>
                  <th className={styles.numCol}>Delta</th>
                  <th>Status</th>
                </tr>
              </thead>
              <tbody>
                {report.seriesBreakdown.map((entry) => (
                  <tr key={entry.name} data-breached={entry.breached}>
                    <td className={styles.seriesNameCell}>{entry.name}</td>
                    <td className={styles.numCol}>
                      {entry.value}
                      {unit ? ` ${unit}` : ""}
                    </td>
                    <td className={styles.numCol}>
                      {entry.deltaFromThreshold >= 0 ? "+" : ""}
                      {entry.deltaFromThreshold}
                      {entry.headroomPct !== null ? ` (${entry.headroomPct >= 0 ? "+" : ""}${entry.headroomPct}%)` : ""}
                    </td>
                    <td>
                      <span className={styles.inlineState} data-state={entry.breached ? "firing" : "normal"}>
                        {entry.breached ? "Breached" : "OK"}
                      </span>
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          )}
        </>
      )}
    </div>
  )
}

export interface AlertingViewProps {
  providers: Provider[]
  applications?: readonly ApplicationRef[]
  applicationSummaries?: readonly PaprikaApplicationSummary[]
  dashboards?: readonly Dashboard[]
  initialApplicationFilter?: ApplicationRef | null
  initialSelectedAlertId?: string | null
  onSelectedAlertChange?: (alertId: string | null) => void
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
  onClose?: () => void
}

export function AlertingView({
  providers,
  applications = [],
  applicationSummaries,
  dashboards = [],
  initialApplicationFilter,
  initialSelectedAlertId,
  onSelectedAlertChange,
  onOpenApplication,
  onOpenDashboard,
}: AlertingViewProps) {
  const {
    alertRules,
    saveAlertRule,
    deleteAlertRule,
    silenceAlertRule,
    evaluateAlertRule,
    testAlertRule,
    evaluateAllAlertRules,
    saveEvent,
  } = useWorkspaceOperations()

  const [selectedRuleId, setSelectedRuleId] = useState<string | null>(
    () => initialSelectedAlertId ?? null,
  )
  const [prevInitialSelectedAlertId, setPrevInitialSelectedAlertId] = useState(initialSelectedAlertId)
  if (initialSelectedAlertId !== prevInitialSelectedAlertId) {
    setPrevInitialSelectedAlertId(initialSelectedAlertId)
    setSelectedRuleId(initialSelectedAlertId ?? null)
  }
  useEffect(() => {
    onSelectedAlertChange?.(selectedRuleId)
  }, [selectedRuleId, onSelectedAlertChange])
  const [tab, setTab] = useState<"rules" | "yaml" | "dryrun">("rules")
  const [creating, setCreating] = useState(false)
  const [editingRuleId, setEditingRuleId] = useState<string | null>(null)
  const [yamlScope, setYamlScope] = useState<"all" | "single" | "template">("all")
  const [yamlSelectedRuleId, setYamlSelectedRuleId] = useState<string>(() => alertRules[0]?.id ?? "")
  const [yamlDraft, setYamlDraft] = useState<string>(() => serializeAlertRulesToYaml(alertRules))
  const [yamlApplying, setYamlApplying] = useState(false)
  const [yamlNotice, setYamlNotice] = useState("")
  const [yamlCopied, setYamlCopied] = useState(false)
  const [evaluatingId, setEvaluatingId] = useState<string | null>(null)
  const [evaluatingAll, setEvaluatingAll] = useState(false)
  const [search, setSearch] = useState("")
  const [stateFilter, setStateFilter] = useState<"all" | AlertState>("all")
  const [appFilter, setAppFilter] = useState<string>(() =>
    initialApplicationFilter ? formatApplicationRef(initialApplicationFilter) : "all",
  )
  const [tagFilter, setTagFilter] = useState<string>("all")
  const [groupBy, setGroupBy] = useState<AlertGroupByMode>("application")
  const [collapsedGroups, setCollapsedGroups] = useState<Record<string, boolean>>({})

  // Form state
  const [name, setName] = useState("")
  const [description, setDescription] = useState("")
  const [owner, setOwner] = useState("")
  const [tagsInput, setTagsInput] = useState("")
  const [visualMode, setVisualMode] = useState<"emoji" | "icon" | "image">("emoji")
  const [visualEmoji, setVisualEmoji] = useState("🔥")
  const [visualIcon, setVisualIcon] = useState<AlertIconName>("flame")
  const [visualImageUrl, setVisualImageUrl] = useState("")
  const [runbookUrl, setRunbookUrl] = useState("")
  const [runbookStepsText, setRunbookStepsText] = useState("")
  const [groupByInput, setGroupByInput] = useState("service, cluster")
  const [repeatIntervalMinutes, setRepeatIntervalMinutes] = useState("30")
  const [deduplicate, setDeduplicate] = useState(true)
  const [providerId, setProviderId] = useState(() => providers[0]?.id ?? "example-prometheus")
  const [kind, setKind] = useState<"metrics" | "records">("metrics")
  const [query, setQuery] = useState(
    'histogram_quantile(0.95, sum by (le, service) (rate(http_request_duration_seconds_bucket[5m]))) * 1000',
  )
  const [operator, setOperator] = useState<AlertOperator>(">")
  const [threshold, setThreshold] = useState("70")
  const [unit, setUnit] = useState("ms")
  const [forMinutes, setForMinutes] = useState("2")
  const [severity, setSeverity] = useState<AlertSeverity>("warning")
  const [service, setService] = useState("checkout")
  const [applicationKey, setApplicationKey] = useState(() =>
    initialApplicationFilter ? formatApplicationRef(initialApplicationFilter) : "",
  )
  const [linkedDashboardId, setLinkedDashboardId] = useState("")
  const [channels, setChannels] = useState<AlertChannel[]>(["slack", "pagerduty"])
  const [emitChartEvents, setEmitChartEvents] = useState(true)
  const [formError, setFormError] = useState("")
  const [draftTestRunning, setDraftTestRunning] = useState(false)
  const [draftTestReport, setDraftTestReport] = useState<AlertRuleTestReport | null>(null)

  // Per-rule inspect/test & notification test state
  const [inspectedRuleId, setInspectedRuleId] = useState<string | null>(null)
  const [ruleTestReports, setRuleTestReports] = useState<Record<string, AlertRuleTestReport>>({})
  const [testingRuleId, setTestingRuleId] = useState<string | null>(null)
  const [notifyChannelByRule, setNotifyChannelByRule] = useState<Record<string, AlertChannel>>({})
  const [notifyReceipts, setNotifyReceipts] = useState<Record<string, AlertNotificationPreview>>({})
  const [chartEventSentByRule, setChartEventSentByRule] = useState<Record<string, boolean>>({})

  // Dry-run target rule
  const [dryRunRuleId, setDryRunRuleId] = useState<string>(() => alertRules[0]?.id ?? "")

  const selectedRule = useMemo(
    () => (selectedRuleId ? alertRules.find((r) => r.id === selectedRuleId) ?? null : null),
    [alertRules, selectedRuleId],
  )

  const activeDryRunRule = useMemo(
    () => alertRules.find((r) => r.id === dryRunRuleId) ?? alertRules[0],
    [alertRules, dryRunRuleId],
  )

  const parsedYaml = useMemo(() => {
    const res = parseAlertRulesFromYaml(yamlDraft, {
      existingRules: alertRules,
      defaultProviderId: providers[0]?.id ?? "example-prometheus",
    })
    return res.ok
      ? { ok: true as const, rules: res.rules, errors: [] as string[] }
      : { ok: false as const, rules: [] as AlertRule[], errors: res.errors }
  }, [alertRules, providers, yamlDraft])

  const allTagCounts = useMemo(() => collectAlertTagCounts(alertRules), [alertRules])
  const fleetRollup = useMemo(() => computeFleetRollupSummary(alertRules), [alertRules])

  function loadYamlScope(scope: "all" | "single" | "template", ruleId?: string) {
    setYamlScope(scope)
    setYamlNotice("")
    if (scope === "all") {
      setYamlDraft(serializeAlertRulesToYaml(alertRules))
      return
    }
    if (scope === "single") {
      const target =
        (ruleId ? alertRules.find((r) => r.id === ruleId) : undefined) ??
        alertRules.find((r) => r.id === yamlSelectedRuleId) ??
        alertRules[0]
      if (target) {
        setYamlSelectedRuleId(target.id)
        setYamlDraft(serializeAlertRuleToYaml(target))
      } else {
        setYamlDraft(
          createAlertYamlTemplate({
            providerId: providers[0]?.id ?? "example-prometheus",
            application: applications[0],
            dashboardId: dashboards[0]?.id,
          }),
        )
      }
      return
    }
    const defaultApp =
      (appFilter !== "all" ? parseApplicationRef(appFilter) : undefined) ?? applications[0]
    setYamlDraft(
      createAlertYamlTemplate({
        providerId: providers[0]?.id ?? "example-prometheus",
        application: defaultApp,
        dashboardId: dashboards[0]?.id,
      }),
    )
  }

  function openRuleInYaml(rule: AlertRule) {
    setSelectedRuleId(null)
    setYamlScope("single")
    setYamlSelectedRuleId(rule.id)
    setYamlDraft(serializeAlertRuleToYaml(rule))
    setYamlNotice("")
    setTab("yaml")
  }

  async function handleApplyYaml() {
    if (parsedYaml.errors.length > 0 || parsedYaml.rules.length === 0) return
    setYamlApplying(true)
    setYamlNotice("")
    try {
      const savedRules: AlertRule[] = []
      for (const parsed of parsedYaml.rules) {
        const saved = await saveAlertRule(parsed)
        savedRules.push(saved)
      }
      for (const saved of savedRules) {
        await evaluateAlertRule(saved)
      }
      setYamlNotice(
        `Applied ${savedRules.length} alert ${savedRules.length === 1 ? "rule" : "rules"} from YAML and evaluated against live telemetry.`,
      )
    } finally {
      setYamlApplying(false)
    }
  }

  function handleCopyYaml() {
    if (typeof navigator !== "undefined" && navigator.clipboard) {
      void navigator.clipboard.writeText(yamlDraft)
      setYamlCopied(true)
      window.setTimeout(() => setYamlCopied(false), 1600)
    }
  }

  const dryRun = useMemo(() => {
    if (activeDryRunRule) {
      return buildDryRunFromRule(activeDryRunRule, ruleTestReports[activeDryRunRule.id])
    }
    const fallbackRule: AlertRule = {
      id: "payments-p95",
      name: "Payments P95 latency",
      providerId: "example-prometheus",
      query: "http_request_duration_seconds",
      kind: "metrics",
      operator: ">",
      threshold: 75,
      unit: "ms",
      forMinutes: 2,
      severity: "warning",
      channels: ["slack"],
      emitChartEvents: true,
      enabled: true,
      state: "normal",
      labels: {},
    }
    return buildDryRunFromRule(fallbackRule)
  }, [activeDryRunRule, ruleTestReports])

  const filteredRules = useMemo(() => {
    const needle = search.trim().toLowerCase()
    const parsedAppFilter = appFilter !== "all" ? parseApplicationRef(appFilter) : undefined
    return alertRules.filter((rule) => {
      const effectiveState: AlertState =
        isAlertSilenced(rule) || rule.state === "silenced" ? "silenced" : rule.state
      if (stateFilter !== "all" && effectiveState !== stateFilter) return false
      if (parsedAppFilter && !alertRuleMatchesApplication(rule, parsedAppFilter)) return false
      if (tagFilter !== "all" && !(rule.tags ?? []).includes(tagFilter)) return false
      if (!needle) return true
      const prov = providers.find((p) => p.id === rule.providerId)
      const haystack = [
        rule.name,
        rule.description ?? "",
        rule.owner ?? "",
        rule.service ?? "",
        rule.application ? formatApplicationRef(rule.application) : "",
        rule.query,
        prov?.name ?? rule.providerId,
        rule.severity,
        ...(rule.tags ?? []),
        ...rule.channels,
      ]
        .join(" ")
        .toLowerCase()
      return haystack.includes(needle)
    })
  }, [alertRules, search, stateFilter, appFilter, tagFilter, providers])

  const ruleGroups = useMemo(
    () => groupAlertRules(filteredRules, groupBy),
    [filteredRules, groupBy],
  )

  const draftVisualPreview = useMemo<AlertVisualConfig>(() => {
    if (visualMode === "image" && visualImageUrl.trim()) {
      return { imageUrl: visualImageUrl.trim(), icon: visualIcon }
    }
    if (visualMode === "emoji" && visualEmoji.trim()) {
      return { emoji: visualEmoji.trim() }
    }
    return { icon: visualIcon }
  }, [visualMode, visualEmoji, visualIcon, visualImageUrl])

  function toggleChannel(ch: AlertChannel) {
    setChannels((prev) => (prev.includes(ch) ? prev.filter((item) => item !== ch) : [...prev, ch]))
  }

  function openCreateForm() {
    setSelectedRuleId(null)
    setEditingRuleId(null)
    setName("")
    setDescription("")
    setOwner("")
    setTagsInput("slo, tier-1")
    setVisualMode("emoji")
    setVisualEmoji("🔥")
    setVisualIcon("flame")
    setVisualImageUrl("")
    setRunbookUrl("")
    setRunbookStepsText("")
    setGroupByInput("service, cluster")
    setRepeatIntervalMinutes("30")
    setDeduplicate(true)
    setProviderId(providers[0]?.id ?? "example-prometheus")
    setKind("metrics")
    setQuery(
      'histogram_quantile(0.95, sum by (le, service) (rate(http_request_duration_seconds_bucket[5m]))) * 1000',
    )
    setOperator(">")
    setThreshold("70")
    setUnit("ms")
    setForMinutes("2")
    setSeverity("warning")
    setService("checkout")
    setApplicationKey(appFilter !== "all" ? appFilter : "")
    setLinkedDashboardId("")
    setChannels(["slack", "pagerduty"])
    setEmitChartEvents(true)
    setFormError("")
    setDraftTestReport(null)
    setTab("rules")
    setCreating(true)
  }

  function openEditForm(rule: AlertRule) {
    setSelectedRuleId(null)
    setEditingRuleId(rule.id)
    setName(rule.name)
    setDescription(rule.description ?? "")
    setOwner(rule.owner ?? "")
    setTagsInput((rule.tags ?? []).join(", "))
    if (rule.visual?.imageUrl) {
      setVisualMode("image")
      setVisualImageUrl(rule.visual.imageUrl)
      setVisualIcon(rule.visual.icon ?? "flame")
      setVisualEmoji(rule.visual.emoji ?? "🔥")
    } else if (rule.visual?.emoji) {
      setVisualMode("emoji")
      setVisualEmoji(rule.visual.emoji)
      setVisualIcon(rule.visual.icon ?? "flame")
      setVisualImageUrl("")
    } else {
      setVisualMode("icon")
      setVisualIcon(rule.visual?.icon ?? "bell")
      setVisualEmoji("🔥")
      setVisualImageUrl("")
    }
    setRunbookUrl(rule.runbookUrl ?? "")
    setRunbookStepsText((rule.runbookSteps ?? []).join("\n"))
    setGroupByInput((rule.grouping?.groupBy ?? ["service", "cluster"]).join(", "))
    setRepeatIntervalMinutes(String(rule.grouping?.repeatIntervalMinutes ?? 30))
    setDeduplicate(rule.grouping?.deduplicate !== false)
    setProviderId(rule.providerId)
    setKind(rule.kind)
    setQuery(rule.query)
    setOperator(rule.operator)
    setThreshold(String(rule.threshold))
    setUnit(rule.unit ?? "")
    setForMinutes(String(rule.forMinutes))
    setSeverity(rule.severity)
    setService(rule.service ?? "")
    setApplicationKey(rule.application ? formatApplicationRef(rule.application) : "")
    setLinkedDashboardId(rule.dashboardId ?? "")
    setChannels(rule.channels.length ? rule.channels : ["slack"])
    setEmitChartEvents(rule.emitChartEvents)
    setFormError("")
    setDraftTestReport(ruleTestReports[rule.id] ?? null)
    setTab("rules")
    setCreating(true)
  }

  async function runDraftTest() {
    const draft = {
      id: editingRuleId ?? undefined,
      name: name.trim() || "Draft rule preview",
      description: description.trim() || undefined,
      providerId,
      kind,
      query,
      operator,
      threshold: Number(threshold),
      unit: unit.trim() || undefined,
      forMinutes: Number(forMinutes),
      severity,
      channels,
      emitChartEvents,
      service: service.trim() || undefined,
    }
    const invalid = validateAlertRuleDraft(draft)
    if (invalid) {
      setFormError(invalid)
      return
    }
    setFormError("")
    setDraftTestRunning(true)
    try {
      const report = await testAlertRule(draft)
      setDraftTestReport(report)
    } finally {
      setDraftTestRunning(false)
    }
  }

  async function handleSaveRule(e: FormEvent) {
    e.preventDefault()
    const parsedTags = Array.from(
      new Set(
        tagsInput
          .split(",")
          .map((t) => t.trim().toLowerCase().replace(/^#/, ""))
          .filter((t) => t.length > 0),
      ),
    )
    const parsedGroupBy = Array.from(
      new Set(
        groupByInput
          .split(",")
          .map((k) => k.trim())
          .filter((k) => k.length > 0),
      ),
    )
    const parsedSteps = runbookStepsText
      .split("\n")
      .map((line) => line.trim())
      .filter((line) => line.length > 0)

    const visual: AlertVisualConfig | undefined =
      visualMode === "image" && visualImageUrl.trim()
        ? { imageUrl: visualImageUrl.trim(), icon: visualIcon }
        : visualMode === "emoji" && visualEmoji.trim()
          ? { emoji: visualEmoji.trim() }
          : { icon: visualIcon }

    const draft = {
      name,
      description: description.trim() || undefined,
      owner: owner.trim() || undefined,
      tags: parsedTags.length > 0 ? parsedTags : undefined,
      visual,
      runbookUrl: runbookUrl.trim() || undefined,
      runbookSteps: parsedSteps.length > 0 ? parsedSteps : undefined,
      grouping:
        parsedGroupBy.length > 0
          ? {
              groupBy: parsedGroupBy,
              repeatIntervalMinutes: Math.max(1, Number(repeatIntervalMinutes) || 30),
              deduplicate,
            }
          : undefined,
      providerId,
      kind,
      query,
      operator,
      threshold: Number(threshold),
      unit: unit.trim() || undefined,
      forMinutes: Number(forMinutes),
      severity,
      channels,
      emitChartEvents,
      service: service.trim() || undefined,
    }
    const invalid = validateAlertRuleDraft(draft)
    if (invalid) {
      setFormError(invalid)
      return
    }
    setFormError("")
    const existing = editingRuleId ? alertRules.find((r) => r.id === editingRuleId) : undefined
    const parsedApp = parseApplicationRef(applicationKey)
    const toSave: AlertRule = {
      ...(existing ?? {}),
      id: existing?.id ?? `rule-${Date.now()}-${Math.random().toString(36).slice(2, 6)}`,
      name: draft.name.trim(),
      description: draft.description,
      owner: draft.owner,
      tags: draft.tags,
      visual: draft.visual,
      runbookUrl: draft.runbookUrl,
      runbookSteps: draft.runbookSteps,
      grouping: draft.grouping,
      providerId: draft.providerId,
      kind: draft.kind,
      query: draft.query.trim(),
      operator: draft.operator,
      threshold: draft.threshold,
      unit: draft.unit,
      forMinutes: draft.forMinutes,
      severity: draft.severity,
      channels: draft.channels.length ? draft.channels : ["slack"],
      emitChartEvents: draft.emitChartEvents,
      enabled: existing?.enabled ?? true,
      state: existing?.state ?? "normal",
      application: parsedApp,
      dashboardId: linkedDashboardId || undefined,
      service: draft.service || parsedApp?.name,
      labels: draft.service
        ? { ...(existing?.labels ?? {}), service: draft.service }
        : existing?.labels ?? {},
    }
    const saved = await saveAlertRule(toSave)
    setCreating(false)
    setEditingRuleId(null)
    setDraftTestReport(null)
    setEvaluatingId(saved.id)
    try {
      await evaluateAlertRule(saved)
    } finally {
      setEvaluatingId(null)
    }
  }

  async function runSingleEval(rule: AlertRule) {
    setEvaluatingId(rule.id)
    try {
      const [updated, report] = await Promise.all([
        evaluateAlertRule(rule),
        testAlertRule(rule),
      ])
      setRuleTestReports((prev) => ({ ...prev, [updated.id]: report }))
    } finally {
      setEvaluatingId(null)
    }
  }

  async function toggleInspectRule(rule: AlertRule) {
    if (inspectedRuleId === rule.id) {
      setInspectedRuleId(null)
      return
    }
    setInspectedRuleId(rule.id)
    if (!ruleTestReports[rule.id]) {
      setTestingRuleId(rule.id)
      try {
        const report = await testAlertRule(rule)
        setRuleTestReports((prev) => ({ ...prev, [rule.id]: report }))
      } finally {
        setTestingRuleId(null)
      }
    }
  }

  async function rerunInspectTest(rule: AlertRule) {
    setTestingRuleId(rule.id)
    try {
      const report = await testAlertRule(rule)
      setRuleTestReports((prev) => ({ ...prev, [rule.id]: report }))
    } finally {
      setTestingRuleId(null)
    }
  }

  function runTestNotification(rule: AlertRule) {
    const channel = notifyChannelByRule[rule.id] ?? rule.channels[0] ?? "slack"
    const preview = buildAlertNotificationPayload(rule, channel)
    setNotifyReceipts((prev) => ({ ...prev, [rule.id]: preview }))
  }

  async function emitTestChartAlertEvent(rule: AlertRule) {
    await saveEvent({
      title: `Test alert: ${rule.name}`,
      description: `Synthetic alert marker emitted from Alerting test bench (${rule.operator} ${rule.threshold}${rule.unit ? ` ${rule.unit}` : ""}).`,
      category: "alert",
      severity: rule.severity,
      timestamp: new Date(Date.now() - 2 * 60_000).toISOString(),
      service: rule.service,
      tags: ["alert-test", rule.severity, ...(rule.tags ?? [])],
      source: "alert",
    })
    setChartEventSentByRule((prev) => ({ ...prev, [rule.id]: true }))
  }

  async function openRuleInDryRun(rule: AlertRule) {
    setSelectedRuleId(null)
    setDryRunRuleId(rule.id)
    if (!ruleTestReports[rule.id]) {
      const report = await testAlertRule(rule)
      setRuleTestReports((prev) => ({ ...prev, [rule.id]: report }))
    }
    setTab("dryrun")
  }

  async function runAllEvals() {
    setEvaluatingAll(true)
    try {
      await evaluateAllAlertRules()
    } finally {
      setEvaluatingAll(false)
    }
  }

  // Dedicated Alert Detail screen when an alert rule is clicked
  if (selectedRule) {
    return (
      <AlertDetailView
        rule={selectedRule}
        providers={providers}
        dashboards={dashboards}
        applicationSummaries={applicationSummaries}
        initialReport={ruleTestReports[selectedRule.id]}
        onBack={() => {
          setSelectedRuleId(null)
          setAppFilter("all")
        }}
        onEditRule={(r) => openEditForm(r)}
        onOpenYaml={(r) => openRuleInYaml(r)}
        onOpenDryRun={(r) => void openRuleInDryRun(r)}
        onOpenApplication={onOpenApplication}
        onOpenDashboard={onOpenDashboard}
      />
    )
  }

  function renderRuleCard(rule: AlertRule) {
    const silenced = isAlertSilenced(rule) || rule.state === "silenced"
    const effectiveState = silenced ? "silenced" : rule.state
    const prov = providers.find((p) => p.id === rule.providerId)
    const provName = prov?.name ?? rule.providerId
    const isInspected = inspectedRuleId === rule.id
    const report = ruleTestReports[rule.id]
    const activeChannel = notifyChannelByRule[rule.id] ?? rule.channels[0] ?? "slack"
    const notifyReceipt = notifyReceipts[rule.id]
    const rollup = computeRuleRollupStats(rule)

    return (
      <article
        key={rule.id}
        role="listitem"
        className={styles.ruleCard}
        data-state={effectiveState}
      >
        <div className={styles.ruleTop}>
          <div className={styles.ruleTitleWrap}>
            <AlertVisualBadge
              visual={rule.visual}
              severity={rule.severity}
              state={effectiveState}
              size="md"
            />
            <div className={styles.ruleIdentity}>
              <div className={styles.ruleHeadingLine}>
                <button
                  type="button"
                  className={styles.ruleTitleBtn}
                  onClick={() => setSelectedRuleId(rule.id)}
                >
                  <span>{rule.name}</span>
                  <ChevronRight size={14} aria-hidden="true" style={{ opacity: 0.55 }} />
                </button>
                <span className={styles.stateIndicator} data-state={effectiveState}>
                  {effectiveState === "firing" ? (
                    <AlertCircle size={12} aria-hidden="true" />
                  ) : effectiveState === "pending" ? (
                    <AlertTriangle size={12} aria-hidden="true" />
                  ) : effectiveState === "silenced" ? (
                    <BellOff size={12} aria-hidden="true" />
                  ) : (
                    <CheckCircle2 size={12} aria-hidden="true" />
                  )}
                  {effectiveState === "normal"
                    ? "Healthy"
                    : effectiveState.charAt(0).toUpperCase() + effectiveState.slice(1)}
                </span>
                {rollup.totalOccurrences > 1 && (
                  <span className={styles.rollupMetric}>
                    · {rollup.totalOccurrences}× rolled up ({rollup.activeInstances || rollup.totalInstances}{" "}
                    {(rollup.activeInstances || rollup.totalInstances) === 1 ? "instance" : "instances"}
                    {rollup.suppressedDuplicates > 0 ? `, ${rollup.suppressedDuplicates} deduped` : ""})
                  </span>
                )}
              </div>

              <div className={styles.ruleSubline}>
                <span>{rule.severity}</span>
                <span aria-hidden="true">·</span>
                <span>{provName}</span>
                {rule.owner && (
                  <>
                    <span aria-hidden="true">·</span>
                    <span style={{ textTransform: "none" }}>owner: {rule.owner}</span>
                  </>
                )}
                {rule.runbookSteps && rule.runbookSteps.length > 0 && (
                  <>
                    <span aria-hidden="true">·</span>
                    <span style={{ textTransform: "none", display: "inline-flex", alignItems: "center", gap: 3 }}>
                      <BookOpen size={11} aria-hidden="true" />
                      Runbook ({rule.runbookSteps.length} steps)
                    </span>
                  </>
                )}
              </div>

              {rule.description && (
                <p className={styles.ruleDescLine}>{rule.description}</p>
              )}

              {rule.tags && rule.tags.length > 0 && (
                <div className={styles.tagStrip} aria-label="Rule tags">
                  <Tag size={11} aria-hidden="true" />
                  {rule.tags.map((tag) => (
                    <TagBadge
                      key={tag}
                      tag={tag}
                      size="xs"
                      showDot
                      active={tagFilter === tag}
                      onClick={() => setTagFilter((prev) => (prev === tag ? "all" : tag))}
                    />
                  ))}
                </div>
              )}

              {(rule.application || rule.dashboardId) && (
                <div className={styles.linkageStrip}>
                  {rule.application && (
                    <button
                      type="button"
                      className={styles.linkageBtn}
                      onClick={() => onOpenApplication?.(rule.application!)}
                    >
                      <Layers size={11} aria-hidden="true" />
                      <span className={styles.linkageLabel}>app</span>
                      {formatApplicationRef(rule.application)}
                      {onOpenApplication && <ArrowUpRight size={10} aria-hidden="true" />}
                    </button>
                  )}
                  {rule.dashboardId && (
                    <button
                      type="button"
                      className={styles.linkageBtn}
                      onClick={() =>
                        onOpenDashboard?.(rule.dashboardId!, rule.application, {
                          window: computeIncidentFocusWindow(rule.firingSince ?? rule.lastEvaluatedAt),
                          service: rule.service,
                        })
                      }
                    >
                      <LayoutDashboard size={11} aria-hidden="true" />
                      <span className={styles.linkageLabel}>focus board</span>
                      {dashboards.find((d) => d.id === rule.dashboardId)?.title ?? rule.dashboardId}
                      {rule.dashboardPanelId ? `#${rule.dashboardPanelId}` : ""}
                      {onOpenDashboard && <ArrowUpRight size={10} aria-hidden="true" />}
                    </button>
                  )}
                </div>
              )}
            </div>
          </div>

          <div className={styles.ruleActions}>
            <GammaButton
              size="sm"
              variant="secondary"
              aria-label={`View details for ${rule.name}`}
              onClick={() => setSelectedRuleId(rule.id)}
            >
              Details
            </GammaButton>
            <GammaButton
              size="sm"
              variant={isInspected ? "primary" : "quiet"}
              aria-expanded={isInspected}
              aria-label={`Test and inspect ${rule.name}`}
              onClick={() => void toggleInspectRule(rule)}
            >
              {isInspected ? <ChevronUp size={13} /> : <ChevronDown size={13} />}
              Test
            </GammaButton>
            <GammaButton
              size="sm"
              variant="quiet"
              disabled={evaluatingId === rule.id}
              aria-label={`Evaluate ${rule.name}`}
              onClick={() => void runSingleEval(rule)}
            >
              <Play size={13} /> {evaluatingId === rule.id ? "Running…" : "Eval"}
            </GammaButton>
            <GammaButton
              size="sm"
              variant="quiet"
              aria-label={`Configure ${rule.name} as YAML`}
              onClick={() => openRuleInYaml(rule)}
            >
              <FileCode2 size={13} /> YAML
            </GammaButton>
            <GammaButton
              size="sm"
              variant="quiet"
              aria-label={`Edit ${rule.name}`}
              onClick={() => openEditForm(rule)}
            >
              <Pencil size={13} /> Edit
            </GammaButton>
            <GammaButton
              size="sm"
              variant="quiet"
              aria-label={silenced ? `Unsilence ${rule.name}` : `Silence ${rule.name}`}
              onClick={() => void silenceAlertRule(rule.id, silenced ? null : 60)}
            >
              {silenced ? <Bell size={13} /> : <BellOff size={13} />}
              {silenced ? "Unsilence" : "Silence"}
            </GammaButton>
            <GammaButton
              iconOnly
              size="sm"
              variant="quiet"
              aria-label={`Delete rule ${rule.name}`}
              onClick={() => void deleteAlertRule(rule.id)}
            >
              <Trash2 size={13} />
            </GammaButton>
          </div>
        </div>

        <div className={styles.ruleMeta}>
          <span>
            Condition:{" "}
            <strong>
              {rule.operator} {rule.threshold}
              {rule.unit ? ` ${rule.unit}` : ""}
            </strong>{" "}
            for {rule.forMinutes}m
          </span>
          <span aria-hidden="true">·</span>
          <span>
            Observed:{" "}
            <strong>
              {rule.lastValue !== undefined
                ? `${rule.lastValue}${rule.unit ? ` ${rule.unit}` : ""}`
                : "—"}
            </strong>
            {rule.lastSeries ? ` (${rule.lastSeries})` : ""}
          </span>
          <span aria-hidden="true">·</span>
          <span>Routes: {rule.channels.map((c) => CHANNEL_LABELS[c]).join(", ")}</span>
          {rule.grouping?.groupBy.length ? (
            <>
              <span aria-hidden="true">·</span>
              <span>Group by: {rule.grouping.groupBy.join(", ")}</span>
            </>
          ) : null}
        </div>
        {rule.lastError && <p className={styles.errorBox}>{rule.lastError}</p>}

        {isInspected && (
          <div className={styles.inspectDrawer} aria-label={`Test bench for ${rule.name}`}>
            <div className={styles.inspectColumn}>
              <div className={styles.inspectHeading}>
                <h3>Live query evaluation trace</h3>
                <GammaButton
                  size="sm"
                  variant="quiet"
                  disabled={testingRuleId === rule.id}
                  onClick={() => void rerunInspectTest(rule)}
                >
                  <RefreshCw size={12} aria-hidden="true" />
                  {testingRuleId === rule.id ? "Running…" : "Re-run"}
                </GammaButton>
              </div>
              <pre className={styles.queryCode}>{rule.query}</pre>
              {testingRuleId === rule.id && !report ? (
                <p className={styles.inspectHint}>Querying {provName}…</p>
              ) : report ? (
                <EvaluationReportBlock
                  report={report}
                  operator={rule.operator}
                  threshold={rule.threshold}
                  unit={rule.unit}
                />
              ) : (
                <p className={styles.inspectHint}>No evaluation trace yet.</p>
              )}
            </div>

            <div className={styles.inspectColumn}>
              <div className={styles.inspectHeading}>
                <h3>Notification delivery test</h3>
              </div>
              <div className={styles.notifyChannelRow} role="group" aria-label="Choose test notification channel">
                {ALL_CHANNELS.map((ch) => (
                  <button
                    key={ch}
                    type="button"
                    className={styles.notifyChannelBtn}
                    data-active={activeChannel === ch}
                    aria-pressed={activeChannel === ch}
                    onClick={() =>
                      setNotifyChannelByRule((prev) => ({ ...prev, [rule.id]: ch }))
                    }
                  >
                    {CHANNEL_LABELS[ch]}
                  </button>
                ))}
              </div>
              <div className={styles.notifyActionRow}>
                <GammaButton
                  size="sm"
                  variant="primary"
                  onClick={() => runTestNotification(rule)}
                >
                  <Send size={12} aria-hidden="true" />
                  Send test to {CHANNEL_LABELS[activeChannel]}
                </GammaButton>
                <GammaButton
                  size="sm"
                  variant="secondary"
                  onClick={() => void emitTestChartAlertEvent(rule)}
                >
                  {chartEventSentByRule[rule.id] ? "Chart marker emitted" : "Emit test chart marker"}
                </GammaButton>
                <GammaButton
                  size="sm"
                  variant="quiet"
                  onClick={() => void openRuleInDryRun(rule)}
                >
                  <FlaskConical size={12} aria-hidden="true" />
                  Dry-run
                </GammaButton>
              </div>

              {notifyReceipt ? (
                <div className={styles.notifyReceipt} role="status">
                  <div className={styles.notifyReceiptHead}>
                    <span className={styles.notifyReceiptOk}>
                      <CheckCircle2 size={13} aria-hidden="true" />
                      HTTP {notifyReceipt.status} {notifyReceipt.statusText} · {notifyReceipt.destination}
                    </span>
                    <span className={styles.evalMeta}>{notifyReceipt.durationMs} ms</span>
                  </div>
                  <pre className={styles.notifyCode}>
                    <code>{JSON.stringify(notifyReceipt.payload, null, 2)}</code>
                  </pre>
                </div>
              ) : (
                <p className={styles.inspectHint}>
                  Preview the exact payload and delivery receipt for {CHANNEL_LABELS[activeChannel]} without paging on-call responders.
                </p>
              )}
            </div>
          </div>
        )}
      </article>
    )
  }

  return (
    <section className={styles.page} aria-label="Alerting and notification rules">
      <header className={styles.header}>
        <div className={styles.titleGroup}>
          <h1>Alerting &amp; Rules</h1>
          <p>
            Configure alerts via UI or YAML with custom icons, emojis, tags, and runbooks. Group repeated triggers into rollups and drill into history, dashboards, and deployments.
          </p>
        </div>
        <div className={styles.headerActions}>
          <GammaButton
            size="sm"
            variant="secondary"
            disabled={evaluatingAll}
            onClick={() => void runAllEvals()}
          >
            <RefreshCw size={14} /> {evaluatingAll ? "Evaluating…" : "Evaluate all"}
          </GammaButton>
          <GammaButton
            size="sm"
            variant="primary"
            onClick={() => {
              if (creating) {
                setCreating(false)
                setEditingRuleId(null)
              } else {
                openCreateForm()
              }
            }}
          >
            <Plus size={14} /> New alert rule
          </GammaButton>
        </div>
      </header>

      <div className={styles.kpiGrid} role="group" aria-label="Filter rules by status">
        {(
          [
            {
              id: "firing",
              label: "Firing",
              value: fleetRollup.firingRules,
              sub: `${fleetRollup.activeInstances} active instances`,
              tone: fleetRollup.firingRules > 0 ? "critical" : undefined,
            },
            {
              id: "pending",
              label: "Pending",
              value: fleetRollup.pendingRules,
              sub: "holding window",
              tone: fleetRollup.pendingRules > 0 ? "warning" : undefined,
            },
            {
              id: "normal",
              label: "Healthy",
              value: fleetRollup.healthyRules,
              sub: "within threshold",
              tone: "healthy",
            },
            {
              id: "silenced",
              label: "Silenced",
              value: fleetRollup.silencedRules,
              sub: "maintenance window",
              tone: undefined,
            },
          ] as const
        ).map((item) => {
          const active = stateFilter === item.id
          return (
            <button
              key={item.id}
              type="button"
              className={styles.kpiCard}
              data-active={active}
              aria-pressed={active}
              onClick={() => {
                setTab("rules")
                setStateFilter((prev) => (prev === item.id ? "all" : item.id))
              }}
            >
              <span className={styles.kpiLabel}>{item.label}</span>
              <span className={styles.kpiValue} data-tone={item.tone}>
                {item.value}
              </span>
              <span className={styles.kpiSub}>{item.sub}</span>
            </button>
          )
        })}
        <div className={styles.kpiCard} style={{ cursor: "default" }}>
          <span className={styles.kpiLabel}>Rolled-up triggers</span>
          <span className={styles.kpiValue}>{fleetRollup.totalOccurrences}</span>
          <span className={styles.kpiSub}>
            {fleetRollup.suppressedDuplicates} duplicates suppressed
          </span>
        </div>
      </div>

      <div className={styles.tabs} role="tablist" aria-label="Alerting sections">
        <button
          type="button"
          role="tab"
          aria-selected={tab === "rules"}
          className={styles.tab}
          onClick={() => setTab("rules")}
        >
          Live Rules ({alertRules.length})
        </button>
        <button
          type="button"
          role="tab"
          aria-selected={tab === "yaml"}
          className={styles.tab}
          onClick={() => {
            if (tab !== "yaml" && yamlScope === "all") {
              setYamlDraft(serializeAlertRulesToYaml(alertRules))
            }
            setTab("yaml")
          }}
        >
          <FileCode2 size={13} aria-hidden="true" />
          YAML Config
        </button>
        <button
          type="button"
          role="tab"
          aria-selected={tab === "dryrun"}
          className={styles.tab}
          onClick={() => setTab("dryrun")}
        >
          <FlaskConical size={13} aria-hidden="true" />
          Historical Dry-Run Simulator
        </button>
      </div>

      {tab === "yaml" ? (
        <div className={styles.yamlWorkbench} aria-label="Alert YAML configuration">
          <div className={styles.yamlEditorCard}>
            <div className={styles.yamlToolbar}>
              <div className={styles.yamlModeGroup} role="group" aria-label="YAML document scope">
                <button
                  type="button"
                  className={styles.yamlModeBtn}
                  data-active={yamlScope === "all"}
                  onClick={() => loadYamlScope("all")}
                >
                  All rules ({alertRules.length})
                </button>
                <button
                  type="button"
                  className={styles.yamlModeBtn}
                  data-active={yamlScope === "single"}
                  onClick={() => loadYamlScope("single")}
                >
                  Single rule
                </button>
                <button
                  type="button"
                  className={styles.yamlModeBtn}
                  data-active={yamlScope === "template"}
                  onClick={() => loadYamlScope("template")}
                >
                  + New YAML template
                </button>
              </div>
              <div className={styles.headerActions}>
                {yamlScope === "single" && alertRules.length > 0 && (
                  <select
                    className={styles.select}
                    style={{ width: "auto", maxWidth: 230 }}
                    aria-label="Select rule to edit as YAML"
                    value={yamlSelectedRuleId}
                    onChange={(e) => loadYamlScope("single", e.target.value)}
                  >
                    {alertRules.map((r) => (
                      <option key={r.id} value={r.id}>
                        {r.name}
                      </option>
                    ))}
                  </select>
                )}
                <GammaButton size="sm" variant="quiet" onClick={handleCopyYaml}>
                  {yamlCopied ? <Check size={13} /> : <Copy size={13} />}
                  {yamlCopied ? "Copied" : "Copy"}
                </GammaButton>
                <GammaButton
                  size="sm"
                  variant="primary"
                  disabled={yamlApplying || parsedYaml.errors.length > 0 || parsedYaml.rules.length === 0}
                  onClick={() => void handleApplyYaml()}
                >
                  <FileCode2 size={13} />
                  {yamlApplying ? "Applying…" : `Apply YAML (${parsedYaml.rules.length})`}
                </GammaButton>
              </div>
            </div>

            <textarea
              className={styles.yamlTextarea}
              aria-label="Alert rule YAML manifest"
              spellCheck={false}
              value={yamlDraft}
              onChange={(e) => {
                setYamlDraft(e.target.value)
                setYamlNotice("")
              }}
            />

            {yamlNotice && (
              <div className={styles.yamlSuccessBanner} role="status">
                {yamlNotice}
              </div>
            )}

            {parsedYaml.errors.length > 0 && (
              <ul className={styles.yamlErrorList} role="alert" aria-label="YAML validation errors">
                {parsedYaml.errors.map((err, idx) => (
                  <li key={`${idx}-${err}`}>{err}</li>
                ))}
              </ul>
            )}
          </div>

          <aside className={styles.yamlPreviewCard} aria-label="Parsed alert linkages">
            <div className={styles.inspectHeading}>
              <h3>Parsed config ({parsedYaml.rules.length})</h3>
              <span className={styles.evalMeta}>
                {parsedYaml.errors.length === 0 ? "Schema valid" : `${parsedYaml.errors.length} error(s)`}
              </span>
            </div>
            <p className={styles.inspectHint}>
              Configure <code>metadata.tags</code>, <code>spec.visual</code> (<code>emoji</code>,{" "}
              <code>icon</code>, or <code>imageUrl</code>), <code>spec.grouping</code>,{" "}
              <code>spec.runbook</code>, and <code>spec.links</code>.
            </p>
            <div className={styles.yamlPreviewList}>
              {parsedYaml.rules.map((rule) => {
                const linkedDash = rule.dashboardId
                  ? dashboards.find((d) => d.id === rule.dashboardId)
                  : undefined
                return (
                  <div key={rule.id} className={styles.yamlPreviewItem}>
                    <div className={styles.yamlPreviewItemHead}>
                      <span style={{ display: "inline-flex", alignItems: "center", gap: 7, minWidth: 0 }}>
                        <AlertVisualBadge
                          visual={rule.visual}
                          severity={rule.severity}
                          state={rule.state}
                          size="sm"
                        />
                        <span style={{ overflow: "hidden", textOverflow: "ellipsis", whiteSpace: "nowrap" }}>
                          {rule.name}
                        </span>
                      </span>
                      <span className={styles.evalMeta}>{rule.severity}</span>
                    </div>
                    <div className={styles.yamlPreviewItemMeta}>
                      {rule.operator} {rule.threshold}
                      {rule.unit ? ` ${rule.unit}` : ""} · for {rule.forMinutes}m
                      {rule.grouping?.groupBy.length
                        ? ` · group(${rule.grouping.groupBy.join(",")})`
                        : ""}
                    </div>
                    {rule.tags && rule.tags.length > 0 && (
                      <div style={{ display: "flex", flexWrap: "wrap", gap: 4, marginTop: 4 }}>
                        {rule.tags.map((t) => (
                          <TagBadge key={t} tag={t} size="xs" />
                        ))}
                      </div>
                    )}
                    <div className={styles.linkageStrip}>
                      {rule.application ? (
                        <button
                          type="button"
                          className={styles.linkageBtn}
                          onClick={() => onOpenApplication?.(rule.application!)}
                        >
                          <Layers size={11} aria-hidden="true" />
                          <span className={styles.linkageLabel}>app</span>
                          {formatApplicationRef(rule.application)}
                          {onOpenApplication && <ArrowUpRight size={10} aria-hidden="true" />}
                        </button>
                      ) : (
                        <span className={styles.yamlPreviewItemMeta}>Unbound application</span>
                      )}
                      {rule.dashboardId && (
                        <button
                          type="button"
                          className={styles.linkageBtn}
                          onClick={() =>
                            onOpenDashboard?.(rule.dashboardId!, rule.application, {
                              window: computeIncidentFocusWindow(rule.firingSince ?? rule.lastEvaluatedAt),
                              service: rule.service,
                            })
                          }
                        >
                          <LayoutDashboard size={11} aria-hidden="true" />
                          <span className={styles.linkageLabel}>board</span>
                          {linkedDash?.title ?? rule.dashboardId}
                          {rule.dashboardPanelId ? `#${rule.dashboardPanelId}` : ""}
                          {onOpenDashboard && <ArrowUpRight size={10} aria-hidden="true" />}
                        </button>
                      )}
                    </div>
                  </div>
                )
              })}
            </div>
          </aside>
        </div>
      ) : tab === "dryrun" ? (
        <div className={styles.dryRunContainer}>
          {alertRules.length > 0 && (
            <div className={styles.dryRunRuleBar}>
              <label className={styles.dryRunRuleLabel}>
                <span>Rule to backtest</span>
                <select
                  className={styles.select}
                  aria-label="Select alert rule for historical dry run"
                  value={activeDryRunRule?.id ?? ""}
                  onChange={(e) => setDryRunRuleId(e.target.value)}
                >
                  {alertRules.map((r) => (
                    <option key={r.id} value={r.id}>
                      {r.name} ({r.operator} {r.threshold}
                      {r.unit ? ` ${r.unit}` : ""})
                    </option>
                  ))}
                </select>
              </label>
            </div>
          )}
          <RuleDryRunView
            key={activeDryRunRule?.id ?? "fallback"}
            initialSpec={dryRun.initialSpec}
            baselineSpec={dryRun.baselineSpec}
            observations={dryRun.observations}
          />
        </div>
      ) : (
        <>
          <div className={styles.groupBar}>
            <div className={styles.filterToolbar} style={{ flex: 1 }}>
              <div className={styles.searchWrap}>
                <Search size={13} aria-hidden="true" className={styles.searchIcon} />
                <input
                  type="search"
                  className={styles.searchInput}
                  aria-label="Filter alert rules"
                  placeholder="Filter by name, tag, owner, app, or query…"
                  value={search}
                  onChange={(e) => setSearch(e.target.value)}
                />
              </div>
              {applications.length > 0 && (
                <select
                  className={styles.select}
                  style={{ width: "auto", minWidth: 148, maxWidth: 195 }}
                  aria-label="Filter alert rules by Paprika application"
                  value={appFilter}
                  onChange={(e) => setAppFilter(e.target.value)}
                >
                  <option value="all">All applications</option>
                  {applications.map((app) => {
                    const key = formatApplicationRef(app)
                    return (
                      <option key={key} value={key}>
                        {key}
                      </option>
                    )
                  })}
                </select>
              )}
              {allTagCounts.length > 0 && (
                <select
                  className={styles.select}
                  style={{ width: "auto", minWidth: 118, maxWidth: 160 }}
                  aria-label="Filter alert rules by tag"
                  value={tagFilter}
                  onChange={(e) => setTagFilter(e.target.value)}
                >
                  <option value="all">All tags</option>
                  {allTagCounts.map((t) => (
                    <option key={t.tag} value={t.tag}>
                      #{t.tag} ({t.count})
                    </option>
                  ))}
                </select>
              )}
              {(stateFilter !== "all" || appFilter !== "all" || tagFilter !== "all" || search) && (
                <GammaButton
                  size="sm"
                  variant="quiet"
                  onClick={() => {
                    setStateFilter("all")
                    setAppFilter("all")
                    setTagFilter("all")
                    setSearch("")
                  }}
                >
                  Clear filters
                </GammaButton>
              )}
            </div>

            <div className={styles.groupModeGroup} role="group" aria-label="Group and roll up alerts by">
              {GROUP_MODE_OPTIONS.map((opt) => (
                <button
                  key={opt.id}
                  type="button"
                  className={styles.groupModeBtn}
                  data-active={groupBy === opt.id}
                  aria-pressed={groupBy === opt.id}
                  onClick={() => setGroupBy(opt.id)}
                >
                  {opt.label}
                </button>
              ))}
            </div>
          </div>

          {allTagCounts.length > 0 && (
            <div
              role="group"
              aria-label="Quick filter by tag"
              style={{ display: "flex", flexWrap: "wrap", alignItems: "center", gap: 6, marginBottom: 10 }}
            >
              <span style={{ display: "inline-flex", alignItems: "center", gap: 4, fontSize: 11, color: "var(--gamma-muted)", marginRight: 2 }}>
                <Tag size={11} aria-hidden="true" />
                Tags:
              </span>
              {allTagCounts.slice(0, 14).map((item) => (
                <TagBadge
                  key={item.tag}
                  tag={item.tag}
                  count={item.count}
                  size="sm"
                  showDot
                  active={tagFilter === item.tag}
                  onClick={() => setTagFilter((prev) => (prev === item.tag ? "all" : item.tag))}
                />
              ))}
            </div>
          )}

          {creating && (
            <form className={styles.formCard} onSubmit={(e) => void handleSaveRule(e)}>
              <div className={styles.formHeading}>
                <h2>{editingRuleId ? "Edit alert rule" : "New alert rule"}</h2>
                <GammaButton
                  size="sm"
                  variant="secondary"
                  type="button"
                  disabled={draftTestRunning}
                  onClick={() => void runDraftTest()}
                >
                  <Play size={13} aria-hidden="true" />
                  {draftTestRunning ? "Testing query…" : "Test rule now"}
                </GammaButton>
              </div>

              <div className={styles.formGrid}>
                <label className={styles.field}>
                  <span>Rule name</span>
                  <input
                    className={styles.input}
                    aria-label="Alert rule name"
                    placeholder="e.g. API Gateway Error Rate > 2%"
                    value={name}
                    onChange={(e) => setName(e.target.value)}
                    required
                  />
                </label>
                <label className={styles.field}>
                  <span>Owner / Team</span>
                  <input
                    className={styles.input}
                    aria-label="Alert owner"
                    placeholder="e.g. payments-sre"
                    value={owner}
                    onChange={(e) => setOwner(e.target.value)}
                  />
                </label>
                <label className={styles.field}>
                  <span>Tags (comma-separated)</span>
                  <input
                    className={styles.input}
                    aria-label="Alert tags"
                    placeholder="slo, latency, tier-1"
                    value={tagsInput}
                    onChange={(e) => setTagsInput(e.target.value)}
                  />
                </label>
                <label className={styles.field}>
                  <span>Data source</span>
                  <select
                    className={styles.select}
                    aria-label="Alert data source"
                    value={providerId}
                    onChange={(e) => {
                      const nextId = e.target.value
                      setProviderId(nextId)
                      const prov = providers.find((p) => p.id === nextId)
                      setKind(prov?.capabilities.includes("metrics") ? "metrics" : "records")
                    }}
                  >
                    {providers.map((p) => (
                      <option key={p.id} value={p.id}>
                        {p.name} ({p.type})
                      </option>
                    ))}
                  </select>
                </label>
              </div>

              <label className={styles.field}>
                <span>Description</span>
                <input
                  className={styles.input}
                  aria-label="Alert description"
                  placeholder="Describe impact, trigger cause, and SLO context…"
                  value={description}
                  onChange={(e) => setDescription(e.target.value)}
                />
              </label>

              {/* Visual Badge Configurator: Emoji / Icon / Image URL */}
              <div className={styles.visualConfigCard}>
                <div className={styles.visualConfigHead}>
                  <div className={styles.visualPreviewRow}>
                    <AlertVisualBadge
                      visual={draftVisualPreview}
                      severity={severity}
                      state="firing"
                      size="md"
                    />
                    <div>
                      <div style={{ fontSize: 12, fontWeight: 600 }}>Alert visual badge</div>
                      <div className={styles.evalMeta}>
                        Set an emoji, curated icon, or custom image URL (also configurable in YAML)
                      </div>
                    </div>
                  </div>
                  <div className={styles.yamlModeGroup} role="group" aria-label="Visual badge type">
                    {(["emoji", "icon", "image"] as const).map((mode) => (
                      <button
                        key={mode}
                        type="button"
                        className={styles.yamlModeBtn}
                        data-active={visualMode === mode}
                        onClick={() => setVisualMode(mode)}
                      >
                        {mode === "emoji" ? "Emoji" : mode === "icon" ? "Icon" : "Image URL"}
                      </button>
                    ))}
                  </div>
                </div>

                {visualMode === "emoji" && (
                  <div className={styles.formSubGrid}>
                    <label className={styles.field}>
                      <span>Emoji character</span>
                      <input
                        className={styles.input}
                        aria-label="Alert visual emoji"
                        value={visualEmoji}
                        onChange={(e) => setVisualEmoji(e.target.value)}
                        placeholder="🔥"
                      />
                    </label>
                    <div className={styles.field}>
                      <span>Presets</span>
                      <div className={styles.emojiGrid}>
                        {ALERT_EMOJI_PRESETS.map((em) => (
                          <button
                            key={em}
                            type="button"
                            className={styles.emojiBtn}
                            data-active={visualEmoji === em}
                            onClick={() => setVisualEmoji(em)}
                          >
                            {em}
                          </button>
                        ))}
                      </div>
                    </div>
                  </div>
                )}

                {visualMode === "icon" && (
                  <label className={styles.field}>
                    <span>Icon name</span>
                    <select
                      className={styles.select}
                      aria-label="Alert visual icon"
                      value={visualIcon}
                      onChange={(e) => setVisualIcon(e.target.value as AlertIconName)}
                    >
                      {ALERT_ICON_NAMES.map((iconKey) => (
                        <option key={iconKey} value={iconKey}>
                          {ALERT_ICON_LABELS[iconKey]} ({iconKey})
                        </option>
                      ))}
                    </select>
                  </label>
                )}

                {visualMode === "image" && (
                  <label className={styles.field}>
                    <span>Image URL (https://, /, or data:image/)</span>
                    <input
                      className={styles.input}
                      aria-label="Alert visual image URL"
                      placeholder="https://example.com/service-logo.png"
                      value={visualImageUrl}
                      onChange={(e) => setVisualImageUrl(e.target.value)}
                    />
                  </label>
                )}
              </div>

              <div className={styles.formGrid}>
                <label className={styles.field}>
                  <span>Service</span>
                  <input
                    className={styles.input}
                    aria-label="Alert service"
                    value={service}
                    onChange={(e) => setService(e.target.value)}
                  />
                </label>
                {applications.length > 0 && (
                  <label className={styles.field}>
                    <span>Paprika application</span>
                    <select
                      className={styles.select}
                      aria-label="Alert Paprika application"
                      value={applicationKey}
                      onChange={(e) => {
                        setApplicationKey(e.target.value)
                        const parsed = parseApplicationRef(e.target.value)
                        if (parsed) setService(parsed.name)
                      }}
                    >
                      <option value="">None (workspace-level)</option>
                      {applications.map((app) => {
                        const key = formatApplicationRef(app)
                        return (
                          <option key={key} value={key}>
                            {key}
                          </option>
                        )
                      })}
                    </select>
                  </label>
                )}
                {dashboards.length > 0 && (
                  <label className={styles.field}>
                    <span>Linked dashboard</span>
                    <select
                      className={styles.select}
                      aria-label="Alert linked dashboard"
                      value={linkedDashboardId}
                      onChange={(e) => setLinkedDashboardId(e.target.value)}
                    >
                      <option value="">None</option>
                      {dashboards.map((d) => (
                        <option key={d.id} value={d.id}>
                          {d.title}
                        </option>
                      ))}
                    </select>
                  </label>
                )}
              </div>

              <label className={styles.field}>
                <span>Query ({kind === "metrics" ? "PromQL" : "SQL / Records"})</span>
                <textarea
                  className={styles.textarea}
                  aria-label="Alert query"
                  value={query}
                  onChange={(e) => setQuery(e.target.value)}
                  required
                />
              </label>

              <div className={styles.formGrid}>
                <label className={styles.field}>
                  <span>Condition</span>
                  <select
                    className={styles.select}
                    aria-label="Alert operator"
                    value={operator}
                    onChange={(e) => setOperator(e.target.value as AlertOperator)}
                  >
                    <option value=">">Greater than (&gt;)</option>
                    <option value=">=">Greater or equal (&gt;=)</option>
                    <option value="<">Less than (&lt;)</option>
                    <option value="<=">Less or equal (&lt;=)</option>
                  </select>
                </label>
                <label className={styles.field}>
                  <span>Threshold</span>
                  <input
                    type="number"
                    step="any"
                    className={styles.input}
                    aria-label="Alert threshold"
                    value={threshold}
                    onChange={(e) => setThreshold(e.target.value)}
                    required
                  />
                </label>
                <label className={styles.field}>
                  <span>Unit</span>
                  <input
                    className={styles.input}
                    aria-label="Alert unit"
                    placeholder="ms, %, req/s"
                    value={unit}
                    onChange={(e) => setUnit(e.target.value)}
                  />
                </label>
                <label className={styles.field}>
                  <span>Pending for (min)</span>
                  <input
                    type="number"
                    min={0}
                    max={1440}
                    className={styles.input}
                    aria-label="Alert pending duration"
                    value={forMinutes}
                    onChange={(e) => setForMinutes(e.target.value)}
                  />
                </label>
                <label className={styles.field}>
                  <span>Severity</span>
                  <select
                    className={styles.select}
                    aria-label="Alert severity"
                    value={severity}
                    onChange={(e) => setSeverity(e.target.value as AlertSeverity)}
                  >
                    <option value="info">Info</option>
                    <option value="warning">Warning</option>
                    <option value="critical">Critical</option>
                  </select>
                </label>
              </div>

              {/* Rollup / Grouping & Runbook config */}
              <div className={styles.formSubGrid}>
                <label className={styles.field}>
                  <span>Rollup / Group by labels</span>
                  <input
                    className={styles.input}
                    aria-label="Rollup group by labels"
                    placeholder="service, cluster, region"
                    value={groupByInput}
                    onChange={(e) => setGroupByInput(e.target.value)}
                  />
                </label>
                <label className={styles.field}>
                  <span>Repeat interval (min)</span>
                  <input
                    type="number"
                    min={1}
                    max={10080}
                    className={styles.input}
                    aria-label="Repeat notification interval minutes"
                    value={repeatIntervalMinutes}
                    onChange={(e) => setRepeatIntervalMinutes(e.target.value)}
                  />
                </label>
                <label className={styles.field}>
                  <span>Runbook URL</span>
                  <input
                    className={styles.input}
                    aria-label="Runbook URL"
                    placeholder="https://runbooks.internal/service/alert"
                    value={runbookUrl}
                    onChange={(e) => setRunbookUrl(e.target.value)}
                  />
                </label>
              </div>

              <label className={styles.field}>
                <span>Runbook remediation steps (one step per line)</span>
                <textarea
                  className={styles.textarea}
                  aria-label="Runbook steps"
                  placeholder={"1. Check linked dashboard latency panel\n2. Inspect latest Paprika release for regressions"}
                  value={runbookStepsText}
                  onChange={(e) => setRunbookStepsText(e.target.value)}
                />
              </label>

              <div className={styles.channelStrip} role="group" aria-label="Notification channels">
                {ALL_CHANNELS.map((ch) => (
                  <label key={ch} className={styles.channelToggle}>
                    <input
                      type="checkbox"
                      checked={channels.includes(ch)}
                      onChange={() => toggleChannel(ch)}
                    />
                    {CHANNEL_LABELS[ch]}
                  </label>
                ))}
                <label className={styles.channelToggle}>
                  <input
                    type="checkbox"
                    checked={emitChartEvents}
                    onChange={(e) => setEmitChartEvents(e.target.checked)}
                  />
                  Emit chart event when firing
                </label>
                <label className={styles.channelToggle}>
                  <input
                    type="checkbox"
                    checked={deduplicate}
                    onChange={(e) => setDeduplicate(e.target.checked)}
                  />
                  Deduplicate &amp; roll up repeated alerts
                </label>
              </div>

              {draftTestReport && (
                <EvaluationReportBlock
                  report={draftTestReport}
                  operator={operator}
                  threshold={Number(threshold)}
                  unit={unit.trim() || undefined}
                />
              )}

              {formError && (
                <p className={styles.errorBox} role="alert">
                  {formError}
                </p>
              )}

              <div className={styles.formFooter}>
                <GammaButton
                  size="sm"
                  variant="quiet"
                  type="button"
                  onClick={() => {
                    setCreating(false)
                    setEditingRuleId(null)
                    setDraftTestReport(null)
                  }}
                >
                  Cancel
                </GammaButton>
                <GammaButton size="sm" variant="primary" type="submit">
                  {editingRuleId ? "Update & evaluate rule" : "Save & evaluate rule"}
                </GammaButton>
              </div>
            </form>
          )}

          {filteredRules.length === 0 ? (
            <p className={styles.emptyNotice}>
              No alert rules match the current filter. Clear your filter or create a new alert rule.
            </p>
          ) : groupBy === "none" ? (
            <div className={styles.ruleList} role="list" aria-label="Configured alert rules">
              {ruleGroups[0]?.rules.map((rule) => renderRuleCard(rule))}
            </div>
          ) : (
            <div className={styles.ruleList} aria-label="Grouped alert rollups">
              {ruleGroups.map((group) => {
                const collapsed = Boolean(collapsedGroups[group.id])
                return (
                  <section
                    key={group.id}
                    className={styles.groupSection}
                    data-state={group.worstState}
                  >
                    <button
                      type="button"
                      className={styles.groupHeader}
                      data-collapsed={collapsed}
                      aria-expanded={!collapsed}
                      onClick={() =>
                        setCollapsedGroups((prev) => ({ ...prev, [group.id]: !prev[group.id] }))
                      }
                    >
                      <span className={styles.groupHeaderLeft}>
                        {collapsed ? (
                          <ChevronRight size={14} aria-hidden="true" />
                        ) : (
                          <ChevronDown size={14} aria-hidden="true" />
                        )}
                        <span className={styles.groupTitle}>{group.label}</span>
                        <span className={styles.stateIndicator} data-state={group.worstState}>
                          {group.worstState === "normal"
                            ? "Healthy"
                            : group.worstState.charAt(0).toUpperCase() + group.worstState.slice(1)}
                        </span>
                      </span>
                      <span className={styles.groupStats}>
                        <span>
                          {group.rules.length} {group.rules.length === 1 ? "rule" : "rules"}
                        </span>
                        {group.firingCount > 0 && (
                          <span style={{ color: "var(--gamma-status-critical)", fontWeight: 600 }}>
                            · {group.firingCount} firing
                          </span>
                        )}
                        {group.pendingCount > 0 && (
                          <span style={{ color: "var(--gamma-status-warning)", fontWeight: 600 }}>
                            · {group.pendingCount} pending
                          </span>
                        )}
                        {group.totalOccurrences > 0 && (
                          <span>· {group.totalOccurrences}× rolled up</span>
                        )}
                        {group.suppressedDuplicates > 0 && (
                          <span>· {group.suppressedDuplicates} deduped</span>
                        )}
                      </span>
                    </button>
                    {!collapsed && (
                      <div className={styles.groupBody} role="list">
                        {group.rules.map((rule) => renderRuleCard(rule))}
                      </div>
                    )}
                  </section>
                )
              })}
            </div>
          )}
        </>
      )}
    </section>
  )
}

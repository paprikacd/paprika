"use client"

import { useMemo, useRef, useState, type FormEvent } from "react"
import {
  AlertCircle,
  ArrowUpRight,
  BellRing,
  CalendarClock,
  Check,
  CheckCircle2,
  ChevronDown,
  ChevronRight,
  Copy,
  Eye,
  EyeOff,
  GitBranch,
  Layers,
  LayoutDashboard,
  Link2,
  Pencil,
  Pin,
  Plus,
  RefreshCw,
  Search,
  Send,
  Tag as TagIcon,
  Trash2,
  Webhook,
  X,
} from "lucide-react"
import { GammaButton } from "./gamma/button"
import { useWorkspaceOperations } from "./workspace-events-context"
import {
  formatApplicationRef,
  parseApplicationRef,
  type ApplicationRef,
} from "./application-unification"
import {
  EVENT_CATEGORY_META,
  getEventMappedDashboardIds,
  validateStoredEventDraft,
  type StoredEvent,
  type WorkspaceEventCategory,
  type WorkspaceEventSeverity,
} from "./workspace-events"
import {
  buildEventCorrelationTree,
  toggleEventAlertLink,
  toggleEventDashboardMapping,
} from "./event-correlation"
import { computeRuleRollupStats } from "./alert-grouping"
import { AlertVisualBadge } from "./alert-visual"
import { formatFocusWindowShort } from "./incident-focus"
import { TagBadge } from "./tag-badge"
import {
  buildWebhookTestPresets,
  verifySimulatedWebhookRequest,
  WEBHOOK_MAX_BODY_BYTES,
  type WebhookSimulationMode,
  type WebhookSimulationResponse,
} from "./webhook-simulator"
import type { Dashboard } from "./schema"
import type { ObservationWindow } from "./time-window"
import "./lazy-style-boundary.css?events-view"
import styles from "./events-view.module.css"

const CATEGORIES: WorkspaceEventCategory[] = [
  "incident",
  "deployment",
  "release",
  "alert",
  "maintenance",
  "annotation",
]

const LOCAL_SIMULATOR_KEY = "paprika-local-webhook-simulator-test-key"

function toLocalDatetimeInput(ms: number): string {
  const d = new Date(ms)
  const pad = (n: number) => String(n).padStart(2, "0")
  return `${d.getFullYear()}-${pad(d.getMonth() + 1)}-${pad(d.getDate())}T${pad(d.getHours())}:${pad(d.getMinutes())}`
}

function makeDeliveryId(prefix = "sim"): string {
  return `${prefix}-${Date.now().toString(36)}-${Math.random().toString(36).slice(2, 6)}`
}

type EventsTab = "hierarchy" | "mapping" | "webhook"
type KpiFilter = "all" | "incidents" | "correlated" | "mapped"

export interface EventsViewProps {
  dashboards: readonly Dashboard[]
  applications?: readonly ApplicationRef[]
  onOpenApplication?: (ref: ApplicationRef) => void
  onOpenDashboard: (
    dashboardId: string,
    app?: ApplicationRef,
    options?: {
      window?: ObservationWindow
      extraVariables?: Record<string, string>
      service?: string
    },
  ) => void
  onOpenAlert?: (alertId: string, app?: ApplicationRef) => void
  onClose?: () => void
}

export function EventsView({
  dashboards,
  applications = [],
  onOpenApplication,
  onOpenDashboard,
  onOpenAlert,
}: EventsViewProps) {
  const {
    events,
    alertRules,
    showChartEvents,
    setShowChartEvents,
    saveEvent,
    deleteEvent,
  } = useWorkspaceOperations()

  const [activeTab, setActiveTab] = useState<EventsTab>("hierarchy")
  const [kpiFilter, setKpiFilter] = useState<KpiFilter>("all")
  const [search, setSearch] = useState("")
  const [categoryFilter, setCategoryFilter] = useState<WorkspaceEventCategory | "all">("all")
  const [appFilter, setAppFilter] = useState("all")
  const [dashboardFilter, setDashboardFilter] = useState("all")
  const [tagFilter, setTagFilter] = useState<string | null>(null)

  // Track explicitly toggled expansions; by default, incidents/critical events or events with firing alerts start expanded
  const [expandOverrides, setExpandOverrides] = useState<Record<string, boolean>>({})
  const [mappingEventId, setMappingEventId] = useState<string | null>(null)
  const [alertPinEventId, setAlertPinEventId] = useState<string | null>(null)
  const [selectedMappingDashId, setSelectedMappingDashId] = useState<string>(
    () => dashboards[0]?.id ?? "service-overview",
  )

  // Composer / editor state
  const [composerOpen, setComposerOpen] = useState(false)
  const [editingEventId, setEditingEventId] = useState<string | null>(null)
  const [title, setTitle] = useState("")
  const [category, setCategory] = useState<WorkspaceEventCategory>("incident")
  const [severity, setSeverity] = useState<WorkspaceEventSeverity>("critical")
  const [selectedAppKey, setSelectedAppKey] = useState("")
  const [service, setService] = useState("")
  const [mappedDashIds, setMappedDashIds] = useState<string[]>([])
  const [isRange, setIsRange] = useState(false)
  const [startLocal, setStartLocal] = useState(() => toLocalDatetimeInput(Date.now() - 15 * 60_000))
  const [endLocal, setEndLocal] = useState(() => toLocalDatetimeInput(Date.now() - 5 * 60_000))
  const [tagsText, setTagsText] = useState("")
  const [description, setDescription] = useState("")
  const [formError, setFormError] = useState("")
  const [saving, setSaving] = useState(false)

  // Webhook simulator state
  const webhookPresets = useMemo(() => buildWebhookTestPresets(), [])
  const [simPresetId, setSimPresetId] = useState("deploy")
  const [simBody, setSimBody] = useState(() =>
    webhookPresets[0].buildBody(dashboards[0]?.id ?? "service-overview"),
  )
  const [simMode, setSimMode] = useState<WebhookSimulationMode>("valid")
  const [simDeliveryId, setSimDeliveryId] = useState(() => makeDeliveryId("deploy"))
  const [simRunning, setSimRunning] = useState(false)
  const [simResponse, setSimResponse] = useState<WebhookSimulationResponse | null>(null)
  const [webhookCopied, setWebhookCopied] = useState(false)
  const seenDeliveriesRef = useRef<Set<string>>(new Set())

  const timeFormat = useMemo(
    () =>
      new Intl.DateTimeFormat(undefined, {
        month: "short",
        day: "numeric",
        hour: "2-digit",
        minute: "2-digit",
      }),
    [],
  )

  const correlationTree = useMemo(
    () => buildEventCorrelationTree(events, alertRules, dashboards, applications),
    [events, alertRules, dashboards, applications],
  )

  // Summary metrics
  const kpis = useMemo(() => {
    const total = correlationTree.length
    const incidents = correlationTree.filter(
      (n) => n.event.category === "incident" || n.event.severity === "critical",
    ).length
    const withAlerts = correlationTree.filter((n) => n.correlatedAlerts.length > 0).length
    const totalFiringCorrelated = correlationTree.reduce((sum, n) => sum + n.firingAlertCount, 0)
    const mapped = correlationTree.filter((n) => n.mappedDashboardIds.length > 0).length
    return { total, incidents, withAlerts, totalFiringCorrelated, mapped }
  }, [correlationTree])

  // Tag counts for quick pastel filter strip
  const tagCounts = useMemo(() => {
    const counts = new Map<string, number>()
    for (const node of correlationTree) {
      for (const tag of node.event.tags) {
        const key = tag.trim().toLowerCase()
        if (!key) continue
        counts.set(key, (counts.get(key) ?? 0) + 1)
      }
    }
    return [...counts.entries()]
      .sort((a, b) => b[1] - a[1] || a[0].localeCompare(b[0]))
      .slice(0, 14)
  }, [correlationTree])

  const filteredNodes = useMemo(() => {
    const q = search.trim().toLowerCase()
    return correlationTree.filter((node) => {
      if (
        kpiFilter === "incidents" &&
        node.event.category !== "incident" &&
        node.event.severity !== "critical"
      ) {
        return false
      }
      if (kpiFilter === "correlated" && node.correlatedAlerts.length === 0) {
        return false
      }
      if (kpiFilter === "mapped" && node.mappedDashboardIds.length === 0) {
        return false
      }
      if (categoryFilter !== "all" && node.event.category !== categoryFilter) {
        return false
      }
      if (appFilter !== "all") {
        const nodeApp = node.application ? formatApplicationRef(node.application) : ""
        if (nodeApp !== appFilter) return false
      }
      if (dashboardFilter !== "all") {
        const matchesDash =
          node.mappedDashboardIds.includes(dashboardFilter) ||
          node.dashboards.some((d) => d.dashboard.id === dashboardFilter) ||
          node.correlatedAlerts.some((a) =>
            a.dashboards.some((d) => d.dashboard.id === dashboardFilter),
          )
        if (!matchesDash) return false
      }
      if (tagFilter && !node.event.tags.some((t) => t.toLowerCase() === tagFilter)) {
        return false
      }
      if (q) {
        const hay = [
          node.event.title,
          node.event.description ?? "",
          node.event.service ?? "",
          node.application ? formatApplicationRef(node.application) : "",
          ...node.event.tags,
          ...node.correlatedAlerts.map((a) => a.rule.name),
          ...node.dashboards.map((d) => d.dashboard.title),
        ]
          .join(" ")
          .toLowerCase()
        if (!hay.includes(q)) return false
      }
      return true
    })
  }, [
    correlationTree,
    kpiFilter,
    categoryFilter,
    appFilter,
    dashboardFilter,
    tagFilter,
    search,
  ])

  const isNodeExpanded = (eventId: string, defaultExpanded: boolean) => {
    if (eventId in expandOverrides) return expandOverrides[eventId]
    return defaultExpanded
  }

  const toggleExpand = (eventId: string, currentExpanded: boolean) => {
    setExpandOverrides((prev) => ({ ...prev, [eventId]: !currentExpanded }))
  }

  const expandAll = () => {
    const next: Record<string, boolean> = {}
    for (const n of correlationTree) next[n.event.id] = true
    setExpandOverrides(next)
  }

  const collapseAll = () => {
    const next: Record<string, boolean> = {}
    for (const n of correlationTree) next[n.event.id] = false
    setExpandOverrides(next)
  }

  const openNewComposer = () => {
    setEditingEventId(null)
    setTitle("")
    setCategory("incident")
    setSeverity("critical")
    setSelectedAppKey(applications[0] ? formatApplicationRef(applications[0]) : "")
    setService(applications[0]?.name ?? "")
    setMappedDashIds(dashboards[0] ? [dashboards[0].id] : [])
    setIsRange(false)
    setStartLocal(toLocalDatetimeInput(Date.now() - 10 * 60_000))
    setEndLocal(toLocalDatetimeInput(Date.now() - 2 * 60_000))
    setTagsText("")
    setDescription("")
    setFormError("")
    setComposerOpen(true)
  }

  const openEditComposer = (event: StoredEvent) => {
    setEditingEventId(event.id)
    setTitle(event.title)
    setCategory(event.category)
    setSeverity(event.severity)
    setSelectedAppKey(event.application ? formatApplicationRef(event.application) : "")
    setService(event.service ?? "")
    setMappedDashIds(getEventMappedDashboardIds(event))
    setIsRange(Boolean(event.endTimestamp))
    setStartLocal(toLocalDatetimeInput(Date.parse(event.timestamp)))
    setEndLocal(
      toLocalDatetimeInput(
        event.endTimestamp ? Date.parse(event.endTimestamp) : Date.parse(event.timestamp) + 8 * 60_000,
      ),
    )
    setTagsText(event.tags.join(", "))
    setDescription(event.description ?? "")
    setFormError("")
    setComposerOpen(true)
  }

  const handleSaveComposer = async (e: FormEvent) => {
    e.preventDefault()
    const startMs = Date.parse(startLocal)
    const endMs = isRange ? Date.parse(endLocal) : undefined
    const appRef = selectedAppKey ? parseApplicationRef(selectedAppKey) : undefined
    const existing = editingEventId ? events.find((ev) => ev.id === editingEventId) : undefined

    const draft = {
      ...(editingEventId ? { id: editingEventId } : {}),
      title,
      category,
      severity,
      timestamp: Number.isFinite(startMs) ? new Date(startMs).toISOString() : "",
      ...(isRange && endMs !== undefined && Number.isFinite(endMs)
        ? { endTimestamp: new Date(endMs).toISOString() }
        : {}),
      dashboardId: mappedDashIds[0],
      dashboardIds: mappedDashIds,
      linkedAlertIds: existing?.linkedAlertIds,
      application: appRef,
      service: service.trim() || appRef?.name || undefined,
      tags: tagsText
        .split(",")
        .map((t) => t.trim())
        .filter(Boolean),
      description: description.trim() || undefined,
      source: existing?.source ?? ("manual" as const),
    }

    const invalid = validateStoredEventDraft(draft)
    if (invalid) {
      setFormError(invalid)
      return
    }
    setFormError("")
    setSaving(true)
    try {
      await saveEvent(draft)
      setComposerOpen(false)
      setEditingEventId(null)
      if (!showChartEvents) setShowChartEvents(true)
    } finally {
      setSaving(false)
    }
  }

  const handleToggleDashboardOnEvent = async (event: StoredEvent, dashboardId: string) => {
    await saveEvent(toggleEventDashboardMapping(event, dashboardId))
  }

  const handleToggleAlertPinOnEvent = async (event: StoredEvent, alertRuleId: string) => {
    await saveEvent(toggleEventAlertLink(event, alertRuleId))
  }

  // Webhook simulator helpers
  const simBodyBytes = useMemo(() => new TextEncoder().encode(simBody).byteLength, [simBody])

  const webhookCurlSnippet = useMemo(() => {
    const safeDash = (dashboards[0]?.id ?? "service-overview").replace(/[^a-zA-Z0-9._-]/g, "")
    return [
      `TS="$(date +%s)"`,
      `BODY='{"title":"Deploy payments v4.13.0","category":"deployment","severity":"info","service":"payments","dashboardIds":["${safeDash}","example-paprika-storefront-reliability"],"tags":["deploy","payments","canary"]}'`,
      `SIG="sha256=$(printf '%s.%s' "$TS" "$BODY" | openssl dgst -sha256 -hmac "$PAPRIKA_EVENTS_WEBHOOK_SECRET" | awk '{print $2}')"`,
      ``,
      `curl --fail -X POST "https://paprika.example.com/api/events/ingest" \\`,
      `  -H "Content-Type: application/json" \\`,
      `  -H "X-Paprika-Timestamp: $TS" \\`,
      `  -H "X-Paprika-Signature-256: $SIG" \\`,
      `  -H "X-Paprika-Delivery: deploy-payments-v4.13.0" \\`,
      `  --data "$BODY"`,
    ].join("\n")
  }, [dashboards])

  const runWebhookSimulation = async () => {
    if (simRunning) return
    setSimRunning(true)
    try {
      const seen = new Set(seenDeliveriesRef.current)
      if (simMode === "duplicate_delivery" && simDeliveryId.trim()) {
        seen.add(simDeliveryId.trim())
      }
      const res = await verifySimulatedWebhookRequest({
        rawBody: simBody,
        serverSecret: LOCAL_SIMULATOR_KEY,
        mode: simMode,
        deliveryId: simDeliveryId.trim() || makeDeliveryId("sim"),
        seenDeliveryIds: seen,
      })
      setSimResponse(res)
      if (res.status === 201 && res.acceptedEvents.length > 0) {
        if (simDeliveryId.trim()) seenDeliveriesRef.current.add(simDeliveryId.trim())
        for (const evt of res.acceptedEvents) {
          await saveEvent({
            id: evt.id,
            title: evt.title,
            description: evt.description,
            category: evt.category,
            severity: evt.severity,
            timestamp: evt.timestamp,
            endTimestamp: evt.endTimestamp,
            tags: evt.tags,
            dashboardId: evt.dashboardId,
            dashboardIds: evt.dashboardId ? [evt.dashboardId] : undefined,
            service: evt.service,
            author: evt.author,
            source: "webhook",
          })
        }
        if (!showChartEvents) setShowChartEvents(true)
      }
    } finally {
      setSimRunning(false)
    }
  }

  const selectedMappingDash = useMemo(
    () => dashboards.find((d) => d.id === selectedMappingDashId) ?? dashboards[0],
    [dashboards, selectedMappingDashId],
  )

  const previewTags = useMemo(
    () =>
      tagsText
        .split(",")
        .map((t) => t.trim())
        .filter(Boolean)
        .slice(0, 8),
    [tagsText],
  )

  return (
    <div className={styles.page} data-events-dedicated-view="">
      {/* Header */}
      <header className={styles.header}>
        <div className={styles.titleGroup}>
          <h1>Events &amp; Correlation</h1>
          <p>
            Trace operational events through auto-correlated alerts directly into mapped dashboards and focused time windows.
          </p>
        </div>
        <div className={styles.headerActions}>
          <GammaButton
            size="sm"
            variant="secondary"
            onClick={() => setShowChartEvents(!showChartEvents)}
          >
            {showChartEvents ? <Eye size={14} /> : <EyeOff size={14} />}
            Chart overlays: {showChartEvents ? "On" : "Off"}
          </GammaButton>
          <GammaButton size="sm" variant="primary" onClick={openNewComposer}>
            <Plus size={14} /> Record event
          </GammaButton>
        </div>
      </header>

      {/* KPI Summary Strip */}
      <div className={styles.kpiGrid} role="group" aria-label="Event summary filters">
        <button
          type="button"
          className={styles.kpiCard}
          data-active={kpiFilter === "all"}
          onClick={() => {
            setKpiFilter("all")
            setActiveTab("hierarchy")
          }}
        >
          <span className={styles.kpiLabel}>Total events</span>
          <span className={styles.kpiValue}>{kpis.total}</span>
          <span className={styles.kpiSub}>Across workspace &amp; apps</span>
        </button>

        <button
          type="button"
          className={styles.kpiCard}
          data-active={kpiFilter === "incidents"}
          onClick={() => {
            setKpiFilter((c) => (c === "incidents" ? "all" : "incidents"))
            setActiveTab("hierarchy")
          }}
        >
          <span className={styles.kpiLabel}>Critical &amp; incidents</span>
          <span className={styles.kpiValue} data-tone={kpis.incidents > 0 ? "critical" : undefined}>
            {kpis.incidents}
          </span>
          <span className={styles.kpiSub}>Active &amp; recent impact windows</span>
        </button>

        <button
          type="button"
          className={styles.kpiCard}
          data-active={kpiFilter === "correlated"}
          onClick={() => {
            setKpiFilter((c) => (c === "correlated" ? "all" : "correlated"))
            setActiveTab("hierarchy")
          }}
        >
          <span className={styles.kpiLabel}>Correlated with alerts</span>
          <span className={styles.kpiValue} data-tone={kpis.totalFiringCorrelated > 0 ? "warning" : undefined}>
            {kpis.withAlerts}
          </span>
          <span className={styles.kpiSub}>
            {kpis.totalFiringCorrelated} nested firing alert{kpis.totalFiringCorrelated === 1 ? "" : "s"}
          </span>
        </button>

        <button
          type="button"
          className={styles.kpiCard}
          data-active={kpiFilter === "mapped"}
          onClick={() => {
            setKpiFilter((c) => (c === "mapped" ? "all" : "mapped"))
            setActiveTab("hierarchy")
          }}
        >
          <span className={styles.kpiLabel}>Mapped to dashboards</span>
          <span className={styles.kpiValue} data-tone="healthy">
            {kpis.mapped}
          </span>
          <span className={styles.kpiSub}>Explicit dashboard chart bindings</span>
        </button>
      </div>

      {/* Create / Edit Event Composer */}
      {composerOpen && (
        <form className={styles.composerCard} onSubmit={(e) => void handleSaveComposer(e)}>
          <div className={styles.composerHeader}>
            <h2>{editingEventId ? "Edit event & dashboard mapping" : "Record operational event"}</h2>
            <GammaButton
              iconOnly
              size="sm"
              variant="quiet"
              type="button"
              aria-label="Close event form"
              onClick={() => setComposerOpen(false)}
            >
              <X size={15} />
            </GammaButton>
          </div>

          <div className={styles.formGrid}>
            <label className={styles.field}>
              <span className={styles.fieldLabel}>Event title</span>
              <input
                className={styles.input}
                aria-label="Event title"
                placeholder="e.g. Payments canary rollout v4.13"
                value={title}
                onChange={(e) => setTitle(e.target.value)}
                required
              />
            </label>
            <label className={styles.field}>
              <span className={styles.fieldLabel}>Category</span>
              <select
                className={styles.select}
                aria-label="Event category"
                value={category}
                onChange={(e) => {
                  const next = e.target.value as WorkspaceEventCategory
                  setCategory(next)
                  setSeverity(EVENT_CATEGORY_META[next].defaultSeverity)
                }}
              >
                {CATEGORIES.map((cat) => (
                  <option key={cat} value={cat}>
                    {EVENT_CATEGORY_META[cat].label}
                  </option>
                ))}
              </select>
            </label>
            <label className={styles.field}>
              <span className={styles.fieldLabel}>Severity</span>
              <select
                className={styles.select}
                aria-label="Event severity"
                value={severity}
                onChange={(e) => setSeverity(e.target.value as WorkspaceEventSeverity)}
              >
                <option value="info">Info</option>
                <option value="warning">Warning</option>
                <option value="critical">Critical</option>
              </select>
            </label>
          </div>

          <div className={styles.formGrid}>
            <label className={styles.field}>
              <span className={styles.fieldLabel}>Paprika application (for alert auto-correlation)</span>
              <select
                className={styles.select}
                aria-label="Event application"
                value={selectedAppKey}
                onChange={(e) => {
                  setSelectedAppKey(e.target.value)
                  const parsed = parseApplicationRef(e.target.value)
                  if (parsed && !service) setService(parsed.name)
                }}
              >
                <option value="">Workspace-wide (no app)</option>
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
            <label className={styles.field}>
              <span className={styles.fieldLabel}>Service</span>
              <input
                className={styles.input}
                aria-label="Event service"
                placeholder="e.g. payments"
                value={service}
                onChange={(e) => setService(e.target.value)}
              />
            </label>
            <label className={styles.field}>
              <span className={styles.fieldLabel}>Start time</span>
              <input
                type="datetime-local"
                className={styles.input}
                aria-label="Event start time"
                value={startLocal}
                onChange={(e) => setStartLocal(e.target.value)}
              />
            </label>
            <div className={styles.field}>
              <span className={styles.fieldLabel}>Duration window</span>
              <label style={{ display: "inline-flex", alignItems: "center", gap: 6, fontSize: 12, paddingTop: 6 }}>
                <input
                  type="checkbox"
                  checked={isRange}
                  onChange={(e) => setIsRange(e.target.checked)}
                />
                Include end time (shaded range)
              </label>
              {isRange && (
                <input
                  type="datetime-local"
                  className={styles.input}
                  aria-label="Event end time"
                  value={endLocal}
                  onChange={(e) => setEndLocal(e.target.value)}
                />
              )}
            </div>
          </div>

          <div className={styles.field}>
            <span className={styles.fieldLabel}>
              Map to dashboards ({mappedDashIds.length} selected — event markers render on every selected dashboard)
            </span>
            <div className={styles.dashCheckGrid}>
              {dashboards.slice(0, 12).map((dash) => {
                const checked = mappedDashIds.includes(dash.id)
                return (
                  <label key={dash.id} className={styles.dashCheckItem} data-checked={checked}>
                    <input
                      type="checkbox"
                      checked={checked}
                      onChange={() =>
                        setMappedDashIds((prev) =>
                          prev.includes(dash.id)
                            ? prev.filter((id) => id !== dash.id)
                            : [...prev, dash.id],
                        )
                      }
                    />
                    <span title={dash.title}>{dash.title}</span>
                  </label>
                )
              })}
            </div>
          </div>

          <div className={styles.formGrid}>
            <label className={styles.field}>
              <span className={styles.fieldLabel}>Tags (comma-separated)</span>
              <input
                className={styles.input}
                aria-label="Event tags"
                placeholder="incident, payments, postgres"
                value={tagsText}
                onChange={(e) => setTagsText(e.target.value)}
              />
              {previewTags.length > 0 && (
                <div className={styles.tagRow} style={{ marginTop: 4 }}>
                  {previewTags.map((t) => (
                    <TagBadge key={t} tag={t} size="xs" showDot />
                  ))}
                </div>
              )}
            </label>
            <label className={styles.field}>
              <span className={styles.fieldLabel}>Description / impact summary</span>
              <textarea
                className={styles.textarea}
                aria-label="Event description"
                placeholder="Release SHA, incident symptoms, or remediation notes…"
                value={description}
                onChange={(e) => setDescription(e.target.value)}
              />
            </label>
          </div>

          {formError && (
            <p className={styles.formError} role="alert">
              {formError}
            </p>
          )}

          <div style={{ display: "flex", justifyContent: "flex-end", gap: 8 }}>
            <GammaButton size="sm" variant="quiet" type="button" onClick={() => setComposerOpen(false)}>
              Cancel
            </GammaButton>
            <GammaButton size="sm" variant="primary" type="submit" disabled={saving}>
              {saving ? "Saving…" : editingEventId ? "Save changes" : "Create event"}
            </GammaButton>
          </div>
        </form>
      )}

      {/* Tabs */}
      <div className={styles.tabs} role="tablist" aria-label="Events sections">
        <button
          type="button"
          role="tab"
          aria-selected={activeTab === "hierarchy"}
          className={styles.tab}
          onClick={() => setActiveTab("hierarchy")}
        >
          <GitBranch size={14} aria-hidden="true" />
          Event Hierarchy ({filteredNodes.length})
        </button>
        <button
          type="button"
          role="tab"
          aria-selected={activeTab === "mapping"}
          className={styles.tab}
          onClick={() => setActiveTab("mapping")}
        >
          <LayoutDashboard size={14} aria-hidden="true" />
          Dashboard Mapping ({dashboards.length})
        </button>
        <button
          type="button"
          role="tab"
          aria-selected={activeTab === "webhook"}
          className={styles.tab}
          onClick={() => setActiveTab("webhook")}
        >
          <Webhook size={14} aria-hidden="true" />
          Webhook &amp; API Ingest
        </button>
      </div>

      {/* TAB 1: EVENT -> ALERTS -> DASHBOARDS HIERARCHY */}
      {activeTab === "hierarchy" && (
        <>
          <div className={styles.filterToolbar}>
            <div className={styles.searchWrap}>
              <Search size={14} className={styles.searchIcon} aria-hidden="true" />
              <input
                type="search"
                className={styles.searchInput}
                aria-label="Filter events"
                placeholder="Filter events, correlated alerts, dashboards, tags…"
                value={search}
                onChange={(e) => setSearch(e.target.value)}
              />
            </div>

            <select
              className={styles.select}
              aria-label="Filter by category"
              value={categoryFilter}
              onChange={(e) => setCategoryFilter(e.target.value as WorkspaceEventCategory | "all")}
            >
              <option value="all">All categories</option>
              {CATEGORIES.map((cat) => (
                <option key={cat} value={cat}>
                  {EVENT_CATEGORY_META[cat].label}
                </option>
              ))}
            </select>

            <select
              className={styles.select}
              aria-label="Filter by application"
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

            <select
              className={styles.select}
              aria-label="Filter by dashboard"
              value={dashboardFilter}
              onChange={(e) => setDashboardFilter(e.target.value)}
            >
              <option value="all">All dashboards</option>
              {dashboards.map((dash) => (
                <option key={dash.id} value={dash.id}>
                  {dash.title}
                </option>
              ))}
            </select>

            <div className={styles.toolbarSpacer}>
              <GammaButton size="sm" variant="quiet" onClick={expandAll}>
                Expand all
              </GammaButton>
              <GammaButton size="sm" variant="quiet" onClick={collapseAll}>
                Collapse all
              </GammaButton>
            </div>

            {(kpiFilter !== "all" ||
              categoryFilter !== "all" ||
              appFilter !== "all" ||
              dashboardFilter !== "all" ||
              tagFilter !== null ||
              search.trim() !== "") && (
              <GammaButton
                size="sm"
                variant="quiet"
                onClick={() => {
                  setKpiFilter("all")
                  setCategoryFilter("all")
                  setAppFilter("all")
                  setDashboardFilter("all")
                  setTagFilter(null)
                  setSearch("")
                }}
              >
                Reset filters
              </GammaButton>
            )}
          </div>

          {tagCounts.length > 0 && (
            <div className={styles.tagFilterStrip} role="group" aria-label="Filter events by tag">
              <span className={styles.tagFilterLabel}>
                <TagIcon size={12} aria-hidden="true" /> Tags:
              </span>
              {tagCounts.map(([tag, count]) => (
                <TagBadge
                  key={tag}
                  tag={tag}
                  size="sm"
                  showDot
                  active={tagFilter === tag}
                  count={count}
                  onClick={() => setTagFilter((cur) => (cur === tag ? null : tag))}
                />
              ))}
            </div>
          )}

          {filteredNodes.length === 0 ? (
            <div className={styles.emptyState}>
              No events match the active filters. Record a new event or clear filters above.
            </div>
          ) : (
            <ul className={styles.treeList} aria-label="Event correlation hierarchy">
              {filteredNodes.map((node, index) => {
                const { event, correlatedAlerts, dashboards: eventDashboards, focusWindow, application } = node
                const defaultExpanded =
                  index < 3 ||
                  node.firingAlertCount > 0 ||
                  event.category === "incident" ||
                  event.severity === "critical"
                const expanded = isNodeExpanded(event.id, defaultExpanded)
                const primaryDash = eventDashboards[0]
                const winShort = formatFocusWindowShort(focusWindow)
                const isMappingOpen = mappingEventId === event.id
                const isPinAlertOpen = alertPinEventId === event.id

                return (
                  <li
                    key={event.id}
                    className={styles.eventNode}
                    data-severity={event.severity}
                    data-event-tree-node={event.id}
                  >
                    {/* LEVEL 1: EVENT ROW */}
                    <div className={styles.eventRow}>
                      <div className={styles.eventMain}>
                        <button
                          type="button"
                          className={styles.expandBtn}
                          aria-expanded={expanded}
                          aria-label={`${expanded ? "Collapse" : "Expand"} ${event.title} correlation tree`}
                          onClick={() => toggleExpand(event.id, expanded)}
                        >
                          {expanded ? <ChevronDown size={14} /> : <ChevronRight size={14} />}
                        </button>

                        <div className={styles.eventInfo}>
                          <div className={styles.eventTitleLine}>
                            <button
                              type="button"
                              className={styles.eventTitleBtn}
                              onClick={() => toggleExpand(event.id, expanded)}
                            >
                              {event.title}
                            </button>
                            <span className={styles.severityBadge} data-severity={event.severity}>
                              {EVENT_CATEGORY_META[event.category].label} · {event.severity}
                            </span>
                            <span
                              className={styles.chainPill}
                              data-firing={node.firingAlertCount > 0}
                              title="Event → Correlated alerts → Linked dashboards"
                            >
                              {correlatedAlerts.length} alert{correlatedAlerts.length === 1 ? "" : "s"}
                              {node.firingAlertCount > 0 ? ` (${node.firingAlertCount} firing)` : ""} →{" "}
                              {node.totalLinkedDashboards} board{node.totalLinkedDashboards === 1 ? "" : "s"}
                            </span>
                          </div>

                          <div className={styles.eventMeta}>
                            <span style={{ display: "inline-flex", alignItems: "center", gap: 4 }}>
                              <CalendarClock size={12} aria-hidden="true" />
                              {timeFormat.format(new Date(event.timestamp))}
                              {event.endTimestamp ? ` → ${timeFormat.format(new Date(event.endTimestamp))}` : ""}
                            </span>
                            {winShort && <span>· focus {winShort}</span>}
                            {application && (
                              <button
                                type="button"
                                className={styles.appLinkBtn}
                                onClick={() => onOpenApplication?.(application)}
                              >
                                <Layers size={11} aria-hidden="true" />
                                {formatApplicationRef(application)}
                                <ArrowUpRight size={10} aria-hidden="true" />
                              </button>
                            )}
                            {event.author && <span>· {event.author}</span>}
                            <span>· {event.source}</span>
                          </div>

                          {event.description && <p className={styles.eventDesc}>{event.description}</p>}

                          {event.tags.length > 0 && (
                            <div className={styles.tagRow}>
                              {event.tags.map((tag) => (
                                <TagBadge
                                  key={tag}
                                  tag={tag}
                                  size="xs"
                                  showDot
                                  active={tagFilter === tag.toLowerCase()}
                                  onClick={() =>
                                    setTagFilter((cur) =>
                                      cur === tag.toLowerCase() ? null : tag.toLowerCase(),
                                    )
                                  }
                                />
                              ))}
                            </div>
                          )}
                        </div>
                      </div>

                      <div className={styles.eventActions}>
                        {primaryDash && (
                          <GammaButton
                            size="sm"
                            variant="primary"
                            onClick={() =>
                              onOpenDashboard(primaryDash.dashboard.id, application, {
                                window: focusWindow,
                                service: event.service ?? application?.name,
                              })
                            }
                          >
                            <LayoutDashboard size={13} aria-hidden="true" />
                            Focus {primaryDash.dashboard.title}
                            <ArrowUpRight size={12} aria-hidden="true" />
                          </GammaButton>
                        )}
                        <GammaButton
                          size="sm"
                          variant={isMappingOpen ? "secondary" : "quiet"}
                          aria-expanded={isMappingOpen}
                          onClick={() => {
                            setAlertPinEventId(null)
                            setMappingEventId((cur) => (cur === event.id ? null : event.id))
                          }}
                        >
                          <Link2 size={13} aria-hidden="true" />
                          Map dashboards ({node.mappedDashboardIds.length})
                        </GammaButton>
                        <GammaButton
                          size="sm"
                          variant={isPinAlertOpen ? "secondary" : "quiet"}
                          aria-expanded={isPinAlertOpen}
                          onClick={() => {
                            setMappingEventId(null)
                            setAlertPinEventId((cur) => (cur === event.id ? null : event.id))
                          }}
                        >
                          <Pin size={12} aria-hidden="true" />
                          Pin alerts
                        </GammaButton>
                        <GammaButton
                          iconOnly
                          size="sm"
                          variant="quiet"
                          aria-label={`Edit event ${event.title}`}
                          onClick={() => openEditComposer(event)}
                        >
                          <Pencil size={13} />
                        </GammaButton>
                        <GammaButton
                          iconOnly
                          size="sm"
                          variant="quiet"
                          aria-label={`Delete event ${event.title}`}
                          onClick={() => void deleteEvent(event.id)}
                        >
                          <Trash2 size={13} />
                        </GammaButton>
                      </div>
                    </div>

                    {/* INLINE MULTI-DASHBOARD MAPPER */}
                    {isMappingOpen && (
                      <div className={styles.inlineConfigPanel} data-event-dashboard-mapper="">
                        <div className={styles.inlineConfigHeader}>
                          <span>
                            Configure mapped dashboards for &ldquo;{event.title}&rdquo; — checked dashboards show this event on charts and link directly here.
                          </span>
                          <GammaButton size="sm" variant="quiet" onClick={() => setMappingEventId(null)}>
                            Done
                          </GammaButton>
                        </div>
                        <div className={styles.dashCheckGrid}>
                          {dashboards.map((dash) => {
                            const checked = node.mappedDashboardIds.includes(dash.id)
                            return (
                              <label key={dash.id} className={styles.dashCheckItem} data-checked={checked}>
                                <input
                                  type="checkbox"
                                  checked={checked}
                                  onChange={() => void handleToggleDashboardOnEvent(event, dash.id)}
                                />
                                <span title={dash.title}>{dash.title}</span>
                              </label>
                            )
                          })}
                        </div>
                      </div>
                    )}

                    {/* INLINE PIN ALERTS DRAWER */}
                    {isPinAlertOpen && (
                      <div className={styles.inlineConfigPanel} data-event-alert-linker="">
                        <div className={styles.inlineConfigHeader}>
                          <span>
                            Pin alert rules to &ldquo;{event.title}&rdquo; (auto-correlated rules already nest automatically).
                          </span>
                          <GammaButton size="sm" variant="quiet" onClick={() => setAlertPinEventId(null)}>
                            Done
                          </GammaButton>
                        </div>
                        <div className={styles.dashCheckGrid}>
                          {alertRules.map((rule) => {
                            const pinned = (event.linkedAlertIds ?? []).includes(rule.id)
                            return (
                              <label key={rule.id} className={styles.dashCheckItem} data-checked={pinned}>
                                <input
                                  type="checkbox"
                                  checked={pinned}
                                  onChange={() => void handleToggleAlertPinOnEvent(event, rule.id)}
                                />
                                <span title={rule.name}>
                                  {rule.name} ({rule.state})
                                </span>
                              </label>
                            )
                          })}
                        </div>
                      </div>
                    )}

                    {/* LEVEL 2 & LEVEL 3: NESTED ALERTS -> DASHBOARDS */}
                    {expanded && (
                      <div className={styles.nestedBody} data-event-nested-tree="">
                        {/* BRANCH A: AUTO-CORRELATED ALERTS -> NESTED DASHBOARDS */}
                        <div className={styles.treeBranch}>
                          <div className={styles.branchHeader}>
                            <span className={styles.branchHeaderLeft}>
                              <BellRing size={12} aria-hidden="true" />
                              Correlated Alerts ({correlatedAlerts.length})
                            </span>
                            <span>Auto-correlated by app, service, dashboard, tags &amp; window</span>
                          </div>

                          {correlatedAlerts.length === 0 ? (
                            <div
                              style={{
                                fontSize: 12,
                                color: "var(--gamma-muted)",
                                padding: "6px 10px",
                                border: "1px dashed var(--gamma-border)",
                                borderRadius: 6,
                              }}
                            >
                              No alert rules auto-correlated with this event yet. Use &ldquo;Pin alerts&rdquo; above to link one manually.
                            </div>
                          ) : (
                            correlatedAlerts.map((alertNode) => {
                              const { rule, reasons, dashboards: alertDashboards, isExplicit } = alertNode
                              const rollup = computeRuleRollupStats(rule)
                              return (
                                <div
                                  key={rule.id}
                                  className={styles.alertNodeCard}
                                  data-state={rule.state}
                                  data-nested-alert-id={rule.id}
                                >
                                  <div className={styles.alertNodeTop}>
                                    <div className={styles.alertNodeLeft}>
                                      <AlertVisualBadge
                                        visual={rule.visual}
                                        severity={rule.severity}
                                        state={rule.state}
                                        size="sm"
                                      />
                                      <div style={{ minWidth: 0, flex: 1 }}>
                                        <div style={{ display: "flex", flexWrap: "wrap", alignItems: "center", gap: 6 }}>
                                          <button
                                            type="button"
                                            className={styles.alertTitleBtn}
                                            onClick={() => onOpenAlert?.(rule.id, rule.application ?? application)}
                                          >
                                            {rule.name}
                                          </button>
                                          <span className={styles.statePill} data-state={rule.state}>
                                            {rule.state}
                                          </span>
                                          <span style={{ fontSize: 11, fontFamily: "var(--gamma-font-code, monospace)", color: "var(--gamma-muted)" }}>
                                            {rule.operator} {rule.threshold}
                                            {rule.unit ? ` ${rule.unit}` : ""}
                                            {rule.lastValue !== undefined
                                              ? ` · now ${rule.lastValue}${rule.unit ? ` ${rule.unit}` : ""}`
                                              : ""}
                                            {rollup.totalOccurrences > 1 ? ` · ${rollup.totalOccurrences}× rolled up` : ""}
                                          </span>
                                        </div>

                                        <div className={styles.reasonList}>
                                          {reasons.map((r) => (
                                            <span key={r} className={styles.reasonChip}>
                                              {r}
                                            </span>
                                          ))}
                                        </div>

                                        {rule.tags && rule.tags.length > 0 && (
                                          <div className={styles.tagRow} style={{ marginTop: 5 }}>
                                            {rule.tags.slice(0, 5).map((tag) => (
                                              <TagBadge key={tag} tag={tag} size="xs" />
                                            ))}
                                          </div>
                                        )}
                                      </div>
                                    </div>

                                    <div style={{ display: "flex", alignItems: "center", gap: 6, flexShrink: 0 }}>
                                      {isExplicit && (
                                        <GammaButton
                                          size="sm"
                                          variant="quiet"
                                          onClick={() => void handleToggleAlertPinOnEvent(event, rule.id)}
                                        >
                                          Unpin
                                        </GammaButton>
                                      )}
                                      <GammaButton
                                        size="sm"
                                        variant="secondary"
                                        onClick={() => onOpenAlert?.(rule.id, rule.application ?? application)}
                                      >
                                        Focus alert <ArrowUpRight size={12} aria-hidden="true" />
                                      </GammaButton>
                                    </div>
                                  </div>

                                  {/* LEVEL 3: DASHBOARDS NESTED DIRECTLY UNDER THIS ALERT */}
                                  {alertDashboards.length > 0 && (
                                    <div className={styles.level3Branch} data-nested-alert-dashboards="">
                                      <span className={styles.level3Label}>
                                        <LayoutDashboard size={11} aria-hidden="true" />
                                        Alert → Dashboards ({alertDashboards.length})
                                      </span>
                                      <div className={styles.dashChipRow}>
                                        {alertDashboards.map((target) => {
                                          const varSummary = Object.entries(target.variables)
                                            .map(([k, v]) => `${k}=${v}`)
                                            .join(" · ")
                                          return (
                                            <button
                                              key={`${rule.id}-${target.dashboard.id}`}
                                              type="button"
                                              className={styles.dashTargetBtn}
                                              onClick={() =>
                                                onOpenDashboard(
                                                  target.dashboard.id,
                                                  rule.application ?? application,
                                                  {
                                                    window: focusWindow,
                                                    service: rule.service ?? event.service ?? application?.name,
                                                  },
                                                )
                                              }
                                            >
                                              <LayoutDashboard size={13} aria-hidden="true" style={{ color: "var(--gamma-accent)", flexShrink: 0 }} />
                                              <span className={styles.dashTargetMeta}>
                                                <span className={styles.dashTargetTitle}>
                                                  {target.dashboard.title}
                                                  {target.panelId ? `#${target.panelId}` : ""}
                                                  {target.isExplicit ? (
                                                    <span className={styles.mappedBadge}>Primary</span>
                                                  ) : null}
                                                </span>
                                                <span className={styles.dashTargetSub}>
                                                  {[varSummary || "all variables", winShort ? `window ${winShort}` : undefined]
                                                    .filter(Boolean)
                                                    .join(" · ")}
                                                </span>
                                              </span>
                                              <ArrowUpRight size={13} aria-hidden="true" style={{ color: "var(--gamma-muted)", flexShrink: 0 }} />
                                            </button>
                                          )
                                        })}
                                      </div>
                                    </div>
                                  )}
                                </div>
                              )
                            })
                          )}
                        </div>

                        {/* BRANCH B: EVENT MAPPED & APP-BOUND DASHBOARDS */}
                        <div className={styles.treeBranch}>
                          <div className={styles.branchHeader}>
                            <span className={styles.branchHeaderLeft}>
                              <LayoutDashboard size={12} aria-hidden="true" />
                              Event → Dashboards ({eventDashboards.length})
                            </span>
                            <GammaButton
                              size="sm"
                              variant="quiet"
                              onClick={() => {
                                setAlertPinEventId(null)
                                setMappingEventId((cur) => (cur === event.id ? null : event.id))
                              }}
                            >
                              + Configure mapping
                            </GammaButton>
                          </div>

                          <div className={styles.dashChipRow}>
                            {eventDashboards.map((target) => {
                              const varSummary = Object.entries(target.variables)
                                .map(([k, v]) => `${k}=${v}`)
                                .join(" · ")
                              return (
                                <button
                                  key={`${event.id}-dash-${target.dashboard.id}`}
                                  type="button"
                                  className={styles.dashTargetBtn}
                                  onClick={() =>
                                    onOpenDashboard(target.dashboard.id, application, {
                                      window: focusWindow,
                                      service: event.service ?? application?.name,
                                    })
                                  }
                                >
                                  <LayoutDashboard size={13} aria-hidden="true" style={{ flexShrink: 0 }} />
                                  <span className={styles.dashTargetMeta}>
                                    <span className={styles.dashTargetTitle}>
                                      {target.dashboard.title}
                                      {target.isExplicit ? (
                                        <span className={styles.mappedBadge}>Mapped</span>
                                      ) : (
                                        <span className={styles.autoBadge}>App-bound</span>
                                      )}
                                    </span>
                                    <span className={styles.dashTargetSub}>
                                      {[varSummary || "all variables", winShort ? `window ${winShort}` : undefined]
                                        .filter(Boolean)
                                        .join(" · ")}
                                    </span>
                                  </span>
                                  <ArrowUpRight size={13} aria-hidden="true" style={{ color: "var(--gamma-muted)", flexShrink: 0 }} />
                                </button>
                              )
                            })}
                          </div>
                        </div>
                      </div>
                    )}
                  </li>
                )
              })}
            </ul>
          )}
        </>
      )}

      {/* TAB 2: DASHBOARD MAPPING MATRIX */}
      {activeTab === "mapping" && (
        <div className={styles.mappingGrid} data-events-dashboard-mapping="">
          <div className={styles.dashListCard}>
            <div className={styles.dashListHeader}>
              <span>Workspace Dashboards</span>
              <span style={{ color: "var(--gamma-muted)", fontWeight: 500 }}>{dashboards.length}</span>
            </div>
            <ul className={styles.dashListItems}>
              {dashboards.map((dash) => {
                const explicitCount = correlationTree.filter((n) =>
                  n.mappedDashboardIds.includes(dash.id),
                ).length
                const active = selectedMappingDash?.id === dash.id
                return (
                  <li key={dash.id}>
                    <button
                      type="button"
                      className={styles.dashListBtn}
                      data-active={active}
                      onClick={() => setSelectedMappingDashId(dash.id)}
                    >
                      <span style={{ overflow: "hidden", textOverflow: "ellipsis", whiteSpace: "nowrap" }}>
                        {dash.title}
                      </span>
                      <span
                        style={{
                          fontFamily: "var(--gamma-font-code, monospace)",
                          fontSize: 11,
                          color: explicitCount > 0 ? "var(--gamma-accent)" : "var(--gamma-muted)",
                          flexShrink: 0,
                        }}
                      >
                        {explicitCount} mapped
                      </span>
                    </button>
                  </li>
                )
              })}
            </ul>
          </div>

          {selectedMappingDash && (
            <div className={styles.mappingDetailCard}>
              <div style={{ display: "flex", flexWrap: "wrap", alignItems: "center", justifyContent: "space-between", gap: 8 }}>
                <div>
                  <h2 style={{ margin: 0, fontSize: 16, fontWeight: 600 }}>{selectedMappingDash.title}</h2>
                  <p style={{ margin: "3px 0 0", fontSize: 12, color: "var(--gamma-muted)" }}>
                    Toggle which events explicitly map to this dashboard&apos;s chart overlays and correlation links.
                  </p>
                </div>
                <GammaButton
                  size="sm"
                  variant="secondary"
                  onClick={() => onOpenDashboard(selectedMappingDash.id)}
                >
                  Open dashboard <ArrowUpRight size={13} />
                </GammaButton>
              </div>

              <div style={{ display: "flex", flexDirection: "column", gap: 8 }}>
                {correlationTree.map((node) => {
                  const isMapped = node.mappedDashboardIds.includes(selectedMappingDash.id)
                  const isAppBound =
                    !isMapped &&
                    node.dashboards.some((d) => d.dashboard.id === selectedMappingDash.id)
                  return (
                    <div key={node.event.id} className={styles.mappingRow} data-mapped={isMapped}>
                      <label style={{ display: "flex", alignItems: "flex-start", gap: 10, cursor: "pointer", flex: 1, minWidth: 240 }}>
                        <input
                          type="checkbox"
                          checked={isMapped}
                          onChange={() =>
                            void handleToggleDashboardOnEvent(node.event, selectedMappingDash.id)
                          }
                          style={{ marginTop: 3 }}
                        />
                        <div style={{ minWidth: 0 }}>
                          <div style={{ display: "flex", flexWrap: "wrap", alignItems: "center", gap: 6 }}>
                            <strong style={{ fontSize: 13 }}>{node.event.title}</strong>
                            <span className={styles.severityBadge} data-severity={node.event.severity}>
                              {EVENT_CATEGORY_META[node.event.category].shortLabel}
                            </span>
                            {isMapped ? (
                              <span className={styles.mappedBadge}>Explicitly mapped</span>
                            ) : isAppBound ? (
                              <span className={styles.autoBadge}>Auto via app</span>
                            ) : null}
                          </div>
                          <div style={{ fontSize: 11.5, color: "var(--gamma-muted)", marginTop: 2 }}>
                            {timeFormat.format(new Date(node.event.timestamp))}
                            {node.application ? ` · ${formatApplicationRef(node.application)}` : ""}
                            {node.correlatedAlerts.length > 0
                              ? ` · ${node.correlatedAlerts.length} correlated alert${node.correlatedAlerts.length === 1 ? "" : "s"}`
                              : ""}
                          </div>
                        </div>
                      </label>
                      <GammaButton
                        size="sm"
                        variant="quiet"
                        onClick={() =>
                          onOpenDashboard(selectedMappingDash.id, node.application, {
                            window: node.focusWindow,
                            service: node.event.service ?? node.application?.name,
                          })
                        }
                      >
                        Focus window <ArrowUpRight size={12} />
                      </GammaButton>
                    </div>
                  )
                })}
              </div>
            </div>
          )}
        </div>
      )}

      {/* TAB 3: WEBHOOK & API INGEST */}
      {activeTab === "webhook" && (
        <div className={styles.webhookGrid} data-events-webhook-tab="">
          <div className={styles.webhookPanel}>
            <div style={{ display: "flex", alignItems: "center", justifyContent: "space-between", gap: 8 }}>
              <strong style={{ fontSize: 14 }}>HMAC-SHA256 Webhook Simulator</strong>
              <span style={{ fontFamily: "var(--gamma-font-code, monospace)", fontSize: 11, color: "var(--gamma-muted)" }}>
                POST /api/events/ingest · {simBodyBytes} B / {Math.round(WEBHOOK_MAX_BODY_BYTES / 1024)} KiB
              </span>
            </div>

            <div style={{ display: "flex", flexWrap: "wrap", gap: 6 }}>
              {webhookPresets.map((preset) => (
                <GammaButton
                  key={preset.id}
                  size="sm"
                  variant={simPresetId === preset.id ? "primary" : "secondary"}
                  onClick={() => {
                    setSimPresetId(preset.id)
                    setSimBody(preset.buildBody(dashboards[0]?.id ?? "service-overview"))
                    setSimDeliveryId(makeDeliveryId(preset.id))
                    setSimResponse(null)
                  }}
                >
                  {preset.label}
                </GammaButton>
              ))}
            </div>

            <div className={styles.formGrid}>
              <label className={styles.field}>
                <span className={styles.fieldLabel}>Verification mode</span>
                <select
                  className={styles.select}
                  aria-label="Webhook verification mode"
                  value={simMode}
                  onChange={(e) => setSimMode(e.target.value as WebhookSimulationMode)}
                >
                  <option value="valid">Valid HMAC-SHA256</option>
                  <option value="invalid_signature">Invalid signature (401)</option>
                  <option value="expired_timestamp">Expired timestamp &gt;5m (401)</option>
                  <option value="duplicate_delivery">Duplicate delivery ID (200)</option>
                </select>
              </label>
              <label className={styles.field}>
                <span className={styles.fieldLabel}>X-Paprika-Delivery</span>
                <div style={{ display: "flex", gap: 6 }}>
                  <input
                    className={styles.input}
                    style={{ flex: 1 }}
                    aria-label="Delivery ID"
                    value={simDeliveryId}
                    onChange={(e) => setSimDeliveryId(e.target.value)}
                  />
                  <GammaButton
                    iconOnly
                    size="sm"
                    variant="secondary"
                    aria-label="Generate delivery ID"
                    onClick={() => setSimDeliveryId(makeDeliveryId(simPresetId))}
                  >
                    <RefreshCw size={12} />
                  </GammaButton>
                </div>
              </label>
            </div>

            <label className={styles.field}>
              <span className={styles.fieldLabel}>JSON payload</span>
              <textarea
                className={styles.textarea}
                style={{ minHeight: 150, fontFamily: "var(--gamma-font-code, monospace)", fontSize: 11.5 }}
                aria-label="Webhook JSON payload"
                spellCheck={false}
                value={simBody}
                onChange={(e) => setSimBody(e.target.value)}
              />
            </label>

            <div style={{ display: "flex", alignItems: "center", justifyContent: "space-between", gap: 8 }}>
              <span style={{ fontSize: 11.5, color: "var(--gamma-muted)" }}>
                Valid webhook pushes immediately appear in Event Hierarchy and auto-correlate with matching alerts.
              </span>
              <GammaButton
                size="sm"
                variant="primary"
                disabled={simRunning}
                onClick={() => void runWebhookSimulation()}
              >
                <Send size={13} /> {simRunning ? "Sending…" : "Send test webhook"}
              </GammaButton>
            </div>

            {simResponse && (
              <div
                style={{
                  border: `1px solid ${simResponse.ok ? "rgba(27, 127, 90, 0.35)" : "rgba(180, 35, 24, 0.35)"}`,
                  borderRadius: 6,
                  padding: 10,
                  background: "var(--gamma-bg)",
                }}
                role="status"
              >
                <div style={{ display: "flex", justifyContent: "space-between", alignItems: "center", marginBottom: 6, fontSize: 12, fontWeight: 600 }}>
                  <span style={{ display: "inline-flex", alignItems: "center", gap: 5 }}>
                    {simResponse.ok ? <CheckCircle2 size={14} /> : <AlertCircle size={14} />}
                    HTTP {simResponse.status} {simResponse.statusText}
                  </span>
                  <span style={{ fontFamily: "var(--gamma-font-code, monospace)", fontSize: 11, color: "var(--gamma-muted)" }}>
                    {simResponse.durationMs} ms · {simResponse.bodyBytes} B
                  </span>
                </div>
                <pre className={styles.codeBlock}>
                  <code>{JSON.stringify(simResponse.responseBody, null, 2)}</code>
                </pre>
              </div>
            )}
          </div>

          <div className={styles.webhookPanel}>
            <div style={{ display: "flex", alignItems: "center", justifyContent: "space-between", gap: 8 }}>
              <strong style={{ fontSize: 14 }}>Push events via cURL</strong>
              <GammaButton
                size="sm"
                variant="secondary"
                onClick={() => {
                  void navigator.clipboard?.writeText(webhookCurlSnippet).catch(() => undefined)
                  setWebhookCopied(true)
                  window.setTimeout(() => setWebhookCopied(false), 1800)
                }}
              >
                {webhookCopied ? <Check size={12} /> : <Copy size={12} />}
                {webhookCopied ? "Copied" : "Copy snippet"}
              </GammaButton>
            </div>
            <p style={{ margin: 0, fontSize: 12, lineHeight: 1.5, color: "var(--gamma-muted)" }}>
              Sign <code>&lt;unix_ts&gt;.&lt;raw_body&gt;</code> with <code>HMAC-SHA256</code> using{" "}
              <code>PAPRIKA_EVENTS_WEBHOOK_SECRET</code>. Include <code>dashboardIds</code> to map the pushed event onto multiple dashboards and <code>service</code> / <code>tags</code> for automatic alert correlation.
            </p>
            <pre className={styles.codeBlock}>
              <code>{webhookCurlSnippet}</code>
            </pre>
          </div>
        </div>
      )}
    </div>
  )
}

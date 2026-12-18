"use client"

import { useMemo, useRef, useState, type FormEvent } from "react"
import {
  AlertCircle,
  ArrowLeft,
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
  Layers,
  LayoutDashboard,
  Plus,
  RefreshCw,
  Search,
  Send,
  Trash2,
  Webhook,
  X,
} from "lucide-react"
import { GammaButton } from "./gamma/button"
import { GammaInput } from "./gamma/input"
import { useWorkspaceOperations } from "./workspace-events-context"
import { formatApplicationRef, parseApplicationRef, type ApplicationRef } from "./application-unification"
import {
  EVENT_CATEGORY_META,
  filterStoredEvents,
  validateStoredEventDraft,
  type StoredEvent,
  type WorkspaceEventCategory,
  type WorkspaceEventSeverity,
} from "./workspace-events"
import {
  buildWebhookTestPresets,
  verifySimulatedWebhookRequest,
  WEBHOOK_MAX_BODY_BYTES,
  type WebhookSimulationMode,
  type WebhookSimulationResponse,
} from "./webhook-simulator"
import {
  computeIncidentFocusWindow,
  formatFocusWindowShort,
  resolveEventTargets,
} from "./incident-focus"
import { TagBadge } from "./tag-badge"
import type { ObservationWindow } from "./time-window"
import "./lazy-style-boundary.css?events-manager-panel"
import styles from "./events-manager-panel.module.css"

function toLocalDatetimeInput(ms: number): string {
  const d = new Date(ms)
  const pad = (n: number) => String(n).padStart(2, "0")
  return `${d.getFullYear()}-${pad(d.getMonth() + 1)}-${pad(d.getDate())}T${pad(d.getHours())}:${pad(d.getMinutes())}`
}

function makeDeliveryId(prefix = "sim"): string {
  return `${prefix}-${Date.now().toString(36)}-${Math.random().toString(36).slice(2, 6)}`
}

const CATEGORIES: WorkspaceEventCategory[] = [
  "deployment",
  "release",
  "incident",
  "alert",
  "maintenance",
  "annotation",
]

const LOCAL_SIMULATOR_KEY = "paprika-local-webhook-simulator-test-key"

export interface EventsManagerPanelProps {
  dashboardId: string
  dashboardTitle: string
  applications?: readonly ApplicationRef[]
  coveredApplications?: readonly ApplicationRef[]
  onOpenApplication?: (ref: ApplicationRef) => void
  onFocusTimeWindow?: (window: ObservationWindow) => void
  onClose: () => void
}

export function EventsManagerPanel({
  dashboardId,
  dashboardTitle,
  applications = [],
  coveredApplications,
  onOpenApplication,
  onFocusTimeWindow,
  onClose,
}: EventsManagerPanelProps) {
  const {
    events,
    alertRules,
    dashboards,
    applications: ctxApplications,
    showChartEvents,
    setShowChartEvents,
    hiddenCategories,
    toggleCategoryFilter,
    saveEvent,
    deleteEvent,
    onOpenEventDashboard,
    onOpenAlert,
    onOpenApplication: ctxOpenApplication,
  } = useWorkspaceOperations()

  const resolvedOpenApplication = onOpenApplication ?? ctxOpenApplication
  const resolvedApplications = applications.length > 0 ? applications : ctxApplications
  const webhookPresets = useMemo(() => buildWebhookTestPresets(), [])

  const [selectedEventId, setSelectedEventId] = useState<string | null>(null)
  const [search, setSearch] = useState("")
  const [creating, setCreating] = useState(false)
  const [title, setTitle] = useState("")
  const [category, setCategory] = useState<WorkspaceEventCategory>("deployment")
  const [severity, setSeverity] = useState<WorkspaceEventSeverity>("info")
  const [scope, setScope] = useState<"global" | "app" | "dashboard">("global")
  const [selectedAppKey, setSelectedAppKey] = useState(() =>
    coveredApplications && coveredApplications.length > 0
      ? formatApplicationRef(coveredApplications[0])
      : applications.length > 0
        ? formatApplicationRef(applications[0])
        : "",
  )
  const [isRange, setIsRange] = useState(false)
  const [startLocal, setStartLocal] = useState(() => toLocalDatetimeInput(Date.now() - 12 * 60_000))
  const [endLocal, setEndLocal] = useState(() => toLocalDatetimeInput(Date.now() - 5 * 60_000))
  const [service, setService] = useState("")
  const [tagsText, setTagsText] = useState("")
  const [description, setDescription] = useState("")
  const [formError, setFormError] = useState("")
  const [saving, setSaving] = useState(false)
  const [webhookOpen, setWebhookOpen] = useState(false)
  const [webhookTab, setWebhookTab] = useState<"test" | "curl">("test")
  const [webhookCopied, setWebhookCopied] = useState(false)
  const [simPresetId, setSimPresetId] = useState("deploy")
  const [simBody, setSimBody] = useState(() => webhookPresets[0].buildBody(dashboardId))
  const [simMode, setSimMode] = useState<WebhookSimulationMode>("valid")
  const [simDeliveryId, setSimDeliveryId] = useState(() => makeDeliveryId("deploy"))
  const [simRunning, setSimRunning] = useState(false)
  const [simResponse, setSimResponse] = useState<WebhookSimulationResponse | null>(null)
  const seenDeliveriesRef = useRef<Set<string>>(new Set())

  const simBodyBytes = useMemo(() => new TextEncoder().encode(simBody).byteLength, [simBody])

  const webhookCurlSnippet = useMemo(() => {
    const safeDash = dashboardId.replace(/[^a-zA-Z0-9._-]/g, "")
    return [
      `TS="$(date +%s)"`,
      `BODY='{"title":"Deploy checkout v2.19.0","category":"deployment","severity":"info","service":"checkout","dashboardId":"${safeDash}","tags":["deploy","prod"]}'`,
      `SIG="sha256=$(printf '%s.%s' "$TS" "$BODY" | openssl dgst -sha256 -hmac "$PAPRIKA_EVENTS_WEBHOOK_SECRET" | awk '{print $2}')"`,
      ``,
      `curl --fail -X POST "https://paprika.example.com/api/events/ingest" \\`,
      `  -H "Content-Type: application/json" \\`,
      `  -H "X-Paprika-Timestamp: $TS" \\`,
      `  -H "X-Paprika-Signature-256: $SIG" \\`,
      `  -H "X-Paprika-Delivery: deploy-checkout-v2.19.0" \\`,
      `  --data "$BODY"`,
    ].join("\n")
  }, [dashboardId])

  async function copyWebhookSnippet() {
    try {
      await navigator.clipboard.writeText(webhookCurlSnippet)
      setWebhookCopied(true)
      window.setTimeout(() => setWebhookCopied(false), 1800)
    } catch {
      // Ignore clipboard failures in restricted environments
    }
  }

  function selectSimPreset(presetId: string) {
    const preset = webhookPresets.find((p) => p.id === presetId) ?? webhookPresets[0]
    setSimPresetId(preset.id)
    setSimBody(preset.buildBody(dashboardId))
    setSimDeliveryId(makeDeliveryId(preset.id))
    setSimResponse(null)
  }

  async function runWebhookSimulation() {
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

  const filteredEvents = useMemo(
    () =>
      filterStoredEvents(events, {
        dashboardId,
        coveredApplications,
        includeGlobal: true,
        search,
      }),
    [events, dashboardId, coveredApplications, search],
  )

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

  async function handleSubmit(e: FormEvent) {
    e.preventDefault()
    const startMs = Date.parse(startLocal)
    const endMs = isRange ? Date.parse(endLocal) : undefined
    const appRef = scope === "app" ? parseApplicationRef(selectedAppKey) : undefined
    const draft = {
      title,
      category,
      severity,
      timestamp: Number.isFinite(startMs) ? new Date(startMs).toISOString() : "",
      ...(isRange && endMs !== undefined && Number.isFinite(endMs)
        ? { endTimestamp: new Date(endMs).toISOString() }
        : {}),
      dashboardId: scope === "dashboard" ? dashboardId : undefined,
      application: appRef,
      service: service.trim() || appRef?.name || undefined,
      tags: tagsText
        .split(",")
        .map((t) => t.trim())
        .filter(Boolean),
      description: description.trim() || undefined,
      source: "manual" as const,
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
      setTitle("")
      setDescription("")
      setTagsText("")
      setService("")
      setCreating(false)
      if (!showChartEvents) setShowChartEvents(true)
    } finally {
      setSaving(false)
    }
  }

  function applyQuickPreset(startOffsetMin: number, endOffsetMin?: number) {
    const now = Date.now()
    setStartLocal(toLocalDatetimeInput(now - startOffsetMin * 60_000))
    if (endOffsetMin !== undefined) {
      setIsRange(true)
      setEndLocal(toLocalDatetimeInput(now - endOffsetMin * 60_000))
    } else {
      setIsRange(false)
    }
  }

  function focusEvent(event: StoredEvent) {
    if (!onFocusTimeWindow) return
    const window = computeIncidentFocusWindow(event.timestamp, event.endTimestamp)
    if (window) onFocusTimeWindow(window)
  }

  const selectedEvent = useMemo(
    () => (selectedEventId ? events.find((e) => e.id === selectedEventId) ?? null : null),
    [events, selectedEventId],
  )
  const selectedEventResolved = useMemo(
    () =>
      selectedEvent
        ? resolveEventTargets(selectedEvent, dashboards, alertRules, resolvedApplications)
        : null,
    [selectedEvent, dashboards, alertRules, resolvedApplications],
  )

  return (
    <section className={styles.panel} aria-label="Events and chart annotations">
      <header className={styles.header}>
        <div className={styles.headerTitle}>
          <h2>Events &amp; Annotations</h2>
          <p>Store deploys, incidents, and notes — rendered directly across charts.</p>
        </div>
        <GammaButton
          iconOnly
          size="sm"
          variant="quiet"
          aria-label="Close events panel"
          onClick={onClose}
        >
          <X size={16} />
        </GammaButton>
      </header>

      <div className={styles.body}>
        {selectedEvent && selectedEventResolved ? (
          <div
            data-event-focus-view=""
            style={{ display: "flex", flexDirection: "column", gap: 12 }}
          >
            <div style={{ display: "flex", alignItems: "center", justifyContent: "space-between", gap: 8 }}>
              <GammaButton size="sm" variant="quiet" onClick={() => setSelectedEventId(null)}>
                <ArrowLeft size={13} aria-hidden="true" /> All events
              </GammaButton>
              <span className={styles.badge} data-severity={selectedEvent.severity}>
                {EVENT_CATEGORY_META[selectedEvent.category].label} · {selectedEvent.severity}
              </span>
            </div>

            <div className={styles.eventCard} data-severity={selectedEvent.severity}>
              <div className={styles.eventTop}>
                <strong style={{ fontSize: 14, lineHeight: 1.35, color: "var(--gamma-ink)" }}>
                  {selectedEvent.title}
                </strong>
              </div>
              <div className={styles.eventMeta}>
                <span>{timeFormat.format(new Date(selectedEvent.timestamp))}</span>
                {selectedEvent.endTimestamp && (
                  <span>→ {timeFormat.format(new Date(selectedEvent.endTimestamp))}</span>
                )}
                {selectedEvent.service && <span>· {selectedEvent.service}</span>}
                {selectedEvent.author && <span>· {selectedEvent.author}</span>}
              </div>
              {selectedEvent.description && (
                <p className={styles.eventDesc}>{selectedEvent.description}</p>
              )}
              {selectedEvent.tags.length > 0 && (
                <div className={styles.tagRow}>
                  {selectedEvent.tags.map((tag) => (
                    <TagBadge key={tag} tag={tag} size="sm" showDot />
                  ))}
                </div>
              )}
              <div style={{ display: "flex", flexWrap: "wrap", gap: 6, marginTop: 4 }}>
                {onFocusTimeWindow && selectedEventResolved.focusWindow && (
                  <GammaButton
                    size="sm"
                    variant="secondary"
                    onClick={() => focusEvent(selectedEvent)}
                  >
                    <CalendarClock size={13} aria-hidden="true" />
                    Zoom chart ({formatFocusWindowShort(selectedEventResolved.focusWindow) ?? "window"})
                  </GammaButton>
                )}
                {resolvedOpenApplication && selectedEventResolved.application && (
                  <GammaButton
                    size="sm"
                    variant="secondary"
                    onClick={() => resolvedOpenApplication(selectedEventResolved.application!)}
                  >
                    <Layers size={13} aria-hidden="true" />
                    {formatApplicationRef(selectedEventResolved.application)}
                    <ArrowUpRight size={12} aria-hidden="true" />
                  </GammaButton>
                )}
              </div>
            </div>

            {selectedEventResolved.dashboards.length > 0 && onOpenEventDashboard && (
              <div style={{ display: "flex", flexDirection: "column", gap: 6 }}>
                <div style={{ fontSize: 11, fontWeight: 600, textTransform: "uppercase", letterSpacing: "0.05em", color: "var(--gamma-muted)" }}>
                  Focus in dashboard ({selectedEventResolved.dashboards.length})
                </div>
                {selectedEventResolved.dashboards.slice(0, 4).map((target) => {
                  const varSummary = Object.entries(target.variables)
                    .map(([k, v]) => `${k}=${v}`)
                    .join(" · ")
                  const winLabel = formatFocusWindowShort(selectedEventResolved.focusWindow)
                  return (
                    <button
                      key={target.dashboard.id}
                      type="button"
                      onClick={() => onOpenEventDashboard(selectedEvent, target.dashboard.id)}
                      style={{
                        display: "flex",
                        alignItems: "center",
                        justifyContent: "space-between",
                        gap: 8,
                        width: "100%",
                        padding: "8px 10px",
                        borderRadius: 6,
                        border: "1px solid var(--gamma-border)",
                        background: "var(--gamma-bg)",
                        color: "var(--gamma-ink)",
                        textAlign: "left",
                        cursor: "pointer",
                      }}
                    >
                      <span style={{ display: "flex", flexDirection: "column", gap: 2, minWidth: 0 }}>
                        <span style={{ display: "inline-flex", alignItems: "center", gap: 5, fontSize: 12.5, fontWeight: 600 }}>
                          <LayoutDashboard size={13} aria-hidden="true" />
                          {target.dashboard.title}
                        </span>
                        <span style={{ fontSize: 11, color: "var(--gamma-muted)", fontFamily: "var(--gamma-font-code, monospace)" }}>
                          {[varSummary, winLabel ? `window ${winLabel}` : undefined].filter(Boolean).join(" · ")}
                        </span>
                      </span>
                      <ArrowUpRight size={14} aria-hidden="true" style={{ flexShrink: 0, color: "var(--gamma-muted)" }} />
                    </button>
                  )
                })}
              </div>
            )}

            {selectedEventResolved.relatedAlerts.length > 0 && (
              <div style={{ display: "flex", flexDirection: "column", gap: 6 }}>
                <div style={{ fontSize: 11, fontWeight: 600, textTransform: "uppercase", letterSpacing: "0.05em", color: "var(--gamma-muted)" }}>
                  Correlated alerts ({selectedEventResolved.relatedAlerts.length})
                </div>
                {selectedEventResolved.relatedAlerts.slice(0, 4).map((rule) => (
                  <button
                    key={rule.id}
                    type="button"
                    onClick={() => onOpenAlert?.(rule.id, rule.application ?? selectedEventResolved.application)}
                    style={{
                      display: "flex",
                      alignItems: "center",
                      justifyContent: "space-between",
                      gap: 8,
                      width: "100%",
                      padding: "8px 10px",
                      borderRadius: 6,
                      border: "1px solid var(--gamma-border)",
                      background: "var(--gamma-bg)",
                      color: "var(--gamma-ink)",
                      textAlign: "left",
                      cursor: onOpenAlert ? "pointer" : "default",
                    }}
                  >
                    <span style={{ display: "flex", flexDirection: "column", gap: 2, minWidth: 0 }}>
                      <span style={{ display: "inline-flex", alignItems: "center", gap: 5, fontSize: 12, fontWeight: 600 }}>
                        <BellRing size={12} aria-hidden="true" />
                        {rule.name}
                      </span>
                      <span style={{ fontSize: 11, color: "var(--gamma-muted)" }}>
                        {rule.state} · {rule.operator} {rule.threshold}
                        {rule.unit ? ` ${rule.unit}` : ""}
                      </span>
                    </span>
                    <ArrowUpRight size={14} aria-hidden="true" style={{ flexShrink: 0, color: "var(--gamma-muted)" }} />
                  </button>
                ))}
              </div>
            )}
          </div>
        ) : (
        <>
        <div className={styles.overlayToggleRow}>
          <div className={styles.overlayToggleLabel}>
            <strong>Chart event markers</strong>
            <span>
              {showChartEvents
                ? `Showing ${filteredEvents.length} events on ${dashboardTitle}`
                : "Event overlays hidden on charts"}
            </span>
          </div>
          <GammaButton
            size="sm"
            variant={showChartEvents ? "primary" : "secondary"}
            onClick={() => setShowChartEvents(!showChartEvents)}
          >
            {showChartEvents ? <Eye size={14} /> : <EyeOff size={14} />}
            {showChartEvents ? "Visible" : "Hidden"}
          </GammaButton>
        </div>

        <div className={styles.categoryStrip} role="group" aria-label="Filter event categories on charts">
          {CATEGORIES.map((cat) => {
            const active = !hiddenCategories.has(cat)
            return (
              <button
                key={cat}
                type="button"
                className={styles.categoryButton}
                data-active={active}
                aria-pressed={active}
                onClick={() => toggleCategoryFilter(cat)}
              >
                {EVENT_CATEGORY_META[cat].shortLabel}
              </button>
            )
          })}
        </div>

        <div className={styles.webhookCard}>
          <button
            type="button"
            className={styles.webhookToggle}
            aria-expanded={webhookOpen}
            onClick={() => setWebhookOpen((prev) => !prev)}
          >
            <span className={styles.webhookToggleLeft}>
              <Webhook size={14} aria-hidden="true" />
              Push via API / Webhook
            </span>
            {webhookOpen ? <ChevronDown size={14} aria-hidden="true" /> : <ChevronRight size={14} aria-hidden="true" />}
          </button>
          {webhookOpen && (
            <div className={styles.webhookBody}>
              <div className={styles.webhookTabs} role="tablist" aria-label="Webhook tools">
                <button
                  type="button"
                  role="tab"
                  aria-selected={webhookTab === "test"}
                  className={styles.webhookTab}
                  onClick={() => setWebhookTab("test")}
                >
                  Test simulator
                </button>
                <button
                  type="button"
                  role="tab"
                  aria-selected={webhookTab === "curl"}
                  className={styles.webhookTab}
                  onClick={() => setWebhookTab("curl")}
                >
                  cURL snippet
                </button>
              </div>

              {webhookTab === "test" ? (
                <div className={styles.simSection}>
                  <div className={styles.webhookMetaRow}>
                    <span className={styles.webhookEndpoint}>POST /api/events/ingest</span>
                    <span className={styles.simByteCount} data-over={simBodyBytes > WEBHOOK_MAX_BODY_BYTES}>
                      {simBodyBytes} B / {Math.round(WEBHOOK_MAX_BODY_BYTES / 1024)} KiB
                    </span>
                  </div>

                  <div className={styles.simPresetRow} role="group" aria-label="Webhook payload presets">
                    {webhookPresets.map((preset) => (
                      <button
                        key={preset.id}
                        type="button"
                        className={styles.quickTimeBtn}
                        data-active={simPresetId === preset.id}
                        onClick={() => selectSimPreset(preset.id)}
                      >
                        {preset.label}
                      </button>
                    ))}
                  </div>

                  <div className={styles.fieldGrid}>
                    <label className={styles.field}>
                      <span className={styles.fieldLabel}>Verification test mode</span>
                      <select
                        className={styles.nativeSelect}
                        aria-label="Webhook verification test mode"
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
                      <div className={styles.deliveryRow}>
                        <input
                          className={styles.nativeInput}
                          aria-label="Webhook delivery ID"
                          value={simDeliveryId}
                          onChange={(e) => setSimDeliveryId(e.target.value)}
                        />
                        <button
                          type="button"
                          className={styles.quickTimeBtn}
                          aria-label="Generate new delivery ID"
                          title="Generate fresh delivery ID"
                          onClick={() => setSimDeliveryId(makeDeliveryId(simPresetId))}
                        >
                          <RefreshCw size={11} aria-hidden="true" />
                        </button>
                      </div>
                    </label>
                  </div>

                  <label className={styles.field}>
                    <span className={styles.fieldLabel}>JSON payload</span>
                    <textarea
                      className={styles.simTextarea}
                      aria-label="Webhook JSON payload"
                      spellCheck={false}
                      value={simBody}
                      onChange={(e) => setSimBody(e.target.value)}
                    />
                  </label>

                  <div className={styles.simActions}>
                    <span className={styles.simNote}>
                      Signs locally with ephemeral test key; valid pushes render live on charts.
                    </span>
                    <GammaButton
                      size="sm"
                      variant="primary"
                      disabled={simRunning}
                      onClick={() => void runWebhookSimulation()}
                    >
                      <Send size={12} aria-hidden="true" />
                      {simRunning ? "Sending…" : "Send test webhook"}
                    </GammaButton>
                  </div>

                  {simResponse && (
                    <div
                      className={styles.simResponse}
                      data-status={simResponse.ok ? "ok" : "error"}
                      role="status"
                      aria-label="Webhook simulation response"
                    >
                      <div className={styles.simResponseHead}>
                        <span className={styles.simResponseStatus}>
                          {simResponse.ok ? (
                            <CheckCircle2 size={13} aria-hidden="true" />
                          ) : (
                            <AlertCircle size={13} aria-hidden="true" />
                          )}
                          HTTP {simResponse.status} {simResponse.statusText}
                        </span>
                        <span className={styles.simResponseMeta}>
                          {simResponse.durationMs} ms · {simResponse.bodyBytes} B
                        </span>
                      </div>
                      <div className={styles.simHeaderDump}>
                        <span>X-Paprika-Timestamp: {simResponse.headers["X-Paprika-Timestamp"]}</span>
                        <span>
                          X-Paprika-Signature-256: {simResponse.headers["X-Paprika-Signature-256"].slice(0, 26)}…
                        </span>
                        <span>X-Paprika-Delivery: {simResponse.headers["X-Paprika-Delivery"]}</span>
                      </div>
                      <pre className={styles.webhookCode}>
                        <code>{JSON.stringify(simResponse.responseBody, null, 2)}</code>
                      </pre>
                    </div>
                  )}
                </div>
              ) : (
                <>
                  <div className={styles.webhookMetaRow}>
                    <span className={styles.webhookEndpoint}>POST /api/events/ingest</span>
                    <GammaButton size="sm" variant="quiet" onClick={() => void copyWebhookSnippet()}>
                      {webhookCopied ? <Check size={12} /> : <Copy size={12} />}
                      {webhookCopied ? "Copied" : "Copy curl"}
                    </GammaButton>
                  </div>
                  <p className={styles.webhookHint}>
                    Sign <code>&lt;unix_ts&gt;.&lt;raw_body&gt;</code> with <code>HMAC-SHA256</code> using{" "}
                    <code>PAPRIKA_EVENTS_WEBHOOK_SECRET</code>. Send <code>X-Paprika-Timestamp</code> (±5m window) and{" "}
                    <code>X-Paprika-Signature-256</code>. Supports single events or <code>{`{"events":[...]}`}</code> batches.
                  </p>
                  <pre className={styles.webhookCode}>
                    <code>{webhookCurlSnippet}</code>
                  </pre>
                </>
              )}
            </div>
          )}
        </div>

        {!creating ? (
          <GammaButton
            size="sm"
            variant="primary"
            onClick={() => {
              setStartLocal(toLocalDatetimeInput(Date.now() - 10 * 60_000))
              setEndLocal(toLocalDatetimeInput(Date.now() - 3 * 60_000))
              setCreating(true)
            }}
          >
            <Plus size={14} /> Record event
          </GammaButton>
        ) : (
          <form className={styles.formCard} onSubmit={(e) => void handleSubmit(e)}>
            <div className={styles.formHeader}>
              <h3>Record chart event</h3>
              <GammaButton
                size="sm"
                variant="quiet"
                type="button"
                onClick={() => {
                  setCreating(false)
                  setFormError("")
                }}
              >
                Cancel
              </GammaButton>
            </div>

            <label className={styles.field}>
              <span className={styles.fieldLabel}>Event title</span>
              <input
                className={styles.nativeInput}
                aria-label="Event title"
                placeholder="e.g. Deploy checkout v2.19.0"
                value={title}
                onChange={(e) => setTitle(e.target.value)}
                required
              />
            </label>

            <div className={styles.fieldGrid}>
              <label className={styles.field}>
                <span className={styles.fieldLabel}>Category</span>
                <select
                  className={styles.nativeSelect}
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
                  className={styles.nativeSelect}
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

            <div className={styles.fieldGrid}>
              <label className={styles.field}>
                <span className={styles.fieldLabel}>Scope</span>
                <select
                  className={styles.nativeSelect}
                  aria-label="Event scope"
                  value={scope}
                  onChange={(e) => setScope(e.target.value as "global" | "app" | "dashboard")}
                >
                  <option value="global">All dashboards (Global)</option>
                  {applications.length > 0 && <option value="app">Paprika application</option>}
                  <option value="dashboard">Only {dashboardTitle}</option>
                </select>
              </label>

              {scope === "app" && applications.length > 0 ? (
                <label className={styles.field}>
                  <span className={styles.fieldLabel}>Application</span>
                  <select
                    className={styles.nativeSelect}
                    aria-label="Event application"
                    value={selectedAppKey}
                    onChange={(e) => setSelectedAppKey(e.target.value)}
                  >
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
              ) : (
                <label className={styles.field}>
                  <span className={styles.fieldLabel}>Service (optional)</span>
                  <input
                    className={styles.nativeInput}
                    aria-label="Event service"
                    placeholder="e.g. checkout"
                    value={service}
                    onChange={(e) => setService(e.target.value)}
                  />
                </label>
              )}
            </div>

            <div className={styles.quickTimeRow}>
              <button type="button" className={styles.quickTimeBtn} onClick={() => applyQuickPreset(2)}>
                2m ago (point)
              </button>
              <button type="button" className={styles.quickTimeBtn} onClick={() => applyQuickPreset(15)}>
                15m ago (point)
              </button>
              <button type="button" className={styles.quickTimeBtn} onClick={() => applyQuickPreset(30, 18)}>
                30m–18m ago (range)
              </button>
              <label style={{ display: "inline-flex", alignItems: "center", gap: 4, fontSize: 11 }}>
                <input
                  type="checkbox"
                  checked={isRange}
                  onChange={(e) => setIsRange(e.target.checked)}
                />
                Time range
              </label>
            </div>

            <div className={styles.fieldGrid}>
              <label className={styles.field}>
                <span className={styles.fieldLabel}>{isRange ? "Start time" : "Timestamp"}</span>
                <input
                  type="datetime-local"
                  className={styles.nativeInput}
                  aria-label="Event start time"
                  value={startLocal}
                  onChange={(e) => setStartLocal(e.target.value)}
                />
              </label>
              {isRange && (
                <label className={styles.field}>
                  <span className={styles.fieldLabel}>End time</span>
                  <input
                    type="datetime-local"
                    className={styles.nativeInput}
                    aria-label="Event end time"
                    value={endLocal}
                    onChange={(e) => setEndLocal(e.target.value)}
                  />
                </label>
              )}
            </div>

            <label className={styles.field}>
              <span className={styles.fieldLabel}>Tags (comma-separated)</span>
              <input
                className={styles.nativeInput}
                aria-label="Event tags"
                placeholder="deploy, canary, us-east"
                value={tagsText}
                onChange={(e) => setTagsText(e.target.value)}
              />
            </label>

            <label className={styles.field}>
              <span className={styles.fieldLabel}>Details (optional)</span>
              <textarea
                className={styles.nativeTextarea}
                aria-label="Event details"
                placeholder="Release SHA, incident summary, or rollout impact…"
                value={description}
                onChange={(e) => setDescription(e.target.value)}
              />
            </label>

            {formError && (
              <p className={styles.formError} role="alert">
                {formError}
              </p>
            )}

            <div className={styles.formActions}>
              <GammaButton size="sm" variant="primary" type="submit" disabled={saving}>
                {saving ? "Saving…" : "Save event"}
              </GammaButton>
            </div>
          </form>
        )}

        <div style={{ display: "flex", alignItems: "center", gap: 6, width: "100%" }}>
          <Search size={14} style={{ color: "var(--gamma-muted)", flexShrink: 0 }} />
          <GammaInput
            style={{ flex: 1, width: "100%" }}
            aria-label="Search stored events"
            placeholder="Filter events by title, service, or tag…"
            value={search}
            onChange={(e) => setSearch(e.target.value)}
          />
        </div>

        <ul className={styles.list} aria-label="Stored workspace events">
          {filteredEvents.map((event) => {
            const resolved = resolveEventTargets(event, dashboards, alertRules, resolvedApplications)
            const primaryDash = resolved.primaryDashboard
            const primaryAlert = resolved.relatedAlerts[0]
            return (
            <li key={event.id} className={styles.eventCard} data-severity={event.severity}>
              <div className={styles.eventTop}>
                <button
                  type="button"
                  onClick={() => setSelectedEventId(event.id)}
                  style={{
                    border: 0,
                    background: "transparent",
                    padding: 0,
                    textAlign: "left",
                    cursor: "pointer",
                    color: "var(--gamma-ink)",
                    font: "inherit",
                  }}
                  className={styles.eventTitle}
                >
                  {event.title}
                </button>
                <span className={styles.badge} data-severity={event.severity}>
                  {EVENT_CATEGORY_META[event.category].shortLabel}
                </span>
              </div>
              <div className={styles.eventMeta}>
                <span>{timeFormat.format(new Date(event.timestamp))}</span>
                {event.endTimestamp && <span>→ {timeFormat.format(new Date(event.endTimestamp))}</span>}
                {event.application ? (
                  resolvedOpenApplication ? (
                    <>
                      <span>·</span>
                      <button
                        type="button"
                        onClick={() => resolvedOpenApplication(event.application!)}
                        style={{
                          display: "inline-flex",
                          alignItems: "center",
                          gap: 2,
                          border: 0,
                          background: "transparent",
                          padding: 0,
                          color: "var(--gamma-accent, #2c455d)",
                          font: "inherit",
                          fontWeight: 600,
                          cursor: "pointer",
                          textDecoration: "underline",
                          textUnderlineOffset: 2,
                        }}
                      >
                        {formatApplicationRef(event.application)}
                        <ArrowUpRight size={11} aria-hidden="true" />
                      </button>
                    </>
                  ) : (
                    <span>· {formatApplicationRef(event.application)}</span>
                  )
                ) : event.service ? (
                  <span>· {event.service}</span>
                ) : null}
                <span>· {event.application ? "App" : event.dashboardId ? "Dashboard" : "Global"}</span>
                {event.source && (
                  <span>
                    · {event.source === "webhook" ? "Webhook" : event.source === "alert" ? "Alert" : event.source === "deploy" ? "Deploy" : "Manual"}
                  </span>
                )}
              </div>
              {event.description && <p className={styles.eventDesc}>{event.description}</p>}
              <div className={styles.eventFooter}>
                <div className={styles.tagRow}>
                  {event.tags.map((tag) => (
                    <TagBadge key={tag} tag={tag} size="xs" />
                  ))}
                </div>
                <div className={styles.rowActions} style={{ flexWrap: "wrap", justifyContent: "flex-end" }}>
                  <GammaButton
                    size="sm"
                    variant="quiet"
                    aria-label={`Open focus view for ${event.title}`}
                    onClick={() => setSelectedEventId(event.id)}
                  >
                    Inspect
                  </GammaButton>
                  {onOpenEventDashboard && primaryDash && (
                    <GammaButton
                      size="sm"
                      variant="quiet"
                      aria-label={`Focus ${primaryDash.dashboard.title} on ${event.title}`}
                      title={`Open ${primaryDash.dashboard.title} focused on ${formatFocusWindowShort(resolved.focusWindow) ?? "event"}`}
                      onClick={() => onOpenEventDashboard(event, primaryDash.dashboard.id)}
                    >
                      <LayoutDashboard size={12} /> {primaryDash.dashboard.title} <ArrowUpRight size={11} />
                    </GammaButton>
                  )}
                  {onOpenAlert && primaryAlert && (
                    <GammaButton
                      size="sm"
                      variant="quiet"
                      aria-label={`Open related alert ${primaryAlert.name}`}
                      onClick={() => onOpenAlert(primaryAlert.id, primaryAlert.application ?? resolved.application)}
                    >
                      <BellRing size={12} /> Alert
                    </GammaButton>
                  )}
                  {onFocusTimeWindow && (
                    <GammaButton
                      size="sm"
                      variant="quiet"
                      aria-label={`Focus chart window on ${event.title}`}
                      onClick={() => focusEvent(event)}
                    >
                      <CalendarClock size={13} /> Zoom
                    </GammaButton>
                  )}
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
            </li>
            )
          })}
        </ul>
        </>
        )}
      </div>
    </section>
  )
}

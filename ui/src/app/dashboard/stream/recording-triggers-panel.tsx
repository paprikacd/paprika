"use client"

import {
  CheckCircle2,
  Code2,
  FlaskConical,
  Pencil,
  Play,
  Plus,
  Sparkles,
  Trash2,
  XCircle,
} from "lucide-react"
import { lazy, memo, Suspense, useCallback, useEffect, useState } from "react"

import { Blueprint, BoardHeader } from "@/components/ui/blueprint"
import { ConsoleButton } from "@/components/ui/console-button"
import {
  StreamSeverity,
  type GetRecordingTriggerSchemaResponse,
  type RecordingTriggerRule,
  type TestRecordingTriggerResponse,
} from "@/gen/paprika/stream/v1/stream_pb"
import { cn } from "@/lib/utils"
import { RelativeAge } from "./stream-components"
import {
  buildTriggerDraftFromRecord,
  EMPTY_RECORDING_TRIGGER_DRAFT,
  entityDisplayLabel,
  extractTriggerWatchedKinds,
  formatClockMs,
  signalShortLabel,
  type RecordingTriggerDraft,
} from "./stream-model"

export { buildTriggerDraftFromRecord, type RecordingTriggerDraft }

const loadCELRuleBuilder = () =>
  import("./cel-rule-builder").then((m) => ({ default: m.CELRuleBuilder }))
const LazyCELRuleBuilder = lazy(loadCELRuleBuilder)

const EMPTY_DRAFT = EMPTY_RECORDING_TRIGGER_DRAFT

interface TriggerPreset {
  label: string
  name: string
  description: string
  expression: string
  severity: StreamSeverity
}

const CEL_TRIGGER_PRESETS: readonly TriggerPreset[] = [
  {
    label: "Slow trace (> 500ms)",
    name: "Slow trace tail > 500ms",
    description: "Record pre/post telemetry whenever any trace span exceeds 500ms.",
    expression: 'signal == "trace" && span_duration_ms >= 500.0',
    severity: StreamSeverity.WARNING,
  },
  {
    label: "Canary 5xx logs",
    name: "Canary 5xx error logs",
    description: "Capture error logs mentioning HTTP 503 or database pool exhaustion.",
    expression: 'signal == "log" && severity_level >= 3 && (summary.contains("503") || summary.contains("pgxpool"))',
    severity: StreamSeverity.ERROR,
  },
  {
    label: "OOMKilled / CrashLoop",
    name: "Pod OOMKilled or CrashLoopBackOff",
    description: "Freeze K8s events and container snapshots on OOMKill or crash loop restarts.",
    expression: '(signal == "k8s_event" || signal == "k8s_resource") && (reason == "OOMKilled" || summary.contains("CrashLoopBackOff"))',
    severity: StreamSeverity.CRITICAL,
  },
  {
    label: "5xx ratio >= 5%",
    name: "HTTP 5xx ratio SLO breach",
    description: "Capture black-box capsule when Prometheus http_5xx_ratio exceeds 5%.",
    expression: 'signal == "metric" && metric.name == "http_5xx_ratio" && metric.value >= 5.0',
    severity: StreamSeverity.ERROR,
  },
  {
    label: "Critical alert",
    name: "Any critical alert firing",
    description: "Auto-record every critical Insights alert firing across the fleet.",
    expression: 'signal == "alert" && severity == "critical"',
    severity: StreamSeverity.CRITICAL,
  },
  {
    label: "Certificate CRD",
    name: "Certificate CRD renewal failure",
    description: "Dynamically watch cert-manager Certificate CRDs across clusters and capture failures.",
    expression: 'kind == "Certificate" && api_version == "cert-manager.io/v1" && severity_level >= 2',
    severity: StreamSeverity.WARNING,
  },
  {
    label: "Rollout CRD degraded",
    name: "Rollout CRD paused or degraded",
    description: "Watch Paprika Rollout CRDs and capture full telemetry when a rollout degrades or aborts.",
    expression: 'kind == "Rollout" && api_version == "rollouts.paprika.io/v1" && severity_level >= 2',
    severity: StreamSeverity.WARNING,
  },
]

function ruleToDraft(rule: RecordingTriggerRule): RecordingTriggerDraft {
  return {
    id: rule.id,
    name: rule.name,
    description: rule.description,
    expression: rule.expression,
    enabled: rule.enabled,
    cluster: rule.cluster,
    namespace: rule.namespace,
    application: rule.application,
    severity: rule.severity,
    preWindowSeconds: rule.preWindowSeconds || 120,
    postWindowSeconds: rule.postWindowSeconds || 60,
    cooldownSeconds: rule.cooldownSeconds || 60,
    sealImmediately: rule.sealImmediately,
  }
}

function scopeLabel(rule: RecordingTriggerRule): string {
  const parts = [rule.cluster, rule.namespace, rule.application].filter(Boolean)
  return parts.length > 0 ? parts.join("/") : "fleet-wide"
}

export const RecordingTriggersPanel = memo(function RecordingTriggersPanel({
  triggers,
  schema,
  loadingSchema,
  loadingKindSchema,
  onRefreshSchema,
  onSelectKindSchema,
  clusterOptions,
  namespaceOptions,
  busyAction,
  nowMs,
  pendingDraft,
  onClearPendingDraft,
  onSaveTrigger,
  onDeleteTrigger,
  onTestExpression,
  onInspectCapsule,
}: {
  triggers: readonly RecordingTriggerRule[]
  schema: GetRecordingTriggerSchemaResponse | null
  loadingSchema: boolean
  loadingKindSchema?: string | null
  onRefreshSchema: () => void
  onSelectKindSchema?: (kind: string, typeId?: string) => void
  clusterOptions: readonly string[]
  namespaceOptions: readonly string[]
  busyAction: string | null
  nowMs?: number
  pendingDraft: RecordingTriggerDraft | null
  onClearPendingDraft: () => void
  onSaveTrigger: (draft: RecordingTriggerDraft) => Promise<RecordingTriggerRule | null>
  onDeleteTrigger: (triggerId: string) => Promise<boolean>
  onTestExpression: (req: {
    expression: string
    cluster?: string
    namespace?: string
    application?: string
  }) => Promise<TestRecordingTriggerResponse | null>
  onInspectCapsule: (capsuleId: string) => void
}) {
  const [composerOpen, setComposerOpen] = useState(false)
  const [composerKey, setComposerKey] = useState(0)
  const [builderInitialMode, setBuilderInitialMode] = useState<"visual" | "code">("visual")
  const [draft, setDraft] = useState<RecordingTriggerDraft>(EMPTY_DRAFT)
  const [formError, setFormError] = useState<string | null>(null)
  const [testResult, setTestResult] = useState<TestRecordingTriggerResponse | null>(null)

  useEffect(() => {
    if (!pendingDraft) return
    setDraft(pendingDraft)
    setBuilderInitialMode("code")
    setComposerKey((k) => k + 1)
    setFormError(null)
    setTestResult(null)
    setComposerOpen(true)
    onClearPendingDraft()
  }, [pendingDraft, onClearPendingDraft])

  const enabledCount = triggers.filter((t) => t.enabled).length
  const totalHits = triggers.reduce((acc, t) => acc + Number(t.hitCount), 0)

  const handleExpressionChange = useCallback((nextExpr: string) => {
    setDraft((prev) => (prev.expression === nextExpr ? prev : { ...prev, expression: nextExpr }))
    setTestResult((prev) => (prev === null ? prev : null))
  }, [])

  const openNewComposer = () => {
    setDraft({ ...EMPTY_DRAFT, expression: "severity_level >= 3" })
    setBuilderInitialMode("visual")
    setComposerKey((k) => k + 1)
    setFormError(null)
    setTestResult(null)
    setComposerOpen(true)
    if (!schema) {
      onRefreshSchema()
    }
  }

  const openEditComposer = (rule: RecordingTriggerRule) => {
    setDraft(ruleToDraft(rule))
    setBuilderInitialMode("code")
    setComposerKey((k) => k + 1)
    setFormError(null)
    setTestResult(null)
    setComposerOpen(true)
    if (!schema) {
      onRefreshSchema()
    }
  }

  const applyPreset = (preset: TriggerPreset) => {
    setDraft((prev) => ({
      ...prev,
      name: prev.id ? prev.name : preset.name,
      description: prev.id ? prev.description : preset.description,
      expression: preset.expression,
      severity: preset.severity,
    }))
    setBuilderInitialMode("code")
    setComposerKey((k) => k + 1)
    setFormError(null)
    setTestResult(null)
  }

  const handleRunTest = async (expr = draft.expression, scope?: { cluster?: string; namespace?: string; application?: string }) => {
    setFormError(null)
    const res = await onTestExpression({
      expression: expr,
      cluster: scope?.cluster ?? draft.cluster,
      namespace: scope?.namespace ?? draft.namespace,
      application: scope?.application ?? draft.application,
    })
    if (res) {
      setTestResult(res)
    }
  }

  const handleSubmit = async (e: React.FormEvent) => {
    e.preventDefault()
    if (!draft.name.trim()) {
      setFormError("Trigger name is required.")
      return
    }
    if (!draft.expression.trim()) {
      setFormError("CEL expression is required.")
      return
    }
    setFormError(null)
    try {
      const saved = await onSaveTrigger(draft)
      if (saved) {
        setComposerOpen(false)
        setDraft(EMPTY_DRAFT)
        setTestResult(null)
      }
    } catch (err) {
      setFormError(err instanceof Error ? err.message : "Failed to compile or save CEL trigger.")
    }
  }

  const handleToggleEnabled = (rule: RecordingTriggerRule) => {
    void onSaveTrigger({
      ...ruleToDraft(rule),
      enabled: !rule.enabled,
    }).catch(() => {})
  }

  const isSaving = busyAction?.startsWith("trigger:save:") ?? false
  const isTesting = busyAction === "trigger:test"

  return (
    <Blueprint aria-label="CEL recording triggers" className="min-w-0">
      <BoardHeader
        title="Recording triggers"
        meta={`${enabledCount}/${triggers.length} active · ${totalHits} hits`}
        actions={
          <ConsoleButton
            tone={composerOpen ? "secondary" : "primary"}
            onMouseEnter={() => void loadCELRuleBuilder()}
            onFocus={() => void loadCELRuleBuilder()}
            onClick={() => {
              if (composerOpen) {
                setComposerOpen(false)
                setFormError(null)
                setTestResult(null)
              } else {
                openNewComposer()
              }
            }}
          >
            <Plus className="size-3.5" />
            {composerOpen ? "Close editor" : "New CEL trigger"}
          </ConsoleButton>
        }
      />

      {composerOpen ? (
        <form
          onSubmit={(e) => void handleSubmit(e)}
          aria-label="CEL recording trigger editor"
          className="space-y-3 border-b border-rule bg-inset/45 px-4 py-3.5"
        >
          <div className="flex flex-wrap items-center justify-between gap-2">
            <div className="flex items-center gap-2">
              <Code2 className="size-4 text-steel-700" />
              <span className="font-cond text-name font-semibold text-foreground">
                {draft.id ? "Edit CEL recording trigger" : "Define CEL recording trigger"}
              </span>
            </div>
            <div className="flex flex-wrap items-center gap-1.5">
              <span className="font-mono text-[11px] text-muted-foreground">Presets:</span>
              {CEL_TRIGGER_PRESETS.map((preset) => (
                <button
                  key={preset.label}
                  type="button"
                  onClick={() => applyPreset(preset)}
                  className="cursor-pointer rounded-sm border border-rule bg-card px-2 py-0.5 font-mono text-[11px] text-neutral-700 transition-colors hover:border-steel-700 hover:text-foreground"
                >
                  {preset.label}
                </button>
              ))}
            </div>
          </div>

          <div className="grid grid-cols-1 gap-3 md:grid-cols-2">
            <label className="block space-y-1">
              <span className="block font-cond text-meta font-medium text-neutral-700">
                Trigger name
              </span>
              <input
                type="text"
                aria-label="Trigger name"
                required
                placeholder="e.g. Checkout canary 5xx spike"
                value={draft.name}
                onChange={(e) => setDraft((prev) => ({ ...prev, name: e.target.value }))}
                className="h-8 w-full border border-rule bg-card px-2.5 text-note text-foreground focus:border-steel-700 focus:outline-none"
              />
            </label>

            <label className="block space-y-1">
              <span className="block font-cond text-meta font-medium text-neutral-700">
                Description (optional)
              </span>
              <input
                type="text"
                aria-label="Trigger description"
                placeholder="What incident or condition this recording captures"
                value={draft.description}
                onChange={(e) => setDraft((prev) => ({ ...prev, description: e.target.value }))}
                className="h-8 w-full border border-rule bg-card px-2.5 text-note text-foreground focus:border-steel-700 focus:outline-none"
              />
            </label>
          </div>

          <Suspense
            fallback={
              <div className="border border-rule bg-inset/40 px-3 py-4 font-mono text-meta text-muted-foreground">
                Loading CEL rule builder…
              </div>
            }
          >
            <LazyCELRuleBuilder
              key={composerKey}
              expression={draft.expression}
              onChangeExpression={handleExpressionChange}
              schema={schema}
              loadingSchema={loadingSchema}
              loadingKindSchema={loadingKindSchema}
              onRefreshSchema={onRefreshSchema}
              onSelectKindSchema={onSelectKindSchema}
              initialMode={builderInitialMode}
            />
          </Suspense>

          <div className="grid grid-cols-2 gap-2.5 sm:grid-cols-3 lg:grid-cols-6">
            <label className="block space-y-1">
              <span className="block font-cond text-[11px] font-medium text-muted-foreground">Cluster scope</span>
              <select
                aria-label="Trigger cluster scope"
                value={draft.cluster}
                onChange={(e) => setDraft((prev) => ({ ...prev, cluster: e.target.value }))}
                className="h-8 w-full border border-rule bg-card px-2 font-mono text-meta text-foreground"
              >
                <option value="">Any cluster</option>
                {clusterOptions.map((cl) => (
                  <option key={cl} value={cl}>
                    {cl}
                  </option>
                ))}
              </select>
            </label>

            <label className="block space-y-1">
              <span className="block font-cond text-[11px] font-medium text-muted-foreground">Namespace scope</span>
              <select
                aria-label="Trigger namespace scope"
                value={draft.namespace}
                onChange={(e) => setDraft((prev) => ({ ...prev, namespace: e.target.value }))}
                className="h-8 w-full border border-rule bg-card px-2 font-mono text-meta text-foreground"
              >
                <option value="">Any namespace</option>
                {namespaceOptions.map((ns) => (
                  <option key={ns} value={ns}>
                    {ns}
                  </option>
                ))}
              </select>
            </label>

            <label className="block space-y-1">
              <span className="block font-cond text-[11px] font-medium text-muted-foreground">Application</span>
              <input
                type="text"
                aria-label="Trigger application scope"
                placeholder="Any app"
                value={draft.application}
                onChange={(e) => setDraft((prev) => ({ ...prev, application: e.target.value }))}
                className="h-8 w-full border border-rule bg-card px-2 font-mono text-meta text-foreground"
              />
            </label>

            <label className="block space-y-1">
              <span className="block font-cond text-[11px] font-medium text-muted-foreground">Cooldown (sec)</span>
              <input
                type="number"
                min={5}
                max={86400}
                aria-label="Cooldown seconds"
                value={draft.cooldownSeconds}
                onChange={(e) => setDraft((prev) => ({ ...prev, cooldownSeconds: Number(e.target.value) || 60 }))}
                className="h-8 w-full border border-rule bg-card px-2 font-mono text-meta tabular-nums text-foreground"
              />
            </label>

            <label className="block space-y-1">
              <span className="block font-cond text-[11px] font-medium text-muted-foreground">Pre-window (sec)</span>
              <input
                type="number"
                min={0}
                max={600}
                aria-label="Pre-window seconds"
                value={draft.preWindowSeconds}
                onChange={(e) => setDraft((prev) => ({ ...prev, preWindowSeconds: Number(e.target.value) || 0 }))}
                className="h-8 w-full border border-rule bg-card px-2 font-mono text-meta tabular-nums text-foreground"
              />
            </label>

            <label className="block space-y-1">
              <span className="block font-cond text-[11px] font-medium text-muted-foreground">Post-window (sec)</span>
              <input
                type="number"
                min={0}
                max={600}
                aria-label="Post-window seconds"
                value={draft.postWindowSeconds}
                onChange={(e) => setDraft((prev) => ({ ...prev, postWindowSeconds: Number(e.target.value) || 0 }))}
                className="h-8 w-full border border-rule bg-card px-2 font-mono text-meta tabular-nums text-foreground"
              />
            </label>
          </div>

          {formError ? (
            <div
              role="alert"
              className="flex items-start gap-2 border border-status-failed-line bg-status-failed-fill px-3 py-2 font-mono text-meta text-status-failed-text"
            >
              <XCircle className="mt-0.5 size-3.5 flex-none" />
              <span>{formError}</span>
            </div>
          ) : null}

          {testResult ? (
            <div
              role="status"
              aria-label="CEL trigger dry-run result"
              className={cn(
                "space-y-2 border px-3 py-2.5 font-mono text-meta",
                testResult.valid
                  ? "border-status-healthy-line bg-card text-foreground"
                  : "border-status-failed-line bg-status-failed-fill text-status-failed-text",
              )}
            >
              <div className="flex flex-wrap items-center justify-between gap-2">
                <span className="inline-flex items-center gap-1.5 font-semibold">
                  {testResult.valid ? (
                    <CheckCircle2 className="size-3.5 text-status-healthy-text" />
                  ) : (
                    <XCircle className="size-3.5 text-status-failed-text" />
                  )}
                  {testResult.valid
                    ? `Valid CEL · matched ${testResult.matchedCount} of ${testResult.evaluatedCount} buffered records`
                    : `Invalid CEL: ${testResult.error}`}
                </span>
                {testResult.valid ? (
                  <span className="text-[11px] text-muted-foreground tabular-nums">
                    {(Number(testResult.evalDurationMicros) / 1000).toFixed(2)} ms
                  </span>
                ) : null}
              </div>

              {testResult.valid && testResult.matchedRecords.length > 0 ? (
                <div className="divide-y divide-rule border-t border-rule pt-1.5">
                  {testResult.matchedRecords.slice(0, 5).map((rec) => (
                    <div
                      key={rec.id || rec.sequence.toString()}
                      className="flex flex-wrap items-baseline gap-x-2 py-1 text-[11px]"
                    >
                      <span className="text-muted-foreground tabular-nums">{formatClockMs(rec.timestampMs)}</span>
                      <span className="font-semibold text-neutral-700">{signalShortLabel(rec.signal)}</span>
                      <span className="text-steel-800">{entityDisplayLabel(rec.entity)}</span>
                      <span className="min-w-0 flex-1 truncate text-foreground">{rec.summary}</span>
                    </div>
                  ))}
                </div>
              ) : null}
            </div>
          ) : null}

          <div className="flex flex-wrap items-center justify-between gap-3 pt-1">
            <div className="flex flex-wrap items-center gap-4 text-meta text-neutral-700">
              <label className="inline-flex cursor-pointer items-center gap-1.5">
                <input
                  type="checkbox"
                  checked={draft.enabled}
                  onChange={(e) => setDraft((prev) => ({ ...prev, enabled: e.target.checked }))}
                />
                <span>Enabled</span>
              </label>
              <label className="inline-flex cursor-pointer items-center gap-1.5">
                <input
                  type="checkbox"
                  checked={draft.sealImmediately}
                  onChange={(e) => setDraft((prev) => ({ ...prev, sealImmediately: e.target.checked }))}
                />
                <span>Seal capsule immediately</span>
              </label>
            </div>

            <div className="flex flex-wrap items-center gap-2">
              <ConsoleButton
                type="button"
                tone="secondary"
                disabled={isTesting || !draft.expression.trim()}
                onClick={() => void handleRunTest()}
              >
                <FlaskConical className="size-3.5" />
                {isTesting ? "Testing…" : "Test against live buffer"}
              </ConsoleButton>
              <ConsoleButton
                type="button"
                tone="secondary"
                onClick={() => {
                  setComposerOpen(false)
                  setFormError(null)
                  setTestResult(null)
                }}
              >
                Cancel
              </ConsoleButton>
              <ConsoleButton type="submit" tone="primary" disabled={isSaving}>
                <Sparkles className="size-3.5" />
                {isSaving ? "Saving…" : draft.id ? "Update trigger" : "Save trigger"}
              </ConsoleButton>
            </div>
          </div>
        </form>
      ) : null}

      {triggers.length === 0 ? (
        <div className="px-4 py-6 text-note text-muted-foreground">
          No CEL recording triggers configured yet. Define a boolean CEL expression to automatically start a lossless
          Flight Recorder capture whenever matching logs, traces, metrics, or Kubernetes events arrive.
        </div>
      ) : (
        <div className="divide-y divide-rule">
          {triggers.map((rule) => {
            const deleteBusy = busyAction === `trigger:delete:${rule.id}`
            const saveBusy = busyAction === `trigger:save:${rule.id}`
            const hitCount = Number(rule.hitCount)
            const watchedKinds = extractTriggerWatchedKinds(rule.expression)

            return (
              <div
                key={rule.id}
                className={cn(
                  "flex flex-col gap-2 px-4 py-3 transition-colors sm:flex-row sm:items-start sm:justify-between",
                  !rule.enabled && "bg-inset/35 opacity-75",
                )}
              >
                <div className="min-w-0 flex-1 space-y-1.5">
                  <div className="flex flex-wrap items-center gap-2">
                    <button
                      type="button"
                      role="switch"
                      aria-checked={rule.enabled}
                      aria-label={rule.enabled ? `Disable trigger ${rule.name}` : `Enable trigger ${rule.name}`}
                      disabled={saveBusy}
                      onClick={() => handleToggleEnabled(rule)}
                      className={cn(
                        "inline-flex h-5 cursor-pointer items-center gap-1 rounded-xs px-1.5 font-mono text-[10px] font-semibold uppercase tracking-[0.04em] transition-colors",
                        rule.enabled
                          ? "bg-status-healthy-fill text-status-healthy-text"
                          : "bg-inset text-muted-foreground",
                      )}
                    >
                      <span
                        aria-hidden
                        className={cn(
                          "size-1.5 rounded-full",
                          rule.enabled ? "bg-status-healthy-text" : "bg-neutral-400",
                        )}
                      />
                      {rule.enabled ? "Active" : "Paused"}
                    </button>

                    <span className="font-cond text-name font-semibold text-foreground">
                      {rule.name}
                    </span>

                    <span className="font-mono text-[11px] text-muted-foreground">
                      {scopeLabel(rule)}
                    </span>

                    {watchedKinds.map((wk) => (
                      <span
                        key={`${wk.kind}|${wk.apiVersion ?? ""}`}
                        title="K8sStreamer dynamically attaches a PartialObjectMetadata informer and full-status promotion for this CRD"
                        className="inline-flex h-5 items-center rounded-xs border border-steel-700/35 bg-inset px-1.5 font-mono text-[10px] font-medium text-steel-800"
                      >
                        watching {wk.kind}
                        {wk.apiVersion ? ` (${wk.apiVersion})` : ""}
                      </span>
                    ))}
                  </div>

                  {rule.description ? (
                    <p className="text-note text-muted-foreground">{rule.description}</p>
                  ) : null}

                  <code className="block max-w-full overflow-x-auto break-words bg-inset px-2 py-1 font-mono text-meta text-foreground">
                    {rule.expression}
                  </code>

                  <div className="flex flex-wrap items-center gap-x-3 gap-y-1 font-mono text-[11px] text-muted-foreground tabular-nums">
                    <span>
                      <strong className="text-foreground">{hitCount}</strong>{" "}
                      {hitCount === 1 ? "capture" : "captures"}
                    </span>
                    <span aria-hidden>·</span>
                    <span>cooldown {rule.cooldownSeconds || 60}s</span>
                    {rule.lastTriggeredAtMs > 0n ? (
                      <>
                        <span aria-hidden>·</span>
                        <span>
                          last fired <RelativeAge ms={rule.lastTriggeredAtMs} nowMs={nowMs} />
                        </span>
                      </>
                    ) : null}
                    {rule.lastCapsuleId ? (
                      <>
                        <span aria-hidden>·</span>
                        <button
                          type="button"
                          onClick={() => onInspectCapsule(rule.lastCapsuleId)}
                          className="cursor-pointer font-semibold text-steel-800 hover:underline"
                        >
                          Inspect last capsule ({rule.lastCapsuleId.slice(-8)})
                        </button>
                      </>
                    ) : null}
                    {rule.lastError ? (
                      <span className="text-status-failed-text">error: {rule.lastError}</span>
                    ) : null}
                  </div>
                </div>

                <div className="flex flex-none items-center gap-1">
                  <button
                    type="button"
                    onClick={() => {
                      openEditComposer(rule)
                      void handleRunTest(rule.expression, {
                        cluster: rule.cluster,
                        namespace: rule.namespace,
                        application: rule.application,
                      })
                    }}
                    title="Dry-run this CEL rule against live Horizon buffer"
                    className="inline-flex h-7 cursor-pointer items-center gap-1 border border-rule bg-card px-2 font-mono text-[11px] text-neutral-700 hover:bg-inset hover:text-foreground"
                  >
                    <Play className="size-3" />
                    Test
                  </button>
                  <button
                    type="button"
                    onClick={() => openEditComposer(rule)}
                    aria-label={`Edit trigger ${rule.name}`}
                    className="inline-flex h-7 cursor-pointer items-center gap-1 border border-rule bg-card px-2 font-mono text-[11px] text-neutral-700 hover:bg-inset hover:text-foreground"
                  >
                    <Pencil className="size-3" />
                    Edit
                  </button>
                  <button
                    type="button"
                    disabled={deleteBusy}
                    onClick={() => void onDeleteTrigger(rule.id)}
                    aria-label={`Delete trigger ${rule.name}`}
                    className="inline-flex h-7 cursor-pointer items-center gap-1 border border-rule bg-card px-2 font-mono text-[11px] text-neutral-600 hover:border-status-failed-line hover:text-status-failed-text disabled:opacity-45"
                  >
                    <Trash2 className="size-3" />
                  </button>
                </div>
              </div>
            )
          })}
        </div>
      )}
    </Blueprint>
  )
})

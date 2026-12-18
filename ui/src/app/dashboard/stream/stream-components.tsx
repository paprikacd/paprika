"use client"

import Link from "next/link"
import {
  Activity,
  ArrowUpRight,
  Bell,
  Boxes,
  ChartNoAxesCombined,
  Check,
  CheckCircle2,
  ChevronDown,
  ChevronRight,
  Code2,
  Copy,
  Crosshair,
  Pin,
  PinOff,
  Rocket,
  ScrollText,
  Server,
} from "lucide-react"
import { memo, useMemo, useState, useSyncExternalStore } from "react"

import { StatusGlyph, StatusPill } from "@/components/ui/status-chip"
import {
  AnomalyStatus,
  DrilldownKind,
  FocusTier,
  StreamSignalKind,
  type AnomalyEvent,
  type FocusTarget,
  type HorizonStats,
  type StreamRecord,
} from "@/gen/paprika/stream/v1/stream_pb"
import { STATUS_TONES } from "@/lib/status-tone"
import { cn } from "@/lib/utils"
import {
  anomalyStatusLabel,
  anomalyStatusTone,
  entityDisplayLabel,
  entityFocusKey,
  focusTargetLabel,
  focusTierLabel,
  focusTierTone,
  formatBytes,
  formatClockMs,
  formatRelativeAge,
  formatWindowSeconds,
  getRecordDisplayMeta,
  horizonPressurePct,
  pressureTone,
  safeDrilldownHref,
  severityLabel,
  severityTone,
  signalShortLabel,
  wireEncodingTag,
} from "./stream-model"
import { extractRecordMetadata, type MetadataTone } from "./stream-metadata"

function metadataBadgeToneClass(tone: MetadataTone): string {
  switch (tone) {
    case "error":
      return "border-status-failed-line bg-status-failed-fill text-status-failed-text"
    case "warning":
      return "border-status-degraded-line bg-status-degraded-fill text-status-degraded-text"
    case "healthy":
      return "border-status-healthy-line bg-status-healthy-fill text-status-healthy-text"
    case "accent":
      return "border-primary/40 bg-primary/10 text-primary"
    case "info":
      return "border-steel-700/35 bg-inset text-steel-800"
    default:
      return "border-rule bg-inset/80 text-neutral-700"
  }
}

function metadataValueToneClass(tone: MetadataTone): string {
  switch (tone) {
    case "error":
      return "font-semibold text-status-failed-text"
    case "warning":
      return "font-semibold text-status-degraded-text"
    case "healthy":
      return "font-semibold text-status-healthy-text"
    case "accent":
      return "font-semibold text-primary"
    case "info":
      return "font-medium text-steel-800"
    default:
      return "text-foreground"
  }
}

// Shared ref-counted, visibility-aware 5s clock so leaf <RelativeAge> nodes
// update without re-rendering StreamView or parent cards every 5 seconds.
const RELATIVE_AGE_INTERVAL_MS = 5_000
let sharedClockNow = Date.now()
const sharedClockListeners = new Set<() => void>()
let sharedClockTimer: ReturnType<typeof setInterval> | null = null
let sharedClockVisAttached = false

function notifySharedClock() {
  sharedClockNow = Date.now()
  sharedClockListeners.forEach((fn) => fn())
}

function handleSharedClockVisibility() {
  if (typeof document !== "undefined" && document.visibilityState === "visible") {
    notifySharedClock()
  }
}

function subscribeSharedClock(listener: () => void): () => void {
  sharedClockListeners.add(listener)
  if (sharedClockTimer === null && typeof window !== "undefined") {
    sharedClockNow = Date.now()
    sharedClockTimer = setInterval(() => {
      if (typeof document !== "undefined" && document.visibilityState === "hidden") return
      notifySharedClock()
    }, RELATIVE_AGE_INTERVAL_MS)
  }
  if (!sharedClockVisAttached && typeof document !== "undefined") {
    sharedClockVisAttached = true
    document.addEventListener("visibilitychange", handleSharedClockVisibility)
  }
  return () => {
    sharedClockListeners.delete(listener)
    if (sharedClockListeners.size === 0) {
      if (sharedClockTimer !== null) {
        clearInterval(sharedClockTimer)
        sharedClockTimer = null
      }
      if (sharedClockVisAttached && typeof document !== "undefined") {
        sharedClockVisAttached = false
        document.removeEventListener("visibilitychange", handleSharedClockVisibility)
      }
    }
  }
}

function getSharedClockSnapshot(): number {
  return sharedClockNow
}

function getSharedClockServerSnapshot(): number {
  return 0
}

export const RelativeAge = memo(function RelativeAge({
  ms,
  nowMs,
  prefix = "",
}: {
  ms: bigint | number
  nowMs?: number
  prefix?: string
}) {
  const clockNow = useSyncExternalStore(
    subscribeSharedClock,
    getSharedClockSnapshot,
    getSharedClockServerSnapshot,
  )
  const effectiveNow = nowMs && nowMs > 0 ? nowMs : clockNow
  const text = formatRelativeAge(ms, effectiveNow)
  if (!text) return null
  return (
    <>
      {prefix}
      {text}
    </>
  )
})

function drilldownIcon(kind: DrilldownKind) {
  switch (kind) {
    case DrilldownKind.DASHBOARD:
      return ChartNoAxesCombined
    case DrilldownKind.APPLICATION:
      return Boxes
    case DrilldownKind.LOGS:
      return ScrollText
    case DrilldownKind.ALERTS:
      return Bell
    case DrilldownKind.EVENTS:
      return Activity
    case DrilldownKind.ROLLOUT:
      return Rocket
    case DrilldownKind.CLUSTER:
      return Server
    default:
      return ArrowUpRight
  }
}

const STREAM_ROW_STYLE = Object.freeze({
  contentVisibility: "auto",
  containIntrinsicSize: "auto 46px",
  contain: "layout style",
} as const)

const STREAM_ROW_VIRTUAL_STYLE = Object.freeze({
  contain: "layout style",
} as const)

const ANOMALY_CARD_STYLE = Object.freeze({
  contentVisibility: "auto",
  containIntrinsicSize: "auto 160px",
  contain: "layout style",
} as const)

export const FocusTargetStrip = memo(function FocusTargetStrip({
  targets,
  activeEntityKey,
  showClusterBadge,
  busyAction,
  onSelectEntity,
  onTogglePin,
}: {
  targets: readonly FocusTarget[]
  activeEntityKey: string
  showClusterBadge: boolean
  busyAction: string | null
  onSelectEntity: (entityKey: string) => void
  onTogglePin: (target: FocusTarget) => void
}) {
  const [showAll, setShowAll] = useState(false)

  if (targets.length === 0) {
    return (
      <div className="px-3.5 py-4 text-note text-muted-foreground">
        No hot or warm entities yet. Activity from Kubernetes events, pod logs, metrics, or traces will rank here automatically.
      </div>
    )
  }

  const visible = showAll ? targets.slice(0, 12) : targets.slice(0, 5)

  return (
    <div>
      <div className="divide-y divide-rule">
        {visible.map((target) => {
          const label = focusTargetLabel(target)
          const selected = activeEntityKey !== "" && (activeEntityKey === target.key || activeEntityKey === label)
          const tierTone = focusTierTone(target.tier)
          const actionKey = `focus:${target.namespace}/${target.application || target.cluster}`
          const isBusy = busyAction === actionKey

          return (
            <div
              key={target.key}
              className={cn(
                "flex flex-col gap-1 px-3.5 py-2 transition-colors",
                selected ? "bg-inset" : "hover:bg-inset/60",
              )}
            >
              <div className="flex flex-wrap items-center justify-between gap-x-2 gap-y-1.5">
                <div className="flex min-w-0 items-center gap-2">
                  <StatusPill
                    tone={tierTone}
                    label={focusTierLabel(target.tier)}
                    className="flex-none"
                  />
                  <button
                    type="button"
                    onClick={() => onSelectEntity(selected ? "" : target.key)}
                    className={cn(
                      "min-w-0 break-all text-left font-mono text-note font-semibold hover:underline sm:break-normal",
                      selected ? "text-steel-800 underline" : "text-foreground",
                    )}
                    title={`Filter stream to ${label}`}
                  >
                    {label}
                  </button>
                  {showClusterBadge && target.cluster ? (
                    <span className="flex-none font-mono text-[11px] text-muted-foreground">
                      {target.cluster}
                    </span>
                  ) : null}
                </div>

                <div className="flex flex-none flex-wrap items-center gap-2.5 font-mono text-meta tabular-nums text-muted-foreground">
                  <span title="Activity attention score">
                    score <strong className="text-foreground">{target.score.toFixed(1)}</strong>
                  </span>
                  {target.activeLogTails > 0 ? (
                    <span
                      className="text-status-progressing-text"
                      title="Active dynamic pod log tailers attached to this entity"
                    >
                      tail ×{target.activeLogTails}
                    </span>
                  ) : null}
                  {target.crdFullPromoted ? (
                    <span
                      className="text-status-degraded-text"
                      title="Tier-2 full CRD JSON inspection active for this hot entity"
                    >
                      crd-full
                    </span>
                  ) : null}
                  {target.anomalyCount > 0 ? (
                    <span className="font-medium text-status-failed-text">
                      {target.anomalyCount} anom
                    </span>
                  ) : null}
                  {target.namespace && target.application ? (
                    <Link
                      href={`/dashboard/application/?namespace=${encodeURIComponent(target.namespace)}&name=${encodeURIComponent(target.application)}&tab=health`}
                      prefetch={false}
                      className="inline-flex items-center gap-0.5 font-cond text-meta font-medium text-steel-800 no-underline hover:underline"
                    >
                      App
                      <ArrowUpRight className="size-3" />
                    </Link>
                  ) : null}
                  <button
                    type="button"
                    disabled={isBusy}
                    onClick={() => onTogglePin(target)}
                    aria-pressed={target.pinned}
                    aria-label={target.pinned ? `Unpin ${label}` : `Pin ${label}`}
                    className={cn(
                      "inline-flex h-6 cursor-pointer items-center gap-1 border px-2 font-cond text-meta font-medium",
                      target.pinned || target.tier === FocusTier.PINNED
                        ? "border-steel-700 bg-steel-700 text-ink-on hover:bg-steel-800"
                        : "border-rule bg-card text-foreground hover:bg-inset",
                      "disabled:opacity-45",
                    )}
                  >
                    {target.pinned ? <PinOff className="size-3" /> : <Pin className="size-3" />}
                    {target.pinned ? "Unpin" : "Pin"}
                  </button>
                </div>
              </div>

              {target.topReason ? (
                <p className="truncate font-mono text-meta text-muted-foreground" title={target.topReason}>
                  {target.topReason}
                </p>
              ) : null}
            </div>
          )
        })}
      </div>
      {targets.length > 5 ? (
        <div className="border-t border-rule bg-inset/40 px-3.5 py-1.5">
          <button
            type="button"
            onClick={() => setShowAll((v) => !v)}
            className="cursor-pointer font-mono text-meta text-steel-700 hover:underline"
          >
            {showAll ? "Show top 5 targets" : `Show all ${Math.min(targets.length, 12)} tracked targets`}
          </button>
        </div>
      ) : null}
    </div>
  )
})

export const HorizonBudgetPanel = memo(function HorizonBudgetPanel({ horizon }: { horizon: HorizonStats | null }) {
  if (!horizon) {
    return (
      <div className="px-3.5 py-4 font-mono text-meta text-muted-foreground">
        Waiting for query horizon telemetry…
      </div>
    )
  }

  const pct = horizonPressurePct(horizon)
  const pTone = pressureTone(pct)
  const barClass = STATUS_TONES[pTone].bar

  return (
    <div className="flex flex-col gap-3 px-3.5 py-3">
      <div>
        <div className="flex flex-wrap items-baseline justify-between gap-2 font-mono text-meta tabular-nums">
          <span className="text-neutral-600 uppercase tracking-[0.06em]">Horizon budget</span>
          <span className="font-medium text-foreground">
            {formatBytes(horizon.usedBytes)} / {formatBytes(horizon.maxBytes)} · {pct}% pressure
          </span>
        </div>
        <div
          className="mt-1.5 h-2 w-full overflow-hidden border border-rule bg-inset"
          role="progressbar"
          aria-label="Query horizon pressure"
          aria-valuenow={pct}
          aria-valuemin={0}
          aria-valuemax={100}
        >
          <div className={cn("h-full transition-all", barClass)} style={{ width: `${Math.max(pct, 2)}%` }} />
        </div>
        <div className="mt-1.5 flex flex-wrap items-center justify-between gap-2 font-mono text-meta text-muted-foreground tabular-nums">
          <span>
            {horizon.bufferedRecords.toLocaleString()} / {horizon.maxRecords.toLocaleString()} recs
          </span>
          <span>
            Hot {formatWindowSeconds(horizon.hotWindowSeconds)} · Warm {formatWindowSeconds(horizon.warmWindowSeconds)}
          </span>
        </div>
      </div>

      <dl className="grid grid-cols-3 gap-x-3 gap-y-2 border-t border-rule pt-2.5 font-mono text-meta tabular-nums sm:grid-cols-6">
        <div>
          <dt className="text-muted-foreground">K8s proto</dt>
          <dd className="font-semibold text-foreground">{horizon.protobufWatchers}</dd>
        </div>
        <div>
          <dt className="text-muted-foreground">CRD meta</dt>
          <dd className="font-semibold text-foreground">{horizon.crdMetadataWatchers}</dd>
        </div>
        <div>
          <dt className="text-muted-foreground">CRD full</dt>
          <dd className="font-semibold text-foreground">{horizon.crdFullPromotions}</dd>
        </div>
        <div>
          <dt className="text-muted-foreground">Log tails</dt>
          <dd className="font-semibold text-foreground">
            {horizon.activeLogTails}/{horizon.maxLogTails}
          </dd>
        </div>
        <div>
          <dt className="text-muted-foreground">Subs</dt>
          <dd className="font-semibold text-foreground">{horizon.activeSubscriptions}</dd>
        </div>
        <div>
          <dt className="text-muted-foreground" title="Routine Normal K8s events suppressed at informer ingress by Query Horizon">
            K8s filtered
          </dt>
          <dd className="font-semibold text-foreground">{horizon.filteredIngressCount.toString()}</dd>
        </div>
      </dl>

      <div className="flex flex-wrap items-center justify-between gap-2 border-t border-rule pt-2 font-mono text-meta text-muted-foreground tabular-nums">
        <span>
          Cursor #{horizon.oldestSequence.toString()} → #{horizon.latestSequence.toString()}
        </span>
        <span>
          Coalesced {horizon.coalescedCount.toString()} · Evicted {horizon.evictedCount.toString()} · Dropped{" "}
          {horizon.droppedCount.toString()}
        </span>
      </div>

      {horizon.heapInuseBytes > 0 || horizon.cacheBytes > 0 || horizon.goroutines > 0 ? (
        <div
          className="flex flex-wrap items-center gap-x-3 gap-y-1 border-t border-rule pt-2 font-mono text-[11px] text-muted-foreground tabular-nums"
          aria-label="Stream runtime resource footprint"
        >
          <span>
            Heap <strong className="text-foreground">{formatBytes(horizon.heapInuseBytes)}</strong>
          </span>
          <span>
            LRU <strong className="text-foreground">{formatBytes(horizon.cacheBytes)}</strong> (
            {Math.round(horizon.cacheHitRatio * 100)}% hit)
          </span>
          <span>
            CPU{" "}
            <strong className="text-foreground">
              {horizon.cpuUtilizationPct.toFixed(1)}%
            </strong>{" "}
            ({(horizon.streamCpuSeconds * 1000).toFixed(0)}ms stream)
          </span>
          {horizon.diskBytes > 0n ? (
            <span>
              Disk <strong className="text-foreground">{formatBytes(horizon.diskBytes)}</strong>
            </span>
          ) : null}
          <span>
            <strong className="text-foreground">{horizon.goroutines.toString()}</strong> goroutines · GC{" "}
            <strong className="text-foreground">{horizon.gcCycles.toString()}</strong>
          </span>
        </div>
      ) : null}
    </div>
  )
})

export const StreamRecordRow = memo(function StreamRecordRow({
  rowKey,
  record,
  showClusterBadge,
  expanded,
  virtualized = false,
  onToggleExpand,
  onFilterEntity,
  onFilterToken,
  onPinEntity,
  onInspectAnomaly,
  onCreateTrigger,
}: {
  rowKey: string
  record: StreamRecord
  showClusterBadge: boolean
  expanded: boolean
  virtualized?: boolean
  onToggleExpand: (rowKey: string) => void
  onFilterEntity: (entityKey: string) => void
  onFilterToken?: (token: string) => void
  onPinEntity: (record: StreamRecord) => void
  onInspectAnomaly: (anomalyId: string) => void
  onCreateTrigger?: (record: StreamRecord) => void
}) {
  const [showRawPayload, setShowRawPayload] = useState(false)
  const [copiedPayload, setCopiedPayload] = useState(false)
  const tone = severityTone(record.severity)
  const wire = wireEncodingTag(record.wireEncoding)
  const { clock, entityLabel, entityKey } = getRecordDisplayMeta(record)
  const meta = extractRecordMetadata(record)

  const handleCopyBody = () => {
    const text = meta.prettyJSON ?? record.body ?? record.summary
    if (text && typeof navigator !== "undefined" && navigator.clipboard?.writeText) {
      void navigator.clipboard.writeText(text).catch(() => {})
    }
    setCopiedPayload(true)
    if (typeof window !== "undefined") {
      window.setTimeout(() => setCopiedPayload(false), 1600)
    }
  }

  return (
    <div
      style={virtualized ? STREAM_ROW_VIRTUAL_STYLE : STREAM_ROW_STYLE}
      className={cn("border-b border-rule/80 last:border-b-0", expanded && "bg-inset/45")}
    >
      <button
        type="button"
        onClick={() => onToggleExpand(rowKey)}
        aria-expanded={expanded}
        className="flex w-full cursor-pointer items-start gap-2.5 px-3.5 py-2.5 text-left hover:bg-inset/60"
      >
        <span className="mt-0.5 flex-none text-muted-foreground" aria-hidden>
          {expanded ? <ChevronDown className="size-3.5" /> : <ChevronRight className="size-3.5" />}
        </span>

        <span className="mt-0.5 hidden w-[76px] flex-none font-mono text-[11px] text-muted-foreground tabular-nums sm:inline">
          {clock}
        </span>

        <StatusGlyph tone={tone} label={severityLabel(record.severity)} className="mt-0.5" />

        <span className="mt-0.5 w-[54px] flex-none font-mono text-[10px] font-semibold tracking-[0.05em] text-neutral-600 uppercase">
          {signalShortLabel(record.signal)}
        </span>

        <div className="min-w-0 flex-1">
          <div className="flex flex-wrap items-baseline gap-x-2 gap-y-0.5">
            <span className="font-mono text-meta font-semibold text-foreground">{entityLabel}</span>
            {showClusterBadge && record.entity?.cluster ? (
              <span className="font-mono text-[11px] text-muted-foreground">
                {record.entity.cluster}
              </span>
            ) : null}
            {record.entity?.pod && record.entity.pod !== record.entity.application ? (
              <span className="truncate font-mono text-[11px] text-muted-foreground">
                {record.entity.pod}
              </span>
            ) : null}
            {record.coalescedCount > 1 ? (
              <span
                className="font-mono text-[11px] text-muted-foreground tabular-nums"
                title="Repeated low-severity records compacted inside the warm query horizon"
              >
                ×{record.coalescedCount}
              </span>
            ) : null}
            {record.anomalyId && record.signal !== StreamSignalKind.ANOMALY ? (
              <span className="font-mono text-[10px] font-semibold uppercase tracking-[0.04em] text-status-failed-text">
                anomaly
              </span>
            ) : null}
          </div>
          <p className="mt-0.5 break-words text-note leading-[1.45] text-neutral-800 [text-wrap:wrap]">
            {meta.cleanSummary}
          </p>
          {meta.inlineBadges.length > 0 ? (
            <div className="mt-1 flex flex-wrap items-center gap-1" aria-label="Extracted event metadata">
              {meta.inlineBadges.map((badge) => (
                <span
                  key={badge.key}
                  title={badge.title ?? badge.label}
                  className={cn(
                    "inline-flex items-center border px-1.5 py-px font-mono text-[10px] leading-[1.35] tabular-nums",
                    metadataBadgeToneClass(badge.tone),
                  )}
                >
                  {badge.label}
                </span>
              ))}
            </div>
          ) : null}
        </div>
      </button>

      {expanded ? (
        <div className="border-t border-rule bg-card px-4 py-3 text-note">
          <div className="flex flex-wrap items-center justify-between gap-2 pb-2 font-mono text-meta text-muted-foreground">
            <span>
              seq #{record.sequence.toString()} · {clock} · source{" "}
              <strong className="text-foreground">{record.source || "stream"}</strong> · wire{" "}
              <strong className="text-foreground">{wire.short}</strong>
              {record.resourceVersion ? ` · rv ${record.resourceVersion}` : ""}
            </span>
            <div className="flex flex-wrap items-center gap-1.5">
              {onCreateTrigger ? (
                <button
                  type="button"
                  onClick={() => onCreateTrigger(record)}
                  className="inline-flex h-6 cursor-pointer items-center gap-1 border border-rule bg-card px-2 font-cond text-meta font-medium text-primary hover:border-primary/60 hover:bg-inset"
                >
                  <Code2 className="size-3" />
                  Create CEL trigger
                </button>
              ) : null}
              {record.entity?.namespace && record.entity?.application ? (
                <Link
                  href={`/dashboard/application/?namespace=${encodeURIComponent(record.entity.namespace)}&name=${encodeURIComponent(record.entity.application)}&tab=health`}
                  prefetch={false}
                  className="inline-flex h-6 items-center gap-1 border border-rule bg-inset px-2 font-cond text-meta font-medium text-steel-800 no-underline hover:border-steel-700 hover:bg-card"
                >
                  <Boxes className="size-3" />
                  Open app
                  <ArrowUpRight className="size-3" />
                </Link>
              ) : null}
              {meta.dashboardId ? (
                <Link
                  href={`/dashboard/insights/?dashboard=${encodeURIComponent(meta.dashboardId)}`}
                  prefetch={false}
                  className="inline-flex h-6 items-center gap-1 border border-rule bg-inset px-2 font-cond text-meta font-medium text-steel-800 no-underline hover:border-steel-700 hover:bg-card"
                >
                  <ChartNoAxesCombined className="size-3" />
                  Dashboard
                  <ArrowUpRight className="size-3" />
                </Link>
              ) : null}
              {record.traceId ? (
                <Link
                  href={`/dashboard/observability/?trace=${encodeURIComponent(record.traceId)}`}
                  prefetch={false}
                  className="inline-flex h-6 items-center gap-1 border border-rule bg-inset px-2 font-cond text-meta font-medium text-steel-800 no-underline hover:border-steel-700 hover:bg-card"
                >
                  <Activity className="size-3" />
                  Trace
                  <ArrowUpRight className="size-3" />
                </Link>
              ) : null}
              {entityKey ? (
                <button
                  type="button"
                  onClick={() => onFilterEntity(entityKey)}
                  className="inline-flex h-6 cursor-pointer items-center gap-1 border border-rule bg-inset px-2 font-cond text-meta font-medium text-foreground hover:bg-card"
                >
                  <Crosshair className="size-3" />
                  Filter entity
                </button>
              ) : null}
              {record.entity?.application || record.entity?.namespace ? (
                <button
                  type="button"
                  onClick={() => onPinEntity(record)}
                  className="inline-flex h-6 cursor-pointer items-center gap-1 border border-rule bg-inset px-2 font-cond text-meta font-medium text-foreground hover:bg-card"
                >
                  <Pin className="size-3" />
                  Pin focus
                </button>
              ) : null}
              {record.anomalyId ? (
                <button
                  type="button"
                  onClick={() => onInspectAnomaly(record.anomalyId)}
                  className="inline-flex h-6 cursor-pointer items-center gap-1 border border-status-failed-line bg-status-failed-fill px-2 font-cond text-meta font-medium text-status-failed-text"
                >
                  View surfaced event
                </button>
              ) : null}
            </div>
          </div>

          {record.metric ? (
            <div className="mb-2 flex flex-wrap items-center gap-4 border border-rule bg-inset px-3 py-1.5 font-mono text-meta tabular-nums">
              <span>
                metric <strong className="text-foreground">{record.metric.metricName}</strong>
              </span>
              <span>
                value{" "}
                <strong className="text-foreground">
                  {record.metric.value.toFixed(2)}
                  {record.metric.unit}
                </strong>
              </span>
              <span>
                baseline{" "}
                <strong className="text-foreground">
                  {record.metric.baselineMean.toFixed(2)}
                  {record.metric.unit}
                </strong>
              </span>
              <span>
                z-score{" "}
                <strong
                  className={
                    Math.abs(record.metric.zScore) >= 3
                      ? "text-status-failed-text"
                      : "text-foreground"
                  }
                >
                  {record.metric.zScore.toFixed(2)}σ
                </strong>
              </span>
            </div>
          ) : null}

          {meta.groups.length > 0 ? (
            <div
              className="mb-2.5 grid grid-cols-1 gap-2 md:grid-cols-2"
              aria-label="Structured event metadata"
            >
              {meta.groups.map((group) => (
                <div key={group.id} className="border border-rule bg-inset/45 px-2.5 py-2">
                  <div className="mb-1.5 font-mono text-[10px] font-semibold tracking-[0.06em] text-muted-foreground uppercase">
                    {group.title}
                  </div>
                  <div className="flex flex-wrap gap-1.5">
                    {group.fields.map((field) =>
                      onFilterToken && field.filterToken ? (
                        <button
                          key={field.key}
                          type="button"
                          onClick={() => onFilterToken(field.filterToken!)}
                          title={`Click to filter stream by ${field.filterToken}`}
                          className={cn(
                            "inline-flex cursor-pointer items-baseline gap-1 border px-1.5 py-0.5 font-mono text-[11px] transition-colors hover:border-steel-700",
                            metadataBadgeToneClass(field.tone),
                          )}
                        >
                          <span className="opacity-75">{field.label}:</span>
                          <span className="max-w-[16rem] truncate font-semibold">{field.value}</span>
                        </button>
                      ) : (
                        <span
                          key={field.key}
                          className={cn(
                            "inline-flex items-baseline gap-1 border px-1.5 py-0.5 font-mono text-[11px]",
                            metadataBadgeToneClass(field.tone),
                          )}
                        >
                          <span className="opacity-75">{field.label}:</span>
                          <span className="max-w-[16rem] truncate font-semibold">{field.value}</span>
                        </span>
                      ),
                    )}
                  </div>
                </div>
              ))}
            </div>
          ) : null}

          {record.body ? (
            <div className="border border-rule bg-inset/50">
              <div className="flex items-center justify-between gap-2 border-b border-rule/80 px-2.5 py-1 font-mono text-[10px] uppercase tracking-[0.05em] text-muted-foreground">
                <span>{meta.parsedJSONEntries ? "Structured JSON payload" : "Event payload"}</span>
                <div className="flex items-center gap-2">
                  {meta.parsedJSONEntries ? (
                    <button
                      type="button"
                      onClick={() => setShowRawPayload((v) => !v)}
                      className="cursor-pointer font-semibold text-steel-800 hover:underline"
                    >
                      {showRawPayload ? "Structured view" : "Raw JSON"}
                    </button>
                  ) : null}
                  <button
                    type="button"
                    onClick={handleCopyBody}
                    className="inline-flex cursor-pointer items-center gap-1 font-semibold text-neutral-700 hover:text-foreground"
                  >
                    {copiedPayload ? <Check className="size-3 text-status-healthy-text" /> : <Copy className="size-3" />}
                    {copiedPayload ? "Copied" : "Copy"}
                  </button>
                </div>
              </div>

              {meta.parsedJSONEntries && !showRawPayload ? (
                <dl className="grid max-h-52 grid-cols-1 gap-x-4 gap-y-1 overflow-auto px-2.5 py-2 font-mono text-[11px] sm:grid-cols-2">
                  {meta.parsedJSONEntries.map((entry) => (
                    <div key={entry.key} className="flex min-w-0 items-baseline gap-1.5">
                      <dt className="flex-none text-muted-foreground">{entry.key}:</dt>
                      <dd className={cn("min-w-0 break-all", metadataValueToneClass(entry.tone))}>
                        {entry.value}
                      </dd>
                    </div>
                  ))}
                </dl>
              ) : (
                <pre className="max-h-48 overflow-auto p-2.5 font-mono text-meta leading-[1.45] whitespace-pre-wrap break-all text-foreground">
                  {meta.prettyJSON ?? record.body}
                </pre>
              )}
            </div>
          ) : null}
        </div>
      ) : null}
    </div>
  )
})

export const AnomalyEventCard = memo(function AnomalyEventCard({
  anomaly,
  nowMs,
  highlighted,
  busy,
  onAcknowledge,
  onResolve,
  onPinEntity,
  onFilterEntity,
}: {
  anomaly: AnomalyEvent
  nowMs?: number
  highlighted: boolean
  busy: boolean
  onAcknowledge: (anomalyId: string) => void
  onResolve: (anomalyId: string) => void
  onPinEntity: (anomaly: AnomalyEvent) => void
  onFilterEntity: (entityKey: string) => void
}) {
  const [evidenceOpen, setEvidenceOpen] = useState(false)
  const sevTone = severityTone(anomaly.severity)
  const statTone = anomalyStatusTone(anomaly.status, anomaly.severity)
  const entityLabel = entityDisplayLabel(anomaly.entity)
  const entityKey = entityFocusKey(anomaly.entity)
  const metaEntries = useMemo(() => Object.entries(anomaly.metadata ?? {}), [anomaly.metadata])
  const { drilldowns } = anomaly
  const safeLinks = useMemo(
    () =>
      drilldowns
        .map((d) => ({ link: d, href: safeDrilldownHref(d.href) }))
        .filter((entry): entry is { link: (typeof drilldowns)[number]; href: string } => entry.href !== null),
    [drilldowns],
  )

  return (
    <article
      id={`anomaly-${anomaly.id}`}
      style={ANOMALY_CARD_STYLE}
      className={cn(
        "border-b border-rule/80 bg-card last:border-b-0",
        highlighted && "bg-inset/65",
      )}
    >
      <div className="flex flex-col gap-2 px-4 py-3.5">
        <div className="flex flex-wrap items-center justify-between gap-2">
          <div className="flex flex-wrap items-center gap-2">
            <StatusPill tone={sevTone} label={severityLabel(anomaly.severity)} />
            <span
              className={cn(
                "font-mono text-[11px] font-medium uppercase tracking-[0.04em]",
                statTone === "failed"
                  ? "text-status-failed-text"
                  : statTone === "healthy"
                    ? "text-status-healthy-text"
                    : "text-muted-foreground",
              )}
            >
              {anomalyStatusLabel(anomaly.status)}
            </span>
            <span className="font-mono text-[11px] text-muted-foreground tabular-nums">
              {anomaly.detector} · {Math.round(anomaly.confidence * 100)}% · ×{anomaly.occurrenceCount}
              <RelativeAge ms={anomaly.lastSeenMs} nowMs={nowMs} prefix=" · " />
            </span>
          </div>
        </div>

        <h3 className="font-cond text-name leading-snug font-semibold text-foreground">
          {anomaly.title}
        </h3>

        <div className="flex flex-wrap items-center gap-x-2 gap-y-1 font-mono text-meta text-muted-foreground">
          {anomaly.entity?.namespace && anomaly.entity?.application ? (
            <Link
              href={`/dashboard/application/?namespace=${encodeURIComponent(anomaly.entity.namespace)}&name=${encodeURIComponent(anomaly.entity.application)}&tab=health`}
              prefetch={false}
              className="inline-flex items-center gap-0.5 font-semibold text-steel-800 hover:underline"
            >
              {entityLabel}
              <ArrowUpRight className="size-3" />
            </Link>
          ) : (
            <span className="font-semibold text-steel-800">{entityLabel}</span>
          )}
          {anomaly.entity?.cluster ? (
            <>
              <span aria-hidden>·</span>
              <span>{anomaly.entity.cluster}</span>
            </>
          ) : null}
          {anomaly.affectedSignals.length > 0 ? (
            <>
              <span aria-hidden>·</span>
              <span className="text-[11px] uppercase">
                {anomaly.affectedSignals.map((sig) => signalShortLabel(sig)).join(", ")}
              </span>
            </>
          ) : null}
          <button
            type="button"
            onClick={() => onFilterEntity(entityKey)}
            className="inline-flex cursor-pointer items-center gap-0.5 text-[11px] text-steel-700 hover:underline"
            title={`Filter stream to ${entityLabel}`}
          >
            <Crosshair className="size-2.5" />
            Filter
          </button>
        </div>

        <p className="text-note leading-[1.45] text-neutral-800">{anomaly.summary}</p>

        {anomaly.causalityHint ? (
          <div className="bg-inset/75 px-2.5 py-1.5 font-mono text-[11px] text-neutral-700">
            <span className="font-semibold text-foreground">Causality:</span> {anomaly.causalityHint}
          </div>
        ) : null}

        {safeLinks.length > 0 ? (
          <div className="flex flex-wrap items-center gap-x-3.5 gap-y-1 pt-0.5">
            {safeLinks.map(({ link, href }) => {
              const Icon = drilldownIcon(link.kind)
              return (
                <Link
                  key={`${link.kind}-${href}`}
                  href={href}
                  prefetch={false}
                  className="inline-flex items-center gap-1 font-cond text-meta font-medium text-steel-800 no-underline hover:underline"
                >
                  <Icon className="size-3.5 flex-none text-muted-foreground" strokeWidth={1.6} />
                  <span>{link.label}</span>
                  <ArrowUpRight className="size-3 flex-none text-muted-foreground" />
                </Link>
              )
            })}
          </div>
        ) : null}

        <div className="flex flex-wrap items-center justify-between gap-2 border-t border-rule/70 pt-2">
          <button
            type="button"
            onClick={() => setEvidenceOpen((v) => !v)}
            aria-expanded={evidenceOpen}
            className="inline-flex cursor-pointer items-center gap-1 font-mono text-meta text-steel-700 hover:underline"
          >
            {evidenceOpen ? <ChevronDown className="size-3.5" /> : <ChevronRight className="size-3.5" />}
            Evidence ({anomaly.evidence.length}) &amp; metadata ({metaEntries.length})
          </button>

          <div className="flex flex-wrap items-center gap-1.5">
            <button
              type="button"
              onClick={() => onPinEntity(anomaly)}
              disabled={busy}
              className="inline-flex h-6 cursor-pointer items-center gap-1 px-1.5 font-cond text-meta font-medium text-muted-foreground hover:text-foreground disabled:opacity-45"
            >
              <Pin className="size-3" />
              Pin
            </button>
            {anomaly.status !== AnomalyStatus.ACKNOWLEDGED && anomaly.status !== AnomalyStatus.RESOLVED ? (
              <button
                type="button"
                onClick={() => onAcknowledge(anomaly.id)}
                disabled={busy}
                className="inline-flex h-6 cursor-pointer items-center gap-1 border border-rule bg-card px-2 font-cond text-meta font-medium text-foreground hover:bg-inset disabled:opacity-45"
              >
                <Check className="size-3" />
                Ack
              </button>
            ) : null}
            {anomaly.status !== AnomalyStatus.RESOLVED ? (
              <button
                type="button"
                onClick={() => onResolve(anomaly.id)}
                disabled={busy}
                className="inline-flex h-6 cursor-pointer items-center gap-1 border border-steel-700 bg-steel-700 px-2 font-cond text-meta font-medium text-ink-on hover:bg-steel-800 disabled:opacity-45"
              >
                <CheckCircle2 className="size-3" />
                Resolve
              </button>
            ) : null}
          </div>
        </div>

        {evidenceOpen ? (
          <div className="flex flex-col gap-2 border-t border-rule pt-2">
            {metaEntries.length > 0 ? (
              <div className="flex flex-wrap gap-1.5">
                {metaEntries.map(([k, v]) => (
                  <span
                    key={k}
                    className="border border-rule bg-inset px-1.5 py-px font-mono text-[11px] text-neutral-600"
                  >
                    {k}=<span className="text-foreground">{v}</span>
                  </span>
                ))}
              </div>
            ) : null}

            {anomaly.evidence.length > 0 ? (
              <ol className="divide-y divide-rule border border-rule bg-inset/60">
                {anomaly.evidence.map((ev, idx) => (
                  <li key={`${ev.timestampMs}-${ev.signal}-${idx}`} className="px-2.5 py-1.5">
                    <div className="flex flex-wrap items-center gap-1.5 font-mono text-[11px] text-muted-foreground tabular-nums">
                      <span>{formatClockMs(ev.timestampMs)}</span>
                      <span className="border border-rule bg-card px-1 text-[10px] font-semibold text-foreground">
                        {signalShortLabel(ev.signal)}
                      </span>
                      {ev.source ? <span>{ev.source}</span> : null}
                      {ev.traceId ? <span>trace={ev.traceId}</span> : null}
                    </div>
                    <p className="mt-0.5 text-meta text-foreground">{ev.summary}</p>
                    {ev.detail && ev.detail !== ev.summary ? (
                      <p className="mt-0.5 break-all font-mono text-[11px] text-muted-foreground">
                        {ev.detail}
                      </p>
                    ) : null}
                  </li>
                ))}
              </ol>
            ) : null}
          </div>
        ) : null}
      </div>
    </article>
  )
})

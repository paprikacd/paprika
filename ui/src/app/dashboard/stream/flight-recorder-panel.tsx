"use client"

import Link from "next/link"
import {
  Copy,
  Check,
  Disc,
  GitBranch,
  HardDrive,
  Pin,
  PinOff,
  Radio,
  Server,
  X,
} from "lucide-react"
import { memo, useEffect, useMemo, useRef, useState } from "react"

import { Blueprint, BoardHeader } from "@/components/ui/blueprint"
import { ConsoleButton } from "@/components/ui/console-button"
import { StatusPill } from "@/components/ui/status-chip"
import {
  CapsuleStatus,
  CaptureTriggerKind,
  type FlightRecorderStats,
  type IncidentCapsule,
  type IncidentCapsuleSummary,
} from "@/gen/paprika/stream/v1/stream_pb"
import { cn } from "@/lib/utils"
import { RelativeAge } from "./stream-components"
import {
  entityDisplayLabel,
  formatBytes,
  formatClockMs,
  safeDrilldownHref,
  severityLabel,
  severityTone,
  signalShortLabel,
} from "./stream-model"

export { ContagionRadarStrip } from "./contagion-radar-strip"

function triggerLabel(kind: CaptureTriggerKind): string {
  switch (kind) {
    case CaptureTriggerKind.ANOMALY:
      return "ANOMALY"
    case CaptureTriggerKind.APP_FAILURE:
      return "APP FAILURE"
    case CaptureTriggerKind.CONTAGION:
      return "CONTAGION"
    case CaptureTriggerKind.MANUAL:
      return "MANUAL"
    case CaptureTriggerKind.CEL_RULE:
      return "CEL RULE"
    default:
      return "AUTO"
  }
}

export const FlightRecorderBoard = memo(function FlightRecorderBoard({
  stats,
  capsules,
  activeCapsule,
  loadingCapsuleId,
  busyAction,
  nowMs,
  onTriggerCapture,
  onInspectCapsule,
  onCloseCapsule,
  onTogglePin,
}: {
  stats: FlightRecorderStats | null
  capsules: readonly IncidentCapsuleSummary[]
  activeCapsule: IncidentCapsule | null
  loadingCapsuleId: string | null
  busyAction: string | null
  nowMs?: number
  onTriggerCapture: () => void
  onInspectCapsule: (capsuleId: string) => void
  onCloseCapsule: () => void
  onTogglePin: (capsuleId: string, pinned: boolean) => void
}) {
  const store = stats?.store
  const diskPct =
    store && store.maxDiskBytes > 0n
      ? Math.min(100, Math.round((Number(store.usedDiskBytes) / Number(store.maxDiskBytes)) * 100))
      : 0

  return (
    <Blueprint aria-label="Black-Box Flight Recorder" className="min-w-0">
      <BoardHeader
        title="Incident capsules"
        meta={
          store
            ? `${store.storedCapsules}/${store.maxCapsules} · ${formatBytes(store.usedDiskBytes)}`
            : `${capsules.length} capsules`
        }
        actions={
          <ConsoleButton
            tone="secondary"
            disabled={busyAction === "capture:trigger"}
            onClick={onTriggerCapture}
          >
            <Disc className="size-3.5 text-status-failed-text" />
            {busyAction === "capture:trigger" ? "Capturing…" : "Capture black-box now"}
          </ConsoleButton>
        }
      />

      {/* Persistent Disk LRU Telemetry Bar */}
      <div className="flex flex-wrap items-center justify-between gap-3 border-b border-rule bg-inset/45 px-4 py-2">
        <div className="flex flex-wrap items-center gap-x-4 gap-y-1 font-mono text-meta text-muted-foreground tabular-nums">
          <span className="inline-flex items-center gap-1.5 text-foreground">
            <HardDrive className="size-3.5 text-steel-700" />
            <strong>{store ? formatBytes(store.usedDiskBytes) : "0 B"}</strong> /{" "}
            {store ? formatBytes(store.maxDiskBytes) : "128 MiB"} ({diskPct}%)
          </span>
          {store ? (
            <span>{store.persistent ? "disk gzip LRU" : "mem LRU"}</span>
          ) : null}
          {store && store.compressionRatio > 1 ? (
            <span>
              gzip <strong className="text-foreground">{store.compressionRatio.toFixed(1)}×</strong>
            </span>
          ) : null}
          <span>
            active <strong className="text-foreground">{stats?.activeCaptures ?? 0}</strong>
          </span>
          <span>
            evicted{" "}
            <strong className="text-foreground">{store ? store.evictedCount.toString() : "0"}</strong>
          </span>
          <span>
            pinned <strong className="text-foreground">{store?.pinnedCapsules ?? 0}</strong>
          </span>
        </div>
        <div className="h-1.5 w-32 overflow-hidden bg-rule/60" aria-hidden>
          <div className="h-full bg-steel-700 transition-all" style={{ width: `${Math.max(diskPct, 3)}%` }} />
        </div>
      </div>

      {/* Captured Capsules List */}
      {capsules.length === 0 ? (
        <div className="px-3.5 py-4 text-note text-muted-foreground">
          No Flight Recorder capsules yet. Critical/Error anomalies, top-level Application failures, or clicking{" "}
          <strong className="text-foreground">Capture black-box now</strong> automatically freezes pre-crash history and records lossless post-crash telemetry to the persistent LRU store.
        </div>
      ) : (
        <div className="divide-y divide-rule">
          {capsules.slice(0, 8).map((cap) => {
            const isCapturing = cap.status === CapsuleStatus.CAPTURING
            const isSelected = activeCapsule?.summary?.id === cap.id
            const isLoading = loadingCapsuleId === cap.id
            const isPinBusy = busyAction === `capsule-pin:${cap.id}`
            const topChange = cap.suspectChanges[0]

            return (
              <div
                key={cap.id}
                className={cn(
                  "flex flex-wrap items-center justify-between gap-2 px-3.5 py-2 transition-colors",
                  isSelected ? "bg-inset" : "hover:bg-inset/50",
                )}
              >
                <div className="min-w-0 flex-1 space-y-0.5">
                  <div className="flex flex-wrap items-center gap-1.5">
                    <StatusPill
                      tone={isCapturing ? "progressing" : severityTone(cap.severity)}
                      label={isCapturing ? "CAPTURING" : "SEALED"}
                    />
                    <span
                      className={cn(
                        "font-mono text-[10px] font-semibold uppercase tracking-[0.04em]",
                        cap.triggerKind === CaptureTriggerKind.CEL_RULE
                          ? "bg-primary/10 px-1.5 py-px text-primary"
                          : "text-muted-foreground",
                      )}
                    >
                      {triggerLabel(cap.triggerKind)}
                    </span>
                    <button
                      type="button"
                      onClick={() => onInspectCapsule(cap.id)}
                      className="min-w-0 break-words text-left font-mono text-note font-semibold text-foreground hover:underline cursor-pointer sm:truncate"
                    >
                      {cap.title}
                    </button>
                  </div>
                  <div className="flex flex-wrap items-center gap-x-2.5 gap-y-0.5 font-mono text-[11px] text-neutral-600 tabular-nums">
                    {cap.entity?.namespace && cap.entity?.application ? (
                      <Link
                        href={`/dashboard/application/?namespace=${encodeURIComponent(cap.entity.namespace)}&name=${encodeURIComponent(cap.entity.application)}&tab=health`}
                        prefetch={false}
                        className="font-semibold text-steel-800 hover:underline"
                      >
                        {entityDisplayLabel(cap.entity)}
                      </Link>
                    ) : (
                      <span className="text-foreground">{entityDisplayLabel(cap.entity)}</span>
                    )}
                    <span aria-hidden>·</span>
                    <span>
                      {cap.recordCount} recs ({cap.preTriggerCount} pre / {cap.postTriggerCount} post)
                    </span>
                    <span aria-hidden>·</span>
                    <span>{formatBytes(cap.compressedBytes)} gz</span>
                    <span aria-hidden>·</span>
                    <span>
                      <RelativeAge ms={cap.triggeredAtMs} nowMs={nowMs} />
                    </span>
                    {topChange ? (
                      <>
                        <span aria-hidden>·</span>
                        <span className="text-steel-800">
                          suspect: {topChange.kind} {topChange.revision ? `(${topChange.revision})` : ""}{" "}
                          {Math.round(topChange.confidence * 100)}%
                        </span>
                      </>
                    ) : null}
                  </div>
                </div>

                <div className="flex flex-none items-center gap-1.5">
                  <button
                    type="button"
                    disabled={isPinBusy}
                    onClick={() => onTogglePin(cap.id, !cap.pinned)}
                    title={cap.pinned ? "Unpin capsule (allow persistent LRU eviction)" : "Pin capsule (protect from LRU eviction)"}
                    className={cn(
                      "inline-flex h-7 cursor-pointer items-center gap-1 border px-2 font-mono text-[11px]",
                      cap.pinned
                        ? "border-primary bg-primary text-primary-foreground"
                        : "border-rule bg-card text-foreground hover:bg-inset",
                    )}
                  >
                    {cap.pinned ? <PinOff className="size-3" /> : <Pin className="size-3" />}
                    {cap.pinned ? "Pinned" : "Keep"}
                  </button>
                  <button
                    type="button"
                    disabled={isLoading}
                    onClick={() => (isSelected ? onCloseCapsule() : onInspectCapsule(cap.id))}
                    className="h-7 cursor-pointer border border-rule bg-card px-2.5 font-mono text-[11px] font-semibold text-foreground hover:bg-inset"
                  >
                    {isLoading ? "Loading…" : isSelected ? "Close" : "Inspect"}
                  </button>
                </div>
              </div>
            )
          })}
        </div>
      )}

      {/* Active Black-Box Capsule Forensic Inspector */}
      {activeCapsule?.summary ? (
        <CapsuleInspectorDrawer capsule={activeCapsule} onClose={onCloseCapsule} />
      ) : null}
    </Blueprint>
  )
})

function CapsuleInspectorDrawer({
  capsule,
  onClose,
}: {
  capsule: IncidentCapsule
  onClose: () => void
}) {
  const [phaseFilter, setPhaseFilter] = useState<"all" | "pre" | "post">("all")
  const [copied, setCopied] = useState(false)
  const copiedTimerRef = useRef<ReturnType<typeof setTimeout> | null>(null)
  const summary = capsule.summary!

  useEffect(() => {
    return () => {
      if (copiedTimerRef.current !== null) {
        clearTimeout(copiedTimerRef.current)
        copiedTimerRef.current = null
      }
    }
  }, [])

  const filteredRecords = useMemo(() => {
    const trigMs = summary.triggeredAtMs
    return capsule.records.filter((r) => {
      if (phaseFilter === "pre") return r.timestampMs <= trigMs
      if (phaseFilter === "post") return r.timestampMs > trigMs
      return true
    })
  }, [capsule.records, phaseFilter, summary.triggeredAtMs])

  const handleCopyBrief = () => {
    if (typeof navigator !== "undefined" && navigator.clipboard) {
      void navigator.clipboard.writeText(summary.brief)
      setCopied(true)
      if (copiedTimerRef.current !== null) clearTimeout(copiedTimerRef.current)
      copiedTimerRef.current = setTimeout(() => {
        copiedTimerRef.current = null
        setCopied(false)
      }, 1500)
    }
  }

  return (
    <div
      aria-label="Flight Recorder capsule inspector"
      className="min-w-0 overflow-x-hidden border-t-2 border-steel-700 bg-inset/40 p-3.5 space-y-3"
    >
      {/* Inspector Header + Brief */}
      <div className="flex flex-wrap items-start justify-between gap-2">
        <div className="min-w-0 space-y-1">
          <div className="flex flex-wrap items-center gap-2">
            <Radio className="size-3.5 text-steel-700" />
            <span className="font-mono text-note font-bold text-foreground">{summary.id}</span>
            <StatusPill tone={severityTone(summary.severity)} label={severityLabel(summary.severity)} />
            <span className="font-mono text-[11px] text-neutral-600">
              {formatClockMs(summary.windowStartMs)} → {formatClockMs(summary.windowEndMs)}
            </span>
          </div>
          <p className="break-words border border-rule bg-card px-2.5 py-1.5 font-mono text-[11px] text-foreground">
            {summary.brief}
          </p>
        </div>

        <div className="flex items-center gap-1.5">
          <button
            type="button"
            onClick={handleCopyBrief}
            className="inline-flex h-7 cursor-pointer items-center gap-1 border border-rule bg-card px-2 font-mono text-[11px] text-foreground hover:bg-inset"
          >
            {copied ? <Check className="size-3 text-status-healthy-text" /> : <Copy className="size-3" />}
            {copied ? "Copied" : "Copy brief"}
          </button>
          <button
            type="button"
            onClick={onClose}
            aria-label="Close capsule inspector"
            className="inline-flex h-7 w-7 cursor-pointer items-center justify-center border border-rule bg-card text-foreground hover:bg-inset"
          >
            <X className="size-3.5" />
          </button>
        </div>
      </div>

      {/* Suspect Changes ("What Changed?") + Causal Chain */}
      <div className="grid grid-cols-1 gap-3 lg:grid-cols-2">
        <div className="min-w-0 border border-rule bg-card p-2.5">
          <div className="mb-1.5 flex items-center gap-1.5 font-mono text-[10px] font-semibold uppercase tracking-[0.06em] text-neutral-600">
            <GitBranch className="size-3" />
            <span>What Changed? — Ranked Suspect Changes ({summary.suspectChanges.length})</span>
          </div>
          {summary.suspectChanges.length === 0 ? (
            <p className="text-meta text-muted-foreground">No recent rollout or resource changes observed in the preceding 15m.</p>
          ) : (
            <ul className="space-y-1.5 font-mono text-[11px]">
              {summary.suspectChanges.map((ch, i) => (
                <li key={`${ch.timestampMs}-${i}`} className="border border-rule bg-inset/60 px-2 py-1">
                  <div className="flex flex-wrap items-center justify-between gap-1">
                    <span className="font-semibold text-foreground">
                      {ch.kind} {ch.revision ? `(${ch.revision})` : ""}
                    </span>
                    <span className="text-steel-800 tabular-nums">
                      {Math.round(ch.confidence * 100)}% match · -{Math.round(ch.leadSeconds)}s prior
                    </span>
                  </div>
                  <div className="truncate text-neutral-600">{ch.summary}</div>
                </li>
              ))}
            </ul>
          )}
        </div>

        <div className="min-w-0 border border-rule bg-card p-2.5">
          <div className="mb-1.5 flex items-center gap-1.5 font-mono text-[10px] font-semibold uppercase tracking-[0.06em] text-neutral-600">
            <Server className="size-3" />
            <span>Causal Chain ({capsule.causalEdges.length}) & Live Snapshots ({capsule.resourceSnapshots.length})</span>
          </div>
          {capsule.causalEdges.length > 0 ? (
            <ul className="space-y-1 font-mono text-[11px]">
              {capsule.causalEdges.map((edge, i) => (
                <li key={`${edge.fromStage}-${edge.toStage}-${i}`} className="flex items-start gap-1.5">
                  <span className="flex-none border border-rule bg-inset px-1 py-px text-[10px] uppercase text-steel-800">
                    {edge.fromStage} → {edge.toStage}
                  </span>
                  <span className="min-w-0 break-words text-foreground">{edge.description}</span>
                </li>
              ))}
            </ul>
          ) : (
            <p className="text-meta text-muted-foreground">Causal stages build automatically as multi-signal evidence arrives.</p>
          )}
          {capsule.novelLogTemplates.length > 0 ? (
            <div className="mt-2 border-t border-rule pt-1.5">
              <div className="font-mono text-[10px] font-semibold uppercase text-neutral-600">
                Novel Error Templates
              </div>
              {capsule.novelLogTemplates.slice(0, 3).map((tpl) => (
                <div key={tpl.hash} className="truncate font-mono text-[11px] text-status-failed-text">
                  ×{tpl.count} {tpl.sample}
                </div>
              ))}
            </div>
          ) : null}
        </div>
      </div>

      {/* Drilldowns */}
      {capsule.drilldowns.length > 0 ? (
        <div className="flex flex-wrap items-center gap-1.5">
          {capsule.drilldowns.map((link, idx) => {
            const href = safeDrilldownHref(link.href)
            if (!href) return null
            return (
              <Link
                key={`${link.kind}-${link.href}-${idx}`}
                href={href}
                prefetch={false}
                className="inline-flex h-6 items-center gap-1 border border-rule bg-card px-2 font-mono text-[11px] text-steel-800 hover:bg-inset"
              >
                {link.label}
              </Link>
            )
          })}
        </div>
      ) : null}

      {/* Pre / Post-Trigger Lossless Timeline Scrubber */}
      <div className="border border-rule bg-card">
        <div className="flex flex-wrap items-center justify-between gap-2 border-b border-rule bg-inset/50 px-2.5 py-1.5">
          <span className="font-mono text-[10px] font-semibold uppercase tracking-[0.06em] text-neutral-600">
            Captured Lossless Timeline ({filteredRecords.length} records)
          </span>
          <div className="inline-flex border border-rule bg-card p-0.5" role="group" aria-label="Capsule timeline window">
            {(
              [
                { id: "all", label: `All (${capsule.records.length})` },
                { id: "pre", label: `Pre-crash (${summary.preTriggerCount})` },
                { id: "post", label: `Post-crash (${summary.postTriggerCount})` },
              ] as const
            ).map((tab) => (
              <button
                key={tab.id}
                type="button"
                aria-pressed={phaseFilter === tab.id}
                onClick={() => setPhaseFilter(tab.id)}
                className={cn(
                  "h-5 cursor-pointer px-2 font-mono text-[10px] font-medium",
                  phaseFilter === tab.id ? "bg-primary text-primary-foreground" : "text-neutral-600 hover:text-foreground",
                )}
              >
                {tab.label}
              </button>
            ))}
          </div>
        </div>
        <div className="max-h-60 divide-y divide-rule overflow-y-auto font-mono text-[11px]">
          {filteredRecords.slice(0, 80).map((rec, idx) => (
            <div key={`${rec.id}-${idx}`} className="flex flex-wrap items-center gap-2 px-2.5 py-1">
              <span className="flex-none text-neutral-500 tabular-nums">{formatClockMs(rec.timestampMs)}</span>
              <span className="flex-none border border-rule bg-inset px-1 text-[10px] uppercase text-neutral-700">
                {signalShortLabel(rec.signal)}
              </span>
              <span className="min-w-0 flex-1 truncate text-foreground">{rec.summary}</span>
              {rec.traceId ? (
                <span className="flex-none text-[10px] text-steel-700">trace:{rec.traceId.slice(0, 8)}</span>
              ) : null}
            </div>
          ))}
        </div>
      </div>
    </div>
  )
}

"use client"

import Link from "next/link"
import { ShieldAlert, ShieldCheck, ShieldOff, Split, Zap } from "lucide-react"
import { memo } from "react"

import { Blueprint, BoardHeader } from "@/components/ui/blueprint"
import { StatusPill } from "@/components/ui/status-chip"
import { insightsAlertsHref } from "@/lib/insights-link"
import type { StatusTone } from "@/lib/status-tone"
import {
  RolloutVerdict,
  WaveBreakerState,
  type RolloutGuardStatus,
  type WaveBreaker,
} from "@/gen/paprika/stream/v1/stream_pb"
import { cn } from "@/lib/utils"
import { RelativeAge } from "./stream-components"

function verdictTone(v: RolloutVerdict): StatusTone {
  switch (v) {
    case RolloutVerdict.ROLLBACK:
      return "failed"
    case RolloutVerdict.HOLD:
      return "degraded"
    case RolloutVerdict.HEALTHY:
      return "healthy"
    default:
      return "unknown"
  }
}

function verdictLabel(v: RolloutVerdict): string {
  switch (v) {
    case RolloutVerdict.ROLLBACK:
      return "AUTO-ROLLBACK"
    case RolloutVerdict.HOLD:
      return "HOLD CANARY"
    case RolloutVerdict.HEALTHY:
      return "HEALTHY"
    default:
      return "EVALUATING"
  }
}

export const RolloutGuardianBoard = memo(function RolloutGuardianBoard({
  guards,
  breakers,
  busyAction,
  nowMs,
  onInspectCapsule,
  onResetBreaker,
  onTripManualBreaker,
}: {
  guards: readonly RolloutGuardStatus[]
  breakers: readonly WaveBreaker[]
  busyAction: string | null
  nowMs?: number
  onInspectCapsule: (capsuleId: string) => void
  onResetBreaker: (breakerId: string) => void
  onTripManualBreaker: () => void
}) {
  const trippedCount = breakers.filter((b) => b.state === WaveBreakerState.TRIPPED).length

  return (
    <Blueprint aria-label="Streaming Rollout Guardian and Wave Circuit-Breakers">
      <BoardHeader
        title="Rollout guardian & wave breakers"
        meta={`${guards.length} guarded ${guards.length === 1 ? "rollout" : "rollouts"} · ${trippedCount} tripped wave ${trippedCount === 1 ? "breaker" : "breakers"}`}
        actions={
          <button
            type="button"
            disabled={busyAction === "wave:trip"}
            onClick={onTripManualBreaker}
            className="inline-flex h-6 cursor-pointer items-center gap-1 border border-rule bg-card px-2 font-mono text-[11px] font-medium text-foreground hover:bg-inset"
          >
            <Zap className="size-3 text-status-failed-text" />
            {busyAction === "wave:trip" ? "Halting…" : "Halt fleet wave"}
          </button>
        }
      />

      {/* Multi-Cluster Promotion Wave Circuit-Breakers */}
      {breakers.length > 0 ? (
        <div className="divide-y divide-rule border-b border-rule">
          {breakers.map((b) => {
            const tripped = b.state === WaveBreakerState.TRIPPED
            const busy = busyAction === `wave-reset:${b.id}`
            return (
              <div
                key={b.id}
                className={cn(
                  "flex flex-wrap items-start justify-between gap-3 px-3.5 py-2.5",
                  tripped ? "bg-status-failed-fill/40" : "bg-inset/30",
                )}
              >
                <div className="min-w-0 flex-1 space-y-1">
                  <div className="flex flex-wrap items-center gap-2">
                    {tripped ? (
                      <ShieldOff className="size-3.5 flex-none text-status-failed-text" />
                    ) : (
                      <ShieldCheck className="size-3.5 flex-none text-status-healthy-text" />
                    )}
                    <StatusPill
                      tone={tripped ? "failed" : "healthy"}
                      label={tripped ? "WAVE HALTED" : "OVERRIDDEN"}
                    />
                    <span className="border border-rule bg-card px-1.5 py-px font-mono text-[10px] font-semibold uppercase text-neutral-700">
                      {b.triggerSource}
                    </span>
                    <span className="font-mono text-note font-semibold text-foreground">
                      {b.scopeKey}
                    </span>
                    <span className="font-mono text-[11px] text-neutral-500 tabular-nums">
                      <RelativeAge ms={b.updatedAtMs} nowMs={nowMs} />
                    </span>
                  </div>
                  <p className="font-mono text-[11px] text-foreground">{b.reason}</p>
                  <div className="flex flex-wrap items-center gap-x-3 gap-y-1 font-mono text-[11px] text-neutral-600 tabular-nums">
                    {b.affectedClusters.length > 0 ? (
                      <span>
                        affected: <strong className="text-status-failed-text">{b.affectedClusters.join(", ")}</strong>
                      </span>
                    ) : null}
                    {b.protectedClusters.length > 0 ? (
                      <span>
                        shielded healthy clusters:{" "}
                        <strong className="text-status-healthy-text">{b.protectedClusters.join(", ")}</strong>
                      </span>
                    ) : null}
                    {!tripped && b.resetBy ? (
                      <span>
                        cleared by <strong className="text-foreground">{b.resetBy}</strong> ({b.resetReason})
                      </span>
                    ) : null}
                  </div>
                </div>

                <div className="flex flex-none flex-wrap items-center gap-1.5">
                  {b.namespace && b.application ? (
                    <>
                      <Link
                        href={`/dashboard/application/?namespace=${encodeURIComponent(b.namespace)}&name=${encodeURIComponent(b.application)}&tab=health`}
                        prefetch={false}
                        className="inline-flex h-7 items-center border border-rule bg-card px-2 font-mono text-[11px] font-medium text-foreground no-underline hover:bg-inset"
                      >
                        App & metrics
                      </Link>
                      <Link
                        href={insightsAlertsHref({ namespace: b.namespace, name: b.application })}
                        prefetch={false}
                        className="inline-flex h-7 items-center border border-rule bg-card px-2 font-mono text-[11px] font-medium text-foreground no-underline hover:bg-inset"
                      >
                        Alerts
                      </Link>
                    </>
                  ) : null}
                  {b.capsuleId ? (
                    <button
                      type="button"
                      onClick={() => onInspectCapsule(b.capsuleId)}
                      className="h-7 cursor-pointer border border-steel-700 bg-card px-2 font-mono text-[11px] font-medium text-steel-800 hover:bg-inset"
                    >
                      Capsule {b.capsuleId.slice(-8)}
                    </button>
                  ) : null}
                  {tripped ? (
                    <button
                      type="button"
                      disabled={busy}
                      onClick={() => onResetBreaker(b.id)}
                      className="h-7 cursor-pointer border border-rule bg-card px-2.5 font-mono text-[11px] font-semibold text-foreground hover:bg-inset"
                    >
                      {busy ? "Clearing…" : "Override & resume"}
                    </button>
                  ) : null}
                </div>
              </div>
            )
          })}
        </div>
      ) : null}

      {/* Live Canary vs Stable Differential Guards */}
      {guards.length === 0 ? (
        <div className="px-3.5 py-4 text-note text-muted-foreground">
          No active canary rollouts under differential watch. Active Paprika{" "}
          <strong className="text-foreground">Rollout</strong> revisions automatically pin pod log tailers and compare
          canary vs stable cohorts across novel log templates, K8s failures, trace latency, and metric z-scores in real
          time.
        </div>
      ) : (
        <div className="divide-y divide-rule">
          {guards.map((g) => {
            const delta = g.delta
            const novelCount = delta?.novelCanaryLogTemplates.length ?? 0
            return (
              <div key={g.id} className="space-y-2 px-3.5 py-2.5">
                <div className="flex flex-wrap items-center justify-between gap-2">
                  <div className="flex flex-wrap items-center gap-2">
                    <Split className="size-3.5 text-steel-700" />
                    <StatusPill tone={verdictTone(g.verdict)} label={verdictLabel(g.verdict)} />
                    <Link
                      href={`/dashboard/application/?namespace=${encodeURIComponent(g.namespace)}&name=${encodeURIComponent(g.application)}&tab=health`}
                      prefetch={false}
                      className="font-mono text-note font-semibold text-foreground hover:underline"
                    >
                      {g.namespace}/{g.application}
                    </Link>
                    {g.canaryRevision ? (
                      <span className="border border-rule bg-inset px-1.5 py-px font-mono text-[10px] font-semibold text-neutral-700">
                        {g.canaryRevision}
                      </span>
                    ) : null}
                    {g.canaryWeight > 0 ? (
                      <span className="font-mono text-[11px] text-neutral-600 tabular-nums">
                        {g.canaryWeight}% canary
                      </span>
                    ) : null}
                    <span className="font-mono text-[11px] text-neutral-500">({g.cluster})</span>
                  </div>

                  <div className="flex flex-wrap items-center gap-1.5 font-mono text-[11px] tabular-nums">
                    <span className="text-neutral-600">
                      guard score:{" "}
                      <strong
                        className={cn(
                          g.score < 50
                            ? "text-status-failed-text"
                            : g.score < 80
                              ? "text-status-degraded-text"
                              : "text-status-healthy-text",
                        )}
                      >
                        {g.score.toFixed(0)}/100
                      </strong>
                    </span>
                    <Link
                      href={`/dashboard/application/?namespace=${encodeURIComponent(g.namespace)}&name=${encodeURIComponent(g.application)}&tab=health`}
                      prefetch={false}
                      className="inline-flex h-6 items-center border border-rule bg-card px-2 font-mono text-[11px] font-medium text-foreground no-underline hover:bg-inset"
                    >
                      App & metrics
                    </Link>
                    <Link
                      href={insightsAlertsHref({ namespace: g.namespace, name: g.application })}
                      prefetch={false}
                      className="inline-flex h-6 items-center border border-rule bg-card px-2 font-mono text-[11px] font-medium text-foreground no-underline hover:bg-inset"
                    >
                      Alerts
                    </Link>
                    <Link
                      href={`/dashboard/rollouts/detail/?namespace=${encodeURIComponent(g.namespace)}&name=${encodeURIComponent(`${g.application}-rollout`)}`}
                      prefetch={false}
                      className="inline-flex h-6 items-center border border-rule bg-card px-2 font-mono text-[11px] font-medium text-foreground no-underline hover:bg-inset"
                    >
                      Rollout
                    </Link>
                    {g.capsuleId ? (
                      <button
                        type="button"
                        onClick={() => onInspectCapsule(g.capsuleId)}
                        className="h-6 cursor-pointer border border-steel-700 bg-card px-2 font-mono text-[11px] font-medium text-steel-800 hover:bg-inset"
                      >
                        Inspect capsule
                      </button>
                    ) : null}
                  </div>
                </div>

                {/* 4-Signal Canary vs Stable Differential Grid */}
                {delta ? (
                  <div className="grid grid-cols-2 gap-2 font-mono text-[11px] tabular-nums sm:grid-cols-4">
                    <div className="border border-rule bg-inset/50 px-2 py-1">
                      <div className="text-[10px] uppercase text-neutral-500">Novel canary logs</div>
                      <div className={cn("font-semibold", novelCount > 0 ? "text-status-failed-text" : "text-foreground")}>
                        {novelCount} novel ({delta.canaryLogErrors} vs {delta.stableLogErrors} err)
                      </div>
                    </div>
                    <div className="border border-rule bg-inset/50 px-2 py-1">
                      <div className="text-[10px] uppercase text-neutral-500">K8s / probe fails</div>
                      <div
                        className={cn(
                          "font-semibold",
                          delta.canaryK8sFailures > delta.stableK8sFailures
                            ? "text-status-failed-text"
                            : "text-foreground",
                        )}
                      >
                        canary {delta.canaryK8sFailures} vs stable {delta.stableK8sFailures}
                      </div>
                    </div>
                    <div className="border border-rule bg-inset/50 px-2 py-1">
                      <div className="text-[10px] uppercase text-neutral-500">Trace latency / err</div>
                      <div className="font-semibold text-foreground">
                        {delta.canaryTraceLatencyMs > 0 ? `${Math.round(delta.canaryTraceLatencyMs)}ms` : "—"} vs{" "}
                        {delta.stableTraceLatencyMs > 0 ? `${Math.round(delta.stableTraceLatencyMs)}ms` : "—"} (
                        {delta.canaryTraceErrors}/{delta.stableTraceErrors} err)
                      </div>
                    </div>
                    <div className="border border-rule bg-inset/50 px-2 py-1">
                      <div className="text-[10px] uppercase text-neutral-500">Metric max z-score</div>
                      <div
                        className={cn(
                          "font-semibold",
                          delta.canaryMetricMaxZ >= 3 ? "text-status-failed-text" : "text-foreground",
                        )}
                      >
                        {delta.canaryMetricMaxZ.toFixed(1)}σ vs {delta.stableMetricMaxZ.toFixed(1)}σ
                      </div>
                    </div>
                  </div>
                ) : null}

                {g.reasons.length > 0 ? (
                  <div className="flex flex-wrap items-center gap-1.5 font-mono text-[11px] text-status-failed-text">
                    <ShieldAlert className="size-3.5 flex-none" />
                    <span>{g.reasons.join(" · ")}</span>
                  </div>
                ) : null}
              </div>
            )
          })}
        </div>
      )}
    </Blueprint>
  )
})

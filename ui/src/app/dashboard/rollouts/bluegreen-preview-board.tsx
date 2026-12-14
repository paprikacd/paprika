"use client"

import { useId } from "react"
import { ArrowRightLeft, CheckCircle2, Clock, RotateCcw, ShieldAlert } from "lucide-react"

import type { Rollout } from "@/gen/paprika/v1/api_pb"
import { Blueprint, BoardHeader } from "@/components/ui/blueprint"
import { Button } from "@/components/ui/button"
import { StatusPill } from "@/components/ui/status-chip"
import type { StatusTone } from "@/lib/status-tone"
import { cn } from "@/lib/utils"

import { ActionStatus, SETTLED_PHASES, useRolloutAction } from "./rollout-actions"
import { formatDurationMs, type AnalysisRow } from "./rollout-model"
import type { RolloutConsoleClient } from "./rollout-queries"

export type BlueGreenStage = "healthy" | "preview" | "draining" | "aborted"

export interface BlueGreenAnalysisGate {
  readonly state: "not_configured" | "pending" | "passed" | "failed"
  readonly label: string
  readonly tone: StatusTone
  readonly detail?: string
}

export interface BlueGreenOverview {
  readonly stage: BlueGreenStage
  readonly activeService: string
  readonly previewService: string
  readonly activeRs: string
  readonly previewRs: string
  readonly previousActiveRs: string
  readonly desiredReplicas: number
  readonly activeReady: number
  readonly previewReady: number
  readonly analysisGate: BlueGreenAnalysisGate
  readonly autoPromoteRemainingMs: number | null
  readonly drainRemainingMs: number | null
  readonly canPromotePreview: boolean
  readonly canFastSwitchback: boolean
}

function secondsToMs(unixSec: bigint | undefined): number | null {
  if (!unixSec || unixSec <= BigInt(0)) return null
  const ms = Number(unixSec) * 1000
  return Number.isFinite(ms) && ms > 0 ? ms : null
}

function deriveAnalysisGate(
  rollout: Rollout,
  analysisRows: readonly AnalysisRow[],
): BlueGreenAnalysisGate {
  if (rollout.analysisChecks.length === 0) {
    return {
      state: "not_configured",
      label: "No pre-promotion checks",
      tone: "unknown",
    }
  }
  const failedRow = analysisRows.find((r) => r.tone === "failed")
  const failedCond = rollout.conditions.find(
    (c) => c.reason === "AnalysisFailed" && c.status === "False",
  )
  if (failedRow || failedCond) {
    return {
      state: "failed",
      label: "Pre-promotion analysis failed",
      tone: "failed",
      detail: failedRow?.message || failedCond?.message || rollout.message || undefined,
    }
  }
  if (analysisRows.length > 0 && analysisRows.every((r) => r.tone === "healthy")) {
    return {
      state: "passed",
      label: "Pre-promotion analysis passed",
      tone: "healthy",
    }
  }
  return {
    state: "pending",
    label: "Awaiting pre-promotion analysis",
    tone: "progressing",
  }
}

export function deriveBlueGreenOverview(
  rollout: Rollout,
  analysisRows: readonly AnalysisRow[],
  nowMs: number,
): BlueGreenOverview {
  const stage: BlueGreenStage = rollout.previousActiveRs
    ? "draining"
    : rollout.canaryRs
      ? "preview"
      : rollout.phase === "Aborted" || rollout.abort
        ? "aborted"
        : "healthy"

  const previewHealthyMs = secondsToMs(rollout.previewHealthyAt)
  const promotedAtMs = secondsToMs(rollout.promotedAt)

  const autoPromoteRemainingMs =
    stage === "preview" && rollout.autoPromotionSeconds > 0 && previewHealthyMs !== null
      ? Math.max(0, previewHealthyMs + rollout.autoPromotionSeconds * 1000 - nowMs)
      : null

  const scaleDownSec = rollout.scaleDownDelaySeconds > 0 ? rollout.scaleDownDelaySeconds : 30
  const drainRemainingMs =
    stage === "draining" && promotedAtMs !== null
      ? Math.max(0, promotedAtMs + scaleDownSec * 1000 - nowMs)
      : null

  const settled = SETTLED_PHASES.has(rollout.phase)
  return {
    stage,
    activeService: rollout.activeService || `${rollout.name}-active`,
    previewService: rollout.previewService || `${rollout.name}-preview`,
    activeRs: rollout.stableRs,
    previewRs: rollout.canaryRs,
    previousActiveRs: rollout.previousActiveRs,
    desiredReplicas: rollout.replicas || 1,
    activeReady: rollout.stableReadyReplicas,
    previewReady: rollout.canaryReadyReplicas,
    analysisGate: deriveAnalysisGate(rollout, analysisRows),
    autoPromoteRemainingMs,
    drainRemainingMs,
    canPromotePreview: stage === "preview" && !settled,
    canFastSwitchback: stage === "draining" && Boolean(rollout.previousActiveRs),
  }
}

function stageLabel(stage: BlueGreenStage): string {
  switch (stage) {
    case "preview":
      return "Preview staged"
    case "draining":
      return "Post-cutover drain (switchback warm)"
    case "aborted":
      return "Switched back / aborted"
    default:
      return "Steady active"
  }
}

export function BlueGreenPreviewBoard({
  rollout,
  analysisRows,
  nowMs,
  client,
  onCompleted,
}: {
  rollout: Rollout
  analysisRows: readonly AnalysisRow[]
  nowMs: number
  client: RolloutConsoleClient
  onCompleted?: () => void | Promise<unknown>
}) {
  const statusId = useId()
  const { pending, report, run } = useRolloutAction(onCompleted)
  const view = deriveBlueGreenOverview(rollout, analysisRows, nowMs)
  const target = { namespace: rollout.namespace, name: rollout.name }

  return (
    <Blueprint>
      <BoardHeader
        title="Blue-Green preview & cutover"
        meta={stageLabel(view.stage)}
        actions={
          <StatusPill tone={view.analysisGate.tone} label={view.analysisGate.label} />
        }
      />

      <div className="flex flex-col gap-3.5 px-4 py-3.5">
        <div className="grid gap-3 md:grid-cols-2">
          {/* Active (Blue) slot */}
          <div
            data-testid="bluegreen-active-card"
            className="flex min-w-0 flex-col gap-2 border border-status-healthy-line bg-status-healthy-fill/35 px-3.5 py-3"
          >
            <div className="flex flex-wrap items-center justify-between gap-2">
              <span className="font-mono text-kicker font-semibold tracking-[0.1em] text-status-healthy-text uppercase">
                Active service · 100% live traffic
              </span>
              <span className="font-mono text-meta tabular-nums text-foreground">
                {view.activeReady}/{view.desiredReplicas} ready
              </span>
            </div>
            <div className="font-mono text-console font-semibold text-foreground break-all">
              svc/{view.activeService}
            </div>
            <div className="font-mono text-meta text-muted-foreground break-all">
              ReplicaSet: <span className="text-foreground">{view.activeRs || "Pending"}</span>
            </div>
          </div>

          {/* Preview (Green) or Warm Previous Active slot */}
          <div
            data-testid="bluegreen-preview-card"
            className={cn(
              "flex min-w-0 flex-col gap-2 border px-3.5 py-3",
              view.stage === "preview"
                ? "border-status-progressing-line bg-status-progressing-fill/45"
                : view.stage === "draining"
                  ? "border-status-degraded-line bg-status-degraded-fill/45"
                  : "border-rule bg-inset/35",
            )}
          >
            <div className="flex flex-wrap items-center justify-between gap-2">
              <span
                className={
                  "font-mono text-kicker font-semibold tracking-[0.1em] uppercase " +
                  (view.stage === "preview"
                    ? "text-status-progressing-text"
                    : view.stage === "draining"
                      ? "text-status-degraded-text"
                      : "text-steel-600")
                }
              >
                {view.stage === "draining"
                  ? "Previous active · warm rollback pool"
                  : "Preview service · isolated verification"}
              </span>
              <span className="font-mono text-meta tabular-nums text-foreground">
                {view.stage === "draining"
                  ? `${view.previewReady} warm ${view.previewReady === 1 ? "pod" : "pods"}`
                  : view.previewRs
                    ? `${view.previewReady}/${view.desiredReplicas} ready`
                    : "Idle"}
              </span>
            </div>
            <div className="font-mono text-console font-semibold text-foreground break-all">
              {view.stage === "draining"
                ? `Standby for svc/${view.activeService}`
                : `svc/${view.previewService}`}
            </div>
            <div className="font-mono text-meta text-muted-foreground break-all">
              {view.stage === "draining" ? (
                <>
                  Previous active RS:{" "}
                  <span className="text-foreground">{view.previousActiveRs}</span>
                </>
              ) : (
                <>
                  Preview RS:{" "}
                  <span className="text-foreground">{view.previewRs || "No pending preview"}</span>
                </>
              )}
            </div>
          </div>
        </div>

        {view.analysisGate.state === "failed" ? (
          <div
            role="alert"
            className="flex items-start gap-2 border border-status-failed-line bg-status-failed-fill px-3 py-2 text-note text-status-failed-text"
          >
            <ShieldAlert aria-hidden className="mt-0.5 size-4 flex-none" />
            <div className="min-w-0">
              <strong>Auto-promotion blocked:</strong>{" "}
              {view.analysisGate.detail || "Pre-promotion analysis checks failed; active service remains untouched."}
            </div>
          </div>
        ) : null}

        <div className="flex flex-wrap items-center justify-between gap-3 border-t border-rule pt-3">
          <div className="flex flex-wrap items-center gap-3 font-mono text-meta text-muted-foreground">
            {view.autoPromoteRemainingMs !== null ? (
              <span className="inline-flex items-center gap-1.5 text-foreground">
                <Clock aria-hidden className="size-3.5 text-steel-600" />
                {view.analysisGate.state === "failed"
                  ? "Auto-promotion paused (analysis failed)"
                  : view.autoPromoteRemainingMs === 0
                    ? "Auto-promotion window elapsed"
                    : `Auto-promote in ${formatDurationMs(BigInt(view.autoPromoteRemainingMs))}`}
              </span>
            ) : null}
            {view.drainRemainingMs !== null ? (
              <span className="inline-flex items-center gap-1.5 text-foreground">
                <Clock aria-hidden className="size-3.5 text-status-degraded-text" />
                {view.drainRemainingMs === 0
                  ? "Scaling down previous active RS"
                  : `Switchback window: ${formatDurationMs(BigInt(view.drainRemainingMs))} left`}
              </span>
            ) : null}
            {view.stage === "healthy" ? (
              <span className="inline-flex items-center gap-1.5 text-status-healthy-text">
                <CheckCircle2 aria-hidden className="size-3.5" />
                Active revision serving 100% of traffic
              </span>
            ) : null}
          </div>

          <div className="flex flex-wrap items-center gap-2">
            {view.canPromotePreview ? (
              <Button
                size="sm"
                type="button"
                disabled={pending !== null}
                onClick={() =>
                  void run("promote-preview", "Promote preview to active", () =>
                    client.promoteRollout(target),
                  )
                }
              >
                <ArrowRightLeft aria-hidden className="size-3.5" />
                Promote preview to active
              </Button>
            ) : null}
            {view.canFastSwitchback ? (
              <Button
                variant="outline"
                size="sm"
                type="button"
                className="text-destructive"
                disabled={pending !== null}
                onClick={() =>
                  void run("fast-switchback", "Fast switchback to previous active", () =>
                    client.abortRollout(target),
                  )
                }
              >
                <RotateCcw aria-hidden className="size-3.5" />
                Fast switchback
              </Button>
            ) : null}
          </div>
        </div>

        <ActionStatus id={statusId} report={report} />
      </div>
    </Blueprint>
  )
}

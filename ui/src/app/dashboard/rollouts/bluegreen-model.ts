import type { Rollout } from "@/gen/paprika/v1/api_pb"
import type { StatusTone } from "@/lib/status-tone"

import type { AnalysisRow } from "./rollout-model"

/** Phases in which nothing is left to promote or abort. */
export const SETTLED_PHASES = new Set(["Healthy", "RolledBack", "Aborted"])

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
      label: "No checks before it goes live",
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
      label: "Checks failed",
      tone: "failed",
      detail: failedRow?.message || failedCond?.message || rollout.message || undefined,
    }
  }
  if (analysisRows.length > 0 && analysisRows.every((r) => r.tone === "healthy")) {
    return {
      state: "passed",
      label: "Checks passed",
      tone: "healthy",
    }
  }
  return {
    state: "pending",
    label: "Checks are running",
    tone: "progressing",
  }
}

export function deriveBlueGreenOverview(
  rollout: Rollout,
  analysisRows: readonly AnalysisRow[],
  nowMs: number,
): BlueGreenOverview {
  // An abort keeps the preview's name on the object, scaled to nothing.
  const stage: BlueGreenStage = rollout.previousActiveRs
    ? "draining"
    : rollout.phase === "Aborted" || rollout.abort
      ? "aborted"
      : rollout.canaryRs
        ? "preview"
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

import { DataClass, DataState, type CommitInfo, type DataSourceStatus } from "@/gen/paprika/v1/api_pb"

/* ── DataState gating ──────────────────────────────────────────────────
   §4 of the backend design is normative: a data class that is not
   configured has no surface at all, and only STALE carries numbers among
   the non-OK states. `gateFor` is the single place that decision is made.
   ──────────────────────────────────────────────────────────────────── */

export interface SurfaceGate {
  /** False means the surface must not be drawn at all. */
  visible: boolean
  /** True means draw the frame and the reason, and no figures. */
  degraded: boolean
  stale: boolean
  reason: string
  observedAtMs: number
}

export const HIDDEN_GATE: SurfaceGate = {
  visible: false,
  degraded: false,
  stale: false,
  reason: "",
  observedAtMs: 0,
}

export function gateFor(
  sources: readonly DataSourceStatus[] | undefined,
  dataClass: DataClass
): SurfaceGate {
  // No capability probe means no licence to draw anything that depends on
  // one. Silence beats a plausible fabrication.
  if (!sources) return HIDDEN_GATE
  const status = sources.find((s) => s.dataClass === dataClass)
  if (!status) return HIDDEN_GATE
  switch (status.state) {
    case DataState.OK:
      return {
        visible: true,
        degraded: false,
        stale: false,
        reason: "",
        observedAtMs: Number(status.observedAtUnixMs),
      }
    case DataState.STALE:
      return {
        visible: true,
        degraded: false,
        stale: true,
        reason: status.unavailableReason,
        observedAtMs: Number(status.observedAtUnixMs),
      }
    case DataState.NOT_AVAILABLE:
    case DataState.ERROR:
      return {
        visible: true,
        degraded: true,
        stale: false,
        reason: status.unavailableReason || "This source is not answering.",
        observedAtMs: Number(status.observedAtUnixMs),
      }
    // NOT_CONFIGURED, FORBIDDEN and UNSPECIFIED all mean "do not draw".
    default:
      return HIDDEN_GATE
  }
}

/** A `CommitInfo` carries its own state; the same rules apply to it. */
export function commitIsUsable(commit: CommitInfo | undefined): commit is CommitInfo {
  if (!commit) return false
  return commit.state === DataState.OK || commit.state === DataState.STALE
}

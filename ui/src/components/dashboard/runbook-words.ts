import { counted } from "@/components/dashboard/application-parts"
import type { StationState } from "@/components/line/station"
import type { MarkTone } from "@/components/ui/status-chip"
import {
  RunbookStepActionState,
  RunbookStepAttestationState,
  RunbookStepVerificationState as State,
  type RunbookChecklistDetail,
  type RunbookChecklistStep,
} from "@/gen/paprika/v1/api_pb"

export function clock(unixMs: bigint | number | undefined): string {
  const ms = Number(unixMs ?? 0)
  if (!Number.isFinite(ms) || ms <= 0) return ""
  return new Date(ms).toLocaleTimeString([], { hour: "2-digit", minute: "2-digit", hour12: false })
}

export function moment(unixMs: bigint | number | undefined): string {
  const ms = Number(unixMs ?? 0)
  if (!Number.isFinite(ms) || ms <= 0) return "not reported"
  return new Date(ms).toLocaleString([], { day: "numeric", month: "short", hour: "2-digit", minute: "2-digit", hour12: false })
}

/** What Paprika found when it looked. */
export function stepWords(step: RunbookChecklistStep): { tone: MarkTone; label: string; station: StationState } {
  switch (step.verificationState) {
    case State.VERIFIED: {
      const at = clock(step.verificationTimeUnixMs)
      return { tone: "healthy", label: at ? `Checked, ${at}` : "Checked", station: "done" }
    }
    case State.IN_PROGRESS:
      return { tone: "live", label: "Being checked", station: "live" }
    case State.BLOCKED:
      return { tone: "failed", label: "Blocked", station: "fail" }
    case State.FAILED:
      return { tone: "failed", label: "Failed", station: "fail" }
    default:
      return { tone: "pending", label: "Not started", station: "next" }
  }
}

/** What a person put their name to. It never stands in for the check. */
export function signedWords(step: RunbookChecklistStep): string {
  switch (step.attestationState) {
    case RunbookStepAttestationState.ATTESTED: {
      const at = clock(step.attestedAtUnixMs)
      return at ? `Signed ${at}` : "Signed"
    }
    case RunbookStepAttestationState.REJECTED:
      return "Turned down"
    default:
      return "Not signed"
  }
}

export function actionWords(state: RunbookStepActionState): string {
  switch (state) {
    case RunbookStepActionState.LINKED_WORKFLOW:
      return "Done elsewhere, by the link"
    case RunbookStepActionState.EXTERNAL_COMPLETED:
      return "Done, outside this checklist"
    default:
      return "Nothing was run"
  }
}

const listed = (steps: readonly RunbookChecklistStep[]) => {
  const orders = steps.map((step) => String(step.order))
  return orders.length === 1
    ? `Step ${orders[0]}`
    : `Steps ${orders.slice(0, -1).join(", ")} and ${orders[orders.length - 1]}`
}

/** How far the checklist is and which step holds it up. */
export function runbookSay(checklist: RunbookChecklistDetail): string {
  const { steps } = checklist
  if (steps.length === 0) return "This checklist has no steps."
  const checked = steps.filter((step) => step.verificationState === State.VERIFIED).length
  const signed = steps.filter((step) => step.attestationState === RunbookStepAttestationState.ATTESTED).length
  const stale = steps.filter((step) => step.hasStaleEvidence)
  const failed = steps.filter((step) => step.verificationState === State.FAILED)
  const blocked = steps.filter((step) => step.verificationState === State.BLOCKED)
  const notes = [
    failed.length ? `${listed(failed)} failed` : "",
    stale.length ? `${listed(stale)} ${stale.length === 1 ? "needs" : "need"} fresh evidence` : "",
    blocked.length ? `${listed(blocked)} ${blocked.length === 1 ? "is" : "are"} blocked` : "",
  ].filter(Boolean)
  return [`${checked} of ${counted(steps.length, "step")} checked, ${signed} signed.`, ...notes.map((note) => `${note}.`)].join(" ")
}

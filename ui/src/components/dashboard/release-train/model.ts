import type { StationState } from "@/components/line/station"
import type { MarkTone } from "@/components/ui/status-chip"
import {
  ReleaseTrainCompatibilityStatus,
  ReleaseTrainDependencySource,
  ReleaseTrainMemberReadiness,
  type ReleaseTrainDependencyEdge,
  type ReleaseTrainEvaluatedMember,
  type ReleaseTrainPlanDetail,
} from "@/gen/paprika/v1/api_pb"

export function formatRevision(rev: number): string {
  return rev > 0 ? String(rev).padStart(2, "0") : "draft"
}

export function formatUtcTimestamp(unixMs: bigint | number | undefined): string {
  const num = Number(unixMs ?? 0)
  if (!Number.isFinite(num) || num <= 0) return ""
  const d = new Date(num)
  return d.toISOString().replace("T", " ").slice(0, 16) + " UTC"
}

export function parseMemberKey(raw: string, fallbackNs: string): { namespace: string; name: string } {
  const trimmed = raw.trim()
  const idx = trimmed.indexOf("/")
  if (idx > 0) {
    return { namespace: trimmed.slice(0, idx).trim(), name: trimmed.slice(idx + 1).trim() }
  }
  return { namespace: fallbackNs.trim(), name: trimmed }
}

export interface DraftCompatibilityRow {
  from: string
  to: string
  status: ReleaseTrainCompatibilityStatus
  note: string
}

/** `namespace/name`, the key a plan and its links use for a member. */
export function memberKey(member: ReleaseTrainEvaluatedMember): string {
  return member.pinned ? `${member.pinned.namespace}/${member.pinned.name}` : ""
}

export function isReady(member: ReleaseTrainEvaluatedMember): boolean {
  return member.readiness === ReleaseTrainMemberReadiness.READY
}

/** How a member stands, as a stop on the line and as a mark beside words. */
export function readinessLook(readiness: ReleaseTrainMemberReadiness): {
  station: StationState
  tone: MarkTone
} {
  switch (readiness) {
    case ReleaseTrainMemberReadiness.READY:
      return { station: "done", tone: "healthy" }
    case ReleaseTrainMemberReadiness.VERIFYING:
      return { station: "live", tone: "live" }
    case ReleaseTrainMemberReadiness.FAILED:
    case ReleaseTrainMemberReadiness.BLOCKED_BY_WINDOW:
    case ReleaseTrainMemberReadiness.BLOCKED_BY_DEPENDENCY:
      return { station: "fail", tone: "failed" }
    case ReleaseTrainMemberReadiness.AWAITING_APPROVAL:
    case ReleaseTrainMemberReadiness.DRIFTED:
    case ReleaseTrainMemberReadiness.DEGRADED:
      return { station: "warn", tone: "degraded" }
    default:
      return { station: "next", tone: "unknown" }
  }
}

/** The sentence under the train's name. */
export function trainSay(plan: ReleaseTrainPlanDetail): string {
  const total = plan.members.length
  const ready = plan.members.filter(isReady).length
  const target = plan.targetLabel ? ` to ${plan.targetLabel}` : ""
  const draft = plan.revision > 0 ? "" : "A draft, not saved yet. "
  if (total === 0) return `${draft}Nothing is on it yet.`
  const releases =
    total === 1
      ? `One release that goes${target}.`
      : `${total} releases that go${target} together.`
  return `${draft}${releases} ${readySay(ready, total)}${
    plan.planStale ? " Its pins are out of date." : ""
  }`
}

function readySay(ready: number, total: number): string {
  if (ready === total) return total === 1 ? "It is ready." : `All ${total} are ready.`
  if (ready === 0) return total === 1 ? "It is not ready." : "None is ready yet."
  const rest = total - ready
  return `${ready} ${ready === 1 ? "is" : "are"} ready, and ${rest} ${
    rest === 1 ? "holds" : "hold"
  } it.`
}

export interface Hold {
  key: string
  tone: MarkTone
  title: string
  /** What the server said, line by line. */
  details: readonly string[]
  /** The server's own code for a plan blocker. */
  code?: string
  /** The member it is about, if it is about one. */
  member?: ReleaseTrainEvaluatedMember
  workflowUrl?: string
}

/**
 * Everything that keeps the train from being ready: what is wrong with the plan
 * itself, then each member that is not ready or no longer matches its pin.
 */
export function trainHolds(plan: ReleaseTrainPlanDetail): Hold[] {
  return [
    ...plan.planBlockers.map((blocker, index) => ({
      key: `plan-${index}`,
      tone: "failed" as const,
      title: blocker.summary || blocker.code,
      details: [blocker.detail].filter(Boolean),
      code: blocker.code,
      workflowUrl: blocker.workflowUrl,
    })),
    ...plan.membershipDrift.map((drift, index) => ({
      key: `membership-${index}`,
      tone: "degraded" as const,
      title: "Who is on it has changed",
      details: [drift.detail].filter(Boolean),
    })),
    ...plan.members.flatMap((member) => memberHold(member)),
  ]
}

function memberHold(member: ReleaseTrainEvaluatedMember): Hold[] {
  const name = member.pinned?.name
  const moved = member.stale || member.drift.length > 0
  if (!name || (isReady(member) && !moved && member.blockers.length === 0)) return []
  return [
    {
      key: memberKey(member),
      tone: isReady(member) ? "degraded" : readinessLook(member.readiness).tone,
      title: `${name}: ${
        isReady(member) && moved
          ? "not what was pinned"
          : (member.readinessLabel || "state not reported").toLowerCase()
      }`,
      details: [
        ...member.blockers.map((blocker) => blocker.detail || blocker.summary),
        ...member.drift.map(
          (drift) =>
            drift.detail ||
            `${drift.field} was ${drift.pinnedValue}, and is ${drift.liveValue} now.`,
        ),
      ].filter(Boolean),
      member,
      workflowUrl: member.blockers.find((blocker) => blocker.workflowUrl)?.workflowUrl,
    },
  ]
}

/** Where a link between two members comes from: seen, or said by a person. */
export function edgeSource(source: ReleaseTrainDependencySource): string {
  switch (source) {
    case ReleaseTrainDependencySource.OBSERVED_PROMOTION:
      return "Seen in promotions"
    case ReleaseTrainDependencySource.OBSERVED_OWNER:
      return "Seen in the owner's order"
    case ReleaseTrainDependencySource.DECLARED_COMPATIBILITY:
      return "Said by a person"
    default:
      return "Source not reported"
  }
}

/**
 * What is known about a link. A link that was only seen says nothing about
 * whether the two fit, so it gets no mark.
 */
export function edgeMark(
  edge: ReleaseTrainDependencyEdge,
): { tone: MarkTone; label: string } | undefined {
  if (edge.inCycle) return { tone: "failed", label: "Goes in a circle" }
  if (!edge.resolved) return { tone: "degraded", label: "Not on this train" }
  if (edge.source !== ReleaseTrainDependencySource.DECLARED_COMPATIBILITY) {
    return undefined
  }
  switch (edge.compatibilityStatus) {
    case ReleaseTrainCompatibilityStatus.COMPATIBLE:
      return { tone: "healthy", label: "Fits" }
    case ReleaseTrainCompatibilityStatus.INCOMPATIBLE:
      return { tone: "failed", label: "Clashes" }
    default:
      return { tone: "unknown", label: "Nobody knows" }
  }
}

/** How much of a wave moves at once, from the owner's `maxUpdate`. */
export function waveSize(maxUpdate: string): string {
  if (!maxUpdate || maxUpdate === "100%") return "All of it at once"
  return `${maxUpdate} at a time`
}

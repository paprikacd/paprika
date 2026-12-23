import type {
  FleetApplicationSummary,
  FleetHealthStatus,
  FleetSyncStatus,
} from "@/lib/fleet-client"
import type { FleetGroup, NamespacedKey } from "@/lib/fleet-query"
import { STATUS_TONES, toneRank, type StatusTone } from "@/lib/status-tone"

/**
 * The fleet layer speaks lowercase string unions; `status-tone.ts` resolves
 * the protobuf enums. These two bridge the gap without either side learning
 * about the other.
 */
export function healthToneOf(health: FleetHealthStatus): StatusTone {
  switch (health) {
    case "healthy":
      return "healthy"
    case "progressing":
      return "progressing"
    case "degraded":
      return "degraded"
    case "failed":
      return "failed"
    case "missing":
      return "missing"
    default:
      return "unknown"
  }
}

export function healthLabelOf(health: FleetHealthStatus): string {
  return STATUS_TONES[healthToneOf(health)].label
}

export function syncToneOf(sync: FleetSyncStatus): StatusTone {
  switch (sync) {
    case "synced":
      return "healthy"
    case "out_of_sync":
      return "degraded"
    default:
      return "unknown"
  }
}

/** Sync has its own word for a drifted target. */
export function syncLabelOf(sync: FleetSyncStatus): string {
  switch (sync) {
    case "synced":
      return "Synced"
    case "out_of_sync":
      return "Drifted"
    default:
      return "Unknown"
  }
}

export function identityOf(identity: NamespacedKey | undefined): string {
  return identity ? `${identity.namespace}/${identity.name}` : ""
}

export function projectLabelOf(application: FleetApplicationSummary): string {
  return application.project ? identityOf(application.project) : ""
}

export function targetLabelOf(application: FleetApplicationSummary): string {
  const cluster = application.currentClusterLabel
  const stage = application.currentStage
  if (cluster && stage) return `${stage} on ${cluster}`
  return cluster || stage
}

/**
 * Why this application needs attention. The fleet index derives a specific
 * label from the application's conditions and resource health; the generic
 * branches below only run when the index has nothing to say (e.g. a healthy
 * application an operator paged to anyway).
 */
export function attentionReasonOf(application: FleetApplicationSummary): string {
  if (application.attentionLabel) return application.attentionLabel
  const drifted = application.sync === "out_of_sync"
  switch (application.health) {
    case "failed":
      return drifted ? "Its workload is failing, and it differs from Git" : "Its workload is failing"
    case "missing":
      return "Something it needs is missing from the cluster"
    case "degraded":
      return drifted ? "Degraded, and it differs from Git" : "Degraded"
    case "progressing":
      return drifted ? "Moving, and it differs from Git" : "Moving"
    default:
      if (drifted) return "It differs from Git"
      return application.blockedGateCount > 0 ? "Waits for an approval" : "Nothing is reported wrong"
  }
}

/**
 * The condition or resource message behind `attentionReasonOf`, when the
 * fleet index captured one — the text that answers "which thing, and what did
 * it say".
 */
export function attentionDetailOf(application: FleetApplicationSummary): string {
  return application.attentionDetail
}

export interface ApplicationGroup {
  key: string
  label: string
  applications: readonly FleetApplicationSummary[]
  targetCount: number
  unhealthyCount: number
  driftedCount: number
  worst: StatusTone
  mix: readonly { tone: StatusTone; count: number }[]
}

export type GroupDimension = FleetGroup | "none"

/** Fixed order, worst first, so a mix bar always reads the same way. */
const MIX_ORDER: readonly StatusTone[] = [
  "failed",
  "missing",
  "degraded",
  "progressing",
  "unknown",
  "pending",
  "healthy",
]

function groupKeyOf(
  application: FleetApplicationSummary,
  dimension: FleetGroup,
): string {
  switch (dimension) {
    case "project":
      return projectLabelOf(application) || "No project"
    case "cluster":
      return application.currentClusterLabel || "No target"
    case "stage":
      return application.currentStage || "No stage"
    case "health":
      return healthLabelOf(application.health)
  }
}

/**
 * Grouping is computed over the loaded window only — the applications index
 * groups the map and the matrix server-side, but not the list — so a group's
 * counts describe the rows on screen, never the whole fleet.
 */
export function groupApplications(
  applications: readonly FleetApplicationSummary[],
  dimension: GroupDimension,
): ApplicationGroup[] {
  if (dimension === "none") {
    return applications.length === 0
      ? []
      : [summarize("all", "All applications", applications)]
  }

  const buckets = new Map<string, FleetApplicationSummary[]>()
  for (const application of applications) {
    const key = groupKeyOf(application, dimension)
    const bucket = buckets.get(key)
    if (bucket) bucket.push(application)
    else buckets.set(key, [application])
  }

  return [...buckets.entries()]
    .sort(([left], [right]) => left.localeCompare(right))
    .map(([key, rows]) =>
      summarize(`${dimension}:${key}`, key, rows),
    )
}

function summarize(
  key: string,
  label: string,
  applications: readonly FleetApplicationSummary[],
): ApplicationGroup {
  const counts = new Map<StatusTone, number>()
  let targetCount = 0
  let unhealthyCount = 0
  let driftedCount = 0
  let worst: StatusTone = "healthy"

  for (const application of applications) {
    const tone = healthToneOf(application.health)
    counts.set(tone, (counts.get(tone) ?? 0) + 1)
    targetCount += application.targets.length
    if (tone !== "healthy") unhealthyCount += 1
    if (application.sync === "out_of_sync") driftedCount += 1
    if (toneRank(tone) < toneRank(worst)) worst = tone
  }

  return {
    key,
    label,
    applications,
    targetCount,
    unhealthyCount,
    driftedCount,
    worst,
    mix: MIX_ORDER.filter((tone) => (counts.get(tone) ?? 0) > 0).map((tone) => ({
      tone,
      count: counts.get(tone) ?? 0,
    })),
  }
}

/** `4 applications, 6 targets, 1 unhealthy, 1 differs from Git` */
export function groupMetaOf(group: ApplicationGroup): string {
  const parts = [plural(group.applications.length, "application")]
  if (group.targetCount > 0) parts.push(plural(group.targetCount, "target"))
  if (group.unhealthyCount > 0) parts.push(`${group.unhealthyCount} unhealthy`)
  if (group.driftedCount > 0) parts.push(`${group.driftedCount} ${group.driftedCount === 1 ? "differs" : "differ"} from Git`)
  return parts.join(", ")
}

function plural(count: number, noun: string): string {
  return `${count.toLocaleString()} ${noun}${count === 1 ? "" : "s"}`
}

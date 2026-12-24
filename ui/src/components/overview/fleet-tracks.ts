import {
  FleetFacetDimension,
  FleetHealth,
  FleetReleaseState,
  FleetRolloutState,
  type ApplicationSummary,
  type FleetFacetBucket,
  type Rollout,
  type StageTargetSummary,
} from "@/gen/paprika/v1/api_pb"
import type { FleetQueryPatch, NamespacedKey } from "@/lib/fleet-query"
import { STATUS_TONES, healthTone } from "@/lib/status-tone"

import { keyOf } from "./overview-links"

/**
 * The drawing is a fixed-size figure, not a rendering of the fleet: six rows
 * of five stops hold thirty applications whether the index has thirty or
 * thirty thousand. What does not fit is counted and linked to.
 */
export const STOPS_PER_ROW = 5
export const MAX_ROWS = 6

export type StopMark = "open" | "live" | "warn" | "fail" | "unknown"

export interface FleetStop {
  key: string
  name: string
  /** Whose stage this is, on the track that gathers stages with one application. */
  place?: string
  identity: NamespacedKey | undefined
  mark: StopMark
  /** What is not as it should be, in a few words. Empty when all is well. */
  note: string
}

export interface FleetTrack {
  key: string
  label: string
  /** Applications in this place, counted by the server when it counted. */
  count: number
  stops: FleetStop[]
  rows: number
  /** Applications that belong here and are not drawn. */
  more: number
  /** The filter that opens this track in the inventory. */
  filter: FleetQueryPatch | undefined
}

export interface FleetTracks {
  by: "stage" | "cluster"
  tracks: FleetTrack[]
  /** Stages with a single application share one track. */
  singles: FleetTrack | undefined
  /** Places left out altogether. */
  hiddenPlaces: number
}

interface Place {
  key: string
  label: string
  count: number
  ring: number
  stops: FleetStop[]
  filter: FleetQueryPatch | undefined
}

const MARK_ORDER: Record<StopMark, number> = {
  fail: 0,
  live: 1,
  warn: 2,
  unknown: 3,
  open: 4,
}

/**
 * Lays the applications out by the stage they run in. A fleet that has one
 * stage only is laid out by cluster instead, because a single track says
 * nothing about where things are.
 */
export function layoutTracks({
  applications,
  facets,
  rollouts,
  stages = [],
}: {
  /** The server's impact ranking, most pressing first. */
  applications: readonly ApplicationSummary[]
  facets: readonly FleetFacetBucket[]
  rollouts: readonly Rollout[]
  /** The stages the page is narrowed to; none means all of them. */
  stages?: readonly string[]
}): FleetTracks {
  const byStage = gather(applications, facets, rollouts, "stage").filter(
    (place) => stages.length === 0 || stages.includes(place.key)
  )
  const byCluster =
    byStage.length < 2 ? gather(applications, facets, rollouts, "cluster") : []
  const by = byCluster.length > 1 ? "cluster" : "stage"
  const places = by === "cluster" ? byCluster : byStage

  const alone = places.filter((place) => place.count === 1)
  const shared = alone.length > 1 ? alone : []
  const own = places.filter((place) => !shared.includes(place))

  const ownRows = MAX_ROWS - (shared.length > 0 ? 1 : 0)
  const kept = new Set(
    [...own].sort(byUrgency).slice(0, ownRows).map((place) => place.key)
  )
  const drawn = own
    .filter((place) => kept.has(place.key))
    .sort(
      (left, right) =>
        left.ring - right.ring ||
        right.count - left.count ||
        left.label.localeCompare(right.label)
    )

  const rows = shareRows(drawn, ownRows)
  return {
    by,
    tracks: drawn.map((place, index) => toTrack(place, rows[index])),
    singles:
      shared.length > 0
        ? toTrack(
            {
              key: "one-each",
              label: "one app each",
              count: shared.length,
              ring: 0,
              stops: [...shared]
                .sort(byUrgency)
                .flatMap((place) =>
                  place.stops
                    .slice(0, 1)
                    .map((stop) => ({ ...stop, place: place.label }))
                ),
              filter: undefined,
            },
            1
          )
        : undefined,
    hiddenPlaces: own.length - drawn.length,
  }
}

/** One row each, then the rows left over go to whoever has most waiting. */
function shareRows(places: readonly Place[], budget: number): number[] {
  const need = places.map((place) => Math.ceil(place.count / STOPS_PER_ROW))
  const rows = places.map(() => 1)
  for (let left = budget - places.length; left > 0; left -= 1) {
    let most = -1
    for (let index = 0; index < places.length; index += 1) {
      const waiting = need[index] - rows[index]
      if (waiting > 0 && (most < 0 || waiting > need[most] - rows[most])) {
        most = index
      }
    }
    if (most < 0) break
    rows[most] += 1
  }
  return rows
}

function toTrack(place: Place, rows: number): FleetTrack {
  const room = rows * STOPS_PER_ROW
  const all = place.count <= room && place.stops.length >= place.count
  // The last stop is the way to the rest when something is left out.
  const stops = all ? place.stops : place.stops.slice(0, room - 1)
  const more = Math.max(0, place.count - stops.length)
  return {
    key: place.key,
    label: place.label,
    count: place.count,
    stops,
    rows: Math.max(1, Math.ceil((stops.length + (more > 0 ? 1 : 0)) / STOPS_PER_ROW)),
    more,
    filter: place.filter,
  }
}

function byUrgency(left: Place, right: Place): number {
  return urgency(left) - urgency(right) || right.count - left.count
}

function urgency(place: Place): number {
  return Math.min(...place.stops.map((stop) => MARK_ORDER[stop.mark]), 5)
}

function gather(
  applications: readonly ApplicationSummary[],
  facets: readonly FleetFacetBucket[],
  rollouts: readonly Rollout[],
  by: "stage" | "cluster"
): Place[] {
  const places = new Map<string, Place>()
  const placeFor = (key: string, make: () => Omit<Place, "key" | "count" | "stops">) => {
    const known = places.get(key)
    if (known) return known
    const place = { key, count: 0, stops: [], ...make() }
    places.set(key, place)
    return place
  }

  for (const application of applications) {
    const seen = new Set<string>()
    const targets: (StageTargetSummary | undefined)[] =
      application.targets.length > 0 ? application.targets : [undefined]
    for (const target of targets) {
      const spot = spotOf(application, target, by)
      if (seen.has(spot.key)) continue
      seen.add(spot.key)
      placeFor(spot.key, () => ({
        label: spot.label,
        ring: target?.ring ?? Number.MAX_SAFE_INTEGER,
        filter: spot.filter,
      })).stops.push(stopFor(application, target, rollouts, spot.key))
    }
  }

  const dimension =
    by === "stage" ? FleetFacetDimension.STAGE : FleetFacetDimension.CLUSTER
  for (const facet of facets) {
    if (facet.dimension !== dimension) continue
    const key =
      facet.key.case === "object" ? keyOf(facet.key.value) : (facet.key.value ?? "")
    const place = places.get(key)
    if (place) place.count = Number(facet.count)
  }

  const found = [...places.values()].map((place) => ({
    ...place,
    count: Math.max(place.count, place.stops.length),
  }))
  return nameApart(found)
}

/** Two clusters may carry the same display name; their namespace tells them apart. */
function nameApart(places: Place[]): Place[] {
  const uses = new Map<string, number>()
  for (const place of places) uses.set(place.label, (uses.get(place.label) ?? 0) + 1)
  return places.map((place) =>
    (uses.get(place.label) ?? 0) > 1 && place.key.includes("/")
      ? { ...place, label: `${place.key.split("/")[0]}: ${place.label}` }
      : place
  )
}

function spotOf(
  application: ApplicationSummary,
  target: StageTargetSummary | undefined,
  by: "stage" | "cluster"
): { key: string; label: string; filter: FleetQueryPatch | undefined } {
  if (by === "stage") {
    const stage = target?.stage || application.currentStage
    return stage
      ? { key: stage, label: stage, filter: { stages: [stage] } }
      : { key: "", label: "stage not reported", filter: undefined }
  }
  const cluster = target?.cluster ?? application.currentCluster
  const label = target?.clusterLabel || application.currentClusterLabel
  if (!cluster && !label) {
    return { key: "", label: "cluster not reported", filter: undefined }
  }
  return {
    key: cluster ? keyOf(cluster) : label,
    label: label || cluster?.name || "",
    filter: cluster
      ? { clusters: [{ namespace: cluster.namespace, name: cluster.name }] }
      : undefined,
  }
}

function stopFor(
  application: ApplicationSummary,
  target: StageTargetSummary | undefined,
  rollouts: readonly Rollout[],
  spot: string
): FleetStop {
  const identity = application.identity
  const current =
    !target || !application.currentStage || target.stage === application.currentStage
  const health =
    target && target.health !== FleetHealth.UNSPECIFIED
      ? target.health
      : application.health
  return {
    key: `${keyOf(identity)}@${spot}`,
    name: identity?.name ?? "name not reported",
    identity: identity
      ? { namespace: identity.namespace, name: identity.name }
      : undefined,
    ...(current
      ? standingOf(application, health, rolloutOf(application, rollouts))
      : healthOf(health)),
  }
}

function rolloutOf(
  application: ApplicationSummary,
  rollouts: readonly Rollout[]
): Rollout | undefined {
  const identity = application.identity
  if (!identity) return undefined
  return rollouts.find(
    (rollout) =>
      rollout.namespace === identity.namespace &&
      (rollout.name === identity.name || rollout.targetName === identity.name)
  )
}

function standingOf(
  application: ApplicationSummary,
  health: FleetHealth,
  rollout: Rollout | undefined
): { mark: StopMark; note: string } {
  if (application.rolloutState === FleetRolloutState.ABORTED) {
    return { mark: "fail", note: "rollout stopped" }
  }
  const bad = healthOf(health, application.attentionLabel)
  if (bad.mark === "fail" || bad.mark === "warn") return bad

  if (application.rolloutState === FleetRolloutState.PAUSED) {
    return { mark: "live", note: atWeight("paused", "paused", rollout) }
  }
  if (application.rolloutState === FleetRolloutState.PROGRESSING) {
    return { mark: "live", note: atWeight("canary", "rolling out", rollout) }
  }
  switch (application.releaseState) {
    case FleetReleaseState.CANARYING:
      return { mark: "live", note: atWeight("canary", "canary", rollout) }
    case FleetReleaseState.PROMOTING:
      return { mark: "live", note: "moving on" }
    case FleetReleaseState.VERIFYING:
      return { mark: "live", note: "being checked" }
    case FleetReleaseState.AWAITING_APPROVAL:
      return { mark: "live", note: "waits for approval" }
    default:
      return bad
  }
}

/** A rollout without canary steps has no weight, so none is given for it. */
function atWeight(
  withWeight: string,
  without: string,
  rollout: Rollout | undefined
): string {
  return rollout && rollout.canarySteps.length > 0
    ? `${withWeight} at ${rollout.currentWeight}%`
    : without
}

function healthOf(
  health: FleetHealth,
  reason = ""
): { mark: StopMark; note: string } {
  switch (health) {
    case FleetHealth.HEALTHY:
      return { mark: "open", note: "" }
    case FleetHealth.PROGRESSING:
      return { mark: "live", note: "settling" }
    case FleetHealth.FAILED:
      return { mark: "fail", note: reason || "failed" }
    case FleetHealth.DEGRADED:
    case FleetHealth.MISSING:
      return {
        mark: "warn",
        note: reason || STATUS_TONES[healthTone(health)].label.toLowerCase(),
      }
    default:
      return { mark: "unknown", note: "health not reported" }
  }
}

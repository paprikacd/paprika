"use client"

import { StationLine, type LineStop } from "@/components/dashboard/station-line"
import type { Rollout } from "@/gen/paprika/v1/api_pb"

import { isFinished, isHeld, isSentBack, podsKnown } from "./rollout-story"

/**
 * A release that declares no steps. There is no share of traffic to draw, so
 * the line only says what the API does: where it began, whether pods are still
 * changing over, and whether everyone is on it.
 */
export function RollingLine({ rollout }: { rollout: Rollout }) {
  return (
    <section aria-label="Progress" className="mt-7">
      <StationLine label="Progress" stops={rollingStops(rollout)} />
      <p className="mt-3 text-note text-muted-foreground">
        It declares no steps, so there is no traffic split to show.
        {rollout.strategyType === "Rolling"
          ? " Old pods go as new ones become ready."
          : ""}
      </p>
    </section>
  )
}

function rollingStops(rollout: Rollout): LineStop[] {
  const finished = isFinished(rollout)
  const stopped = isSentBack(rollout)
  const failed = stopped || rollout.phase === "Failed"
  const waiting = rollout.phase === "Pending"
  const middle = rollingMiddle(rollout)
  const known = podsKnown(rollout)
  return [
    {
      key: "start",
      name: "Version from before",
      state: waiting ? "live" : "done",
      track: waiting ? "ahead" : "done",
      // When it is over, the stable set is the new version.
      lines:
        finished || !rollout.stableRs ? (
          <span className="text-muted-foreground">
            {finished ? "Replaced" : "Name not reported"}
          </span>
        ) : (
          <PodSet name={rollout.stableRs} ready={known ? rollout.stableReadyReplicas : undefined} />
        ),
    },
    {
      key: "change",
      name: "Pods change over",
      state: middle.state,
      track: finished ? "done" : failed ? "cut" : "ahead",
      lines: middle.lines,
    },
    {
      key: "end",
      name: "Everyone is on it",
      end: true,
      state: finished ? "done" : "next",
      lines: finished ? (
        rollout.stableRs ? (
          <PodSet name={rollout.stableRs} ready={known ? rollout.stableReadyReplicas : undefined} />
        ) : (
          <span className="text-muted-foreground">Finished</span>
        )
      ) : (
        <span className="text-muted-foreground">
          {failed ? "Not reached" : "Not yet"}
        </span>
      ),
    },
  ]
}

function rollingMiddle(rollout: Rollout): Pick<LineStop, "state" | "lines"> {
  const arriving = rollout.canaryRs ? (
    <PodSet
      name={rollout.canaryRs}
      ready={podsKnown(rollout) ? rollout.canaryReadyReplicas : undefined}
    />
  ) : null
  if (isFinished(rollout)) {
    return { state: "done", lines: <span className="text-muted-foreground">Done</span> }
  }
  if (isSentBack(rollout)) {
    return {
      state: "fail",
      lines: <span className="text-status-failed-text">Stopped here</span>,
    }
  }
  if (rollout.phase === "Failed") {
    return {
      state: "fail",
      lines: (
        <>
          <span className="block text-status-failed-text">Failed here</span>
          {arriving}
        </>
      ),
    }
  }
  if (rollout.phase === "Degraded") {
    return {
      state: "warn",
      lines: (
        <>
          <span className="block text-status-degraded-text">Degraded</span>
          {arriving}
        </>
      ),
    }
  }
  if (isHeld(rollout)) {
    return {
      state: "open",
      lines: (
        <>
          <span className="block">Held here</span>
          {arriving}
        </>
      ),
    }
  }
  if (rollout.phase === "Progressing") {
    return {
      state: "live",
      lines: (
        <>
          <span className="block text-live-text">Now</span>
          {arriving}
        </>
      ),
    }
  }
  return {
    state: "next",
    lines: (
      <span className="text-muted-foreground">
        {rollout.phase === "Pending" ? "Not started" : "Not reported"}
      </span>
    ),
  }
}

/** The pod set by name, and how many of its pods are ready. */
function PodSet({ name, ready }: { name: string; ready: number | undefined }) {
  return (
    <>
      <span className="block font-mono">{name}</span>
      {ready === undefined ? null : (
        <span className="block text-muted-foreground">
          {ready} ready {ready === 1 ? "pod" : "pods"}
        </span>
      )}
    </>
  )
}

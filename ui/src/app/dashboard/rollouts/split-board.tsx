"use client"

import type { Rollout } from "@/gen/paprika/v1/api_pb"

import { isFinished, isSentBack, podsKnown } from "./rollout-story"
import { SideTrack, Version } from "./side-track"

/**
 * The two ways to try a version without moving everyone to it by steps: an A/B
 * test sends it the requests that match, a mirror sends it a copy. Neither has
 * a share of traffic that grows, so there is no band to draw.
 */
export function SplitBoard({ rollout }: { rollout: Rollout }) {
  const mirror = rollout.strategyType === "Mirror"
  const over = isFinished(rollout) || isSentBack(rollout) || !rollout.canaryRs
  const failed = rollout.phase === "Failed"
  return (
    <SideTrack
      state={failed ? "fail" : over ? "idle" : "live"}
      main={
        <Version
          name={mirror || over ? "Everyone" : "Everyone else"}
          facts={podFacts(rollout, rollout.stableRs, rollout.stableReadyReplicas)}
        />
      }
      side={
        <Version
          quiet={over}
          name={
            over
              ? "Nothing is being tried"
              : mirror
                ? `The new version, on a copy of ${rollout.mirrorPercent > 0 ? `${rollout.mirrorPercent}% of ` : ""}requests`
                : "The new version, on requests that match"
          }
          facts={
            over
              ? []
              : podFacts(rollout, rollout.canaryRs, rollout.canaryReadyReplicas)
          }
        >
          {rollout.abRoutes.length > 0 ? (
            <ul aria-label="A/B routes" className="mt-2 space-y-0.5 text-label">
              {rollout.abRoutes.map((route, index) => (
                <li key={`${route.name}-${index}`}>
                  {route.type ? `${route.type} ` : ""}
                  <span className="font-mono text-note">
                    {route.name}
                    {route.value ? ` = ${route.value}` : ""}
                  </span>
                  {route.service ? ` goes to ${route.service}` : ""}
                </li>
              ))}
            </ul>
          ) : null}
        </Version>
      }
    />
  )
}

function podFacts(rollout: Rollout, name: string, ready: number) {
  return [
    name ? (
      <span key="rs" className="font-mono text-note">
        {name}
      </span>
    ) : (
      "Pod set not reported"
    ),
    ...(podsKnown(rollout)
      ? [`${ready} ready ${ready === 1 ? "pod" : "pods"}`]
      : []),
  ]
}

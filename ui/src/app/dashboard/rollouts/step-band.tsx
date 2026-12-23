import type { Rollout } from "@/gen/paprika/v1/api_pb"
import { cn } from "@/lib/utils"

import { buildTrafficLadder } from "./rollout-model"
import { isFinished, rolloutGroup } from "./rollout-story"

/**
 * The rollout's drawing at row size: one stretch per declared step, with the
 * new version's share along the bottom. A release that declares no steps gets
 * a plain bar once everyone is on it, and an empty one before that, because
 * its share is not reported.
 */
export function StepBand({ rollout }: { rollout: Rollout }) {
  const steps = buildTrafficLadder(rollout)
  const finished = isFinished(rollout)
  if (steps.length === 0) {
    return (
      <span className="flex h-6 w-full max-w-[168px]">
        <span
          aria-hidden="true"
          className={cn("flex-1", finished ? "bg-ahead" : "bg-inset")}
        />
        <span className="sr-only">No steps declared</span>
      </span>
    )
  }
  const group = rolloutGroup(rollout)
  const live = group === "moving"
  return (
    <span className="flex h-6 w-full max-w-[168px]">
      <span className="sr-only">
        {finished
          ? `All ${steps.length} steps`
          : `Step ${Math.min(rollout.currentStep + 1, steps.length)} of ${steps.length}`}
        , {steps.map((step) => `${step.weight}%`).join(", ")}
      </span>
      {steps.map((step) => {
        const ahead = step.state === "queued" && !finished
        return (
          <span
            key={step.n}
            aria-hidden="true"
            className={cn(
              "relative flex-1",
              step.n > 1 && "border-l border-background",
              live ? (ahead ? "bg-ahead-band" : "bg-line") : "bg-inset",
            )}
          >
            {!live && ahead ? null : (
              <span
                style={{ height: `${Math.min(Math.max(step.weight, 0), 100)}%` }}
                className={cn(
                  "absolute inset-x-0 bottom-0",
                  live
                    ? ahead
                      ? "bg-live-band"
                      : "bg-live"
                    : group === "stopped"
                      ? "bg-status-failed-text"
                      : "bg-ahead",
                )}
              />
            )}
          </span>
        )
      })}
    </span>
  )
}

/**
 * How many steps a finished rollout got through. History keeps the count, not
 * the weight of each step, so the stretches are all one height.
 */
export function StepCount({
  completed,
  total,
  stopped,
}: {
  completed: number
  total: number
  stopped: boolean
}) {
  if (!total) return <span className="sr-only">Not reported</span>
  return (
    <span className="flex items-center gap-2.5">
      <span aria-hidden="true" className="flex h-2 w-full max-w-[112px] gap-px">
        {Array.from({ length: total }, (_, index) => (
          <span
            key={index}
            className={cn(
              "flex-1",
              index >= completed
                ? "bg-inset"
                : stopped && index === completed - 1
                  ? "bg-status-failed-text"
                  : "bg-ahead",
            )}
          />
        ))}
      </span>
      <span className="whitespace-nowrap tabular-nums">
        {completed} of {total}
      </span>
    </span>
  )
}

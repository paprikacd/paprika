"use client"

import { useRef } from "react"

import { useLineEntry } from "@/components/line/line-link"
import type { Rollout } from "@/gen/paprika/v1/api_pb"
import { cn } from "@/lib/utils"

import {
  buildTrafficLadder,
  buildTrafficSplit,
  trafficRouterLabel,
  type LadderStep,
} from "./rollout-model"
import {
  isFinished,
  isSentBack,
  podsKnown,
  parseGoDuration,
  shortDuration,
  stepRemainingMs,
} from "./rollout-story"

/**
 * A canary, drawn as the line itself: it widens into all the traffic, and each
 * declared step is a stretch of it with the new version's share along the
 * bottom. What has happened is solid, what has not is pale, and red is the
 * share that is live. One stretch per declared step, no more and no fewer.
 */
export function TrafficBand({ rollout, now }: { rollout: Rollout; now: number }) {
  const entryRef = useRef<HTMLDivElement>(null)
  useLineEntry(entryRef)
  const steps = buildTrafficLadder(rollout)
  const finished = isFinished(rollout)
  const stopped = isSentBack(rollout) || rollout.phase === "Failed"
  const remaining = stepRemainingMs(rollout, now)

  return (
    <section aria-label="Traffic by step" className="mt-[18px]">
      <div className="relative overflow-x-auto [scrollbar-width:thin] lg:-ml-2">
        <div className="flex min-w-max sm:min-w-0">
          <div className="hidden w-[76px] flex-none pt-[85px] sm:block" aria-hidden="true">
            <div ref={entryRef} data-line-entry className="h-[170px]">
              <svg viewBox="0 0 76 170" width="76" height="170" className="block fill-line">
                <path d="M0 82.5C40 82.5 34 0 76 0V170C34 170 40 87.5 0 87.5Z" />
              </svg>
            </div>
          </div>
          <ol aria-label="Canary steps" className="flex min-w-0 flex-1">
            {steps.map((step, index) => (
              <BandStep
                key={step.n}
                step={step}
                crowded={steps.length > 6}
                finished={finished}
                stopped={stopped}
                word={stepWord(rollout, step, index, steps.length)}
                timing={stepTiming(step, remaining, stopped || finished)}
                elapsed={stepElapsed(step, remaining)}
              />
            ))}
          </ol>
        </div>
      </div>
      <Legend rollout={rollout} />
    </section>
  )
}

function BandStep({
  step,
  crowded,
  finished,
  stopped,
  word,
  timing,
  elapsed,
}: {
  step: LadderStep
  crowded: boolean
  finished: boolean
  stopped: boolean
  word: string
  timing: string
  elapsed: number | undefined
}) {
  const ahead = step.state === "queued"
  const current = step.state === "active"
  const share = Math.min(Math.max(step.weight, 0), 100)
  return (
    <li className="min-w-[74px] flex-1 basis-0 sm:min-w-16">
      <div className="flex h-[70px] flex-col justify-end pb-2.5 sm:h-[85px]">
        <span
          className={cn(
            "font-cond font-semibold tracking-[-1px] tabular-nums",
            crowded
              ? "text-stat leading-7"
              : "text-[34px] leading-[34px] sm:text-title sm:leading-[50px]",
            ahead && "text-muted-foreground",
            current && !stopped && "text-live",
            current && stopped && "text-status-failed-text",
          )}
        >
          {step.weight}%
        </span>
        <span className="pt-1 text-note leading-[18px] text-(--text-secondary)">
          <span className="sr-only">Step {step.n}, </span>
          {word}
        </span>
      </div>
      <div
        aria-hidden="true"
        data-step={step.state}
        className={cn(
          "relative h-[110px] sm:h-[170px]",
          step.n > 1 && "border-l border-background",
          ahead ? "bg-ahead-band" : "bg-line",
        )}
      >
        {finished || (ahead && stopped) ? null : (
          <span
            style={{ height: `${share}%` }}
            className={cn(
              "absolute inset-x-0 bottom-0 motion-safe:transition-[height] motion-safe:duration-700",
              ahead
                ? "bg-live-band"
                : stopped
                  ? "bg-status-failed-text"
                  : "bg-live",
            )}
          />
        )}
        {elapsed === undefined ? null : (
          <span
            style={{ left: `${elapsed}%` }}
            className="absolute -inset-y-2 z-10 w-[3px] bg-live shadow-[0_0_0_2px_var(--background)]"
          />
        )}
      </div>
      <p className="pt-1.5 pr-2 text-note leading-[18px] text-muted-foreground">
        {timing}
      </p>
    </li>
  )
}

function stepWord(
  rollout: Rollout,
  step: LadderStep,
  index: number,
  total: number,
): string {
  if (step.state !== "queued") return step.note
  if (isSentBack(rollout) || rollout.phase === "Failed") return "not reached"
  if (index === rollout.currentStep + 1) return "next"
  return index === total - 1 ? "last step" : "later"
}

/** What the step declares it waits for, or what is left of that. */
function stepTiming(
  step: LadderStep,
  remaining: number | undefined,
  over: boolean,
): string {
  if (!over && step.state === "active" && remaining !== undefined) {
    return remaining > 0 ? `${shortDuration(remaining)} left` : "wait is over"
  }
  const wait = parseGoDuration(step.duration)
  return wait > 0 ? `for ${shortDuration(wait)}` : "no wait"
}

/** Where in the step's own wait the rollout is, as a share of its stretch. */
function stepElapsed(step: LadderStep, remaining: number | undefined) {
  if (step.state !== "active" || remaining === undefined) return undefined
  if (step.tone === "failed") return undefined
  const wait = parseGoDuration(step.duration)
  return Math.min(98, Math.round((1 - remaining / wait) * 100))
}

function Legend({ rollout }: { rollout: Rollout }) {
  const split = buildTrafficSplit(rollout)
  if (!split) return null
  const router = trafficRouterLabel(rollout)
  const stable = split.stableRs || "The version from before"
  const canary = split.canaryRs || "The new version"
  // Once it is over, `currentWeight` still holds the last step's figure.
  const over = isFinished(rollout) || isSentBack(rollout)
  const onPods = (count: number) =>
    podsKnown(rollout) ? ` on ${count} ready ${count === 1 ? "pod" : "pods"}` : ""
  return (
    <div className="mt-2.5 flex flex-wrap items-start gap-x-6 gap-y-1.5 text-note text-(--text-secondary)">
      <LegendItem swatch="bg-line">
        <span className="font-mono">{stable}</span>
        {over
          ? `, all traffic${onPods(split.stableReadyReplicas)}`
          : `, ${split.stablePercent}% of traffic${onPods(split.stableReadyReplicas)}`}
      </LegendItem>
      {over ? null : (
        <LegendItem
          swatch={rollout.phase === "Failed" ? "bg-status-failed-text" : "bg-live"}
        >
          <span className="font-mono">{canary}</span>
          {`, ${split.canaryPercent}%${onPods(split.canaryReadyReplicas)}`}
        </LegendItem>
      )}
      <span className="text-muted-foreground sm:ml-auto">
        {router ? `Split by ${router}` : "Split by how many pods each version has"}
      </span>
    </div>
  )
}

function LegendItem({
  swatch,
  children,
}: {
  swatch: string
  children: React.ReactNode
}) {
  return (
    <span className="inline-flex min-w-0 items-start gap-2">
      <i aria-hidden="true" className={cn("mt-[5px] h-2 w-5 flex-none", swatch)} />
      <span className="min-w-0 break-words">{children}</span>
    </span>
  )
}

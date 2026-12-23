"use client"

import { useRef } from "react"

import type { RecoveryCandidatePlan } from "@/gen/paprika/intelligence/v1/intelligence_pb"
import { useLineEntry } from "@/components/line/line-link"
import { Station, type StationState } from "@/components/line/station"
import { cn } from "@/lib/utils"

import { plainFacts, plainWords } from "./page-bits"

const ASSUMED: Record<string, { station: StationState; label: string; tone: string }> = {
  verified: { station: "done", label: "Proven", tone: "text-(--text-secondary)" },
  to_verify: { station: "warn", label: "To check", tone: "text-status-degraded-text" },
  unknown: { station: "next", label: "Not known", tone: "text-status-degraded-text" },
}

export const assumedWords = (state: string) =>
  ASSUMED[state] ?? {
    station: "fail" as const,
    label: plainWords(state || "not known"),
    tone: "text-status-failed-text",
  }

/**
 * How things are now, and every way out that hangs from it. Each way runs down
 * past what it takes for granted, to what should happen if that is all true.
 */
export function RecoveryWays({
  now,
  plans,
  selected,
  onSelect,
}: {
  now: readonly { label: string; value: string }[]
  plans: readonly RecoveryCandidatePlan[]
  selected: string
  onSelect: (planId: string) => void
}) {
  const ref = useRef<HTMLDivElement>(null)
  useLineEntry(ref)
  return (
    <div className="pt-6 lg:-ml-2">
      <div ref={ref} aria-hidden="true" data-line-entry className="h-[5px] w-full bg-line" />
      <div className="grid gap-x-8 gap-y-8 pt-4 sm:grid-cols-2 lg:pl-2 xl:flex">
        <dl className="grid content-start gap-3 xl:w-[210px] xl:flex-none">
          {now.map((item) => (
            <div key={item.label}>
              <dd className="font-cond text-stat leading-8 font-semibold break-words">{item.value}</dd>
              <dt className="text-note text-muted-foreground">{item.label}</dt>
            </div>
          ))}
        </dl>
        {plans.map((plan) => {
          const on = plan.planId === selected
          return (
            <div key={plan.planId} className={cn("relative min-w-0 pl-[30px] xl:flex-1", !on && "xl:self-start")}>
              <span
                aria-hidden="true"
                className={cn(
                  "absolute -top-4 left-[6.5px] w-[5px]",
                  // The chosen way runs on, down to what is written about it.
                  on ? "bottom-[34px] xl:-bottom-8" : "bottom-[34px]",
                  on ? "bg-line" : "bg-ahead",
                )}
              />
              <button
                type="button"
                aria-pressed={on}
                onClick={() => onSelect(plan.planId)}
                className="group block min-h-11 w-full cursor-pointer text-left"
              >
                <b
                  className={cn(
                    "font-cond text-board leading-7 font-semibold underline-offset-4 group-hover:underline",
                    on && "underline decoration-[3px]",
                  )}
                >
                  {plan.title}
                </b>
                <span className="block text-note text-(--text-secondary)">{plainFacts(plan.changeSummary)}</span>
              </button>
              <ul className="pt-3">
                {plan.assumptions.map((item) => {
                  const words = assumedWords(item.state)
                  return (
                    <li key={item.assumptionId} className="relative flex items-baseline gap-3 pb-3">
                      <Station state={words.station} className="absolute top-0.5 -left-[30px]" />
                      <span className="mr-auto min-w-0">{item.summary}</span>
                      <span className={cn("flex-none text-note", words.tone)}>
                        {words.label.toLowerCase()}
                      </span>
                    </li>
                  )
                })}
              </ul>
              <div className="relative">
                <Station
                  state={plan.compatible ? (on ? "live" : "open") : "fail"}
                  className="absolute top-1 -left-[30px]"
                />
                <b className="font-cond text-count leading-6 font-semibold">
                  {plan.compatible ? plan.expectedDirection : "This one does not fit"}
                </b>
                <p className="text-note text-(--text-secondary)">
                  {plan.compatible ? plan.expectedCondition : plan.incompatibilityReason}
                </p>
              </div>
            </div>
          )
        })}
      </div>
    </div>
  )
}

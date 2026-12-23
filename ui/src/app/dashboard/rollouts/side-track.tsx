"use client"

import { useRef, type ReactNode } from "react"

import { useLineEntry } from "@/components/line/line-link"
import { cn } from "@/lib/utils"

/**
 * - `live`  something is on the side track now
 * - `warm`  the version from before, kept ready
 * - `fail`  what was on it did not pass
 * - `idle`  nothing is on it
 */
export type SideState = "live" | "warm" | "fail" | "idle"

const SIDE_STROKE: Record<SideState, string> = {
  live: "stroke-live",
  warm: "stroke-ahead",
  fail: "stroke-status-failed-text",
  idle: "stroke-ahead",
}

/**
 * Two versions side by side: the line carries everyone, and a second track
 * leaves it for the version that waits its turn, then joins it again.
 */
export function SideTrack({
  main,
  side,
  state,
  children,
}: {
  main: ReactNode
  side: ReactNode
  state: SideState
  children?: ReactNode
}) {
  const entryRef = useRef<HTMLDivElement>(null)
  useLineEntry(entryRef)
  return (
    <section aria-label="Two versions side by side" className="mt-7">
      <div className="lg:-ml-2">
        <div className="pb-2.5 lg:pl-2">{main}</div>
        <div ref={entryRef} aria-hidden="true" data-line-entry className="h-[5px] bg-line" />
        <svg
          aria-hidden="true"
          data-side={state}
          viewBox="0 0 1000 74"
          preserveAspectRatio="none"
          fill="none"
          className="-mt-[2.5px] block h-[74px] w-full overflow-visible"
        >
          <path
            d="M40 0C90 0 80 60 130 60H870C920 60 910 0 960 0"
            strokeWidth={state === "live" ? 7 : 4}
            strokeDasharray={state === "idle" ? "2 7" : undefined}
            strokeLinecap={state === "idle" ? "round" : undefined}
            vectorEffect="non-scaling-stroke"
            className={SIDE_STROKE[state]}
          />
        </svg>
        <div className="pt-1 sm:pl-[13%]">{side}</div>
      </div>
      {children}
    </section>
  )
}

/** One version: what it is, the service in front of it, its pods. */
export function Version({
  name,
  quiet = false,
  facts,
  children,
  ...props
}: {
  name: string
  quiet?: boolean
  facts: readonly ReactNode[]
  children?: ReactNode
} & Omit<React.ComponentProps<"div">, "children">) {
  return (
    <div {...props}>
      <h2
        className={cn(
          "font-cond text-board leading-7 font-semibold",
          quiet && "text-muted-foreground",
        )}
      >
        {name}
      </h2>
      <p className="flex flex-wrap gap-x-5 gap-y-0.5 text-label text-(--text-secondary)">
        {facts.map((fact, index) => (
          <span key={index} className="min-w-0 break-words">
            {fact}
          </span>
        ))}
      </p>
      {children}
    </div>
  )
}

"use client"

import { useRef, type CSSProperties } from "react"

import type { PrecedentCaseRecord } from "@/gen/paprika/intelligence/v1/intelligence_pb"
import { useLineEntry } from "@/components/line/line-link"
import { Station, type StationState } from "@/components/line/station"
import { cn } from "@/lib/utils"

import { plainWords } from "./page-bits"

const LINE_Y = 104

const LIKE: Record<string, { mark: "healthy" | "degraded" | "failed"; station: StationState; label: string }> = {
  strong: { mark: "healthy", station: "done", label: "Much alike" },
  weakened: { mark: "degraded", station: "warn", label: "Alike, with a catch" },
  invalidated: { mark: "failed", station: "fail", label: "Looks alike, is not" },
}

export const likeWords = (strength: string) =>
  LIKE[strength] ?? {
    mark: "pending" as const,
    station: "open" as const,
    label: plainWords(strength || "not judged"),
  }

export const percent = (score: number) => Math.round(Math.min(1, Math.max(0, score)) * 100)

/**
 * Past incidents along one line, by how much each is like this one. The one at
 * hand stands at the end; the nearer a stop, the more alike it was.
 */
export function MemoryLikeness({
  current,
  cases,
  selected,
  onSelect,
}: {
  current: string
  cases: readonly PrecedentCaseRecord[]
  selected: string
  onSelect: (caseId: string) => void
}) {
  const ref = useRef<HTMLDivElement>(null)
  useLineEntry(ref)
  const row = [...cases].sort((a, b) => a.similarityScore - b.similarityScore)
  return (
    <div className="relative mt-5 sm:h-[208px] lg:-ml-2">
      <div
        ref={ref}
        aria-hidden="true"
        data-line-entry
        className="absolute inset-x-0 hidden h-[5px] bg-line sm:block"
        style={{ top: LINE_Y - 2.5 }}
      />
      <ul aria-label={`Past incidents, by how much each is like ${current}`}>
        {row.map((item, index) => {
          const words = likeWords(item.analogyStrength)
          const on = item.caseId === selected
          const right = item.similarityScore > 0.62
          return (
            <li
              key={item.caseId}
              // Nothing alike sits at the start; the last stretch belongs to the one at hand.
              style={{ "--at": `${4 + percent(item.similarityScore) * 0.8}%` } as CSSProperties}
              className="relative max-sm:border-b max-sm:border-rule max-sm:pl-8 sm:absolute sm:inset-y-0 sm:left-(--at) sm:w-0"
            >
              <Station
                state={words.station}
                className="absolute! top-3 left-0 sm:top-[95px] sm:-left-[9px]"
              />
              <button
                type="button"
                aria-pressed={on}
                onClick={() => onSelect(item.caseId)}
                className={cn(
                  "group min-h-11 cursor-pointer py-2 text-left sm:absolute sm:w-[176px] sm:py-0",
                  index % 2 === 0 ? "sm:top-[30px]" : "sm:top-[122px]",
                  right ? "sm:right-0 sm:text-right" : "sm:left-0",
                )}
              >
                <b
                  className={cn(
                    "font-cond text-[22px] leading-6 font-semibold underline-offset-4 group-hover:underline",
                    on && "underline decoration-[3px]",
                  )}
                >
                  {item.caseId}
                </b>
                <span className="block text-note text-(--text-secondary)">
                  {percent(item.similarityScore)}% alike. {words.label}
                </span>
              </button>
            </li>
          )
        })}
      </ul>
      <p className="absolute right-0 hidden w-[150px] text-right sm:block" style={{ top: LINE_Y - 11 }}>
        <Station state="live" className="mr-1.5 ml-auto size-[22px]" />
        <b className="mt-1.5 block font-cond text-count leading-6 font-semibold">{current}</b>
        <span className="block text-note text-(--text-secondary)">This one. How it ends is open</span>
      </p>
    </div>
  )
}

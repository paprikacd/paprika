"use client"

import { useRef } from "react"

import { useLineEntry } from "@/components/line/line-link"
import { Station } from "@/components/line/station"
import { cn } from "@/lib/utils"

import { WAY_WORDS, type EffectLane } from "./effect-model"

const OUT_Y = 38
const BACK_Y = 86
const SPLIT_Y = 122
const TURN = 26

/**
 * What left Paprika and what came back. Each effect runs out to the cluster on
 * the right; the way home is solid when an answer proves it, and dotted when
 * nobody can say how it ended.
 */
export function EffectTracks({
  lanes,
  selected,
  onSelect,
}: {
  lanes: readonly EffectLane[]
  selected: string
  onSelect?: (id: string) => void
}) {
  const entry = Math.max(0, lanes.findIndex((lane) => lane.id === selected))
  return (
    <div className="pt-5 lg:-ml-2">
      <div aria-hidden="true" className="flex pb-1 text-console font-semibold text-(--text-secondary) lg:pl-2">
        <span className="mr-auto">Paprika</span>
        <span className="hidden w-[216px] md:block">Your clusters</span>
      </div>
      <ul aria-label="What left Paprika, and what came back" className="relative">
        <span aria-hidden="true" className="absolute inset-y-0 left-0 w-[5px] bg-line lg:left-[18px]" />
        <span aria-hidden="true" className="absolute inset-y-0 right-0 w-0.5 bg-ahead md:right-[216px]" />
        {lanes.map((lane, index) => (
          <Lane
            key={lane.id}
            lane={lane}
            entry={index === entry}
            on={lane.id === selected}
            onSelect={onSelect}
          />
        ))}
      </ul>
    </div>
  )
}

function Lane({
  lane,
  entry,
  on,
  onSelect,
}: {
  lane: EffectLane
  entry: boolean
  on: boolean
  onSelect?: (id: string) => void
}) {
  const { way } = lane
  const lost = way === "lost"
  const tall = lost ? "h-[148px]" : way === "stopped" || way === "going" ? "h-[96px]" : "h-[112px]"
  const name = (
    <b
      className={cn(
        "font-cond text-[22px] leading-6 font-semibold underline-offset-4 group-hover:underline",
        on && onSelect && "underline decoration-[3px]",
      )}
    >
      {lane.title}
    </b>
  )
  return (
    <li className={cn("relative", tall)}>
      {entry ? <Entry /> : null}
      <div className="absolute top-0.5 right-6 left-5 flex items-baseline gap-3 lg:left-[52px] md:right-[250px]">
        {onSelect ? (
          <button
            type="button"
            aria-pressed={on}
            onClick={() => onSelect(lane.id)}
            className="group relative z-10 max-w-full cursor-pointer truncate pb-1 text-left pointer-coarse:before:absolute pointer-coarse:before:-inset-2"
          >
            {name}
          </button>
        ) : (
          <span className="truncate">{name}</span>
        )}
        <span className="min-w-0 truncate text-note text-muted-foreground max-sm:hidden">
          {lane.about}
        </span>
      </div>

      <div className="absolute inset-y-0 right-0 left-0 md:right-[216px] lg:left-[18px]">
        <Way way={way} />
        {lost ? (
          <>
            <Said style={{ top: BACK_Y - 10 }}>It happened, and only the answer got lost</Said>
            <Said style={{ top: SPLIT_Y - 10 }}>It never happened</Said>
          </>
        ) : (
          <p
            className={cn(
              "absolute right-8 left-5 line-clamp-2 text-console leading-[18px] text-(--text-secondary) lg:left-[34px]",
              way === "unproven" && "hidden",
            )}
            style={{ top: OUT_Y + 14 }}
          >
            {WAY_WORDS[way].said}
          </p>
        )}
        {way === "unproven" ? (
          <Said style={{ top: BACK_Y - 10 }}>{WAY_WORDS.unproven.said}</Said>
        ) : null}
        {lane.cancelled ? (
          <span className="absolute left-[58%] -translate-1/2" style={{ top: OUT_Y }}>
            <Station state="fail" />
            <span className="absolute top-6 left-5 text-note whitespace-nowrap text-(--text-secondary) max-lg:hidden">
              Cancelled here, already on its way
            </span>
          </span>
        ) : null}
      </div>

      <p className="absolute top-6 right-0 hidden w-[196px] text-note leading-[18px] text-(--text-secondary) md:block">
        <b className="block font-cond text-[18px] leading-[22px] font-semibold break-words text-foreground">
          {lane.target}
        </b>
        {lane.where}
      </p>
    </li>
  )
}

function Said({ children, style }: { children: string; style: React.CSSProperties }) {
  return (
    <p
      className="absolute left-5 z-10 max-w-[42%] truncate text-console font-medium text-status-degraded-text max-sm:max-w-[calc(100%-4rem)] max-sm:bg-background max-sm:pr-2 max-sm:text-note lg:left-[34px]"
      style={style}
    >
      {children}
    </p>
  )
}

/** The line itself: out along the top, round at the cluster, and home. */
function Way({ way }: { way: EffectLane["way"] }) {
  const dotted = way === "lost" || way === "unproven"
  const line = "absolute h-[5px]"
  const dots = "absolute border-t-[5px] border-dotted border-status-degraded-line"
  if (way === "stopped" || way === "going") {
    const reach = way === "stopped" ? "46%" : "0px"
    return (
      <span aria-hidden="true">
        <span
          className={cn("bg-line", line)}
          style={{ top: OUT_Y - 2.5, left: 0, width: way === "stopped" ? reach : "100%" }}
        />
        {way === "stopped" ? (
          <span className="absolute -translate-y-1/2" style={{ top: OUT_Y, left: reach }}>
            <Station state="fail" />
          </span>
        ) : (
          <span className="absolute right-0 translate-x-1/2 -translate-y-1/2" style={{ top: OUT_Y }}>
            <Station state="open" />
          </span>
        )}
      </span>
    )
  }
  const drop = BACK_Y - OUT_Y
  return (
    <span aria-hidden="true">
      <span
        className={cn("bg-line", line)}
        style={{ top: OUT_Y - 2.5, left: 0, right: TURN }}
      />
      <svg
        viewBox={`0 0 ${TURN} ${drop + 6}`}
        fill="none"
        className="absolute right-0 overflow-visible"
        style={{ top: OUT_Y - 3, width: TURN, height: drop + 6 }}
      >
        <path
          d={`M0 3H2A24 24 0 0 1 2 ${drop + 3}H0`}
          className={dotted ? "stroke-status-degraded-line" : "stroke-line"}
          strokeWidth={5}
          strokeDasharray={dotted ? "0.1 9" : undefined}
          strokeLinecap={dotted ? "round" : "butt"}
        />
      </svg>
      {dotted ? (
        <>
          <span
            className={dots}
            style={{ top: BACK_Y - 2.5, right: TURN, left: way === "lost" ? "46%" : "50%" }}
          />
          <span className="absolute -translate-1/2 max-sm:hidden" style={{ top: BACK_Y, left: way === "lost" ? "46%" : "50%" }}>
            <Station state="warn" />
          </span>
        </>
      ) : (
        <>
          <span className={cn("bg-line", line)} style={{ top: BACK_Y - 2.5, right: TURN, left: 0 }} />
          <span className="absolute -translate-1/2" style={{ top: BACK_Y, left: 2.5 }}>
            <Station state={way === "back" ? "done" : "fail"} />
          </span>
        </>
      )}
      {way === "lost" ? (
        <>
          <svg
            viewBox="0 0 100 42"
            preserveAspectRatio="none"
            fill="none"
            className="absolute overflow-visible"
            style={{ top: BACK_Y - 3, left: "68%", width: "10%", height: SPLIT_Y - BACK_Y + 6 }}
          >
            <path
              d="M100 3C50 3 50 39 0 39"
              className="stroke-status-degraded-line"
              strokeWidth={5}
              strokeLinecap="round"
              strokeDasharray="0.1 9"
              vectorEffect="non-scaling-stroke"
            />
          </svg>
          <span className={dots} style={{ top: SPLIT_Y - 2.5, left: "46%", width: "22%" }} />
          <span className="absolute -translate-1/2 max-sm:hidden" style={{ top: SPLIT_Y, left: "46%" }}>
            <Station state="warn" />
          </span>
        </>
      ) : null}
    </span>
  )
}

function Entry() {
  const ref = useRef<HTMLSpanElement>(null)
  useLineEntry(ref)
  return (
    <span
      ref={ref}
      aria-hidden="true"
      data-line-entry
      className="absolute left-0 hidden h-[5px] w-5 bg-line lg:block"
      style={{ top: OUT_Y - 2.5 }}
    />
  )
}

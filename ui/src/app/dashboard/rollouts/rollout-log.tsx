"use client"

import type { Condition } from "@/gen/paprika/v1/api_pb"
import { STATUS_TONES } from "@/lib/status-tone"
import { cn } from "@/lib/utils"

import { buildRolloutLog, formatClock } from "./rollout-model"

/**
 * `Rollout.conditions[]` is already a list of dated events, so this is that
 * list, newest first, on a short piece of line. Nothing is added or worked out.
 */
export function RolloutLog({ conditions }: { conditions: readonly Condition[] }) {
  const entries = buildRolloutLog(conditions)
  if (entries.length === 0) {
    return (
      <p className="py-2 text-label text-muted-foreground">
        The controller has recorded nothing for this rollout yet.
      </p>
    )
  }
  return (
    <ol aria-label="What happened, newest first" className="pt-1">
      {entries.map((entry, index) => {
        const clock = formatClock(entry.iso)
        const loud = entry.tone === "failed" || entry.tone === "degraded"
        return (
          <li
            key={entry.key}
            className={cn(
              "relative flex gap-3 py-[5px] pl-[22px] text-label",
              "before:absolute before:bottom-0 before:left-1 before:w-[3px] before:bg-line",
              index === 0 ? "before:top-3.5" : "before:top-0",
            )}
          >
            <i
              aria-hidden="true"
              className={cn(
                "absolute top-2.5 left-0 size-[11px] rounded-full border-[3px] border-line",
                index === 0 ? "bg-line" : "bg-background",
                loud && index > 0 && "border-status-degraded-text",
                entry.tone === "failed" &&
                  "border-status-failed-text bg-status-failed-text",
              )}
            />
            <span className="w-11 flex-none text-muted-foreground tabular-nums">
              {clock ? (
                <time dateTime={entry.iso} title={new Date(entry.iso).toLocaleString()}>
                  {clock}
                </time>
              ) : (
                <span className="sr-only">Time not recorded</span>
              )}
            </span>
            <span className="min-w-0 flex-1 break-words">
              {entry.text}{" "}
              <span className="text-note text-muted-foreground">
                {entry.type}
                {loud || entry.tone === "unknown"
                  ? `, ${STATUS_TONES[entry.tone].label.toLowerCase()}`
                  : ""}
              </span>
            </span>
          </li>
        )
      })}
    </ol>
  )
}

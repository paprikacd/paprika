"use client"

import { useId, useState, type KeyboardEvent } from "react"
import { ChevronLeft, ChevronRight } from "lucide-react"
import type { SLOSummary } from "@/gen/paprika/v1/api_pb"
import { LineEntry } from "@/components/dashboard/application-parts"
import { Station } from "@/components/line/station"
import { StatusPill } from "@/components/ui/status-chip"
import type { StatusTone } from "@/lib/status-tone"

import styles from "./application-health.module.css"

export function durationSeconds(value: string): number {
  const units: Record<string, number> = { d: 86400, h: 3600, m: 60, s: 1 }
  const parts = [...value.matchAll(/(\d+(?:\.\d+)?)(d|h|m|s)/g)]
  if (parts.map((part) => part[0]).join("") !== value) return 0
  return parts.reduce((total, part) => total + Number(part[1]) * units[part[2]], 0)
}

export type UptimeInterval = {
  start: number; end: number; healthy: number; failed: number; unknown: number
  unobserved: number; state: "healthy" | "failed" | "partial" | "unknown"
}

// Match the controller's epoch-aligned buckets. Never interpolate aggregate
// counts into individual probes or count the pre-monitoring period as uptime.
export function uptimeIntervals(result: SLOSummary | undefined, window: string, now: number): UptimeInterval[] {
  const interval = Number(result?.intervalSeconds) || 30
  const count = Number(result?.expected) || Math.max(1, Math.floor((Number(result?.windowSeconds) || durationSeconds(window) || 2592000) / interval))
  const width = Math.max(1, Math.ceil(count / 60))
  const lastSlot = Math.floor(now / interval)
  const firstSlot = lastSlot - count + 1
  const firstBucket = Math.floor(firstSlot / width)
  const lastBucket = Math.floor(lastSlot / width)
  const reported = new Map(result?.timeline.map((bucket) => [Number(bucket.startedAt), bucket]))
  return Array.from({ length: lastBucket - firstBucket + 1 }, (_, index) => {
    const startSlot = (firstBucket + index) * width
    const start = Math.max(startSlot, firstSlot) * interval
    const end = Math.min((startSlot + width) * interval, now)
    const expected = Math.min(startSlot + width - 1, lastSlot) - Math.max(startSlot, firstSlot) + 1
    const bucket = reported.get(startSlot * interval)
    const healthy = Number(bucket?.healthy ?? 0)
    const failed = Number(bucket?.unhealthy ?? 0)
    const unknown = Number(bucket?.unknown ?? 0)
    const unobserved = Math.max(0, expected - healthy - failed - unknown)
    const state = failed ? "failed" : !healthy ? "unknown" : unknown || unobserved ? "partial" : "healthy"
    return { start, end, healthy, failed, unknown, unobserved, state }
  })
}

const labels = { healthy: "Healthy", failed: "Failed", partial: "Watched in part", unknown: "Nobody watched" }
function date(value: number) { return new Date(value * 1000).toLocaleString(undefined, { month: "short", day: "numeric", hour: "numeric", minute: "2-digit" }) }
export function intervalLabel(bucket: UptimeInterval): string {
  return `${date(bucket.start)} to ${date(bucket.end)}: ${labels[bucket.state]}; ${bucket.healthy} healthy, ${bucket.failed} failed, ${bucket.unknown} missed or invalid, ${bucket.unobserved} not watched`
}

const TONES: Record<UptimeInterval["state"], StatusTone> = { healthy: "healthy", failed: "failed", partial: "degraded", unknown: "unknown" }

/** The last window in one short strip, for a column. */
export function UptimeStrip({ result, window, now }: { result?: SLOSummary; window: string; now: number }) {
  return (
    <div className={styles.strip} role="group" aria-label={`${window} uptime history`}>
      {uptimeIntervals(result, window, now).map((bucket) => (
        <span key={bucket.start} role="img" className={styles.bar} data-state={bucket.state} aria-label={intervalLabel(bucket)} />
      ))}
    </div>
  )
}

/**
 * The line opens into a band, one stretch per group of probes. Time nobody
 * watched is hatched: it is never counted as uptime.
 */
export function UptimeHistory({ result, window, now }: { result?: SLOSummary; window: string; now: number }) {
  const intervals = uptimeIntervals(result, window, now)
  const [selected, setSelected] = useState<number | null>(null)
  const id = useId()
  const lastIndex = intervals.length - 1
  const index = Math.min(selected ?? lastIndex, lastIndex)
  const active = intervals[index]

  function move(event: KeyboardEvent<HTMLButtonElement>, current: number) {
    const next = {
      ArrowRight: Math.min(current + 1, lastIndex),
      ArrowLeft: Math.max(current - 1, 0),
      Home: 0,
      End: lastIndex,
    }[event.key]
    if (next === undefined) return
    event.preventDefault()
    setSelected(next)
    event.currentTarget.parentElement?.querySelectorAll("button")[next]?.focus()
  }

  return (
    <div className="min-w-0">
      <div className={`${styles.band} lg:-ml-2`}>
        <LineEntry className="flex flex-none items-center">
          <svg className={styles.flare} width="52" height="48" viewBox="0 0 52 48">
            <path d="M0 21.5H8C28 21.5 30 0 52 0V48C30 48 28 26.5 8 26.5H0Z" />
          </svg>
        </LineEntry>
        <div className={styles.bars} role="group" aria-label={`${window} uptime history`}>
          {intervals.map((bucket, i) => (
            <button
              key={bucket.start}
              type="button"
              className={styles.bar}
              data-state={bucket.state}
              aria-label={intervalLabel(bucket)}
              aria-pressed={i === index}
              aria-controls={id}
              tabIndex={i === index ? 0 : -1}
              onFocus={() => setSelected(i)}
              onClick={() => setSelected(i)}
              onKeyDown={(event) => move(event, i)}
            />
          ))}
        </div>
        <Station state={intervals[lastIndex].state === "failed" ? "fail" : "live"} className={styles.now} />
      </div>
      <div className="mt-4 flex flex-wrap items-center justify-between gap-x-4 gap-y-2 text-note text-muted-foreground lg:pl-11">
        <span>{new Date(intervals[0].start * 1000).toLocaleDateString(undefined, { month: "short", day: "numeric" })}</span>
        <div className="flex items-center gap-1 max-sm:order-3 max-sm:basis-full">
          <StepButton label="Previous interval" disabled={index === 0} onClick={() => setSelected(index - 1)}>
            <ChevronLeft size={16} aria-hidden="true" />
          </StepButton>
          <div id={id} aria-live="polite" aria-atomic="true" className="flex flex-wrap items-center gap-x-3 gap-y-0.5 px-1">
            <strong className="font-cond text-count font-semibold text-foreground">
              {date(active.start)} to {date(active.end)}
            </strong>
            <StatusPill tone={TONES[active.state]} label={labels[active.state]} />
            <span className="tabular-nums">
              {active.healthy.toLocaleString()} good, {active.failed.toLocaleString()} failed, {active.unknown.toLocaleString()} missed or
              invalid, {active.unobserved.toLocaleString()} not watched
            </span>
          </div>
          <StepButton label="Next interval" disabled={index === lastIndex} onClick={() => setSelected(index + 1)}>
            <ChevronRight size={16} aria-hidden="true" />
          </StepButton>
        </div>
        <span>Now</span>
      </div>
    </div>
  )
}

function StepButton({ label, ...props }: { label: string } & React.ComponentProps<"button">) {
  return (
    <button
      type="button"
      aria-label={label}
      className="grid size-[30px] flex-none cursor-pointer place-items-center rounded-[4px] text-foreground hover:bg-inset disabled:cursor-default disabled:opacity-35 pointer-coarse:size-11"
      {...props}
    />
  )
}

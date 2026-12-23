import type { ReactNode } from "react"

import type { StationState } from "@/components/line/station"
import type { MarkTone } from "@/components/ui/status-chip"
import { cn } from "@/lib/utils"

/** The heading and cell of a list that hangs from a rule. */
export const TABLE_HEAD =
  "h-9 pr-4 text-left text-note font-medium whitespace-nowrap text-muted-foreground"
export const TABLE_CELL = "h-11 py-1.5 pr-4 text-(--text-secondary)"

/** A field a person types or picks in. */
export const FIELD =
  "h-9 w-full min-w-0 rounded-[4px] border border-input bg-card px-2.5 text-console font-normal text-foreground pointer-coarse:h-11 disabled:opacity-55"

const NOTICE_TONES: Record<"plain" | "good" | "warn" | "fail", string> = {
  plain: "text-(--text-secondary)",
  good: "text-foreground",
  warn: "text-status-degraded-text",
  fail: "text-status-failed-text",
}

/** What just happened, or what is wrong, in a line of its own. No box. */
export function Notice({
  tone = "plain",
  className,
  ...props
}: { tone?: keyof typeof NOTICE_TONES } & React.ComponentProps<"div">) {
  return (
    <div
      role={tone === "fail" ? "alert" : "status"}
      className={cn("text-console break-words", NOTICE_TONES[tone], className)}
      {...props}
    />
  )
}

/** A field's name above it. */
export function Labelled({
  label,
  className,
  children,
}: {
  label: string
  className?: string
  children: ReactNode
}) {
  return (
    <label className={cn("grid min-w-0 content-start gap-1.5 text-note font-medium", className)}>
      {label}
      {children}
    </label>
  )
}

/** An identifier. */
export function Id({ children, className }: { children: ReactNode; className?: string }) {
  return (
    <span className={cn("font-mono text-meta leading-5 break-all", className)}>{children}</span>
  )
}

/** JSON, YAML or a command, on the reading ground. */
export function Code({ children, className }: { children: ReactNode; className?: string }) {
  return (
    <pre
      tabIndex={0}
      className={cn(
        "m-0 max-h-80 overflow-auto bg-inset px-3.5 py-3 font-mono text-meta leading-5 break-words whitespace-pre-wrap text-foreground",
        className,
      )}
    >
      {children}
    </pre>
  )
}

/** Something that is there for who looks for it. */
export function More({
  label,
  className,
  children,
}: {
  label: string
  className?: string
  children: ReactNode
}) {
  return (
    <details className={className}>
      <summary className="cursor-pointer py-1 text-note font-medium text-(--text-secondary) hover:text-foreground pointer-coarse:min-h-11">
        {label}
      </summary>
      <div className="pt-2">{children}</div>
    </details>
  )
}

/** "fenced_stale" is a value; "Fenced stale" is a word. */
export function plainWords(value: string): string {
  const words = value.replace(/[_-]+/g, " ").trim()
  return words.charAt(0).toUpperCase() + words.slice(1)
}

/** A moment, or nothing when none was recorded. */
export function whenAt(ms: bigint | number | undefined): string {
  const value = Number(ms ?? 0)
  if (!Number.isFinite(value) || value <= 0) return ""
  return new Date(value).toLocaleString(undefined, {
    day: "numeric",
    month: "short",
    hour: "2-digit",
    minute: "2-digit",
  })
}

/** The words a workflow uses for a run, a step or a wait, as a mark. */
export function workflowMark(status: string): MarkTone {
  switch (status) {
    case "succeeded":
    case "completed":
    case "complete":
    case "passed":
    case "resumed":
    case "recovered":
    case "present":
    case "stubbed_ok":
      return "healthy"
    case "running":
    case "started":
      return "live"
    case "waiting":
    case "uncertain":
    case "outcome_unknown":
    case "partial":
    case "expired":
    case "inconclusive":
      return "degraded"
    case "failed":
    case "aborted":
    case "fenced_stale":
    case "not_recovered":
    case "missing":
      return "failed"
    case "cancelled":
    case "skipped":
      return "unknown"
    default:
      return "pending"
  }
}

/** The same, as a stop on a drawn line. */
export function workflowStation(status: string | undefined): StationState {
  const mark = workflowMark(status ?? "")
  if (mark === "healthy") return "done"
  if (mark === "live") return "live"
  if (mark === "degraded") return "warn"
  if (mark === "failed") return "fail"
  return "next"
}

/** The server writes short facts with signs between them: say them in words. */
export const plainFacts = (value: string) =>
  value
    .replace(/\s*[·—]\s*/g, ", ")
    .replace(/\s*→\s*/g, " to ")
    .replace(/≈\s*/g, "about ")

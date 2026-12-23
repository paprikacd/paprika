import type { FleetDataStatus } from "@/lib/use-fleet-data"

export interface FleetStateNoticeProps {
  status: FleetDataStatus
}

const states = {
  loading: {
    title: "Reading the fleet",
    detail: "Applications appear as the index answers.",
    role: "status" as const,
  },
  empty: {
    title: "No application matches",
    detail: "Take off a filter, or search for something else.",
    role: "status" as const,
  },
  unauthorized: {
    title: "You may not see this part of the fleet",
    detail: "Paprika shows only the projects you have been given.",
    role: "alert" as const,
  },
  unavailable: {
    title: "The fleet index is not answering",
    detail: "Your applications keep running, and their own pages still open. This page keeps trying.",
    role: "alert" as const,
  },
  stale: {
    title: "This is from a moment ago",
    detail: "What you asked for is on its way.",
    role: "status" as const,
  },
  partial: {
    title: "Some applications could not be read",
    detail: "What is here stays. Try the next hundred again in a while.",
    role: "status" as const,
  },
  error: {
    title: "The fleet could not be read",
    detail: "What you picked is still in the address, so reloading asks for the same.",
    role: "alert" as const,
  },
}

export function FleetStateNotice({ status }: FleetStateNoticeProps) {
  if (status === "ready") return null

  const state = states[status]
  const compact = status === "stale" || status === "partial"

  return (
    <div
      role={state.role}
      aria-live={state.role === "alert" ? "assertive" : "polite"}
      aria-atomic="true"
      className={compact ? "border-b border-rule py-2.5 text-note" : "py-9"}
    >
      <strong
        className={
          compact
            ? "font-medium text-foreground"
            : "block font-cond text-board leading-7 font-semibold text-foreground"
        }
      >
        {state.title}
        {compact ? ". " : ""}
      </strong>
      <span
        className={
          compact
            ? "text-muted-foreground"
            : "mt-2 block max-w-[60ch] text-name leading-[22px] text-(--text-secondary)"
        }
      >
        {state.detail}
      </span>
    </div>
  )
}

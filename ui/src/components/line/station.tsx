import { cn } from "@/lib/utils"

export type StationState = "done" | "open" | "live" | "next" | "warn" | "fail"

/**
 * A stop on the line. Solid means it happened, hollow that it has not. Red is
 * the one thing moving. A failed stop is a ring with a cross, so it reads
 * without colour. It is decoration: say the state in words beside it.
 */
export function Station({
  state = "open",
  className,
}: {
  state?: StationState
  className?: string
}) {
  return (
    <i
      aria-hidden="true"
      data-station={state}
      className={cn(
        "relative block size-[18px] flex-none rounded-full bg-background",
        state === "done" && "bg-line",
        state === "open" && "border-[5px] border-line",
        state === "live" &&
          "bg-live shadow-[0_0_0_4px_var(--background),0_0_0_7px_var(--route-live)] motion-safe:animate-[station-live_2.8s_ease-in-out_infinite]",
        state === "next" && "border-2 border-line",
        state === "warn" && "border-[5px] border-status-degraded-line",
        state === "fail" &&
          "rotate-45 border-[3px] border-status-failed-text before:absolute before:inset-x-[2px] before:top-1/2 before:h-[2.5px] before:-translate-y-1/2 before:bg-status-failed-text after:absolute after:inset-y-[2px] after:left-1/2 after:w-[2.5px] after:-translate-x-1/2 after:bg-status-failed-text",
        className,
      )}
    />
  )
}

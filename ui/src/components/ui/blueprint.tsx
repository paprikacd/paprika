import type { ReactNode } from "react"

import { cn } from "@/lib/utils"

/**
 * A board: a rule with what belongs to it underneath. It has no box, so boards
 * are kept apart by space. New pages use `Section` from `components/line`,
 * whose content is flush with its heading; this keeps the inset that older
 * board bodies draw themselves against.
 */
function Blueprint({ className, ...props }: React.ComponentProps<"section">) {
  return (
    <section
      data-slot="blueprint"
      className={cn("border-t-2 border-line", className)}
      {...props}
    />
  )
}

/** A board's heading, with a short fact and its controls at the right end. */
function BoardHeader({
  title,
  meta,
  actions,
  className,
}: {
  title: string
  meta?: ReactNode
  actions?: ReactNode
  className?: string
}) {
  return (
    <div
      data-slot="board-header"
      className={cn(
        "flex min-h-12 flex-wrap items-center justify-between gap-x-3 gap-y-1.5 pt-2 pr-3 pl-3.5",
        className
      )}
    >
      <h2 className="min-w-0 font-cond text-board leading-7 font-semibold">
        {title}
      </h2>
      {meta || actions ? (
        <span className="flex min-w-0 flex-wrap items-center gap-2.5 sm:ml-auto">
          {meta ? (
            <span className="text-note text-muted-foreground sm:whitespace-nowrap">
              {meta}
            </span>
          ) : null}
          {actions}
        </span>
      ) : null}
    </div>
  )
}

export { Blueprint, BoardHeader }

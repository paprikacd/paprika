import { Inbox, type LucideIcon } from "lucide-react"
import type { ReactNode } from "react"

import { cn } from "@/lib/utils"

/**
 * The console's empty state. It explains the context and gives
 * one clear next action; it never invents data to fill the space. Use
 * `compact` inside a rail or board, and the default size for a whole pane.
 */
export function EmptyState({
  icon: Icon = Inbox,
  title,
  description,
  action,
  compact = false,
  className,
}: {
  icon?: LucideIcon
  title: string
  description?: string
  action?: ReactNode
  compact?: boolean
  className?: string
}) {
  return (
    <div
      data-slot="empty-state"
      className={cn(
        "flex flex-col items-center justify-center px-5 text-center",
        compact ? "py-7" : "min-h-[22rem] py-12",
        className
      )}
    >
      <span
        aria-hidden="true"
        className={cn(
          "inline-flex items-center justify-center text-muted-foreground",
          compact ? "size-6" : "size-8"
        )}
      >
        <Icon className={compact ? "size-5" : "size-7"} strokeWidth={1.5} />
      </span>
      <p
        className={cn(
          "mt-2.5 font-cond font-semibold text-foreground",
          compact ? "text-count" : "text-board"
        )}
      >
        {title}
      </p>
      {description ? (
        <p className="mt-1 max-w-md leading-5 text-muted-foreground">
          {description}
        </p>
      ) : null}
      {action ? <div className="mt-4">{action}</div> : null}
    </div>
  )
}

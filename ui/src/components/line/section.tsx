import type { ReactNode } from "react"

import { cn } from "@/lib/utils"

/**
 * A plain column of the page: a rule, a heading, and what belongs to it. There
 * is no box, so columns are kept apart by space. Use two or three beside each
 * other at most.
 */
export function Section({
  title,
  meta,
  actions,
  className,
  children,
  ...props
}: Omit<React.ComponentProps<"section">, "title"> & {
  title?: ReactNode
  /** A short fact at the heading's right end. */
  meta?: ReactNode
  actions?: ReactNode
}) {
  return (
    <section
      data-slot="section"
      className={cn("flex min-w-0 flex-col border-t-2 border-line pt-3", className)}
      {...props}
    >
      {title || meta || actions ? (
        <div className="flex min-h-9 flex-wrap items-center gap-x-3 gap-y-1.5">
          {title ? (
            <h2 className="mr-auto font-cond text-board leading-7 font-semibold">
              {title}
            </h2>
          ) : null}
          {meta ? (
            <span className="text-note text-muted-foreground">{meta}</span>
          ) : null}
          {actions}
        </div>
      ) : null}
      {children}
    </section>
  )
}

/** Names and values, two columns, no rules. */
export function Facts({
  items,
  className,
}: {
  items: readonly { label: string; value: ReactNode }[]
  className?: string
}) {
  return (
    <dl
      className={cn(
        "grid grid-cols-[auto_minmax(0,1fr)] gap-x-5 gap-y-[7px]",
        className,
      )}
    >
      {items.map((item) => (
        <div key={item.label} className="contents">
          <dt className="text-muted-foreground">{item.label}</dt>
          <dd className="min-w-0 break-words text-foreground">{item.value}</dd>
        </div>
      ))}
    </dl>
  )
}

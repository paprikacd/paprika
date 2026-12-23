import type { ReactNode } from "react"

import { cn } from "@/lib/utils"

/** A board that has nothing to say today, saying so rather than showing zero. */
function BoardEmpty({ children }: { children: ReactNode }) {
  return (
    <p className="py-2 text-(--text-secondary)">
      {children}
    </p>
  )
}

/** The small print under a column: what was counted, and the way to the rest. */
function BoardFootnote({
  children,
  className,
}: {
  children: ReactNode
  className?: string
}) {
  return (
    <p className={cn("pt-2.5 text-note text-muted-foreground", className)}>
      {children}
    </p>
  )
}

/** Opens what a column leaves out, in place. */
function More({
  label,
  children,
}: {
  label: ReactNode
  children: ReactNode
}) {
  return (
    <details className="group">
      <summary className="mt-1.5 inline-flex cursor-pointer list-none items-center text-note font-medium text-(--text-link) hover:underline pointer-coarse:min-h-11 [&::-webkit-details-marker]:hidden">
        <span
          aria-hidden="true"
          className="mr-1.5 inline-block transition-transform group-open:rotate-90 motion-reduce:transition-none"
        >
          ›
        </span>
        {label}
      </summary>
      {children}
    </details>
  )
}

export { BoardEmpty, BoardFootnote, More }

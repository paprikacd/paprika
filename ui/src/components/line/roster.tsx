import type { ReactNode } from "react"

import { cn } from "@/lib/utils"

/**
 * The list that hangs from the line: a table with no box, a name to open at
 * the start of each row, and hairlines between rows. On a phone the `wide`
 * columns go, so say what matters in them under the name with `note`.
 */
export function Roster({
  label,
  className,
  ...props
}: Omit<React.ComponentProps<"table">, "aria-label"> & { label: string }) {
  return (
    <table
      aria-label={label}
      data-slot="roster"
      className={cn("w-full border-separate border-spacing-0 text-left", className)}
      {...props}
    />
  )
}

const cellBase = "border-b border-rule pr-4 last:pr-0"
const wideOnly = "hidden md:table-cell"

export function RosterHead({
  children,
  end = false,
  wide = false,
  className,
  ...props
}: React.ComponentProps<"th"> & { end?: boolean; wide?: boolean }) {
  return (
    <th
      scope="col"
      className={cn(
        cellBase,
        "h-9 border-rule-strong text-note font-medium text-muted-foreground",
        end && "text-right",
        wide && wideOnly,
        className,
      )}
      {...props}
    >
      {children}
    </th>
  )
}

export function RosterRow({ className, ...props }: React.ComponentProps<"tr">) {
  return (
    <tr
      className={cn(
        "hover:[&>*]:bg-inset data-[state=selected]:[&>*]:bg-selected [tbody>&:last-child]:[&>*]:border-b-0",
        className,
      )}
      {...props}
    />
  )
}

/** The row's own name. Put the link or button that opens it inside. */
export function RosterName({
  note,
  children,
  className,
}: {
  /** What the hidden columns say, for a phone. */
  note?: ReactNode
  children: ReactNode
  className?: string
}) {
  return (
    <th
      scope="row"
      className={cn(cellBase, "h-11 py-1.5 align-middle font-normal", className)}
    >
      {children}
      {note ? (
        <span className="block text-note leading-[18px] text-muted-foreground md:hidden">
          {note}
        </span>
      ) : null}
    </th>
  )
}

/** For the link or button in a `RosterName`. */
export const rosterNameClass =
  "inline-block cursor-pointer text-left font-cond text-[20px] leading-6 font-semibold text-foreground [overflow-wrap:anywhere] hover:text-(--text-link) hover:underline pointer-coarse:py-2.5"

export function RosterCell({
  end = false,
  wide = false,
  className,
  ...props
}: React.ComponentProps<"td"> & { end?: boolean; wide?: boolean }) {
  return (
    <td
      className={cn(
        cellBase,
        "h-11 py-1.5 align-middle text-(--text-secondary)",
        end && "text-right tabular-nums",
        wide && wideOnly,
        className,
      )}
      {...props}
    />
  )
}

/** How full something is, as a bar and a number. Without a reading it says so. */
export function UseBar({
  percent,
  missing = "No reading",
  className,
}: {
  percent?: number
  /** What to say when there is no percentage. */
  missing?: string
  className?: string
}) {
  if (percent === undefined) {
    return <span className="text-muted-foreground">{missing}</span>
  }
  return (
    <span className={cn("flex items-center gap-2.5", className)}>
      <span aria-hidden="true" className="h-2 min-w-8 flex-1 bg-inset">
        <span
          className={cn(
            "block h-full",
            percent >= 90 ? "bg-status-failed-text" : "bg-chart-2",
          )}
          style={{ width: `${Math.min(100, Math.max(0, percent))}%` }}
        />
      </span>
      <span
        className={cn(
          "w-9 flex-none text-right text-note tabular-nums",
          percent >= 90 && "font-semibold text-status-failed-text",
        )}
      >
        {percent}%
      </span>
    </span>
  )
}

export interface PickTab<T extends string> {
  value: T
  label: string
  count?: number
}

/**
 * Ways to look at one list, above the line it hangs from. They filter what is
 * already there, so they are pressed buttons and not tabs with panels.
 */
export function PickTabs<T extends string>({
  label,
  options,
  value,
  onValueChange,
  className,
}: {
  label: string
  options: readonly PickTab<T>[]
  value: T
  onValueChange: (value: T) => void
  className?: string
}) {
  return (
    <div
      role="group"
      aria-label={label}
      className={cn(
        "flex max-w-full min-w-0 gap-[26px] overflow-x-auto [scrollbar-width:none]",
        className,
      )}
    >
      {options.map((option) => (
        <button
          key={option.value}
          type="button"
          aria-pressed={option.value === value}
          onClick={() => onValueChange(option.value)}
          className={cn(
            "relative inline-flex h-10 flex-none cursor-pointer items-center gap-1.5 text-[15px] leading-5 font-medium whitespace-nowrap text-(--text-secondary) hover:text-foreground",
            "after:absolute after:inset-x-0 after:bottom-1 after:h-[3px] focus-visible:-outline-offset-2 pointer-coarse:h-11",
            "aria-pressed:font-semibold aria-pressed:text-foreground aria-pressed:after:bg-line",
          )}
        >
          {option.label}
          {option.count === undefined ? null : (
            <span className="font-medium text-muted-foreground tabular-nums">
              {option.count}
            </span>
          )}
        </button>
      ))}
    </div>
  )
}

/** The controls between the page's sentence and the line. */
export function RosterTools({ className, ...props }: React.ComponentProps<"div">) {
  return (
    <div
      className={cn("mt-3.5 mb-2 flex min-h-11 flex-wrap items-center gap-x-4 gap-y-2", className)}
      {...props}
    />
  )
}

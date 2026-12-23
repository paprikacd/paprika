import { cn } from "@/lib/utils"

export interface ViewTab<T extends string> {
  value: T
  label: string
  count?: number
}

/**
 * Words with a rule under the one that is on: a filter over a list, or the
 * parts of a panel. They are pressed buttons, because they redraw one region
 * in place.
 */
export function ViewTabs<T extends string>({
  tabs,
  value,
  onValueChange,
  label,
  className,
}: {
  tabs: readonly ViewTab<T>[]
  value: T
  onValueChange: (value: T) => void
  label: string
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
      {tabs.map((tab) => {
        const on = tab.value === value
        return (
          <button
            key={tab.value}
            type="button"
            aria-pressed={on}
            onClick={() => onValueChange(tab.value)}
            className={cn(
              "relative inline-flex h-10 flex-none cursor-pointer items-center gap-1.5 text-[15px] leading-5 whitespace-nowrap pointer-coarse:h-11",
              "focus-visible:outline-2 focus-visible:-outline-offset-2 focus-visible:outline-ring",
              on
                ? "font-semibold text-foreground after:absolute after:inset-x-0 after:bottom-1 after:h-[3px] after:bg-line"
                : "font-medium text-(--text-secondary) hover:text-foreground",
            )}
          >
            {tab.label}
            {tab.count === undefined ? null : (
              <span className="font-medium text-muted-foreground tabular-nums">
                {tab.count}
              </span>
            )}
          </button>
        )
      })}
    </div>
  )
}

import { cn } from "@/lib/utils"

export type ConsoleButtonTone = "primary" | "secondary" | "quiet" | "destructive"

/** The same look for a link, which is not a button. */
export function consoleButtonClass(tone: ConsoleButtonTone = "secondary") {
  return cn(
    "inline-flex h-9 cursor-pointer items-center justify-center gap-2 rounded-[4px] border px-3.5",
    "font-sans text-label leading-[18px] font-medium whitespace-nowrap no-underline hover:no-underline",
    "pointer-coarse:h-11 pointer-coarse:px-4",
    "disabled:cursor-not-allowed disabled:opacity-45 aria-disabled:cursor-not-allowed aria-disabled:opacity-45",
    tone === "primary" &&
      "border-action bg-action text-on-action hover:border-action-hover hover:bg-action-hover hover:text-on-action",
    tone === "secondary" &&
      "border-rule-strong bg-card text-foreground hover:bg-inset hover:text-foreground",
    tone === "quiet" &&
      "border-transparent bg-transparent text-foreground hover:bg-inset hover:text-foreground",
    // A choice that is on is ink. Red is for the act, not for what is picked.
    "aria-pressed:border-line aria-pressed:bg-line aria-pressed:text-background aria-pressed:hover:bg-line aria-pressed:hover:text-background",
    tone === "destructive" &&
      "border-rule-strong bg-card text-status-failed-text hover:bg-status-failed-fill hover:text-status-failed-text",
  )
}

/**
 * The console's action button. The tone names the consequence: primary for the
 * one action a view is about, quiet for the ones beside it, destructive for
 * the one that undoes something.
 */
export function ConsoleButton({
  tone = "secondary",
  className,
  ...props
}: { tone?: ConsoleButtonTone } & React.ComponentProps<"button">) {
  return (
    <button
      type="button"
      className={cn(consoleButtonClass(tone), className)}
      {...props}
    />
  )
}

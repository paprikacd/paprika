import { STATUS_TONES, type StatusTone } from "@/lib/status-tone"
import { cn } from "@/lib/utils"

/** The seven states, plus the one thing on a page that is moving right now. */
export type MarkTone = StatusTone | "live"

const MARK_TEXT: Record<MarkTone, string> = {
  healthy: "text-muted-foreground",
  progressing: "text-status-progressing-text",
  degraded: "text-status-degraded-text",
  failed: "text-status-failed-text",
  missing: "text-status-missing-text",
  unknown: "text-muted-foreground",
  pending: "text-muted-foreground",
  live: "text-live-text",
}

/** Each state has a shape of its own, so it survives greyscale. */
const MARK_SHAPE: Record<MarkTone, string> = {
  healthy: "size-[9px] rounded-full bg-status-healthy-line",
  progressing: "size-[9px] rounded-full border-[2.5px] border-status-progressing-text",
  degraded:
    "h-[10px] w-3 bg-status-degraded-text [clip-path:polygon(50%_0,100%_100%,0_100%)]",
  failed: "size-[9px] rotate-45 bg-status-failed-text",
  missing: "size-[9px] rounded-full border-2 border-dashed border-status-missing-text",
  unknown: "size-[9px] rounded-full border-2 border-dotted border-ahead",
  pending: "size-[9px] rounded-full border-2 border-ahead",
  live: "mx-[3px] size-[9px] rounded-full bg-live shadow-[0_0_0_2px_var(--background),0_0_0_3.5px_var(--route-live)]",
}

/**
 * The shape alone, for a row or a node whose text already names the state.
 * `label` names it for assistive technology.
 */
function StatusGlyph({
  tone,
  label,
  className,
  ...props
}: {
  tone: MarkTone
  label?: string
} & Omit<React.ComponentProps<"span">, "children">) {
  return (
    <span
      data-slot="status-glyph"
      data-tone={tone}
      role="img"
      aria-label={label ?? (tone === "live" ? "Moving" : STATUS_TONES[tone].label)}
      className={cn("inline-flex size-4 flex-none items-center justify-center", className)}
      {...props}
    >
      <i aria-hidden="true" className={cn("block flex-none", MARK_SHAPE[tone])} />
    </span>
  )
}

/**
 * A state in words, with its shape in front. Healthy stays quiet: colour is
 * for what needs a look. Pass `label` where the domain has its own word for
 * the tone: sync calls a degraded state "Drifted", not "Degraded".
 */
function StatusPill({
  tone,
  label,
  className,
  ...props
}: {
  tone: MarkTone
  label?: string
} & Omit<React.ComponentProps<"span">, "children">) {
  return (
    <span
      data-slot="status-pill"
      data-tone={tone}
      className={cn(
        "inline-flex items-center gap-[7px] text-note leading-[18px] font-medium whitespace-nowrap",
        MARK_TEXT[tone],
        className
      )}
      {...props}
    >
      <i aria-hidden="true" className={cn("block flex-none", MARK_SHAPE[tone])} />
      <span className="inline-block first-letter:uppercase">
        {label ?? (tone === "live" ? "Moving" : STATUS_TONES[tone].label)}
      </span>
    </span>
  )
}

export { StatusGlyph, StatusPill }

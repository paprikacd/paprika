import type { ReactNode } from "react"

export type StatusTone =
  | "healthy"
  | "progressing"
  | "degraded"
  | "failed"
  | "missing"
  | "pending"
  | "unknown"

export interface StatusToneSpec {
  label: string
  text: string
  line: string
  fill: string
  bar: string
  glyphColor: string
}

export const STATUS_TONES: Record<StatusTone, StatusToneSpec> = {
  healthy: {
    label: "Healthy",
    text: "text-status-healthy-text",
    line: "border-status-healthy-line",
    fill: "bg-status-healthy-fill",
    bar: "bg-[#7fae86]",
    glyphColor: "#3f6b48",
  },
  progressing: {
    label: "Progressing",
    text: "text-status-progressing-text",
    line: "border-status-progressing-line",
    fill: "bg-status-progressing-fill",
    bar: "bg-[#8bb0d0]",
    glyphColor: "#2c455d",
  },
  degraded: {
    label: "Degraded",
    text: "text-status-degraded-text",
    line: "border-status-degraded-line",
    fill: "bg-status-degraded-fill",
    bar: "bg-[#e0ad66]",
    glyphColor: "#8a5f22",
  },
  failed: {
    label: "Failed",
    text: "text-status-failed-text",
    line: "border-status-failed-line",
    fill: "bg-status-failed-fill",
    bar: "bg-[#dd9490]",
    glyphColor: "#9c3f39",
  },
  missing: {
    label: "Missing",
    text: "text-status-missing-text",
    line: "border-status-missing-line",
    fill: "bg-status-missing-fill",
    bar: "bg-[#e0ad66]",
    glyphColor: "#8a5f22",
  },
  pending: {
    label: "Pending",
    text: "text-status-pending-text",
    line: "border-status-pending-line",
    fill: "bg-status-pending-fill",
    bar: "bg-[#b7b7ba]",
    glyphColor: "#5d5d60",
  },
  unknown: {
    label: "Unknown",
    text: "text-status-unknown-text",
    line: "border-status-unknown-line",
    fill: "bg-status-unknown-fill",
    bar: "bg-[#d4d4d7]",
    glyphColor: "#7a7a7d",
  },
}

export function toneRank(tone: StatusTone): number {
  switch (tone) {
    case "failed":
      return 0
    case "degraded":
      return 1
    case "missing":
      return 2
    case "progressing":
      return 3
    case "pending":
      return 4
    case "unknown":
      return 5
    case "healthy":
      return 6
  }
}

export function phaseTone(phase: string | undefined): StatusTone {
  switch ((phase ?? "").trim().toLowerCase()) {
    case "healthy":
    case "succeeded":
    case "synced":
    case "ready":
    case "complete":
    case "ok":
    case "passed":
      return "healthy"
    case "progressing":
    case "running":
    case "syncing":
    case "canarying":
    case "promoting":
    case "verifying":
      return "progressing"
    case "degraded":
    case "suspended":
    case "outofsync":
    case "rolledback":
    case "warning":
    case "blocked":
      return "degraded"
    case "failed":
    case "error":
    case "firing":
    case "critical":
    case "unhealthy":
      return "failed"
    case "missing":
      return "missing"
    case "pending":
    case "awaitingapproval":
      return "pending"
    default:
      return "unknown"
  }
}

export function cn(...values: Array<string | false | null | undefined>): string {
  return values.filter(Boolean).join(" ")
}

/**
 * Geometric status mark matching Paprika Console's StatusGlyph.
 * Shape distinguishes tone independent of color.
 */
export function StatusGlyph({
  tone,
  label,
  className,
}: {
  tone: StatusTone
  label?: string
  className?: string
}) {
  const spec = STATUS_TONES[tone]
  return (
    <span
      role={label ? "img" : undefined}
      aria-label={label}
      aria-hidden={label ? undefined : true}
      className={cn("inline-flex size-3 shrink-0 items-center justify-center", className)}
    >
      <svg viewBox="0 0 12 12" width="12" height="12" aria-hidden="true">
        {tone === "healthy" ? (
          <>
            <circle cx="6" cy="6" r="5" fill={spec.glyphColor} />
            <path
              d="M3.6 6.1L5.2 7.7L8.5 4.3"
              fill="none"
              stroke="#ffffff"
              strokeWidth="1.4"
              strokeLinecap="round"
              strokeLinejoin="round"
            />
          </>
        ) : tone === "progressing" ? (
          <>
            <circle
              cx="6"
              cy="6"
              r="4.5"
              fill="none"
              stroke="#8bb0d0"
              strokeWidth="1.6"
            />
            <path
              d="M6 1.5A4.5 4.5 0 0 1 10.5 6"
              fill="none"
              stroke={spec.glyphColor}
              strokeWidth="1.8"
              strokeLinecap="round"
            />
          </>
        ) : tone === "degraded" || tone === "missing" ? (
          <>
            <polygon points="6,1 11.2,10.5 0.8,10.5" fill={spec.glyphColor} />
            <rect x="5.35" y="4.3" width="1.3" height="3.2" fill="#ffffff" />
            <rect x="5.35" y="8.2" width="1.3" height="1.2" fill="#ffffff" />
          </>
        ) : tone === "failed" ? (
          <>
            <polygon
              points="3.8,1 8.2,1 11,3.8 11,8.2 8.2,11 3.8,11 1,8.2 1,3.8"
              fill={spec.glyphColor}
            />
            <path
              d="M4.1 4.1L7.9 7.9M7.9 4.1L4.1 7.9"
              stroke="#ffffff"
              strokeWidth="1.4"
              strokeLinecap="round"
            />
          </>
        ) : tone === "pending" ? (
          <circle
            cx="6"
            cy="6"
            r="4.2"
            fill="none"
            stroke={spec.glyphColor}
            strokeWidth="1.5"
            strokeDasharray="2.2 1.6"
          />
        ) : (
          <>
            <circle cx="6" cy="6" r="4.5" fill="none" stroke="#b7b7ba" strokeWidth="1.4" />
            <line x1="3.8" y1="6" x2="8.2" y2="6" stroke="#7a7a7d" strokeWidth="1.4" />
          </>
        )}
      </svg>
    </span>
  )
}

export function StatusPill({
  tone,
  label,
  className,
}: {
  tone: StatusTone
  label: string
  className?: string
}) {
  const spec = STATUS_TONES[tone]
  return (
    <span
      className={cn(
        "inline-flex items-center gap-1 rounded-[2px] border px-1.5 py-[1px] font-mono text-meta font-medium whitespace-nowrap",
        spec.fill,
        spec.line,
        spec.text,
        className,
      )}
    >
      <StatusGlyph tone={tone} />
      <span>{label}</span>
    </span>
  )
}

/**
 * Architectural Blueprint frame matching ui/src/components/ui/blueprint.tsx:
 * crisp 1px rule border, sharp square corners, zero soft SaaS shadow.
 */
export function Blueprint({
  children,
  className,
}: {
  children: ReactNode
  className?: string
}) {
  return (
    <section className={cn("min-w-0 border border-rule bg-card", className)}>
      {children}
    </section>
  )
}

export function BoardHeader({
  title,
  meta,
  actions,
}: {
  title: string
  meta?: string
  actions?: ReactNode
}) {
  return (
    <div className="flex flex-wrap items-center justify-between gap-2 border-b border-rule bg-muted/65 px-3.5 py-2">
      <div className="flex min-w-0 flex-wrap items-baseline gap-2.5">
        <h2 className="font-cond text-label font-semibold tracking-[0.07em] text-foreground uppercase">
          {title}
        </h2>
        {meta ? (
          <span className="truncate font-mono text-meta text-muted-foreground">
            {meta}
          </span>
        ) : null}
      </div>
      {actions ? <div className="flex items-center gap-2">{actions}</div> : null}
    </div>
  )
}

export function RailHeader({
  title,
  badge,
}: {
  title: string
  badge?: ReactNode
}) {
  return (
    <div className="flex items-center justify-between border-b border-rule py-1.5 pr-2 pl-3">
      <h3 className="font-cond text-label font-semibold tracking-[0.06em] uppercase">
        {title}
      </h3>
      {badge}
    </div>
  )
}

export function Tag({ children }: { children: ReactNode }) {
  return (
    <li className="inline-flex items-center rounded-[2px] bg-inset px-2.5 py-[3px] text-note tracking-[0.02em] text-neutral-800">
      {children}
    </li>
  )
}

export function ActionButton({
  children,
  onClick,
  busy,
  primary,
  disabled,
  className,
}: {
  children: ReactNode
  onClick: () => void
  busy?: boolean
  primary?: boolean
  disabled?: boolean
  className?: string
}) {
  return (
    <button
      type="button"
      onClick={onClick}
      disabled={busy || disabled}
      className={cn(
        "inline-flex h-[30px] cursor-pointer items-center gap-1.5 border px-3 font-cond text-label font-semibold tracking-[0.03em] transition-colors",
        "focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring",
        "disabled:cursor-not-allowed disabled:opacity-50",
        primary
          ? "border-primary bg-primary text-primary-foreground hover:bg-steel-700"
          : "border-rule bg-card text-foreground hover:bg-inset",
        className,
      )}
    >
      {busy ? "Working…" : children}
    </button>
  )
}

export function MicroButton({
  children,
  onClick,
  pressed,
  disabled,
  title,
  className,
}: {
  children: ReactNode
  onClick: () => void
  pressed?: boolean
  disabled?: boolean
  title?: string
  className?: string
}) {
  return (
    <button
      type="button"
      onClick={onClick}
      disabled={disabled}
      title={title}
      aria-pressed={pressed}
      className={cn(
        "inline-flex cursor-pointer items-center gap-1 rounded-[2px] border border-rule px-[7px] py-[2px] font-mono text-meta whitespace-nowrap transition-colors hover:bg-inset focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring disabled:cursor-not-allowed disabled:opacity-45",
        pressed ? "border-steel-600 bg-scope-active text-foreground" : "bg-card text-muted-foreground",
        className,
      )}
    >
      {children}
    </button>
  )
}

export function Seg<T extends string>({
  label,
  value,
  onValueChange,
  options,
}: {
  label: string
  value: T
  onValueChange: (value: T) => void
  options: ReadonlyArray<{ value: T; label: string }>
}) {
  return (
    <div
      role="group"
      aria-label={label}
      className="inline-flex divide-x divide-rule border border-rule bg-card"
    >
      {options.map((opt) => {
        const active = opt.value === value
        return (
          <button
            key={opt.value}
            type="button"
            aria-pressed={active}
            onClick={() => onValueChange(opt.value)}
            className={cn(
              "h-[26px] cursor-pointer px-2.5 font-mono text-meta transition-colors",
              active
                ? "bg-primary text-primary-foreground"
                : "bg-card text-muted-foreground hover:bg-inset hover:text-foreground",
            )}
          >
            {opt.label}
          </button>
        )
      })}
    </div>
  )
}

export function BreadcrumbTrail({
  items,
}: {
  items: ReadonlyArray<{ label: string; onClick?: () => void }>
}) {
  return (
    <nav aria-label="Breadcrumb" className="flex flex-wrap items-center gap-1.5 font-mono text-meta text-muted-foreground">
      {items.map((item, idx) => (
        <span key={`${item.label}-${idx}`} className="inline-flex items-center gap-1.5">
          {idx > 0 ? <span aria-hidden className="text-neutral-400">/</span> : null}
          {item.onClick ? (
            <button
              type="button"
              onClick={item.onClick}
              className="cursor-pointer text-muted-foreground hover:text-foreground hover:underline"
            >
              {item.label}
            </button>
          ) : (
            <span className="text-foreground">{item.label}</span>
          )}
        </span>
      ))}
    </nav>
  )
}

export function MorphTabList<T extends string>({
  tabs,
  value,
  onValueChange,
  label,
  className,
}: {
  tabs: ReadonlyArray<{ id: T; label: string; badge?: string | number; badgeTone?: StatusTone }>
  value: T
  onValueChange: (next: T) => void
  label: string
  className?: string
}) {
  return (
    <div
      role="tablist"
      aria-label={label}
      className={cn("flex items-center gap-5 overflow-x-auto", className)}
    >
      {tabs.map((item) => {
        const active = item.id === value
        const badgeSpec = item.badgeTone ? STATUS_TONES[item.badgeTone] : null
        return (
          <button
            key={item.id}
            type="button"
            role="tab"
            aria-selected={active}
            onClick={() => onValueChange(item.id)}
            className={cn(
              "relative inline-flex shrink-0 cursor-pointer items-center gap-1.5 border-b-2 pb-2.5 font-cond text-label tracking-[0.06em] uppercase transition-colors",
              active
                ? "border-primary font-semibold text-foreground"
                : "border-transparent font-medium text-muted-foreground hover:text-foreground",
            )}
          >
            <span>{item.label}</span>
            {item.badge !== undefined && item.badge !== 0 ? (
              <span
                className={cn(
                  "rounded-[2px] border px-1 py-px font-mono text-kicker tabular-nums",
                  badgeSpec
                    ? `${badgeSpec.fill} ${badgeSpec.line} ${badgeSpec.text}`
                    : "border-rule bg-inset text-muted-foreground",
                )}
              >
                {item.badge}
              </span>
            ) : null}
          </button>
        )
      })}
    </div>
  )
}

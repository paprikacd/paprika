"use client"

import { ChevronDown, X } from "lucide-react"
import {
  createContext,
  useContext,
  useEffect,
  useRef,
  type ComponentProps,
  type ReactNode,
} from "react"

import type { ParsedDiffLine } from "@/components/dashboard/sync-diff-view"
import { useLineEntry } from "@/components/line/line-link"
import { Station, type StationState } from "@/components/line/station"
import { cn } from "@/lib/utils"

/** Small pieces the sections of the application page share. */

/** A button for a row or a column, a size under the page's own. */
export const SMALL_BUTTON = "h-[30px] px-[11px] text-note"

type Tell = (say: string | null) => void

const SayContext = createContext<Tell>(() => {})

export const ApplicationSayProvider = SayContext.Provider

/**
 * The sentence under the application's name belongs to the section you are in,
 * and each section reads its own data. This is how it hands the sentence up.
 */
export function useApplicationSay(say: string | null) {
  const tell = useContext(SayContext)
  useEffect(() => {
    tell(say)
    return () => tell(null)
  }, [say, tell])
}

/** Marks where the line from the menu arrives. Its middle is the line. */
export function LineEntry({ className, ...props }: ComponentProps<"div">) {
  const ref = useRef<HTMLDivElement>(null)
  useLineEntry(ref)
  return <div ref={ref} aria-hidden="true" data-line-entry className={className} {...props} />
}

const TRACK = {
  /** It happened. */
  done: "h-[5px] bg-line",
  /** Still to come: the track is there, nothing has run on it. */
  ahead: "h-[5px] border-y-[1.5px] border-line",
  /** Quiet, for a stretch that says nothing. */
  rest: "h-[5px] bg-ahead",
  /** Cut: what comes after was not reached. */
  cut: "h-0 border-t-[5px] border-dotted border-ahead",
} as const

export type TrackKind = keyof typeof TRACK

/** A stretch of the line. */
export function Track({ kind = "done", className }: { kind?: TrackKind; className?: string }) {
  return <i aria-hidden="true" className={cn("block", TRACK[kind], className)} />
}

export interface TextTab<T extends string> {
  value: T
  label: string
  count?: number | string
}

/**
 * Words that switch what one column shows. They are pressed buttons, like
 * `Seg`: the page's own tabs are the only tabs.
 */
export function TextTabs<T extends string>({
  options,
  value,
  onValueChange,
  label,
  className,
}: {
  options: readonly TextTab<T>[]
  value: T
  onValueChange: (value: T) => void
  label: string
  className?: string
}) {
  return (
    <div
      role="group"
      aria-label={label}
      className={cn("flex min-w-0 gap-x-5 overflow-x-auto [scrollbar-width:none]", className)}
    >
      {options.map((option) => {
        const on = option.value === value
        return (
          <button
            key={option.value}
            type="button"
            aria-pressed={on}
            onClick={() => onValueChange(option.value)}
            className={cn(
              "relative h-9 flex-none cursor-pointer text-[15px] leading-5 whitespace-nowrap pointer-coarse:h-11",
              "focus-visible:outline-2 focus-visible:-outline-offset-2 focus-visible:outline-ring",
              on
                ? "font-semibold text-foreground after:absolute after:inset-x-0 after:bottom-0.5 after:h-[3px] after:bg-line"
                : "font-medium text-(--text-secondary) hover:text-foreground",
            )}
          >
            {option.label}
            {option.count !== undefined ? (
              <span className="ml-1.5 font-medium text-muted-foreground tabular-nums">
                {option.count}
              </span>
            ) : null}
          </button>
        )
      })}
    </div>
  )
}

/** A row in a column: a name, what is known about it, and what stands at its end. */
export function Row({
  title,
  detail,
  end,
  className,
  children,
}: {
  title: ReactNode
  detail?: ReactNode
  end?: ReactNode
  className?: string
  children?: ReactNode
}) {
  return (
    <div className={cn("flex items-start gap-3 border-b border-rule py-2.5 last:border-b-0", className)}>
      <div className="min-w-0 flex-1">
        <div className="font-cond text-count leading-6 font-semibold break-words">{title}</div>
        {detail ? (
          <div className="text-note leading-[18px] break-words text-(--text-secondary)">{detail}</div>
        ) : null}
        {children}
      </div>
      {end ? <div className="flex flex-none items-center gap-2 pt-0.5">{end}</div> : null}
    </div>
  )
}

/** One quiet sentence where a column has nothing to list. */
export function Nothing({ className, ...props }: ComponentProps<"p">) {
  return (
    <p
      className={cn("py-3 text-(--text-secondary) text-pretty", className)}
      {...props}
    />
  )
}

/** The look of a link inside text or at a column's foot, for a link or a button. */
export const TEXT_LINK =
  "cursor-pointer text-left font-medium text-(--text-link) no-underline hover:underline focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring pointer-coarse:min-h-11 disabled:cursor-not-allowed disabled:opacity-45"

/** "1 object", "3 objects". */
export function counted(count: number, one: string, many = `${one}s`): string {
  return `${count} ${count === 1 ? one : many}`
}

/** A row that opens where it is. */
export function Fold({
  title,
  detail,
  end,
  open,
  children,
}: {
  title: ReactNode
  detail?: ReactNode
  end?: ReactNode
  /** Whether it starts open. */
  open?: boolean
  children: ReactNode
}) {
  return (
    <details open={open} className="group border-b border-rule last:border-b-0">
      <summary className="flex cursor-pointer list-none items-start gap-3 py-2.5 hover:bg-inset pointer-coarse:min-h-11 [&::-webkit-details-marker]:hidden">
        <div className="min-w-0 flex-1">
          <h3 className="font-cond text-[17px] leading-[22px] font-semibold break-words">{title}</h3>
          {detail ? <p className="text-note leading-[18px] break-words text-(--text-secondary)">{detail}</p> : null}
        </div>
        {end ? <span className="flex flex-none items-center pt-0.5">{end}</span> : null}
        <ChevronDown
          aria-hidden="true"
          strokeWidth={1.75}
          className="mt-0.5 size-4 flex-none text-muted-foreground transition-transform group-open:rotate-180 motion-reduce:transition-none"
        />
      </summary>
      <div className="flex min-w-0 flex-col gap-2 pb-4">{children}</div>
    </details>
  )
}

/** Text to read or copy as it is: a payload, a command, a manifest. */
export function CodeBlock({ className, ...props }: ComponentProps<"pre">) {
  return (
    <pre
      className={cn("overflow-auto bg-inset px-3.5 py-3 font-mono text-[12px] leading-[19px] break-all whitespace-pre-wrap", className)}
      {...props}
    />
  )
}

/** A page of its own that slides in from the right, hung on a short piece of line. */
export function Sheet({
  onClose,
  closeLabel,
  station = "done",
  above = false,
  className,
  children,
  ...props
}: {
  onClose: () => void
  closeLabel: string
  station?: StationState
  /** Opens on top of another sheet. */
  above?: boolean
} & ComponentProps<"aside">) {
  return (
    <>
      <div
        aria-hidden="true"
        onClick={onClose}
        className={cn("fixed inset-0 bg-foreground/30", above ? "z-[62]" : "z-[60]")}
      />
      <aside
        role="dialog"
        aria-modal="true"
        tabIndex={-1}
        onKeyDown={(event) => {
          if (event.key !== "Escape") return
          event.stopPropagation()
          onClose()
        }}
        className={cn(
          "fixed inset-y-0 right-0 w-[600px] max-w-full overflow-y-auto bg-background shadow-drawer outline-none",
          above ? "z-[63]" : "z-[61]",
          className,
        )}
        {...props}
      >
        <div className="relative flex min-h-full flex-col pt-11 pr-5 pb-8 pl-14 sm:pr-9 sm:pl-[76px]">
          <i aria-hidden="true" className="absolute inset-y-0 left-[22px] w-[5px] bg-line sm:left-9" />
          <Station
            state={station}
            className="absolute top-[52px] left-[14px] size-[21px] ring-4 ring-background sm:left-7"
          />
          <button
            type="button"
            aria-label={closeLabel}
            onClick={onClose}
            className="absolute top-10 right-3 inline-flex size-9 cursor-pointer items-center justify-center rounded-[4px] hover:bg-inset focus-visible:outline-2 focus-visible:-outline-offset-2 focus-visible:outline-ring sm:right-6 pointer-coarse:size-11"
          >
            <X aria-hidden="true" strokeWidth={1.75} className="size-[18px]" />
          </button>
          {children}
        </div>
      </aside>
    </>
  )
}

/** The name at the top of a sheet. */
export function SheetTitle({ className, ...props }: ComponentProps<"h2">) {
  return (
    <h2
      className={cn("pr-10 font-cond text-[34px] leading-9 font-semibold tracking-[-0.4px] [overflow-wrap:anywhere]", className)}
      {...props}
    />
  )
}

/** A unified diff: what is new stands out, what is gone goes quiet. */
export function DiffLines({ lines, className }: { lines: readonly ParsedDiffLine[]; className?: string }) {
  return (
    <div className={cn("overflow-auto bg-inset py-2 font-mono text-[12.5px] leading-[22px]", className)}>
      {lines.map((line) => (
        <div
          key={line.id}
          className={cn(
            "flex w-max min-w-full gap-3 px-3 whitespace-pre",
            line.kind === "add" && "bg-diff-add-bg font-medium text-diff-add-text",
            line.kind === "delete" && "text-diff-del-text line-through",
            line.kind === "context" && "text-diff-ctx-text",
            (line.kind === "file" || line.kind === "hunk") && "text-muted-foreground",
          )}
        >
          <span aria-hidden="true" className="w-8 flex-none text-right text-diff-gutter tabular-nums select-none">
            {line.newLine ?? line.oldLine ?? ""}
          </span>
          <span>{line.raw}</span>
        </div>
      ))}
    </div>
  )
}

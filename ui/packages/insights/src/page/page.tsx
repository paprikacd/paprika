import { useEffect, useRef, type ComponentProps, type ReactNode, type RefObject } from "react"
import { useHostBridge } from "../platform/host-bridge"
import styles from "./page.module.css"

/**
 * Marks the element the console's line arrives at. Put it on a piece of track whose vertical middle is the line and
 * whose left edge starts the view's drawing. Outside the console nothing arrives, and the track stands by itself.
 */
export function useLineEntry(ref: RefObject<HTMLElement | null>) {
  const { registerLineEntry } = useHostBridge()
  useEffect(() => {
    if (!ref.current || !registerLineEntry) return
    return registerLineEntry(ref.current)
  }, [ref, registerLineEntry])
}

/** The track as a rule across the view: the rest hangs from it. */
export function LineRule({ className = "" }: { className?: string }) {
  const ref = useRef<HTMLDivElement>(null)
  useLineEntry(ref)
  return <div ref={ref} aria-hidden="true" data-line-entry className={`${styles.track} ${className}`} />
}

/**
 * The top of a view: its name, one sentence that says how things stand, and the acts it is about. `say` states the
 * state; it is not a description of the view.
 */
export function PageHead({
  title,
  titleProps,
  say,
  actions,
  line = true,
  className = "",
}: {
  title: ReactNode
  titleProps?: ComponentProps<"h1">
  say?: ReactNode
  actions?: ReactNode
  /** Off for a view whose own drawing takes the line. */
  line?: boolean
  className?: string
}) {
  return (
    <>
      <header data-slot="page-head" className={`${styles.head} ${className}`}>
        <div className={styles.name}>
          <h1 {...titleProps}>{title}</h1>
          {say ? <div className={styles.say}>{say}</div> : null}
        </div>
        {actions ? <div className={styles.actions}>{actions}</div> : null}
      </header>
      {line ? <LineRule /> : null}
    </>
  )
}

/** What hangs from the line. */
export function PageBody({ className = "", ...props }: ComponentProps<"div">) {
  return <div className={`${styles.body} ${className}`} {...props} />
}

/** A plain column of the view: a rule, a heading, and what belongs to it. */
export function Section({
  title,
  meta,
  actions,
  className = "",
  children,
  ...props
}: Omit<ComponentProps<"section">, "title"> & {
  title?: ReactNode
  /** A short fact at the heading's right end. */
  meta?: ReactNode
  actions?: ReactNode
}) {
  return (
    <section data-slot="section" className={`${styles.section} ${className}`} {...props}>
      {title || meta || actions ? (
        <div className={styles.sectionHead}>
          {title ? <h2>{title}</h2> : null}
          {meta ? <span className={styles.meta}>{meta}</span> : null}
          {actions}
        </div>
      ) : null}
      {children}
    </section>
  )
}

/** Names and values, two columns, no rules. */
export function Facts({ items, className = "" }: { items: readonly { label: string; value: ReactNode }[]; className?: string }) {
  return (
    <dl className={`${styles.facts} ${className}`}>
      {items.map((item) => (
        <div key={item.label} style={{ display: "contents" }}>
          <dt>{item.label}</dt>
          <dd>{item.value}</dd>
        </div>
      ))}
    </dl>
  )
}

export type LineStateKind = "empty" | "loading" | "unknown" | "failed"

/** Nothing here, still reading, not known, or failed. The line stops, runs on or breaks accordingly. */
export function LineState({
  kind,
  title,
  children,
  actions,
  entry = false,
  className = "",
}: {
  kind: LineStateKind
  title: ReactNode
  children?: ReactNode
  actions?: ReactNode
  /** On when this is the first thing under the name, so the console's line arrives at it. */
  entry?: boolean
  className?: string
}) {
  const ref = useRef<HTMLDivElement>(null)
  const none = useRef<HTMLDivElement>(null)
  useLineEntry(entry ? ref : none)
  return (
    <div className={`${styles.state} ${className}`} data-kind={kind} role={kind === "failed" ? "alert" : kind === "loading" ? "status" : undefined}>
      <div ref={ref} aria-hidden="true" data-line-entry={entry || undefined} className={styles.stateTrack} />
      <h2>{title}</h2>
      {children ? <p>{children}</p> : null}
      {actions ? <div className={styles.actions}>{actions}</div> : null}
    </div>
  )
}

/** Counted views over one list, such as "All 45" and "Starred 4". */
export function CountedTabs<T extends string>({
  label,
  value,
  options,
  onChange,
}: {
  label: string
  value: T
  options: readonly { value: T; label: string; count?: number }[]
  onChange: (value: T) => void
}) {
  return (
    <div className={styles.tabs} role="group" aria-label={label}>
      {options.map((option) => (
        <button key={option.value} type="button" aria-pressed={option.value === value} onClick={() => onChange(option.value)}>
          {option.label}
          {option.count === undefined ? null : <span>{option.count}</span>}
        </button>
      ))}
    </div>
  )
}

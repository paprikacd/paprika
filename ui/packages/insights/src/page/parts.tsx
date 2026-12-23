import { useState, type ComponentProps, type CSSProperties, type ReactNode } from "react"
import { GammaButton } from "../gamma/button"
import { CountedTabs, Section } from "./page"
import styles from "./parts.module.css"

/** Plain columns side by side, one under the other when there is no room. `widths` is a grid template. */
export function Columns({ widths = "1fr 1fr", className = "", style, ...props }: ComponentProps<"div"> & { widths?: string }) {
  return <div className={`${styles.columns} ${className}`} style={{ "--columns": widths, ...style } as CSSProperties} {...props} />
}

/** A table with hairlines between its rows. It scrolls by itself where it does not fit, never the page. */
export function PlainTable({ label, className = "", children, ...props }: ComponentProps<"table"> & { label: string }) {
  return (
    <div className={styles.tableWrap}>
      <table aria-label={label} className={`${styles.table} ${className}`} {...props}>
        {children}
      </table>
    </div>
  )
}

export type MarkKind = "ok" | "warn" | "fail" | "wait" | "gone" | "live"

/** A state as a shape, a colour and a word together. */
export function StateMark({ kind, className = "", children, ...props }: ComponentProps<"span"> & { kind: MarkKind }) {
  return (
    <span className={`${styles.mark} ${className}`} data-kind={kind} {...props}>
      <i aria-hidden="true" />
      <span>{children}</span>
    </span>
  )
}

/** A few short choices of which one holds. */
export function Segments<T extends string>({
  label,
  value,
  options,
  onChange,
}: {
  label: string
  value: T
  options: readonly { value: T; label: string }[]
  onChange: (value: T) => void
}) {
  return (
    <div className={styles.segments} role="group" aria-label={label}>
      {options.map((option) => (
        <button key={option.value} type="button" aria-pressed={option.value === value} onClick={() => onChange(option.value)}>
          {option.label}
        </button>
      ))}
    </div>
  )
}

/** A named form control. Controls inside take the plain field look. */
export function Field({ label, hint, wide, children }: { label: ReactNode; hint?: ReactNode; wide?: boolean; children: ReactNode }) {
  return (
    <label className={styles.field} data-wide={wide || undefined}>
      <span>{label}</span>
      {children}
      {hint ? <small>{hint}</small> : null}
    </label>
  )
}

export function Fields({ className = "", ...props }: ComponentProps<"div">) {
  return <div className={`${styles.fields} ${className}`} {...props} />
}

/** Says that what follows is made up. It stays on screen for as long as an example does. */
export function MadeUp({ children, onClose }: { children: ReactNode; onClose?: () => void }) {
  return (
    <div className={styles.madeUp} role="note">
      <p>
        <b>This is an example.</b> {children}
      </p>
      {onClose ? <GammaButton onClick={onClose}>Close the example</GammaButton> : null}
    </div>
  )
}

export interface TabbedPart {
  id: string
  label: string
  count?: number
  content: ReactNode
}

/** A column that holds several short parts, one at a time. */
export function TabbedSection({ label, tabs, className = "" }: { label: string; tabs: readonly TabbedPart[]; className?: string }) {
  const [chosen, setChosen] = useState(tabs[0]?.id)
  const shown = tabs.find((tab) => tab.id === chosen) ?? tabs[0]
  return (
    <Section aria-label={label} className={className}>
      <div className={styles.partTabs}>
        <CountedTabs label={label} value={shown?.id ?? ""} options={tabs.map(({ id, label: text, count }) => ({ value: id, label: text, count }))} onChange={setChosen} />
      </div>
      {shown?.content}
    </Section>
  )
}

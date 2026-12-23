import type { ComponentProps, ReactNode } from "react"
import { Search } from "lucide-react"
import styles from "./controls.module.css"

export interface SegOption<T extends string> {
  value: T
  label: string
  count?: number
  disabled?: boolean
  title?: string
}

/** A short set of choices, one of them on. */
export function Seg<T extends string>({
  label,
  value,
  options,
  onChange,
  disabled = false,
  className = "",
}: {
  label: string
  value: T
  options: readonly SegOption<T>[]
  onChange: (value: T) => void
  disabled?: boolean
  className?: string
}) {
  return (
    <div className={`${styles.seg} ${className}`} role="group" aria-label={label}>
      {options.map((option) => (
        <button
          key={option.value}
          type="button"
          aria-pressed={option.value === value}
          disabled={disabled || option.disabled}
          title={option.title}
          onClick={() => onChange(option.value)}
        >
          {option.label}
          {option.count === undefined ? null : <span>{option.count}</span>}
        </button>
      ))}
    </div>
  )
}

export type MarkKind = "ok" | "info" | "warning" | "critical" | "unknown" | "none"

/** A state as a shape, a colour and a word. "none" is the word alone, set where the others' words start. */
export function Mark({ kind, className = "", children }: { kind: MarkKind; className?: string; children: ReactNode }) {
  return (
    <span className={`${styles.mark} ${className}`} data-kind={kind}>
      <i aria-hidden="true" />
      {children}
    </span>
  )
}

/** One line to type in, with the search glass in front. `label` is its accessible name. */
export function SearchField({
  label,
  className = "",
  ...input
}: Omit<ComponentProps<"input">, "className"> & { label: string; className?: string }) {
  return (
    <label className={`${styles.search} ${className}`}>
      <Search size={16} aria-hidden="true" />
      <input type="search" spellCheck={false} aria-label={label} {...input} />
    </label>
  )
}

/** A labelled control in a form; children is one control that carries its own accessible name. */
export function FormField({ label, wide = false, children }: { label: string; wide?: boolean; children: ReactNode }) {
  return (
    <div className={styles.field} data-wide={wide || undefined}>
      <span aria-hidden="true">{label}</span>
      {children}
    </div>
  )
}

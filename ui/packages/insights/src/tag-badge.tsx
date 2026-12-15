"use client"

import { getTagTone, normalizeTagName } from "./tag-palette"
import styles from "./tag-badge.module.css"

export interface TagBadgeProps {
  tag: string
  /** Optional prefix such as `#` (defaults to `#`). Pass `""` for plain labels. */
  prefix?: string
  /** Optional numeric count displayed alongside the tag (e.g. filter chips). */
  count?: number
  size?: "xs" | "sm" | "md"
  showDot?: boolean
  active?: boolean
  onClick?: () => void
  title?: string
  className?: string
}

/**
 * Consistently colors tags with deterministic pastel hues from the Paprika & Gamma design system.
 * Renders as a native `<button>` when `onClick` is supplied, or a `<span>` otherwise.
 */
export function TagBadge({
  tag,
  prefix = "#",
  count,
  size = "sm",
  showDot = false,
  active = false,
  onClick,
  title,
  className,
}: TagBadgeProps) {
  const tone = getTagTone(tag)
  const clean = normalizeTagName(tag) || tag.trim()
  const display = `${prefix}${clean}`
  const cls = className ? `${styles.tag} ${className}` : styles.tag

  const content = (
    <>
      {showDot && <span className={styles.dot} aria-hidden="true" />}
      <span className={styles.label}>{display}</span>
      {count !== undefined && <span className={styles.count}>({count})</span>}
    </>
  )

  if (onClick) {
    return (
      <button
        type="button"
        className={cls}
        data-tag-tone={tone}
        data-size={size}
        data-active={active || undefined}
        aria-pressed={active}
        title={title ?? `Filter by ${display}`}
        onClick={onClick}
      >
        {content}
      </button>
    )
  }

  return (
    <span
      className={cls}
      data-tag-tone={tone}
      data-size={size}
      data-active={active || undefined}
      title={title ?? display}
    >
      {content}
    </span>
  )
}

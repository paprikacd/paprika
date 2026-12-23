import { useSyncExternalStore } from "react"

import type { StatusTone } from "@/lib/status-tone"

/**
 * The console's colours for a canvas, which cannot read classes or custom
 * properties by itself. They are read from the page's own tokens at the moment
 * of drawing, so a canvas follows the theme like everything around it.
 */
export interface CanvasPalette {
  tones: Record<StatusTone, { text: string; line: string; fill: string }>
  inset: string
  ink: string
  muted: string
  rule: string
  selected: string
  /** The font stack the page is set in, for `context.font`. */
  sans: string
}

const TONES: readonly StatusTone[] = [
  "healthy",
  "progressing",
  "degraded",
  "failed",
  "missing",
  "unknown",
  "pending",
]

export function readCanvasPalette(element: Element): CanvasPalette {
  const styles = getComputedStyle(element)
  const token = (name: string) => styles.getPropertyValue(name).trim()
  return {
    tones: Object.fromEntries(
      TONES.map((tone) => [
        tone,
        {
          text: token(`--status-${tone}-text`),
          line: token(`--status-${tone}-line`),
          fill: token(`--status-${tone}-fill`),
        },
      ]),
    ) as CanvasPalette["tones"],
    inset: token("--surface-inset"),
    ink: token("--foreground"),
    muted: token("--text-secondary"),
    rule: token("--rule-strong"),
    selected: token("--ring"),
    sans: styles.fontFamily || "sans-serif",
  }
}

/** Changes when the theme does, so that a canvas knows to draw again. */
export function useThemeName(): string {
  return useSyncExternalStore(subscribe, read, () => "")
}

function subscribe(onChange: () => void): () => void {
  const observer = new MutationObserver(onChange)
  observer.observe(document.documentElement, {
    attributes: true,
    attributeFilter: ["data-theme"],
  })
  return () => observer.disconnect()
}

function read(): string {
  return document.documentElement.dataset.theme ?? ""
}

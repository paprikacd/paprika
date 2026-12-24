/** @jsxRuntime automatic */
"use client"

import type { ReactNode } from "react"
import { seriesHex, type SeriesPaletteName } from "../series-palette"

export { STYLE_LOOKS, type ChartLook } from "./style-looks"
export {
  createSeededRng, pickDifferent, randomBarStyle, randomPieStyle, randomSeriesStyle, randomStatStyle,
  CURVES, GRID_STYLES, CELL_SIZES,
} from "./random-style"

/** Share the Chart Browser's controls without requiring its CSS, icons or dashboard store. */
export function StyleActions({ onRandomise, onReset, shuffleIcon, resetIcon, randomClassName, resetClassName, children }: {
  onRandomise: () => void
  onReset?: () => void
  shuffleIcon?: ReactNode
  resetIcon?: ReactNode
  randomClassName?: string
  resetClassName?: string
  children?: ReactNode
}) {
  return (
    <>
      <button type="button" className={randomClassName} data-testid="randomise-style" onClick={onRandomise}>
        {shuffleIcon}Randomise style
      </button>
      {children}
      {onReset && (
        <button type="button" className={resetClassName} data-testid="reset-style" onClick={onReset}>
          {resetIcon}Reset
        </button>
      )}
    </>
  )
}

type Look = {
  id: string
  label: string
  summary?: string
  patch: { palette?: SeriesPaletteName | null }
}

export function StylePresets<T extends Look>({
  looks, active, onSelect, preview, className, buttonClassName, swatchClassName, children,
}: {
  looks: readonly T[]
  active?: string
  onSelect: (look: T) => void
  preview?: (look: T) => ReactNode
  className?: string
  buttonClassName?: string
  swatchClassName?: string
  children?: ReactNode
}) {
  return (
    <div className={className} role="group" aria-label="Style presets">
      {children}
      {looks.map(look => (
        <button type="button" key={look.id} className={buttonClassName} title={look.summary}
          aria-pressed={active === look.id} data-active={active === look.id ? "true" : undefined}
          onClick={() => onSelect(look)}>
          {preview ? preview(look) : (
            <span className={swatchClassName} aria-hidden="true">
              {[0, 1, 2].map(slot => (
                <i key={slot} style={{ background: seriesHex(slot, "light", look.patch.palette ?? "paprika") }} />
              ))}
            </span>
          )}
          {look.label}
        </button>
      ))}
    </div>
  )
}

export function StyleSegment<T extends string>({ label, className, options, value, onChange, children }: {
  label: string
  className?: string
  options: readonly T[]
  value: T
  onChange: (value: T) => void
  children: (value: T) => ReactNode
}) {
  return (
    <span className={className} role="group" aria-label={label}>
      {options.map(option => (
        <button type="button" key={option} aria-pressed={option === value} onClick={() => onChange(option)}>
          {children(option)}
        </button>
      ))}
    </span>
  )
}

import { NO_DATA } from "../benign-states";
import type { CSSProperties, ReactNode } from "react"
import { z } from "zod"
import { formatMetricDetails } from "../chart-data"
import { formatBounds, formatMetric, recordNumberText, valueCellText } from "../units"
import { thresholdForValue } from "../chart-renderers"
import { statusHex, statusLevels, statusToken, thresholdInk, thresholdPaint } from "../status"
import { StatusChip } from "../status-chip"
import { contrastRatio, readableTextColor } from "../appearance"
import { seriesHex } from "../series-palette"
import { thresholdSchema, type RecordFrame, type Threshold } from "../schema"
import { StatSparkline, MAX_SPARKLINE_POINTS } from "../stat-sparkline"
import {
  basicBarColors,
  buildGradientBarBackground,
  interpolateGradientColor,
  lcdSegmentColor,
} from "../bar-gauge-math"
import styles from "./records.module.css"

/** A mapping names a status, a hex hue override, or both. Hex-only mappings render as before; a status renders as a glyph chip. */
const mappingSchema = z.strictObject({
  value: z.string().min(1).max(128),
  status: z.enum(statusLevels).optional(),
  color: z.string().regex(/^#[\da-fA-F]{6}$/).optional(),
}).refine(mapping => mapping.status !== undefined || mapping.color !== undefined, "Name a status or a hex colour")

const cellStyle = z.strictObject({
  column: z.string().min(1).max(128),
  display: z.enum(["bar", "bar-segments", "color-text", "color-background", "sparkline", "status-badge"]),
  barColorMode: z.enum(["gradient", "value"]).optional(),
  thresholdColumn: z.string().min(1).max(128).optional(),
  mappings: z.array(mappingSchema).max(16).optional(),
  min: z.number().finite().optional(),
  max: z.number().finite().optional(),
  unit: z.string().max(24).optional(),
  segments: z.number().int().min(4).max(60).optional(),
  /** This column's own bands. They replace the widget's Value thresholds for this column only. */
  thresholds: z.array(thresholdSchema).min(1).max(12).optional(),
}).superRefine((style, context) => {
  const bar = style.display === "bar" || style.display === "bar-segments"
  if (bar &&
    (style.min === undefined || style.max === undefined || style.min >= style.max))
    context.addIssue({ code: "custom", message: "Bar cells need an explicit minimum below their maximum" })
  if (!bar && (style.min !== undefined || style.max !== undefined))
    context.addIssue({ code: "custom", message: "Only bar cells use a numeric scale" })
  if (style.display !== "bar-segments" && style.segments !== undefined)
    context.addIssue({ code: "custom", message: "Only segmented gauges use a segment count" })
  if (!bar && style.barColorMode !== undefined)
    context.addIssue({ code: "custom", message: "Only gauges use a bar color mode" })
  if (style.display !== "sparkline" && style.thresholdColumn !== undefined)
    context.addIssue({ code: "custom", message: "Only history sparklines use a threshold column" })
  if (style.thresholds !== undefined && (style.display === "status-badge" || style.display === "sparkline" && style.thresholdColumn === undefined))
    context.addIssue({ code: "custom", message: "Only colour cells and history sparklines with a threshold column use their own thresholds" })
  style.thresholds?.forEach((threshold, index, thresholds) => {
    if (index && threshold.value <= thresholds[index - 1].value)
      context.addIssue({ code: "custom", path: ["thresholds", index, "value"], message: "Threshold values must be strictly increasing" })
  })
  if (style.display !== "status-badge" && style.mappings !== undefined)
    context.addIssue({ code: "custom", message: "Only status badges use value mappings" })
  if (style.display === "status-badge" && style.unit !== undefined)
    context.addIssue({ code: "custom", message: "Status badges do not use a unit" })
  if (style.mappings && new Set(style.mappings.map(mapping => mapping.value)).size !== style.mappings.length)
    context.addIssue({ code: "custom", message: "Each status value can have only one mapping" })
})

export const tableCellStylesSchema = z.array(cellStyle).max(16).superRefine((entries, context) => {
  const columns = new Set<string>()
  entries.forEach((entry, index) => {
    if (columns.has(entry.column)) context.addIssue({ code: "custom", path: [index, "column"], message: "Style each column once" })
    columns.add(entry.column)
  })
})
export type TableCellStyle = z.infer<typeof cellStyle>

/** A column's own thresholds replace the widget's set for that column only; a column without its own set keeps the widget's. */
export function resolveColumnThresholds(style: Pick<TableCellStyle, "thresholds"> | undefined, widgetThresholds: readonly Threshold[] | undefined) {
  return style?.thresholds ?? widgetThresholds
}

// Match the scoped Gamma panel and series tokens (guarded by the palette test). The ink slot is the default record colour.
const tableThemes = {
  light: { background: "#f7f7f5", color: seriesHex(0, "light") },
  dark: { background: "#0f1115", color: seriesHex(0, "dark") },
}

/** Retain an authored hue, changing only its rendered text tone when needed. */
export function tableTextColor(color: string, background: string) {
  if (contrastRatio(color, background) >= 4.5) return color
  const target = contrastRatio("#000000", background) > contrastRatio("#ffffff", background) ? 0 : 255
  const channels = [1, 3, 5].map(offset => Number.parseInt(color.slice(offset, offset + 2), 16))
  const mix = (amount: number) => `#${channels.map(channel => Math.round(channel + (target - channel) * amount).toString(16).padStart(2, "0")).join("")}`
  let low = 0, high = 1
  // Test rounded channel values, so the returned CSS color itself meets WCAG.
  for (let step = 0; step < 16; step++) {
    const middle = (low + high) / 2
    if (contrastRatio(mix(middle), background) >= 4.5) high = middle
    else low = middle
  }
  return mix(high)
}

/** One small palette per table/theme, rather than observing each rendered cell. */
export function tableTextPalette(theme: "light" | "dark", background?: string, thresholds?: readonly Threshold[], color?: string) {
  const surface = background ?? tableThemes[theme].background
  const colors = new Map<string, string>()
  for (const threshold of thresholds ?? []) {
    const paint = thresholdPaint(threshold)
    if (paint === undefined) continue
    // A hex override keeps its contrast-adjusted hue. A status uses its text token on the theme surface. On a widget
    // background the concrete token hex is adjusted instead, as hex text is, so the result meets 4.5:1 there.
    if (threshold.color !== undefined) colors.set(paint, tableTextColor(threshold.color, surface))
    else if (background === undefined) colors.set(paint, statusToken(threshold.status!, "-text"))
    else colors.set(paint, tableTextColor(statusHex(theme, threshold.status!, "-text"), surface))
  }
  colors.set(color ?? "var(--gamma-chart-1)", tableTextColor(color ?? tableThemes[theme].color, surface))
  return colors
}

function positionOnScale(value: number, min: number, max: number) {
  const width = max - min
  // Opposite finite extremes can overflow their span. Normalize only that
  // case so ordinary narrow domains retain their full relative precision.
  const scale = Math.max(Math.abs(min), Math.abs(max))
  const position = Number.isFinite(width) ? (value - min) / width : (value / scale - min / scale) / (max / scale - min / scale)
  return Math.max(0, Math.min(1, position))
}

/** Explicit scales are stable across filtering, sorting and paging. Zero is the
 * baseline when it is inside the domain; otherwise use its nearest bound. */
export function tableBarGeometry(value: number, min: number, max: number) {
  const fraction = (point: number) => positionOnScale(point, min, max)
  const baseline = fraction(0)
  const end = fraction(value)
  return { baseline, start: Math.min(baseline, end), end: Math.max(baseline, end), outside: value < min || value > max }
}

/**
 * A threshold band is a solid fill, as a hex band always was, and carries its on-fill ink. Other colours keep the
 * 18 % tint. Exported so the decision is testable where the DOM cannot show a var() background.
 */
export function colorBackgroundFill(fill: string, banded: boolean) {
  return banded || /^#[\da-f]{6}$/i.test(fill) ? fill : `color-mix(in srgb, ${fill} 18%, var(--widget-background, var(--gamma-bg)))`
}

function paintOf(threshold: Threshold) {
  return thresholdPaint(threshold) ?? "var(--gamma-muted)"
}

function barGradient(min: number, max: number, thresholds: readonly Threshold[] | undefined, color: string) {
  if (!thresholds?.length) return color
  let previous = paintOf(thresholdForValue(min, thresholds)!)
  const stops = [`${previous} 0%`]
  for (const threshold of thresholds) {
    if (threshold.value > min && threshold.value < max) {
      const stop = positionOnScale(threshold.value, min, max) * 100
      stops.push(`${previous} ${stop}%`, `${paintOf(threshold)} ${stop}%`)
      previous = paintOf(threshold)
    }
  }
  stops.push(`${previous} 100%`)
  return `linear-gradient(90deg, ${stops.join(", ")})`
}

export function tableCellStyleError(frame: RecordFrame, cellStyles: TableCellStyle[]) {
  for (const style of cellStyles) {
    const column = frame.columns.find(entry => entry.key === style.column)
    if (!column) return `The query result has no “${style.column}” column for its cell style.`
    if (style.display === "status-badge" && column.type !== "string") return `Status badge styling requires a string column; “${style.column}” is ${column.type}.`
    if (style.display === "sparkline" && column.type !== "string") return `Sparkline styling requires a string column; “${style.column}” is ${column.type}.`
    if (style.thresholdColumn) {
      const thresholdColumn = frame.columns.find(entry => entry.key === style.thresholdColumn)
      if (!thresholdColumn) return `The query result has no “${style.thresholdColumn}” threshold column for its sparkline.`
      if (thresholdColumn.type !== "number") return `Sparkline threshold coloring requires a numeric column; “${style.thresholdColumn}” is ${thresholdColumn.type}.`
    }
    if (style.display !== "sparkline" && style.display !== "status-badge" && column.type !== "number") return `Cell styling requires a numeric column; “${style.column}” is ${column.type}.`
  }
}

const historySchema = z.array(z.strictObject({
  timestamp: z.iso.datetime({ offset: true }),
  value: z.number().finite().min(-Number.MAX_SAFE_INTEGER).max(Number.MAX_SAFE_INTEGER).nullable(),
})).max(MAX_SPARKLINE_POINTS)

/** Record frames remain scalar-only. History is an explicitly configured JSON
 * string, not an inferred trend or a second query. Ordering must be deliberate
 * so duplicate timestamps cannot silently manufacture a line. */
export function parseRecordHistory(value: unknown) {
  if (value === null || value === "") return { state: "empty" as const }
  if (typeof value !== "string" || value.length > 16 * 1024) return { state: "invalid" as const }
  try {
    const history = historySchema.parse(JSON.parse(value))
    const points = history.map(point => ({ timestamp: Date.parse(point.timestamp), value: point.value }))
    if (points.some((point, index) => !Number.isFinite(point.timestamp) || index > 0 && point.timestamp <= points[index - 1].timestamp)) return { state: "invalid" as const }
    return points.length ? { state: "valid" as const, points } : { state: "empty" as const }
  } catch {
    return { state: "invalid" as const }
  }
}


function RecordHistoryCell({ value, column, color, decimals, unit: authoredUnit, colorMeaning, nativeTitle, sparklineStyle }: {
  value: unknown, column: RecordFrame["columns"][number], color?: string, decimals?: number, unit?: string, colorMeaning?: string, nativeTitle: boolean, sparklineStyle?: "line" | "area" | "smooth-area",
}) {
  const history = parseRecordHistory(value)
  if (history.state !== "valid") return <span className={styles.cellHistoryState} data-cell-display="sparkline" data-history-state={history.state} title={nativeTitle && history.state === "invalid" ? "History must be an ordered JSON array of timestamped numeric or null observations." : undefined}>{history.state === "invalid" ? "Invalid history" : "No history"}</span>
  const name = column.label ?? column.key, unit = authoredUnit ?? (column.unit === "percent" ? "%" : column.unit ?? "")
  const latest = history.points[history.points.length - 1]
  return <span className={styles.cellHistory} data-cell-display="sparkline" data-history-state="valid" data-sparkline-style={sparklineStyle ?? "smooth-area"} title={nativeTitle ? colorMeaning : undefined}>
    <span className={styles.cellHistoryPlot}><StatSparkline placement="inline" sparklineStyle={sparklineStyle ?? "smooth-area"} series={{ name, labels: {}, points: history.points }} name={name} unit={unit} decimals={decimals} color={color ?? "var(--gamma-chart-1)"} latestLabel="Latest valid sample in history" /></span>
    <span className={styles.cellHistoryReading}>{latest.value === null ? NO_DATA : valueCellText(latest.value, unit, decimals)}</span>
    {colorMeaning && <span className={styles.cellHistoryMeaning} data-history-color-meaning>{colorMeaning}</span>}
  </span>
}

/** Infers a semantic status level from common operational strings when explicit mappings are not supplied. */
function inferStatusLevel(text: string): "ok" | "warning" | "critical" | "info" | undefined {
  const lower = text.toLowerCase()
  if (/(crit|fail|error|down|breach|block|trig|outage|severe|high|unhealthy)/.test(lower)) return "critical"
  if (/(warn|degrad|delay|stale|pend|retry|elevat|medium|watch|slow|throttle)/.test(lower)) return "warning"
  if (/(ok|health|pass|ready|up|active|normal|allow|resolv|low|success|complet|good|operat)/.test(lower)) return "ok"
  if (/(info|sync|run|deploy|note)/.test(lower)) return "info"
  return undefined
}

/** A column's formatters: `text` formats one cell on its own unit step; `bound` formats a scale bound on the column's scale. */
export type ColumnFormat = { text: (value: number) => string; bound: (value: number) => string }

export function StyledRecordCell({
  value,
  formatted,
  format,
  column,
  style,
  thresholds,
  color,
  textColors,
  decimals,
  thresholdValue,
  nativeTitle = true,
  sparklineStyle,
  gaugeMode,
  statusStyle,
}: {
  value: unknown
  formatted: ReactNode
  /** The column's scale, so the label and the scale bounds read in the same unit as the visible reading. */
  format?: ColumnFormat
  column: RecordFrame["columns"][number]
  style: TableCellStyle
  thresholds?: readonly Threshold[]
  color?: string
  textColors: ReadonlyMap<string, string>
  decimals?: number
  thresholdValue?: unknown
  nativeTitle?: boolean
  sparklineStyle?: "line" | "area" | "smooth-area"
  gaugeMode?: "basic" | "gradient" | "lcd" | "segments"
  statusStyle?: "pill" | "solid" | "dot" | "subtle"
}) {
  if (style.display === "status-badge") {
    const missing = value === null || value === undefined || value === ""
    const mapping = typeof value === "string" ? style.mappings?.find(entry => entry.value === value) : undefined
    const displayed = typeof value === "number" ? formatMetricDetails(value, "", decimals) : String(value)
    const inferred = !missing && !mapping ? inferStatusLevel(displayed) : undefined
    const effectiveStatus = mapping?.status ?? inferred
    // Honor custom threshold color for matching status level if configured on widget
    const thresholdOverride = effectiveStatus && thresholds?.length
      ? thresholds.find(t => t.status === effectiveStatus && t.color)?.color
      : undefined
    const effectiveColor = thresholdOverride ?? mapping?.color ?? (effectiveStatus ? statusToken(effectiveStatus) : undefined)
    const activeStatusStyle = statusStyle ?? "pill"

    if (!missing && effectiveColor && activeStatusStyle === "solid") {
      // A hex override is measured; a status mark takes its on-fill token, which reaches 4.5:1 on that mark in each theme.
      const solidInk = thresholdInk(/^#[\da-f]{6}$/i.test(effectiveColor) ? { color: effectiveColor } : { status: effectiveStatus })
      return <span className={styles.statusSolidBadge} data-cell-display="status-badge" data-status-style="solid" data-status-state="mapped"
        title={nativeTitle ? `${column.label ?? column.key}: ${displayed}` : undefined}
        style={{ background: effectiveColor, color: solidInk }}>
        {displayed}
      </span>
    }
    if (!missing && effectiveColor && activeStatusStyle === "subtle") {
      return <span className={styles.statusSubtleBadge} data-cell-display="status-badge" data-status-style="subtle" data-status-state="mapped"
        title={nativeTitle ? `${column.label ?? column.key}: ${displayed}` : undefined}
        style={{ "--badge-color": effectiveColor } as CSSProperties}>
        <span className={styles.statusDot} aria-hidden="true" style={{ backgroundColor: effectiveColor }} />
        <span>{displayed}</span>
      </span>
    }
    if (!missing && activeStatusStyle === "dot") {
      return <span className={styles.statusDotBadge} data-cell-display="status-badge" data-status-style="dot" data-status-state={effectiveColor ? "mapped" : "unmapped"}
        title={nativeTitle ? `${column.label ?? column.key}: ${displayed}` : undefined}>
        <span className={styles.statusDot} aria-hidden="true" style={effectiveColor ? { backgroundColor: effectiveColor } : undefined} />
        <span style={effectiveColor ? { color: effectiveColor, fontWeight: 600 } : undefined}>{displayed}</span>
      </span>
    }
    if (effectiveStatus && (mapping?.status || thresholdOverride)) {
      return <span className={styles.statusChipCell} data-cell-display="status-badge" data-status-style={activeStatusStyle} data-status-state="mapped"
        title={nativeTitle ? `${column.label ?? column.key}: ${displayed}` : undefined}>
        <StatusChip status={effectiveStatus} color={thresholdOverride ?? mapping?.color} label={displayed} />
      </span>
    }
    return <span className={styles.statusBadge} data-cell-display="status-badge" data-status-style={activeStatusStyle} data-status-state={missing ? "missing" : effectiveColor ? "mapped" : "unmapped"}
      title={nativeTitle ? `${column.label ?? column.key}: ${missing ? NO_DATA : displayed}` : undefined}>
      <span className={styles.statusDot} aria-hidden="true" style={effectiveColor ? { backgroundColor: effectiveColor } : undefined} />
      <span>{missing ? NO_DATA : formatted}</span>
    </span>
  }
  if (style.display === "sparkline") {
    const sourceValue = typeof thresholdValue === "number" && Number.isFinite(thresholdValue) ? thresholdValue : undefined
    const threshold = sourceValue === undefined ? undefined : thresholdForValue(sourceValue, thresholds)
    const shownSource = sourceValue === undefined ? "" : formatMetric(sourceValue, "", false, decimals)
    const colorMeaning = style.thresholdColumn ? sourceValue === undefined
      ? `Color by ${style.thresholdColumn}: no data`
      : threshold ? `Color by ${style.thresholdColumn}: ${shownSource}${threshold.label ? ` · ${threshold.label}` : ""}`
        : `Color by ${style.thresholdColumn}: ${shownSource} · no thresholds configured`
      : undefined
    return <RecordHistoryCell
      value={value}
      column={column}
      color={style.thresholdColumn ? thresholdPaint(threshold) ?? color ?? "var(--gamma-muted)" : color}
      decimals={decimals}
      unit={style.unit}
      colorMeaning={colorMeaning}
      nativeTitle={nativeTitle}
      sparklineStyle={sparklineStyle}
    />
  }
  const finite = typeof value === "number" && Number.isFinite(value)
  const unit = style.unit ?? (column.unit === "percent" ? "%" : column.unit ?? "")
  const threshold = finite ? thresholdForValue(value, thresholds) : undefined
  const fill = thresholdPaint(threshold) ?? color ?? "var(--gamma-chart-1)"
  const isBar = style.display === "bar" || style.display === "bar-segments"
  const geometry = finite && isBar ? tableBarGeometry(value, style.min!, style.max!) : undefined
  const shown = finite && style.unit !== undefined ? (unit ? valueCellText(value, unit, decimals) : recordNumberText(value, unit, column.key, decimals)) : formatted
  const exact = !finite ? NO_DATA : typeof shown === "string" ? shown : formatMetricDetails(value, unit, decimals)
  const [lowerText, upperText] = !isBar ? [] : format && style.unit === undefined
    ? [format.bound(style.min!), format.bound(style.max!)]
    : formatBounds([style.min!, style.max!], unit, decimals)
  const scale = isBar ? ` · Scale ${lowerText} to ${upperText}${geometry?.outside ? " · Outside scale" : ""}` : ""
  const label = `${column.label ?? column.key}: ${exact}${threshold?.label ? ` · ${threshold.label}` : ""}${scale}`
  const background = finite && style.display === "color-background" ? colorBackgroundFill(fill, threshold !== undefined) : undefined
  const foreground = finite && style.display === "color-text" ? textColors.get(fill)
    : background && /^#[\da-f]{6}$/i.test(background) ? readableTextColor(background)
      : background && threshold ? thresholdInk(threshold) : undefined

  const effectiveGaugeMode: "basic" | "gradient" | "lcd" | "segments" = gaugeMode
    ?? (style.display === "bar-segments" ? "segments" : style.barColorMode === "gradient" ? "gradient" : "basic")
  const barFraction = geometry ? geometry.end : 0
  const basicColors = basicBarColors(fill)
  const gradientBg = buildGradientBarBackground(thresholds)
  const gradientText = finite ? interpolateGradientColor(barFraction, thresholds) : undefined
  const lcdSegments = style.segments ?? 18
  const litSegments = geometry ? Math.round((geometry.end - geometry.start) * lcdSegments) : 0
  const startSegment = geometry ? Math.floor(geometry.start * lcdSegments) : 0

  const readingColor = isBar && finite
    ? effectiveGaugeMode === "gradient"
      ? gradientText
      : fill
    : undefined

  return <span className={styles.visualCell} data-cell-display={style.display} data-gauge-mode={isBar ? effectiveGaugeMode : undefined} data-cell-missing={!finite || undefined}
    role="img" aria-label={label} title={nativeTitle ? label : undefined}
    style={{ "--cell-color": fill, background, color: foreground } as CSSProperties}>
    {isBar && effectiveGaugeMode === "lcd" ? (
      <span className={styles.cellLcdTrack} aria-hidden="true">
        {Array.from({ length: lcdSegments }, (_, segIndex) => {
          const segColor = lcdSegmentColor(segIndex, lcdSegments, style.min!, style.max!, thresholds, fill, thresholdForValue)
          const active = geometry ? segIndex >= startSegment && segIndex < startSegment + Math.max(litSegments, 1) : false
          return <span key={segIndex} className={styles.cellLcdSeg} style={{
            background: active ? segColor : undefined,
            boxShadow: active ? `0 0 4px color-mix(in srgb, ${segColor} 45%, transparent)` : undefined,
            opacity: active ? 1 : 0.14,
          }} />
        })}
      </span>
    ) : isBar && effectiveGaugeMode === "basic" ? (
      <span className={styles.cellBar} data-bar-style="basic" aria-hidden="true">
        {geometry && <>
          <span className={styles.cellBarBasicFill} data-bar-start={geometry.start} data-bar-end={geometry.end}
            style={{
              left: `${geometry.start * 100}%`,
              width: `${Math.max((geometry.end - geometry.start) * 100, 2.5)}%`,
              background: basicColors.fill,
              borderRightColor: value !== null && typeof value === "number" && value < 0 ? "transparent" : basicColors.edge,
              borderLeftColor: value !== null && typeof value === "number" && value < 0 ? basicColors.edge : "transparent",
            }} />
          {geometry.baseline > 0 && geometry.baseline < 1 && <span className={styles.cellBarZero} style={{ left: `${geometry.baseline * 100}%` }} />}
        </>}
      </span>
    ) : isBar ? (
      <span className={styles.cellBar} aria-hidden="true" data-bar-style={effectiveGaugeMode} data-segmented={effectiveGaugeMode === "segments" || undefined} style={{ "--cell-segments": style.segments ?? 20 } as CSSProperties}>
        {geometry && <>
          <span className={styles.cellBarFill} data-bar-start={geometry.start} data-bar-end={geometry.end}
            style={{
              background: effectiveGaugeMode === "gradient" ? gradientBg : (style.barColorMode === "value" ? fill : barGradient(style.min!, style.max!, thresholds, fill)),
              clipPath: `inset(0 ${(1 - geometry.end) * 100}% 0 ${geometry.start * 100}%)`,
            }} />
          {geometry.baseline > 0 && geometry.baseline < 1 && <span className={styles.cellBarZero} style={{ left: `${geometry.baseline * 100}%` }} />}
        </>}
      </span>
    ) : null}
    <span className={styles.cellReading} style={readingColor ? { color: readingColor, fontWeight: 650 } : undefined} aria-hidden="true">
      {shown}{geometry?.outside && <span className={styles.cellOverflow}>{(value as number) < style.min! ? " ↙" : " ↗"}</span>}
    </span>
  </span>
}


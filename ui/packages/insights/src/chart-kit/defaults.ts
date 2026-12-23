/**
 * How a mark is drawn when its widget does not say. Every one of these gives way to the widget's own option (lineWidth,
 * barRadius, barGap, fillOpacity). The native renderer keeps the same values in internal/insights/render/defaults.go.
 */
export const MARKS = {
  /** The line the chart is about: the ink one, or the first when no series is ink. */
  leadLine: 2.5,
  /** Every other line. */
  line: 1.75,
  /** A line in a small picture: a sparkline, one panel of many. */
  smallLine: 1.75,
  barRadius: 0,
  barGap: 0.2,
  /** Axis text, in pixels. */
  axisText: 12,
} as const

/** Which series carries the weight. It is the one drawn in ink (slot 0), so weight and colour say the same thing. */
export function leadSeriesIndex(colors: readonly { slot?: number }[]): number {
  return Math.max(0, colors.findIndex(color => color.slot === 0))
}

export function seriesLineWidth(index: number, lead: number, authored?: number): number {
  return authored ?? (index === lead ? MARKS.leadLine : MARKS.line)
}

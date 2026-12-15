import { area, curveLinear, curveMonotoneX, curveStepAfter, line } from "d3-shape"

/** Shared interpolation for SVG paths, stat trends and the Chart Browser's time series. */
export const seriesCurves = { linear: curveLinear, monotone: curveMonotoneX, step: curveStepAfter }
export type SeriesCurve = keyof typeof seriesCurves

/** A single observed run in pixel coordinates. Start a new path after each missing value. */
export function seriesPath(points: ReadonlyArray<{ x: number; y: number }>, curve: SeriesCurve) {
  return line<{ x: number; y: number }>()
    .curve(seriesCurves[curve])
    .x(point => point.x)
    .y(point => point.y)(points) ?? ""
}

/** Smooth or stepped closed area path for one observed run down to baselineY. */
export function areaPath(
  points: ReadonlyArray<{ x: number; y: number }>,
  baselineY: number,
  curve: SeriesCurve = "monotone",
) {
  if (points.length < 2) return ""
  return area<{ x: number; y: number }>()
    .curve(seriesCurves[curve])
    .x(point => point.x)
    .y0(baselineY)
    .y1(point => point.y)(points) ?? ""
}

// No DOM, query client, validation runtime or chart framework required.
export { downsamplePoints, observedRuns, type Point } from "./sampling";
export { defaultAreaOpacity, gridDashArray, horizontalPlotBounds, signedAreaGradient, temporalPosition, visibleBaseline } from "./geometry";
export { bucketEventStarts, eventsAt, eventsInRange, type RecordedEvent } from "./events";
export { assignSeriesColors, type SeriesColorInput, type SeriesColorSubject } from "./identity";
export { seriesHex, seriesSlot, SERIES_PALETTE_NAMES, type SeriesPaletteName } from "../series-palette";
export { sampleDensityHex, densityRampGradient, type ColorRampName } from "../density-palette";
export {
  formatWindowDuration, normalizeTimeWindow, sameTimeWindow, timeWindowFromPixels, timeWindowStep,
  type ChartTimeWindow, type ObservationWindow,
} from "./windows";
export { chartMarkColor, contrastRatio } from "./contrast";

import type { QueryResult } from "./schema";
import { observed, validTimestamp } from "./chart-kit/sampling";
import { formatMetric } from "./units";

export { boundHistoryPoints, downsamplePoints, observedRuns } from "./chart-kit/sampling";
export { formatMetric };

export type Series = NonNullable<QueryResult["series"]>[number];
export type Point = Series["points"][number];

export const timeFormat = new Intl.DateTimeFormat("en", {
  hour: "2-digit",
  minute: "2-digit",
  hour12: false,
});
export const dateTimeOptions: Intl.DateTimeFormatOptions = {
  month: "short",
  day: "numeric",
  hour: "2-digit",
  minute: "2-digit",
  second: "2-digit",
  hour12: false,
};
export const dateTimeFormat = new Intl.DateTimeFormat("en", dateTimeOptions);
const dateTickFormat = new Intl.DateTimeFormat("en", {
  month: "short",
  day: "numeric",
  hour: "2-digit",
  minute: "2-digit",
  hour12: false,
});
const zonedTickFormats = new Map<string, Intl.DateTimeFormat>();
export function formatTimeTick(timestamp: number, span: number, timeZone?: string) {
  if (!validTimestamp(timestamp)) return "—";
  const base = span >= 86_400_000 ? dateTickFormat : timeFormat;
  if (!timeZone) return base.format(new Date(timestamp));
  const key = `${timeZone}:${span >= 86_400_000}`;
  let format = zonedTickFormats.get(key);
  if (!format) {
    format = new Intl.DateTimeFormat("en", { ...(span >= 86_400_000 ? { month: "short", day: "numeric" } : {}), hour: "2-digit", minute: "2-digit", hour12: false, timeZone });
    if (zonedTickFormats.size >= 64) zonedTickFormats.clear();
    zonedTickFormats.set(key, format);
  }
  return format.format(new Date(timestamp));
}
export const fullDateTimeOptions: Intl.DateTimeFormatOptions = {
  year: "numeric",
  month: "short",
  day: "numeric",
  hour: "2-digit",
  minute: "2-digit",
  second: "2-digit",
  timeZoneName: "short",
  fractionalSecondDigits: 3,
  hour12: false,
};
export const fullDateTimeFormat = new Intl.DateTimeFormat("en", fullDateTimeOptions);

export function latestPoint(
  series: Series,
): (Point & { value: number }) | undefined {
  let latest: Point | undefined;
  let latestValue = 0;
  for (let i = 0; i < series.points.length; i++) {
    const point = series.points[i];
    if (
      typeof point.value === "number" &&
      Number.isFinite(point.value) &&
      validTimestamp(point.timestamp) &&
      (!latest || point.timestamp >= latest.timestamp)
    ) {
      latest = point;
      latestValue = point.value;
    }
  }
  return latest ? { ...latest, value: latestValue } : undefined;
}

export function seriesName(series: Series, index: number) {
  return (
    series.name ||
    Object.entries(series.labels || {})
      .map(([key, value]) => `${key}=${value}`)
      .join(", ") ||
    `Series ${index + 1}`
  );
}

const exactInteger = new Intl.NumberFormat("en", { maximumFractionDigits: 0, useGrouping: true });
const exactNumber = new Intl.NumberFormat("en", { maximumSignificantDigits: 12, useGrouping: true });

/**
 * The exact value, for rows labelled "exact" only (Source details, observation tables). It keeps 12 significant digits
 * at every magnitude, so floating-point noise such as 5.878749999999975 reads as 5.87875, 0.1 + 0.2 as 0.3 and
 * 1.23456789012345e-10 as 0.000000000123456789012 rounded to 12 digits, and groups digits.
 */
export function exactMetric(value: number, unit = "") {
  if (!Number.isFinite(value)) return "—";
  const suffix = unit === "%" ? "%" : unit ? ` ${unit}` : "";
  // Integers that are safe to represent keep every digit, so a byte counter or an ID is not rounded.
  if (Number.isSafeInteger(value)) return `${exactInteger.format(value === 0 ? 0 : value)}${suffix}`;
  const rounded = Number(value.toPrecision(12)) || 0;
  // Below the fixed-point range (about 1e-12 with 20 places) the exponent form is the only one that keeps the value.
  if (rounded !== 0 && Math.abs(rounded) < 1e-12) return `${rounded.toExponential()}${suffix}`;
  return `${exactNumber.format(rounded)}${suffix}`;
}

/**
 * Metric text outside the exact rows. Explicit decimals set the places; Auto (unset) is the reading precision with unit
 * scaling, so no display shows raw floating-point digits.
 */
export function formatMetricDetails(value: number, unit = "", decimals?: number) {
  return formatMetric(value, unit, false, decimals);
}

/** A time interval in Unix milliseconds. */
export type TimeInterval = { from: number; to: number };

function inTimeOrder(points: readonly Point[]): readonly Point[] {
  let previous = -Infinity;
  for (let i = 0; i < points.length; i++) {
    const timestamp = points[i].timestamp;
    if (!validTimestamp(timestamp) || timestamp < previous) {
      return points
        .filter((point) => validTimestamp(point.timestamp))
        .sort((a, b) => a.timestamp - b.timestamp);
    }
    previous = timestamp;
  }
  return points;
}
const isGapStep = (step: number, cadence: number | null) =>
  cadence !== null && step > cadence * 1.5;

/**
 * Typical spacing of one series: the lower median of the positive steps between observed samples. This is the
 * rule `heatmapGaps` uses. It needs three observed samples, so sparser series have no cadence (null).
 */
export function sampleCadence(points: readonly Point[]): number | null {
  const ordered = inTimeOrder(points);
  let observedCount = 0;
  let previousTime = 0;
  const steps: number[] = [];
  for (let i = 0; i < ordered.length; i++) {
    const point = ordered[i];
    if (!observed(point)) continue;
    if (observedCount > 0) {
      const step = point.timestamp - previousTime;
      if (step > 0) steps.push(step);
    }
    previousTime = point.timestamp;
    observedCount++;
  }
  if (observedCount < 3 || steps.length === 0) return null;
  steps.sort((a, b) => a - b);
  return steps[Math.floor((steps.length - 1) / 2)];
}

/** Steps between consecutive observed samples. An explicit missing sample between them is a gap even without a cadence. */
function observedStepsFromOrdered(ordered: readonly Point[], cadence: number | null) {
  const steps: (TimeInterval & { gap: boolean })[] = [];
  let previous: Point | undefined;
  let missingSince = false;
  for (let i = 0; i < ordered.length; i++) {
    const point = ordered[i];
    if (!observed(point)) {
      missingSince = true;
      continue;
    }
    if (previous)
      steps.push({
        from: previous.timestamp,
        to: point.timestamp,
        gap: missingSince || isGapStep(point.timestamp - previous.timestamp, cadence),
      });
    previous = point;
    missingSince = false;
  }
  return steps;
}

/**
 * Intervals one series observes: consecutive observed samples with no gap between them. An observed sample that
 * neither neighbouring step covers is still an observation, so it covers a zero-width instant. That keeps the holes
 * on either side of an isolated sample apart instead of merging them into one band.
 */
export function seriesCoverage(points: readonly Point[], cadence: number | null): TimeInterval[] {
  const ordered = inTimeOrder(points);
  const steps = observedStepsFromOrdered(ordered, cadence);
  const intervals: TimeInterval[] = [];
  for (let i = 0; i < steps.length; i++) {
    const step = steps[i];
    if (!step.gap) intervals.push({ from: step.from, to: step.to });
  }
  let observedIndex = 0;
  for (let i = 0; i < ordered.length; i++) {
    const sample = ordered[i];
    if (!observed(sample)) continue;
    const before = observedIndex > 0 ? steps[observedIndex - 1] : undefined;
    const after: (typeof steps)[number] | undefined = steps[observedIndex];
    const covered = (before && !before.gap) || (after && !after.gap);
    if (!covered) intervals.push({ from: sample.timestamp, to: sample.timestamp });
    observedIndex++;
  }
  return intervals.sort((a, b) => a.from - b.from || a.to - b.to);
}

/** Gap intervals of one series: the steps that `seriesCoverage` leaves out. */
export function seriesGaps(points: readonly Point[], cadence: number | null): TimeInterval[] {
  const steps = observedStepsFromOrdered(inTimeOrder(points), cadence);
  const gaps: TimeInterval[] = [];
  for (let i = 0; i < steps.length; i++) {
    const step = steps[i];
    if (step.gap) gaps.push({ from: step.from, to: step.to });
  }
  return gaps;
}

/**
 * Plotting points with a null break at the midpoint of every inferred gap that has no explicit null, so a line
 * ends there. Pass the unsampled points. Never use the result for values, legends or tooltips.
 */
export function withGapBreaks(points: readonly Point[], cadence: number | null): Point[] {
  const result: Point[] = [];
  let previous: Point | undefined;
  let missingSince = false;
  for (const point of inTimeOrder(points)) {
    if (!observed(point)) {
      result.push(point);
      missingSince = true;
      continue;
    }
    if (previous && !missingSince && isGapStep(point.timestamp - previous.timestamp, cadence))
      result.push({ timestamp: (previous.timestamp + point.timestamp) / 2, value: null });
    result.push(point);
    previous = point;
    missingSince = false;
  }
  return result;
}

/**
 * The plotted points that no line segment reaches: an observed point with no observed plotted neighbour. Each needs
 * its own dot. Every other point keeps its time but loses its value, so a points-only line draws one dot per isolated
 * sample and never joins two of them across a gap. Pass the plotted points, after gap breaks and downsampling.
 */
export function isolatedPlotPoints(points: readonly Point[]): Point[] {
  const seen = (index: number) => index >= 0 && index < points.length && observed(points[index]);
  return points.map((point, index) =>
    observed(point) && !seen(index - 1) && !seen(index + 1) ? point : { ...point, value: null },
  );
}

/**
 * Holes in the union of several coverages, within `domain`. A time is uncovered only when no series observes it,
 * so one series with a gap does not hide the samples another series still has.
 */
export function uncoveredIntervals(
  coverages: readonly (readonly TimeInterval[])[],
  domain: readonly [number, number],
): TimeInterval[] {
  const [start, end] = domain;
  if (!(end > start)) return [];
  // A zero-width interval is an isolated observation: it covers its instant and splits the holes around it.
  const covered: TimeInterval[] = [];
  for (let i = 0; i < coverages.length; i++) {
    const group = coverages[i];
    for (let j = 0; j < group.length; j++) {
      const from = Math.max(start, group[j].from);
      const to = Math.min(end, group[j].to);
      if (to >= from) covered.push({ from, to });
    }
  }
  covered.sort((a, b) => a.from - b.from);
  const holes: TimeInterval[] = [];
  let cursor = start;
  for (const interval of covered) {
    if (interval.from > cursor) holes.push({ from: cursor, to: interval.from });
    cursor = Math.max(cursor, interval.to);
  }
  if (end > cursor) holes.push({ from: cursor, to: end });
  return holes;
}

/** A time domain whose span is never zero. A single instant is padded the way TanStack pads a single value. */
export function plotTimeDomain(start: number, end: number): [number, number] {
  if (end > start) return [start, end];
  const offset = Math.abs(start) * 0.05 || 1;
  return [start - offset, end + offset];
}

/** Horizontal padding of a band label: `padding: 0 4px` on each side (charts.module.css, `.noSampleLabel`). */
const BAND_LABEL_PADDING = 8;
/** Width of one character of a 12px band label. Used only when the browser cannot measure the text. */
const ESTIMATED_LABEL_CHARACTER_WIDTH = 5.8;

/**
 * Rendered width of a band label, padding included. `measure` gives the text's width in pixels, or undefined when the
 * browser cannot measure it; the estimate of about 5.8px per character then stands in.
 */
export function bandLabelWidth(
  text: string,
  measure?: (text: string) => number | undefined,
): number {
  return (measure?.(text) ?? text.length * ESTIMATED_LABEL_CHARACTER_WIDTH) + BAND_LABEL_PADDING;
}

/**
 * The first of `labels` that fits a band `width` pixels wide, so the most informative label comes first. Undefined when
 * none fits. A label wider than its band is left out rather than spilling into the neighbouring bands. The band's
 * aria-label and the interval list still carry the times either way.
 */
export function fittingBandLabel(
  labels: readonly string[],
  width: number,
  measure?: (text: string) => number | undefined,
): string | undefined {
  return labels.find((label) => bandLabelWidth(label, measure) <= width);
}

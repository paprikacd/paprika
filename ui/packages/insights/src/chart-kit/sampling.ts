export type Point = { timestamp: number; value: number | null };
type Observation = Point & { value: number };
const MAX_POINTS = 480;

/** JavaScript dates have a narrower valid range than finite IEEE numbers. */
export const validTimestamp = (value: number) =>
  Number.isFinite(value) && Math.abs(value) <= 8.64e15;

function normalizeOrderedPoints(input: readonly Point[]): Point[] {
  const points: Point[] = [];
  let previous = -Infinity;
  let sorted = true;
  for (let i = 0; i < input.length; i++) {
    const point = input[i];
    const timestamp = point.timestamp;
    if (!validTimestamp(timestamp)) continue;
    if (timestamp < previous) sorted = false;
    previous = timestamp;
    points.push({
      ...point,
      value:
        typeof point.value === "number" && Number.isFinite(point.value)
          ? point.value
          : null,
    });
  }
  if (!sorted) points.sort((a, b) => a.timestamp - b.timestamp);
  return points;
}

function downsampleNormalized(points: Point[], maximum: number): Point[] {
  const limit = Number.isFinite(maximum)
    ? Math.max(2, Math.floor(maximum))
    : MAX_POINTS;
  if (points.length <= limit) return points;
  let hasGaps = false;
  for (let i = 0; i < points.length; i++) {
    if (points[i].value === null) {
      hasGaps = true;
      break;
    }
  }
  // Reserve enough room to separate every retained pair that crosses a missing
  // scrape. Keeping only the first null in each min/max bucket can reconnect a
  // later outage in that same bucket and falsely imply uninterrupted data.
  const budget = hasGaps ? Math.max(2, Math.floor((limit + 1) / 2)) : limit;
  const last = points.length - 1;
  const selected = new Set([0, last]);
  // An isolated observation has no observed neighbour, so no segment draws it and only its dot can. Keep each one
  // before any bucket extreme, within the budget. Past the budget, an evenly spaced subset keeps the dots spread out.
  const observedAt = (index: number) =>
    index >= 0 && index <= last && points[index].value !== null;
  const isolated: number[] = [];
  for (let index = 0; index <= last; index++)
    if (points[index].value !== null && !observedAt(index - 1) && !observedAt(index + 1))
      isolated.push(index);
  const room = Math.max(0, budget - selected.size);
  if (isolated.length <= room) isolated.forEach((index) => selected.add(index));
  else
    for (let slot = 0; slot < room; slot++)
      selected.add(isolated[Math.floor((slot * isolated.length) / room)]);
  // What is left feeds the extremes: one slot takes the largest interior magnitude, and each pair of slots takes the
  // minimum and maximum of one bucket.
  const remaining = budget - selected.size;
  if (remaining === 1) {
    let extreme = -1;
    for (let index = 1; index < last; index++) {
      const value = points[index].value;
      if (value === null || selected.has(index)) continue;
      if (extreme < 0 || Math.abs(value) > Math.abs(points[extreme].value!))
        extreme = index;
    }
    if (extreme >= 0) selected.add(extreme);
  } else {
    const buckets = Math.floor(remaining / 2);
    for (let bucket = 0; bucket < buckets; bucket++) {
      const start = 1 + Math.floor((bucket * (points.length - 2)) / buckets);
      const end =
        1 + Math.floor(((bucket + 1) * (points.length - 2)) / buckets);
      let min = -1,
        max = -1;
      for (let index = start; index < end; index++) {
        const value = points[index].value;
        if (value === null) continue;
        if (min < 0 || value < points[min].value!) min = index;
        if (max < 0 || value > points[max].value!) max = index;
      }
      if (min >= 0) selected.add(min);
      if (max >= 0) selected.add(max);
    }
  }
  const indexes = [...selected].sort((a, b) => a - b);
  const result = [points[indexes[0]]];
  for (let position = 1; position < indexes.length; position++) {
    const previous = indexes[position - 1],
      current = indexes[position];
    if (points[previous].value !== null && points[current].value !== null) {
      for (let index = previous + 1; index < current; index++) {
        if (points[index].value !== null) continue;
        result.push(points[index]);
        break;
      }
    }
    if (result.length < limit) result.push(points[current]);
  }
  return result;
}

/**
 * Min/max buckets preserve short incidents that stride sampling would miss.
 * Endpoint preservation keeps the visible time range stable during resizing.
 * An isolated observation (no observed neighbour) is kept too, because its dot is the only thing that draws it.
 * Input arrays are never mutated. Non-finite values become gaps, so a missing
 * scrape is never painted as a continuous successful measurement.
 */
export function downsamplePoints(
  input: readonly Point[],
  maximum = MAX_POINTS,
): Point[] {
  return downsampleNormalized(normalizeOrderedPoints(input), maximum);
}

export const observed = (point: Point): point is Observation =>
  typeof point.value === "number" && Number.isFinite(point.value);

/** Maximal runs of consecutive observed points, in order. A missing value or a gap break ends a run. */
export function observedRuns(points: readonly Point[]): Observation[][] {
  const runs: Observation[][] = [];
  let run: Observation[] = [];
  for (const point of points) {
    if (observed(point)) run.push(point);
    else {
      if (run.length) runs.push(run);
      run = [];
    }
  }
  if (run.length) runs.push(run);
  return runs;
}

/** Bound history while retaining the latest-valid value and a missing tail. */
export function boundHistoryPoints(
  input: readonly Point[],
  maximum = 240,
): Point[] {
  // normalizeOrderedPoints allocates fresh point objects so callers may freeze results safely.
  const normalized = normalizeOrderedPoints(input);
  let latestValid = normalized.length - 1;
  while (latestValid >= 0 && normalized[latestValid].value === null)
    latestValid--;
  if (latestValid >= 0 && latestValid < normalized.length - 1) {
    const prefix = downsampleNormalized(
      normalized.slice(0, latestValid + 1),
      maximum - 1,
    );
    prefix.push(normalized[normalized.length - 1]);
    return prefix;
  }
  return downsampleNormalized(normalized, maximum);
}

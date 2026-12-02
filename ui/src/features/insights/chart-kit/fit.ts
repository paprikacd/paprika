import { type RefObject, useLayoutEffect, useState } from "react";

export type StatDensity = "one-row" | "compact" | "regular";

export interface StatBox {
  width: number;
  height: number;
}

export interface StatParts {
  sparkline: "none" | "background" | "side";
  bar: boolean;
  delta: boolean;
  extraSeries: number;
  /** Measured width of the reading, in pixels. */
  readingWidth: number;
}

export interface StatFit {
  density: StatDensity;
  /** Pixel size of the side trend lane; undefined when there is no side trend. */
  trend?: { width: number; height: number };
  sparkline: "none" | "background" | "side";
  bar: boolean;
  delta: boolean;
  caption: boolean;
  /** Extra series rows shown; the rest are counted in a note. */
  extraRows: number;
}

// Line heights of the parts, in pixels of the card body.
const READING_LINE = 46;
const CAPTION_LINE = 16;
const DELTA_LINE = 18;
const BAR_LINE = 12;
const EXTRA_ROW_LINE = 20;
// The note that counts the hidden extra rows takes one caption-sized line.
const NOTE_LINE = CAPTION_LINE;

/**
 * The unmeasured default: the regular tier with every requested part shown. Used on the first server render and the
 * first client frame, before a box has been measured, so the layout does not jump by more than the sparkline lane.
 */
export const REGULAR_STAT_FIT = (parts: StatParts): StatFit => ({
  density: "regular",
  sparkline: parts.sparkline,
  bar: parts.bar,
  delta: parts.delta,
  caption: true,
  extraRows: Math.min(parts.extraSeries, 3),
});

function densityFor(height: number): StatDensity {
  if (height <= 40) return "one-row";
  if (height <= 110) return "compact";
  return "regular";
}

function trendFor(
  box: StatBox,
  parts: StatParts,
  density: StatDensity,
): StatFit["trend"] {
  if (parts.sparkline !== "side") return undefined;
  const narrow = box.width <= 220;
  const gap = narrow ? 4 : 14;
  const width = box.width - parts.readingWidth - gap - 8;
  if (width < (narrow ? 28 : 48)) return undefined;
  const cap = density === "one-row" ? 28 : 132;
  return { width, height: Math.min(cap, box.height) };
}

/**
 * Picks the stat's layout tier from its measured box. Parts are kept in priority order: the reading always, then the
 * delta, the caption, the bar and finally the extra rows. A part that does not fit is dropped, never scrolled.
 */
export function statFit(box: StatBox, parts: StatParts): StatFit {
  const density = densityFor(box.height);
  const trend = trendFor(box, parts, density);
  const sparkline: StatFit["sparkline"] =
    parts.sparkline === "side" && !trend ? "none" : parts.sparkline;

  let remaining = box.height - READING_LINE;
  const delta = parts.delta && remaining >= DELTA_LINE;
  if (delta) remaining -= DELTA_LINE;
  const caption = remaining >= CAPTION_LINE;
  if (caption) remaining -= CAPTION_LINE;
  const bar = parts.bar && remaining >= BAR_LINE;
  if (bar) remaining -= BAR_LINE;

  let extraRows = 0;
  for (let rows = parts.extraSeries; rows >= 0; rows--) {
    const note = rows < parts.extraSeries ? NOTE_LINE : 0;
    if (rows * EXTRA_ROW_LINE + note <= remaining) {
      extraRows = rows;
      break;
    }
  }

  return { density, trend, sparkline, bar, delta, caption, extraRows };
}

/**
 * The measured size of an element, rounded to whole pixels. Undefined until the first measurement, so the caller can
 * render the unmeasured default. Follows usePlotSize, without its 48 px floor.
 */
export function useBox(ref: RefObject<Element | null>): StatBox | undefined {
  const [box, setBox] = useState<StatBox | undefined>(undefined);
  useLayoutEffect(() => {
    const element = ref.current;
    if (!element) return;
    let frame = 0;
    const measure = () => {
      const bounds = element.getBoundingClientRect();
      if (bounds.width <= 0 || bounds.height <= 0) return;
      const width = Math.round(bounds.width);
      const height = Math.round(bounds.height);
      setBox((previous) =>
        previous?.width === width && previous.height === height
          ? previous
          : { width, height },
      );
    };
    const schedule = () => {
      cancelAnimationFrame(frame);
      frame = requestAnimationFrame(measure);
    };
    measure();
    const observer =
      typeof ResizeObserver === "undefined"
        ? undefined
        : new ResizeObserver(measure);
    observer?.observe(element);
    window.addEventListener("resize", schedule);
    return () => {
      observer?.disconnect();
      window.removeEventListener("resize", schedule);
      cancelAnimationFrame(frame);
    };
  }, [ref]);
  return box;
}

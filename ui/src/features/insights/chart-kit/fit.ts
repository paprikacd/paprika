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
  /**
   * Measured width of the value and its unit alone, in pixels. The status chips and the change are not in it: they are the
   * flexible parts, which shrink and ellipsize, so the trend lane is never sized from them.
   */
  valueWidth: number;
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
  /** Whether the note that counts the hidden extra series is shown. It is dropped with the rows when it cannot fit. */
  note: boolean;
}

/**
 * Heights of the parts in pixels of the card body, each with the gap that comes before it. Measured in the browser on the
 * compact-stat suites' dashboards and a parts dashboard with extra series, at 1512 px: the figure 43.7 to 50.6 px (the
 * regular tier's 44 px reading at line-height 1.15), the stacked change 15.4 px, the caption 14.3 px, the value bar 7 px,
 * an extra row 15.9 px and the note 14.3 to 16.5 px. The gap is 10 px in a card without a bar and 6 px in one with a bar.
 */
export const STAT_LINES = {
  /** The reading's own line box: 44 px at 1.15 in the regular tier, 32 px at 1.08 in the compact tier. */
  readingRegular: 51,
  readingCompact: 35,
  readingOneRow: 23,
  /** The change, stacked under the reading with its 1 px gap. */
  delta: 17,
  /** The caption, with the 10 px gap above it. */
  caption: 25,
  /** The bar, with the 6 px gap above it. */
  bar: 13,
  /** An extra row, with its 2 px gap. */
  extraRow: 18,
  /** The note that counts hidden series. */
  note: 18,
  /** The gap above the extras block in a card without a bar, and with one. */
  gapNoBar: 10,
  gapBar: 6,
} as const;
const CAPTION_LINE = STAT_LINES.caption;
const DELTA_LINE = STAT_LINES.delta;
const BAR_LINE = STAT_LINES.bar;
const EXTRA_ROW_LINE = STAT_LINES.extraRow;
const NOTE_LINE = STAT_LINES.note;

/** Height of the extras block (its gap, rows and the note) for a fit. Zero when it shows nothing. */
export function extrasHeight(fit: Pick<StatFit, "bar" | "extraRows" | "note">): number {
  if (fit.extraRows === 0 && !fit.note) return 0;
  const gap = fit.bar ? STAT_LINES.gapBar : STAT_LINES.gapNoBar;
  return gap + fit.extraRows * EXTRA_ROW_LINE + (fit.note ? NOTE_LINE : 0);
}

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
  note: parts.extraSeries > 3,
});

function densityFor(height: number): StatDensity {
  if (height <= 40) return "one-row";
  if (height <= 110) return "compact";
  return "regular";
}

/**
 * The side trend's lane. Its width is the card minus the value and unit and a gap; the lane keeps its minimum (28 px one-row
 * or in a card 220 px wide or less, 48 px otherwise) whenever the value fits beside it, and is dropped only when it does not.
 * Its height is the card body less the blocks stacked under the summary (the bar and the extras), so a note or row below
 * it is never pushed out of the body.
 */
function trendFor(
  box: StatBox,
  parts: StatParts,
  density: StatDensity,
  available: number,
): StatFit["trend"] {
  if (parts.sparkline !== "side") return undefined;
  const narrow = box.width <= 220;
  const gap = narrow ? 4 : 14;
  const width = box.width - parts.valueWidth - gap - 8;
  if (width < (density === "one-row" || narrow ? 28 : 48)) return undefined;
  const cap = density === "one-row" ? 28 : 132;
  const height = Math.min(cap, available);
  if (height < 20) return undefined;
  return { width, height };
}

/**
 * Picks the stat's layout tier from its measured box. Parts are kept in priority order: the reading always, then the
 * delta, the caption, the bar and finally the extra rows. A part that does not fit is dropped, never scrolled.
 */
export function statFit(box: StatBox, parts: StatParts): StatFit {
  const density = densityFor(box.height);
  // A one-row card has no safe background behind its reading (the trend would be drawn through the value and unit), so its
  // trend takes a lane beside the reading, as the one-row card always had.
  const lane: StatParts["sparkline"] = parts.sparkline === "background" && density === "one-row" ? "side" : parts.sparkline;

  const readingLine = density === "regular" ? STAT_LINES.readingRegular : density === "compact" ? STAT_LINES.readingCompact : STAT_LINES.readingOneRow;
  let remaining = box.height - readingLine;
  // A one-row card's change sits beside the reading, so it costs no height; elsewhere it is stacked under the reading.
  // A one-row card with a side lane gives that room to the lane, so its change is not drawn beside the reading.
  const deltaBeside = density === "one-row";
  const laneFits = lane === "side" && trendFor(box, { ...parts, sparkline: lane }, density, box.height) !== undefined;
  const delta = parts.delta && (deltaBeside ? !laneFits : remaining >= DELTA_LINE);
  if (delta && !deltaBeside) remaining -= DELTA_LINE;
  const caption = remaining >= CAPTION_LINE;
  if (caption) remaining -= CAPTION_LINE;
  const bar = parts.bar && remaining >= BAR_LINE;
  if (bar) remaining -= BAR_LINE;

  // Up to three extra series show in full; beyond three, two rows show and a note counts the rest. The block takes the
  // most of those rows that fit with the note, and when not even the note fits, the block is dropped.
  const maxRows = parts.extraSeries > 3 ? 2 : parts.extraSeries;
  let extraRows = 0;
  let note = false;
  for (let rows = maxRows; rows >= 0; rows--) {
    const hidden = rows < parts.extraSeries;
    const height = extrasHeight({ bar, extraRows: rows, note: hidden });
    if (height <= remaining) {
      extraRows = rows;
      note = hidden;
      break;
    }
  }

  // The side trend takes the body above the bar and the extras, so the stacked blocks keep their room.
  const below = (bar ? BAR_LINE : 0) + extrasHeight({ bar, extraRows, note });
  const trend = trendFor(box, { ...parts, sparkline: lane }, density, box.height - below);
  const sparkline: StatFit["sparkline"] = lane === "side" && !trend ? "none" : lane;

  return { density, trend, sparkline, bar, delta, caption, extraRows, note };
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

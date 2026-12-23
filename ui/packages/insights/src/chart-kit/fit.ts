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
  /** A one-row body too short for the reading's usual line box: the reading takes a one-em line so it is not cut. */
  tight: boolean;
  /**
   * The largest reading size, in pixels, a tight one-row body holds when it is shorter than the reading's 21 px one-em line
   * (a one-row card with the Explore button on the 52 px grid row). Undefined when the reading's own size fits.
   */
  readingPx?: number;
}

/**
 * Heights of the parts in pixels of the card body, each with the gap that comes before it. Measured in the browser on the
 * compact-stat suites' dashboards and a parts dashboard with extra series, at 1512 px: the figure 43.7 to 50.6 px (the
 * regular tier's 50 px reading on a one-em line), the stacked change 15.4 px, the caption 14.3 px, the value bar 7 px,
 * an extra row 15.9 px and the note 14.3 to 16.5 px. The gap is 10 px in a card without a bar and 6 px in one with a bar;
 * a compact card's gaps are 4 px (6 px with a bar), which the previous layout's CSS set.
 */
/** The one-row reading's largest size (its clamp's upper bound in renderers/stat.tsx), and the smallest a tight body may take. */
const ONE_ROW_READING_PX = 21;
const MIN_READING_PX = 12;

export const STAT_LINES = {
  /** The reading's own line box: 50 px in the regular tier, 34 px in the compact tier, each on a one-em line. */
  readingRegular: 51,
  readingCompact: 35,
  readingOneRow: 23,
  /** The change, stacked under the reading with its 1 px gap. */
  delta: 17,
  /** The caption, with the 10 px gap above it (4 px in a compact card). */
  caption: 25,
  captionCompact: 19,
  /** The bar, with the 6 px gap above it. */
  bar: 13,
  /** An extra row, with its 2 px gap. */
  extraRow: 18,
  /** The note that counts hidden series. */
  note: 18,
  /** A compact card's one-line note, with the 4 px gap above it (6 px after a bar). */
  compactNote: 19,
  compactNoteAfterBar: 21,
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
export function extrasHeight(fit: Pick<StatFit, "bar" | "extraRows" | "note">, density: StatDensity = "regular"): number {
  if (fit.extraRows === 0 && !fit.note) return 0;
  // A compact or one-row card shows no rows, only its one-line note.
  if (density !== "regular") return fit.bar ? STAT_LINES.compactNoteAfterBar : STAT_LINES.compactNote;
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
  extraRows: parts.extraSeries > 3 ? 2 : parts.extraSeries,
  note: parts.extraSeries > 3,
  tight: false,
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
  const cap = density === "one-row" ? 20 : 132;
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
  // A one-row card's change sits beside the reading and costs no height (its grid gives the lane what the reading leaves,
  // and the change hides itself when it would meet the lane); elsewhere it is stacked under the reading.
  const deltaBeside = density === "one-row";
  const delta = parts.delta && (deltaBeside || remaining >= DELTA_LINE);
  if (delta && !deltaBeside) remaining -= DELTA_LINE;
  // The caption gives way to a side trend, a bar and a one-row card whatever the room: those layouts never drew it.
  const captionAllowed = density !== "one-row" && lane !== "side" && !parts.bar;
  const captionLine = density === "regular" ? CAPTION_LINE : STAT_LINES.captionCompact;
  const caption = captionAllowed && remaining >= captionLine;
  if (caption) remaining -= captionLine;
  // A one-row card draws its bar inline, after the reading, so the bar costs width and no height.
  const barInline = density === "one-row";
  const bar = parts.bar && (barInline || remaining >= BAR_LINE);
  if (bar && !barInline) remaining -= BAR_LINE;

  // Regular cards show up to three extra series in full; beyond three, two rows show and a note counts the rest. The block
  // takes the most of those rows that fit with the note, and when not even the note fits, the block is dropped. A compact
  // or one-row card shows only its one-line note, counting every extra series, when there is room for it.
  const maxRows = density !== "regular" ? 0 : parts.extraSeries > 3 ? 2 : parts.extraSeries;
  let extraRows = 0;
  let note = false;
  for (let rows = maxRows; rows >= 0; rows--) {
    const hidden = rows < parts.extraSeries;
    const height = extrasHeight({ bar, extraRows: rows, note: hidden }, density);
    if (height <= remaining) {
      extraRows = rows;
      note = hidden;
      break;
    }
  }

  // The side trend takes the body above the bar and the extras, so the stacked blocks keep their room.
  const below = (bar && !barInline ? BAR_LINE : 0) + extrasHeight({ bar, extraRows, note }, density);
  const trend = trendFor(box, { ...parts, sparkline: lane }, density, box.height - below);
  const sparkline: StatFit["sparkline"] = lane === "side" && !trend ? "none" : lane;

  // The one-row reading's line box is 1.1 em of a 21 px figure; a body shorter than that (a one-row card that also carries
  // the Explore button) would cut it, so its reading takes a one-em line.
  const tight = density === "one-row" && box.height < STAT_LINES.readingOneRow + 1;
  const readingPx = tight && box.height < ONE_ROW_READING_PX ? Math.max(MIN_READING_PX, Math.floor(box.height)) : undefined;
  return { density, trend, sparkline, bar, delta, caption, extraRows, note, tight, ...(readingPx === undefined ? {} : { readingPx }) };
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

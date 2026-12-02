import { describe, expect, it } from "vitest";
import { extrasHeight, REGULAR_STAT_FIT, STAT_LINES, statFit, type StatParts } from "./fit";

const side = (overrides: Partial<StatParts> = {}): StatParts => ({
  sparkline: "side",
  bar: false,
  delta: false,
  extraSeries: 0,
  valueWidth: 90,
  ...overrides,
});

describe("statFit", () => {
  it("picks compact and sizes the side trend to the box", () => {
    const fit = statFit({ width: 300, height: 103 }, side());
    expect(fit.density).toBe("compact");
    expect(fit.trend).toEqual({ width: 188, height: 103 });
  });

  it("caps the trend height at the box height on a wide, short tile", () => {
    const fit = statFit({ width: 1900, height: 103 }, side());
    expect(fit.trend?.height).toBe(103);
  });

  it("moves to regular above 110 px and caps the trend at 132 px", () => {
    const fit = statFit({ width: 900, height: 240 }, side());
    expect(fit.density).toBe("regular");
    expect(fit.trend?.height).toBe(132);
  });

  it("drops the side sparkline when its lane is under 28 px at narrow widths", () => {
    const fit = statFit({ width: 120, height: 103 }, side());
    expect(fit.sparkline).toBe("none");
    expect(fit.trend).toBeUndefined();
  });

  it("drops bar, caption and extra rows in one-row, keeping only the reading", () => {
    const fit = statFit(
      { width: 300, height: 27 },
      side({ bar: true, delta: true, extraSeries: 4 }),
    );
    expect(fit.density).toBe("one-row");
    expect(fit.bar).toBe(false);
    expect(fit.caption).toBe(false);
    expect(fit.extraRows).toBe(0);
    expect(fit.trend?.height).toBe(27);
  });

  it("keeps the side lane at its minimum whenever the value and unit fit beside it, and drops it only when they do not", () => {
    // 300 px card, 14 px gap, 8 px inset: a 200 px value leaves 78 px, which keeps a 48 px lane.
    expect(statFit({ width: 300, height: 103 }, side({ valueWidth: 200 })).sparkline).toBe("side");
    // A 250 px value leaves 28 px, under the 48 px minimum, so the lane is dropped rather than squeezed.
    expect(statFit({ width: 300, height: 103 }, side({ valueWidth: 250 })).sparkline).toBe("none");
    // One-row keeps its 28 px minimum.
    const oneRow = statFit({ width: 300, height: 27 }, side({ valueWidth: 200 }));
    expect(oneRow.trend?.width).toBe(300 - 200 - 14 - 8);
  });

  it("keeps a one-row card's change beside its reading, since it costs no height", () => {
    const fit = statFit({ width: 300, height: 29 }, side({ delta: true, sparkline: "none" }));
    expect(fit.density).toBe("one-row");
    expect(fit.delta).toBe(true);
  });

  it("gives a one-row background trend its own lane, never a trend behind the reading", () => {
    const fit = statFit({ width: 300, height: 27 }, { sparkline: "background", bar: false, delta: false, extraSeries: 0, valueWidth: 90 });
    expect(fit.density).toBe("one-row");
    expect(fit.sparkline).toBe("side");
    expect(fit.trend).toEqual({ width: 300 - 90 - 14 - 8, height: 27 });
  });

  it("keeps the bar and as many extra rows as fit, with a note line for the rest", () => {
    // Measured: reading, caption, bar, two rows and the note come to about 146 px, so a 152 px body keeps two rows.
    const fit = statFit(
      { width: 300, height: 152 },
      side({ sparkline: "none", bar: true, extraSeries: 5 }),
    );
    expect(fit.density).toBe("regular");
    expect(fit.bar).toBe(true);
    expect(fit.extraRows).toBe(2);
    expect(fit.note).toBe(true);
  });

  it("drops the note with the extras when not even the note fits, so no line is cut", () => {
    const fit = statFit({ width: 300, height: 84 }, side({ sparkline: "none", extraSeries: 3 }));
    expect(fit.density).toBe("compact");
    expect(fit.extraRows).toBe(0);
    expect(fit.note).toBe(false);
    expect(extrasHeight(fit)).toBe(0);
  });

  it("is never taller than the box and never narrower than the lane minimum", () => {
    const partSets: StatParts[] = [
      side(),
      side({ bar: true, delta: true, extraSeries: 4 }),
      { sparkline: "background", bar: true, delta: false, extraSeries: 5, valueWidth: 90 },
      { sparkline: "none", bar: false, delta: true, extraSeries: 0, valueWidth: 200 },
    ];
    for (let width = 40; width <= 4000; width += 37) {
      for (let height = 20; height <= 900; height += 37) {
        for (const parts of partSets) {
          const fit = statFit({ width, height }, parts);
          if (fit.trend) {
            expect(fit.trend.height).toBeLessThanOrEqual(height);
            expect(fit.trend.width).toBeGreaterThanOrEqual(28);
          }
          const kept =
            (fit.density === "regular" ? STAT_LINES.readingRegular : fit.density === "compact" ? STAT_LINES.readingCompact : STAT_LINES.readingOneRow) +
            (fit.delta && fit.density !== "one-row" ? STAT_LINES.delta : 0) +
            (fit.caption ? STAT_LINES.caption : 0) +
            (fit.bar ? STAT_LINES.bar : 0) +
            extrasHeight(fit);
          // The reading never drops, so a box shorter than the reading holds the reading alone. A one-row change is beside it.
          const onlyReading =
            (!fit.delta || fit.density === "one-row") && !fit.caption && !fit.bar && fit.extraRows === 0 && !fit.note;
          if (!onlyReading) {
            expect(kept).toBeLessThanOrEqual(height);
          }
        }
      }
    }
  });
});

describe("REGULAR_STAT_FIT", () => {
  it("is the regular tier with everything requested and no measured trend", () => {
    const fit = REGULAR_STAT_FIT(
      side({ bar: true, delta: true, extraSeries: 5 }),
    );
    expect(fit.density).toBe("regular");
    expect(fit.trend).toBeUndefined();
    expect(fit.bar).toBe(true);
    expect(fit.delta).toBe(true);
    expect(fit.extraRows).toBe(3);
  });
});

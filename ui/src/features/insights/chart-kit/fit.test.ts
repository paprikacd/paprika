import { describe, expect, it } from "vitest";
import { REGULAR_STAT_FIT, statFit, type StatParts } from "./fit";

const side = (overrides: Partial<StatParts> = {}): StatParts => ({
  sparkline: "side",
  bar: false,
  delta: false,
  extraSeries: 0,
  readingWidth: 90,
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

  it("keeps the bar and as many extra rows as fit, with a note line for the rest", () => {
    const fit = statFit(
      { width: 300, height: 148 },
      side({ sparkline: "none", bar: true, extraSeries: 5 }),
    );
    expect(fit.density).toBe("regular");
    expect(fit.bar).toBe(true);
    expect(fit.extraRows).toBe(2);
  });

  it("is never taller than the box and never narrower than the lane minimum", () => {
    const partSets: StatParts[] = [
      side(),
      side({ bar: true, delta: true, extraSeries: 4 }),
      { sparkline: "background", bar: true, delta: false, extraSeries: 5, readingWidth: 90 },
      { sparkline: "none", bar: false, delta: true, extraSeries: 0, readingWidth: 200 },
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
            46 +
            (fit.delta ? 18 : 0) +
            (fit.caption ? 16 : 0) +
            (fit.bar ? 12 : 0) +
            20 * fit.extraRows;
          const onlyReading =
            !fit.delta && !fit.caption && !fit.bar && fit.extraRows === 0;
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

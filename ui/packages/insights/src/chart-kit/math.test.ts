import { describe, expect, it } from "vitest";
import {
  applyOverlayTransform,
  bollingerBands,
  drawdown,
  ema,
  normalizedIndex,
  percentileRank,
  rateOfChange,
  rollingCorrelation,
  seriesRatio,
  seriesSpread,
  sma,
  transformPoints,
  zScore,
} from "./math";

describe("chart-kit/math", () => {
  it("computes SMA and preserves nulls across gaps", () => {
    expect(sma([10, 20, 30, 40], 2)).toEqual([null, 15, 25, 35]);
    expect(sma([10, null, 30, 40], 2)).toEqual([null, null, null, 35]);
  });

  it("computes EMA and breaks across gaps rather than bridging missing data", () => {
    const dense = ema([10, 20, 30, 40], 2);
    expect(dense[0]).toBeNull();
    expect(dense[1]).toBe(15);
    expect(dense[2]).toBeCloseTo(25, 6);
    expect(dense[3]).toBeCloseTo(35, 6);

    const gapped = ema([10, 20, null, 30, 40], 2);
    expect(gapped[1]).toBe(15);
    expect(gapped[2]).toBeNull();
    expect(gapped[3]).toBeNull();
    expect(gapped[4]).toBe(35);
  });

  it("computes Bollinger bands symmetrically around the moving average", () => {
    const bands = bollingerBands([10, 12, 14, 16], 3, 2);
    expect(bands.middle[2]).toBeCloseTo(12, 6);
    expect(bands.upper[2]!).toBeGreaterThan(bands.middle[2]!);
    expect(bands.lower[2]!).toBeLessThan(bands.middle[2]!);
    expect(bands.upper[2]! - bands.middle[2]!).toBeCloseTo(
      bands.middle[2]! - bands.lower[2]!,
      6,
    );
  });

  it("computes rolling z-score and returns null on flat windows", () => {
    expect(zScore([5, 5, 5, 5], 3)).toEqual([null, null, null, null]);
    const zs = zScore([10, 10, 10, 14], 4);
    expect(zs[3]!).toBeCloseTo(Math.sqrt(3), 5);
  });

  it("computes diff and percentage rate of change without coercing zero denominators", () => {
    expect(rateOfChange([10, 12, 15], 1, "diff")).toEqual([null, 2, 3]);
    expect(rateOfChange([0, 10, 15], 1, "pct")).toEqual([null, null, 50]);
  });

  it("computes peak-to-trough drawdown without resetting peak on null", () => {
    const dd = drawdown([100, 120, null, 90, 150]);
    expect(dd[0]).toBe(0);
    expect(dd[1]).toBe(0);
    expect(dd[2]).toBeNull();
    expect(dd[3]).toBeCloseTo(-25, 6);
    expect(dd[4]).toBe(0);
  });

  it("computes rolling Pearson correlation in [-1, 1]", () => {
    const pos = rollingCorrelation([1, 2, 3, 4], [2, 4, 6, 8], 3);
    expect(pos[2]).toBeCloseTo(1, 6);
    const neg = rollingCorrelation([1, 2, 3, 4], [8, 6, 4, 2], 3);
    expect(neg[3]).toBeCloseTo(-1, 6);
  });

  it("rebases series to base 100 and computes percentile rank, spread and ratio", () => {
    expect(normalizedIndex([null, 0, 50, 75, 100], 100)).toEqual([
      null,
      null,
      100,
      150,
      200,
    ]);
    const pct = percentileRank([10, 20, 30, 40], 4);
    expect(pct[3]).toBe(100);
    expect(seriesSpread([10, null, 30], [4, 5, 10])).toEqual([6, null, 20]);
    expect(seriesRatio([10, 20, 30], [2, 0, null])).toEqual([5, null, null]);
  });

  it("applies declarative transforms to raw series and timestamped Points", () => {
    const out = applyOverlayTransform([10, 12, 14, 16, 18], {
      fn: "bollinger",
      window: 3,
      k: 2,
    });
    expect(out.bands?.upper[4]).toBeGreaterThan(out.line[4]!);

    const points = [1000, 2000, 3000, 4000].map((timestamp, i) => ({
      timestamp,
      value: [100, 120, 90, 110][i]!,
    }));
    const transformed = transformPoints(points, { fn: "drawdown" });
    expect(transformed.unitSuffix).toBe("%");
    expect(transformed.line.map((p) => p.timestamp)).toEqual([1000, 2000, 3000, 4000]);
    expect(transformed.line[2]!.value).toBeCloseTo(-25, 6);
  });
});

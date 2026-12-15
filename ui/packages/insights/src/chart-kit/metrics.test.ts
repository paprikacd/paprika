import { describe, expect, it } from "vitest";
import {
  alignSeries,
  formatMetricValue,
  niceDomain,
  summarizeSeries,
} from "./metrics";

describe("chart-kit/metrics", () => {
  it("summarizes series truthfully and keeps empty/all-null series null instead of zero", () => {
    expect(summarizeSeries([null, undefined, Number.NaN])).toEqual({
      latest: null,
      previous: null,
      first: null,
      min: null,
      max: null,
      mean: null,
      stdDev: null,
      deltaAbs: null,
      deltaPct: null,
      observedCount: 0,
      missingCount: 3,
      coverageRatio: 0,
    });

    const summary = summarizeSeries([
      { timestamp: 1, value: 10 },
      { timestamp: 2, value: null },
      { timestamp: 3, value: 12 },
      { timestamp: 4, value: 15 },
    ]);
    expect(summary.first).toBe(10);
    expect(summary.previous).toBe(12);
    expect(summary.latest).toBe(15);
    expect(summary.min).toBe(10);
    expect(summary.max).toBe(15);
    expect(summary.deltaAbs).toBe(3);
    expect(summary.deltaPct).toBeCloseTo(25, 6);
    expect(summary.observedCount).toBe(3);
    expect(summary.missingCount).toBe(1);
    expect(summary.coverageRatio).toBeCloseTo(0.75, 6);
  });

  it("aligns asynchronous series as-of without lookahead or bridging past maxGapMs", () => {
    const primary = [
      { timestamp: 1000, value: 3.1 },
      { timestamp: 2000, value: 3.2 },
      { timestamp: 3000, value: 3.3 },
      { timestamp: 6000, value: 3.6 },
    ];
    const secondary = [
      { timestamp: 1000, value: 16.5 },
      { timestamp: 2500, value: null }, // explicit gap breaks carry-forward
      { timestamp: 3000, value: 17.2 },
    ];

    const aligned = alignSeries(primary, secondary, { maxGapMs: 1500 });
    expect(aligned).toEqual([
      { timestamp: 1000, primary: 3.1, secondary: 16.5 },
      { timestamp: 2000, primary: 3.2, secondary: 16.5 },
      { timestamp: 3000, primary: 3.3, secondary: 17.2 },
      { timestamp: 6000, primary: 3.6, secondary: null },
    ]);
  });

  it("computes clean nice axis domains and tick intervals", () => {
    const domain = niceDomain([16.4, 18.2, 20.5, null], { tickCount: 5 });
    expect(domain.min).toBeLessThanOrEqual(16.4);
    expect(domain.max).toBeGreaterThanOrEqual(20.5);
    expect(domain.ticks.length).toBeGreaterThanOrEqual(3);
    expect(domain.ticks[0]).toBe(domain.min);
    expect(domain.ticks[domain.ticks.length - 1]).toBe(domain.max);

    const zeroDomain = niceDomain([12, 18], { includeZero: true });
    expect(zeroDomain.min).toBe(0);
  });

  it("formats metric units and renders missing observations as em dash", () => {
    expect(formatMetricValue(null, "percent")).toBe("—");
    expect(formatMetricValue(16.84, "percent")).toBe("16.8%");
    expect(formatMetricValue(2.4, "pp", { signed: true })).toBe("+2.4pp");
    expect(formatMetricValue(-3.88, "currency")).toBe("-$3.88");
    expect(formatMetricValue(1.94, "sigma", { signed: true })).toBe("+1.94σ");
    expect(formatMetricValue(2_450_000, "compact")).toBe("2.5M");
    expect(formatMetricValue(145, "bps", { signed: true })).toBe("+145 bps");
  });
});

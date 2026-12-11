import { cleanup, fireEvent, render, screen } from "@testing-library/react";
import { afterEach, describe, expect, it } from "vitest";
import { ChartCursorProvider } from "./chart-cursor";
import { DashboardTimeZoneProvider } from "./dashboard-time-zone";
import { DashboardWindowProvider } from "./dashboard-window";
import { assignSeriesColors, seriesIdentity } from "./series-colors";
import { SmallMultiples, smallMultiplesDomains } from "./plugins/small-multiples";
import { TimeSeriesChart } from "./time-series-chart";
import type { QueryResult, Widget } from "./schema";

afterEach(cleanup);

const UTC_10_00 = Date.UTC(2026, 10, 11, 10, 0, 0);
const MINUTE = 60_000;
const UTC_10_30 = UTC_10_00 + 30 * MINUTE;

const latencyWidget: Widget = {
  id: "latency-p95",
  title: "Latency p95",
  type: "timeseries",
  providerId: "prometheus",
  query: 'histogram_quantile(0.95, rate(http_duration_bucket{service="checkout"}[5m]))',
  unit: "ms",
  layout: { x: 0, y: 0, w: 8, h: 4 },
};

const multiplesWidget: Widget = {
  id: "service-multiples",
  title: "Service tracks",
  type: "plugin",
  pluginId: "small-multiples",
  dataKind: "metrics",
  providerId: "prometheus",
  query: "http_requests_total",
  unit: "req/s",
  layout: { x: 0, y: 4, w: 8, h: 4 },
};

/** Study 05/06 fixture: 10:00–10:30 UTC (31 expected 1m samples), missing 10:22, 10:23, 10:24 (28 observed). */
function serviceFixturePoints() {
  const missing = new Set([22, 23, 24]);
  const points: { timestamp: number; value: number | null }[] = [];
  for (let m = 0; m <= 30; m++) {
    const ts = UTC_10_00 + m * MINUTE;
    if (missing.has(m)) continue;
    const value = m === 18 ? 284 : m === 30 ? 197 : 180 + (m % 5) * 4;
    points.push({ timestamp: ts, value });
  }
  return points;
}

describe("#257 series identity and authoritative shared time domains", () => {
  it("renders the 10:00-10:30 UTC service fixture (31 expected, 28 observed) with no strokes across 10:22-10:24", () => {
    const points = serviceFixturePoints();
    expect(points).toHaveLength(28);
    const series: NonNullable<QueryResult["series"]> = [
      { id: "svc:checkout:p95", name: "checkout p95", labels: { service: "checkout", quantile: "0.95" }, points },
    ];
    const { container } = render(
      <DashboardTimeZoneProvider timeZone="UTC">
        <DashboardWindowProvider value={{ rangeStart: UTC_10_00, rangeEnd: UTC_10_30 }}>
          <ChartCursorProvider>
            <TimeSeriesChart widget={latencyWidget} series={series} />
          </ChartCursorProvider>
        </DashboardWindowProvider>
      </DashboardTimeZoneProvider>,
    );

    const chart = container.querySelector("[data-time-domain-start]")!;
    expect(Number(chart.getAttribute("data-time-domain-start"))).toBe(UTC_10_00);
    expect(Number(chart.getAttribute("data-time-domain-end"))).toBe(UTC_10_30);
    expect(chart.getAttribute("data-plotted-samples")).toBe("28");

    // Missing 10:22-10:24 produces an explicit no-sample band (between 10:21 and 10:25) with no data stroke across it.
    const band = container.querySelector("[data-no-sample-band]");
    expect(band).not.toBeNull();
    expect(Number(band?.getAttribute("data-from"))).toBe(UTC_10_00 + 21 * MINUTE);
    expect(Number(band?.getAttribute("data-to"))).toBe(UTC_10_00 + 25 * MINUTE);
  });

  it("reserves unobserved leading and trailing time on authoritative bounds for sparse plots", () => {
    // Sparse series only has observations between 10:10 and 10:18 (4m cadence -> stale tail > 8m at 10:30).
    const sparse: NonNullable<QueryResult["series"]> = [
      {
        id: "svc:sparse",
        name: "sparse-svc",
        labels: { service: "sparse" },
        points: [
          { timestamp: UTC_10_00 + 10 * MINUTE, value: 42 },
          { timestamp: UTC_10_00 + 14 * MINUTE, value: 55 },
          { timestamp: UTC_10_00 + 18 * MINUTE, value: 48 },
        ],
      },
    ];

    const { container } = render(
      <DashboardTimeZoneProvider timeZone="UTC">
        <DashboardWindowProvider value={{ rangeStart: UTC_10_00, rangeEnd: UTC_10_30 }}>
          <TimeSeriesChart widget={latencyWidget} series={sparse} />
        </DashboardWindowProvider>
      </DashboardTimeZoneProvider>,
    );

    const chart = container.querySelector("[data-time-domain-start]")!;
    expect(Number(chart.getAttribute("data-time-domain-start"))).toBe(UTC_10_00);
    expect(Number(chart.getAttribute("data-time-domain-end"))).toBe(UTC_10_30);
    expect(container.querySelector("[data-leading-gap]")).not.toBeNull();
    expect(container.querySelector("[data-stale-tail]")).not.toBeNull();

    // Small multiples also honor authoritative bounds instead of collapsing to observed extent.
    const domain = smallMultiplesDomains(sparse, undefined, { start: UTC_10_00, end: UTC_10_30 });
    expect(domain?.start).toBe(UTC_10_00);
    expect(domain?.end).toBe(UTC_10_30);
  });

  it("assigns deterministic distinct colors to duplicate display labels with different stable IDs and preserves color across reorder", () => {
    const a = { id: "cluster-a/checkout", name: "checkout", labels: { service: "checkout" } };
    const b = { id: "cluster-b/checkout", name: "checkout", labels: { service: "checkout" } };
    expect(seriesIdentity(a)).not.toBe(seriesIdentity(b));

    const forward = assignSeriesColors([a, b]);
    const reversed = assignSeriesColors([b, a]);

    expect(forward[0].color).not.toBe(forward[1].color);
    expect(forward[0].color).toBe(reversed[1].color);
    expect(forward[1].color).toBe(reversed[0].color);
  });

  it("synchronizes small-multiples inspection by Unix timestamp across unequal cadences, never array index", () => {
    // Series A has 1-minute cadence (5 samples); Series B has 5-minute cadence (2 samples).
    const unequal: QueryResult = {
      series: [
        {
          id: "fast",
          name: "fast-1m",
          labels: { service: "fast" },
          points: [
            { timestamp: UTC_10_00, value: 10 },
            { timestamp: UTC_10_00 + MINUTE, value: 20 },
            { timestamp: UTC_10_00 + 2 * MINUTE, value: 30 },
            { timestamp: UTC_10_00 + 3 * MINUTE, value: 40 },
            { timestamp: UTC_10_00 + 5 * MINUTE, value: 50 },
          ],
        },
        {
          id: "slow",
          name: "slow-5m",
          labels: { service: "slow" },
          points: [
            { timestamp: UTC_10_00, value: 100 },
            { timestamp: UTC_10_00 + 5 * MINUTE, value: 200 },
          ],
        },
      ],
    };

    const { container } = render(
      <DashboardWindowProvider value={{ rangeStart: UTC_10_00, rangeEnd: UTC_10_00 + 5 * MINUTE }}>
        <ChartCursorProvider>
          <SmallMultiples widget={multiplesWidget} result={unequal} />
        </ChartCursorProvider>
      </DashboardWindowProvider>,
    );

    const plots = container.querySelectorAll<SVGSVGElement>("svg[role='group']");
    expect(plots).toHaveLength(2);

    // Focus the fast plot and step left from 10:05 to 10:03 (index 3 -> timestamp UTC_10_00 + 3*MINUTE)
    fireEvent.focus(plots[0]);
    fireEvent.keyDown(plots[0], { key: "ArrowLeft" });

    // Peer plot receives the exact shared cursor timestamp (10:03), not an array index.
    const peerCursor = plots[1].querySelector("[data-chart-cursor-time]");
    expect(peerCursor).not.toBeNull();
    expect(Number(peerCursor?.getAttribute("data-chart-cursor-time"))).toBe(UTC_10_00 + 3 * MINUTE);
  });

  it("renders cleanly across light and dark theme scopes without altering domain or identity semantics", () => {
    const points = serviceFixturePoints();
    const series: NonNullable<QueryResult["series"]> = [
      { id: "svc:checkout", name: "checkout", labels: { service: "checkout" }, points },
    ];
    for (const theme of ["light", "dark"] as const) {
      const { container, unmount } = render(
        <div data-gamma-theme={theme}>
          <DashboardWindowProvider value={{ rangeStart: UTC_10_00, rangeEnd: UTC_10_30 }}>
            <TimeSeriesChart widget={latencyWidget} series={series} />
          </DashboardWindowProvider>
        </div>,
      );
      expect(container.querySelector("[data-time-domain-start]")?.getAttribute("data-time-domain-start")).toBe(String(UTC_10_00));
      expect(container.querySelector("[data-no-sample-band]")).not.toBeNull();
      expect(screen.getByText("checkout")).toBeInTheDocument();
      unmount();
    }
  });
});

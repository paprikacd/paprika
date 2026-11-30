import { cleanup, render, waitFor } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";
import type { ReactNode } from "react";
import { DashboardCanvas } from "./canvas";
import { createQueryScheduler, createResolvedQueryFetcher, type QueryFetcher } from "./query";
import { createSeriesStore } from "./series-store";
import type { Dashboard, QueryRequest, QueryResult } from "./schema";

vi.mock("react-grid-layout", () => ({
  default: ({ children }: { children: ReactNode }) => <div>{children}</div>,
  useContainerWidth: () => ({ width: 1200, containerRef: { current: null }, mounted: true }),
  verticalCompactor: {},
}));

const T = 1_700_086_415;
const dashboard: Dashboard = {
  schemaVersion: 1, id: "store", title: "Store", timeRange: "24h", refreshInterval: 15,
  widgets: [{ id: "requests", title: "Requests", type: "timeseries", providerId: "prom", query: "requests", unit: "", layout: { x: 0, y: 0, w: 6, h: 4 } }],
};
const providers = [{ id: "prom", name: "Prometheus", type: "prometheus" as const, capabilities: ["metrics" as const] }];

/** A provider whose value at second t is t % 997, one point per step, in milliseconds as the backend returns them. */
function answer(request: QueryRequest): QueryResult {
  const points: { timestamp: number; value: number }[] = [];
  for (let t = request.start; t <= request.end; t += request.step) points.push({ timestamp: t * 1000, value: t % 997 });
  return { series: [{ name: "requests", labels: {}, points }] };
}

const plotted = (container: HTMLElement) => container.querySelector("svg.ts-chart");
const spans = (source: { mock: { calls: unknown[][] } }, from: number) =>
  source.mock.calls.slice(from).map(([request]) => (request as QueryRequest).end - (request as QueryRequest).start);

afterEach(() => {
  vi.unstubAllGlobals();
  cleanup();
});

describe("the series store on a live dashboard", () => {
  it("after two ticks a refresh asks only for the tail and the head, and the chart stays mounted", async () => {
    vi.stubGlobal("IntersectionObserver", undefined);
    let currentEnd = T;
    const source = vi.fn(async (request: QueryRequest) => answer(request));
    const scheduler = createQueryScheduler(source, { cacheTTL: 0 });
    const store = createSeriesStore(scheduler, { eligible: () => true, now: () => currentEnd });
    const fetcher = createResolvedQueryFetcher(store, request => request);
    const canvas = { dashboard, active: true, providers, fetcher, editing: false, onSelect: vi.fn(), onLayout: vi.fn() };
    const { container, rerender } = render(<DashboardCanvas {...canvas} end={T} />);
    await waitFor(() => expect(plotted(container)).not.toBeNull());
    await waitFor(() => expect(container.querySelector("[data-chart-entering]")).toBeNull(), { timeout: 2_000 });
    const chart = plotted(container);

    for (const end of [T + 15, T + 30]) {
      currentEnd = end;
      rerender(<DashboardCanvas {...canvas} end={end} />);
      await waitFor(() => expect(container.querySelector('[aria-busy="true"]')).toBeNull());
    }
    const calls = source.mock.calls.length;
    currentEnd = T + 45;
    rerender(<DashboardCanvas {...canvas} end={T + 45} />);
    await waitFor(() => expect(container.querySelector('[aria-busy="true"]')).toBeNull());
    const third = spans(source, calls);
    // The tail and the head are short; a self-check may ask for the full window once.
    expect(third.filter(span => span <= 600)).toHaveLength(2);
    expect(third.filter(span => span > 600).length).toBeLessThanOrEqual(1);
    expect(plotted(container)).toBe(chart);
  });

  it("a manual refresh rebuilds the scheduler and the store, so the next request asks for the full range again", async () => {
    vi.stubGlobal("IntersectionObserver", undefined);
    let currentEnd = T;
    const source = vi.fn(async (request: QueryRequest) => answer(request));
    const build = (): QueryFetcher => {
      const scheduler = createQueryScheduler(source, { cacheTTL: 0 });
      return createResolvedQueryFetcher(createSeriesStore(scheduler, { eligible: () => true, now: () => currentEnd }), request => request);
    };
    const canvas = { dashboard, active: true, providers, fetcher: build(), editing: false, onSelect: vi.fn(), onLayout: vi.fn() };
    const { container, rerender } = render(<DashboardCanvas {...canvas} end={T} />);
    await waitFor(() => expect(container.querySelector('[aria-busy="true"]')).toBeNull());
    currentEnd = T + 15;
    rerender(<DashboardCanvas {...canvas} end={T + 15} />);
    await waitFor(() => expect(container.querySelector('[aria-busy="true"]')).toBeNull());

    // A manual refresh builds a new fetcher, and with it an empty store.
    const before = source.mock.calls.length;
    currentEnd = T + 30;
    rerender(<DashboardCanvas {...canvas} fetcher={build()} end={T + 30} />);
    await waitFor(() => expect(source.mock.calls.length).toBeGreaterThan(before));
    expect(spans(source, before)[0]).toBe(86_400);
  });

  it("a prefetching tile asks at background priority", async () => {
    // An observer that never reports the tile on screen, so only idle prefetch can start its query.
    vi.stubGlobal("IntersectionObserver", class {
      observe() {}
      unobserve() {}
      disconnect() {}
    });
    const source = vi.fn(async (request: QueryRequest) => answer(request));
    const scheduler = createQueryScheduler(source, { cacheTTL: 0 });
    const fetcher = vi.fn(scheduler) as unknown as QueryFetcher;
    Object.assign(fetcher, { diagnostics: scheduler.diagnostics });
    const spy = fetcher as unknown as ReturnType<typeof vi.fn>;
    render(<DashboardCanvas dashboard={dashboard} active providers={providers} fetcher={fetcher} end={T} editing={false} onSelect={vi.fn()} onLayout={vi.fn()} />);
    await waitFor(() => expect(source).toHaveBeenCalledTimes(1), { timeout: 2_000 });
    const priorities = spy.mock.calls.map((call: unknown[]) => (call[2] as { priority?: string } | undefined)?.priority);
    expect(priorities).toContain("background");
  });
});

import { act, cleanup, render, screen, waitFor } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import type { ReactNode } from "react";
import { DashboardCanvas } from "./canvas";
import { createWidgetSnapshots, memorySnapshotBackend, type SnapshotBackend, type WidgetSnapshots } from "./snapshot-store";
import type { Dashboard, QueryRequest, QueryResult, Widget } from "./schema";

// The container width is fixed, so the grid layout renders every tile (as canvas-refresh-retention.test.tsx does).
vi.mock("react-grid-layout", () => ({
  default: ({ children }: { children: ReactNode }) => <div>{children}</div>,
  useContainerWidth: () => ({ width: 1200, containerRef: { current: null }, mounted: true }),
  verticalCompactor: {},
}));

const providers = [{ id: "prom", name: "Prometheus", type: "prometheus" as const, capabilities: ["metrics" as const] }];
const T0 = Date.UTC(2026, 10, 30, 14, 2);
const MINUTE = 60_000;

const timeseries = (id = "requests", query = "requests", extra: Partial<Widget> = {}): Widget =>
  ({ id, title: id, type: "timeseries", providerId: "prom", query, unit: "", layout: { x: 0, y: 0, w: 6, h: 4 }, ...extra } as Widget);
const dashboardOf = (widgets: Widget[], extra: Partial<Dashboard> = {}): Dashboard =>
  ({ schemaVersion: 1, id: "snap", title: "Snapshots", timeRange: "1h", refreshInterval: 0, widgets, ...extra }) as Dashboard;
// Samples end one minute before the range end (3600 s), so a saved result answers the window it says it does.
const series = (values: number[] = [1, 2, 3, 4]): QueryResult => ({
  series: [{ name: "requests", labels: {}, points: values.map((value, index) => ({ timestamp: 3_540_000 - (values.length - 1 - index) * 60_000, value })) }],
});

function deferred<T>() {
  let resolve!: (value: T) => void;
  const promise = new Promise<T>((yes) => { resolve = yes; });
  return { promise, resolve };
}

// Fetchers need an identity for a saved result to match a later canvas: the identity is the query, not the window.
function fetcherFor(answer: (request: QueryRequest) => Promise<QueryResult>) {
  const fetcher = vi.fn(async (request: QueryRequest) => answer(request));
  return Object.assign(fetcher, { requestIdentity: (request: QueryRequest) => JSON.stringify([request.providerId, request.query, request.kind]) });
}

const plotted = (container: HTMLElement) => container.querySelector("svg.ts-chart");
const tileOf = (container: HTMLElement, id: string) => container.querySelector<HTMLElement>(`article[data-widget-id="${id}"]`)!;

// Two stores on one backend: the first saves what the canvas shows, the second is a later page load that preloads it.
async function savedBy(backend: SnapshotBackend, at: number, dashboard: Dashboard, end: number, answer: (request: QueryRequest) => Promise<QueryResult>) {
  vi.setSystemTime(at);
  const first = createWidgetSnapshots({ backend, principal: "p", now: () => Date.now() });
  const fetcher = fetcherFor(answer);
  const view = render(<DashboardCanvas dashboard={dashboard} active providers={providers} fetcher={fetcher} end={end} editing={false} onSelect={vi.fn()} onLayout={vi.fn()} snapshots={first} />);
  await waitFor(() => expect(fetcher).toHaveBeenCalled());
  await act(async () => {});
  await act(async () => {});
  first.flush();
  view.unmount();
  first.dispose();
}

async function reload(backend: SnapshotBackend, at: number): Promise<WidgetSnapshots> {
  vi.setSystemTime(at);
  const second = createWidgetSnapshots({ backend, principal: "p", now: () => Date.now() });
  return second;
}

beforeEach(() => {
  vi.stubGlobal("IntersectionObserver", undefined);
  vi.useFakeTimers({ toFake: ["Date"] });
});

afterEach(() => {
  cleanup();
  vi.useRealTimers();
  vi.unstubAllGlobals();
});

describe("saved snapshots on the canvas", () => {
  it("paints a saved result at once and marks it stale until the live result settles", async () => {
    const backend = memorySnapshotBackend();
    const dashboard = dashboardOf([timeseries()]);
    await savedBy(backend, T0, dashboard, 3600, async () => series());

    const second = await reload(backend, T0 + 10 * MINUTE);
    await second.preload(dashboard.id);
    const live = deferred<QueryResult>();
    const view = render(<DashboardCanvas dashboard={dashboard} active providers={providers} fetcher={fetcherFor(() => live.promise)} end={3600} editing={false} onSelect={vi.fn()} onLayout={vi.fn()} snapshots={second} />);
    const tile = tileOf(view.container, "requests");
    expect(plotted(view.container)).not.toBeNull();
    expect(view.container.querySelector("[data-loading-family]")).toBeNull();
    expect(tile.getAttribute("data-stale")).toBe("true");
    expect(tile.querySelector("time")!.textContent).toMatch(/^as of \d\d:\d\d$/);
    expect(tile.getAttribute("data-attention")).toBe("pending");
    // The label overlays the end of the title line. It is the title block's last child, and the heading is a direct child of
    // that block, so no wrapper takes a row from the header.
    const label = tile.querySelector("time")!;
    const heading = tile.querySelector("h3")!;
    const titleBlock = heading.parentElement!;
    expect(titleBlock.className).toMatch(/tileTitle/);
    expect(titleBlock.contains(label)).toBe(true);
    expect(titleBlock.lastElementChild).toBe(label);
    expect(label).toHaveAttribute("aria-label", label.getAttribute("title"));

    live.resolve(series([5, 6, 7, 8]));
    await waitFor(() => expect(tile.hasAttribute("data-stale")).toBe(false));
    expect(tile.getAttribute("data-attention")).not.toBe("pending");
    expect(tile.querySelector("time")).toBeNull();
    second.dispose();
  });

  it("a stale breach does not raise attention", async () => {
    const backend = memorySnapshotBackend();
    const okBelow = { thresholds: [{ value: 0, status: "ok" }, { value: 5, status: "critical", label: "Breached" }] };
    const dashboard = dashboardOf([timeseries("load", "load", { type: "stat", unit: "%", options: okBelow } as Partial<Widget>)]);
    await savedBy(backend, T0, dashboard, 3600, async () => ({ series: [{ name: "load", labels: {}, points: [{ timestamp: 3_540_000, value: 9 }] }] }));

    const second = await reload(backend, T0 + 10 * MINUTE);
    await second.preload(dashboard.id);
    const live = deferred<QueryResult>();
    const view = render(<DashboardCanvas dashboard={dashboard} active providers={providers} fetcher={fetcherFor(() => live.promise)} end={3600} editing={false} onSelect={vi.fn()} onLayout={vi.fn()} snapshots={second} />);
    const tile = tileOf(view.container, "load");
    expect(tile.getAttribute("data-stale")).toBe("true");
    expect(tile.getAttribute("data-attention")).toBe("pending");
    expect(view.container.querySelector("[data-attention-strip]")).not.toBeNull();
    expect(screen.queryByRole("button", { name: /critical:/ })).toBeNull();

    // The live answer is back in the ok band, so the tile settles to ok and the saved breach is gone.
    live.resolve({ series: [{ name: "load", labels: {}, points: [{ timestamp: 3_540_000, value: 1 }] }] });
    await waitFor(() => expect(tile.getAttribute("data-attention")).toBe("ok"));
    expect(tile.hasAttribute("data-stale")).toBe(false);
    expect(screen.queryByRole("button", { name: /critical:/ })).toBeNull();
    second.dispose();
  });

  it("a restored result is dated and out of attention whatever its age", async () => {
    const backend = memorySnapshotBackend();
    const okBelow = { thresholds: [{ value: 0, status: "ok" }, { value: 5, status: "critical", label: "Breached" }] };
    const dashboard = dashboardOf([timeseries("load", "load", { type: "stat", unit: "%", options: okBelow } as Partial<Widget>)]);
    const sample = (value: number): QueryResult => ({ series: [{ name: "load", labels: {}, points: [{ timestamp: 3_540_000, value }] }] });
    await savedBy(backend, T0, dashboard, 3600, async () => sample(9));

    // Thirty seconds later is younger than the 90 s stale limit, yet the saved reading is still not a live one.
    const second = await reload(backend, T0 + 30_000);
    await second.preload(dashboard.id);
    const live = deferred<QueryResult>();
    const view = render(<DashboardCanvas dashboard={dashboard} active providers={providers} fetcher={fetcherFor(() => live.promise)} end={3600} editing={false} onSelect={vi.fn()} onLayout={vi.fn()} snapshots={second} />);
    const tile = tileOf(view.container, "load");
    expect(tile.getAttribute("data-stale")).toBe("true");
    expect(tile.querySelector("time[title^=\"Showing data from\"]")).not.toBeNull();
    expect(tile.getAttribute("data-attention")).toBe("pending");
    expect(screen.queryByRole("button", { name: /critical:/ })).toBeNull();
    expect(view.container.textContent).not.toMatch(/1 critical/);

    live.resolve(sample(9));
    await waitFor(() => expect(tile.hasAttribute("data-stale")).toBe(false));
    expect(tile.querySelector("time[title^=\"Showing data from\"]")).toBeNull();
    expect(tile.getAttribute("data-attention")).toBe("critical");
    second.dispose();
  });

  it("ignores a record saved for another query", async () => {
    const backend = memorySnapshotBackend();
    await savedBy(backend, T0, dashboardOf([timeseries("requests", "requests")]), 3600, async () => series());

    const second = await reload(backend, T0 + 10 * MINUTE);
    await second.preload(dashboardOf([]).id);
    // The widget keeps its id but asks a different query: the saved result answers another series and is not shown.
    const view = render(<DashboardCanvas dashboard={dashboardOf([timeseries("requests", "other")])} active providers={providers} fetcher={fetcherFor(() => new Promise<QueryResult>(() => {}))} end={3600} editing={false} onSelect={vi.fn()} onLayout={vi.fn()} snapshots={second} />);
    expect(plotted(view.container)).toBeNull();
    const tile = tileOf(view.container, "requests");
    expect(tile.hasAttribute("data-stale")).toBe(false);
    expect(tile.querySelector("time")).toBeNull();
    second.dispose();
  });

  it("draws no 'No samples since' band over time it has not loaded", async () => {
    const backend = memorySnapshotBackend();
    const dashboard = dashboardOf([timeseries("requests", "requests", { options: { staleAfterSeconds: 120 } } as Partial<Widget>)]);
    await savedBy(backend, T0, dashboard, 3600, async () => series());

    // Two hours later the same widget is shown over a window that ends two hours after the saved one.
    const second = await reload(backend, T0 + 120 * MINUTE);
    await second.preload(dashboard.id);
    const view = render(<DashboardCanvas dashboard={dashboard} active providers={providers} fetcher={fetcherFor(() => new Promise<QueryResult>(() => {}))} end={3600 + 7200} editing={false} onSelect={vi.fn()} onLayout={vi.fn()} snapshots={second} />);
    expect(plotted(view.container)).not.toBeNull();
    expect(tileOf(view.container, "requests").getAttribute("data-stale")).toBe("true");
    expect(view.container.querySelector("[data-stale-tail]")).toBeNull();
    expect(view.container.textContent).not.toMatch(/No samples since/);
    second.dispose();
  });

  it("saves a settled result and flushes it when the page is hidden", async () => {
    const backend = memorySnapshotBackend();
    const snapshots = createWidgetSnapshots({ backend, principal: "p" });
    const dashboard = dashboardOf([timeseries()]);
    let calls = 0;
    const fetcher = fetcherFor(async () => (calls++ === 0 ? series() : series([4, 1, 3, 2])));
    const view = render(<DashboardCanvas dashboard={dashboard} active providers={providers} fetcher={fetcher} end={3600} editing={false} onSelect={vi.fn()} onLayout={vi.fn()} snapshots={snapshots} />);
    await waitFor(() => expect(plotted(view.container)).not.toBeNull());
    // The first settled result is written at once; the second is held for the write interval.
    view.rerender(<DashboardCanvas dashboard={dashboard} active providers={providers} fetcher={fetcher} end={3630} editing={false} onSelect={vi.fn()} onLayout={vi.fn()} snapshots={snapshots} />);
    await waitFor(() => expect(fetcher).toHaveBeenCalledTimes(2));
    await act(async () => {});
    expect((await backend.load("p", dashboard.id))[0].end).toBe(3600);

    act(() => { window.dispatchEvent(new Event("pagehide")); });
    expect((await backend.load("p", dashboard.id))[0].end).toBe(3630);
    snapshots.dispose();
  });

  it("forgets a widget removed from the dashboard", async () => {
    const backend = memorySnapshotBackend();
    const snapshots = createWidgetSnapshots({ backend, principal: "p" });
    const kept = timeseries("kept", "kept");
    const removed = timeseries("removed", "removed");
    const fetcher = fetcherFor(async () => series());
    const view = render(<DashboardCanvas dashboard={dashboardOf([kept, removed])} active providers={providers} fetcher={fetcher} end={3600} editing={false} onSelect={vi.fn()} onLayout={vi.fn()} snapshots={snapshots} />);
    await waitFor(() => expect(tileOf(view.container, "removed").querySelector("svg.ts-chart")).not.toBeNull());
    snapshots.flush();
    expect((await backend.index()).map((entry) => entry.key[2]).sort()).toEqual(["kept", "removed"]);

    view.rerender(<DashboardCanvas dashboard={dashboardOf([kept])} active providers={providers} fetcher={fetcher} end={3600} editing={false} onSelect={vi.fn()} onLayout={vi.fn()} snapshots={snapshots} />);
    await waitFor(async () => expect((await backend.index()).map((entry) => entry.key[2])).toEqual(["kept"]));
    snapshots.dispose();
  });

  it("a stale stat shows no comparison until its live result settles", async () => {
    const backend = memorySnapshotBackend();
    const stat = timeseries("rate", "rate", { type: "stat", unit: "%", options: { compare: { window: "previous", good: "up" } } } as Partial<Widget>);
    const dashboard = dashboardOf([stat]);
    const sample = (value: number): QueryResult => ({ series: [{ name: "rate", labels: {}, points: [{ timestamp: 3_540_000, value }] }] });
    await savedBy(backend, T0, dashboard, 3600, async () => sample(9));

    const second = await reload(backend, T0 + 10 * MINUTE);
    await second.preload(dashboard.id);
    const live = deferred<QueryResult>();
    // The earlier window answers at once; only the displayed window waits for the live result.
    const answer = (request: QueryRequest) => (request.end === 3600 ? live.promise : Promise.resolve(sample(5)));
    const view = render(<DashboardCanvas dashboard={dashboard} active providers={providers} fetcher={fetcherFor(answer)} end={3600} editing={false} onSelect={vi.fn()} onLayout={vi.fn()} snapshots={second} />);
    const tile = tileOf(view.container, "rate");
    expect(tile.getAttribute("data-stale")).toBe("true");
    // The chip holds its loading slot: no change is shown, since the saved reading is not the window's.
    await act(async () => {});
    expect(view.container.querySelector('[data-stat-delta]:not([data-stat-delta="loading"])')).toBeNull();

    live.resolve(sample(9));
    await waitFor(() => expect(tile.hasAttribute("data-stale")).toBe(false));
    await waitFor(() => expect(view.container.querySelector('[data-stat-delta]:not([data-stat-delta="loading"])')).not.toBeNull());
    second.dispose();
  });

  it("a cold stale time series shows no breach summary until its live result settles", async () => {
    const backend = memorySnapshotBackend();
    const breaching = timeseries("load", "load", { options: { thresholds: [{ value: 0, status: "ok" }, { value: 5, status: "critical", label: "Breached" }] } } as Partial<Widget>);
    const dashboard = dashboardOf([breaching]);
    await savedBy(backend, T0, dashboard, 3600, async () => series([9, 9, 9, 9]));

    const second = await reload(backend, T0 + 10 * MINUTE);
    await second.preload(dashboard.id);
    const live = deferred<QueryResult>();
    const view = render(<DashboardCanvas dashboard={dashboard} active providers={providers} fetcher={fetcherFor(() => live.promise)} end={3600} editing={false} onSelect={vi.fn()} onLayout={vi.fn()} snapshots={second} />);
    expect(plotted(view.container)).not.toBeNull();
    expect(tileOf(view.container, "load").getAttribute("data-stale")).toBe("true");
    expect(view.container.querySelector("[data-breach-summary]")!.textContent).toBe("");

    live.resolve(series([9, 9, 9, 9]));
    await waitFor(() => expect(view.container.querySelector("[data-breach-summary]")!.textContent).not.toBe(""));
    second.dispose();
  });

  it("a warm tile reloading its own result keeps its live alarm while it is marked stale", async () => {
    vi.setSystemTime(T0);
    const dashboard = dashboardOf([timeseries("load", "load", { type: "stat", unit: "%", options: { thresholds: [{ value: 0, status: "ok" }, { value: 5, status: "critical", label: "Breached" }] } } as Partial<Widget>)]);
    const sample = (value: number): QueryResult => ({ series: [{ name: "load", labels: {}, points: [{ timestamp: 3_540_000, value }] }] });
    const later = deferred<QueryResult>();
    let calls = 0;
    const fetcher = fetcherFor(() => (calls++ === 0 ? Promise.resolve(sample(9)) : later.promise));
    const view = render(<DashboardCanvas dashboard={dashboard} active providers={providers} fetcher={fetcher} end={3600} editing={false} onSelect={vi.fn()} onLayout={vi.fn()} />);
    const tile = tileOf(view.container, "load");
    await waitFor(() => expect(tile.getAttribute("data-attention")).toBe("critical"));

    vi.setSystemTime(T0 + 10 * MINUTE);
    view.rerender(<DashboardCanvas dashboard={dashboard} active providers={providers} fetcher={fetcher} end={3630} editing={false} onSelect={vi.fn()} onLayout={vi.fn()} />);
    await waitFor(() => expect(tile.getAttribute("data-stale")).toBe("true"));
    expect(tile.querySelector("time")).not.toBeNull();
    expect(tile.getAttribute("data-attention")).toBe("critical");

    later.resolve(sample(9));
    await waitFor(() => expect(tile.hasAttribute("data-stale")).toBe(false));
    expect(tile.getAttribute("data-attention")).toBe("critical");
  });

  it("flushes pending results when the document becomes hidden", async () => {
    const backend = memorySnapshotBackend();
    const snapshots = createWidgetSnapshots({ backend, principal: "p" });
    const dashboard = dashboardOf([timeseries()]);
    let calls = 0;
    const fetcher = fetcherFor(async () => (calls++ === 0 ? series() : series([4, 1, 3, 2])));
    const view = render(<DashboardCanvas dashboard={dashboard} active providers={providers} fetcher={fetcher} end={3600} editing={false} onSelect={vi.fn()} onLayout={vi.fn()} snapshots={snapshots} />);
    await waitFor(() => expect(plotted(view.container)).not.toBeNull());
    view.rerender(<DashboardCanvas dashboard={dashboard} active providers={providers} fetcher={fetcher} end={3630} editing={false} onSelect={vi.fn()} onLayout={vi.fn()} snapshots={snapshots} />);
    await waitFor(() => expect(fetcher).toHaveBeenCalledTimes(2));
    await act(async () => {});
    expect((await backend.load("p", dashboard.id))[0].end).toBe(3600);

    Object.defineProperty(document, "hidden", { configurable: true, get: () => true });
    try {
      act(() => { document.dispatchEvent(new Event("visibilitychange")); });
    } finally {
      delete (document as { hidden?: boolean }).hidden;
    }
    expect((await backend.load("p", dashboard.id))[0].end).toBe(3630);
    snapshots.dispose();
  });

  it("a cold tile whose live result settled keeps its verdict when it reloads for a new window", async () => {
    const backend = memorySnapshotBackend();
    const dashboard = dashboardOf([timeseries("load", "load", { type: "stat", unit: "%", options: { thresholds: [{ value: 0, status: "ok" }, { value: 5, status: "critical", label: "Breached" }] } } as Partial<Widget>)]);
    const sample = (value: number): QueryResult => ({ series: [{ name: "load", labels: {}, points: [{ timestamp: 3_540_000, value }] }] });
    await savedBy(backend, T0, dashboard, 3600, async () => sample(9));

    const second = await reload(backend, T0 + 10 * MINUTE);
    await second.preload(dashboard.id);
    // The first answer is the live result for the saved window; the next window waits for the test to release it.
    const later = deferred<QueryResult>();
    let calls = 0;
    const fetcher = fetcherFor(() => (calls++ === 0 ? Promise.resolve(sample(9)) : later.promise));
    const view = render(<DashboardCanvas dashboard={dashboard} active providers={providers} fetcher={fetcher} end={3600} editing={false} onSelect={vi.fn()} onLayout={vi.fn()} snapshots={second} />);
    const tile = tileOf(view.container, "load");
    await waitFor(() => expect(tile.hasAttribute("data-stale")).toBe(false));
    expect(tile.getAttribute("data-attention")).toBe("critical");

    vi.setSystemTime(T0 + 20 * MINUTE);
    view.rerender(<DashboardCanvas dashboard={dashboard} active providers={providers} fetcher={fetcher} end={3630} editing={false} onSelect={vi.fn()} onLayout={vi.fn()} snapshots={second} />);
    await waitFor(() => expect(tile.getAttribute("data-stale")).toBe("true"));
    expect(tile.querySelector("time")).not.toBeNull();
    expect(tile.getAttribute("data-attention")).toBe("critical");
    later.resolve(sample(9));
    await waitFor(() => expect(tile.hasAttribute("data-stale")).toBe(false));
    second.dispose();
  });

  it("a warm stale time series keeps its breach words while its window reloads", async () => {
    vi.setSystemTime(T0);
    const dashboard = dashboardOf([timeseries("load", "load", { options: { thresholds: [{ value: 0, status: "ok" }, { value: 5, status: "critical", label: "Breached" }] } } as Partial<Widget>)]);
    const values: QueryResult = { series: [{ name: "load", labels: {}, points: [{ timestamp: 3_540_000, value: 9 }] }] };
    const later = deferred<QueryResult>();
    let calls = 0;
    const fetcher = fetcherFor(() => (calls++ === 0 ? Promise.resolve(values) : later.promise));
    const view = render(<DashboardCanvas dashboard={dashboard} active providers={providers} fetcher={fetcher} end={3600} editing={false} onSelect={vi.fn()} onLayout={vi.fn()} />);
    await waitFor(() => expect(view.container.querySelector("[data-breach-summary]")!.textContent).not.toBe(""));
    const words = view.container.querySelector("[data-breach-summary]")!.textContent;

    vi.setSystemTime(T0 + 10 * MINUTE);
    view.rerender(<DashboardCanvas dashboard={dashboard} active providers={providers} fetcher={fetcher} end={3630} editing={false} onSelect={vi.fn()} onLayout={vi.fn()} />);
    await waitFor(() => expect(tileOf(view.container, "load").getAttribute("data-stale")).toBe("true"));
    expect(view.container.querySelector("[data-breach-summary]")!.textContent).toBe(words);
    later.resolve(values);
  });

  it("does not claim 'Loading the latest.' on a restored tile paused off-screen", async () => {
    const backend = memorySnapshotBackend();
    const dashboard = dashboardOf([timeseries()]);
    await savedBy(backend, T0, dashboard, 3600, async () => series());

    // Simulate an IntersectionObserver reporting this tile off-screen so no query runs.
    class OffscreenObserver {
      callback: IntersectionObserverCallback;
      constructor(callback: IntersectionObserverCallback) { this.callback = callback; }
      observe(target: Element) {
        this.callback([{ isIntersecting: false, target } as IntersectionObserverEntry], this as unknown as IntersectionObserver);
      }
      disconnect() {}
      unobserve() {}
      takeRecords() { return []; }
      root = null;
      rootMargin = "";
      thresholds = [];
    }
    vi.stubGlobal("IntersectionObserver", OffscreenObserver);

    const second = await reload(backend, T0 + 10 * MINUTE);
    await second.preload(dashboard.id);
    const fetcher = fetcherFor(async () => series([9, 8, 7, 6]));
    const view = render(<DashboardCanvas dashboard={dashboard} active providers={providers} fetcher={fetcher} end={3600} editing={false} onSelect={vi.fn()} onLayout={vi.fn()} snapshots={second} />);
    const tile = tileOf(view.container, "requests");
    expect(tile.getAttribute("data-stale")).toBe("true");
    const label = tile.querySelector("time")!;
    expect(label.getAttribute("title")).toMatch(/Waiting until visible to refresh\./);
    expect(label.getAttribute("title")).not.toMatch(/Loading the latest\./);
    expect(fetcher).not.toHaveBeenCalled();
    second.dispose();
  });
});

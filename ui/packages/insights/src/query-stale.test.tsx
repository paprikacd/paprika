import { act, cleanup, renderHook, waitFor } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";
import { useWidgetQuery, type QueryFetcher, type QueryRetention, type RetainedQuery } from "./query";
import type { QueryRequest, QueryResult, Widget } from "./schema";

const widget: Widget = {
  id: "latency",
  title: "API latency",
  type: "timeseries",
  providerId: "prometheus",
  query: "latency",
  unit: "ms",
  layout: { x: 0, y: 0, w: 6, h: 4 },
};
const bounds = { start: 1000, end: 2000, step: 15 };
const ahead = { start: 600, end: 4200, step: 15 };
const valued = (value: number): QueryResult => ({ series: [{ name: "api", labels: {}, points: [{ timestamp: 1000, value }] }] });
const old = valued(12);
const fresh = valued(34);

function deferred<T>() {
  let resolve!: (value: T) => void;
  const promise = new Promise<T>((yes) => { resolve = yes; });
  return { promise, resolve };
}

afterEach(() => {
  cleanup();
  vi.useRealTimers();
  vi.restoreAllMocks();
});

/** Runs the hook once, live, and returns the record it writes. The record carries the hook's own series string and request key. */
async function liveRecord(w: Widget, fetcher: QueryFetcher): Promise<RetainedQuery> {
  let written: RetainedQuery | undefined;
  const retention: QueryRetention = { read: () => written, write: (value) => { written = value; } };
  const live = renderHook(() => useWidgetQuery(w, { ...bounds, fetcher, retention }));
  await waitFor(() => expect(live.result.current.data).toBeDefined());
  live.unmount();
  return written!;
}

/** A host slot that keeps one record, as the insights app does between mounts. */
function keep(initial?: RetainedQuery) {
  const store = { record: initial as RetainedQuery | undefined };
  const retention: QueryRetention = { read: () => store.record, write: (value) => { store.record = value; } };
  return { store, retention };
}

describe("widget query age", () => {
  it("is stale while it shows a ten-minute-old result and the request has not settled", async () => {
    const series = (await liveRecord(widget, vi.fn(async () => old))).series;
    const pending = deferred<QueryResult>();
    const fetcher: QueryFetcher = vi.fn(() => pending.promise);
    const { store, retention } = keep({ series, unidentified: fetcher, result: old, shown: { asOf: Date.now() - 600_000, start: 0, end: 3600 } });
    const { result } = renderHook(() => useWidgetQuery(widget, { ...ahead, fetcher, retention }));
    expect(result.current).toMatchObject({ data: old, stale: true, shownEnd: 3600, loading: true });
    expect(result.current.asOf).toBe(store.record?.shown?.asOf);
    await act(async () => pending.resolve(fresh));
    expect(result.current).toMatchObject({ data: fresh, stale: false, shownEnd: 4200, loading: false });
    expect(store.record?.shown).toMatchObject({ start: 600, end: 4200 });
  });

  it("is stale while it shows a result dated well ahead of the clock", async () => {
    const series = (await liveRecord(widget, vi.fn(async () => old))).series;
    const pending = deferred<QueryResult>();
    const fetcher: QueryFetcher = vi.fn(() => pending.promise);
    const { retention } = keep({ series, unidentified: fetcher, result: old, shown: { asOf: Date.now() + 10 * 60_000, start: 0, end: 3600 } });
    const { result } = renderHook(() => useWidgetQuery(widget, { ...ahead, fetcher, retention }));
    expect(result.current).toMatchObject({ data: old, stale: true, loading: true });
    await act(async () => pending.resolve(fresh));
    expect(result.current).toMatchObject({ data: fresh, stale: false });
  });

  it("is not stale for a result that settled 20 s ago", async () => {
    const series = (await liveRecord(widget, vi.fn(async () => old))).series;
    const pending = deferred<QueryResult>();
    const fetcher: QueryFetcher = vi.fn(() => pending.promise);
    const { retention } = keep({ series, unidentified: fetcher, result: old, shown: { asOf: Date.now() - 20_000, start: 0, end: 3600 } });
    const { result } = renderHook(() => useWidgetQuery(widget, { ...ahead, fetcher, retention }));
    expect(result.current).toMatchObject({ data: old, stale: false, shownEnd: 3600, loading: true });
    // The load has started by now: the age is judged again at the start of the load, and it is still fresh.
    await act(async () => {});
    expect(fetcher).toHaveBeenCalledTimes(1);
    expect(result.current).toMatchObject({ data: old, stale: false, shownEnd: 3600, loading: true });
    await act(async () => pending.resolve(fresh));
    expect(result.current).toMatchObject({ data: fresh, stale: false, loading: false });
  });

  it("is not stale across an ordinary refresh tick", async () => {
    const series = (await liveRecord(widget, vi.fn(async () => fresh))).series;
    vi.useFakeTimers();
    const tick = deferred<QueryResult>();
    // The first load settles at once; the ordinary tick (a window move) stays in flight until the test resolves it.
    const fetcher: QueryFetcher = vi.fn().mockResolvedValueOnce(fresh).mockImplementation(() => tick.promise);
    const { retention } = keep({ series, unidentified: fetcher, result: old, shown: { asOf: Date.now() - 5_000, start: 0, end: 3600 } });
    // A debounced window move holds the load back, so the state of the request change is observable before the load starts.
    const { result, rerender } = renderHook(({ end }) => useWidgetQuery(widget, { ...bounds, end, fetcher, retention, debounceMs: 350 }), { initialProps: { end: 2000 } });
    await act(async () => { await vi.advanceTimersByTimeAsync(350); });
    expect(result.current).toMatchObject({ data: fresh, stale: false });
    await act(async () => { await vi.advanceTimersByTimeAsync(30_000); });
    rerender({ end: 2600 });
    await act(async () => { await vi.advanceTimersByTimeAsync(0); });
    // The window moved, and the result on screen is 30 s old: busy and not stale, before and after the load starts.
    expect(result.current).toMatchObject({ data: fresh, stale: false, loading: true });
    expect(fetcher).toHaveBeenCalledTimes(1);
    await act(async () => { await vi.advanceTimersByTimeAsync(350); });
    expect(fetcher).toHaveBeenCalledTimes(2);
    expect(result.current).toMatchObject({ data: fresh, stale: false, loading: true });
    await act(async () => tick.resolve(valued(99)));
    expect(result.current).toMatchObject({ data: valued(99), stale: false, loading: false });
  });

  it("becomes stale when a paused tile resumes after ten minutes, until the load settles", async () => {
    vi.useFakeTimers();
    vi.spyOn(document, "hidden", "get").mockReturnValue(false);
    const pending = deferred<QueryResult>();
    const fetcher: QueryFetcher = vi.fn().mockResolvedValueOnce(old).mockImplementation(() => pending.promise);
    const { store, retention } = keep();
    const { result, rerender } = renderHook(
      ({ enabled }) => useWidgetQuery(widget, { ...bounds, fetcher, retention, refreshInterval: 10_000, enabled }),
      { initialProps: { enabled: true } },
    );
    await act(async () => { await vi.advanceTimersByTimeAsync(0); });
    expect(result.current).toMatchObject({ data: old, stale: false });
    rerender({ enabled: false });
    await act(async () => { await vi.advanceTimersByTimeAsync(600_000); });
    rerender({ enabled: true });
    await act(async () => { await vi.advanceTimersByTimeAsync(0); });
    expect(result.current).toMatchObject({ data: old, stale: true, loading: true });
    await act(async () => pending.resolve(fresh));
    expect(result.current).toMatchObject({ data: fresh, stale: false, loading: false });
    expect(store.record?.shown?.asOf).toBe(Date.now());
  });

  it("shows a kept result for the new series when the series changes, and judges its age", async () => {
    const workerWidget: Widget = { ...widget, query: "worker" };
    const workerValue = valued(56);
    const workerRecord = await liveRecord(workerWidget, vi.fn(async () => workerValue));
    const pending = deferred<QueryResult>();
    const fetcher: QueryFetcher = vi.fn((request: QueryRequest) => (request.query === "worker" ? pending.promise : Promise.resolve(old)));
    // The kept record is the worker series; writes go nowhere, so the api load cannot replace it.
    const retention: QueryRetention = { read: () => ({ ...workerRecord, unidentified: fetcher, request: undefined, shown: { asOf: Date.now() - 600_000, start: 0, end: 3600 } }), write: () => {} };
    const { result, rerender } = renderHook(
      ({ value }: { value: Widget }) => useWidgetQuery(value, { ...bounds, fetcher, retention }),
      { initialProps: { value: widget } },
    );
    await waitFor(() => expect(result.current.data).toEqual(old));
    rerender({ value: workerWidget });
    await waitFor(() => expect(result.current.data).toBe(workerValue));
    expect(result.current).toMatchObject({ data: workerValue, stale: true, shownEnd: 3600, loading: true });
    await act(async () => pending.resolve(valued(78)));
    expect(result.current).toMatchObject({ data: valued(78), stale: false, loading: false });
  });

  it("starts empty when the kept result belongs to another series", async () => {
    // Series A is mounted; the host keeps a result for series C. The tile then moves to series B, which C does not match.
    const thirdWidget: Widget = { ...widget, query: "third" };
    const thirdRecord = await liveRecord(thirdWidget, vi.fn(async () => valued(56)));
    const pendingB = deferred<QueryResult>();
    const fetcher: QueryFetcher = vi.fn((request: QueryRequest) => (request.query === "latency" ? Promise.resolve(old) : pendingB.promise));
    const kept: RetainedQuery = { ...thirdRecord, unidentified: fetcher, request: undefined, shown: { asOf: Date.now() - 600_000, start: 0, end: 3600 } };
    const retention: QueryRetention = { read: () => kept, write: () => {} };
    const otherWidget: Widget = { ...widget, query: "worker" };
    const { result, rerender } = renderHook(
      ({ value }: { value: Widget }) => useWidgetQuery(value, { ...bounds, fetcher, retention }),
      { initialProps: { value: widget } },
    );
    await waitFor(() => expect(result.current.data).toEqual(old));
    rerender({ value: otherWidget });
    await act(async () => {});
    // Series B's load is pending, and the kept series C result is not shown for it.
    expect(fetcher).toHaveBeenLastCalledWith(expect.objectContaining({ query: "worker" }), expect.any(AbortSignal));
    expect(result.current).toMatchObject({ data: undefined, stale: false, loading: true });
    expect(result.current.asOf).toBeUndefined();
    expect(result.current.shownEnd).toBeUndefined();
    await act(async () => pendingB.resolve(valued(78)));
    expect(result.current).toMatchObject({ data: valued(78), stale: false, loading: false });
  });

  it("keeps the shown window and age when a run revokes the kept request", async () => {
    const pending = deferred<QueryResult>();
    const fetcher: QueryFetcher = vi.fn().mockResolvedValueOnce(old).mockImplementation(() => pending.promise);
    const live = await liveRecord(widget, fetcher);
    const shown = { asOf: Date.now() - 600_000, start: 1000, end: 2000 };
    const { store, retention } = keep({ ...live, shown });
    const { result } = renderHook(() => useWidgetQuery(widget, { ...bounds, fetcher, retention }));
    expect(result.current).toMatchObject({ data: old, stale: false });
    expect(store.record?.request).toBeDefined();
    act(() => result.current.refresh());
    expect(store.record?.request).toBeUndefined();
    expect(store.record?.shown).toEqual(shown);
    expect(result.current).toMatchObject({ data: old, stale: true, shownEnd: 2000, loading: true });
  });

  it("is stale without loading when a paused tile holds a ten-minute-old result", async () => {
    const paused: QueryFetcher = vi.fn(async () => fresh);
    const live = await liveRecord(widget, vi.fn(async () => old));
    const { retention } = keep({ ...live, unidentified: paused, request: undefined, shown: { asOf: Date.now() - 600_000, start: 1000, end: 2000 } });
    const { result } = renderHook(() => useWidgetQuery(widget, { ...bounds, fetcher: paused, retention, enabled: false }));
    await act(async () => {});
    expect(result.current).toMatchObject({ data: old, stale: true, loading: false });
    expect(paused).not.toHaveBeenCalled();
  });
});

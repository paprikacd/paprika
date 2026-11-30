import { act, renderHook } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import type { InsightsClient } from "../client";
import { newDashboard, type Dashboard, type Provider, type QueryRequest, type QueryResult } from "../schema";
import { useDashboardData } from "./use-dashboard-data";
import { liveBackend, type WorkspaceBackend } from "./workspace-backend";

const T = 1_700_086_415;
const DAY = 86_400;
const STEP = 300;

/** One point per step, in milliseconds, with value t % 997 at second t. */
function answer(request: QueryRequest): QueryResult {
  const points: { timestamp: number; value: number }[] = [];
  for (let t = request.start; t <= request.end; t += request.step) points.push({ timestamp: t * 1000, value: t % 997 });
  return { series: [{ name: "requests", labels: {}, points }] };
}

const timed: Provider = { id: "prom", name: "Prometheus", type: "prometheus", capabilities: ["metrics"], minStepSeconds: 15 } as Provider;
const untimed: Provider = { id: "prom", name: "Prometheus", type: "prometheus", capabilities: ["metrics"] } as Provider;
const viewDashboard = { ...newDashboard(), timeRange: "24h" } as Dashboard;

interface Props {
  backend: WorkspaceBackend;
  end: number;
  providers: Provider[];
  refreshedAt: number;
  queryRevision: number;
  variableValues: Record<string, string>;
}

/** The hook takes positional arguments; this is the order of its parameters. */
function args(p: Props) {
  return [p.backend, p.end, "ada", p.providers, null, false, p.queryRevision, p.refreshedAt, [], "ready", p.variableValues, viewDashboard] as unknown as Parameters<typeof useDashboardData>;
}

function request(end: number): QueryRequest {
  return { providerId: "prom", kind: "metrics", query: "requests", start: end - DAY, end, step: STEP } as QueryRequest;
}

let source: ReturnType<typeof vi.fn<(request: QueryRequest) => Promise<QueryResult>>>;

function setup(seriesStore: boolean, providers: Provider[] = [timed]) {
  source = vi.fn(async (r: QueryRequest) => answer(r));
  const backend = liveBackend({ query: source } as unknown as InsightsClient, { seriesStore });
  const initial: Props = { backend, end: T, providers, refreshedAt: 0, queryRevision: 0, variableValues: {} };
  const hook = renderHook((p: Props) => useDashboardData(...args(p)), { initialProps: initial });
  return { ...hook, initial };
}

/** Three ticks 15 s apart; each sets the clock first, so the store's own clock follows the window. */
async function tick(result: { current: ReturnType<typeof useDashboardData> }, end: number) {
  vi.setSystemTime(end * 1000);
  await act(async () => { await result.current[2](request(end), new AbortController().signal); });
}

const spans = (from = 0) => source.mock.calls.slice(from).map(([r]) => r.end - r.start);

beforeEach(() => {
  vi.useFakeTimers({ toFake: ["Date"] });
  vi.setSystemTime(T * 1000);
});

afterEach(() => {
  vi.useRealTimers();
});

describe("useDashboardData wiring", () => {
  it("with the store on, the third tick asks only for a short tail and head", async () => {
    const { result } = setup(true);
    await tick(result, T);
    await tick(result, T + 15);
    const before = source.mock.calls.length;
    await tick(result, T + 30);
    const third = spans(before);
    expect(third.filter(span => span <= 600).length).toBeGreaterThanOrEqual(2);
  });

  it("a provider that loads after the first render makes its requests eligible", async () => {
    const { result, rerender, initial } = setup(true, []);
    await tick(result, T);
    rerender({ ...initial, providers: [timed] });
    await tick(result, T + 15);
    await tick(result, T + 30);
    const before = source.mock.calls.length;
    await tick(result, T + 45);
    expect(spans(before).filter(span => span <= 600).length).toBeGreaterThanOrEqual(2);
  });

  it("a provider without a minimum step never uses the store, so every call spans the full range", async () => {
    const { result } = setup(true, [untimed]);
    await tick(result, T);
    await tick(result, T + 15);
    await tick(result, T + 30);
    expect(spans()).toEqual([DAY, DAY, DAY]);
  });

  it("with the store off, every tick spans the full range", async () => {
    const { result } = setup(false);
    await tick(result, T);
    await tick(result, T + 15);
    await tick(result, T + 30);
    expect(spans()).toEqual([DAY, DAY, DAY]);
  });

  it("a provider load does not rebuild the scheduler or the store, and neither does a variable change", () => {
    const { result, rerender, initial } = setup(true);
    const revision = result.current[2].requestRevision;
    rerender({ ...initial, providers: [{ ...timed }] });
    expect(result.current[2].requestRevision).toBe(revision);
    rerender({ ...initial, providers: [{ ...timed }], variableValues: { env: "prod" } });
    expect(result.current[2].requestRevision).toBe(revision);
  });

  it("a refresh or a query revision rebuilds the scheduler and the store", () => {
    const { result, rerender, initial } = setup(true);
    const revision = result.current[2].requestRevision;
    rerender({ ...initial, refreshedAt: 1 });
    const refreshed = result.current[2].requestRevision;
    expect(refreshed).not.toBe(revision);
    rerender({ ...initial, refreshedAt: 1, queryRevision: 1 });
    expect(result.current[2].requestRevision).not.toBe(refreshed);
  });

  it("after a refresh the next call spans the full range again, because the store was emptied", async () => {
    const { result, rerender, initial } = setup(true);
    await tick(result, T);
    await tick(result, T + 15);
    await tick(result, T + 30);
    rerender({ ...initial, refreshedAt: 1 });
    const before = source.mock.calls.length;
    await tick(result, T + 45);
    expect(spans(before)[0]).toBe(DAY);
    expect(spans(before).every(span => span === DAY)).toBe(true);
  });
});

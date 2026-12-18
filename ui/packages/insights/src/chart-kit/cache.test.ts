import { describe, expect, it, vi } from "vitest";
import { createSeriesCache } from "./cache";

describe("chart-kit/cache", () => {
  it("coalesces concurrent in-flight requests and caches fresh hits", async () => {
    let clock = 1_000;
    const cache = createSeriesCache<number[]>({
      ttlMs: 5_000,
      now: () => clock,
    });
    let resolveFetch!: (v: number[]) => void;
    const fetcher = vi.fn(
      () => new Promise<number[]>((resolve) => { resolveFetch = resolve; }),
    );

    const p1 = cache.getOrFetch("PLS:1y", fetcher);
    const p2 = cache.getOrFetch("PLS:1y", fetcher);
    expect(fetcher).toHaveBeenCalledTimes(1);

    resolveFetch([1, 2, 3]);
    expect(await Promise.all([p1, p2])).toEqual([[1, 2, 3], [1, 2, 3]]);

    // Fresh hit within TTL does not refetch
    clock = 4_000;
    expect(await cache.getOrFetch("PLS:1y", fetcher)).toEqual([1, 2, 3]);
    expect(fetcher).toHaveBeenCalledTimes(1);

    const stats = cache.getStats();
    expect(stats.misses).toBe(1);
    expect(stats.coalesced).toBe(1);
    expect(stats.hits).toBe(1);
    expect(stats.hitRate).toBeCloseTo(2 / 3, 6);
  });

  it("supports stale-while-revalidate and never caches rejected promises", async () => {
    let clock = 0;
    const cache = createSeriesCache<string>({
      ttlMs: 1_000,
      staleTtlMs: 5_000,
      now: () => clock,
    });

    const failing = vi.fn(async () => {
      throw new Error("transient");
    });
    await expect(cache.getOrFetch("bad", failing)).rejects.toThrow("transient");
    expect(cache.peek("bad")).toBeUndefined();

    expect(await cache.getOrFetch("k", async () => "v1")).toBe("v1");

    // Inside stale window: returns v1 immediately and refreshes to v2 in background
    clock = 2_000;
    const refresh = vi.fn(async () => "v2");
    expect(await cache.getOrFetch("k", refresh)).toBe("v1");
    expect(refresh).toHaveBeenCalledTimes(1);
    await Promise.resolve();
    await Promise.resolve();

    expect(cache.peek("k")).toBe("v2");
    expect(cache.getStats().staleHits).toBe(1);
  });

  it("evicts least-recently-used entries when maxEntries is exceeded", async () => {
    const cache = createSeriesCache<number>({ maxEntries: 2, ttlMs: 60_000 });
    cache.set("a", 1);
    cache.set("b", 2);
    expect(cache.peek("a")).toBe(1); // touch a so b is LRU
    cache.set("c", 3);
    expect(cache.peek("b")).toBeUndefined();
    expect(cache.peek("a")).toBe(1);
    expect(cache.peek("c")).toBe(3);
    expect(cache.getStats().evictions).toBe(1);
  });
});

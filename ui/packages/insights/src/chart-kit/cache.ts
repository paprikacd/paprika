// Lightweight LRU + TTL + stale-while-revalidate + in-flight request deduplication cache
// for dashboard series and telemetry queries. Zero React, zero DOM, zero runtime dependencies.

export interface SeriesCacheOptions<V> {
  /** Fresh lifetime in milliseconds. Defaults to 60_000 (1 minute). */
  ttlMs?: number;
  /**
   * Optional additional stale-while-revalidate window in milliseconds beyond ttlMs.
   * When > 0, reads inside (ttlMs, ttlMs + staleTtlMs] return the cached value
   * immediately and refresh in the background without blocking paint.
   */
  staleTtlMs?: number;
  /** Maximum number of entries retained in LRU order. Defaults to 256. */
  maxEntries?: number;
  /** Optional clock override for deterministic tests. */
  now?: () => number;
  /** Optional guard deciding whether a resolved value should be cached. */
  shouldCache?: (value: V) => boolean;
}

export interface SeriesCacheStats {
  hits: number;
  misses: number;
  coalesced: number;
  staleHits: number;
  evictions: number;
  size: number;
  hitRate: number;
}

interface CacheEntry<V> {
  value: V;
  freshUntil: number;
  staleUntil: number;
}

export interface SeriesCache<V> {
  getOrFetch: (key: string, fetcher: () => Promise<V>) => Promise<V>;
  peek: (key: string) => V | undefined;
  set: (key: string, value: V) => void;
  delete: (key: string) => boolean;
  clear: () => void;
  getStats: () => SeriesCacheStats;
}

/**
 * Create a bounded LRU/TTL cache with in-flight promise coalescing and optional
 * stale-while-revalidate. Rejections are never cached so transient failures retry cleanly.
 */
export function createSeriesCache<V>(
  options: SeriesCacheOptions<V> = {},
): SeriesCache<V> {
  const ttlMs = Math.max(0, options.ttlMs ?? 60_000);
  const staleTtlMs = Math.max(0, options.staleTtlMs ?? 0);
  const maxEntries = Math.max(1, Math.floor(options.maxEntries ?? 256));
  const now = options.now ?? (() => Date.now());
  const shouldCache = options.shouldCache ?? ((value: V) => value !== undefined);

  const entries = new Map<string, CacheEntry<V>>();
  const inFlight = new Map<string, Promise<V>>();

  let hits = 0;
  let misses = 0;
  let coalesced = 0;
  let staleHits = 0;
  let evictions = 0;

  function touch(key: string, entry: CacheEntry<V>) {
    entries.delete(key);
    entries.set(key, entry);
  }

  function write(key: string, value: V) {
    if (!shouldCache(value)) return;
    const t = now();
    entries.delete(key);
    entries.set(key, {
      value,
      freshUntil: t + ttlMs,
      staleUntil: t + ttlMs + staleTtlMs,
    });
    while (entries.size > maxEntries) {
      const oldest = entries.keys().next().value;
      if (oldest === undefined) break;
      entries.delete(oldest);
      evictions++;
    }
  }

  function startFetch(key: string, fetcher: () => Promise<V>): Promise<V> {
    const existing = inFlight.get(key);
    if (existing) {
      coalesced++;
      return existing;
    }
    let raw: Promise<V>;
    try {
      raw = Promise.resolve(fetcher());
    } catch (error) {
      return Promise.reject(error);
    }
    const promise = raw
      .then((value) => {
        write(key, value);
        return value;
      })
      .finally(() => {
        inFlight.delete(key);
      });
    inFlight.set(key, promise);
    return promise;
  }

  return {
    async getOrFetch(key: string, fetcher: () => Promise<V>): Promise<V> {
      const t = now();
      const entry = entries.get(key);
      if (entry) {
        if (t <= entry.freshUntil) {
          hits++;
          touch(key, entry);
          return entry.value;
        }
        if (t <= entry.staleUntil) {
          staleHits++;
          touch(key, entry);
          if (!inFlight.has(key)) {
            startFetch(key, fetcher).catch(() => undefined);
          }
          return entry.value;
        }
        entries.delete(key);
      }

      const existing = inFlight.get(key);
      if (existing) {
        coalesced++;
        return existing;
      }

      misses++;
      return startFetch(key, fetcher);
    },

    peek(key: string): V | undefined {
      const entry = entries.get(key);
      if (!entry) return undefined;
      if (now() > entry.staleUntil) {
        entries.delete(key);
        return undefined;
      }
      touch(key, entry);
      return entry.value;
    },

    set(key: string, value: V) {
      write(key, value);
    },

    delete(key: string): boolean {
      return entries.delete(key);
    },

    clear() {
      entries.clear();
      inFlight.clear();
    },

    getStats(): SeriesCacheStats {
      const lookups = hits + staleHits + coalesced + misses;
      return {
        hits,
        misses,
        coalesced,
        staleHits,
        evictions,
        size: entries.size,
        hitRate: lookups > 0 ? (hits + staleHits + coalesced) / lookups : 0,
      };
    },
  };
}

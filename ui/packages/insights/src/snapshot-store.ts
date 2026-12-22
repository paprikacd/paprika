import type { RetainedQuery } from "./query"
import type { QueryResult } from "./schema"

/** A saved result older than this is never shown and is removed when the store opens. */
export const SNAPSHOT_MAX_AGE_MS = 24 * 60 * 60 * 1000
/** A result whose JSON is larger than this is not saved. */
export const SNAPSHOT_MAX_ENTRY_BYTES = 1024 * 1024
/** The saved results of one principal together stay under this size. */
export const SNAPSHOT_MAX_TOTAL_BYTES = 32 * 1024 * 1024
/** A widget is written at most once in this interval; a later offer waits for the next write or a flush. */
export const SNAPSHOT_WRITE_INTERVAL_MS = 30_000
/** A preload stops waiting for the backend after this long and paints without the saved data. */
export const SNAPSHOT_PRELOAD_WAIT_MS = 100
/** A record dated further ahead of the clock than this was saved under a fast clock, and is treated as old. */
export const SNAPSHOT_MAX_FUTURE_MS = 60_000

export type SnapshotKey = readonly [principal: string, dashboardId: string, widgetId: string]

export interface SnapshotRecord {
  format: 1
  principal: string
  dashboardId: string
  widgetId: string
  series: string
  /** Without diagnostics. */
  result: QueryResult
  asOf: number
  start: number
  end: number
  /** Length of the result as JSON. */
  bytes: number
}

/**
 * Storage for snapshot records. Every method may reject; the store swallows
 * the failure and behaves as if it held nothing.
 */
export interface SnapshotBackend {
  load(principal: string, dashboardId: string): Promise<SnapshotRecord[]>
  put(record: SnapshotRecord): Promise<void>
  remove(keys: readonly SnapshotKey[]): Promise<void>
  index(): Promise<{ key: SnapshotKey; asOf: number; bytes: number }[]>
}

/**
 * A backend that keeps records in memory. It copies on every write and read,
 * as IndexedDB does, so a caller that changes a result cannot change what is stored.
 */
export function memorySnapshotBackend(): SnapshotBackend {
  const rows = new Map<string, SnapshotRecord>()
  const id = (key: SnapshotKey) => JSON.stringify(key)
  return {
    async load(principal, dashboardId) {
      return [...rows.values()]
        .filter(row => row.principal === principal && row.dashboardId === dashboardId)
        .map(row => structuredClone(row))
    },
    async put(record) {
      rows.set(id([record.principal, record.dashboardId, record.widgetId]), structuredClone(record))
    },
    async remove(keys) {
      for (const key of keys) rows.delete(id(key))
    },
    async index() {
      return [...rows.values()].map(row => ({ key: [row.principal, row.dashboardId, row.widgetId] as const, asOf: row.asOf, bytes: row.bytes }))
    },
  }
}

export interface WidgetSnapshots {
  /** Loads a dashboard's records into memory. Resolves when loaded or after SNAPSHOT_PRELOAD_WAIT_MS. Never rejects. */
  preload(dashboardId: string): Promise<void>
  /** The loaded record for a widget as a retained query: series, result and shown, with no request. */
  peek(dashboardId: string, widgetId: string): RetainedQuery | undefined
  /** Offers a settled outcome for saving. */
  offer(dashboardId: string, widgetId: string, retained: RetainedQuery): void
  /** Writes every pending record now. */
  flush(): void
  /** Removes one widget's record, or a dashboard's. */
  forget(dashboardId: string, widgetId?: string): void
  /** Drops every record and pending write, and makes every later call a no-op. Used when the principal changes. */
  dispose(): void
}

/** A record as the page holds it: the size is worked out only when the record is written. */
type HeldRecord = Omit<SnapshotRecord, "bytes">

function finite(value: unknown): value is number {
  return typeof value === "number" && Number.isFinite(value)
}

/** A stored row the store may adopt. Anything else is treated as absent, never as a partial record. */
function validRecord(value: unknown): value is SnapshotRecord {
  if (!value || typeof value !== "object") return false
  const row = value as Record<string, unknown>
  return row.format === 1
    && typeof row.principal === "string"
    && typeof row.dashboardId === "string"
    && typeof row.widgetId === "string"
    && typeof row.series === "string"
    && typeof row.result === "object" && row.result !== null
    && finite(row.asOf) && finite(row.start) && finite(row.end)
    && finite(row.bytes) && row.bytes >= 0
}

/** The index entry the prune sizes and ages. A key it cannot read is skipped, since it cannot be addressed for removal. */
function validKey(key: unknown): key is SnapshotKey {
  return Array.isArray(key) && key.length === 3 && key.every(part => typeof part === "string")
}

function heldFrom(row: SnapshotRecord): HeldRecord {
  return { format: 1, principal: row.principal, dashboardId: row.dashboardId, widgetId: row.widgetId, series: row.series, result: row.result, asOf: row.asOf, start: row.start, end: row.end }
}

/** Runs a backend call and turns any failure, sync or async, into undefined. The promise never rejects. */
function quiet<T>(call: () => Promise<T>): Promise<T | undefined> {
  try {
    return call().then(value => value, () => undefined)
  } catch {
    return Promise.resolve(undefined)
  }
}

export function createWidgetSnapshots(options: { backend: SnapshotBackend; principal: string; now?: () => number }): WidgetSnapshots {
  const { backend, principal } = options
  const now = options.now ?? Date.now
  /** Records this page holds: loaded by preload or offered in this session. Keyed by dashboard and widget. */
  const held = new Map<string, HeldRecord>()
  /** Offers not yet written. A later offer for the same widget replaces the earlier one. */
  const pending = new Map<string, HeldRecord>()
  /** When each widget was last written, for the write interval. */
  const lastWritten = new Map<string, number>()
  /** Loads in flight or done, one per dashboard. Dropped by forget so the next preload reads the backend again. */
  const loads = new Map<string, Promise<void>>()
  /** Bumped per dashboard by forget, so a load that started before it cannot adopt rows the forget removes. */
  const generation = new Map<string, number>()
  /** Keys forgotten until their backend removal settles: [dashboardId] or [dashboardId, widgetId], counted. */
  const forgotten = new Map<string, number>()
  /** The latest removal per dashboard. A preload of that dashboard waits for it, so it reads the backend after the removal. */
  const removing = new Map<string, Promise<void>>()
  let disposed = false

  const keyOf = (dashboardId: string, widgetId: string) => JSON.stringify([dashboardId, widgetId])
  const generationOf = (dashboardId: string) => generation.get(dashboardId) ?? 0
  const isForgotten = (dashboardId: string, widgetId: string) =>
    forgotten.has(JSON.stringify([dashboardId])) || forgotten.has(keyOf(dashboardId, widgetId))
  /** The size and age of every saved record of this principal, once the prune has read the index. Kept current by every write and removal. */
  const sizes = new Map<string, { dashboardId: string; widgetId: string; asOf: number; bytes: number }>()
  let indexLoaded = false
  let reconciling: Promise<void> | undefined
  /** Fails closed: a record without a finite, in-range asOf counts as expired. A record from the future, saved under a fast clock, is expired too. */
  const expired = (asOf: number) => !(now() - asOf <= SNAPSHOT_MAX_AGE_MS) || asOf > now() + SNAPSHOT_MAX_FUTURE_MS

  /** Re-syncs the in-memory size index from the backend after any failed write or removal so accounting never drifts. */
  function reconcileIndex(): void {
    if (disposed || reconciling) return
    reconciling = (async () => {
      const entries = await quiet(() => backend.index())
      if (!entries || disposed) return
      const fresh = new Map<string, { dashboardId: string; widgetId: string; asOf: number; bytes: number }>()
      for (const entry of entries) {
        if (!validKey(entry.key) || entry.key[0] !== principal) continue
        if (!finite(entry.asOf) || !finite(entry.bytes) || entry.bytes < 0) continue
        if (expired(entry.asOf)) continue
        fresh.set(keyOf(entry.key[1], entry.key[2]), {
          dashboardId: entry.key[1],
          widgetId: entry.key[2],
          asOf: entry.asOf,
          bytes: entry.bytes,
        })
      }
      sizes.clear()
      for (const [k, v] of fresh) sizes.set(k, v)
      indexLoaded = true
    })().finally(() => {
      reconciling = undefined
    })
  }

  /** Removes invalid rows, other principals' records, records past the maximum age, then the oldest until the total fits. */
  async function prune(): Promise<void> {
    const entries = await quiet(() => backend.index())
    if (!entries) return
    const doomed: SnapshotKey[] = []
    const kept: { key: SnapshotKey; asOf: number; bytes: number }[] = []
    for (const entry of entries) {
      if (!validKey(entry.key)) continue
      const valid = finite(entry.asOf) && finite(entry.bytes) && entry.bytes >= 0
      if (!valid || entry.key[0] !== principal || expired(entry.asOf)) doomed.push(entry.key)
      else kept.push(entry)
    }
    let total = kept.reduce((sum, entry) => sum + entry.bytes, 0)
    kept.sort((a, b) => a.asOf - b.asOf)
    const trimmed = new Set<SnapshotKey>()
    for (const entry of kept) {
      if (total <= SNAPSHOT_MAX_TOTAL_BYTES) break
      doomed.push(entry.key)
      trimmed.add(entry.key)
      total -= entry.bytes
    }
    // A record this page has written since is newer than the index that was read, so the prune leaves it.
    const removable = doomed.filter(key => !(key[0] === principal && lastWritten.has(keyOf(key[1], key[2]))))
    if (removable.length > 0) await quiet(() => backend.remove(removable))
    for (const entry of kept) {
      const k = keyOf(entry.key[1], entry.key[2])
      if (!trimmed.has(entry.key) && !sizes.has(k)) sizes.set(k, { dashboardId: entry.key[1], widgetId: entry.key[2], asOf: entry.asOf, bytes: entry.bytes })
    }
    indexLoaded = true
  }

  // Creation-time pruning runs in the background. A preload does not wait for it, and it never fails.
  void prune().catch(() => undefined)

  /** Removes the oldest other records until `bytes` more fit under the total limit. Does nothing until the prune has read the index. */
  function makeRoom(k: string, bytes: number) {
    if (!indexLoaded) return
    const others = [...sizes].filter(([other]) => other !== k).sort((a, b) => a[1].asOf - b[1].asOf)
    let total = others.reduce((sum, [, entry]) => sum + entry.bytes, 0) + bytes
    const doomed: SnapshotKey[] = []
    const evicted: [string, { dashboardId: string; widgetId: string; asOf: number; bytes: number }][] = []
    for (const [other, entry] of others) {
      if (total <= SNAPSHOT_MAX_TOTAL_BYTES) break
      doomed.push([principal, entry.dashboardId, entry.widgetId])
      evicted.push([other, entry])
      sizes.delete(other)
      total -= entry.bytes
    }
    if (doomed.length > 0) {
      void quiet(async () => {
        try {
          await backend.remove(doomed)
        } catch (error) {
          for (const [other, entry] of evicted) {
            if (!sizes.has(other)) sizes.set(other, entry)
          }
          reconcileIndex()
          throw error
        }
      })
    }
  }

  function write(k: string) {
    const record = pending.get(k)
    if (!record) return
    pending.delete(k)
    lastWritten.set(k, now())
    // A result that cannot be measured is treated like one too large: nothing new is written, and any older copy goes.
    let bytes = Number.POSITIVE_INFINITY
    try { bytes = JSON.stringify(record.result).length } catch { /* Not serialisable: not saved. */ }
    const prevSize = sizes.get(k)
    if (bytes > SNAPSHOT_MAX_ENTRY_BYTES) {
      sizes.delete(k)
      void quiet(async () => {
        try {
          await backend.remove([[principal, record.dashboardId, record.widgetId]])
        } catch (error) {
          if (prevSize && !sizes.has(k)) sizes.set(k, prevSize)
          reconcileIndex()
          throw error
        }
      })
      return
    }
    makeRoom(k, bytes)
    const nextSize = { dashboardId: record.dashboardId, widgetId: record.widgetId, asOf: record.asOf, bytes }
    sizes.set(k, nextSize)
    void quiet(async () => {
      try {
        await backend.put({ ...record, bytes })
      } catch (error) {
        // Restore size accounting on any backend write failure so the in-memory budget stays aligned with storage.
        if (sizes.get(k) === nextSize) {
          if (prevSize) sizes.set(k, prevSize)
          else sizes.delete(k)
        }
        // A result that cannot be copied into storage is not saved, and is not kept for this page either.
        if (error instanceof Error && error.name === "DataCloneError") {
          if (held.get(k) === record) held.delete(k)
        } else {
          reconcileIndex()
        }
        throw error
      }
    })
  }

  function loadDashboard(dashboardId: string): Promise<void> {
    const started = generationOf(dashboardId)
    return (async () => {
      await removing.get(dashboardId)
      if (disposed) return
      const rows = await quiet(() => backend.load(principal, dashboardId))
      if (!rows || disposed || generationOf(dashboardId) !== started) return
      for (const row of rows) {
        if (!validRecord(row) || row.principal !== principal || row.dashboardId !== dashboardId) continue
        if (isForgotten(dashboardId, row.widgetId)) continue
        const k = keyOf(dashboardId, row.widgetId)
        // A result offered in this session is newer than anything loaded.
        if (!held.has(k)) held.set(k, heldFrom(row))
      }
    })().catch(() => undefined)
  }

  function release(mark: string) {
    const count = forgotten.get(mark)
    if (count === undefined) return
    if (count <= 1) forgotten.delete(mark)
    else forgotten.set(mark, count - 1)
  }

  return {
    preload(dashboardId) {
      if (disposed) return Promise.resolve()
      let load = loads.get(dashboardId)
      if (!load) {
        load = loadDashboard(dashboardId)
        loads.set(dashboardId, load)
      }
      let timer: ReturnType<typeof setTimeout> | undefined
      const cap = new Promise<void>(resolve => { timer = setTimeout(resolve, SNAPSHOT_PRELOAD_WAIT_MS) })
      return Promise.race([load, cap]).finally(() => clearTimeout(timer))
    },

    peek(dashboardId, widgetId) {
      if (disposed) return undefined
      const record = held.get(keyOf(dashboardId, widgetId))
      if (!record || expired(record.asOf)) return undefined
      return {
        series: record.series,
        result: record.result,
        shown: { asOf: record.asOf, start: record.start, end: record.end },
      }
    },

    offer(dashboardId, widgetId, retained) {
      if (disposed) return
      const { result, shown, error } = retained
      if (error || !result || !shown) return
      if (result.truncated || result.truncation || result.records?.truncated) return
      // Results are never changed once they are shown, so the record shares the result's parts. Diagnostics and the server's time
      // are not saved. A result that cannot be copied into storage fails when it is written, and is dropped then.
      const stored: QueryResult = { ...result }
      delete stored.diagnostics
      delete stored.serverTime
      const record: HeldRecord = {
        format: 1,
        principal,
        dashboardId,
        widgetId,
        series: retained.series,
        result: stored,
        asOf: shown.asOf,
        start: shown.start,
        end: shown.end,
      }
      const k = keyOf(dashboardId, widgetId)
      held.set(k, record)
      pending.set(k, record)
      // A new result is new data: it lifts a forget of this exact widget.
      forgotten.delete(k)
      const last = lastWritten.get(k)
      if (last === undefined || now() - last >= SNAPSHOT_WRITE_INTERVAL_MS) write(k)
    },

    flush() {
      if (disposed) return
      for (const k of [...pending.keys()]) write(k)
    },

    forget(dashboardId, widgetId) {
      if (disposed) return
      generation.set(dashboardId, generationOf(dashboardId) + 1)
      loads.delete(dashboardId)
      const selected = (d: string, w: string) => d === dashboardId && (widgetId === undefined || w === widgetId)
      for (const [k, record] of [...held]) if (selected(record.dashboardId, record.widgetId)) held.delete(k)
      for (const [k, entry] of [...sizes]) if (selected(entry.dashboardId, entry.widgetId)) sizes.delete(k)
      for (const [k, record] of [...pending]) if (selected(record.dashboardId, record.widgetId)) pending.delete(k)
      for (const k of [...lastWritten.keys()]) {
        const [d, w] = JSON.parse(k) as [string, string]
        if (selected(d, w)) lastWritten.delete(k)
      }

      const mark = JSON.stringify(widgetId === undefined ? [dashboardId] : [dashboardId, widgetId])
      forgotten.set(mark, (forgotten.get(mark) ?? 0) + 1)
      const removal: Promise<void> = (widgetId !== undefined
        ? backend.remove([[principal, dashboardId, widgetId]])
        : backend.load(principal, dashboardId).then(rows => {
          if (!rows || rows.length === 0) return undefined
          return backend.remove(rows.map((row): SnapshotKey => [row.principal, row.dashboardId, row.widgetId]))
        })
      ).catch(() => {
        reconcileIndex()
      })
      const settled = removal.then(() => release(mark))
      const chained = (removing.get(dashboardId) ?? Promise.resolve()).then(() => settled)
      removing.set(dashboardId, chained)
      void chained.then(() => {
        if (removing.get(dashboardId) === chained) removing.delete(dashboardId)
      })
    },

    dispose() {
      disposed = true
      held.clear()
      pending.clear()
      lastWritten.clear()
      sizes.clear()
      loads.clear()
      forgotten.clear()
    },
  }
}

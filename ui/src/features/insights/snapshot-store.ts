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
}

/** A record as the page holds it: the size is worked out only when the record is written. */
type HeldRecord = Omit<SnapshotRecord, "bytes">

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
  /** Loads in flight or done, one per dashboard. Cleared by forget so the next preload reads the backend again. */
  const loads = new Map<string, Promise<void>>()
  /** Bumped by forget so a load that started earlier cannot bring removed records back. */
  let epoch = 0

  const keyOf = (dashboardId: string, widgetId: string) => JSON.stringify([dashboardId, widgetId])

  /** Removes other principals' records, records past the maximum age, then the oldest until the total fits. */
  async function prune(): Promise<void> {
    const entries = await quiet(() => backend.index())
    if (!entries) return
    const current = now()
    const doomed: SnapshotKey[] = []
    const kept: { key: SnapshotKey; asOf: number; bytes: number }[] = []
    for (const entry of entries) {
      if (entry.key[0] !== principal || current - entry.asOf > SNAPSHOT_MAX_AGE_MS) doomed.push(entry.key)
      else kept.push(entry)
    }
    let total = kept.reduce((sum, entry) => sum + entry.bytes, 0)
    kept.sort((a, b) => a.asOf - b.asOf)
    for (const entry of kept) {
      if (total <= SNAPSHOT_MAX_TOTAL_BYTES) break
      doomed.push(entry.key)
      total -= entry.bytes
    }
    if (doomed.length > 0) await quiet(() => backend.remove(doomed))
  }

  // Creation-time pruning runs in the background; preload waits for it.
  const ready = prune()

  function write(k: string) {
    const record = pending.get(k)
    if (!record) return
    pending.delete(k)
    lastWritten.set(k, now())
    const bytes = JSON.stringify(record.result).length
    if (bytes > SNAPSHOT_MAX_ENTRY_BYTES) return
    void quiet(() => backend.put({ ...record, bytes }))
  }

  function loadDashboard(dashboardId: string): Promise<void> {
    const started = epoch
    return (async () => {
      await ready
      const rows = await quiet(() => backend.load(principal, dashboardId))
      if (!rows || started !== epoch) return
      for (const row of rows) {
        if (row.principal !== principal || row.dashboardId !== dashboardId) continue
        const k = keyOf(dashboardId, row.widgetId)
        // A result offered in this session is newer than anything loaded.
        if (!held.has(k)) held.set(k, heldFrom(row))
      }
    })().catch(() => undefined)
  }

  return {
    preload(dashboardId) {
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
      const record = held.get(keyOf(dashboardId, widgetId))
      if (!record || now() - record.asOf > SNAPSHOT_MAX_AGE_MS) return undefined
      return {
        series: record.series,
        result: structuredClone(record.result),
        shown: { asOf: record.asOf, start: record.start, end: record.end },
      }
    },

    offer(dashboardId, widgetId, retained) {
      const { result, shown, error } = retained
      if (error || !result || !shown) return
      if (result.truncated || result.truncation || result.records?.truncated) return
      const stored = structuredClone(result)
      delete stored.diagnostics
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
      const last = lastWritten.get(k)
      if (last === undefined || now() - last >= SNAPSHOT_WRITE_INTERVAL_MS) write(k)
    },

    flush() {
      for (const k of [...pending.keys()]) write(k)
    },

    forget(dashboardId, widgetId) {
      epoch += 1
      loads.clear()
      const selected = (d: string, w: string) => d === dashboardId && (widgetId === undefined || w === widgetId)
      for (const [k, record] of [...held]) if (selected(record.dashboardId, record.widgetId)) held.delete(k)
      for (const [k, record] of [...pending]) if (selected(record.dashboardId, record.widgetId)) pending.delete(k)
      for (const k of [...lastWritten.keys()]) {
        const [d, w] = JSON.parse(k) as [string, string]
        if (selected(d, w)) lastWritten.delete(k)
      }
      if (widgetId !== undefined) {
        void quiet(() => backend.remove([[principal, dashboardId, widgetId]]))
        return
      }
      void quiet(() => backend.load(principal, dashboardId)).then(rows => {
        if (!rows || rows.length === 0) return
        return quiet(() => backend.remove(rows.map((row): SnapshotKey => [row.principal, row.dashboardId, row.widgetId])))
      })
    },
  }
}

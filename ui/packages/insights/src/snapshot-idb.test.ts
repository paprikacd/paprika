import { afterEach, describe, expect, it, vi } from "vitest"
import {
  INSIGHTS_SNAPSHOT_DB,
  INSIGHTS_SNAPSHOT_META_STORE,
  INSIGHTS_SNAPSHOT_STORE,
  deleteInsightsSnapshots,
} from "./platform/insights-storage"
import { idbSnapshotBackend } from "./snapshot-idb"
import type { SnapshotRecord } from "./snapshot-store"

interface FakeRange {
  lower: readonly [string, string, string]
  upper: readonly [string, string, string]
}

function keyTuple(value: Record<string, unknown>, keyPath: readonly string[]): readonly [string, string, string] {
  return keyPath.map(part => String(value[part])) as unknown as readonly [string, string, string]
}

function compareTuples(a: readonly string[], b: readonly string[]): number {
  const n = Math.min(a.length, b.length)
  for (let i = 0; i < n; i++) {
    if (a[i] < b[i]) return -1
    if (a[i] > b[i]) return 1
  }
  return a.length - b.length
}

/**
 * Minimal synchronous-microtask IndexedDB double covering the exact surface
 * `idbSnapshotBackend` uses: schema upgrade, dual-store readwrite transactions,
 * IDBKeyRange.bound dashboard scans, onversionchange/onclose/onblocked, and deleteDatabase.
 */
function installFakeIndexedDB(options: { blockOpen?: boolean; failWrite?: Error } = {}) {
  const stores = new Map<string, { keyPath: readonly string[]; rows: Map<string, Record<string, unknown>> }>()
  let dbClosed = false
  let lastDb: { onversionchange?: (() => void) | null; onclose?: (() => void) | null; close: () => void } | undefined
  let deleted = 0

  function makeStoreHandle(name: string, onMutate?: () => void) {
    const store = stores.get(name)
    if (!store) throw new Error(`Missing object store ${name}`)
    return {
      put(value: Record<string, unknown>) {
        const tuple = keyTuple(value, store.keyPath)
        store.rows.set(JSON.stringify(tuple), structuredClone(value))
        onMutate?.()
      },
      delete(key: readonly string[]) {
        store.rows.delete(JSON.stringify(key))
        onMutate?.()
      },
      getAll(range?: FakeRange) {
        const req: { result?: unknown[]; error?: Error; onsuccess?: (() => void) | null; onerror?: (() => void) | null } = {}
        queueMicrotask(() => {
          const all = [...store.rows.entries()]
            .map(([k, v]) => ({ key: JSON.parse(k) as readonly string[], value: structuredClone(v) }))
            .filter(entry => !range || (compareTuples(entry.key, range.lower) >= 0 && compareTuples(entry.key, range.upper) <= 0))
            .sort((a, b) => compareTuples(a.key, b.key))
            .map(entry => entry.value)
          req.result = all
          req.onsuccess?.()
        })
        return req
      },
    }
  }

  const fakeIndexedDB = {
    open(name: string, _version: number) {
      expect(name).toBe(INSIGHTS_SNAPSHOT_DB)
      const req: {
        result?: unknown
        error?: Error
        onupgradeneeded?: (() => void) | null
        onsuccess?: (() => void) | null
        onerror?: (() => void) | null
        onblocked?: (() => void) | null
      } = {}
      queueMicrotask(() => {
        if (options.blockOpen) {
          req.onblocked?.()
          return
        }
        const db = {
          onversionchange: null as (() => void) | null,
          onclose: null as (() => void) | null,
          close() {
            dbClosed = true
          },
          createObjectStore(storeName: string, config: { keyPath: readonly string[] }) {
            stores.set(storeName, { keyPath: config.keyPath, rows: new Map() })
          },
          transaction(names: string | string[], mode: "readonly" | "readwrite") {
            const tx: {
              error?: Error
              oncomplete?: (() => void) | null
              onerror?: (() => void) | null
              onabort?: (() => void) | null
              objectStore: (storeName: string) => ReturnType<typeof makeStoreHandle>
            } = {
              objectStore(storeName: string) {
                const list = Array.isArray(names) ? names : [names]
                if (!list.includes(storeName)) throw new Error(`Store ${storeName} not in transaction`)
                return makeStoreHandle(storeName)
              },
            }
            if (mode === "readwrite") {
              queueMicrotask(() => {
                if (options.failWrite) {
                  tx.error = options.failWrite
                  tx.onerror?.()
                } else {
                  tx.oncomplete?.()
                }
              })
            }
            return tx
          },
        }
        lastDb = db
        req.result = db
        if (stores.size === 0) req.onupgradeneeded?.()
        req.onsuccess?.()
      })
      return req
    },
    deleteDatabase(name: string) {
      expect(name).toBe(INSIGHTS_SNAPSHOT_DB)
      deleted += 1
      stores.clear()
      lastDb?.onversionchange?.()
    },
  }

  const fakeKeyRange = {
    bound(lower: readonly [string, string, string], upper: readonly [string, string, string]): FakeRange {
      return { lower, upper }
    },
  }

  vi.stubGlobal("indexedDB", fakeIndexedDB)
  vi.stubGlobal("IDBKeyRange", fakeKeyRange)
  return {
    stores,
    isClosed: () => dbClosed,
    deletedCount: () => deleted,
    triggerVersionChange: () => lastDb?.onversionchange?.(),
    triggerClose: () => lastDb?.onclose?.(),
  }
}

function record(principal: string, dashboardId: string, widgetId: string, bytes = 42): SnapshotRecord {
  return {
    format: 1,
    principal,
    dashboardId,
    widgetId,
    series: "s",
    result: { series: [{ name: "up", labels: {}, points: [{ timestamp: 1000, value: 1 }] }] },
    asOf: 1_700_000_000_000,
    start: 0,
    end: 3600,
    bytes,
  }
}

afterEach(() => {
  vi.unstubAllGlobals()
  vi.restoreAllMocks()
})

describe("idbSnapshotBackend", () => {
  it("returns null when indexedDB is unavailable", () => {
    vi.stubGlobal("indexedDB", undefined)
    expect(idbSnapshotBackend()).toBeNull()
  })

  it("upgrades schema and keeps objects and metadata synchronized across put, load, index and remove", async () => {
    const env = installFakeIndexedDB()
    const backend = idbSnapshotBackend()!
    expect(backend).not.toBeNull()

    await backend.put(record("alice", "dash-1", "w1", 100))
    await backend.put(record("alice", "dash-1", "w2", 200))
    await backend.put(record("alice", "dash-2", "w1", 300))
    await backend.put(record("bob", "dash-1", "w1", 400))

    expect([...env.stores.keys()].sort()).toEqual([INSIGHTS_SNAPSHOT_META_STORE, INSIGHTS_SNAPSHOT_STORE].sort())

    const dash1 = await backend.load("alice", "dash-1")
    expect(dash1.map(r => r.widgetId)).toEqual(["w1", "w2"])

    const idx = await backend.index()
    expect(idx).toHaveLength(4)
    expect(idx.find(e => e.key[0] === "alice" && e.key[1] === "dash-1" && e.key[2] === "w2")?.bytes).toBe(200)

    await backend.remove([["alice", "dash-1", "w1"], ["bob", "dash-1", "w1"]])
    expect((await backend.load("alice", "dash-1")).map(r => r.widgetId)).toEqual(["w2"])
    expect(await backend.index()).toHaveLength(2)
  })

  it("retires the backend on sign-out revocation so it cannot re-create the database", async () => {
    const env = installFakeIndexedDB()
    const backend = idbSnapshotBackend()!
    await backend.put(record("alice", "dash-1", "w1"))

    deleteInsightsSnapshots()
    expect(env.deletedCount()).toBe(1)
    expect(env.isClosed()).toBe(true)
    await expect(backend.put(record("alice", "dash-1", "w2"))).rejects.toThrow(/removed/)
    await expect(backend.load("alice", "dash-1")).rejects.toThrow(/removed/)
    await expect(backend.index()).rejects.toThrow(/removed/)
  })

  it("retires when the database closes unexpectedly or open is blocked", async () => {
    const env = installFakeIndexedDB()
    const backend = idbSnapshotBackend()!
    await backend.index()
    env.triggerClose()
    await expect(backend.load("alice", "dash-1")).rejects.toThrow(/removed/)

    installFakeIndexedDB({ blockOpen: true })
    const blocked = idbSnapshotBackend()!
    await expect(blocked.index()).rejects.toThrow(/blocked/)
  })

  it("propagates transaction errors on failed writes", async () => {
    installFakeIndexedDB({ failWrite: new Error("QuotaExceededError") })
    const backend = idbSnapshotBackend()!
    await expect(backend.put(record("alice", "dash-1", "w1"))).rejects.toThrow(/QuotaExceededError/)
  })
})

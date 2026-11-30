import { INSIGHTS_SNAPSHOT_DB, INSIGHTS_SNAPSHOT_STORE } from "@/lib/insights-storage"
import type { SnapshotBackend, SnapshotKey, SnapshotRecord } from "./snapshot-store"

const DATABASE_VERSION = 1

/** The IndexedDB backend, or null where IndexedDB does not exist. Key path: ["principal", "dashboardId", "widgetId"]. */
export function idbSnapshotBackend(): SnapshotBackend | null {
  if (typeof indexedDB === "undefined") return null

  // Opened on first use and shared. A failed open is kept, so every call rejects and the store runs without snapshots.
  let opened: Promise<IDBDatabase> | undefined
  function database(): Promise<IDBDatabase> {
    opened ??= new Promise<IDBDatabase>((resolve, reject) => {
      const request = indexedDB.open(INSIGHTS_SNAPSHOT_DB, DATABASE_VERSION)
      request.onupgradeneeded = () => {
        request.result.createObjectStore(INSIGHTS_SNAPSHOT_STORE, { keyPath: ["principal", "dashboardId", "widgetId"] })
      }
      request.onsuccess = () => resolve(request.result)
      request.onerror = () => reject(request.error)
    })
    return opened
  }

  async function objectStore(mode: IDBTransactionMode): Promise<IDBObjectStore> {
    const db = await database()
    return db.transaction(INSIGHTS_SNAPSHOT_STORE, mode).objectStore(INSIGHTS_SNAPSHOT_STORE)
  }

  function settle<T>(request: IDBRequest<T>): Promise<T> {
    return new Promise((resolve, reject) => {
      request.onsuccess = () => resolve(request.result)
      request.onerror = () => reject(request.error)
    })
  }

  return {
    async load(principal, dashboardId) {
      const objects = await objectStore("readonly")
      // Every widget of one dashboard: the first two key parts fix the range.
      const range = IDBKeyRange.bound([principal, dashboardId, ""], [principal, dashboardId, "￿"])
      return settle(objects.getAll(range) as IDBRequest<SnapshotRecord[]>)
    },

    async put(record) {
      const objects = await objectStore("readwrite")
      await settle(objects.put(record))
    },

    async remove(keys) {
      const db = await database()
      await new Promise<void>((resolve, reject) => {
        const transaction = db.transaction(INSIGHTS_SNAPSHOT_STORE, "readwrite")
        const objects = transaction.objectStore(INSIGHTS_SNAPSHOT_STORE)
        for (const key of keys) objects.delete([...key])
        transaction.oncomplete = () => resolve()
        transaction.onerror = () => reject(transaction.error)
        transaction.onabort = () => reject(transaction.error)
      })
    },

    async index() {
      const objects = await objectStore("readonly")
      return new Promise((resolve, reject) => {
        const entries: { key: SnapshotKey; asOf: number; bytes: number }[] = []
        const cursor = objects.openCursor()
        cursor.onsuccess = () => {
          const current = cursor.result
          if (!current) {
            resolve(entries)
            return
          }
          const value = current.value as SnapshotRecord
          entries.push({ key: [value.principal, value.dashboardId, value.widgetId], asOf: value.asOf, bytes: value.bytes })
          current.continue()
        }
        cursor.onerror = () => reject(cursor.error)
      })
    },
  }
}

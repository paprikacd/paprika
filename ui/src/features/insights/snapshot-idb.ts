import { INSIGHTS_SNAPSHOT_DB, INSIGHTS_SNAPSHOT_STORE, snapshotRevocation } from "@/lib/insights-storage"
import type { SnapshotBackend, SnapshotKey, SnapshotRecord } from "./snapshot-store"

const DATABASE_VERSION = 1

/** The IndexedDB backend, or null where IndexedDB does not exist. Key path: ["principal", "dashboardId", "widgetId"]. */
export function idbSnapshotBackend(): SnapshotBackend | null {
  if (typeof indexedDB === "undefined") return null

  // A delete in this page (sign-out) retires every backend made before it, so none can re-create the database.
  const revision = snapshotRevocation()
  // Set when the connection is closed by a delete, or when the backend was retired. Every later call then rejects.
  let dead = false
  // Opened on first use and shared. A failed open is kept, so every call rejects and the store runs without snapshots.
  let opened: Promise<IDBDatabase> | undefined

  function alive() {
    if (!dead && snapshotRevocation() !== revision) dead = true
    if (dead) throw new Error("Insights snapshots were removed")
  }

  function database(): Promise<IDBDatabase> {
    try { alive() } catch (error) { return Promise.reject(error) }
    opened ??= new Promise<IDBDatabase>((resolve, reject) => {
      const request = indexedDB.open(INSIGHTS_SNAPSHOT_DB, DATABASE_VERSION)
      request.onupgradeneeded = () => {
        request.result.createObjectStore(INSIGHTS_SNAPSHOT_STORE, { keyPath: ["principal", "dashboardId", "widgetId"] })
      }
      request.onsuccess = () => {
        const db = request.result
        // A delete from this page or another tab closes this connection, so the delete is not blocked by it.
        db.onversionchange = () => { db.close(); dead = true }
        db.onclose = () => { dead = true }
        resolve(db)
      }
      request.onerror = () => reject(request.error)
      request.onblocked = () => reject(new Error("Insights snapshot database is blocked"))
    })
    return opened
  }

  async function readonlyStore(): Promise<IDBObjectStore> {
    const db = await database()
    alive()
    return db.transaction(INSIGHTS_SNAPSHOT_STORE, "readonly").objectStore(INSIGHTS_SNAPSHOT_STORE)
  }

  /** Runs writes in one readwrite transaction. Resolves when it commits, rejects when it fails or aborts. */
  async function write(run: (objects: IDBObjectStore) => void): Promise<void> {
    const db = await database()
    alive()
    await new Promise<void>((resolve, reject) => {
      const transaction = db.transaction(INSIGHTS_SNAPSHOT_STORE, "readwrite")
      run(transaction.objectStore(INSIGHTS_SNAPSHOT_STORE))
      transaction.oncomplete = () => resolve()
      transaction.onerror = () => reject(transaction.error)
      transaction.onabort = () => reject(transaction.error)
    })
  }

  return {
    async load(principal, dashboardId) {
      const objects = await readonlyStore()
      // Every widget of one dashboard: the first two key parts fix the range.
      const range = IDBKeyRange.bound([principal, dashboardId, ""], [principal, dashboardId, "￿"])
      return new Promise<SnapshotRecord[]>((resolve, reject) => {
        const request = objects.getAll(range)
        request.onsuccess = () => resolve(request.result as SnapshotRecord[])
        request.onerror = () => reject(request.error)
      })
    },

    async put(record) {
      await write(objects => { objects.put(record) })
    },

    async remove(keys) {
      await write(objects => { for (const key of keys) objects.delete([...key]) })
    },

    async index() {
      const objects = await readonlyStore()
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

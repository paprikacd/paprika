/** The IndexedDB database that holds each dashboard widget's saved last result. */
export const INSIGHTS_SNAPSHOT_DB = "paprika-insights"
/** The object store inside that database. */
export const INSIGHTS_SNAPSHOT_STORE = "widget-snapshots"
/** A second store with one small row per snapshot (owner, widget, age and size), so the index never reads a saved result. */
export const INSIGHTS_SNAPSHOT_META_STORE = "widget-snapshot-meta"

/** Counts every delete in this page. A backend that recorded an older count must stop, or it would re-create the database. */
let revocations = 0

/** The current revocation count. It changes each time saved snapshots are deleted. */
export function snapshotRevocation(): number {
  return revocations
}

/**
 * Deletes every saved Insights snapshot in this browser. Called on sign-out so
 * the next person to use the browser cannot see the last signed-in account's
 * data. Never throws: a failed delete must not block signing out.
 */
export function deleteInsightsSnapshots(): void {
  revocations += 1
  if (typeof indexedDB === "undefined") return
  try {
    indexedDB.deleteDatabase(INSIGHTS_SNAPSHOT_DB)
  } catch {
    // A blocked or unavailable store has nothing we can clear from here.
  }
}

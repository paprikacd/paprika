/** The IndexedDB database that holds each dashboard widget's saved last result. */
export const INSIGHTS_SNAPSHOT_DB = "paprika-insights"
/** The object store inside that database. */
export const INSIGHTS_SNAPSHOT_STORE = "widget-snapshots"

/**
 * Deletes every saved Insights snapshot in this browser. Called on sign-out so
 * the next person to use the browser cannot see the last signed-in account's
 * data. Never throws: a failed delete must not block signing out.
 */
export function deleteInsightsSnapshots(): void {
  if (typeof indexedDB === "undefined") return
  try {
    indexedDB.deleteDatabase(INSIGHTS_SNAPSHOT_DB)
  } catch {
    // A blocked or unavailable store has nothing we can clear from here.
  }
}

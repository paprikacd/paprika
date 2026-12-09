import { afterEach, describe, expect, it, vi } from "vitest"
import { deleteInsightsSnapshots, snapshotRevocation } from "./insights-storage"

afterEach(() => { vi.unstubAllGlobals() })

describe("insights storage", () => {
  it("deletes the snapshot database by name", () => {
    const deleteDatabase = vi.fn()
    vi.stubGlobal("indexedDB", { deleteDatabase })
    deleteInsightsSnapshots()
    expect(deleteDatabase).toHaveBeenCalledOnce()
    expect(deleteDatabase).toHaveBeenCalledWith("paprika-insights")
  })

  it("does nothing where indexedDB does not exist", () => {
    vi.stubGlobal("indexedDB", undefined)
    expect(() => deleteInsightsSnapshots()).not.toThrow()
  })

  it("never throws when deleting the database fails", () => {
    vi.stubGlobal("indexedDB", { deleteDatabase: () => { throw new Error("blocked") } })
    expect(() => deleteInsightsSnapshots()).not.toThrow()
  })

  it("advances the revocation counter on every delete, including where indexedDB is missing", () => {
    const before = snapshotRevocation()
    vi.stubGlobal("indexedDB", { deleteDatabase: vi.fn() })
    deleteInsightsSnapshots()
    const afterFirst = snapshotRevocation()
    expect(afterFirst).toBeGreaterThan(before)
    vi.stubGlobal("indexedDB", undefined)
    deleteInsightsSnapshots()
    expect(snapshotRevocation()).toBeGreaterThan(afterFirst)
  })
})

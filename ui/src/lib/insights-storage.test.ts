import { afterEach, describe, expect, it, vi } from "vitest"
import { deleteInsightsSnapshots } from "./insights-storage"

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
})

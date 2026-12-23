import { describe, expect, it } from "vitest"
import { lineMarks } from "./dashboard-line"

const at = (minute: number) => new Date(Date.UTC(2026, 0, 1, 10, minute)).toISOString()
const start = Date.parse(at(0))
const end = Date.parse(at(60))

describe("events on the dashboard's line", () => {
  it("stands each at its real time and leaves out what the window does not hold", () => {
    const marks = lineMarks([
      { timestamp: at(15), label: "Release 42" },
      { timestamp: new Date(start - 1).toISOString(), label: "Before" },
      { timestamp: new Date(end + 1).toISOString(), label: "After" },
      { timestamp: "not a time", label: "Broken" },
    ], start, end)
    expect(marks.map(({ label, at: place }) => [label, place])).toEqual([["Release 42", 0.25]])
  })

  it("writes the newest label and leaves the ones that would run into it to their marks", () => {
    const marks = lineMarks([
      { timestamp: at(50), label: "Newer", severity: "critical" },
      { timestamp: at(45), label: "Beside it" },
      { timestamp: at(10), label: "Far" },
    ], start, end)
    expect(marks.map(({ label, named, tone }) => [label, named, tone])).toEqual([
      ["Far", true, "plain"], ["Beside it", false, "plain"], ["Newer", true, "critical"],
    ])
  })

  it("has none in a window of no length", () => {
    expect(lineMarks([{ timestamp: at(0), label: "Now" }], start, start)).toEqual([])
  })
})

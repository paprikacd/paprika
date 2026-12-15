import { describe, expect, it } from "vitest"
import { findNearestEventHandle, formatEventDuration, layoutEventHandles } from "./chart-event-handles"
import type { RecordedEvent } from "./annotation-events"

describe("chart-event-handles", () => {
  const start = Date.parse("2026-12-14T04:00:00Z")
  const end = Date.parse("2026-12-14T05:00:00Z")
  const plotLeft = 40
  const plotWidth = 600
  const xAt = (ts: number) => plotLeft + ((ts - start) / (end - start)) * plotWidth

  it("staggers closely spaced point handles and links nearby sibling clusters", () => {
    const events: RecordedEvent[] = [
      { id: "e1", timestamp: "2026-12-14T04:20:00Z", label: "Deploy checkout v2.18", severity: "info", category: "deployment" },
      { id: "e2", timestamp: "2026-12-14T04:20:45Z", label: "Alert: P95 > 75ms", severity: "warning", category: "alert" },
      { id: "e3", timestamp: "2026-12-14T04:45:00Z", label: "HPA scale up", severity: "info", category: "release" },
    ]

    const handles = layoutEventHandles(events, {
      eventStart: start,
      eventEnd: end,
      plotLeft,
      plotWidth,
      chartWidth: 700,
      xAt,
    })

    expect(handles).toHaveLength(3)
    expect(handles[0].railRow).toBe(0)
    expect(handles[1].railRow).toBe(1)
    expect(handles[0].nearbyIndices).toContain(1)
    expect(handles[1].nearbyIndices).toContain(0)
    expect(handles[2].nearbyIndices).toEqual([])
  })

  it("prefers an exact point event over an enclosing range band when hovering directly near the point", () => {
    const events: RecordedEvent[] = [
      {
        id: "band",
        timestamp: "2026-12-14T04:10:00Z",
        endTimestamp: "2026-12-14T04:25:00Z",
        label: "Payments pool saturation",
        severity: "critical",
        category: "incident",
      },
      {
        id: "pin",
        timestamp: "2026-12-14T04:18:00Z",
        label: "Failover triggered",
        severity: "warning",
        category: "deployment",
      },
    ]

    const handles = layoutEventHandles(events, {
      eventStart: start,
      eventEnd: end,
      plotLeft,
      plotWidth,
      chartWidth: 700,
      xAt,
    })

    const pinX = xAt(Date.parse("2026-12-14T04:18:00Z"))
    const bandEdgeX = xAt(Date.parse("2026-12-14T04:12:00Z"))

    expect(findNearestEventHandle(pinX + 4, handles)?.event.id).toBe("pin")
    expect(findNearestEventHandle(bandEdgeX, handles)?.event.id).toBe("band")
    expect(findNearestEventHandle(xAt(Date.parse("2026-12-14T04:55:00Z")), handles)).toBeUndefined()
  })

  it("formats range durations cleanly", () => {
    expect(formatEventDuration("2026-12-14T04:00:00Z", "2026-12-14T04:00:45Z")).toBe("45s")
    expect(formatEventDuration("2026-12-14T04:00:00Z", "2026-12-14T04:08:00Z")).toBe("8m")
    expect(formatEventDuration("2026-12-14T04:00:00Z", "2026-12-14T05:15:00Z")).toBe("1h 15m")
    expect(formatEventDuration("2026-12-14T04:00:00Z")).toBeUndefined()
  })
})

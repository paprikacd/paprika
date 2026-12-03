import { fireEvent, render, screen } from "@testing-library/react"
import { describe, expect, it } from "vitest"
import { dashboardSchema } from "./schema"
import { CapturedTrace } from "./trace-capture"

const root = { spanId: "1111111111111111", operation: "Apply workload", service: "client", startTime: 1000, durationMs: 15, status: "ok" }
const leaf = { ...root, spanId: "2222222222222222", parentSpanId: root.spanId, service: "container", operation: "GET /", startTime: 6000, durationMs: 0.06, processId: 1, httpStatus: 200 }
const dashboard = { schemaVersion: 1, id: "trace", title: "Capture", timeRange: "1h", refreshInterval: 0, widgets: [], traceCapture: { traceId: "a".repeat(32), title: "Create to live", source: "Local sandbox", description: "One recorded request", spans: [root, leaf] } }

describe("captured dashboard traces", () => {
  it("renders a linked waterfall and container evidence with no connected provider", async () => {
    const capture = dashboardSchema.parse(dashboard).traceCapture!
    render(<CapturedTrace capture={capture} />)
    const show = await screen.findByRole("button", { name: /Span details for container GET/ })
    fireEvent.click(show)
    expect(screen.getByText("http.response.status_code")).toBeTruthy()
    expect(screen.getByText("200")).toBeTruthy()
    expect(screen.getByText("process.pid")).toBeTruthy()
    expect(screen.getByText(root.spanId)).toBeTruthy()
  })
  it("rejects duplicate span IDs and unreviewed attribute fields", () => {
    for (const spans of [[root, root], [{ ...leaf, attributes: [{ key: "unreviewed", value: "value" }] }]]) {
      expect(dashboardSchema.safeParse({ ...dashboard, traceCapture: { ...dashboard.traceCapture, spans } }).success).toBe(false)
    }
  })
})

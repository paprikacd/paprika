import { readFileSync } from "node:fs"
import { resolve } from "node:path"
import { fireEvent, render, screen, within } from "@testing-library/react"
import { expect, it } from "vitest"
import { dashboardSchema } from "./schema"
import { CapturedTrace } from "./trace-capture"

function loadDashboard(filename: string) {
  return dashboardSchema.parse(JSON.parse(readFileSync(resolve(process.cwd(), "../deploy", filename), "utf8")))
}

it("puts the same measured waterfall on the operations and trace dashboards", async () => {
  const main = loadDashboard("omega-paprika-operations-dashboard.json")
  const detail = loadDashboard("omega-paprika-sandbox-trace.json")
  expect(main.traceCapture).toBeDefined()
  const captures = main.traceCapture!
  if (!Array.isArray(captures)) throw new Error("Expected recorded runs")
  expect(captures).toHaveLength(4)
  expect(captures).toEqual(detail.traceCapture)
  expect(detail.widgets).toHaveLength(0)

  render(<CapturedTrace capture={captures} />)
  expect(screen.getAllByRole("row")).toHaveLength(captures.length + 1)
  for (const capture of captures) {
    fireEvent.click(screen.getByRole("row", { name: new RegExp(capture.title) }))
    await screen.findByRole("button", { name: /Span details for paprika-demo-web GET/ })
    const rows = screen.getAllByRole("listitem")
    expect(rows).toHaveLength(capture.spans.length)
    const start = Math.min(...capture.spans.map(span => span.startTime))
    const end = Math.max(...capture.spans.map(span => span.startTime + span.durationMs))
    for (const span of capture.spans) {
      const button = screen.getByRole("button", { name: new RegExp(span.spanId) })
      const bar = within(button.closest("li")!).getByRole("img").firstElementChild as HTMLElement
      expect(parseFloat(bar.style.left)).toBeCloseTo(100 * (span.startTime - start) / (end - start), 8)
      expect(parseFloat(bar.style.width)).toBeCloseTo(100 * span.durationMs / (end - start), 8)
    }
    const container = capture.spans.find(span => span.httpStatus === 200 && span.processId === 1)!
    fireEvent.click(screen.getByRole("button", { name: new RegExp(container.spanId) }))
    const details = within(screen.getByRole("region", { name: /Details for paprika-demo-web/ }))
    expect(details.getByText(container.parentSpanId!)).toBeTruthy()
    expect(details.getByText("200")).toBeTruthy()
    expect(details.getByText("1")).toBeTruthy()
    fireEvent.click(screen.getByRole("button", { name: "Close trace detail" }))
  }
})

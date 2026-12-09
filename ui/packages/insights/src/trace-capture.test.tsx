import { fireEvent, render, screen, within } from "@testing-library/react"
import { describe, expect, it } from "vitest"
import { dashboardSchema } from "./schema"
import { CapturedTrace } from "./trace-capture"
import { TraceFetcherProvider, TraceWaterfall } from "./trace-waterfall"

const root = { spanId: "1111111111111111", operation: "Apply workload", service: "client", startTime: 1000, durationMs: 15, status: "ok" }
const leaf = { ...root, spanId: "2222222222222222", parentSpanId: root.spanId, service: "container", operation: "GET /", startTime: 6000, durationMs: 0.06, processId: 1, httpStatus: 200 }
const dashboard = { schemaVersion: 1, id: "trace", title: "Capture", timeRange: "1h", refreshInterval: 0, widgets: [], traceCapture: { traceId: "a".repeat(32), title: "Create to live", source: "Local sandbox", description: "One recorded request", spans: [root, leaf] } }

describe("captured dashboard traces", () => {
  it("opens the designated run on entry and keeps it dismissed across filters and refresh", async () => {
    const selected = { ...dashboard.traceCapture, openOnLoad: true }
    const recent = { ...dashboard.traceCapture, traceId: "b".repeat(32), title: "Newer run", spans: [{ ...root, startTime: 9000 }] }
    const capture = dashboardSchema.parse({ ...dashboard, traceCapture: [recent, selected] }).traceCapture!
    const { rerender } = render(<CapturedTrace capture={capture} />)
    expect(await screen.findByRole("region", { name: `Trace ${selected.traceId} waterfall` })).toBeVisible()
    fireEvent.click(screen.getByRole("button", { name: "Close trace detail" }))
    fireEvent.change(screen.getByRole("searchbox"), { target: { value: "no match" } })
    expect(screen.getByText("No recorded traces match these filters.")).toBeVisible()
    fireEvent.click(screen.getByRole("button", { name: "Clear filters" }))
    rerender(<CapturedTrace capture={structuredClone(capture)} />)
    expect(screen.queryByRole("dialog")).toBeNull()
    fireEvent.click(screen.getByRole("row", { name: /Newer run/ }))
    expect(await screen.findByRole("region", { name: `Trace ${recent.traceId} waterfall` })).toBeVisible()
  })
  it("leaves the dashboard unobstructed in edit mode and rejects two opening recordings", () => {
    const selected = { ...dashboard.traceCapture, openOnLoad: true }
    const capture = dashboardSchema.parse({ ...dashboard, traceCapture: selected }).traceCapture!
    render(<CapturedTrace capture={capture} editing />)
    expect(screen.queryByRole("dialog")).toBeNull()
    expect(dashboardSchema.safeParse({ ...dashboard, traceCapture: [selected, { ...selected, traceId: "b".repeat(32) }] }).success).toBe(false)
  })
  it("shows Micropod cache and volume outcomes on the waterfall", async () => {
    const cache = { ...root, operation: "container.cache_attach", attributes: [{ key: "micropod.cache.outcomes", value: "npm:attached, nextjs:busy-exclusive" }] }
    const disk = { ...leaf, operation: "container.volume_attach", attributes: [{ key: "micropod.mount.count", value: "2" }] }
    render(<TraceFetcherProvider fetchTrace={async () => ({ spans: [cache, disk] })}>
      <TraceWaterfall traceId={"a".repeat(32)} />
    </TraceFetcherProvider>)
    expect(await screen.findByText("1 attached, 1 skipped")).toBeTruthy()
    expect(screen.getByText("2 mounts attached")).toBeTruthy()
    fireEvent.click(screen.getByRole("button", { name: /Span details.*container.cache_attach/ }))
    expect(screen.getByText("npm:attached, nextjs:busy-exclusive")).toBeTruthy()
  })

  it("renders a linked waterfall and container evidence with no connected provider", async () => {
    const capture = dashboardSchema.parse(dashboard).traceCapture!
    render(<CapturedTrace capture={capture} />)
    fireEvent.click(screen.getByRole("row", { name: /Create to live/ }))
    const show = await screen.findByRole("button", { name: /Span details for container GET/ })
    fireEvent.click(show)
    expect(screen.getByText("http.response.status_code")).toBeTruthy()
    expect(within(screen.getByRole("dialog")).getByText("200")).toBeTruthy()
    expect(screen.getByText("process.pid")).toBeTruthy()
    expect(screen.getByText(root.spanId)).toBeTruthy()
  })
  it("shows identifier attributes as stored and counts through the number formatter", async () => {
    // A process id is an identifier: never grouped ("48213", not "48,213"). The desired pod count is a whole count.
    const span = { ...leaf, processId: 48213, exitCode: 0, desiredPods: 3 }
    const capture = dashboardSchema.parse({ ...dashboard, traceCapture: { ...dashboard.traceCapture, spans: [root, span] } }).traceCapture!
    render(<CapturedTrace capture={capture} />)
    fireEvent.click(screen.getByRole("row", { name: /Create to live/ }))
    fireEvent.click(await screen.findByRole("button", { name: /Span details for container GET/ }))
    const dialog = within(screen.getByRole("dialog"))
    const valueOf = (key: string) => dialog.getByText(key).nextElementSibling?.textContent
    expect(valueOf("process.pid")).toBe("48213")
    expect(valueOf("http.response.status_code")).toBe("200")
    expect(valueOf("process.exit.code")).toBe("0")
    expect(valueOf("paprika.pods.desired")).toBe("3")
  })
  it("opens the selected trace by keyboard and returns to the list", async () => {
    const otherId = "b".repeat(32)
    const other = { ...dashboard.traceCapture, traceId: otherId, title: "Second run", spans: [{ ...root, operation: "second apply" }] }
    const capture = dashboardSchema.parse({ ...dashboard, traceCapture: [dashboard.traceCapture, other] }).traceCapture!
    render(<CapturedTrace capture={capture} />)
    const row = screen.getByRole("row", { name: /Second run/ })
    row.focus()
    fireEvent.keyDown(row, { key: "Enter" })
    expect(await screen.findByRole("region", { name: `Trace ${otherId} waterfall` })).toBeTruthy()
    expect(screen.queryByRole("button", { name: /Span details for container GET/ })).toBeNull()
    fireEvent.click(screen.getByRole("button", { name: "Close trace detail" }))
    expect(screen.queryByRole("dialog")).toBeNull()
    expect(row).toHaveFocus()
  })
  it("filters historical captures by span, HTTP code, elapsed duration and local start time, then opens their full waterfall", async () => {
    const slow = { ...dashboard.traceCapture, title: "Provision sandbox", spans: [root, leaf] }
    const retry = { ...dashboard.traceCapture, title: "Retry", traceId: "b".repeat(32),
      spans: [{ ...root, httpStatus: 503, status: "error", startTime: 9000 }] }
    const capture = dashboardSchema.parse({ ...dashboard, traceCapture: [slow, retry] }).traceCapture!
    render(<CapturedTrace capture={capture} />)
    fireEvent.click(screen.getByText("Filter recorded traces"))
    const change = (name: string, value: string) => fireEvent.change(screen.getByLabelText(name), { target: { value } })
    change("Search recorded traces", "container")
    change("HTTP code", "2xx")
    change("Min trace duration (ms)", "5000")
    change("Max trace duration (ms)", "5100")
    expect(screen.getByText("1 of 2 traces")).toBeInTheDocument()
    fireEvent.click(screen.getByRole("row", { name: /Provision sandbox/ }))
    expect(await screen.findByRole("button", { name: /Span details for client Apply workload/ })).toBeInTheDocument()
    fireEvent.click(screen.getByRole("button", { name: "Close trace detail" }))
    change("Started from (local time)", "2026-12-02T00:00")
    expect(screen.getByText("No recorded traces match these filters.")).toBeInTheDocument()
    fireEvent.click(screen.getByRole("button", { name: "Clear filters" }))
    change("HTTP code", "503")
    expect(screen.getByRole("row", { name: /Retry/ })).toBeInTheDocument()
    expect(screen.queryByRole("row", { name: /Provision sandbox/ })).toBeNull()
    change("HTTP code", "50")
    expect(screen.getByRole("alert")).toHaveTextContent("Enter an HTTP code")
  })
  it("shows bounded probe metadata on recorded trace rows and in details", async () => {
    const probe = { ...leaf, status: "error", probeOutcome: "connection_refused", exitCode: 1 }
    const wait = { ...root, spanId: "3333333333333333", parentSpanId: root.spanId, operation: "node.await_reconcile", reconcileWake: "timer" }
    const capture = dashboardSchema.parse({ ...dashboard, traceCapture: { ...dashboard.traceCapture, spans: [root, probe, wait] } }).traceCapture!
    render(<CapturedTrace capture={capture} />)
    fireEvent.click(screen.getByRole("row", { name: /Create to live/ }))
    expect(await screen.findByText("Connection refused")).toBeTruthy()
    expect(screen.getByText("Timer elapsed")).toBeTruthy()
    fireEvent.change(screen.getByRole("searchbox", { name: "Filter trace spans" }), { target: { value: "connection refused" } })
    fireEvent.click(screen.getByRole("button", { name: /Span details for container GET/ }))
    expect(screen.getByText("paprika.probe.outcome")).toBeTruthy()
    expect(screen.getByText("process.exit.code")).toBeTruthy()
  })
  it("rejects duplicate span IDs and unreviewed attribute fields", () => {
    for (const spans of [[root, root], [{ ...leaf, attributes: [{ key: "unreviewed", value: "value" }] }], [{ ...leaf, probeOutcome: "unreviewed" }]]) {
      expect(dashboardSchema.safeParse({ ...dashboard, traceCapture: { ...dashboard.traceCapture, spans } }).success).toBe(false)
    }
  })
})

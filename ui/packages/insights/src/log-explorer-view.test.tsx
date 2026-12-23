import { fireEvent, render, screen, waitFor, within } from "@testing-library/react"
import { describe, expect, it, vi } from "vitest"
import type { InsightsClient } from "./client"
import { buildLogHistogram, describeLogs, type LogEntry, type LogLevel } from "./log-explorer"
import { LogExplorerView } from "./log-explorer-view"

function line(id: string, agoMinutes: number, level: LogLevel, extra: Partial<LogEntry> = {}): LogEntry {
  const timestampMs = Date.now() - agoMinutes * 60_000
  return {
    id,
    timestampMs,
    timestamp: new Date(timestampMs).toISOString(),
    level,
    service: "checkout",
    region: "syd",
    message: `message ${id}`,
    attributes: { pod: "checkout-1" },
    ...extra,
  }
}

const LINES = [
  line("a", 2, "info"),
  line("b", 10, "error", { traceId: "trace-1", durationMs: 1400 }),
  line("c", 11, "warn", { service: "payments" }),
  line("d", 50, "debug"),
]

function view(queryLogs: InsightsClient["queryLogs"]) {
  return render(<LogExplorerView client={{ queryLogs } as unknown as InsightsClient} />)
}

describe("LogExplorerView", () => {
  it("states what came back and opens one line in place", async () => {
    view(vi.fn().mockResolvedValue(LINES))
    expect(await screen.findByText(/^4 lines from the last hour\. One is an error, at /)).toBeInTheDocument()
    const row = screen.getByRole("button", { name: /message b/ })
    fireEvent.click(row)
    expect(row).toHaveAttribute("aria-expanded", "true")
    expect(screen.getByText("trace-1")).toBeInTheDocument()
    fireEvent.click(screen.getByRole("button", { name: "Show what came around it" }))
    const around = screen.getByRole("list", { name: "Lines around this one" })
    expect(within(around).getAllByRole("listitem").map((item) => item.lastElementChild?.textContent)).toEqual([
      "message d",
      "message c",
      "message b",
      "message a",
    ])
    fireEvent.click(screen.getByRole("button", { name: "Mark it on charts" }))
    expect(await screen.findByRole("button", { name: "Marked on charts" })).toBeDisabled()
  })

  it("filters by level, asks by service, and steps back in time", async () => {
    const queryLogs = vi.fn().mockResolvedValue(LINES)
    view(queryLogs)
    await screen.findByRole("button", { name: /message b/ })
    fireEvent.click(screen.getByRole("button", { name: /^Warnings/ }))
    expect(screen.queryByRole("button", { name: /message b/ })).toBeNull()
    fireEvent.click(screen.getByRole("button", { name: /^All/ }))
    fireEvent.click(screen.getByRole("button", { name: "Earlier" }))
    expect(screen.queryByRole("button", { name: /message a/ })).toBeNull()
    expect(screen.getByText("2 to 4 of 4 lines")).toBeInTheDocument()
    fireEvent.click(screen.getByRole("button", { name: "Latest" }))
    expect(screen.getByRole("button", { name: /message a/ })).toBeInTheDocument()
    fireEvent.click(screen.getByRole("button", { name: "payments 1" }))
    await waitFor(() => expect(queryLogs).toHaveBeenLastCalledWith(expect.objectContaining({ query: '{service="payments"}' })))
  })

  it("says why it has no answer instead of showing an empty list", async () => {
    view(vi.fn().mockRejectedValue(new Error("no log provider is configured")))
    expect(await screen.findByRole("alert")).toHaveTextContent("no log provider is configured")
    expect(screen.queryByRole("list", { name: "Log lines" })).toBeNull()
  })
})

describe("describeLogs", () => {
  const options = { minutes: 360, limit: 5, clock: () => "07:35" }
  const now = Date.now()
  const describeAll = (lines: LogEntry[]) => describeLogs(lines, buildLogHistogram(lines, now - 360 * 60_000, now, 20), options)

  it("names the peak only when there is one, and never claims a full count at the limit", () => {
    expect(describeAll([])).toBe("No line in the last 6 hours answers this question.")
    expect(describeAll([line("a", 5, "info")])).toBe("One line from the last 6 hours. None is an error.")
    expect(describeAll([line("a", 5, "error"), line("b", 200, "error"), line("c", 3, "info")])).toBe(
      "3 lines from the last 6 hours. 2 are errors.",
    )
    expect(describeAll([line("a", 5, "error"), line("b", 5, "error"), line("c", 5, "info"), line("d", 9, "info"), line("e", 9, "info")])).toBe(
      "The newest 5 lines from the last 6 hours; more may exist. 2 are errors, with the peak around 07:35.",
    )
  })
})

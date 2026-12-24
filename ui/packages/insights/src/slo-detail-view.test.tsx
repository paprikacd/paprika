import { cleanup, fireEvent, render, screen, waitFor, within } from "@testing-library/react"
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest"
import type { QueryFetcher } from "./query"
import type { QueryRequest, QueryResult, Widget } from "./schema"
import { SloDetailView, type SloDetailViewProps } from "./slo-detail-view"
import type { SloConfig } from "./slo"

const DAY = 86400
// 24 Dec 2026, 00:00 UTC.
const END = Date.UTC(2026, 11, 24) / 1000
const config: SloConfig = { objective: 99.9, period: "7d", total: 'requests_total{service="shop"}', bad: 'requests_total{service="shop",code=~"5.."}' }
const widget = (changes: Partial<SloConfig> = {}): Widget =>
  ({ id: "goal", title: "Shop availability", type: "plugin", pluginId: "slo-summary", dataKind: "metrics", providerId: "prometheus", query: "", unit: "", config: { ...config, ...changes }, layout: { x: 0, y: 0, w: 6, h: 5 } }) as Widget

/** Answers like Prometheus: every total and bad window the query names, at every step of the range. */
function source(read: (at: { window: string; part: "total" | "bad"; daysAgo: number; group?: string }) => number | null, groups: (string | undefined)[] = [undefined]) {
  const asked: QueryRequest[] = []
  const fetcher: QueryFetcher = async (request) => {
    asked.push(request)
    const parts = [...request.query.matchAll(/"slo_part", "(total|bad)", "", ""\), "slo_window", "(\w+)"/g)]
    const count = Math.floor((request.end - request.start) / request.step) + 1
    return {
      kind: "metrics",
      series: parts.flatMap(([, part, window]) => groups.map((group) => ({
        name: `${part} ${window}`,
        labels: { slo_part: part!, slo_window: window!, ...(group ? { service: group } : {}) },
        points: Array.from({ length: count }, (_, index) => {
          const at = request.start + index * request.step
          return { timestamp: at * 1000, value: read({ part: part as "total" | "bad", window: window!, daysAgo: Math.round((END - at) / DAY), group }) }
        }),
      }))),
    } satisfies QueryResult
  }
  return { fetcher, asked }
}
/** 100,000 requests a day, so 700 may fail in the week. 420 did: 350 of them two days ago. */
const week = source(({ window, part, daysAgo }) => {
  if (part === "total") return window === "7d" ? 700_000 : window === "1d" ? 100_000 : 10_000
  if (window === "7d") return 420
  if (window === "1d") return daysAgo === 2 ? 350 : daysAgo === 5 ? 70 : 0
  return 0
})

function open(changes: Partial<SloDetailViewProps> = {}) {
  const props: SloDetailViewProps = {
    dashboard: { title: "Shop", timeZone: "UTC" },
    widget: widget(),
    provider: { name: "Omega Prometheus" },
    fetcher: week.fetcher,
    range: { start: END - DAY, end: END },
    onClose: vi.fn(),
    onEdit: vi.fn(),
    onOpenWindow: vi.fn(),
    ...changes,
  }
  render(<SloDetailView {...props} />)
  return props
}

beforeEach(() => { week.asked.length = 0 })
afterEach(cleanup)

describe("SloDetailView", () => {
  it("says what may fail, how much of it is left and which day spent the most", async () => {
    open()
    expect(await screen.findByTestId("slo-standing")).toHaveTextContent("1 request in 1,000 may fail over 7 days. 40% of that is left.")
    expect(screen.getByTestId("slo-left")).toHaveTextContent("40%")
    expect(await screen.findByRole("img", { name: /The allowance falls from 100% to 40%/ })).toBeVisible()
    // The day that spent the most is the one shown first.
    expect(screen.getByText("21 Dec, 00:00 to 22 Dec, 00:00.").parentElement).toHaveTextContent("99.65% good, 350 failed, 50% of the allowance.")
    const table = screen.getByRole("table", { name: "The days that spent the most" })
    expect(within(table).getAllByRole("row").slice(1).map((row) => row.textContent)).toEqual(["22 Dec, 00:0035050%", "19 Dec, 00:007010%"])
    expect(screen.getByText("420 of 700 allowed")).toBeVisible()
    expect(screen.getByText("Omega Prometheus, at 24 Dec, 00:00")).toBeVisible()
  })

  it("asks only for the objective's own counters, at the moment the card was read", async () => {
    open()
    await screen.findByRole("img", { name: /Burn over/ })
    expect(week.asked).toHaveLength(3)
    for (const request of week.asked) {
      expect(request).toMatchObject({ providerId: "prometheus", kind: "metrics", end: END })
      expect(request.query).toContain('increase(requests_total{service="shop"}[')
    }
    expect(week.asked.some((request) => request.step === DAY && request.start === END - 6 * DAY)).toBe(true)
  })

  it("picks a day with a press or an arrow key and opens the dashboard at it", async () => {
    const { onOpenWindow } = open()
    const days = await screen.findByRole("group", { name: "Days" })
    fireEvent.click(within(days).getByRole("button", { name: "The day to 19 Dec, 00:00, 10% of the allowance" }))
    expect(screen.getByText("18 Dec, 00:00 to 19 Dec, 00:00.")).toBeVisible()
    fireEvent.keyDown(days, { key: "ArrowRight" })
    expect(screen.getByText("19 Dec, 00:00 to 20 Dec, 00:00.").parentElement).toHaveTextContent("100% good, 0 failed, 0% of the allowance.")
    fireEvent.click(screen.getByRole("button", { name: "Open the dashboard at this day" }))
    expect(onOpenWindow).toHaveBeenCalledWith({ start: (END - 5 * DAY) * 1000, end: (END - 4 * DAY) * 1000 })
  })

  it("says that a pair is over only when both of its windows are", async () => {
    const { fetcher } = source(({ window, part }) => (part === "total" ? 10_000 : window === "7d" ? 5 : window === "5m" || window === "1h" ? 200 : window === "30m" ? 100 : 0))
    open({ fetcher })
    const pairs = await screen.findByRole("group", { name: "Burn windows" })
    expect(within(pairs).getByRole("button", { name: /1 hour and 5 min/ })).toHaveTextContent("20x, 20xOver")
    const slower = within(pairs).getByRole("button", { name: /6 hours and 30 min/ })
    expect(slower).toHaveTextContent("Under")
    fireEvent.click(slower)
    expect(screen.getByText(/The last 30 min passed .*, the last 6 hours did not\./)).toBeVisible()
  })

  it("names what is overspent instead of what is left", async () => {
    const { fetcher } = source(({ window, part }) => (part === "total" ? (window === "7d" ? 700_000 : 100_000) : window === "7d" ? 1050 : window === "1d" ? 150 : 0))
    open({ fetcher })
    expect(await screen.findByTestId("slo-standing")).toHaveTextContent("All of that is spent, and 50% more.")
    expect(screen.getByText("overspent")).toBeVisible()
    expect(screen.getByTestId("slo-detail")).toHaveAttribute("data-slo-state", "breaching")
  })

  it("leaves a day without a reading unknown", async () => {
    const { fetcher } = source(({ window, part, daysAgo }) => (window === "1d" && daysAgo > 3 ? null : part === "total" ? 100_000 : 0))
    open({ fetcher })
    const days = await screen.findByRole("group", { name: "Days" })
    expect(within(days).getAllByRole("button", { name: /no reading/ })).toHaveLength(3)
    expect(screen.getByText("Nothing failed in this period.")).toBeVisible()
  })

  it("shows one group at a time and lets another be picked", async () => {
    const { fetcher } = source(({ window, part, group }) => (part === "total" ? (window === "7d" ? 700_000 : 100_000) : group === "cart" && window === "7d" ? 630 : 0), ["shop", "cart"])
    open({ fetcher, widget: widget({ groupBy: "service", maxRows: 1 }) })
    // The one with the least left comes first, and a card that lists one group does not hide the other here.
    expect(await screen.findByRole("heading", { level: 1 })).toHaveTextContent("Shop availability")
    expect(await screen.findByTestId("slo-left")).toHaveTextContent("10%")
    fireEvent.click(screen.getByRole("button", { name: /By service/ }))
    fireEvent.click(screen.getByRole("button", { name: "shop" }))
    expect(screen.getByTestId("slo-left")).toHaveTextContent("100%")
    expect(screen.getByRole("heading", { level: 1 })).toHaveTextContent("shop")
  })

  it("says why there is nothing to show, and tries again", async () => {
    let calls = 0
    open({ fetcher: async () => { calls += 1; throw new Error("The source is away.") } })
    expect(await screen.findByRole("alert")).toHaveTextContent("The source did not answerThe source is away.")
    fireEvent.click(screen.getByRole("button", { name: "Try again" }))
    await waitFor(() => expect(calls).toBe(2))
    cleanup()
    open({ fetcher: async () => ({ kind: "metrics", series: [] }) })
    expect(await screen.findByText("There is no reading")).toBeVisible()
    expect(screen.queryByTestId("slo-left")).toBeNull()
  })

  it("does not offer to edit what cannot be edited here", async () => {
    open({ onEdit: undefined })
    await screen.findByTestId("slo-standing")
    expect(screen.queryByRole("button", { name: "Edit the goal" })).toBeNull()
  })
})

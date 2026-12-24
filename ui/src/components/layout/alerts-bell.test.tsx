import { QueryClient, QueryClientProvider } from "@tanstack/react-query"
import { render, screen, waitFor } from "@testing-library/react"
import { beforeEach, describe, expect, it, vi } from "vitest"

const sessionFetch = vi.hoisted(() => vi.fn())
vi.mock("@/lib/session-request", () => ({ sessionFetch }))

import { AlertsBell } from "./alerts-bell"

const rule = (state: string, severity = "warning", enabled = true) => ({ id: state + severity, name: "Rule", state, severity, enabled })
const answer = (rules: unknown[]) => new Response(JSON.stringify({ rules }), { status: 200 })

function show() {
  const client = new QueryClient()
  render(
    <QueryClientProvider client={client}>
      <AlertsBell />
    </QueryClientProvider>,
  )
  return client
}

describe("AlertsBell", () => {
  beforeEach(() => sessionFetch.mockReset())

  it("counts what fires and leaves out silenced, pending and switched-off rules", async () => {
    sessionFetch.mockResolvedValue(
      answer([rule("firing"), rule("firing", "critical"), rule("silenced", "critical"), rule("pending"), rule("normal"), rule("firing", "critical", false)]),
    )
    show()
    const bell = await screen.findByRole("link", { name: "Alerts, 2 firing, 1 critical" })
    expect(bell.getAttribute("href")).toMatch(/^\/dashboard\/insights\/?\?panel=alerts$/)
    expect(bell.querySelector("[data-tone=failed]")).toBeInTheDocument()
  })

  it("marks a warning by its own shape", async () => {
    sessionFetch.mockResolvedValue(answer([rule("firing")]))
    show()
    const bell = await screen.findByRole("link", { name: "Alerts, 1 firing" })
    expect(bell.querySelector("[data-tone=degraded]")).toBeInTheDocument()
  })

  it("has no mark while nothing fires", async () => {
    sessionFetch.mockResolvedValue(answer([rule("normal")]))
    show()
    const bell = await screen.findByRole("link", { name: "Alerts, none firing" })
    expect(bell.querySelector("[data-slot=status-glyph]")).toBeNull()
  })

  it("is not there without Insights", async () => {
    sessionFetch.mockResolvedValue(new Response("Insights service is not configured", { status: 503 }))
    show()
    await waitFor(() => expect(sessionFetch).toHaveBeenCalled())
    await waitFor(() => expect(screen.queryByRole("link")).toBeNull())
  })

  it("says so when it can no longer read them, instead of keeping an old count", async () => {
    sessionFetch.mockResolvedValueOnce(answer([rule("firing")])).mockResolvedValue(new Response("", { status: 502 }))
    const client = show()
    await screen.findByRole("link", { name: "Alerts, 1 firing" })
    await client.refetchQueries()
    const bell = await screen.findByRole("link", { name: "Alerts, not read just now" })
    expect(bell.querySelector("[data-slot=status-glyph]")).toBeNull()
  })
})

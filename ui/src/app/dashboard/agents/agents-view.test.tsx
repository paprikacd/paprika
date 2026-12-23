import { QueryClient, QueryClientProvider } from "@tanstack/react-query"
import { render, screen, waitFor, within } from "@testing-library/react"
import userEvent from "@testing-library/user-event"
import { beforeEach, describe, expect, it, vi } from "vitest"

const session = vi.hoisted(() => ({ sessionFetch: vi.fn() }))
vi.mock("@/lib/session-request", () => session)

import { AgentsView } from "./agents-view"

type Answer = { status?: number; body?: unknown; html?: boolean }

function agent(overrides: Record<string, unknown> = {}) {
  return {
    id: "grant-1",
    clientName: "Claude Code",
    clientId: "paprika-9fK2",
    returnsTo: "http://localhost:53682",
    scopes: ["paprika:read", "paprika:write"],
    approvedAt: "2026-12-02T01:00:00Z",
    lastRenewedAt: "2026-12-22T01:00:00Z",
    accessUntil: "2026-12-23T01:00:00Z",
    expiresAt: "2027-01-21T01:00:00Z",
    owner: { subject: "alice", email: "alice@example.com" },
    yours: true,
    ...overrides,
  }
}

function listOf(agents: unknown[], canManageEveryone = false) {
  return { agents, canManageEveryone, accessTokenSeconds: 86_400, signInMaxAgeSeconds: 604_800 }
}

/** Answers by "METHOD path"; anything not named is an endpoint that is off. */
function serve(answers: Record<string, Answer | (() => Answer)>) {
  session.sessionFetch.mockImplementation(async (input: string, init: RequestInit = {}) => {
    const answer = answers[`${init.method ?? "GET"} ${input}`]
    const { status = 200, body, html } = typeof answer === "function" ? answer() : (answer ?? { status: 404 })
    return new Response(html ? "<!doctype html>" : JSON.stringify(body ?? {}), {
      status,
      headers: { "Content-Type": html ? "text/html" : "application/json" },
    })
  })
}

function show() {
  render(
    <QueryClientProvider client={new QueryClient()}>
      <AgentsView />
    </QueryClientProvider>,
  )
}

const requests = () =>
  session.sessionFetch.mock.calls.map(([input, init]) => `${init?.method ?? "GET"} ${input}`)

describe("AgentsView", () => {
  beforeEach(() => session.sessionFetch.mockReset())

  it("lists the agents of both endpoints with what each may do", async () => {
    serve({
      "GET /mcp/agents": { body: listOf([agent()]) },
      "GET /observe/agents": {
        body: listOf([
          agent({
            id: "grant-2",
            clientName: undefined,
            clientId: "paprika-Tz6n",
            returnsTo: "https://chatgpt.com",
            scopes: ["paprika:observe"],
            approvedAt: undefined,
            lastRenewedAt: undefined,
          }),
        ]),
      },
    })
    show()

    const list = await screen.findByRole("list", { name: "Your agents" })
    const rows = within(list).getAllByRole("button")
    expect(rows).toHaveLength(2)
    expect(rows[0]).toHaveAccessibleName(/^Claude Code ?, your fleet, on a computer/)
    expect(rows[0]).toHaveAccessibleName(/It can see and change your fleet\./)
    // The first agent is the one the page tells more about.
    const fleet = screen.getByRole("region", { name: "Claude Code" })
    expect(within(fleet).getByText("It can see and change your fleet.")).toBeInTheDocument()
    expect(within(fleet).getByText("The computer it runs on")).toBeInTheDocument()
    expect(within(fleet).getByText("paprika-9fK2")).toBeInTheDocument()
    expect(within(fleet).getByText("2 Dec 2026")).toBeInTheDocument()

    // Without a name, its client ID stands in.
    await userEvent.click(within(list).getByRole("button", { name: /^paprika-Tz6n/ }))
    const observe = screen.getByRole("region", { name: "paprika-Tz6n" })
    expect(within(observe).getByText("It can read your signals, and change nothing.")).toBeInTheDocument()
    expect(within(observe).getByText("chatgpt.com")).toBeInTheDocument()
    expect(within(observe).getByText("Before Paprika kept the date")).toBeInTheDocument()
    expect(within(observe).getByText("Not since it was let in")).toBeInTheDocument()
    expect(screen.queryByRole("region", { name: "Claude Code" })).not.toBeInTheDocument()

    expect(screen.getByText(/^Two agents can use Paprika as you\. One of them can change your fleet/)).toBeInTheDocument()
    expect(screen.getByText(/Agents choose their own names/)).toBeInTheDocument()
    expect(screen.queryByRole("group", { name: "Whose agents" })).not.toBeInTheDocument()
    expect(screen.queryByText("alice@example.com")).not.toBeInTheDocument()
  })

  it("names a permission it has no column for", async () => {
    serve({ "GET /mcp/agents": { body: listOf([agent({ scopes: ["paprika:read", "paprika:future"] })]) } })
    show()
    const detail = await screen.findByRole("region", { name: "Claude Code" })
    expect(within(detail).getByText("Also allowed")).toBeInTheDocument()
    expect(within(detail).getByText("paprika:future")).toBeInTheDocument()
  })

  it("ends an agent only after it has said how long the agent can go on", async () => {
    const user = userEvent.setup()
    serve({
      "GET /mcp/agents": { body: listOf([agent()]) },
      "DELETE /mcp/agents/grant-1": { body: { id: "grant-1", accessUntil: "2026-12-23T01:00:00Z" } },
    })
    show()

    await user.click(await screen.findByRole("button", { name: "End access for Claude Code" }))
    const confirm = screen.getByRole("group", { name: "End access for Claude Code?" })
    expect(confirm).toHaveFocus()
    expect(confirm).toHaveTextContent(/What it already holds works until .+ at the latest/)
    expect(confirm).toHaveTextContent(/it can still make changes/)
    expect(requests()).not.toContain("DELETE /mcp/agents/grant-1")

    await user.click(within(confirm).getByRole("button", { name: "End it" }))
    expect(await screen.findByRole("status")).toHaveTextContent(/can't renew any more.+at the latest/)
    expect(screen.getAllByText("Ended")).toHaveLength(2) // in its row, and beside its name
    expect(screen.getByText("None can use Paprika as you any more.")).toBeInTheDocument()
    expect(screen.queryByRole("button", { name: /End access/ })).not.toBeInTheDocument()
    expect(requests().filter((line) => line.startsWith("DELETE"))).toHaveLength(1)
  })

  it("keeps the agent when the person changes their mind", async () => {
    const user = userEvent.setup()
    serve({ "GET /mcp/agents": { body: listOf([agent({ scopes: ["paprika:read"] })]) } })
    show()

    await user.click(await screen.findByRole("button", { name: "End access for Claude Code" }))
    expect(screen.queryByText(/still make changes/)).not.toBeInTheDocument()
    await user.click(screen.getByRole("button", { name: "Keep it" }))
    expect(screen.getByRole("button", { name: "End access for Claude Code" })).toBeInTheDocument()
    expect(requests().some((line) => line.startsWith("DELETE"))).toBe(false)
  })

  it("says so when ending fails, and lets the person try again", async () => {
    const user = userEvent.setup()
    let status = 503
    serve({
      "GET /mcp/agents": { body: listOf([agent()]) },
      "DELETE /mcp/agents/grant-1": () => ({ status, body: { accessUntil: "2026-12-23T01:00:00Z" } }),
    })
    show()

    await user.click(await screen.findByRole("button", { name: "End access for Claude Code" }))
    await user.click(screen.getByRole("button", { name: "End it" }))
    expect(await screen.findByRole("alert")).toHaveTextContent("Paprika could not end this access. Try again.")
    expect(screen.queryByText("Ended")).not.toBeInTheDocument()

    status = 200
    await user.click(screen.getByRole("button", { name: "End it" }))
    expect(await screen.findAllByText("Ended")).toHaveLength(2)
  })

  it("does not claim an end time for access that had already gone", async () => {
    const user = userEvent.setup()
    serve({
      "GET /mcp/agents": { body: listOf([agent()]) },
      "DELETE /mcp/agents/grant-1": { status: 404 },
    })
    show()

    await user.click(await screen.findByRole("button", { name: "End access for Claude Code" }))
    await user.click(screen.getByRole("button", { name: "End it" }))
    expect(await screen.findByRole("status")).toHaveTextContent(/already ended or changed/)
  })

  it("shows whose each agent is to someone who can manage everyone's", async () => {
    const user = userEvent.setup()
    const bobs = agent({ id: "grant-3", owner: { subject: "bob", email: "bob@example.com" }, yours: false })
    serve({
      "GET /mcp/agents": { body: listOf([agent()], true) },
      "GET /mcp/agents?everyone=true": { body: listOf([agent(), bobs], true) },
      // Admin on one endpoint only: the other still lists the person's own.
      "GET /observe/agents": { body: listOf([]) },
      "GET /observe/agents?everyone=true": { status: 403 },
      "DELETE /mcp/agents/grant-3": { body: { id: "grant-3", accessUntil: "2026-12-23T01:00:00Z" } },
    })
    show()

    await user.click(await screen.findByRole("button", { name: "Show everyone's agents" }))
    const row = await screen.findByRole("button", { name: /bob@example\.com/ })
    expect(screen.getByText("alice@example.com (you)")).toBeInTheDocument()
    await user.click(row)
    const detail = screen.getByRole("region", { name: "Claude Code" })
    expect(within(detail).getByText("bob@example.com")).toBeInTheDocument()
    expect(within(detail).getByText("It can see and change the fleet.")).toBeInTheDocument()
    await user.click(within(detail).getByRole("button", { name: "End access for Claude Code" }))
    await user.click(within(detail).getByRole("button", { name: "End it" }))
    await waitFor(() => expect(requests()).toContain("DELETE /mcp/agents/grant-3"))
    expect(screen.queryByRole("alert")).not.toBeInTheDocument()
  })

  it("shows the endpoint that answered when the other did not", async () => {
    serve({ "GET /mcp/agents": { body: listOf([agent()]) }, "GET /observe/agents": { status: 503 } })
    show()

    expect(await screen.findByRole("heading", { name: "Claude Code" })).toBeInTheDocument()
    expect(screen.getByRole("alert")).toHaveTextContent(/Observe agents did not load/)
  })

  it("says connected agents keep working when nothing loads, and tries again", async () => {
    const user = userEvent.setup()
    serve({ "GET /mcp/agents": { status: 503 } })
    show()

    expect(await screen.findByText("The list did not load")).toBeInTheDocument()
    expect(screen.getByText(/keep working/)).toBeInTheDocument()
    serve({ "GET /mcp/agents": { body: listOf([agent()]) } })
    await user.click(screen.getByRole("button", { name: "Try again" }))
    expect(await screen.findByRole("heading", { name: "Claude Code" })).toBeInTheDocument()
  })

  it("invites the first connection when there is none", async () => {
    serve({ "GET /mcp/agents": { body: listOf([]) } })
    show()

    expect(await screen.findByText("None yet")).toBeInTheDocument()
    expect(screen.getByRole("link", { name: "Connect your first" })).toHaveAttribute("href", expect.stringMatching(/^\/dashboard\/agents\/connect/))
  })

  it("tells agents that are off apart from an empty list", async () => {
    // With an endpoint off, the console answers its path with the HTML shell.
    serve({ "GET /mcp/agents": { html: true } })
    show()

    expect(await screen.findByText("Agents are switched off")).toBeInTheDocument()
    expect(screen.queryByText("None yet")).not.toBeInTheDocument()
    expect(screen.queryByRole("link", { name: /^Connect/ })).not.toBeInTheDocument()
  })
})

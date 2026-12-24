import { QueryClient, QueryClientProvider } from "@tanstack/react-query"
import { act, render, screen } from "@testing-library/react"
import userEvent from "@testing-library/user-event"
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest"

const session = vi.hoisted(() => ({ sessionFetch: vi.fn() }))
vi.mock("@/lib/session-request", () => session)
const clipboard = vi.hoisted(() => ({ copyToClipboard: vi.fn() }))
vi.mock("@/lib/clipboard", () => clipboard)

import { ConnectView } from "./connect-view"

/** Which endpoints are on; one that is off is answered by the console's own page. */
function serve(...on: string[]) {
  session.sessionFetch.mockImplementation(async (input: string) =>
    on.includes(input)
      ? Response.json({ agents: [], canManageEveryone: false, accessTokenSeconds: 86_400, signInMaxAgeSeconds: 604_800 })
      : new Response("<!doctype html>", { headers: { "Content-Type": "text/html" } }),
  )
}

function show() {
  render(
    <QueryClientProvider client={new QueryClient()}>
      <ConnectView />
    </QueryClientProvider>,
  )
}

/** What the copy button hands over is what the page shows. */
async function copied(button: string) {
  clipboard.copyToClipboard.mockResolvedValue(undefined)
  await userEvent.click(screen.getByRole("button", { name: button }))
  return clipboard.copyToClipboard.mock.lastCall?.[0]
}

describe("ConnectView", () => {
  const here = window.location.origin

  beforeEach(() => {
    session.sessionFetch.mockReset()
    clipboard.copyToClipboard.mockReset()
    serve("/mcp/agents", "/observe/agents")
  })

  it("gives the commands for each agent, with the address of this console", async () => {
    const user = userEvent.setup()
    show()
    expect(await copied("Copy the commands")).toBe(
      `claude mcp add --scope user --transport http paprika ${here}/mcp\nclaude mcp login paprika`,
    )
    await user.click(screen.getByRole("radio", { name: "Codex" }))
    expect(await copied("Copy the commands")).toBe(`codex mcp add paprika --url ${here}/mcp\ncodex mcp login paprika`)
    await user.click(screen.getByRole("button", { name: "Your signals" }))
    expect(await copied("Copy the commands")).toBe(
      `codex mcp add paprika_observe --url ${here}/observe/mcp\ncodex mcp login paprika_observe --scopes paprika:observe`,
    )
    await user.click(screen.getByRole("radio", { name: "Another agent" }))
    expect(await copied("Copy the address")).toBe(`${here}/observe/mcp`)
  })

  it("asks for one connection where one address covers both", async () => {
    session.sessionFetch.mockImplementation(async () =>
      Response.json({ agents: [], canManageEveryone: false, accessTokenSeconds: 86_400, signInMaxAgeSeconds: 604_800, scopesSupported: ["paprika:read", "paprika:write", "paprika:observe"] }),
    )
    show()
    expect(await screen.findByText(/One connection for your fleet and your signals/)).toBeInTheDocument()
    expect(screen.queryByRole("button", { name: "Your signals" })).toBeNull()
    expect(await copied("Copy the commands")).toContain(`${here}/mcp\n`)
  })

  it.each([
    ["Cursor", "Add to Cursor", { url: `${here}/mcp` }],
    ["VS Code", "Add to VS Code", { name: "paprika", type: "http", url: `${here}/mcp` }],
  ])("opens %s with this console filled in, and sends its address nowhere else", async (agent, button, config) => {
    show()
    await userEvent.click(screen.getByRole("radio", { name: agent }))
    const href = screen.getByRole("link", { name: button }).getAttribute("href") ?? ""
    if (agent === "Cursor") {
      const link = new URL(href)
      expect(link.protocol).toBe("cursor:")
      expect(link.searchParams.get("name")).toBe("paprika")
      expect(JSON.parse(atob(link.searchParams.get("config") ?? ""))).toEqual(config)
    } else {
      expect(href.startsWith("vscode:mcp/install?")).toBe(true)
      expect(JSON.parse(decodeURIComponent(href.slice("vscode:mcp/install?".length)))).toEqual(config)
    }
    expect(JSON.parse(await copied("Copy for mcp.json"))).toBeTruthy()
  })

  describe("while it waits", () => {
    const grant = (id: string, overrides = {}) => ({
      id, clientName: "Claude Code", clientId: "paprika-9fK2", scopes: ["paprika:read"], approvedAt: "2026-12-24T01:00:00Z",
      owner: { subject: "alice" }, yours: true, ...overrides,
    })
    let fleet: unknown[]
    beforeEach(() => {
      vi.useFakeTimers({ shouldAdvanceTime: true })
      fleet = [grant("old")]
      session.sessionFetch.mockImplementation(async (input: string) =>
        Response.json({ agents: input === "/mcp/agents" ? fleet : [], canManageEveryone: false, accessTokenSeconds: 86_400, signInMaxAgeSeconds: 604_800 }))
    })
    afterEach(() => { vi.useRealTimers() })

    it("notices the agent that is let in, and says what it can do", async () => {
      show()
      await act(() => vi.advanceTimersByTimeAsync(5_000))
      expect(screen.getByRole("heading", { name: "Say yes" })).toBeInTheDocument()

      fleet = [grant("old"), grant("undated", { approvedAt: undefined }), grant("new", { clientName: "Codex" })]
      await act(() => vi.advanceTimersByTimeAsync(5_000))
      expect(screen.getByRole("heading", { name: "It is in" })).toBeInTheDocument()
      expect(screen.getByText(/just connected. It can see your fleet, and change nothing/)).toHaveTextContent("Codex")

      const asked = session.sessionFetch.mock.calls.length
      await act(() => vi.advanceTimersByTimeAsync(60_000))
      expect(session.sessionFetch.mock.calls.length).toBe(asked)
    })

    it("stops looking after a while", async () => {
      show()
      await act(() => vi.advanceTimersByTimeAsync(16 * 60_000))
      const asked = session.sessionFetch.mock.calls.length
      await act(() => vi.advanceTimersByTimeAsync(60_000))
      expect(session.sessionFetch.mock.calls.length).toBe(asked)
    })
  })

  it("says so when it could not copy", async () => {
    show()
    clipboard.copyToClipboard.mockRejectedValue(new Error("blocked"))
    await userEvent.click(screen.getByRole("button", { name: "Copy it" }))
    expect(await screen.findByText(/Select the text and copy it yourself/)).toBeInTheDocument()
  })

  it("offers only the endpoint that is on", async () => {
    serve("/observe/agents")
    show()
    expect(await screen.findByText("The fleet is not open to agents on this console.")).toBeInTheDocument()
    expect(screen.getByRole("button", { name: "Your fleet" })).toBeDisabled()
    expect(await copied("Copy the commands")).toContain(`${here}/observe/mcp`)
  })

  it("says that agents are off instead of giving an address that does not answer", async () => {
    serve()
    show()
    expect(await screen.findByText("Agents are switched off")).toBeInTheDocument()
    expect(screen.queryByText(/claude mcp add/)).not.toBeInTheDocument()
  })

  it("still helps when it cannot tell what is on", async () => {
    session.sessionFetch.mockRejectedValue(new Error("offline"))
    show()
    expect(await screen.findByText(/claude mcp add/)).toBeInTheDocument()
    expect(screen.getByRole("button", { name: "Your signals" })).toBeEnabled()
  })
})

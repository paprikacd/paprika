import { QueryClient, QueryClientProvider } from "@tanstack/react-query"
import { render, screen } from "@testing-library/react"
import userEvent from "@testing-library/user-event"
import { beforeEach, describe, expect, it, vi } from "vitest"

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

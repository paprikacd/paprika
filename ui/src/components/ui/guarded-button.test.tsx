import { QueryClient, QueryClientProvider } from "@tanstack/react-query"
import { render, screen, waitFor } from "@testing-library/react"
import userEvent from "@testing-library/user-event"
import { beforeEach, describe, expect, it, vi } from "vitest"

import { GetMyAccessResponse } from "@/gen/paprika/v1/api_pb"

const client = vi.hoisted(() => ({ getMyAccess: vi.fn() }))
vi.mock("@/lib/use-application-data", () => ({ applicationClient: client }))

import { ApplicationAccessProvider } from "@/lib/access"

import { GuardedButton } from "./guarded-button"

const reason = "You're a Viewer on application prod/web. Syncing needs Deployer. Ask sam@example.com."
const refused = (mode: string) =>
  new GetMyAccessResponse({ mode, permissions: [{ permission: "applications.sync", allowed: false, role: "deployer", reason }] })

function show(onClick: () => void) {
  render(
    <QueryClientProvider client={new QueryClient()}>
      <ApplicationAccessProvider namespace="prod" name="web">
        <GuardedButton needs="applications.sync" onClick={onClick}>Sync now</GuardedButton>
      </ApplicationAccessProvider>
    </QueryClientProvider>,
  )
  return screen.getByRole("button", { name: "Sync now" })
}

describe("GuardedButton", () => {
  beforeEach(() => {
    client.getMyAccess.mockReset()
  })

  it("stays in reach and says why it is off", async () => {
    client.getMyAccess.mockResolvedValue(refused("enforce"))
    const onClick = vi.fn()
    show(onClick)
    await waitFor(() => expect(screen.getByRole("button", { name: "Sync now" })).toHaveAttribute("aria-disabled", "true"))
    await userEvent.tab()
    const button = screen.getByRole("button", { name: "Sync now" })
    expect(button).toHaveFocus()
    expect(screen.getByRole("tooltip")).toHaveTextContent(reason)
    expect(button).toHaveAccessibleDescription(reason)
    await userEvent.click(button)
    expect(onClick).not.toHaveBeenCalled()
  })

  // Only roles that decide may take a button away. The server has the last word
  // in every other case.
  it.each([
    ["a report", refused("report")],
    ["old rules", new GetMyAccessResponse({ mode: "legacy" })],
    ["a server without an answer", undefined],
  ])("works as before under %s", async (_, answer) => {
    if (answer) client.getMyAccess.mockResolvedValue(answer)
    else client.getMyAccess.mockRejectedValue(new Error("unimplemented"))
    const onClick = vi.fn()
    show(onClick)
    await waitFor(() => expect(client.getMyAccess).toHaveBeenCalled())
    await userEvent.click(screen.getByRole("button", { name: "Sync now" }))
    expect(onClick).toHaveBeenCalledOnce()
    expect(screen.getByRole("button", { name: "Sync now" })).not.toHaveAttribute("aria-disabled")
  })
})

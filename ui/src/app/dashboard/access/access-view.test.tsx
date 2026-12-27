import { QueryClient, QueryClientProvider } from "@tanstack/react-query"
import { render, screen } from "@testing-library/react"
import { beforeEach, describe, expect, it, vi } from "vitest"

import { GetMyAccessResponse } from "@/gen/paprika/v1/api_pb"

const client = vi.hoisted(() => ({ getMyAccess: vi.fn() }))
vi.mock("@/lib/use-application-data", () => ({ applicationClient: client }))

import { hasNoRole } from "@/lib/access"

import { AccessView } from "./access-view"

function show(answer: ConstructorParameters<typeof GetMyAccessResponse>[0]) {
  client.getMyAccess.mockResolvedValue(new GetMyAccessResponse(answer))
  render(
    <QueryClientProvider client={new QueryClient()}>
      <AccessView />
    </QueryClientProvider>,
  )
}

describe("AccessView", () => {
  beforeEach(() => {
    client.getMyAccess.mockReset()
  })

  it("lists the roles someone was given, and where they count", async () => {
    show({
      mode: "enforce", subject: "oidc|42", email: "sam@example.com", agentRole: "deployer",
      grants: [
        { role: "viewer" },
        { role: "deployer", namespaces: ["prod"], projects: ["checkout"], applications: ["web", "api-*"], limited: true },
      ],
    })
    expect(await screen.findByText("You have 2 roles. They decide what you may do.")).toBeVisible()
    expect(screen.getByRole("row", { name: /^Viewer Everywhere/ })).toBeVisible()
    expect(screen.getByRole("row", { name: /^Deployer Applications called web and api-\*, in project checkout, in namespace prod/ })).toHaveTextContent(
      "An older rule of this install allows less there.",
    )
    expect(screen.getByText("sam@example.com")).toBeVisible()
    expect(screen.getByText(/up to Deployer/)).toBeVisible()
  })

  it("shows someone without a role why the console is empty", () => {
    expect(hasNoRole(new GetMyAccessResponse({ mode: "enforce" }))).toBe(true)
    expect(hasNoRole(new GetMyAccessResponse({ mode: "enforce", grants: [{ role: "viewer" }] }))).toBe(false)
    expect(hasNoRole(new GetMyAccessResponse({ mode: "report" }))).toBe(false)
    expect(hasNoRole(undefined)).toBe(false)
  })

  it("tells someone without a role what to ask for", async () => {
    show({ mode: "enforce", subject: "oidc|42", agentRole: "deployer" })
    expect(await screen.findByRole("heading", { name: "No role yet" })).toBeVisible()
    expect(screen.getByText("oidc|42")).toBeVisible()
    expect(screen.queryByRole("table")).toBeNull()
  })

  it("says that a report decides nothing", async () => {
    show({ mode: "report", subject: "sam", agentRole: "deployer", grants: [{ role: "owner", namespaces: ["prod"], projects: ["checkout"] }] })
    expect(await screen.findByText("Roles don't decide anything yet. This is what they would give you.")).toBeVisible()
  })

  it("leads an admin of the whole install to the report, and nobody else", async () => {
    show({ mode: "report", subject: "root", agentRole: "deployer", grants: [{ role: "admin" }] })
    expect(await screen.findByRole("link", { name: "See what roles would refuse" })).toHaveAttribute("href", expect.stringMatching(/^\/dashboard\/access\/report\/?$/))
  })

  it.each([
    { mode: "enforce", grants: [{ role: "admin" }] },
    { mode: "report", grants: [{ role: "admin", namespaces: ["prod"] }, { role: "owner" }] },
  ])("shows no way to a report that would not open: $mode", async (answer) => {
    show({ subject: "sam", agentRole: "deployer", ...answer })
    await screen.findByRole("table", { name: "Your roles" })
    expect(screen.queryByRole("link", { name: "See what roles would refuse" })).toBeNull()
  })

  it.each([
    ["legacy", "Roles are off here. The rules of this install decide what you may do."],
    ["off", "Nobody signs in here, so everyone who can open this page may do everything."],
  ])("explains an install without roles: %s", async (mode, sentence) => {
    show({ mode })
    expect(await screen.findByText(sentence)).toBeVisible()
    expect(screen.getByRole("heading", { name: "Roles are off" })).toBeVisible()
  })
})

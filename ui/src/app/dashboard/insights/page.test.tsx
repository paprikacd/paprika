import { act, render, screen, waitFor } from "@testing-library/react"
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest"
import InsightsPage from "./page"

const state = vi.hoisted(() => ({
  snapshot: { status: "authenticated", identityKey: "account-a", identityEpoch: 1, idToken: "first", revision: 1 },
  listeners: new Set<() => void>(), mounts: 0, push: vi.fn(),
}))
vi.mock("next/navigation", () => ({ useRouter: () => ({ push: state.push }), useSearchParams: () => new URLSearchParams(window.location.search) }))
vi.mock("@paprika/insights-ui/core", async (importOriginal) => ({
  ...await importOriginal<typeof import("@paprika/insights-ui/core")>(),
  createInsightsClient: vi.fn(() => ({ validate: vi.fn() })),
}))
vi.mock("@/lib/browser-session", () => ({
  getSessionSnapshot: () => state.snapshot,
  getServerSessionSnapshot: () => state.snapshot,
  subscribeSession: (listener: () => void) => { state.listeners.add(listener); return () => state.listeners.delete(listener) },
  ensureValidSession: vi.fn(), recoverUnauthorized: vi.fn(), clearRejectedSession: vi.fn(),
}))
vi.mock("@/lib/session-request", () => ({
  sessionFetch: vi.fn().mockResolvedValue(new Response(JSON.stringify({ applications: [] }), { status: 200 })),
}))
vi.mock("next/dynamic", async () => {
  const React = await import("react")
  const { HostLink, useHostBridge } = await import("@paprika/insights-ui/core")
  // The workspace's view of the host: its routes, and one host-owned link and navigation.
  function Host() {
    const bridge = useHostBridge()
    return <span data-testid="host" data-base={bridge.basePath} data-observability={bridge.observabilityPath} data-demo={bridge.demoHome}>
      <HostLink href={bridge.observabilityPath ?? ""}>Manage providers</HostLink>
      <button type="button" onClick={() => bridge.onNavigate?.(`${bridge.basePath}?dashboard=next`)}>Navigate</button>
    </span>
  }
  return { default: () => function Workspace({ initialExample, embed, view, cache, onBack, client }: { client: { validate?: unknown }; initialExample: boolean; embed?: { widgetId: string; theme?: string } | null; view?: string; cache?: { snapshotOwner?: string }; onBack?: () => void }) {
    const [mount] = React.useState(() => ++state.mounts)
    return <p data-owner={cache?.snapshotOwner ?? ""} data-server-checks={client.validate ? "yes" : "no"}>Workspace {mount} {initialExample ? "example" : "live"}{embed ? ` embed ${embed.widgetId} ${embed.theme ?? "preference"}` : ""}{view ? ` view ${view}` : ""}<button type="button" onClick={onBack}>Back</button><Host /></p>
  } }
})
beforeEach(() => {
  state.snapshot = { status: "authenticated", identityKey: "account-a", identityEpoch: 1, idToken: "first", revision: 1 }
  state.mounts = 0
  window.history.replaceState(null, "", "/dashboard/insights/?dashboard=service")
})
afterEach(() => { state.listeners.clear(); window.history.replaceState(null, "", "/"); vi.unstubAllEnvs() })
function update(next: Partial<typeof state.snapshot>) {
  act(() => { state.snapshot = { ...state.snapshot, ...next }; state.listeners.forEach(listener => listener()) })
}
describe("Insights workspace identity boundary", () => {
  it("preserves edits and local query cache on token renewal but remounts on account changes", async () => {
    render(<InsightsPage />)
    await screen.findByText("Workspace 1 live")
    update({ idToken: "renewed", revision: 2 })
    expect(screen.getByText("Workspace 1 live")).toBeInTheDocument()
    update({ identityKey: "account-b", identityEpoch: 2, idToken: "other", revision: 3 })
    await screen.findByText("Workspace 2 live")
    update({ identityEpoch: 3, revision: 4 })
    await screen.findByText("Workspace 3 live")
  })
  it("opens embed mode for an embed link and the workspace otherwise", async () => {
    window.history.replaceState(null, "", "/dashboard/insights/?dashboard=service&embed=requests&theme=dark")
    const { unmount } = render(<InsightsPage />)
    await screen.findByText("Workspace 1 live embed requests dark")
    unmount()
    window.history.replaceState(null, "", "/dashboard/insights/?dashboard=service")
    render(<InsightsPage />)
    await screen.findByText("Workspace 2 live")
  })
  it("opens the chart browser for its own address, and no other view", async () => {
    window.history.replaceState(null, "", "/dashboard/insights/?view=charts&example=1")
    const { unmount } = render(<InsightsPage />)
    await screen.findByText("Workspace 1 example view charts")
    unmount()
    window.history.replaceState(null, "", "/dashboard/insights/?view=settings")
    render(<InsightsPage />)
    await screen.findByText("Workspace 2 live")
  })
  it("names the identity key as snapshot owner whatever the session status, and none without a key", async () => {
    state.snapshot = { ...state.snapshot, status: "loading" as "authenticated" }
    const { unmount } = render(<InsightsPage />)
    expect((await screen.findByText("Workspace 1 live")).getAttribute("data-owner")).toBe("account-a")
    unmount()
    state.snapshot = { ...state.snapshot, identityKey: null as unknown as string }
    render(<InsightsPage />)
    expect((await screen.findByText("Workspace 2 live")).getAttribute("data-owner")).toBe("")
  })
  it("keeps anonymous example dashboards available", async () => {
    window.history.replaceState(null, "", "/dashboard/insights/?example=1")
    render(<InsightsPage />)
    await waitFor(() => expect(screen.getByText("Workspace 1 example")).toBeInTheDocument())
  })
})

describe("public demo build", () => {
  it("opens the sample workspace without the example flag and goes back to the site the build names", async () => {
    vi.stubEnv("NEXT_PUBLIC_PAPRIKA_DEMO_HOME", "/paprika/")
    const assign = vi.fn()
    vi.stubGlobal("location", { ...window.location, search: "?dashboard=service", assign })
    try {
      render(<InsightsPage />)
      // A static site has no server to dry-run a dashboard against.
      expect(await screen.findByText(/Workspace 1 example/)).toHaveAttribute("data-server-checks", "no")
      screen.getByRole("button", { name: "Back" }).click()
      expect(assign).toHaveBeenCalledWith("/paprika/")
    } finally { vi.unstubAllGlobals() }
  })
  it("leaves an ordinary build live and on the console", async () => {
    render(<InsightsPage />)
    expect(await screen.findByText(/Workspace 1 live/)).toHaveAttribute("data-server-checks", "yes")
  })
})

describe("host bridge", () => {
  it("names the console's Insights and Observability routes, with no demo home in an ordinary build", async () => {
    render(<InsightsPage />)
    const host = await screen.findByTestId("host")
    expect(host).toHaveAttribute("data-base", "/dashboard/insights/")
    expect(host).toHaveAttribute("data-observability", "/dashboard/observability/")
    expect(host).toHaveAttribute("data-demo", "")
    // Outside a Next build, next/link drops the trailing slash that trailingSlash: true keeps.
    expect(screen.getByRole("link", { name: "Manage providers" }).getAttribute("href")).toMatch(/^\/dashboard\/observability\/?$/)
  })
  it("carries the build's base path, and hands next/link and the router the path without it", async () => {
    vi.stubEnv("NEXT_PUBLIC_BASE_PATH", "/paprika")
    vi.stubEnv("NEXT_PUBLIC_PAPRIKA_DEMO_HOME", "https://example.test")
    state.push.mockClear()
    render(<InsightsPage />)
    const host = await screen.findByTestId("host")
    expect(host).toHaveAttribute("data-base", "/paprika/dashboard/insights/")
    expect(host).toHaveAttribute("data-observability", "/paprika/dashboard/observability/")
    expect(host).toHaveAttribute("data-demo", "https://example.test")
    // next/link adds the base path itself; this test build has none, so the href shows what the link was given.
    // Outside a Next build, next/link drops the trailing slash that trailingSlash: true keeps.
    expect(screen.getByRole("link", { name: "Manage providers" }).getAttribute("href")).toMatch(/^\/dashboard\/observability\/?$/)
    screen.getByRole("button", { name: "Navigate" }).click()
    expect(state.push).toHaveBeenCalledWith("/dashboard/insights/?dashboard=next")
  })
})

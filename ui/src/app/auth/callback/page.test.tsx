import { render, screen, waitFor } from "@testing-library/react"
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest"
const navigation = vi.hoisted(() => ({ search: "", router: { replace: vi.fn() } }))
const auth = vi.hoisted(() => ({ consumeReturnTo: vi.fn<() => string | null>(), exchange: vi.fn() }))
vi.mock("next/navigation", () => ({ useSearchParams: () => new URLSearchParams(navigation.search), useRouter: () => navigation.router }))
vi.mock("@/lib/auth-context", () => ({ consumeReturnTo: auth.consumeReturnTo }))
vi.mock("@/lib/browser-session", async (original) => ({ AccountRefusedError: (await original<typeof import("@/lib/browser-session")>()).AccountRefusedError, exchangeAuthorizationCode: auth.exchange, getSessionSnapshot: () => ({ user: { sub: "ada", email: "ada@example.test", name: "Ada Lovelace" } }) }))
import { AccountRefusedError } from "@/lib/browser-session"
import CallbackPage from "./page"
const originalLocation = window.location
beforeEach(() => {
  navigation.search = "code=auth-code&state=expected-state"; navigation.router.replace.mockReset()
  sessionStorage.setItem("paprika_expected_state", "expected-state"); sessionStorage.setItem("paprika_code_verifier", "verifier"); sessionStorage.setItem("paprika_redirect_uri", "https://console.example/auth/callback"); sessionStorage.setItem("paprika_login_provider", "google")
  auth.consumeReturnTo.mockReset().mockReturnValue(null); auth.exchange.mockReset().mockResolvedValue(undefined)
  Object.defineProperty(window, "location", { value: { href: "", origin: "https://console.example" }, configurable: true, writable: true })
})
afterEach(() => { vi.restoreAllMocks(); sessionStorage.clear(); Object.defineProperty(window, "location", { value: originalLocation, configurable: true, writable: true }) })
describe("callback", () => {
  it("hands PKCE to the serialized browser session exchange and replaces the route", async () => {
    render(<CallbackPage />)
    await waitFor(() => expect(auth.exchange).toHaveBeenCalledWith({ code: "auth-code", codeVerifier: "verifier", redirectUri: "https://console.example/auth/callback", state: "expected-state" }, "google"))
    await waitFor(() => expect(navigation.router.replace).toHaveBeenCalledWith("/dashboard/"))
    expect(sessionStorage.getItem("paprika_code_verifier")).toBeNull()
  })
  it("shows real progress, then greets the signed-in account", async () => {
    let finish!: () => void
    auth.exchange.mockReturnValue(new Promise<void>((resolve) => { finish = resolve }))
    render(<CallbackPage />)
    expect(await screen.findByText("Check it is you with Google")).toBeVisible()
    expect(screen.getByText("Secure your session").closest("li")).toHaveAttribute("data-state", "active")
    finish()
    expect(await screen.findByRole("heading", { name: "Welcome, Ada." })).toBeVisible()
    expect(screen.getByText("Open your console").closest("li")).toHaveAttribute("data-state", "active")
  })
  it.each([
    ["/dashboard/search?q=a?b=c", "/dashboard/search/?q=a?b=c"],
    ["/dashboard/pipelines", "/dashboard/pipelines/"],
    ["//evil.example/x", "/dashboard/"], ["/login?x=1", "/dashboard/"],
  ])("safely restores return destination %s", async (saved, expected) => {
    auth.consumeReturnTo.mockReturnValue(saved); render(<CallbackPage />)
    await waitFor(() => expect(navigation.router.replace).toHaveBeenCalledWith(expected))
  })
  it("preserves Go-served Observe consent exactly", async () => {
    auth.consumeReturnTo.mockReturnValue("/observe/consent?rid=opaque"); render(<CallbackPage />)
    await waitFor(() => expect(window.location.href).toBe("/observe/consent?rid=opaque"))
  })
  it("rejects a callback missing its code", async () => {
    navigation.search = "state=expected-state"; render(<CallbackPage />)
    expect(await screen.findByRole("alert")).toHaveTextContent(/missing authorization code or state/i)
    expect(auth.exchange).not.toHaveBeenCalled()
    expect(screen.getByRole("link", { name: "Back to sign in" })).toBeVisible()
  })
  it.each([["", "from this tab"], ["clear", "from the server flow cookie"]])("says why an account isn't let in%s, %s", async (storage) => {
    if (storage) sessionStorage.clear()
    auth.exchange.mockRejectedValue(new AccountRefusedError("This account isn't on the list.")); render(<CallbackPage />)
    expect(await screen.findByRole("alert")).toHaveTextContent("This account isn't on the list.")
  })
  it("rejects a state mismatch without exchanging credentials", async () => {
    navigation.search = "code=code&state=wrong"; render(<CallbackPage />)
    expect(await screen.findByRole("alert")).toHaveTextContent(/state mismatch/i)
    expect(auth.exchange).not.toHaveBeenCalled()
  })
  it("recovers PKCE and MCP consent destination from the server flow cookie when sessionStorage is empty", async () => {
    sessionStorage.clear()
    auth.exchange.mockResolvedValue({ returnTo: "/mcp/consent/?rid=recovered", provider: "google" })
    render(<CallbackPage />)
    await waitFor(() => expect(auth.exchange).toHaveBeenCalledWith({ code: "auth-code", redirectUri: "https://console.example/auth/callback", state: "expected-state" }, "oidc"))
    await waitFor(() => expect(window.location.href).toBe("/mcp/consent/?rid=recovered"))
    expect(navigation.router.replace).not.toHaveBeenCalled()
  })
  it("rejects a callback when both browser PKCE session and server flow cookie are absent", async () => {
    sessionStorage.clear()
    auth.exchange.mockRejectedValue(new Error("Token exchange failed. Please sign in again."))
    render(<CallbackPage />)
    expect(await screen.findByRole("alert")).toHaveTextContent(/login session not found/i)
    expect(navigation.router.replace).not.toHaveBeenCalled()
  })
  it("keeps the return destination and provides recovery on exchange failure", async () => {
    auth.exchange.mockRejectedValue(new Error("Token exchange failed. Please sign in again.")); render(<CallbackPage />)
    expect(await screen.findByRole("alert")).toHaveTextContent(/token exchange failed/i)
    expect(auth.consumeReturnTo).not.toHaveBeenCalled()
    expect(navigation.router.replace).not.toHaveBeenCalled()
  })
})

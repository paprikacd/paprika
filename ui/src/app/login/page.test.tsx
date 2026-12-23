import { StrictMode } from "react"
import { fireEvent, render, screen, waitFor } from "@testing-library/react"
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest"
const auth = vi.hoisted(() => ({ user: null as null | { email: string }, isLoading: false, status: "anonymous", error: null as string | null, login: vi.fn(), persistAuth: vi.fn(), retry: vi.fn() }))
const navigation = vi.hoisted(() => ({ router: { replace: vi.fn() } }))
const configuration = vi.hoisted(() => ({ get: vi.fn(), password: vi.fn() }))
vi.mock("next/navigation", () => ({ useRouter: () => navigation.router }))
vi.mock("@/lib/auth-context", async (original) => ({ ...await original<typeof import("@/lib/auth-context")>(), useAuth: () => auth, persistAuth: auth.persistAuth }))
vi.mock("@/lib/browser-session", async (original) => ({ ...await original<typeof import("@/lib/browser-session")>(), getAuthConfiguration: configuration.get, exchangePasswordForSession: configuration.password }))
import { completeSession, resetBrowserSessionForTests } from "@/lib/browser-session"
import LoginPage from "./page"
const originalLocation = window.location
const config = { oidc: { enabled: true, provider: "google", label: "Google" }, basic: { enabled: true }, session: { refreshEnabled: true } }
beforeEach(() => {
  resetBrowserSessionForTests(); localStorage.clear(); sessionStorage.clear(); auth.user = null; auth.isLoading = false; auth.status = "anonymous"; auth.error = null
  auth.persistAuth.mockReset().mockReturnValue(true); auth.login.mockReset().mockResolvedValue(undefined); auth.retry.mockReset().mockResolvedValue(undefined); navigation.router.replace.mockReset(); configuration.get.mockReset().mockResolvedValue(config)
  configuration.password.mockReset().mockResolvedValue(undefined)
  Object.defineProperty(window, "location", { value: { href: "", pathname: "/login/", assign: (path: string) => { window.location.href = path } }, configurable: true, writable: true })
})
afterEach(() => { resetBrowserSessionForTests(); Object.defineProperty(window, "location", { value: originalLocation, configurable: true, writable: true }); vi.unstubAllGlobals(); localStorage.clear(); sessionStorage.clear() })
async function submitLogin() {
  fireEvent.change(await screen.findByLabelText("User name"), { target: { value: "fixture" } })
  fireEvent.change(screen.getByLabelText("Password"), { target: { value: "fixture-password" } })
  fireEvent.click(screen.getByRole("button", { name: "Sign in" }))
}
function remember() {
  const value = `e30.${btoa(JSON.stringify({ sub: "ada", name: "Ada", email: "ada@example.test", exp: Math.floor(Date.now() / 1000) + 3600 }))}.sig`
  completeSession(value, { method: "oidc", provider: "google", sessionRefreshAvailable: true })
}
describe("entry page", () => {
  it("greets a returning visitor by name while restoring their session", () => {
    remember(); auth.status = "loading"; render(<LoginPage />)
    expect(screen.getByRole("heading", { name: "Welcome back, Ada." })).toBeVisible()
    expect(screen.getByRole("status")).toHaveTextContent("Reconnecting as Ada…")
    expect(screen.queryByLabelText("Password")).not.toBeInTheDocument()
  })
  it("shows a first-time visitor the sign-in options while the session probe runs", async () => {
    auth.status = "loading"; render(<LoginPage />)
    expect(screen.getByRole("heading", { name: "Good to meet you." })).toBeVisible()
    expect(await screen.findByRole("button", { name: "Continue with Google" })).toBeVisible()
    expect(screen.queryByText(/Reconnecting/)).not.toBeInTheDocument()
  })
  it("draws the last known sign-in options before the server answers", () => {
    configuration.get.mockReturnValue(new Promise(() => {}))
    localStorage.setItem("paprika_auth_configuration", JSON.stringify(config))
    render(<LoginPage />)
    expect(screen.getByRole("button", { name: "Continue with Google" })).toBeVisible()
  })
  it("says where a connection sign-in returns to", async () => {
    sessionStorage.setItem("paprika_return_to", "/mcp/consent/?rid=fleet")
    render(<LoginPage />)
    expect(screen.getByText("Sign in to finish connecting your agent to Paprika.")).toBeVisible()
  })
  it("adopts a safe return_to query parameter when sessionStorage is empty", async () => {
    Object.defineProperty(window, "location", { value: { href: "", pathname: "/login/", search: "?return_to=%2Fobserve%2Fconsent%3Frid%3Dopaque", assign: (path: string) => { window.location.href = path } }, configurable: true, writable: true })
    render(<LoginPage />)
    expect(screen.getByText("Sign in to finish connecting your agent to Paprika.")).toBeVisible()
    await waitFor(() => expect(sessionStorage.getItem("paprika_return_to")).toBe("/observe/consent?rid=opaque"))
  })
  it("makes Google primary and hides disabled password login", async () => {
    configuration.get.mockResolvedValue({ ...config, basic: { enabled: false } })
    render(<LoginPage />)
    expect(await screen.findByRole("button", { name: "Continue with Google" })).toBeVisible()
    expect(screen.queryByLabelText("Password")).not.toBeInTheDocument()
  })
  it("uses the configured generic OIDC label", async () => {
    configuration.get.mockResolvedValue({ ...config, oidc: { enabled: true, provider: "oidc", label: "Single sign-on" } })
    render(<LoginPage />)
    expect(await screen.findByRole("button", { name: "Continue with Single sign-on" })).toBeVisible()
  })
  it("shows the last used account and forgets only its display hint", async () => {
    remember(); render(<LoginPage />)
    expect(await screen.findByRole("button", { name: "Continue as Ada" })).toBeVisible()
    expect(screen.getByText("ada@example.test")).toBeVisible()
    expect(screen.getByText(/, with Google$/)).toBeVisible()
    fireEvent.click(screen.getByRole("button", { name: "Use another account" }))
    expect(auth.login).toHaveBeenCalledWith({ switchAccount: true, loginHint: undefined })
  })
  it("says when the remembered account last signed in", async () => {
    remember()
    const preference = JSON.parse(localStorage.getItem("paprika_login_preference")!)
    localStorage.setItem("paprika_login_preference", JSON.stringify({ ...preference, lastSignInAt: Date.now() - 3 * 86_400_000 }))
    render(<LoginPage />)
    expect(await screen.findByText("Pick up where you left off, 3 days ago.")).toBeVisible()
  })
  it("removes remembered account details when asked to forget", async () => {
    remember(); render(<LoginPage />)
    await screen.findByRole("button", { name: "Continue as Ada" })
    fireEvent.click(screen.getByRole("button", { name: "Forget this account" }))
    expect(screen.queryByText("ada@example.test")).not.toBeInTheDocument()
    expect(screen.getByRole("button", { name: "Continue with Google" })).toBeVisible()
  })
  it("offers an accessible retry when sign-in initialization fails", async () => {
    auth.login.mockRejectedValue(new Error("Couldn’t start sign-in. Please try again."))
    render(<LoginPage />); fireEvent.click(await screen.findByRole("button", { name: "Continue with Google" }))
    expect(await screen.findByRole("alert")).toHaveTextContent("Couldn’t start sign-in")
    expect(screen.getByRole("heading", { name: "Not quite." })).toBeVisible()
    expect(screen.getByRole("button", { name: "Continue with Google" })).toBeEnabled()
  })
  it.each(["/observe/consent?rid=opaque", "/mcp/consent/?rid=fleet"])("resumes successful basic sign-in at %s", async (destination) => {
    sessionStorage.setItem("paprika_return_to", destination)
    vi.stubGlobal("fetch", vi.fn().mockResolvedValue({ ok: true, json: async () => ({ idToken: "fixture-token" }) }))
    render(<LoginPage />); await submitLogin()
    await waitFor(() => expect(window.location.href).toBe(destination))
    expect(configuration.password).toHaveBeenCalledWith({ username: "fixture", password: "fixture-password" })
    expect(sessionStorage.getItem("paprika_return_to")).toBeNull()
  })
  it("preserves the destination and does not remember failed basic login", async () => {
    sessionStorage.setItem("paprika_return_to", "/observe/consent?rid=opaque")
    vi.stubGlobal("fetch", vi.fn().mockResolvedValue({ ok: false, text: async () => "Invalid credentials" }))
    configuration.password.mockRejectedValue(new Error("Invalid credentials"))
    render(<LoginPage />); await submitLogin()
    expect(await screen.findByRole("alert")).toHaveTextContent("That name and password don’t match.")
    expect(screen.getByRole("button", { name: "Try again" })).toBeEnabled()
    expect(auth.persistAuth).not.toHaveBeenCalled()
    expect(sessionStorage.getItem("paprika_return_to")).toBe("/observe/consent?rid=opaque")
  })
  it("shows what the server said when a password sign-in fails for another reason", async () => {
    configuration.password.mockRejectedValue(new Error("Couldn’t finish switching accounts. Please try again."))
    render(<LoginPage />); await submitLogin()
    expect(await screen.findByRole("alert")).toHaveTextContent("Couldn’t finish switching accounts")
    expect(screen.queryByText(/Check the name and password/)).not.toBeInTheDocument()
  })
  it("consumes an authenticated user's pending destination once in StrictMode", async () => {
    auth.user = { email: "ada@example.test" }; auth.status = "authenticated"
    sessionStorage.setItem("paprika_return_to", "/observe/consent?rid=opaque")
    render(<StrictMode><LoginPage /></StrictMode>)
    await waitFor(() => expect(window.location.href).toBe("/observe/consent?rid=opaque"))
    expect(navigation.router.replace).not.toHaveBeenCalled()
  })
  it("uses client-side replacement to open the dashboard", async () => {
    auth.user = { email: "ada@example.test" }; auth.status = "authenticated"
    render(<LoginPage />)
    await waitFor(() => expect(navigation.router.replace).toHaveBeenCalledWith("/dashboard/"))
  })
  it("keeps the entry page actionable while offline instead of redirecting a cached profile", async () => {
    auth.user = { email: "ada@example.test" }; auth.status = "unavailable"; auth.error = "Connection interrupted"
    render(<LoginPage />)
    expect(screen.getByRole("heading", { name: "The line stops here." })).toBeVisible()
    fireEvent.click(await screen.findByRole("button", { name: "Retry connection" }))
    expect(auth.retry).toHaveBeenCalledOnce()
    expect(navigation.router.replace).not.toHaveBeenCalled()
  })
  it("opens the dashboard directly when the server reports authentication is disabled", async () => {
    configuration.get.mockResolvedValue({ authRequired: false, oidc: { enabled: false, provider: "oidc", label: "Single sign-on" }, basic: { enabled: false }, session: { refreshEnabled: false } })
    render(<LoginPage />)
    await waitFor(() => expect(navigation.router.replace).toHaveBeenCalledWith("/dashboard/"))
    expect(screen.queryByText(/Interactive sign-in is not enabled/i)).not.toBeInTheDocument()
  })
  it("reports interactive sign-in disabled when auth is required but neither OIDC nor basic auth is enabled", async () => {
    configuration.get.mockResolvedValue({ authRequired: true, oidc: { enabled: false, provider: "oidc", label: "Single sign-on" }, basic: { enabled: false }, session: { refreshEnabled: false } })
    render(<LoginPage />)
    expect(await screen.findByText(/Interactive sign-in is not enabled/i)).toBeVisible()
    expect(navigation.router.replace).not.toHaveBeenCalled()
  })
})

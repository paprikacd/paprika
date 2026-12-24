import { fireEvent, render, screen, waitFor, within } from "@testing-library/react"
import userEvent from "@testing-library/user-event"
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest"

const navigation = vi.hoisted(() => ({ search: "" }))

vi.mock("next/navigation", () => ({
  useSearchParams: () => new URLSearchParams(navigation.search),
}))

const authState = vi.hoisted(() => ({
  user: null as null | { email: string; name: string; sub: string },
  idToken: null as string | null,
  status: "authenticated" as "loading" | "authenticated" | "anonymous" | "unavailable",
  login: vi.fn(),
  retry: vi.fn(),
}))

vi.mock("@/lib/auth-context", () => ({
  useAuth: () => authState,
}))

const session = vi.hoisted(() => ({
  redirectToLogin: vi.fn(),
  config: { oidc: { enabled: true, provider: "google", label: "Google" }, basic: { enabled: false }, session: { refreshEnabled: true } },
  preference: null as null | { method: "oidc" | "basic"; user: { sub: string; email: string; name: string } },
}))

// The page renews its session through sessionFetch, which attaches the current
// bearer; here it does only that, so each test controls the wire responses.
vi.mock("@/lib/session-request", () => ({
  sessionFetch: (input: string, init: RequestInit) =>
    fetch(input, { ...init, headers: { ...(init.headers as Record<string, string>), Authorization: `Bearer ${authState.idToken}` } }),
  redirectToLogin: session.redirectToLogin,
}))

vi.mock("@/lib/browser-session", async (original) => ({
  ...await original<typeof import("@/lib/browser-session")>(),
  getAuthConfiguration: async () => session.config,
  readLoginPreference: () => session.preference,
}))

import ConsentPage from "../page"

const REDIRECT_URI = "https://claude.ai/callback"
const RID = "test-rid"

// Fix round 2, Finding 1: the page no longer reads client_id/redirect_uri/
// etc from the URL — it only reads `rid`, then fetches the actual request
// from GET /mcp/authorize/pending. This is the body that endpoint returns
// for a valid rid (see pendingAuthzResponse in internal/api/mcp/oauth.go).
const DEFAULT_PENDING = {
  client_id: "claude-desktop",
  redirect_uri: REDIRECT_URI,
  code_challenge: "abc123",
  code_challenge_method: "S256",
  state: "xyz123",
}

function stubLocation() {
  const location = { href: "", host: "paprika.benebsworth.com" }
  Object.defineProperty(window, "location", {
    value: location,
    writable: true,
    configurable: true,
  })
  return location
}

function deferred<T>() {
  let resolve!: (value: T) => void
  const promise = new Promise<T>((r) => {
    resolve = r
  })
  return { promise, resolve }
}

/**
 * Installs a fetch mock that branches on URL: GET /mcp/authorize/pending
 * (the rid lookup) resolves immediately from `pendingBody`/`pendingOk`;
 * POST /mcp/authorize/consent is handled by `consent`, defaulting to a
 * successful approval response.
 */
function installFetch({
  pendingOk = true,
  pendingStatus,
  pendingBody = DEFAULT_PENDING,
  consent,
}: {
  pendingOk?: boolean
  pendingStatus?: number
  pendingBody?: unknown
  consent?: () => { ok: boolean; status?: number; json: () => Promise<unknown> }
} = {}) {
  const fetchMock = vi.fn((url: string) => {
    if (/^\/(mcp|observe)\/authorize\/pending/.test(url)) {
      const status = pendingStatus ?? (pendingOk ? 200 : 400)
      return Promise.resolve({ ok: pendingStatus ? pendingStatus >= 200 && pendingStatus < 300 : pendingOk, status, json: async () => pendingBody })
    }
    if (/^\/(mcp|observe)\/authorize\/consent$/.test(url)) {
      return Promise.resolve(
        consent
          ? consent()
          : { ok: true, status: 200, json: async () => ({ redirectTo: "https://server.example/done" }) }
      )
    }
    throw new Error(`unexpected fetch to ${url}`)
  })
  vi.stubGlobal("fetch", fetchMock)
  return fetchMock
}

/** The POST /mcp/authorize/consent call, once the mock has recorded it. */
function consentCall(fetchMock: ReturnType<typeof vi.fn>) {
  const call = fetchMock.mock.calls.find(([url]) => url.endsWith("/authorize/consent"))
  if (!call) throw new Error("consent endpoint was never called")
  return call
}

/** The choice between looking and changing, when there is one. */
const change = () => screen.getByRole("button", { name: "Look and change" })
const noChoice = () => expect(screen.queryByRole("button", { name: "Look and change" })).not.toBeInTheDocument()

beforeEach(() => {
  navigation.search = `rid=${RID}`
  authState.user = { email: "ben@shorted.com.au", name: "Ben", sub: "ben" }
  authState.idToken = "console-token"
  authState.status = "authenticated"
  authState.login.mockReset().mockResolvedValue(undefined)
  authState.retry.mockReset().mockResolvedValue(undefined)
  session.redirectToLogin.mockReset()
  session.config = { oidc: { enabled: true, provider: "google", label: "Google" }, basic: { enabled: false }, session: { refreshEnabled: true } }
  session.preference = null
})

afterEach(() => {
  vi.unstubAllGlobals()
  vi.restoreAllMocks()
})

describe("MCP consent page", () => {
  it("shows the name a client gives itself as its own claim, beside its client ID", async () => {
    installFetch({ pendingBody: { ...DEFAULT_PENDING, client_name: "Claude Code" } })
    stubLocation()
    render(<ConsentPage />)

    expect(await screen.findByText(/^It calls itself Claude Code/)).toBeInTheDocument()
    expect(screen.getByText("claude-desktop")).toBeInTheDocument()
    expect(screen.getByText(/choose their own names, and Paprika does not check them/)).toBeInTheDocument()
  })

  it("shows markup in a client's name or ID as plain text", async () => {
    navigation.search = `surface=observe&rid=${RID}`
    installFetch({ pendingBody: { ...DEFAULT_PENDING, client_id: "<script>untrusted-client</script>", client_name: "<b>untrusted name</b>", scope: "paprika:observe", scopes_supported: ["paprika:observe"] } })
    stubLocation()
    render(<ConsentPage />)

    expect(await screen.findByText("<script>untrusted-client</script>")).toBeInTheDocument()
    expect(screen.getByText(/^It calls itself <b>untrusted name<\/b>/)).toBeInTheDocument()
  })

  it("says nothing about a name when the client gave none", async () => {
    installFetch({ pendingBody: DEFAULT_PENDING })
    stubLocation()
    render(<ConsentPage />)

    await screen.findByRole("heading", { name: "Your fleet" })
    expect(screen.getByText(/^It gives no name for itself/)).toBeInTheDocument()
  })

  it("shows where a yes goes, and calls a loopback address this computer", async () => {
    installFetch({ pendingBody: { ...DEFAULT_PENDING, client_name: "Claude Code", redirect_uri: "http://127.0.0.1:53682/callback" } })
    render(<ConsentPage />)

    expect(await screen.findByRole("heading", { name: "Let Claude Code in?" })).toBeInTheDocument()
    expect(screen.getByText("this computer")).toBeInTheDocument()
    expect(screen.getByText("http://127.0.0.1:53682/callback")).toBeInTheDocument()
    expect(screen.queryByText(/Only go on if you started this yourself/)).not.toBeInTheDocument()
  })

  it.each([REDIRECT_URI, "https://localhost.example.com/callback"])("warns about an agent that goes back to %s, and puts Don’t allow first", async (redirect_uri) => {
    installFetch({ pendingBody: { ...DEFAULT_PENDING, client_name: "Claude Code", redirect_uri } })
    render(<ConsentPage />)

    expect(await screen.findByRole("heading", { name: "Do you know this one?" })).toBeInTheDocument()
    expect(screen.getByText(/Only go on if you started this yourself/)).toBeInTheDocument()
    expect(screen.getByText(new URL(redirect_uri).host)).toBeInTheDocument()
    expect(screen.getByText(redirect_uri)).toBeInTheDocument()
    const answers = screen.getAllByRole("button", { name: /^(don’t allow|let it look)$/i })
    expect(answers.map((button) => button.textContent)).toEqual(["Don’t allow", "Let it look"])
  })

  it("defaults to read-only: write is unticked and approving sends only paprika:read", async () => {
    const fetchMock = installFetch({
      pendingBody: { ...DEFAULT_PENDING, scope: "paprika:read paprika:write" },
    })
    stubLocation()

    render(<ConsentPage />)

    await screen.findByRole("heading", { name: "Your fleet" })
    expect(screen.getByRole("button", { name: "Look" })).toHaveAttribute("aria-pressed", "true")
    expect(change()).toHaveAttribute("aria-pressed", "false")
    expect(screen.getByText(/It can change nothing/)).toBeInTheDocument()

    await userEvent.click(screen.getByRole("button", { name: /^let it look/i }))

    await waitFor(() => consentCall(fetchMock))
    const [, init] = consentCall(fetchMock)
    const body = JSON.parse(init.body as string)
    expect(body.scopes).toEqual(["paprika:read"])
    expect(init.headers.Authorization).toBe("Bearer console-token")
  })

  // Defect 1: real clients have been observed sending no `scope` param at
  // all on the authorize URL. Before the fix, requestedScopes came back `[]`
  // in that case, `writeRequested` was `false`, and the write control never
  // rendered — making all 11 write tools permanently unreachable through
  // this flow. Absent a request there is no ceiling, so the full supported
  // set (write included, off by default) must be offered.
  it("no scope requested: write control IS offered, unticked; approving without ticking sends only paprika:read", async () => {
    const fetchMock = installFetch({
      pendingBody: { ...DEFAULT_PENDING, scope: undefined },
    })
    stubLocation()

    render(<ConsentPage />)

    await screen.findByRole("heading", { name: "Your fleet" })
    expect(change()).toHaveAttribute("aria-pressed", "false")

    await userEvent.click(screen.getByRole("button", { name: /^let it look/i }))

    await waitFor(() => consentCall(fetchMock))
    const body = JSON.parse(consentCall(fetchMock)[1].body as string)
    expect(body.scopes).toEqual(["paprika:read"])
  })

  it("no scope requested, write ticked: submits both scopes", async () => {
    const fetchMock = installFetch({
      pendingBody: { ...DEFAULT_PENDING, scope: undefined },
    })
    stubLocation()

    render(<ConsentPage />)

    await screen.findByRole("heading", { name: "Your fleet" })
    await userEvent.click(change())
    expect(change()).toHaveAttribute("aria-pressed", "true")

    await userEvent.click(screen.getByRole("button", { name: "Let it look and change" }))

    await waitFor(() => consentCall(fetchMock))
    const body = JSON.parse(consentCall(fetchMock)[1].body as string)
    expect(body.scopes).toEqual(["paprika:read", "paprika:write"])
  })

  it("scope=paprika:read only: the requested scope is a ceiling, so write is NOT offered and only read is submitted", async () => {
    const fetchMock = installFetch({
      pendingBody: { ...DEFAULT_PENDING, scope: "paprika:read" },
    })
    stubLocation()

    render(<ConsentPage />)

    await screen.findByRole("heading", { name: "Your fleet" })
    noChoice()

    await userEvent.click(screen.getByRole("button", { name: /^let it look/i }))

    await waitFor(() => consentCall(fetchMock))
    const body = JSON.parse(consentCall(fetchMock)[1].body as string)
    expect(body.scopes).toEqual(["paprika:read"])
  })

  it("scope=paprika:read paprika:write: write is offered, unticked by default", async () => {
    installFetch({
      pendingBody: { ...DEFAULT_PENDING, scope: "paprika:read paprika:write" },
    })
    stubLocation()

    render(<ConsentPage />)

    await screen.findByRole("heading", { name: "Your fleet" })
    expect(change()).toHaveAttribute("aria-pressed", "false")
  })

  it("ticking write includes it in the request and shows a warning; unticking removes both", async () => {
    const fetchMock = installFetch({
      pendingBody: { ...DEFAULT_PENDING, scope: "paprika:write" },
    })
    stubLocation()

    render(<ConsentPage />)

    await screen.findByRole("heading", { name: "Your fleet" })
    expect(change()).toHaveAttribute("aria-pressed", "false")
    expect(screen.queryByText(/approve or reject.*deployment gates/i)).not.toBeInTheDocument()

    await userEvent.click(change())
    expect(screen.getByText(/approve or reject.*deployment gates/i)).toBeInTheDocument()

    await userEvent.click(screen.getByRole("button", { name: "Look" }))
    expect(change()).toHaveAttribute("aria-pressed", "false")
    expect(screen.queryByText(/approve or reject.*deployment gates/i)).not.toBeInTheDocument()

    await userEvent.click(change())
    await userEvent.click(screen.getByRole("button", { name: /^let it look/i }))
    await waitFor(() => consentCall(fetchMock))
    const bodyWithWrite = JSON.parse(consentCall(fetchMock)[1].body as string)
    expect(bodyWithWrite.scopes).toEqual(["paprika:read", "paprika:write"])
  })

  it("goes straight back to the exact validated callback, without exposing or storing it", async () => {
    const callback = "http://127.0.0.1:60077/callback/opaque?code=private-code&state=private-state"
    const fetchMock = installFetch({
      pendingBody: { ...DEFAULT_PENDING, client_name: "Claude Code" },
      consent: () => ({ ok: true, json: async () => ({ redirectTo: callback }) }),
    })
    const location = stubLocation()
    const store = vi.spyOn(Storage.prototype, "setItem")

    render(<ConsentPage />)
    await userEvent.click(await screen.findByRole("button", { name: /^let it look/i }))

    expect(await screen.findByRole("heading", { name: "You let it in." })).toBeInTheDocument()
    expect(location.href).toBe(callback)
    expect(screen.getByText("Taking you back to Claude Code.")).toBeInTheDocument()
    expect(document.body.innerHTML).not.toContain("private-code")
    expect(document.body.innerHTML).not.toContain("private-state")
    expect(store).not.toHaveBeenCalled()
    const [, init] = consentCall(fetchMock)
    expect(init.cache).toBe("no-store")
    expect(init.referrerPolicy).toBe("no-referrer")

    // A browser that stayed can still be sent on.
    location.href = ""
    await userEvent.click(screen.getByRole("button", { name: "Go back to Claude Code" }))
    expect(location.href).toBe(callback)
    expect(fetchMock).toHaveBeenCalledTimes(2)
  })

  it("asks for Observe on Observe’s own endpoints, and starts with looking whatever was asked for", async () => {
    navigation.search = `surface=observe&rid=${RID}`
    const both = "paprika:observe paprika:insights:write"
    const fetchMock = installFetch({ pendingBody: { ...DEFAULT_PENDING, scope: both, scopes_supported: both.split(" ") } })
    stubLocation()
    render(<ConsentPage />)

    expect(await screen.findByRole("heading", { name: "Your signals" })).toBeInTheDocument()
    expect(change()).toHaveAttribute("aria-pressed", "false")
    await userEvent.click(change())
    expect(screen.getByText(/make and change dashboards/)).toBeInTheDocument()
    await userEvent.click(screen.getByRole("button", { name: "Let it look and change" }))

    await waitFor(() => consentCall(fetchMock))
    expect(fetchMock.mock.calls.map(([url]) => url)).toEqual([`/observe/authorize/pending?rid=${RID}`, "/observe/authorize/consent"])
    expect(JSON.parse(consentCall(fetchMock)[1].body as string).scopes).toEqual(both.split(" "))
  })

  describe("where one address covers the fleet and signals", () => {
    const every = ["paprika:read", "paprika:write", "paprika:observe", "paprika:insights:write"]
    const area = (name: string) => within(screen.getByRole("region", { name }))
    const pick = (name: string, level: string) => userEvent.click(area(name).getByRole("button", { name: level }))

    it("asks about each, both start on looking, and sends just what was chosen", async () => {
      const fetchMock = installFetch({ pendingBody: { ...DEFAULT_PENDING, scope: every.join(" "), scopes_supported: every } })
      stubLocation()
      render(<ConsentPage />)
      await screen.findByRole("region", { name: "Your fleet" })
      for (const name of ["Your fleet", "Your signals"]) {
        expect(area(name).getByRole("button", { name: "Look" })).toHaveAttribute("aria-pressed", "true")
      }

      await pick("Your fleet", "Nothing")
      expect(screen.getByRole("button", { name: "Let it look" })).toBeEnabled()
      await pick("Your signals", "Nothing")
      expect(screen.getByRole("button", { name: "Let it look" })).toBeDisabled()
      await pick("Your signals", "Look and change")
      await userEvent.click(screen.getByRole("button", { name: "Let it look and change" }))
      await waitFor(() => consentCall(fetchMock))
      expect(consentCall(fetchMock)[0]).toBe("/mcp/authorize/consent")
      expect(JSON.parse(consentCall(fetchMock)[1].body as string).scopes).toEqual(["paprika:observe", "paprika:insights:write"])
    })

    it.each<[string, string, string, string]>([
      ["the fleet alone", "paprika:read paprika:write", "Your fleet", "Your signals"],
      ["signals alone", "paprika:observe", "Your signals", "Your fleet"],
    ])("offers an agent that asked for %s nothing more", async (_, scope, shown, hidden) => {
      installFetch({ pendingBody: { ...DEFAULT_PENDING, scope, scopes_supported: every } })
      render(<ConsentPage />)
      await screen.findByRole("region", { name: shown })
      expect(screen.queryByRole("region", { name: hidden })).toBeNull()
      expect(screen.queryByRole("button", { name: "Nothing" })).toBeNull()
    })
  })

  it("keeps an Observe agent that asked for nothing in particular read-only", async () => {
    navigation.search = `surface=observe&rid=${RID}`
    installFetch({ pendingBody: { ...DEFAULT_PENDING, scopes_supported: ["paprika:observe", "paprika:insights:write"] } })
    render(<ConsentPage />)
    await screen.findByRole("heading", { name: "Your signals" })
    noChoice()
  })

  it("does not offer what the server can’t grant", async () => {
    navigation.search = `surface=observe&rid=${RID}`
    installFetch({ pendingBody: { ...DEFAULT_PENDING, scope: "paprika:observe paprika:insights:write", scopes_supported: ["paprika:observe"] } })
    render(<ConsentPage />)
    await screen.findByRole("heading", { name: "Your signals" })
    noChoice()
  })

  it.each(["__proto__", "constructor", "//evil.example", ""])("reads the surface %j as the fleet", async (surface) => {
    navigation.search = new URLSearchParams({ surface, rid: RID }).toString()
    const fetchMock = installFetch()
    render(<ConsentPage />)
    await screen.findByRole("heading", { name: "Your fleet" })
    expect(fetchMock.mock.calls[0][0]).toBe(`/mcp/authorize/pending?rid=${RID}`)
  })

  it("does not show approved access when the handoff response is incomplete", async () => {
    const location = stubLocation()
    installFetch({
      consent: () => ({ ok: true, json: async () => ({ redirectTo: { url: REDIRECT_URI } }) }),
    })
    render(<ConsentPage />)
    await userEvent.click(await screen.findByRole("button", { name: /^let it look/i }))
    expect(await screen.findByText(/server did not return a redirect target/i)).toBeInTheDocument()
    expect(screen.queryByText("Access approved")).not.toBeInTheDocument()
    expect(location.href).toBe("")
  })

  // Fix round 1, Finding 1(a): Deny is now a POST to the server, exactly
  // like Allow, and the page navigates only to the redirectTo the server
  // returns — it must never build that URL itself from the raw
  // redirect_uri, which is what let a crafted javascript:-scheme
  // redirect_uri execute script on this origin before this fix.
  it("deny posts decision=deny to the server and navigates only to its server-validated redirectTo", async () => {
    const location = stubLocation()
    const fetchMock = installFetch({
      consent: () => ({
        ok: true,
        json: async () => ({
          redirectTo: `${REDIRECT_URI}?error=access_denied&state=xyz123`,
        }),
      }),
    })

    render(<ConsentPage />)

    await userEvent.click(await screen.findByRole("button", { name: /don’t allow/i }))

    await waitFor(() => consentCall(fetchMock))
    const [url, init] = consentCall(fetchMock)
    expect(url).toBe("/mcp/authorize/consent")
    const body = JSON.parse(init.body as string)
    expect(body.decision).toBe("deny")
    expect(body.client_id).toBe("claude-desktop")
    expect(body.redirect_uri).toBe(REDIRECT_URI)
    expect(body.state).toBe("xyz123")

    await waitFor(() => expect(location.href).not.toBe(""))
    const parsed = new URL(location.href)
    expect(parsed.origin + parsed.pathname).toBe(REDIRECT_URI)
    expect(parsed.searchParams.get("error")).toBe("access_denied")
    expect(parsed.searchParams.get("state")).toBe("xyz123")
  })

  it("shows an error and never navigates when the server rejects a deny", async () => {
    const location = stubLocation()
    const fetchMock = installFetch({
      consent: () => ({ ok: false, json: async () => ({ error: "invalid_request" }) }),
    })

    render(<ConsentPage />)

    await userEvent.click(await screen.findByRole("button", { name: /don’t allow/i }))

    await waitFor(() => consentCall(fetchMock))
    expect(await screen.findByText(/invalid_request/i)).toBeInTheDocument()
    // Fix round 2, Fold-in 2: a rejected decision must never navigate
    // anywhere — the previous test only checked that a *rejected deny*
    // showed an error, not that location.href was left untouched.
    expect(location.href).toBe("")
  })

  it("shows a clear error and never calls fetch when rid is missing", async () => {
    navigation.search = ""
    authState.user = null
    authState.status = "anonymous"
    const fetchMock = vi.fn()
    vi.stubGlobal("fetch", fetchMock)

    render(<ConsentPage />)

    expect(
      await screen.findByText(/this link does not work/i)
    ).toBeInTheDocument()
    expect(screen.getByText(/part of it is missing/i)).toBeInTheDocument()
    expect(screen.queryByRole("button", { name: /^let it look/i })).not.toBeInTheDocument()
    expect(screen.queryByRole("button", { name: /don’t allow/i })).not.toBeInTheDocument()
    expect(fetchMock).not.toHaveBeenCalled()
    // An unauthenticated visitor with no rid at all should not be bounced
    // through login for a request that can never succeed.
    expect(authState.login).not.toHaveBeenCalled()
  })

  it("shows a clear error and stops when the pending request can't be resolved", async () => {
    installFetch({ pendingOk: false })

    render(<ConsentPage />)

    expect(
      await screen.findByText(/this link does not work/i)
    ).toBeInTheDocument()
    expect(screen.queryByRole("button", { name: /^let it look/i })).not.toBeInTheDocument()
  })

  it("redirects to the existing login flow when not signed in, and returns nothing to approve until then", async () => {
    authState.user = null
    authState.status = "anonymous"

    render(<ConsentPage />)

    await waitFor(() => expect(authState.login).toHaveBeenCalledTimes(1))
    expect(session.redirectToLogin).not.toHaveBeenCalled()
    expect(screen.getByRole("status")).toHaveTextContent("Taking you to sign in.")
    expect(screen.queryByRole("button", { name: /^let it look/i })).not.toBeInTheDocument()
  })

  it("names the remembered account while it signs in", async () => {
    authState.user = null
    authState.status = "anonymous"
    session.preference = { method: "oidc", user: { sub: "ben", email: "ben@shorted.com.au", name: "Ben" } }

    render(<ConsentPage />)

    await waitFor(() => expect(authState.login).toHaveBeenCalledTimes(1))
    expect(screen.getByRole("status")).toHaveTextContent("Signing in as Ben.")
  })

  it.each([
    ["password-only consoles", () => { session.config = { ...session.config, oidc: { ...session.config.oidc, enabled: false }, basic: { enabled: true } } }],
    ["a remembered password account when password sign-in is enabled", () => { session.config = { ...session.config, basic: { enabled: true } }; session.preference = { method: "basic", user: { sub: "admin", email: "", name: "" } } }],
    ["a sign-in that fails to start", () => { authState.login.mockRejectedValue(new Error("network")) }],
  ])("hands %s to the login page instead of stalling", async (_name, arrange) => {
    authState.user = null
    authState.status = "anonymous"
    arrange()

    render(<ConsentPage />)

    await waitFor(() => expect(session.redirectToLogin).toHaveBeenCalledTimes(1))
  })

  it("goes straight to OIDC even with a stale basic preference when password login is disabled", async () => {
    authState.user = null
    authState.status = "anonymous"
    session.config = { ...session.config, oidc: { ...session.config.oidc, enabled: true }, basic: { enabled: false } }
    session.preference = { method: "basic", user: { sub: "admin", email: "", name: "" } }

    render(<ConsentPage />)

    await waitFor(() => expect(authState.login).toHaveBeenCalledTimes(1))
    expect(session.redirectToLogin).not.toHaveBeenCalled()
  })

  it("triggers direct OIDC sign-in without redirecting to /login/ when pending fetch returns 401", async () => {
    installFetch({ pendingStatus: 401 })

    render(<ConsentPage />)

    await waitFor(() => expect(authState.login).toHaveBeenCalledTimes(1))
    expect(session.redirectToLogin).not.toHaveBeenCalled()
  })

  it("triggers direct OIDC sign-in without redirecting to /login/ when consent submit returns 401", async () => {
    installFetch({
      consent: () => ({ ok: false, status: 401, json: async () => ({ error: "unauthenticated" }) }),
    })

    render(<ConsentPage />)

    await userEvent.click(await screen.findByRole("button", { name: /^let it look/i }))

    await waitFor(() => expect(authState.login).toHaveBeenCalledTimes(1))
    expect(session.redirectToLogin).not.toHaveBeenCalled()
  })

  it("waits for the session to be confirmed before resolving the request", async () => {
    authState.status = "loading"
    const fetchMock = installFetch()

    const { rerender } = render(<ConsentPage />)

    expect(screen.getByRole("status")).toHaveTextContent("Check it is you(in progress)")
    expect(fetchMock).not.toHaveBeenCalled()
    expect(authState.login).not.toHaveBeenCalled()

    authState.status = "authenticated"
    rerender(<ConsentPage />)
    expect(await screen.findByRole("button", { name: /^let it look/i })).toBeVisible()
    expect(fetchMock).toHaveBeenCalledTimes(1)
  })

  it("offers a retry when the request can't be reached, then shows it", async () => {
    let attempts = 0
    const fetchMock = vi.fn((url: string) => {
      attempts += 1
      if (attempts === 1) return Promise.reject(new TypeError("Failed to fetch"))
      if (url.startsWith("/mcp/authorize/pending")) return Promise.resolve({ ok: true, status: 200, json: async () => DEFAULT_PENDING })
      throw new Error(`unexpected fetch to ${url}`)
    })
    vi.stubGlobal("fetch", fetchMock)

    render(<ConsentPage />)

    expect(await screen.findByRole("alert")).toHaveTextContent("still waiting, so nothing is lost")
    expect(screen.getByText(/Paprika can’t be reached/)).toBeInTheDocument()
    await userEvent.click(screen.getByRole("button", { name: "Try again" }))
    expect(await screen.findByRole("button", { name: /^let it look/i })).toBeVisible()
  })

  it("explains an expired request instead of offering approval", async () => {
    vi.stubGlobal("fetch", vi.fn(() => Promise.resolve({ ok: false, status: 400, json: async () => ({}) })))

    render(<ConsentPage />)

    expect(await screen.findByText("It was already used")).toBeVisible()
    expect(screen.getByText("It is more than 10 minutes old")).toBeVisible()
    expect(screen.getByText(/start again from your agent/i)).toBeVisible()
  })

  it("guards against double submission: clicking Allow access twice only posts once", async () => {
    const pending = deferred<{ ok: boolean; json: () => Promise<unknown> }>()
    const fetchMock = vi.fn((url: string) => {
      if (url.startsWith("/mcp/authorize/pending")) {
        return Promise.resolve({ ok: true, json: async () => DEFAULT_PENDING })
      }
      return pending.promise
    })
    vi.stubGlobal("fetch", fetchMock)
    stubLocation()

    render(<ConsentPage />)

    const approveButton = await screen.findByRole("button", {
      name: /^let it look/i,
    })
    fireEvent.click(approveButton)
    fireEvent.click(approveButton)

    // One GET for the pending lookup plus exactly one POST for the (still
    // in-flight) consent decision, even though Allow was clicked twice.
    await waitFor(() => expect(fetchMock).toHaveBeenCalledTimes(2))

    pending.resolve({
      ok: true,
      json: async () => ({ redirectTo: "https://server.example/done" }),
    })

    await waitFor(() => expect(fetchMock).toHaveBeenCalledTimes(2))
  })
})

/**
 * Parsing and redirect helpers for the MCP consent page.
 *
 * Kept free of React so the query-string contract — what the server sends,
 * what we send back — can be unit tested without rendering anything.
 */

import { isLoopback } from "@/lib/return-address"

export interface ConsentRequest {
  clientId: string
  /** What the client calls itself. Nothing verifies it. */
  clientName?: string
  redirectUri: string
  codeChallenge: string
  codeChallengeMethod: string
  state: string
  /**
   * The scope *ceiling* the client asked for, from the `scope` param — never
   * a floor, and never used to pre-select anything write-capable.
   *
   * `null` means the client sent no `scope` param at all. Per RFC 6749 §3.3,
   * an absent `scope` means the server may apply its own default rather than
   * treating the request as read-only — Paprika's default is to offer the
   * human its full supported set (read granted, write an explicit opt-in),
   * since there is no ceiling to respect. This is deliberately distinct from
   * an explicit `["paprika:read"]`, which IS a ceiling and must suppress the
   * write control entirely — real clients have been observed sending both
   * shapes, so the two must not collapse into one behaviour.
   */
  requestedScopes: string[] | null
  /** What the surface can grant. Absent from servers older than this page. */
  supportedScopes?: string[]
}

/**
 * Why a request could not be shown. `invalid` covers an unknown, expired or
 * already-used rid (the human must restart from their app); `signin` means the
 * console session could not be renewed and sign-in has taken over;
 * `unavailable` is a network or service failure worth retrying in place.
 */
export type ConsentFailure = "invalid" | "signin" | "unavailable"

export type ConsentRequestResult =
  | { ok: true; value: ConsentRequest }
  | { ok: false; reason: ConsentFailure; missing: string[] }

/**
 * Parses the `scope` param into a ceiling. Returns `null` — no ceiling —
 * when the param is absent or blank, rather than defaulting to
 * `["paprika:read"]`: an omitted `scope` is not the same request as an explicit
 * `scope=paprika:read`, and the two must be distinguishable so the UI can
 * still offer write as an opt-in when nothing was requested.
 */
function scopesFromParam(scopeParam: string): string[] | null {
  const requested = scopeParam
    .split(/\s+/)
    .map((s) => s.trim())
    .filter(Boolean)
  return requested.length > 0 ? requested : null
}

/**
 * Shape of a successful GET /mcp/authorize/pending?rid=... response — see
 * pendingAuthzResponse in internal/api/mcp/oauth.go, which this must match
 * field for field.
 *
 * Fix round 2, Finding 1: /mcp/authorize's redirect to the consent page now
 * only ever carries an opaque `rid`, identical in shape whether the
 * original request was valid, had an unregistered client_id, or an
 * unregistered redirect_uri — collapsing what used to be a distinguishable
 * 302 shape (an enumeration oracle any unauthenticated caller could probe
 * directly with curl) into one. This endpoint — gated by the same
 * authenticator as the rest of the authenticated MCP surface, checked
 * before the rid is ever looked up — is now the only way to learn what a
 * given rid actually refers to.
 */
export interface PendingAuthzResponse {
  client_id: string
  client_name?: string
  redirect_uri: string
  code_challenge: string
  code_challenge_method: string
  state: string
  scope?: string
  scopes_supported?: string[]
}

function toConsentRequest(body: PendingAuthzResponse): ConsentRequest {
  return {
    clientId: body.client_id,
    clientName: body.client_name || undefined,
    redirectUri: body.redirect_uri,
    codeChallenge: body.code_challenge,
    codeChallengeMethod: body.code_challenge_method,
    state: body.state,
    requestedScopes: scopesFromParam(body.scope ?? ""),
    supportedScopes: body.scopes_supported,
  }
}

/**
 * Resolves `rid` (the only thing the consent page's URL carries now) to the
 * actual authorization request via the authenticated GET
 * <prefix>/authorize/pending endpoint of the surface it belongs to.
 *
 * The lookup goes through the console's session fetch, so a cached ID token
 * that expired since the console was last open is renewed from the browser
 * session first (and a 401 is retried once after renewal) instead of
 * failing the connection. The security property lives entirely server-side
 * (see oauth.go's redirectToConsent / handleAuthorizePending); this only
 * classifies the outcome so the page can say what the human can do next.
 */
export async function fetchPendingAuthz(
  prefix: string,
  rid: string,
  request: (input: string, init: RequestInit, replaySafe: boolean) => Promise<Response>
): Promise<ConsentRequestResult> {
  const fail = (reason: ConsentFailure): ConsentRequestResult => ({ ok: false, reason, missing: ["rid"] })
  if (!rid) return fail("invalid")

  let res: Response
  try {
    res = await request(`${prefix}/authorize/pending?rid=${encodeURIComponent(rid)}`, {
      cache: "no-store",
      referrerPolicy: "no-referrer",
    }, true)
  } catch {
    return fail("unavailable")
  }
  if (res.status === 401) return fail("signin")
  if (res.status >= 500) return fail("unavailable")
  if (!res.ok) return fail("invalid")

  let body: PendingAuthzResponse
  try {
    body = (await res.json()) as PendingAuthzResponse
  } catch {
    return fail("invalid")
  }
  if (
    !body ||
    !body.client_id ||
    !body.redirect_uri ||
    !body.code_challenge ||
    !body.code_challenge_method
  ) {
    return fail("invalid")
  }

  return { ok: true, value: toConsentRequest(body) }
}

/**
 * Schemes buildDenyRedirect will ever navigate to. `https:` always; `http:`
 * only for loopback, matching how a local dev OAuth client is registered.
 * Deliberately excludes `javascript:`, `data:`, and everything else a
 * malicious `redirect_uri` could carry.
 */
const ALLOWED_DENY_SCHEMES = new Set(["https:"])

function isAllowedDenyTarget(url: URL): boolean {
  if (ALLOWED_DENY_SCHEMES.has(url.protocol)) return true
  return url.protocol === "http:" && isLoopback(url)
}

/**
 * Builds the deny redirect: the original `redirect_uri`, used verbatim (past
 * an allowlist check), with `error=access_denied` and the original `state`
 * appended.
 *
 * DEFENCE IN DEPTH ONLY — as of Fix round 1, Finding 1a, the consent page
 * no longer calls this to build a navigation target itself; Deny is routed
 * through POST /mcp/authorize/consent with decision="deny", and the browser
 * navigates only to the server-validated `redirectTo` that endpoint
 * returns. This function is kept (and tested) purely as a second layer: it
 * must never be able to produce a `javascript:`, `data:`, or other
 * non-allowlisted navigable string, even if some future caller passes it
 * unvalidated input directly.
 *
 * Unlike the pre-fix version, there is NO fallback branch that raw-
 * concatenates onto a string that failed to parse as a URL — that branch
 * was the sink a crafted `redirect_uri` (e.g. a `javascript:` URI, whose
 * trailing `//` comments out the appended query) exploited to execute
 * script on this origin when assigned to `location.href`. A `redirect_uri`
 * that fails to parse, or whose scheme is not allowlisted, is rejected
 * outright: null is returned instead of any string derived from it.
 */
export function buildDenyRedirect(
  redirectUri: string,
  state: string
): string | null {
  let url: URL
  try {
    url = new URL(redirectUri)
  } catch {
    return null
  }
  if (!isAllowedDenyTarget(url)) return null
  url.searchParams.set("error", "access_denied")
  if (state) url.searchParams.set("state", state)
  return url.toString()
}

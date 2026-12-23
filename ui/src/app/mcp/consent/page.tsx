"use client"

import Link from "next/link"
import { useSearchParams } from "next/navigation"
import { Suspense, useEffect, useRef, useState } from "react"

import { entryButtonClass, EntryFrame, EntryProgress } from "@/components/auth/entry-frame"
import { consoleButtonClass, ConsoleButton } from "@/components/ui/console-button"
import { safeAuthReturnTo, writeAuthReturnTo } from "@/lib/auth-return-to"
import { useAuth } from "@/lib/auth-context"
import { getAuthConfiguration, readLoginPreference } from "@/lib/browser-session"
import { redirectToLogin, sessionFetch } from "@/lib/session-request"
import { useHydrated } from "@/lib/use-hydrated"
import { cn } from "@/lib/utils"

import { AuthorizationApproved } from "./authorization-approved"
import {
  fetchPendingAuthz,
  SCOPE_WRITE,
  type ConsentRequestResult,
} from "./consent-request"
import { ConsentReview } from "./consent-review"

/**
 * The server gives one answer for every request it cannot show, so that it
 * tells nobody which part was wrong. The reasons are therefore a list.
 */
const WHY_GONE = [
  "It is more than 10 minutes old",
  "It was already used",
  "It comes from an agent Paprika has no record of",
]

function CantShowRequest({ incomplete = false }: { incomplete?: boolean }) {
  return (
    <EntryFrame
      station="fail"
      title="This link does not work."
      description={incomplete ? "Part of it is missing, so nothing was let in." : "Nothing was let in. One of these is why:"}
      phase="invalid"
    >
      {incomplete ? null : (
        <ul className="border-t border-rule">
          {WHY_GONE.map((why) => <li key={why} className="border-b border-rule py-[9px] text-[15px] leading-[21px]">{why}</li>)}
        </ul>
      )}
      <p className="text-name leading-[23px] text-(--text-secondary)">
        Start again from your agent. It opens a new request here.
      </p>
      <Link href="/dashboard/agents/connect/" className={cn(consoleButtonClass(), entryButtonClass)}>How to connect it</Link>
    </EntryFrame>
  )
}

/**
 * Sign-in for a connection goes straight to the identity provider when that
 * is how this browser last signed in, so approving a client costs one trip.
 * Anything else (password accounts, a console without single sign-on, or a
 * failure to start) hands over to the login page, which explains and retries
 * and then returns here through the same return-to mechanism.
 */
async function startSignIn(login: (options?: { returnTo?: string }) => Promise<void>) {
  const returnTo = typeof window !== "undefined"
    ? safeAuthReturnTo(window.location.pathname + window.location.search + (window.location.hash ?? ""))
    : null
  if (returnTo) writeAuthReturnTo(returnTo)
  try {
    const preference = readLoginPreference()
    const config = await getAuthConfiguration()
    if (config.oidc.enabled && (!config.basic.enabled || !preference || preference.method === "oidc")) {
      await login(returnTo ? { returnTo } : undefined)
      return
    }
  } catch { /* The login page owns explaining and retrying a failed start. */ }
  redirectToLogin()
}

function consentSessionFetch(input: string, init: RequestInit, replaySafe: boolean): Promise<Response> {
  return sessionFetch(input, init, { replaySafe, redirectOnUnauthorized: false })
}

function ConsentHandler() {
  const searchParams = useSearchParams()
  const { user, status, login, retry } = useAuth()
  const hydrated = useHydrated()

  const loginTriggered = useRef(false)
  const submittingRef = useRef(false)

  const [grantWrite, setGrantWrite] = useState(false)
  const [isSubmitting, setIsSubmitting] = useState(false)
  const [submitError, setSubmitError] = useState<string | null>(null)
  const [pending, setPending] = useState<ConsentRequestResult | null>(null)
  const [attempt, setAttempt] = useState(0)
  const fetchedAttempt = useRef(-1)
  const [retrying, setRetrying] = useState(false)
  const [approved, setApproved] = useState<{
    redirectTo: string
    writeGranted: boolean
  } | null>(null)

  // /mcp/authorize redirects here with only an opaque `rid` — never the
  // client_id/redirect_uri/etc themselves — so this is the only thing read
  // from the URL directly.
  const rid = searchParams.get("rid") ?? ""
  const ridMissing = rid === ""

  // Not signed in (or a pending fetch returned 401 after renewal failed):
  // sign in directly via OIDC and come straight back. The query string (just
  // `?rid=...`) rides along via both tab sessionStorage and the HttpOnly flow
  // cookie. A request with no rid can never succeed, so nobody is bounced
  // through login for it.
  const needsSignIn = status === "anonymous" || (pending !== null && !pending.ok && pending.reason === "signin")
  useEffect(() => {
    if (ridMissing || !needsSignIn || loginTriggered.current) return
    loginTriggered.current = true
    void startSignIn(login)
  }, [needsSignIn, ridMissing, login])

  // Resolve the rid only once the session is confirmed. A cached profile can
  // be on screen before its ID token is renewed; asking with that stale token
  // would turn a routine renewal into "can't show this request".
  useEffect(() => {
    if (ridMissing || status !== "authenticated" || fetchedAttempt.current === attempt) return
    fetchedAttempt.current = attempt
    void fetchPendingAuthz(rid, consentSessionFetch).then(setPending)
  }, [ridMissing, status, rid, attempt])

  async function retryRequest() {
    setRetrying(true)
    try {
      if (status === "unavailable") await retry()
      setPending(null)
      setAttempt((value) => value + 1)
    } catch { /* The connection message stays up with its retry. */ } finally { setRetrying(false) }
  }

  if (ridMissing) {
    return <CantShowRequest incomplete />
  }

  const preference = hydrated ? readLoginPreference() : null
  const cachedIdentity = user ?? preference?.user ?? null

  if (status === "unavailable" || (pending && !pending.ok && pending.reason === "unavailable")) {
    return (
      <EntryFrame station="fail" title="The line stops here." description="Paprika can’t be reached, so there is nothing to show yet." phase="unavailable">
        <ConsoleButton tone="primary" className={entryButtonClass} onClick={() => void retryRequest()} disabled={retrying}>
          {retrying ? "Trying again…" : "Try again"}
        </ConsoleButton>
        <p role="alert" className="text-note text-muted-foreground">Your agent is still waiting, so nothing is lost.</p>
      </EntryFrame>
    )
  }

  if (status === "anonymous" || (pending && !pending.ok && pending.reason === "signin")) {
    const name = preference?.user.name || preference?.user.email
    return (
      <EntryFrame title="Sign in first." description="Then you can look at what your agent asks for." phase="signin">
        <EntryProgress message={`${name ? `Signing in as ${name}.` : "Taking you to sign in."} You come straight back here.`} />
      </EntryFrame>
    )
  }

  if (status === "loading" || pending === null) {
    const confirmed = status === "authenticated"
    return (
      <EntryFrame title={confirmed ? "Reading what it asks." : "Checking it is you."} description="Your agent waits while Paprika does." phase="loading">
        <EntryProgress
          message={cachedIdentity?.email || "This takes a second."}
          steps={[
            { label: "Check it is you", state: confirmed ? "done" : "active" },
            { label: "Read what it asks", state: confirmed ? "active" : "pending" },
            { label: "You decide", state: "pending" },
          ]}
        />
      </EntryFrame>
    )
  }

  if (!pending.ok || !user) {
    return <CantShowRequest />
  }

  const {
    clientId,
    clientName,
    redirectUri,
    codeChallenge,
    codeChallengeMethod,
    state,
    requestedScopes,
  } = pending.value
  // requestedScopes is a ceiling, never a floor. `null` means the client
  // sent no `scope` param at all — real clients have been observed doing
  // this — so there is no ceiling to respect and we offer the server's full
  // supported set, write included as an opt-in default-off tick. When a
  // scope WAS requested, we never offer more than it named: e.g.
  // `scope=paprika:read` must suppress the write control entirely, even
  // though the client could ask for write next time.
  const writeOffered =
    requestedScopes === null || requestedScopes.includes(SCOPE_WRITE)

  // Allow and Deny both round-trip to the server. Approval presents a
  // handoff screen; Deny returns directly. Both navigate only to the exact
  // `redirectTo` the server returns. This is deliberate — the UI
  // must never build a navigation target itself from the raw, unvalidated
  // redirect_uri a client supplied. The server re-validates client_id and
  // redirect_uri for a deny exactly as it does for an approve (see
  // handleAuthorizeConsent) before it ever constructs redirectTo, so the
  // only thing this page ever assigns to location.href is a URL the server
  // itself vouched for.
  async function submitConsent(decision: "approve" | "deny", scopes: string[]) {
    if (submittingRef.current) return
    submittingRef.current = true
    setIsSubmitting(true)
    setSubmitError(null)

    try {
      const res = await sessionFetch("/mcp/authorize/consent", {
        method: "POST",
        cache: "no-store",
        referrerPolicy: "no-referrer",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({
          client_id: clientId,
          redirect_uri: redirectUri,
          code_challenge: codeChallenge,
          code_challenge_method: codeChallengeMethod,
          state,
          scopes,
          decision,
        }),
      }, { replaySafe: false, redirectOnUnauthorized: false })

      if (res.status === 401) {
        if (!loginTriggered.current) {
          loginTriggered.current = true
          void startSignIn(login)
        }
        return
      }

      const data = await res.json().catch(() => ({}) as Record<string, unknown>)

      if (!res.ok) {
        const message =
          (data as { error_description?: string; error?: string })
            .error_description ??
          (data as { error?: string }).error ??
          "That did not go through. Try once more."
        throw new Error(message)
      }

      const redirectTo = (data as { redirectTo?: unknown }).redirectTo
      if (typeof redirectTo !== "string" || !redirectTo) {
        throw new Error("The server did not return a redirect target")
      }

      if (decision === "approve") {
        setApproved({ redirectTo, writeGranted: scopes.includes(SCOPE_WRITE) })
      } else {
        window.location.href = redirectTo
      }
    } catch (err) {
      setSubmitError(err instanceof Error ? err.message : "That did not go through. Try once more.")
      submittingRef.current = false
      setIsSubmitting(false)
    }
  }

  function handleDeny() {
    void submitConsent("deny", [])
  }

  async function handleApprove() {
    await submitConsent(
      "approve",
      grantWrite ? ["paprika:read", SCOPE_WRITE] : ["paprika:read"]
    )
  }

  const account = user.email || user.name

  if (approved) {
    return (
      <AuthorizationApproved
        agent={clientName}
        account={account}
        instance={window.location.host ?? ""}
        writeGranted={approved.writeGranted}
        onContinue={() => {
          // Preserve the exact validated callback, including the OAuth
          // state and PKCE-bound code. Never put it in storage or markup.
          window.location.href = approved.redirectTo
        }}
      />
    )
  }

  return (
    <ConsentReview
      request={pending.value}
      user={user}
      writeOffered={writeOffered}
      grantWrite={grantWrite}
      onGrantWrite={setGrantWrite}
      isSubmitting={isSubmitting}
      error={submitError}
      onAllow={() => void handleApprove()}
      onDeny={handleDeny}
    />
  )
}

export default function MCPConsentPage() {
  return (
    <Suspense
      fallback={
        <EntryFrame title="Checking it is you." description="Your agent waits while Paprika does.">
          <EntryProgress message="This takes a second." />
        </EntryFrame>
      }
    >
      <ConsentHandler />
    </Suspense>
  )
}

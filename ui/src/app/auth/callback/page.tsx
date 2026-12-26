"use client"

import Link from "next/link"
import { useRouter, useSearchParams } from "next/navigation"
import { Suspense, useEffect, useRef, useState } from "react"
import { EntryAlert, entryButtonClass, EntryFrame, EntryProgress, firstName, type EntryStep } from "@/components/auth/entry-frame"
import { consoleButtonClass } from "@/components/ui/console-button"
import { authReturnDestination, isConnectionReturn, readAuthReturnTo } from "@/lib/auth-return-to"
import { consumeReturnTo } from "@/lib/auth-context"
import { AccountRefusedError, exchangeAuthorizationCode, getSessionSnapshot, type AuthUser } from "@/lib/browser-session"
import { cn } from "@/lib/utils"

type Phase = "securing" | "opening"

function providerName(provider: string | null) {
  return provider === "google" ? "Google" : "single sign-on"
}

function CallbackHandler() {
  const searchParams = useSearchParams()
  const router = useRouter()
  const [error, setError] = useState<string | null>(null)
  const [phase, setPhase] = useState<Phase>("securing")
  const [signedIn, setSignedIn] = useState<AuthUser | null>(null)
  // Read once, in the effect, before the one-time keys are cleared: the first
  // render must match the static frame, which knows neither.
  const [context, setContext] = useState<{ provider: string | null; connecting: boolean }>({ provider: null, connecting: false })
  const processed = useRef(false)
  useEffect(() => {
    if (processed.current) return
    processed.current = true
    const fail = (message: string) => queueMicrotask(() => setError(message))
    const code = searchParams.get("code")
    const state = searchParams.get("state")
    if (!code || !state) { fail(searchParams.get("error") ? "Sign-in was cancelled. You can try again when you’re ready." : "Missing authorization code or state"); return }
    let expectedState: string | null = null
    let codeVerifier: string | null = null
    let redirectUri: string | null = null
    let provider: "google" | "oidc" = "oidc"
    let usedServerFlowFallback = false
    try {
      expectedState = sessionStorage.getItem("paprika_expected_state")
      codeVerifier = sessionStorage.getItem("paprika_code_verifier")
      redirectUri = sessionStorage.getItem("paprika_redirect_uri")
      provider = sessionStorage.getItem("paprika_login_provider") === "google" ? "google" : "oidc"
      const connecting = isConnectionReturn(readAuthReturnTo())
      queueMicrotask(() => setContext({ provider, connecting }))
      if (expectedState && state !== expectedState) { fail("State mismatch. Please start a new sign-in from this browser."); return }
      if (!expectedState || !codeVerifier || !redirectUri) {
        // Browsers can drop tab sessionStorage across cross-origin OIDC handoffs
        // (e.g. Google COOP or external-app browser opens). Fall back to the
        // HttpOnly state-bound flow cookie on /auth/token, which still verifies
        // state, redirect URI, and PKCE server-side and recovers returnTo.
        usedServerFlowFallback = true
        codeVerifier = undefined as unknown as null
        redirectUri = `${window.location.origin}/auth/callback`
      } else {
        for (const key of ["paprika_expected_state", "paprika_code_verifier", "paprika_redirect_uri", "paprika_login_provider"]) sessionStorage.removeItem(key)
      }
    } catch {
      usedServerFlowFallback = true
      redirectUri = `${window.location.origin}/auth/callback`
    }
    const exchangePayload = usedServerFlowFallback
      ? { code, redirectUri, state }
      : { code, codeVerifier: codeVerifier ?? "", redirectUri, state }
    void exchangeAuthorizationCode(exchangePayload, provider).then((exchanged) => {
      setSignedIn(getSessionSnapshot().user)
      const savedReturnTo = consumeReturnTo()
      const resolvedReturnTo = savedReturnTo ?? exchanged?.returnTo ?? null
      if (exchanged?.provider || isConnectionReturn(resolvedReturnTo)) {
        setContext((prev) => ({
          provider: exchanged?.provider ?? prev.provider,
          connecting: prev.connecting || isConnectionReturn(resolvedReturnTo),
        }))
      }
      setPhase("opening")
      const destination = authReturnDestination(resolvedReturnTo)
      if (destination.startsWith("/dashboard/")) router.replace(destination)
      else window.location.href = destination
    }).catch((failure: unknown) => {
      if (usedServerFlowFallback && !(failure instanceof AccountRefusedError)) {
        setError("Login session not found. Please try signing in again.")
        return
      }
      setError(failure instanceof Error ? failure.message : "Couldn’t complete sign-in. Please try again.")
    })
  }, [searchParams, router])

  if (error) {
    return <EntryFrame size="greeting" station="fail" title="That didn’t work." description="You are not signed in yet." phase="error">
      <EntryAlert>{error}</EntryAlert>
      <Link href="/login/" className={cn(consoleButtonClass("primary"), entryButtonClass)}>Back to sign in</Link>
    </EntryFrame>
  }
  // Each step is real work: the provider has already answered, the session
  // exchange is in flight, then the destination loads.
  const destination = context.connecting ? "Back to what your agent asks" : "Open your console"
  const steps: EntryStep[] = [
    { label: `Check it is you with ${providerName(context.provider)}`, state: "done" },
    { label: "Secure your session", state: phase === "securing" ? "active" : "done" },
    { label: destination, state: phase === "opening" ? "active" : "pending" },
  ]
  const name = firstName(signedIn) || signedIn?.email
  return <EntryFrame size="greeting" title={name ? `Welcome, ${name}.` : "Signing you in."}>
    <EntryProgress message={signedIn?.email || "This takes a second."} steps={steps} />
  </EntryFrame>
}

export default function CallbackPage() {
  return <Suspense fallback={<EntryFrame size="greeting" title="Signing you in."><EntryProgress message="This takes a second." /></EntryFrame>}><CallbackHandler /></Suspense>
}

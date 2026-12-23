"use client"

import { useRouter } from "next/navigation"
import { FormEvent, useEffect, useRef, useState, useSyncExternalStore } from "react"
import { EntryAlert, entryButtonClass, EntryFrame, EntryOptionsSkeleton, EntryProgress, firstName } from "@/components/auth/entry-frame"
import { ConsoleButton } from "@/components/ui/console-button"
import { authReturnDestination, isConnectionReturn, readAuthReturnTo, safeAuthReturnTo, writeAuthReturnTo } from "@/lib/auth-return-to"
import { consumeReturnTo, useAuth } from "@/lib/auth-context"
import { ago } from "@/lib/ago"
import { useHydrated } from "@/lib/use-hydrated"
import {
  ensureValidSession, exchangePasswordForSession, forgetLoginPreference, getAuthConfiguration, getServerSessionSnapshot,
  getSessionSnapshot, hasSessionHint, peekAuthConfiguration, readLoginPreference, subscribeSession, type AuthConfiguration,
} from "@/lib/browser-session"
import { cn } from "@/lib/utils"

const optionsUnavailable = "Paprika can’t say how to sign in right now. Check your connection and try again."

function GoogleIcon() {
  return <svg viewBox="0 0 24 24" className="size-[18px] flex-none" fill="none" stroke="currentColor" strokeWidth={2.4} strokeLinecap="round" aria-hidden="true">
    <path d="M20 12h-8M20 12a8 8 0 1 1-2.6-5.9" />
  </svg>
}

function Field({ id, label, ...props }: { id: string; label: string } & React.ComponentProps<"input">) {
  return <div className="grid gap-1.5">
    <label htmlFor={id} className="text-note font-medium">{label}</label>
    <input id={id} required className="h-11 w-full rounded-[4px] border border-rule-strong bg-card px-3 text-name" {...props} />
  </div>
}

/** What stopped the last try, and which way in it was. */
interface Failure { by: "provider" | "password" | "connection"; message: string }

export default function LoginPage() {
  const { user, status, error: sessionError, login, retry } = useAuth()
  const session = useSyncExternalStore(subscribeSession, getSessionSnapshot, getServerSessionSnapshot)
  // The static frame and the first client render must match, so anything read
  // from browser storage waits until after hydration.
  const mounted = useHydrated()
  const preference = mounted ? readLoginPreference() : null
  const router = useRouter()
  const [fetchedConfiguration, setConfiguration] = useState<AuthConfiguration | null>(null)
  const [configError, setConfigError] = useState("")
  const [username, setUsername] = useState("")
  const [usernameEdited, setUsernameEdited] = useState(false)
  const [password, setPassword] = useState("")
  const [failure, setFailure] = useState<Failure | null>(null)
  const [busy, setBusy] = useState<false | "oidc" | "basic" | "retry">(false)
  const redirected = useRef(false)
  // The last options this browser saw draw immediately; the server's answer replaces them.
  const configuration = fetchedConfiguration ?? (mounted ? peekAuthConfiguration() : null)

  async function loadConfiguration() {
    setConfigError("")
    try { setConfiguration(await getAuthConfiguration()) }
    catch { setConfigError(optionsUnavailable) }
  }
  useEffect(() => {
    void getAuthConfiguration().then(setConfiguration).catch(() => { if (!peekAuthConfiguration()) setConfigError(optionsUnavailable) })
  }, [])

  // Preserve a safe return_to query parameter (e.g. fallback from Go-served consent)
  // before any login action runs, without overwriting a tab-scoped destination.
  const queryReturnTo = mounted && window.location.search
    ? safeAuthReturnTo(new URLSearchParams(window.location.search).get("return_to"))
    : null
  useEffect(() => {
    if (queryReturnTo && !safeAuthReturnTo(readAuthReturnTo())) {
      writeAuthReturnTo(queryReturnTo)
    }
  }, [queryReturnTo])

  function continueToWorkspace() {
    if (redirected.current) return
    redirected.current = true
    const destination = authReturnDestination(consumeReturnTo() ?? queryReturnTo)
    if (destination.startsWith("/dashboard/")) router.replace(destination)
    else window.location.assign(destination) // Go-served MCP consent routes.
  }
  const authDisabled = fetchedConfiguration?.authRequired === false
  useEffect(() => {
    if ((status === "authenticated" && user) || authDisabled) continueToWorkspace()
  })

  async function beginLogin(switchAccount = false) {
    setFailure(null); setBusy("oidc")
    try {
      // A first-time visitor can click before the cookie probe answers. Let it
      // finish: a session it finds beats a trip to the identity provider.
      if (!switchAccount && status === "loading") {
        await ensureValidSession().catch(() => null)
        if (getSessionSnapshot().status === "authenticated") { continueToWorkspace(); return }
      }
      await login({ switchAccount, loginHint: switchAccount ? undefined : preference?.user.email })
    } catch (cause) { setFailure({ by: "provider", message: cause instanceof Error ? cause.message : "Couldn’t start sign-in. Please try again." }); setBusy(false) }
  }
  async function retryConnection() {
    setBusy("retry"); setFailure(null)
    try { await retry(); await loadConfiguration() }
    catch { setFailure({ by: "connection", message: "Paprika still can’t be reached. Check your connection and try again." }) }
    finally { setBusy(false) }
  }
  async function handleBasicLogin(event: FormEvent) {
    event.preventDefault(); setFailure(null); setBusy("basic")
    try {
      await exchangePasswordForSession({ username: usernameEdited ? username : preference?.method === "basic" ? preference.user.sub : username, password })
      setPassword("")
      continueToWorkspace()
    } catch (cause) { setFailure({ by: "password", message: cause instanceof Error ? cause.message : "Couldn’t complete sign-in. Please try again." }) }
    finally { setBusy(false) }
  }

  const rememberedOIDC = preference?.method === "oidc" && preference.provider === configuration?.oidc.provider
  const known = session.user ?? preference?.user ?? null
  const google = configuration?.oidc.provider === "google"
  const connecting = mounted && isConnectionReturn(readAuthReturnTo() ?? queryReturnTo)

  if (!mounted) {
    return <EntryFrame size="greeting" title={null} phase="static"><EntryOptionsSkeleton /></EntryFrame>
  }
  if ((status === "authenticated" && user) || authDisabled) {
    const name = firstName(user)
    return <EntryFrame size="greeting" station="done" title={name ? `You are in, ${name}.` : "You are in."} description={connecting ? "Going back to what your agent asks for." : "Opening your console."} phase="opening">
      <EntryProgress message={user?.email || "This takes a second."} />
    </EntryFrame>
  }
  if (busy === "oidc") {
    return <EntryFrame size="greeting" title={google ? "Off to Google." : "Off to sign in."} description={google ? "Taking you there to sign in." : "Taking you to your sign-in provider."} phase="leaving">
      <EntryProgress message={rememberedOIDC && preference.user.email ? `Signing in as ${preference.user.email}.` : "You come straight back here afterwards."} />
    </EntryFrame>
  }
  if (status === "loading" && hasSessionHint()) {
    // A returning visitor with a stored or renewable session: renew quietly.
    return <EntryFrame size="greeting" title={welcomeBack(known)} description="Picking up your session again." phase="reconnecting">
      <EntryProgress message={known ? `Reconnecting as ${known.name || known.email}…` : "Reconnecting to your console…"} />
    </EntryFrame>
  }

  const unreachable = status === "unavailable" || !!configError
  const closed = !!configuration && configuration.authRequired !== false && !configuration.oidc.enabled && !configuration.basic.enabled
  const wrongPassword = failure?.by === "password" && /invalid credentials/i.test(failure.message)
  const problem = wrongPassword ? "That name and password don’t match." : failure?.message || sessionError || configError
  const lastSignIn = ago(preference?.lastSignInAt)

  let title = preference ? welcomeBack(preference.user) : "Good to meet you."
  let description = connecting
    ? "Sign in to finish connecting your agent to Paprika."
    : !preference
      ? "Your applications, releases and signals, on one line."
      : `Pick up where you left off${lastSignIn ? `, ${lastSignIn}` : ""}.`
  if (unreachable) {
    title = "The line stops here."
    description = "Paprika can’t reach its sign-in service right now."
  } else if (failure) {
    title = "Not quite."
    description = wrongPassword ? "Check the name and password, then try again." : "Nothing is lost. You can try again."
  } else if (closed) {
    title = "Closed to visitors."
    description = "Interactive sign-in is not enabled for this console. Whoever runs it can turn it on."
  }

  // One red button: the way in this person used last, or the one to retry.
  const lead = unreachable ? "retry" : failure?.by === "password" || preference?.method === "basic" || !configuration?.oidc.enabled ? "basic" : "oidc"
  const tone = (way: typeof lead) => (way === lead ? "primary" : "secondary")

  return <EntryFrame size="greeting" station={unreachable || failure || closed ? "fail" : "live"} title={title} description={description} phase="options">
    {problem ? <EntryAlert>{problem}</EntryAlert> : null}
    {unreachable ? <ConsoleButton tone={tone("retry")} className={entryButtonClass} disabled={!!busy} onClick={() => void (status === "unavailable" ? retryConnection() : loadConfiguration())}>
      {busy === "retry" ? "Trying again…" : "Retry connection"}
    </ConsoleButton> : null}
    {!configuration && !configError ? <EntryOptionsSkeleton /> : null}
    {configuration?.oidc.enabled ? <ConsoleButton tone={tone("oidc")} className={cn(entryButtonClass, "h-auto min-h-[50px] py-2 whitespace-normal pointer-coarse:h-auto")} disabled={!!busy} onClick={() => void beginLogin()}>
      {google ? <GoogleIcon /> : null}
      {rememberedOIDC ? `Continue as ${firstName(preference.user) || preference.user.email || "your account"}` : `Continue with ${configuration.oidc.label}`}
    </ConsoleButton> : null}
    {preference ? <p className="text-note break-words text-muted-foreground">
      <span>{preference.user.email || preference.user.name || preference.user.sub}</span>, with {preference.method === "basic" ? "a password" : preference.provider === "google" ? "Google" : "single sign-on"}
    </p> : null}
    {connecting ? <p className="text-note text-(--text-secondary)">Next you see what it asks for, and decide.</p> : null}
    {configuration?.basic.enabled ? <form onSubmit={handleBasicLogin} className="grid gap-4">
      {configuration.oidc.enabled ? <p className="text-note text-muted-foreground">Or use an account made for this console</p> : null}
      <Field id="username" label="User name" type="text" autoComplete="username" value={usernameEdited ? username : preference?.method === "basic" ? preference.user.sub : username} onChange={(event) => { setUsernameEdited(true); setUsername(event.target.value) }} />
      <Field id="password" label="Password" type="password" autoComplete="current-password" autoFocus={preference?.method === "basic"} value={password} onChange={(event) => setPassword(event.target.value)} />
      <ConsoleButton type="submit" tone={tone("basic")} className={entryButtonClass} disabled={!!busy}>{busy === "basic" ? "Signing in…" : failure?.by === "password" ? "Try again" : "Sign in"}</ConsoleButton>
    </form> : null}
    {preference ? <div className="-ml-3.5 flex flex-wrap">
      {rememberedOIDC && configuration?.oidc.enabled ? <ConsoleButton tone="quiet" disabled={!!busy} onClick={() => void beginLogin(true)}>Use another account</ConsoleButton> : null}
      <ConsoleButton tone="quiet" disabled={!!busy} onClick={forgetLoginPreference}>Forget this account</ConsoleButton>
    </div> : null}
    {unreachable ? <p className="text-note text-muted-foreground">If it keeps happening, ask whoever runs this console.</p> : null}
  </EntryFrame>
}

function welcomeBack(user: Parameters<typeof firstName>[0]): string {
  const name = firstName(user)
  return name ? `Welcome back, ${name}.` : "Welcome back."
}

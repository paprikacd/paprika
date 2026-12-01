"use client"

import dynamic from "next/dynamic"
import { useEffect, useMemo, useState, useSyncExternalStore } from "react"
import { useRouter } from "next/navigation"
import { applicationURL } from "@/lib/application-url"
import { consoleInsightsClient as client } from "@/lib/insights-console-client"
import { getServerSessionSnapshot, getSessionSnapshot, subscribeSession } from "@/lib/browser-session"
import { readEmbedRequest, type EmbedRequest } from "@/features/insights/embed-request"

const InsightsApp = dynamic(() => import("@/features/insights/insights-app"), {
  ssr: false,
  loading: () => <p className="p-10 text-sm text-muted-foreground">Opening Insights…</p>,
})

export default function InsightsPage() {
  const router = useRouter()
  const session = useSyncExternalStore(subscribeSession, getSessionSnapshot, getServerSessionSnapshot)
  // Saved snapshots belong to the signed-in identity; the object is kept stable so the workspace reads it once.
  // The owner is the identity key whatever the session's status: an expired stored token publishes "loading" with the key set,
  // and the workspace reads the owner once, so waiting for "authenticated" would leave snapshots off for the whole session.
  const cache = useMemo(() => ({ snapshotOwner: session.identityKey ?? undefined }), [session.identityKey])
  const [start, setStart] = useState<{ example: boolean; embed: EmbedRequest | null; view?: "charts" } | null>(null)
  // A public demo build (the landing site's copy of the console) names the page a visitor goes back to. That site is
  // static files with no API, so the sample workspace is the only one there is: the demo always opens in example mode.
  const demoHome = process.env.NEXT_PUBLIC_PAPRIKA_DEMO_HOME ?? ""
  // The demo has no control plane to dry-run a dashboard against. Without validate the import review shows no server
  // checks, instead of a check that fails.
  const insightsClient = useMemo(() => (demoHome ? { ...client, validate: undefined } : client), [demoHome])
  useEffect(() => {
    queueMicrotask(() => {
      const search = window.location.search
      const params = new URLSearchParams(search)
      // view=charts opens the chart browser: every chart type on sample data, with no workspace behind it.
      setStart({ example: demoHome !== "" || params.get("example") === "1", embed: readEmbedRequest(search), view: params.get("view") === "charts" ? "charts" : undefined })
    })
  }, [demoHome])
  if (start === null) return null
  return (
    <InsightsApp
      key={JSON.stringify([session.identityKey, session.identityEpoch])}
      client={insightsClient}
      cache={cache}
      initialExample={start.example}
      // An application page frames one widget: the workspace around it does not load.
      embed={start.embed}
      view={start.view}
      onOpenApplication={(ref) => router.push(applicationURL(ref))}
      // A renewed token is a new revision: a banner waiting on sign-in reloads its sources.
      sessionRevision={session.revision}
      // Stable across token renewals; variable values are cached per principal.
      principal={JSON.stringify([session.identityKey, session.identityEpoch])}
      onBack={() => { if (demoHome) window.location.assign(demoHome); else router.push("/dashboard/") }}
    />
  )
}

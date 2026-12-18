import { useEffect, useRef, useState } from "react"
import { Check, Copy, Play, RefreshCw, Square } from "lucide-react"
import type { InsightsHostEvent } from "../../src/core"
import { INSIGHTS_MFE_MANIFEST, mountInsightsEmbed, registerEmbedStyles, type MountedInsightsEmbed } from "../../src/embed"
import embedCss from "../../src/embed/embed.css?inline"
import type { MockInsightsEngine } from "../../src/mock"

// From paprika-charts' host/IntegrationGuideView.tsx, moved onto the published embed: the read-only viewer mounted in a
// shadow root. Its upstream-patch section, which belonged to the AI Studio export, is not ported.

interface IntegrationGuideViewProps {
  engine: MockInsightsEngine
  remountEpoch: number
}

const CONSOLE_SNIPPET = `// ui/src/app/dashboard/insights/page.tsx: the console loads the full workspace.
import dynamic from "next/dynamic"
import { HostBridgeProvider } from "@paprika/insights-ui/core"

const InsightsApp = dynamic(() => import("@paprika/insights-ui/app"), { ssr: false })

<HostBridgeProvider bridge={{ basePath: "/dashboard/insights/", onNavigate: (href) => router.push(href) }}>
  <InsightsApp client={consoleInsightsClient} />
</HostBridgeProvider>`

const IMPERATIVE_MOUNT_SNIPPET = `// Any host: a read-only dashboard in a shadow root. It never writes the host's URL.
import { mountInsightsEmbed } from "@paprika/insights-ui/embed"
import { createMockInsightsEngine } from "@paprika/insights-ui/mock"

const { client } = createMockInsightsEngine({ initialConfig: { scenario: "nominal", seed: 42 } })

const handle = mountInsightsEmbed(document.getElementById("insights")!, {
  client,
  view: "dashboard",
  dashboardId: "service-overview",
  initialView: "?range=6h",
  theme: "light",
  hostBridge: { onNavigate: (href) => router.push(href) },
})

handle.update({ theme: "dark" })
handle.unmount()`

const WEB_COMPONENT_SNIPPET = `// The prebuilt bundle registers <paprika-insights> and carries its own React and CSS.
<script type="module" src="/vendor/paprika-insights/element.js"></script>

<paprika-insights id="ops"></paprika-insights>
<script type="module">
  document.getElementById("ops").props = {
    client,                       // your InsightsClient
    view: "dashboard",
    dashboardId: "service-overview",
    theme: "light",
    hostBridge: { onNavigate: (href) => console.log("open", href) },
  }
</script>`

const EVENTS_WEBHOOK_SNIPPET = `# Push deployment, incident, or alert events directly onto Paprika charts.
# Server config: set PAPRIKA_EVENTS_WEBHOOK_SECRET (32-byte random hex).
# Signature: HMAC-SHA256(secret, "<unix_ts>.<raw_json_body>") with ±5m replay window.

TS="$(date +%s)"
BODY='{"title":"Deploy checkout v2.19.0","category":"deployment","severity":"info","service":"checkout","tags":["deploy","prod"]}'
SIG="sha256=$(printf '%s.%s' "$TS" "$BODY" | openssl dgst -sha256 -hmac "$PAPRIKA_EVENTS_WEBHOOK_SECRET" | awk '{print $2}')"

curl --fail --silent --show-error -X POST "https://paprika.example.com/api/events/ingest" \\
  -H "Content-Type: application/json" \\
  -H "X-Paprika-Timestamp: \${TS}" \\
  -H "X-Paprika-Signature-256: \${SIG}" \\
  -H "X-Paprika-Delivery: deploy-checkout-v2.19.0" \\
  --data "$BODY"

# Batch range events (up to 50 per request):
# { "events": [{ "title": "DB failover", "category": "incident", "severity": "critical",
#   "timestamp": "2026-12-14T18:10:00Z", "endTimestamp": "2026-12-14T18:22:00Z" }] }`

type SnippetTab = "console" | "imperative" | "webcomponent" | "eventsWebhook"

/**
 * The bundle carries one compiled sheet. The dev server instead injects each CSS module into the page's <head> as it
 * loads, so the shadow root here takes embed.css plus the module styles loaded so far.
 */
function registerDevStyles() {
  const modules = [...document.querySelectorAll<HTMLStyleElement>("style[data-vite-dev-id*='.module.css']")]
  registerEmbedStyles([embedCss, ...modules.map((style) => style.textContent ?? "")].join("\n"))
}

export function IntegrationGuideView({ engine, remountEpoch }: IntegrationGuideViewProps) {
  const [activeSnippet, setActiveSnippet] = useState<SnippetTab>("imperative")
  const [copied, setCopied] = useState(false)
  const sandboxRef = useRef<HTMLDivElement | null>(null)
  const handleRef = useRef<MountedInsightsEmbed | null>(null)
  const [sandboxMounted, setSandboxMounted] = useState(false)
  const [sandboxTheme, setSandboxTheme] = useState<"light" | "dark">("light")
  const [events, setEvents] = useState<InsightsHostEvent[]>([])

  const recordHostEvent = (event: InsightsHostEvent) => {
    setEvents((prev) => [event, ...prev].slice(0, 12))
  }

  const mountSandbox = (theme: "light" | "dark" = sandboxTheme) => {
    if (!sandboxRef.current) return
    handleRef.current?.unmount()
    registerDevStyles()
    handleRef.current = mountInsightsEmbed(sandboxRef.current, {
      client: engine.client,
      view: "dashboard",
      dashboardId: "service-overview",
      theme,
      hostBridge: {
        onEvent: recordHostEvent,
        onNavigate: (href) => recordHostEvent({ type: "navigate", payload: { href }, timestamp: Date.now() }),
      },
    })
    setSandboxMounted(true)
    recordHostEvent({ type: "dashboard-change", payload: { action: "mountInsightsEmbed", theme }, timestamp: Date.now() })
  }

  const unmountSandbox = () => {
    handleRef.current?.unmount()
    handleRef.current = null
    setSandboxMounted(false)
    recordHostEvent({ type: "dashboard-change", payload: { action: "unmount" }, timestamp: Date.now() })
  }

  useEffect(() => {
    mountSandbox(sandboxTheme)
    return () => {
      handleRef.current?.unmount()
      handleRef.current = null
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [remountEpoch])

  const snippetCode =
    activeSnippet === "console"
      ? CONSOLE_SNIPPET
      : activeSnippet === "imperative"
        ? IMPERATIVE_MOUNT_SNIPPET
        : activeSnippet === "webcomponent"
          ? WEB_COMPONENT_SNIPPET
          : EVENTS_WEBHOOK_SNIPPET

  const handleCopySnippet = async () => {
    try {
      await navigator.clipboard.writeText(snippetCode)
      setCopied(true)
      setTimeout(() => setCopied(false), 1800)
    } catch {
      // Ignore clipboard failures
    }
  }

  return (
    <div className="h-full overflow-y-auto bg-[#f5f7f7] text-[#223139]">
      <div className="mx-auto max-w-[1200px] space-y-8 px-6 py-8">
        <div className="border-b border-[#d4d4d7] pb-5">
          <p className="font-mono text-xs text-[#5d5d60]">
            {INSIGHTS_MFE_MANIFEST.name} · v{INSIGHTS_MFE_MANIFEST.version} · Source: {INSIGHTS_MFE_MANIFEST.sourcePath}
          </p>
          <h1 className="mt-1 font-[var(--font-cond)] text-3xl font-semibold tracking-tight text-[#1d2d3d]">
            Embedding Insights
          </h1>
          <p className="mt-2 max-w-3xl text-sm text-[#52636f]">
            The embed is a read-only dashboard viewer in a shadow root. Its view (variables, time range, selection) stays
            in memory, and links go out through the host bridge&apos;s <code className="font-mono text-[#1d2d3d]">onNavigate</code>.
            Register <code className="font-mono text-[#1d2d3d]">&lt;{INSIGHTS_MFE_MANIFEST.customElementTag}&gt;</code> or
            call <code className="font-mono text-[#1d2d3d]">mountInsightsEmbed</code>.
          </p>
        </div>

        <div className="grid grid-cols-1 gap-6">
          {/* Right: Live Imperative Mount Sandbox */}
          <section className="flex flex-col border border-[#d4d4d7] bg-white p-5">
            <div className="flex flex-wrap items-center justify-between gap-3 border-b border-[#e7e7ea] pb-3">
              <div>
                <h2 className="font-[var(--font-cond)] text-lg font-semibold text-[#1d2d3d]">
                  Live Imperative Mount Sandbox
                </h2>
                <p className="text-xs text-[#52636f]">
                  Mounted via <code className="font-mono">mountInsightsEmbed(domNode, props)</code> into a shadow root, with live lifecycle controls.
                </p>
              </div>
              <div className="flex items-center gap-2">
                <button
                  type="button"
                  onClick={() => {
                    const next = sandboxTheme === "light" ? "dark" : "light"
                    setSandboxTheme(next)
                    if (handleRef.current) {
                      handleRef.current.update({ theme: next })
                      recordHostEvent({
                        type: "dashboard-change",
                        payload: { action: "handle.update", theme: next },
                        timestamp: Date.now(),
                      })
                    }
                  }}
                  disabled={!sandboxMounted}
                  className="rounded border border-[#d4d4d7] bg-white px-2.5 py-1.5 text-xs font-medium text-[#223139] hover:bg-[#f5f5f8] disabled:opacity-40"
                >
                  Theme: {sandboxTheme}
                </button>
                {sandboxMounted ? (
                  <>
                    <button
                      type="button"
                      onClick={() => mountSandbox(sandboxTheme)}
                      className="inline-flex items-center gap-1 rounded border border-[#d4d4d7] bg-[#f5f5f8] px-2.5 py-1.5 text-xs font-medium text-[#223139] hover:bg-[#e7e7ea]"
                    >
                      <RefreshCw size={12} aria-hidden="true" />
                      Remount
                    </button>
                    <button
                      type="button"
                      onClick={unmountSandbox}
                      className="inline-flex items-center gap-1 rounded border border-[#dd9490] bg-[#fbe9e8] px-2.5 py-1.5 text-xs font-medium text-[#9c3f39] hover:bg-[#f5d5d3]"
                    >
                      <Square size={12} aria-hidden="true" />
                      Unmount
                    </button>
                  </>
                ) : (
                  <button
                    type="button"
                    onClick={() => mountSandbox(sandboxTheme)}
                    className="inline-flex items-center gap-1 rounded bg-[#2c455d] px-3 py-1.5 text-xs font-medium text-white hover:bg-[#1d2d3d]"
                  >
                    <Play size={12} aria-hidden="true" />
                    Mount embed
                  </button>
                )}
              </div>
            </div>

            <div className="relative mt-4 h-[340px] w-full overflow-hidden border border-[#d4d4d7] bg-[#f5f7f7]">
              <div ref={sandboxRef} className="h-full w-full overflow-y-auto" />
              {!sandboxMounted && (
                <div className="absolute inset-0 flex flex-col items-center justify-center gap-2 text-xs text-[#5d5d60]">
                  <p>The embed is unmounted (no React root, no listeners).</p>
                  <button
                    type="button"
                    onClick={() => mountSandbox(sandboxTheme)}
                    className="rounded bg-[#2c455d] px-3 py-1.5 text-xs font-medium text-white hover:bg-[#1d2d3d]"
                  >
                    Mount into container
                  </button>
                </div>
              )}
            </div>

            {/* Host lifecycle event log */}
            <div className="mt-3 border border-[#e7e7ea] bg-[#f5f7f7] px-3 py-2 font-mono text-[11px] text-[#52636f]">
              <span className="font-semibold text-[#1d2d3d]">Lifecycle log:</span>{" "}
              {events[0]
                ? `${events[0].type} · ${JSON.stringify(events[0].payload)}`
                : "Ready"}
            </div>
          </section>
        </div>

        {/* Code Snippets for Repo Integration */}
        <section className="border border-[#d4d4d7] bg-white">
          <div className="flex flex-wrap items-center justify-between gap-3 border-b border-[#e7e7ea] px-5 py-3">
            <div role="tablist" aria-label="Integration examples" className="flex items-center gap-4">
              {(
                [
                  { id: "console", label: "Console (Next.js)" },
                  { id: "imperative", label: "mountInsightsEmbed()" },
                  { id: "webcomponent", label: "Web Component <paprika-insights>" },
                  { id: "eventsWebhook", label: "Push Events API (Webhook)" },
                ] as const
              ).map((t) => (
                <button
                  key={t.id}
                  role="tab"
                  type="button"
                  aria-selected={activeSnippet === t.id}
                  onClick={() => setActiveSnippet(t.id)}
                  className={`whitespace-nowrap border-b-2 py-1 text-xs font-medium transition-colors ${
                    activeSnippet === t.id
                      ? "border-[#2c455d] text-[#1d2d3d]"
                      : "border-transparent text-[#5d5d60] hover:text-[#1d2d3d]"
                  }`}
                >
                  {t.label}
                </button>
              ))}
            </div>

            <button
              type="button"
              onClick={handleCopySnippet}
              className="inline-flex items-center gap-1.5 rounded border border-[#d4d4d7] bg-[#f5f5f8] px-3 py-1 text-xs font-medium text-[#223139] hover:bg-[#e7e7ea]"
            >
              {copied ? <Check size={13} aria-hidden="true" /> : <Copy size={13} aria-hidden="true" />}
              {copied ? "Copied" : "Copy snippet"}
            </button>
          </div>
          <pre className="overflow-x-auto bg-[#1d2d3d] p-5 font-mono text-xs leading-relaxed text-[#dfe6ee]">
            <code>{snippetCode}</code>
          </pre>
        </section>
      </div>
    </div>
  )
}

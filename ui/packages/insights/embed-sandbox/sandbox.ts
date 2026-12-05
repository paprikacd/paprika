// The sandbox host: it loads the built embed (./embed, copied from dist/embed) the way a host would, and hands each
// <paprika-insights> a mock-engine client and a host bridge whose onNavigate only logs. scripts/embed-check.mjs reads
// the log from window.__insightsNavigations.
import { createMockInsightsEngine } from "../src/mock"

type Navigation = { instance: string; href: string }
type EmbedElement = HTMLElement & { props: unknown }

declare global {
  interface Window {
    __insightsNavigations: Navigation[]
    __insightsEmbedReady: boolean
  }
}

window.__insightsNavigations = []
const log = document.getElementById("navigations")!
const record = (instance: string) => (href: string) => {
  window.__insightsNavigations.push({ instance, href })
  const item = document.createElement("li")
  item.textContent = `${instance}: ${href}`
  log.appendChild(item)
}

async function main() {
  // The bundle is a separate build, loaded at run time from beside this page.
  await import(/* @vite-ignore */ new URL("./embed/element.js", location.href).href)
  await customElements.whenDefined("paprika-insights")

  const { client } = createMockInsightsEngine({ initialConfig: { latencyMs: 0, jitterMs: 0 }, storage: null })
  const dashboard = document.getElementById("dashboard-embed") as EmbedElement
  const charts = document.getElementById("charts-embed") as EmbedElement
  dashboard.props = {
    client,
    view: "dashboard",
    dashboardId: "service-overview",
    theme: "light",
    hostBridge: { basePath: "/host-a/insights/", onNavigate: record("dashboard") },
  }
  charts.props = {
    client,
    view: "charts",
    theme: "light",
    hostBridge: { basePath: "/host-b/charts/", onNavigate: record("charts") },
  }
  window.__insightsEmbedReady = true
}

void main()

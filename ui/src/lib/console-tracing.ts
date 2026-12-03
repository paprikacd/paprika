export interface BrowserTracing { endpoint: string; sampleRatio: number }
let config: BrowserTracing | undefined
let traced: Promise<((input: RequestInfo | URL, init: RequestInit, name: string) => Promise<Response>) | null> | undefined

// Configure only from the server's fresh public configuration. The SDK stays out
// of the initial bundle and initialization failures preserve normal API requests.
export function configureBrowserTracing(settings?: BrowserTracing) {
  if (!settings || !/^\/(?:[\w-]+\/)*v1\/traces$/.test(settings.endpoint) ||
      !Number.isFinite(settings.sampleRatio) || settings.sampleRatio <= 0 || settings.sampleRatio > 1) return
  config = settings
}

function loadTelemetry(settings: BrowserTracing) {
  return traced ??= import("./console-tracing-sdk").then(({ browserInstruments, traceFetch }) => {
    const instruments = browserInstruments(new URL(settings.endpoint, window.location.origin).href, settings.sampleRatio)
    return traceFetch.bind(null, instruments)
  }).catch(() => null)
}

const insightRoutes = new Set(["providers", "provider-configs", "query", "query-dashboard", "dashboards",
  "saved-queries", "starters", "schemas", "application-dashboards", "observe-connection"])

export function consoleOperation(input: RequestInfo | URL, origin: string): string | undefined {
  const raw = typeof input === "string" ? input : input instanceof URL ? input.href : input.url
  const url = new URL(raw, origin)
  if (url.origin !== origin) return
  const rpc = /^\/paprika\.v1\.PaprikaService\/([A-Z][A-Za-z0-9]{0,63})$/.exec(url.pathname)
  if (rpc) return "console.rpc." + rpc[1]
  if (url.pathname.startsWith("/api/insights/")) {
    const collection = url.pathname.split("/")[3]
    if (insightRoutes.has(collection)) return "console.insights." + collection
  }
}

export async function consoleFetch(input: RequestInfo | URL, init: RequestInit): Promise<Response> {
  const name = config && typeof window !== "undefined" && consoleOperation(input, window.location.origin)
  if (name && config) {
    const send = await loadTelemetry(config)
    if (send) return send(input, init, name)
  }
  return fetch(input, init)
}

// The dashboards and deterministic query data behind the stat card geometry baseline. The definitions repeat those of
// insights-compact-stat.e2e.mjs, insights-compact-stat-compare.e2e.mjs and insights-stat-wide-tile.e2e.mjs, plus the
// "stat parts" dashboard (extra series, a change, a bar). Every timestamp is relative to FIXED_NOW, which the recorder also
// pins as the browser clock, so two runs of the same code measure the same text.

export const FIXED_NOW = Date.parse("2026-12-02T12:00:00Z")
export const VIEWPORTS = [
  { width: 1512, height: 1000 },
  { width: 1024, height: 1000 },
  { width: 768, height: 1000 },
  { width: 390, height: 4200, isMobile: true, hasTouch: true },
]

/** The dashboard cases, each with the resolver that answers its queries. */
export function statGeometryCases(providerId) {
  const W = (id, x, y, w, h, options = {}, extra = {}) => ({ id, title: id, type: "stat", providerId, query: id, unit: "Mb/s", color: "#008fab", options: { decimals: 2, ...options }, layout: { x, y, w, h }, ...extra })
  const bandThresholds = [{ value: 0, color: "#008866" }, { value: 40, color: "#dd8800" }]
  const kpi = [
    W("side", 0, 0, 4, 1, { showSparkline: true, sparklinePlacement: "side", statIcon: "arrow-down" }, { title: "Ingress" }),
    W("background", 4, 0, 4, 1, { showSparkline: true }, { title: "Egress" }),
    W("plain", 8, 0, 4, 1, { showSparkline: false, statIcon: "target", showStatBar: true, min: 0, max: 100, thresholds: bandThresholds }, { title: "Target (SLO)" }),
    W("roomy", 0, 1, 4, 2, { showSparkline: true, sparklinePlacement: "side", statIcon: "activity" }, { title: "Roomy service rate" }),
    W("explore", 4, 1, 4, 1, { showSparkline: true }, { title: "Ingress explored", drilldowns: [{ id: "inspect", title: "Inspect service", dashboardId: "compact-kpi", carryTimeRange: true, bindings: [{ variable: "service", source: "label", value: "service" }] }] }),
    W("narrow", 8, 1, 1, 2, { showSparkline: true }, { title: "Narrow errors" }),
    W("titleFit", 9, 1, 3, 1, {}, { title: "Checkout availability across every region" }),
    W("breach", 0, 3, 2, 1, { showSparkline: true, sparklinePlacement: "side", thresholds: [{ value: 0, status: "ok" }, { value: 10, status: "critical", label: "Above the monthly error budget of 0.1%" }] }, { title: "Errors this month" }),
    W("band", 0, 4, 2, 1, { showSparkline: true, sparklinePlacement: "side", thresholds: [{ value: 0, color: "#008866" }, { value: 80, color: "#dd8800" }] }, { title: "Upload rate" }),
    W("barTall", 2, 3, 4, 2, { showSparkline: false, statIcon: "target", showStatBar: true, min: 0, max: 100, thresholds: bandThresholds }, { title: "Target (SLO)" }),
    W("fleet", 6, 3, 3, 2, { showSparkline: true, sparklinePlacement: "background" }, { title: "Fleet throughput" }),
  ]
  const compare = (window, good) => ({ window, ...(good ? { good } : {}) })
  const S = (id, title, x, y, w, h, options, unit = "req/s") => ({ id, title, type: "stat", providerId, query: id, unit, options, layout: { x, y, w, h } })
  const cmp = [
    S("w1h1", "Narrow one", 0, 0, 1, 1, { decimals: 2, compare: compare("previous", "up") }),
    S("w2h1", "Two columns", 1, 0, 2, 1, { decimals: 2, showSparkline: true, sparklinePlacement: "side", compare: compare("1d", "down") }),
    S("w3h1breach", "Breach and stale", 3, 0, 3, 1, { decimals: 2, staleAfterSeconds: 30, showSparkline: true, sparklinePlacement: "side", thresholds: [{ value: 0, status: "ok" }, { value: 10, status: "critical", label: "Above the monthly error budget" }], compare: compare("7d", "up") }),
    S("w2h2breach", "Errors this month", 1, 1, 2, 2, { decimals: 2, staleAfterSeconds: 30, thresholds: [{ value: 0, status: "ok" }, { value: 10, status: "critical", label: "Above the monthly error budget of 0.1%" }], compare: compare("previous", "up") }),
    S("w1h2", "Narrow two", 4, 1, 1, 2, { decimals: 2, showSparkline: true, compare: compare("previous", "up") }),
    S("w3h2", "Three by two", 5, 1, 3, 2, { showSparkline: true, sparklinePlacement: "side", compare: compare("1d") }),
  ]
  const wide = (id, x, y, w, h, options = {}) => ({ id: `wide-${id}`, title: `Accounts ${id}`, type: "stat", providerId, query: id, unit: "", layout: { x, y, w, h }, options: { showSparkline: true, sparklinePlacement: "side", decimals: 0, ...options } })
  const wideWidgets = [wide("quarter-a", 0, 0, 3, 2), wide("quarter-b", 3, 0, 3, 2), wide("half", 6, 0, 6, 2), wide("full", 0, 2, 12, 2), wide("tall", 0, 4, 6, 3), wide("background", 6, 4, 6, 2, { sparklinePlacement: "background" })]
  const P = (id, x, y, w, h, options, title) => ({ id, title, type: "stat", providerId, query: "parts", unit: "req/s", options: { decimals: 2, ...options }, layout: { x, y, w, h } })
  const parts = [
    P("regular", 0, 0, 4, 4, { showSparkline: true, showStatBar: true, min: 0, max: 200, compare: compare("previous", "up") }, "Regular parts"),
    P("compact", 4, 0, 4, 2, { showSparkline: true, showStatBar: true, min: 0, max: 200, compare: compare("previous", "up") }, "Compact parts"),
    P("oneRow", 8, 0, 4, 1, { showSparkline: true, sparklinePlacement: "side", compare: compare("previous", "up") }, "One row parts"),
    P("regularNoBar", 0, 4, 4, 4, { showSparkline: false, compare: compare("previous", "up") }, "Regular no bar"),
  ]
  const dashboard = (id, title, widgets, timeRange = "1h") => ({ schemaVersion: 1, id, title, timeRange, refreshInterval: 0, widgets })
  const now = FIXED_NOW
  const steps = Array.from({ length: 24 }, (_, i) => ({ timestamp: now - (23 - i) * 900_000, value: i < 14 ? 120 : 168 }))
  const values = { w2h1: [42.34, 30], w3h1breach: [1234567.89, 1000000], w2h2breach: [12, 9], w1h2: [42.34, 30], w3h2: [7, 7.4] }
  return [
    { name: "compact-kpi", dashboard: dashboard("compact-kpi", "Compact KPI", kpi), resolver: request => request.query === "fleet"
      ? { series: [5, 4, 3, 2].map(n => ({ name: `region ${n}`, labels: { region: String(n) }, points: [{ timestamp: now - 60000, value: 10 * n }, { timestamp: now, value: 10 * n + 1 }] })) }
      : { series: [{ name: "api", labels: { service: "api" }, points: [{ timestamp: now - 60000, value: 14 }, { timestamp: now, value: request.query === "band" ? 85.2 : 42.34 }] }] } },
    { name: "compare-compact", dashboard: dashboard("compare-compact", "Compare compact", cmp), resolver: request => {
      const earlier = request.start < now / 1000 - 3600 - 120
      const [current, prior] = values[request.query] ?? [42.34, 30]
      const end = request.end * 1000
      const last = request.query.includes("breach") ? end - 300_000 : end - 1000
      return { series: [{ name: "api", labels: { service: "api" }, points: [{ timestamp: last - 60_000, value: (earlier ? prior : current) * 0.9 }, { timestamp: last, value: earlier ? prior : current }] }] }
    } },
    { name: "stat-parts", dashboard: dashboard("stat-parts", "Stat parts", parts), resolver: () => ({ series: [5, 4, 3, 2, 1].map((n, i) => ({ name: `series ${n}`, labels: { service: `s${n}` }, points: [{ timestamp: now - 60000, value: 10 * n }, { timestamp: now, value: 10 * n + (i === 0 ? 40 : 2) }] })) }) },
    { name: "stat-wide-tile", dashboard: dashboard("stat-wide-tile", "Stat wide tile", wideWidgets, "6h"), resolver: () => ({ series: [{ name: "accounts", labels: {}, points: steps }] }) },
  ]
}

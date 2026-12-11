import { readFileSync } from "node:fs"
import { describe, expect, it } from "vitest"
import { createExampleCatalogQuery } from "../example-catalog-query"
import { parseDashboardBundle, serializeDashboardBundle, requiredBundleProviders, remapBundleProviders } from "../workspace-transfer"
import { resolveSavedQueryReference } from "../saved-queries"
import { interpolateQuery } from "../drilldown"
import { effectiveWidgetRequest } from "../query"
import { timeRanges, widgetKind, type Dashboard, type SavedQuery, type Widget } from "../schema"
import { singleValueText } from "../variable-values"
import { repositoryExamples, repositoryExampleFixtures, repositoryExampleProviders } from "."
import { repoPath } from "../contract-paths"

interface SourceTarget { sourcePointer: string; expression?: string }
interface SourceExample { id: string; panels: Array<{ targets?: SourceTarget[] }> }
const source = JSON.parse(
  readFileSync(repoPath("docs/design/insights/repository-examples/shorted-sources.json"), "utf8"),
) as { examples: SourceExample[] }

// The day a shaped series follows is read in UTC here, so the tests give the same values in every time zone.
const engine = createExampleCatalogQuery(repositoryExampleFixtures, { utcOffsetMinutes: 0 })
const range = { start: 1_792_500_000, end: 1_792_503_600, step: 30 }

/**
 * The query a widget runs with the dashboard's default variable values. Most widgets read a saved query, whose
 * parameters take one string each. A widget may carry its own query instead; that one takes every variable as it is,
 * so a list variable keeps its list (an empty one is All).
 */
function widgetQuery(dashboard: Dashboard, widget: Widget, savedQueries: SavedQuery[] | undefined) {
  if (widget.queryRef) {
    const vars = Object.fromEntries((dashboard.variables ?? []).map(v => [v.name, singleValueText(v.defaultValue) ?? ""]))
    return resolveSavedQueryReference(widget.queryRef, savedQueries ?? [], vars, widgetKind(widget))
  }
  const values = Object.fromEntries((dashboard.variables ?? []).map(v => [v.name, v.defaultValue ?? ""]))
  return { providerId: widget.providerId, kind: widgetKind(widget), query: interpolateQuery(widget.query, values) }
}

describe("source-derived repository example library", () => {
  // paprika-charts added paprika-showcase (4 dashboards), paprika-engineering-packs (8 dashboards), and paprika-control-plane (1 dashboard).
  it("keeps all fourteen canonical dashboards and eight explicit supplemental collections", () => {
    expect(repositoryExamples).toHaveLength(22)
    expect(new Set(repositoryExamples.map(entry => entry.id)).size).toBe(22)
    expect(repositoryExamples.filter(entry => entry.project === "shorted")).toHaveLength(12)
    expect(repositoryExamples.filter(entry => entry.project === "uptime")).toHaveLength(3)
    expect(repositoryExamples.filter(entry => entry.project === "paprika").map(entry => entry.id)).toEqual(["paprika-signal-features", "paprika-kubernetes-explorer", "paprika-storefront", "paprika-studies", "paprika-showcase", "paprika-engineering-packs", "paprika-control-plane"])
    // Dashboard ids are unique across the library: the sample workspace opens them all together.
    const dashboards = repositoryExamples.flatMap(entry => entry.sample.dashboards.map(dashboard => dashboard.id))
    expect(new Set(dashboards).size).toBe(dashboards.length)
    expect(dashboards).toHaveLength(38)
  })

  it("requires independent mappings for Shorted production telemetry and each local analysis workload", () => {
    const entries = repositoryExamples.slice(0, 5)
    const bundle = {
      dashboards: entries.flatMap(entry => entry.live!.dashboards),
      savedQueries: entries.flatMap(entry => entry.live!.savedQueries!),
    }
    const production = entries[0].providers[0]
    const installed = { ...production, id: "cuttlefish", name: "Cuttlefish Prometheus" }

    // One working Prometheus must not silently satisfy every source repository's telemetry.
    expect(() => remapBundleProviders(bundle, { [production.id]: installed.id }, [installed])).toThrow(/Choose a compatible data source/)
    expect([...requiredBundleProviders(bundle).keys()]).toEqual([
      "source-shorted-grafana-cloud-prometheus",
      "source-shorted-analysis-grafana",
      "source-shorted-analysis-postgres",
      "source-shorted-analysis-prometheus",
    ])
    expect(entries[1].providers[0].id).toBe(production.id)
    expect(entries.flatMap(entry => entry.providers).every(provider => provider.name !== "Shorted source Prometheus")).toBe(true)
  })

  it("accounts for all source Grafana targets, including the synthetic target and row-only panels", () => {
    const examples = repositoryExamples.slice(0, 7)
    const targets = examples.flatMap(entry => entry.coverage.filter(item => item.language))
    expect(targets).toHaveLength(96)
    expect(targets.filter(target => target.sourceQuery)).toHaveLength(95)
    for (const sourceEntry of source.examples.slice(0, 7)) {
      const entry = examples.find(entry => entry.id === sourceEntry.id)!
      for (const panel of sourceEntry.panels) {
        if ("targets" in panel && panel.targets) {
          for (const target of panel.targets) {
            const covered = entry.coverage.find(item => item.sourcePointer === target.sourcePointer)
            expect(covered, `${entry.id}: ${target.sourcePointer}`).toBeDefined()
            expect(covered!.sourceQuery).toEqual(("expression" in target ? target.expression : undefined))
            expect(covered!.sampleWidgetIds.length).toBeGreaterThan(0)
          }
        }
      }
    }
    expect(examples.flatMap(entry => entry.coverage.filter(item => item.sourceType === "row"))).toHaveLength(7)
  })

  it.each(repositoryExamples.map(entry => [entry.id, entry] as const))("validates %s portable query closure and safely resolves its live templates", (_id, entry) => {
    for (const mode of ["sample", "live"] as const) {
      const bundle = entry[mode]
      if (!bundle) continue
      const parsed = parseDashboardBundle(serializeDashboardBundle(bundle, "json"), "json")
      expect(parsed).toEqual(bundle)
      const providers = mode === "sample" ? repositoryExampleProviders : entry.providers
      for (const id of requiredBundleProviders(bundle).keys()) expect(providers.some(provider => provider.id === id)).toBe(true)
      for (const dashboard of bundle.dashboards) {
        for (const widget of dashboard.widgets) {
          // The Kubernetes explorer, the Storefront, the domain studies, paprika-charts' showcases and the engineering packs write their queries on the widgets;
          // every other example reads saved queries.
          if (!["paprika-kubernetes-explorer", "paprika-storefront", "paprika-studies", "paprika-showcase", "paprika-engineering-packs", "paprika-control-plane"].includes(entry.id)) expect(widget.queryRef, widget.id).toBeDefined()
          const query = widgetQuery(dashboard, widget, bundle.savedQueries)
          expect(query.query).not.toContain("{{")
          if (mode === "live") {
            expect(query.providerId).not.toMatch(/^example-/)
            expect(query.query).not.toContain("paprika_example_")
            if (query.query.startsWith("{")) expect(() => JSON.parse(query.query)).not.toThrow()
            expect(query.query).not.toMatch(/\$__(?:rate_)?interval|\$(?:stocks|top10shorts|service|instance|db)\b/)
          }
        }
      }
    }
  })

  it.each(repositoryExamples.map(entry => [entry.id, entry] as const))("executes every %s sample query without contacting live providers", async (_id, entry) => {
    for (const dashboard of entry.sample.dashboards) {
      for (const widget of dashboard.widgets) {
        const resolved = widgetQuery(dashboard, widget, entry.sample.savedQueries)
        // Over the dashboard's own range, as its tiles ask: a list of incidents can be empty in a single hour.
        const span = { start: range.end - timeRanges[dashboard.timeRange], end: range.end, step: Math.max(30, timeRanges[dashboard.timeRange] / 120) }
        const result = await engine.query({ ...resolved, ...span }, new AbortController().signal)
        expect(result.series ?? result.records?.rows ?? result.traces, `${entry.id}/${widget.id}`).toBeDefined()
        expect((result.series ?? result.records?.rows ?? result.traces)!.length, `${entry.id}/${widget.id}`).toBeGreaterThan(0)
      }
    }
  })

  it("retains exact authored housing points, gaps and source elasticity instead of shifting dates", async () => {
    const entry = repositoryExamples.find(entry => entry.id === "shorted-housing-feature")!
    expect(entry.live).toBeUndefined()
    const widget = entry.sample.dashboards[0].widgets.find(w => w.id === "policy-price")!
    const result = await engine.query({ ...resolveSavedQueryReference(widget.queryRef!, entry.sample.savedQueries!, {}, "records"), ...range }, new AbortController().signal)
    expect(result.records!.rows[0]).toEqual([1980, 39.04, null, null])
    expect(result.records!.rows.find(row => row[0] === 2010)?.[1]).toBe(100)
    const scenario = entry.sample.dashboards[0].widgets.find(w => w.id === "borrowing-power")!
    const scenarios = await engine.query({ ...resolveSavedQueryReference(scenario.queryRef!, entry.sample.savedQueries!, {}, "records"), ...range }, new AbortController().signal)
    expect(scenarios.records!.rows.find(row => row[0] === 6)).toEqual([6, 100, 100, 0, 0])
    expect(scenarios.records!.rows.find(row => row[0] === 5)).toEqual([5, 128, 117, 28, 17])
  })

  it("selects recent bounded SQL history before chronological presentation and preserves source filters", () => {
    const histories: string[] = []
    for (const entry of repositoryExamples) {
      const bundle = entry.live
      if (!bundle) continue
      for (const saved of bundle.savedQueries ?? []) {
        if (saved.providerId !== "source-shorted-postgresql") continue
        const original = entry.coverage.find(item => item.sourceId === saved.metadata?.sourcePanel)!
        expect(original.sourceQuery).toBeDefined()
        const widget = bundle.dashboards[0].widgets.find(item => item.queryRef?.id === saved.id)!
        const variables = Object.fromEntries(bundle.dashboards[0].variables!.map(variable => [variable.name, singleValueText(variable.defaultValue) ?? ""]))
        const initial = JSON.parse(resolveSavedQueryReference(widget.queryRef!, bundle.savedQueries!, variables, "metrics").query)
        const sourceSQL = original.sourceQuery!.trim().replace(/;$/, "").replace(/\$(?:stocks|top10shorts)\b/g, "$1")
        if (!initial.projection.time) {
          expect(initial.sql).toBe(sourceSQL)
          expect(initial.sql).not.toContain("recent_history")
          continue
        }
        histories.push(saved.id)
        const sourceBlock = initial.sql.slice(initial.sql.indexOf("SELECT * FROM (\n", 1) + "SELECT * FROM (\n".length, initial.sql.indexOf("\n  ) AS source_history"))
        expect(sourceBlock).toBe(sourceSQL)
        expect(initial.sql).toMatch(/\) AS source_history\s+ORDER BY "time" DESC NULLS LAST\s+LIMIT 100\s+\) AS recent_history\s+ORDER BY "time" ASC NULLS LAST$/)
        expect(original.notes.some(note => note.includes("latest 100 source observations") && note.includes("filters remain intact"))).toBe(true)
        expect(entry.limitations.some(note => note.includes("full history and dashboard-range filtering are not implied"))).toBe(true)
        expect(saved.description).toContain("Latest 100 source observations")
        expect(bundle.dashboards[0].description).toContain("latest 100 source observations")
        expect(bundle.dashboards[0].description).toContain("dashboard time range does not rewrite this SQL")
        const selected = saved.parameters![0].name
        for (const stock of ["BHP", "BHP' OR TRUE --"]) {
          const changed = JSON.parse(resolveSavedQueryReference(widget.queryRef!, bundle.savedQueries!, { ...variables, [selected]: stock }, "metrics").query)
          expect(changed.sql).toBe(initial.sql)
          expect(changed.parameters).toEqual([stock])
        }
      }
    }
    expect(histories).toEqual(["src-shorted-per-stock-p2-t0", "src-shorted-per-stock-p3-t0", "src-shorted-shorts-overview-p1-t0"])
  })

  it("binds the remaining application operations to real read adapters with explicit admin scope", () => {
    const admin = repositoryExamples.find(entry => entry.id === "shorted-admin-dashboard")!
    expect(admin.liveStatus).toBe("ready")
    expect(admin.live!.savedQueries!.map(query => JSON.parse(query.query.replace("{{environment}}", '"production"')).operation)).toEqual(["admin_fleet", "admin_issues", "admin_jobs", "admin_sync"])
    const collection = repositoryExamples.find(entry => entry.id === "shorted-widget-catalog")!
    expect(collection.coverage.filter(item => item.status === "unsupported-live")).toEqual([])
    expect(collection.live!.savedQueries!.some(query => query.query.includes("portfolio_positions"))).toBe(true)
    expect(collection.live!.savedQueries!.some(query => query.query.includes("screener"))).toBe(true)
    expect(collection.live!.savedQueries!.some(query => query.query.includes("sector_performance"))).toBe(true)
  })

  it("updates sample portfolio values from explicit quantity variables", async () => {
    const entry = repositoryExamples.find(entry => entry.id === "shorted-widget-catalog")!
    const dashboard = entry.sample.dashboards[0]
    const widget = dashboard.widgets.find(widget => widget.id === "portfolio-summary")!
    const variables = Object.fromEntries(dashboard.variables!.map(variable => [variable.name, singleValueText(variable.defaultValue) ?? ""]))
    variables.cba_shares = "2"
    const resolved = resolveSavedQueryReference(widget.queryRef!, entry.sample.savedQueries!, variables, "records")
    const result = await engine.query({ ...resolved, ...range }, new AbortController().signal)
    const columns = result.records!.columns
    const cba = result.records!.rows.find(row => row[columns.findIndex(column => column.key === "stock_code")] === "CBA")!
    expect(cba[columns.findIndex(column => column.key === "quantity")]).toBe(2)
    expect(cba[columns.findIndex(column => column.key === "market_value")]).toBe(270.4)
  })

  it("keeps snapshot counts compact and layouts free of overlaps", () => {
    const overview = repositoryExamples.find(entry => entry.id === "uptime-overview")!.sample.dashboards[0]
    expect(overview.widgets.slice(0, 4).map(widget => widget.layout)).toEqual([0, 3, 6, 9].map(x => ({ x, y: 0, w: 3, h: 3 })))
    // paprika-charts restyled the uptime overview's stats with a background sparkline.
    for (const widget of overview.widgets.slice(0, 4)) expect(widget.options).toMatchObject({ decimals: 0, showSparkline: true, sparklinePlacement: "background" })
    for (const entry of repositoryExamples) for (const bundle of [entry.sample, entry.live]) {
      if (!bundle) continue
      for (const dashboard of bundle.dashboards) for (let i = 0; i < dashboard.widgets.length; i++) {
        const a = dashboard.widgets[i].layout
        for (const other of dashboard.widgets.slice(i + 1)) {
          const b = other.layout
          expect(a.x < b.x + b.w && a.x + a.w > b.x && a.y < b.y + b.h && a.y + a.h > b.y, `${dashboard.id}: overlapping widgets`).toBe(false)
        }
      }
    }
  })

  it("links the Kubernetes explorer's dashboards and answers every namespace, deployment and pod choice", async () => {
    const explorer = repositoryExamples.find(entry => entry.id === "paprika-kubernetes-explorer")!
    const boards = new Map(explorer.sample.dashboards.map(dashboard => [dashboard.id, dashboard]))
    expect([...boards.keys()]).toEqual(["example-paprika-kubernetes-cluster", "example-paprika-kubernetes-namespace", "example-paprika-kubernetes-workload"])
    const run = async (dashboard: Dashboard, widget: Widget, values: Record<string, string | string[]>) =>
      (await engine.query({ providerId: widget.providerId, kind: "metrics", query: interpolateQuery(widget.query, values), ...range }, new AbortController().signal)).series!
    const labelValues = async (selector: string, label: string) => (await engine.metadata("example-prometheus", { kind: "values", label, selector })).values

    // Every drilldown and click-to-filter binding names a dashboard in this bundle and a variable that dashboard
    // declares. A series that carries one of a link's labels carries them all, so a click never opens a dashboard
    // with half its variables set. (Placement also draws nodes, which carry none and are not links.)
    for (const dashboard of boards.values()) for (const widget of dashboard.widgets) {
      const defaults = Object.fromEntries((dashboard.variables ?? []).map(v => [v.name, v.defaultValue ?? ""]))
      const series = await run(dashboard, widget, defaults)
      for (const link of widget.drilldowns ?? []) {
        // Every link in the explorer opens a dashboard; none opens an application.
        if (!("dashboardId" in link)) throw new Error(`${widget.id}: ${link.id} is not a dashboard link`)
        const target = boards.get(link.dashboardId)
        expect(target, `${widget.id}: ${link.dashboardId}`).toBeDefined()
        const bound = (link.bindings ?? []).map(binding => binding.value as string)
        for (const binding of link.bindings ?? []) expect(target!.variables!.map(v => v.name), widget.id).toContain(binding.variable)
        const linked = series.filter(item => bound.some(label => item.labels[label]))
        expect(linked.length, widget.id).toBeGreaterThan(0)
        if (widget.id !== "cluster-placement") expect(linked, widget.id).toHaveLength(series.length)
        for (const item of linked) for (const label of bound) expect(item.labels[label], `${widget.id}: ${item.name} has no ${label}`).toBeTruthy()
      }
      for (const binding of widget.selectionBindings ?? []) {
        expect(dashboard.variables!.map(v => v.name), widget.id).toContain(binding.variable)
        expect(series.some(item => item.labels[binding.value as string]), widget.id).toBe(true)
      }
    }
    expect([...boards.values()].flatMap(dashboard => dashboard.widgets).filter(widget => widget.drilldowns?.length)).toHaveLength(8)
    expect(boards.get("example-paprika-kubernetes-namespace")!.widgets.filter(widget => widget.selectionBindings?.length).map(widget => widget.id)).toEqual(["namespace-pod-resources", "namespace-cpu-throttling"])

    // Each variable choice the data offers fills every widget, including a single chosen pod.
    const namespaces = await labelValues("paprika_example_kubernetes_pod_ready", "namespace")
    expect(namespaces).toEqual(["catalog", "checkout", "payments", "platform"])
    for (const namespace of namespaces) {
      const pods = await labelValues(`paprika_example_kubernetes_pod_resources{namespace=${JSON.stringify(namespace)},signal="cpu-usage"}`, "pod")
      expect(pods.length, namespace).toBeGreaterThan(1)
      for (const pod of [[], [pods[0]], pods.slice(0, 2)])
        for (const widget of boards.get("example-paprika-kubernetes-namespace")!.widgets)
          expect((await run(boards.get("example-paprika-kubernetes-namespace")!, widget, { namespace, pod })).length, `${namespace}/${widget.id}`).toBeGreaterThan(0)
      for (const deployment of await labelValues(`paprika_example_kubernetes_deployment_availability{namespace=${JSON.stringify(namespace)}}`, "deployment"))
        for (const widget of boards.get("example-paprika-kubernetes-workload")!.widgets)
          expect((await run(boards.get("example-paprika-kubernetes-workload")!, widget, { namespace, deployment })).length, `${namespace}/${deployment}/${widget.id}`).toBeGreaterThan(0)
    }
    const narrowed = await run(boards.get("example-paprika-kubernetes-namespace")!, boards.get("example-paprika-kubernetes-namespace")!.widgets.find(widget => widget.id === "namespace-cpu-by-pod")!, { namespace: "payments", pod: ["ledger-d3w6m"] })
    expect(narrowed.map(item => item.name)).toEqual(["ledger-d3w6m"])
  })

  it("keeps the Kubernetes explorer's totals consistent with its pods", async () => {
    const latest = async (query: string) => (await engine.query({ providerId: "example-prometheus", kind: "metrics", query, start: range.end, end: range.end, step: 30 }, new AbortController().signal)).series!
    const value = async (query: string) => (await latest(query)).reduce((sum, item) => sum + (item.points.at(-1)!.value ?? 0), 0)
    // Requests are settings, so they add up exactly: pods to nodes, and pods to the cluster's reserved share.
    const podRequests = await value('paprika_example_kubernetes_pod_resources{signal="cpu-request"}')
    expect(await value('paprika_example_kubernetes_node_resources{signal="cpu-request"}')).toBeCloseTo(podRequests, 6)
    expect(await value('paprika_example_kubernetes_namespace_resources{signal="cpu-request"}')).toBeCloseTo(podRequests, 6)
    expect(await value('paprika_example_kubernetes_cluster_summary{stat="cpu-reserved"}')).toBeCloseTo(100 * podRequests / 9, 3)
    expect(await value('paprika_example_kubernetes_cluster_summary{stat="pods-running"}')).toBe((await latest('paprika_example_kubernetes_pod_resources{signal="cpu-request"}')).length)
    // One pod waits for a node: it has a request and no node, and its deployment is below desired.
    const waiting = (await latest('paprika_example_kubernetes_placement{scope="cluster",signal="cpu-request"}')).filter(item => !item.labels.node)
    expect(waiting.map(item => item.labels.deployment)).toEqual(["search"])
    expect(await value('paprika_example_kubernetes_cluster_summary{stat="pods-pending"}')).toBe(1)
    expect((await latest('paprika_example_kubernetes_deployment_availability{deployment="search"}'))[0].points.at(-1)!.value).toBeCloseTo(200 / 3, 3)
    // No node has room for the waiting pod's one-core request.
    for (const node of ["node-a", "node-b", "node-c"])
      expect(3 - await value(`paprika_example_kubernetes_node_resources{signal="cpu-request",node="${node}"}`), node).toBeLessThan(1)
  })

  it("keeps a family of quantiles in order, as one distribution", async () => {
    // The source panel charts a summary's quantiles with one legend entry each: their sample lines share their movement.
    const result = await engine.query({ providerId: "example-prometheus", kind: "metrics", query: "paprika_example_shorted_prometheus_stats_p11_t0", start: range.end - 7 * 86400, end: range.end, step: 600 }, new AbortController().signal)
    const byQuantile = new Map(result.series!.map(series => [series.labels.quantile, series.points]))
    expect([...byQuantile.keys()].sort()).toEqual(["0.5", "0.9", "0.99"])
    byQuantile.get("0.5")!.forEach((point, index) => {
      expect(point.value!).toBeLessThan(byQuantile.get("0.9")![index].value!)
      expect(byQuantile.get("0.9")![index].value!).toBeLessThan(byQuantile.get("0.99")![index].value!)
    })
  })

  it("shows one Storefront incident on every signal of its service at the same moment", async () => {
    // A short major incident is sharp: errors and latency jump and a dependency fails. A long one lasts hours, takes
    // the availability line down and turns the objective's state to breaching.
    const storefront = repositoryExamples.find(entry => entry.id === "paprika-storefront")!
    expect(storefront.sample.dashboards.map(dashboard => dashboard.id)).toEqual(["example-paprika-storefront-service", "example-paprika-storefront-reliability", "example-paprika-storefront-edge"])
    const signal = new AbortController().signal
    const month = { start: range.end - 30 * 86400, end: range.end, step: 600 }
    // The markers on the service dashboard read the saved events query, bound to the chosen service.
    const marks = storefront.sample.dashboards[0].annotationSource!
    const events = (await engine.query({ ...resolveSavedQueryReference(marks.queryRef, storefront.sample.savedQueries!, { service: "payments" }, "records"), start: range.end - 7 * 86400, end: range.end, step: 600 }, signal)).records!
    expect([marks.timestampColumn, marks.endColumn, marks.labelColumn, marks.severityColumn].every(key => events.columns.some(column => column.key === key))).toBe(true)
    expect(new Set(events.rows.map(row => row[2]))).toEqual(new Set(["payments"]))
    expect(new Set(events.rows.map(row => row[7]))).toEqual(new Set(["incident", "release", "surge"]))
    // The reliability dashboard marks only the major incidents, long and short. Ninety days hold some of each.
    const season = { ...month, start: range.end - 90 * 86400 }
    const major = (await engine.query({ ...resolveSavedQueryReference(storefront.sample.dashboards[1].annotationSource!.queryRef, storefront.sample.savedQueries!, { service: "payments" }, "records"), ...season }, signal)).records!
    expect(major.truncated).toBeUndefined()
    expect(major.rows.length).toBeGreaterThan(6)
    expect(major.rows.length).toBeLessThan(60)
    expect(new Set(major.rows.map(row => `${row[2]} ${row[4]} ${row[7]}`))).toEqual(new Set(["payments critical incident"]))
    const middleOf = (row: (typeof major.rows)[number]) => Math.round((Date.parse(row[0] as string) + Date.parse(row[1] as string)) / 2000)
    const critical = major.rows.find(row => (row[5] as number) < 60)!
    const long = major.rows.find(row => (row[5] as number) >= 120)!
    expect(critical).toBeDefined()
    expect(long).toBeDefined()
    const middle = middleOf(critical)
    const at = async (query: string, time = middle) => (await engine.query({ providerId: "example-prometheus", kind: "metrics", query, start: time, end: time, step: 60 }, signal)).series![0].points[0].value!
    const calm = middle - 3 * 3600
    expect(await at('paprika_example_storefront_steady{service="payments"}', middleOf(long))).toBe(0)
    expect(await at('paprika_example_storefront_service_state{service="payments"}', middleOf(long))).toBe(0)
    // paprika-charts retuned the payments outage shape (dip 0.45, hold 2): a short critical incident halves steady.
    expect(await at('paprika_example_storefront_steady{service="payments"}')).toBe(0.5)
    // The retuned service_state shape (dip 0.25, hold 6) reads down (0) through a short critical incident, not degraded.
    expect(await at('paprika_example_storefront_service_state{service="payments"}')).toBe(0)
    expect(await at('paprika_example_storefront_error_ratio{service="payments"}')).toBeGreaterThan(5 * await at('paprika_example_storefront_error_ratio{service="payments"}', calm))
    expect(await at('paprika_example_storefront_latency{service="payments",quantile="p95"}')).toBeGreaterThan(2 * await at('paprika_example_storefront_latency{service="payments",quantile="p95"}', calm))
    expect(await at('paprika_example_storefront_requests{service="payments",class="5xx"}')).toBeGreaterThan(5 * await at('paprika_example_storefront_requests{service="payments",class="5xx"}', calm))
    // The last dependency of a service fails with it.
    expect(await at('paprika_example_storefront_dependency_up{service="payments",dependency="payment-events"}')).toBe(0)
  })

  it("shows the same number wherever one sample dashboard shows it twice", async () => {
    // A visitor compares a stat with the chart beside it, and the parts of a total with the total.
    const signal = new AbortController().signal
    const now = range.end
    const read = async (query: string, time = now) => (await engine.query({ providerId: "example-prometheus", kind: "metrics", query, start: time, end: time, step: 60 }, signal)).series!
    const sum = async (query: string, time = now) => (await read(query, time)).reduce((total, series) => total + series.points[0].value!, 0)
    for (const time of [now, now - 7 * 3600, now - 5 * 86400 - 3 * 3600]) {
      const rate = await sum('paprika_example_storefront_request_rate{service="checkout"}', time)
      for (const parts of ["requests", "endpoint_rate", "region_rate"])
        expect(await sum(`paprika_example_storefront_${parts}{service="checkout"}`, time) / rate, parts).toBeCloseTo(1, 1)
      const requests = await sum('paprika_example_studies_inference_summary{stat="requests"}', time)
      expect(await sum("paprika_example_studies_inference_regions", time) / requests).toBeCloseTo(1, 6)
    }
    const widgets = new Map(repositoryExamples.flatMap(entry => entry.sample.dashboards).flatMap(dashboard => dashboard.widgets).map(widget => [widget.id, widget]))
    // A stat reads the series its chart draws.
    expect(widgets.get("edge-inbound")!.query).toBe(`${widgets.get("edge-traffic")!.query}{direction="inbound"}`)
    expect(widgets.get("edge-outbound")!.query).toBe(`${widgets.get("edge-traffic")!.query}{direction="outbound"}`)
    expect(widgets.get("grid-solar")!.query).toBe(`${widgets.get("grid-mix")!.query}{source="solar"}`)
    expect(widgets.get("service-latency-p95")!.query).toContain("paprika_example_storefront_latency{")
    const records = async (fixture: string) => (await engine.query({ providerId: "example-records", kind: "records", query: JSON.stringify({ fixture }), start: now - 3600, end: now, step: 60 }, signal)).records!
    // The router hands on what it takes in, and each model answers or rejects all it was given.
    const routing = (await records("paprika_example_studies_inference_routing")).rows as [string, string, number, string][]
    const into = (node: string) => routing.filter(row => row[1] === node).reduce((total, row) => total + row[2], 0)
    const outOf = (node: string) => routing.filter(row => row[0] === node).reduce((total, row) => total + row[2], 0)
    for (const node of new Set(routing.map(row => row[1]).filter(node => routing.some(row => row[0] === node)))) expect(into(node), node).toBe(outOf(node))
    expect(into("router")).toBe(58200)
    // The portfolio: weights are shares of the net asset value, which is the liquidity ladder's total.
    const positions = (await records("paprika_example_studies_market_positions")).rows
    const ladder = (await records("paprika_example_studies_market_liquidity")).rows as [string, string, number][]
    const nav = ladder.reduce((total, row) => total + row[2], 0)
    expect(nav).toBeCloseTo(24.8, 1)
    // The stat wanders around that value as a price does.
    expect(Math.abs((await read('paprika_example_studies_market_summary{stat="nav"}'))[0].points[0].value! / nav - 1)).toBeLessThan(.2)
    const equities = positions.reduce((total, row) => total + (row[3] as number), 0) / 1000
    expect(ladder.filter(row => row[1] === "Listed equities").reduce((total, row) => total + row[2], 0)).toBeCloseTo(equities, 1)
    expect(positions.reduce((total, row) => total + (row[2] as number), 0)).toBeCloseTo(100 * equities / nav, 0)
    const week = 100 * ladder.filter(row => row[0] === "Within a day" || row[0] === "1 to 7 days").reduce((total, row) => total + row[2], 0) / nav
    expect((await read('paprika_example_studies_market_summary{stat="liquidity"}'))[0].points[0].value! / week).toBeCloseTo(1, 1)
  })

  it("names no real network, host or listed company in the invented dashboards", () => {
    const text = JSON.stringify([repositoryExamples.filter(entry => ["paprika-storefront", "paprika-studies"].includes(entry.id)), repositoryExampleFixtures.filter(fixture => /storefront|studies/.test(fixture.metric))])
    // Addresses come from the documentation and private ranges, and networks from the documentation and private numbers.
    for (const [address] of text.matchAll(/\b\d{1,3}\.\d{1,3}\.\d{1,3}\.\d{1,3}\b/g))
      expect(/^(10\.|172\.16\.|192\.0\.2\.|198\.51\.100\.|203\.0\.113\.)/.test(address), address).toBe(true)
    for (const [, number] of text.matchAll(/\bAS(\d+)\b/g)) {
      const value = Number(number)
      expect((value >= 64496 && value <= 65534) || (value >= 65536 && value <= 65551), `AS${number}`).toBe(true)
    }
    for (const [host] of text.matchAll(/\b[a-z0-9-]+(?:\.[a-z0-9-]+)+\.(?:com|net|org|io|dev|example)\b/g)) expect(host.endsWith(".example"), host).toBe(true)
    // The portfolio lists companies by an invented name and gives none a ticker.
    const positions = repositoryExampleFixtures.find(fixture => fixture.metric === "paprika_example_studies_market_positions")!.records!
    expect(positions.columns.map(column => column.key)).not.toContain("ticker")
    expect(positions.rows).toHaveLength(16)
  })

  it("answers both Storefront objectives from the requests their charts draw", async () => {
    const storefront = repositoryExamples.find(entry => entry.id === "paprika-storefront")!
    const signal = new AbortController().signal
    for (const [dashboardId, widgetId, groups] of [["example-paprika-storefront-service", "service-objective", 1], ["example-paprika-storefront-reliability", "reliability-objectives", 5]] as const) {
      const dashboard = storefront.sample.dashboards.find(item => item.id === dashboardId)!
      const widget = dashboard.widgets.find(item => item.id === widgetId)!
      const end = range.end, start = end - timeRanges[dashboard.timeRange]
      const request = effectiveWidgetRequest(widget, { start, end, step: 60 })
      // The saved query text is the one the widget compiles, so the document shows what runs.
      expect(widget.query, widgetId).toBe(request.query)
      const result = await engine.query({ ...request, query: interpolateQuery(request.query, { service: "checkout" }) }, signal)
      const period = result.series!.filter(series => series.labels.slo_window === "30d")
      expect(period, widgetId).toHaveLength(groups * 2)
      for (const total of period.filter(series => series.labels.slo_part === "total")) {
        const bad = period.find(series => series.labels.slo_part === "bad" && series.labels.service === total.labels.service)!
        const failed = bad.points[0].value! / total.points[0].value!
        // Every service fails a small share of its requests: near its 99.9% objective, never far from it.
        expect(failed, `${widgetId} ${total.labels.service ?? ""}`).toBeGreaterThan(.0002)
        expect(failed, `${widgetId} ${total.labels.service ?? ""}`).toBeLessThan(.002)
      }
    }
  })

  it("binds sample trace service and admin all-environment filters", async () => {
    const interaction = repositoryExamples.find(entry => entry.id === "paprika-signal-features")!
    const traces = interaction.sample.dashboards[0].widgets.find(widget => widget.id === "traces")!
    const traceQuery = resolveSavedQueryReference(traces.queryRef!, interaction.sample.savedQueries!, { service: "worker" }, "traces")
    expect((await engine.query({ ...traceQuery, ...range }, new AbortController().signal)).traces!.map(trace => trace.service)).toEqual(["worker"])
    const admin = repositoryExamples.find(entry => entry.id === "shorted-admin-dashboard")!
    const sync = admin.sample.dashboards[0].widgets.find(widget => widget.id === "market-data-sync")!
    const all = resolveSavedQueryReference(sync.queryRef!, admin.sample.savedQueries!, { environment: "" }, "records")
    const production = resolveSavedQueryReference(sync.queryRef!, admin.sample.savedQueries!, { environment: "production" }, "records")
    expect((await engine.query({ ...all, ...range }, new AbortController().signal)).records!.rows).toHaveLength(2)
    expect((await engine.query({ ...production, ...range }, new AbortController().signal)).records!.rows).toHaveLength(1)
  })

  it("supports click-to-filter by table on PostgreSQL Analytics and links cleanly to all four database drilldowns", async () => {
    const pack = repositoryExamples.find(entry => entry.id === "paprika-engineering-packs")!
    const boards = new Map(pack.sample.dashboards.map(dashboard => [dashboard.id, dashboard]))
    for (const id of [
      "example-paprika-postgres-analytics",
      "example-paprika-postgres-disk",
      "example-paprika-postgres-queries",
      "example-paprika-postgres-sessions",
      "example-paprika-postgres-replication",
    ]) expect(boards.get(id), id).toBeDefined()

    const overview = boards.get("example-paprika-postgres-analytics")!
    expect(overview.widgets.filter(w => w.selectionBindings?.length).map(w => w.id)).toEqual([
      "pg-table-risk-scatter",
      "pg-latency-boxplot",
      "pg-lock-matrix",
      "pg-scan-efficiency",
      "pg-table-bloat-treemap",
    ])

    // Every drilldown target inside the PostgreSQL suite exists and declares every bound variable.
    const signal = new AbortController().signal
    for (const id of [
      "example-paprika-postgres-analytics",
      "example-paprika-postgres-disk",
      "example-paprika-postgres-queries",
      "example-paprika-postgres-sessions",
      "example-paprika-postgres-replication",
    ]) {
      const board = boards.get(id)!
      for (const widget of board.widgets) {
        for (const link of widget.drilldowns ?? []) {
          if (!("dashboardId" in link)) continue
          const target = boards.get(link.dashboardId)
          expect(target, `${id}/${widget.id} -> ${link.dashboardId}`).toBeDefined()
          for (const binding of link.bindings ?? []) {
            expect(target!.variables!.map(v => v.name), `${id}/${widget.id}`).toContain(binding.variable)
          }
        }
      }
    }

    // Filtering PostgreSQL Analytics by table="orders" narrows slow queries, vacuum sawtooth, advisories and traces.
    for (const widgetId of ["pg-slow-queries", "pg-autovacuum-multiples", "pg-dba-advisories", "pg-query-traces"]) {
      const widget = overview.widgets.find(w => w.id === widgetId)!
      const allRes = await engine.query({ providerId: widget.providerId, kind: widgetKind(widget), query: interpolateQuery(widget.query, { cluster: "prod-primary", table: "all" }), ...range }, signal)
      const oneRes = await engine.query({ providerId: widget.providerId, kind: widgetKind(widget), query: interpolateQuery(widget.query, { cluster: "prod-primary", table: "orders" }), ...range }, signal)
      const allCount = (allRes.series ?? allRes.records?.rows ?? allRes.traces)!.length
      const oneCount = (oneRes.series ?? oneRes.records?.rows ?? oneRes.traces)!.length
      expect(allCount, widgetId).toBeGreaterThan(1)
      expect(oneCount, widgetId).toBe(1)
    }

    // Filtering Replication dashboard by replica="cdc-debezium" narrows the standby lag chart to that slot.
    const repl = boards.get("example-paprika-postgres-replication")!
    const lagWidget = repl.widgets.find(w => w.id === "pgrepl-lag-by-replica")!
    const allReplicas = await engine.query({ providerId: lagWidget.providerId, kind: "metrics", query: interpolateQuery(lagWidget.query, { cluster: "prod-primary", replica: "all" }), ...range }, signal)
    const oneReplica = await engine.query({ providerId: lagWidget.providerId, kind: "metrics", query: interpolateQuery(lagWidget.query, { cluster: "prod-primary", replica: "cdc-debezium" }), ...range }, signal)
    expect(allReplicas.series).toHaveLength(4)
    expect(oneReplica.series?.map(s => s.name)).toEqual(["cdc-debezium"])
  })

})


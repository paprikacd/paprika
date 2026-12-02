import { test } from "node:test"
import assert from "node:assert/strict"
import { Dashboard, bundle, heatmap, plugin, row, savedQuery, stat, table, timeseries, traces, bar } from "../src/index.ts"

const layout = { x: 0, y: 0, w: 6, h: 2 }

test("each built-in builder puts id, title and type first, then the props in the order given", () => {
  const builders = { stat, timeseries, table, bar, heatmap, traces }
  for (const [type, build] of Object.entries(builders)) {
    const widget = build("w1", "Widget one", { providerId: "p", query: "q", unit: "u", layout })
    assert.deepEqual(Object.keys(widget), ["id", "title", "type", "providerId", "query", "unit", "layout"], type)
    assert.equal(widget.type, type)
  }
})

test("a plugin widget puts pluginId after type", () => {
  const widget = plugin("pie", "share", "Share", { providerId: "p", query: "q", unit: "%", layout, config: { donut: true } })
  assert.deepEqual(Object.keys(widget), ["id", "title", "type", "pluginId", "providerId", "query", "unit", "layout", "config"])
  assert.equal(widget.pluginId, "pie")
  assert.equal(widget.type, "plugin")
})

test("a widget key the builders do not name survives into the saved document", () => {
  const future = { providerId: "p", query: "q", unit: "u", layout, someFutureField: { nested: [1, "two"] } }
  const dashboard = new Dashboard("future", { title: "Future", timeRange: "1h", refreshInterval: 0, widgets: [stat("a", "A", future)] })
  const saved = JSON.parse(JSON.stringify(dashboard))
  assert.deepEqual(saved.widgets[0].someFutureField, { nested: [1, "two"] })
})

test("row puts h before the widgets, and omits h when not given", () => {
  assert.deepEqual(Object.keys(row({ h: 2 }, stat("a", "A", { providerId: "p", query: "q", unit: "u" }))), ["h", "widgets"])
  assert.deepEqual(Object.keys(row({}, stat("a", "A", { providerId: "p", query: "q", unit: "u" }))), ["widgets"])
})

test("Dashboard.toJSON writes schemaVersion and id first, then the props in the order given", () => {
  const dashboard = new Dashboard("checkout-health", {
    title: "Checkout health",
    timeRange: "6h",
    refreshInterval: 30,
    widgets: [stat("requests", "Request rate", { providerId: "prom-main", query: "sum(rate(x[5m]))", unit: "req/s", layout })],
  })
  const document = dashboard.toJSON()
  assert.deepEqual(Object.keys(document), ["schemaVersion", "id", "title", "timeRange", "refreshInterval", "widgets"])
  assert.equal(document.schemaVersion, 1)
  assert.equal(document.id, "checkout-health")
})

test("Dashboard.toJSON compiles rows into widgets at the position rows held", () => {
  const dashboard = new Dashboard("rows", {
    title: "Rows",
    rows: [
      row({ h: 2 }, stat("a", "A", { providerId: "p", query: "q", unit: "u", span: 6 }), stat("b", "B", { providerId: "p", query: "q", unit: "u" })),
    ],
    timeRange: "1h",
    refreshInterval: 0,
  })
  const document = JSON.parse(JSON.stringify(dashboard))
  assert.deepEqual(Object.keys(document), ["schemaVersion", "id", "title", "widgets", "timeRange", "refreshInterval"])
  assert.deepEqual(
    document.widgets.map((w: { id: string; layout: unknown }) => [w.id, w.layout]),
    [
      ["a", { x: 0, y: 0, w: 6, h: 2 }],
      ["b", { x: 6, y: 0, w: 6, h: 2 }],
    ],
  )
  assert.equal("span" in document.widgets[0], false)
  assert.equal("rows" in document, false)
})

test("toJSON gives a new object each call and does not share state with the caller", () => {
  const props = { title: "T", timeRange: "1h" as const, refreshInterval: 0 as const, widgets: [stat("a", "A", { providerId: "p", query: "q", unit: "u", layout })] }
  const dashboard = new Dashboard("d", props)
  const first = dashboard.toJSON()
  first.title = "changed"
  assert.notEqual(dashboard.toJSON(), first)
  assert.equal(dashboard.toJSON().title, "T")
  assert.equal(props.widgets[0].id, "a")
})

test("toJSON does not change the rows it was given", () => {
  const rows = [row({}, stat("a", "A", { providerId: "p", query: "q", unit: "u", span: 12 }))]
  const before = JSON.stringify(rows)
  new Dashboard("d", { title: "T", timeRange: "1h", refreshInterval: 0, rows }).toJSON()
  assert.equal(JSON.stringify(rows), before)
})

test("JSON.stringify of a Dashboard gives the saved document", () => {
  const dashboard = new Dashboard("d", { title: "T", timeRange: "1h", refreshInterval: 0, widgets: [] })
  assert.equal(JSON.stringify(dashboard), JSON.stringify(dashboard.toJSON()))
})

test("a Dashboard refuses props that carry id or schemaVersion, and a bad rows source", () => {
  assert.throws(() => new Dashboard("d", { id: "x", title: "T", timeRange: "1h", refreshInterval: 0, widgets: [] } as never), /must not carry id/)
  assert.throws(
    () => new Dashboard("d", { title: "T", timeRange: "1h", refreshInterval: 0, widgets: [], rows: [] } as never),
    /rows or widgets, not both/,
  )
})

test("savedQuery puts schemaVersion and id first", () => {
  const query = savedQuery("errors", { name: "Errors", providerId: "p", kind: "metrics", query: "sum(up)" })
  assert.deepEqual(Object.keys(query), ["schemaVersion", "id", "name", "providerId", "kind", "query"])
})

test("bundle groups dashboards and saved queries into the library shape", () => {
  const dashboard = new Dashboard("d", { title: "T", timeRange: "1h", refreshInterval: 0, widgets: [] })
  const query = savedQuery("q", { name: "Q", providerId: "p", kind: "metrics", query: "sum(up)" })
  const library = bundle(dashboard, query, { schemaVersion: 1, id: "plain", title: "Plain", timeRange: "1h", refreshInterval: 0, widgets: [] })
  assert.deepEqual(Object.keys(library), ["kind", "schemaVersion", "dashboards", "savedQueries"])
  assert.equal(library.kind, "PaprikaDashboardLibrary")
  assert.deepEqual(
    library.dashboards.map((d) => d.id),
    ["d", "plain"],
  )
  assert.deepEqual(library.savedQueries, [query])
})

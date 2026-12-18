import assert from "node:assert/strict"
import { createHash } from "node:crypto"
import { readFile } from "node:fs/promises"
import test from "node:test"

const dashboard = JSON.parse(await readFile(new URL("../../deploy/shorted-observe/dashboards/shorted-platform-health.json", import.meta.url), "utf8"))
const fixtures = JSON.parse(await readFile(new URL("./fixtures/housing-dashboard-cases.json", import.meta.url), "utf8"))
const widgets = new Map(dashboard.widgets.map(widget => [widget.id, widget]))
const adminProvider = "observe-9a77cb918c46922e821aae796588ac38130c989e50e10351422b09aee486280d"
const existingIDs = [
  "stock-reads-passing", "paid-checks-passing", "web-availability-hour", "oldest-paid-check",
  "stock-serving-history", "paid-journey-history",
  "critical-jobs", "overdue-jobs", "active-jobs", "api-latency", "platform-checks",
  "needs-attention", "api-responses", "kubernetes-executions", "jobs-overview",
  "enrichment-queue", "market-data-sync", "job-working-set", "job-cpu-use",
  "retained-job-pod-outcomes", "ownership-notice-progress",
]
const tableWidgetSpec = {
  "housing-source-warnings": ["admin_housing_sources", ["source", "source_status"]],
  "housing-source-read": ["admin_housing_sources", ["source", "complete"]],
  "housing-source-generated": ["admin_housing_sources", ["source", "generated_at"]],
  "housing-catalog-coverage": ["admin_housing_coverage", ["state", "catalog_total", "observed", "section_status"]],
  "housing-catalog-freshness": ["admin_housing_coverage", ["state", "fresh", "stale", "never_observed"]],
  "housing-catalog-observed-at": ["admin_housing_coverage", ["state", "observed_at", "ttl_hours"]],
  "housing-rig-state": ["admin_housing_rigs", ["rig_id", "portal_source", "liveness", "state"]],
  "housing-rig-drain": ["admin_housing_rigs", ["rig_id", "portal_source", "last_drain_outcome"]],
  "housing-rig-dry-run": ["admin_housing_rigs", ["rig_id", "portal_source", "last_drain_dry_run"]],
  "housing-current-operation": ["admin_housing_rigs", ["rig_id", "portal_source", "in_flight_job", "in_flight_phase"]],
  "housing-last-progress": ["admin_housing_rigs", ["rig_id", "portal_source", "last_progress_at"]],
  "housing-rig-ingest": ["admin_housing_rigs", ["rig_id", "portal_source", "ingest_probe"]],
  "housing-rig-ingest-ok": ["admin_housing_rigs", ["rig_id", "portal_source", "ingest_last_ok_at"]],
  "housing-rig-section": ["admin_housing_rigs", ["rig_id", "portal_source", "section_status"]],
  "housing-portals": ["admin_housing_rigs", ["rig_id", "portal_source", "portal_state"]],
  "housing-portal-status": ["admin_housing_rigs", ["rig_id", "portal_source", "portal_status"]],
  "housing-portal-blocks": ["admin_housing_rigs", ["rig_id", "portal_source", "portal_blocked"]],
  "housing-portal-block-count": ["admin_housing_rigs", ["rig_id", "portal_source", "portal_consecutive_blocked"]],
  "housing-portal-backoff": ["admin_housing_rigs", ["rig_id", "portal_source", "portal_backoff_seconds"]],
  "housing-portal-reopen": ["admin_housing_rigs", ["rig_id", "portal_source", "portal_open_until"]],
  "housing-queue-rows": ["admin_housing_queue", ["status", "source", "count", "section_status"]],
  "housing-latest-accepted": ["admin_housing_ingest", ["evidence", "latest_accepted_receipt_at"]],
  "housing-finalizer-freshness": ["admin_housing_ingest", ["evidence", "finalize_watermark"]],
  "housing-finalizer-updated": ["admin_housing_ingest", ["evidence", "finalize_updated_at"]],
  "housing-ingest-evidence": ["admin_housing_ingest", ["evidence", "receipt_count", "applied_status"]],
  "housing-quarantine": ["admin_housing_ingest", ["evidence", "quarantine_count", "section_status"]],
}
const statWidgetValues = {
  "housing-catalog-freshest-age": "freshest_age_seconds",
  "housing-catalog-median-age": "median_age_seconds",
  "housing-catalog-oldest-age": "oldest_age_seconds",
  "housing-dispatch-open": "dispatch_open",
  "housing-dispatch-expiring": "dispatch_expiring_within_24h",
  "housing-dispatch-expiry": "dispatch_expired",
}
const tableIDs = Object.keys(tableWidgetSpec), statIDs = Object.keys(statWidgetValues)
const newIDs = [...tableIDs, ...statIDs]
const operationByWidget = Object.fromEntries(newIDs.map(id => [id, tableWidgetSpec[id]?.[0] ?? (id.startsWith("housing-catalog-") ? "admin_housing_coverage" : "admin_housing_ingest")]))
const expectedColumns = Object.fromEntries(newIDs.map(id => [id, tableWidgetSpec[id]?.[1] ?? []]))
const expectedHeight = Object.fromEntries(newIDs.map(id => [id,
  statWidgetValues[id] ? 2 : id === "housing-ingest-evidence" ? 5 : 4,
]))
const operationColumns = {
  admin_housing_sources: ["source"],
  admin_housing_coverage: ["scope", "state", "observed_at", "ttl_hours", "catalog_total", "observed", "never_observed", "fresh", "stale", "freshest_age_seconds", "median_age_seconds", "oldest_age_seconds"],
  admin_housing_rigs: [
    "rig_id", "version", "liveness", "last_heartbeat_at", "server_time", "state", "drain_enabled", "drain_hold", "drain_next_run_at", "drain_retry_at",
    "last_drain_outcome", "last_drain_exit_code", "last_drain_finished_at", "last_drain_dry_run", "last_drain_claimed", "last_drain_succeeded", "last_drain_failed", "last_drain_deferred", "last_drain_blocked", "last_drain_listings",
    "in_flight_job", "in_flight_phase", "in_flight_round", "last_progress_at", "in_flight_claimed", "in_flight_succeeded", "in_flight_failed", "in_flight_deferred", "in_flight_blocked", "in_flight_listings",
    "chrome_state", "driver_state", "portals_state", "portal_source", "portal_state", "portal_status", "portal_blocked", "portal_consecutive_blocked", "portal_backoff_seconds", "portal_open_until", "portal_updated_at", "ingest_probe", "ingest_last_ok_at", "ingest_last_error_code",
  ],
  admin_housing_queue: ["measure", "current_catalog", "status", "source", "count"],
  admin_housing_ingest: ["record_type", "window", "dispatch_open", "dispatch_expiring_within_24h", "dispatch_expired", "latest_accepted_receipt_at", "finalize_watermark", "finalize_updated_at", "receipt_source", "applied_status", "receipt_count", "quarantine_reason", "quarantine_count", "evidence"],
}
const baseColumns = ["generated_at", "complete", "section_status", "source_status"]
const metricsProvider = "observe-e4d6a906df28856e7d7be355199f5fe25986b75fa748679ce909ac9bd60b88f2"
const probeProvider = "observe-8d8ce32769e5209431f7b28a168e6b9ccaddd77faf59b58a948dc99bd67d2a58"
const postgresProvider = "observe-6817bcda7a9026199c530d233cc5af1a55088246e9d6c8ea5ff158f6a98446bd"
const appHealthProvider = "observe-53af43813bb536c78c9f23775bb20bd2cf0298aa7fe4d506f3384abef0c4dec4"
const existingProviders = {
  "stock-reads-passing": appHealthProvider, "paid-checks-passing": appHealthProvider,
  "web-availability-hour": probeProvider, "oldest-paid-check": appHealthProvider,
  "stock-serving-history": appHealthProvider, "paid-journey-history": appHealthProvider,
  "critical-jobs": adminProvider, "overdue-jobs": adminProvider, "active-jobs": adminProvider,
  "api-latency": metricsProvider, "platform-checks": probeProvider, "needs-attention": adminProvider,
  "api-responses": metricsProvider, "kubernetes-executions": metricsProvider, "jobs-overview": adminProvider,
  "enrichment-queue": postgresProvider, "market-data-sync": adminProvider, "job-working-set": metricsProvider,
  "job-cpu-use": metricsProvider, "retained-job-pod-outcomes": metricsProvider, "ownership-notice-progress": postgresProvider,
}
const existingQueryRefs = {
  "needs-attention": { id: "pr151-example-src-shorted-admin-dashboard-needs-attention" },
  "jobs-overview": { id: "pr151-example-src-shorted-admin-dashboard-jobs-overview" },
  "market-data-sync": { id: "pr151-example-src-shorted-admin-dashboard-market-data-sync", bindings: [{ parameter: "environment", source: "constant", value: "production" }] },
}
const existingWidgetHashes = {
  "stock-reads-passing": "d54a6c926bdf9b8df19066423feb4bef6103eb0b0de274776e9b4c425098202b",
  "paid-checks-passing": "9a1f50c98771d3945270e785880fa67dda0ff631b8d5f4ff1e4bb0f99ce371f6",
  "web-availability-hour": "c21f01eca97b15a77ea080938772b9ebaeb4a5ecf8a97bb3ed188fcf9bb75689",
  "oldest-paid-check": "fc48a0390b286d5f166adaad9a4a1c84b8be6e9b49fed9040b151a8853e64fb2",
  "stock-serving-history": "c324c0e07ee7a4bcf691ab4ce91bb1320e59554cd32610c9b05bc8b56efc1705",
  "paid-journey-history": "b1188ef032b0853f9416f5be1f4db945e8cce0dcba222f481b3ae4f854433588",
  "critical-jobs": "82930e88844fcd3a3ba662780b0d11c6f242ef1668addd30b565bac0fe6cf1d9",
  "overdue-jobs": "2b5c9055885b4e519455635a9d8be5fced7caaa47e5ebc834a2a5eaf27567b42",
  "active-jobs": "813c105aa484adb0101f7e0209ea0bff83db088733d253dadd925f1aa2a96ecd",
  "api-latency": "3a92838d6fdc29ef4b373d9a2526b8a4fd415f24291958a4a3de935497579961",
  "platform-checks": "295c11f887af9dd6a4d4551d56908be39484e31191dfbbd29a49cf2a8a1d0c44",
  "needs-attention": "62723636c8cff80e09ef533b4d73baab8eedb2ba8397c8b6cffc3dcff53fa22a",
  "api-responses": "829b6c9dc5c50f9af3567562b1d857acdad572f600e7f862be8c36d3465f82aa",
  "kubernetes-executions": "ad49ea4c108f1540311efef2fe704c5c004d177ab5d88da28c422f5cb731c9e1",
  "jobs-overview": "25b647f2a45a4de4d2bfd341689dfbb17872acca36b2f9bbb6639ce75a984448",
  "enrichment-queue": "2b3f2a76c81e410159de64bf331933da00269f029751043781551bbaa6756e44",
  "market-data-sync": "c61a1fe634e979cbdb8ba2c4942b94f968f843069fd838d39e7dea30b85de497",
  "job-working-set": "328d4507afef33410e6c5962e39d20a2e40fac74f7429ddef65a99616b7f9020",
  "job-cpu-use": "0c0d7b2d64cf62849cdb216e03d20c4c63de7826c443fefe11d3f77e649f2056",
  "retained-job-pod-outcomes": "eb3200370dea1893440910f3498ad0c097150f1058c33052d739a9ca357b2a2a",
  "ownership-notice-progress": "4272ab7bc374dbbb5209fc58d9b1c60f9aebbdd315edbd66766c6a51f055f3d6",
}

function query(widget) {
  return JSON.parse(widget.query)
}
function overlaps(a, b) {
  return a.x < b.x + b.w && a.x + a.w > b.x && a.y < b.y + b.h && a.y + a.h > b.y
}
function mapping(widget, column) {
  return widget.config.cellStyles?.find(style => style.column === column && style.display === "status-badge")?.mappings ?? []
}
function assertMappings(widget, column, expected) {
  assert.deepEqual(Object.fromEntries(mapping(widget, column).map(entry => [String(entry.value), entry.status])), expected)
}

test("keeps every existing widget, provider, saved query and variable while adding only fixed housing reads", () => {
  assert.deepEqual([...widgets.keys()].filter(id => existingIDs.includes(id)), existingIDs)
  assert.equal(dashboard.widgets.length, existingIDs.length + newIDs.length)
  assert.deepEqual(newIDs.map(id => widgets.get(id)?.id), newIDs)
  assert.equal(widgets.get("jobs-overview").query, '{"operation":"admin_jobs","args":{}}')
  for (const id of existingIDs) {
    assert.equal(widgets.get(id).providerId, existingProviders[id], `${id} provider`)
    assert.deepEqual(widgets.get(id).queryRef, existingQueryRefs[id], `${id} saved query`)
    assert.equal(createHash("sha256").update(JSON.stringify(widgets.get(id))).digest("hex"), existingWidgetHashes[id], `${id} must remain unchanged`)
  }
  assert.deepEqual(dashboard.variables, [{
    name: "schedule", label: "Kubernetes schedules", multi: true, allowAll: true, defaultValue: [],
    source: {
      type: "labelValues", providerId: "observe-e4d6a906df28856e7d7be355199f5fe25986b75fa748679ce909ac9bd60b88f2",
      selector: 'k8s_cronjob_active_jobs{cluster="omega",namespace="shorted-jobs"}', label: "cronjob", limit: 100,
    },
  }])
  assert.deepEqual([...new Set(newIDs.map(id => operationByWidget[id]))].sort(), [
    "admin_housing_coverage", "admin_housing_ingest", "admin_housing_queue", "admin_housing_rigs", "admin_housing_sources",
  ])
  for (const id of newIDs) {
    const widget = widgets.get(id)
    assert.equal(widget.providerId, adminProvider, id)
    assert.equal(widget.queryRef, undefined, `${id} must not invent a saved-query ID`)
    assert.equal(widget.layout.h, expectedHeight[id], `${id} measured height`)
    if (statWidgetValues[id]) {
      assert.equal(widget.type, "stat", id)
      assert.equal(widget.options.showSparkline, false, `${id} is current evidence, not snapshot history`)
      assert.deepEqual(query(widget), {
        operation: operationByWidget[id],
        projection: { value: statWidgetValues[id], time: "generated_at", labels: operationByWidget[id] === "admin_housing_coverage" ? ["scope", "state"] : ["record_type", "window", "receipt_source", "applied_status", "quarantine_reason"] },
      }, id)
      continue
    }
    assert.equal(widget.type, "plugin", id)
    assert.equal(widget.pluginId, "record-table", id)
    assert.equal(widget.dataKind, "records", id)
    assert.equal(widget.options.showTooltip, operationByWidget[id] === "admin_housing_sources", `${id} cell presentation`)
    assert.deepEqual(query(widget), { operation: operationByWidget[id] }, id)
    assert.equal(widget.config.density, "compact", id)
    assert.equal(widget.config.showSearch, false, id)
    assert.equal(widget.config.pageSize, id === "housing-ingest-evidence" ? 6 : 5, id)
    assert.ok(widget.config.columns.length <= 4, `${id} uses a purposeful narrow grouping`)
    assert.deepEqual(widget.config.columns, expectedColumns[id], id)
  }
})

test("places the complete housing section below all 21 preserved master widgets", () => {
  const masterBottom = Math.max(...existingIDs.map(id => {
    const { y, h } = widgets.get(id).layout
    return y + h
  }))
  const housingTop = Math.min(...newIDs.map(id => widgets.get(id).layout.y))
  assert.equal(masterBottom, 34, "six stock and Telesis widgets plus the original 15 retain their master placement")
  assert.ok(housingTop >= masterBottom, `housing starts at row ${housingTop}, before master content ends at row ${masterBottom}`)
})

test("uses unique IDs, bounded nonoverlapping layouts, declared variables and no new credentials", () => {
  assert.equal(new Set(dashboard.widgets.map(widget => widget.id)).size, dashboard.widgets.length)
  const declared = new Set(dashboard.variables.map(variable => variable.name))
  for (const widget of dashboard.widgets) {
    const { x, y, w, h } = widget.layout
    assert.ok(Number.isInteger(x) && x >= 0 && x + w <= 12, `${widget.id} x/w`)
    assert.ok(Number.isInteger(y) && y >= 0 && Number.isInteger(w) && w > 0 && Number.isInteger(h) && h > 0, `${widget.id} layout`)
    const constantBindings = new Set(widget.queryRef?.bindings?.filter(binding => binding.source === "constant").map(binding => binding.parameter) ?? [])
    for (const match of widget.query.matchAll(/\{\{(\w+)\}\}/g)) {
      assert.ok(declared.has(match[1]) || constantBindings.has(match[1]), `${widget.id} uses undeclared ${match[1]}`)
    }
    for (const binding of widget.queryRef?.bindings ?? []) {
      if (binding.source === "variable") assert.ok(declared.has(binding.parameter), `${widget.id} binding`)
    }
  }
  for (let left = 0; left < dashboard.widgets.length; left++) {
    for (let right = left + 1; right < dashboard.widgets.length; right++) {
      assert.equal(overlaps(dashboard.widgets[left].layout, dashboard.widgets[right].layout), false, `${dashboard.widgets[left].id} overlaps ${dashboard.widgets[right].id}`)
    }
  }
  for (const id of newIDs) {
    const encoded = JSON.stringify(widgets.get(id))
    assert.doesNotMatch(encoded, /authorization|bearer|credential|password|secret|token/i, id)
    for (const column of widgets.get(id).config?.columns ?? []) {
      assert.ok([...baseColumns, ...operationColumns[operationByWidget[id]]].includes(column), `${id} has unknown column ${column}`)
    }
  }
})

test("makes source degradation, queue semantics and receipt outcomes explicit", () => {
  const sources = widgets.get("housing-source-warnings")
  assert.match(sources.title, /source/i)
  assertMappings(sources, "source_status", { available: "ok", degraded: "warning", unconfigured: "warning", unknown: "unknown" })
  const queue = widgets.get("housing-queue-rows")
  assert.match(`${queue.title} ${queue.description}`, /queue rows/i)
  assert.match(queue.description, /never|not/i)
  assert.match(queue.description, /coverage|completion/i)
  assert.equal(queue.options?.thresholds, undefined, "empty queues are not unhealthy")
  assertMappings(queue, "status", { pending: "info", in_progress: "info", succeeded: "ok", failed: "critical", other: "unknown" })
  const receipts = widgets.get("housing-ingest-evidence")
  const receiptCopy = `${receipts.title} ${receipts.description ?? ""}`
  assert.match(receiptCopy, /persisted|accepted/i)
  assert.match(receiptCopy, /1h|one hour/i)
  assert.match(receiptCopy, /24h|24 hours/i)
  assertMappings(receipts, "applied_status", { complete: "ok", partial: "warning", blocked: "critical" })
  assert.deepEqual(receipts.config.rank, { status: "applied_status", value: "receipt_count", order: "descending", limit: 5, rail: false })
  assert.equal(receipts.config.showRowNumbers, false)
  for (const id of tableIDs.filter(id => operationByWidget[id] === "admin_housing_ingest" && !["housing-quarantine", "housing-ingest-evidence"].includes(id))) {
    assert.equal(widgets.get(id).config.rank, undefined, `${id} shows unique evidence without ranking`)
    assert.equal(widgets.get(id).options.thresholds, undefined)
  }
  assertMappings(widgets.get("housing-quarantine"), "section_status", { available: "ok", unknown: "unknown" })
  assert.deepEqual(widgets.get("housing-quarantine").config.rank, { status: "section_status", value: "quarantine_count", order: "descending", limit: 2, rail: false })
  assert.equal(widgets.get("housing-quarantine").config.showRowNumbers, false)
})

test("ranks blocked and partial receipts before higher-count complete rows without losing true zero", () => {
  const widget = widgets.get("housing-ingest-evidence")
  const statuses = Object.fromEntries(mapping(widget, "applied_status").map(entry => [entry.value, entry.status]))
  const severity = { critical: 3, warning: 2, ok: 1 }
  const rows = fixtures.cases.flatMap(entry => entry.widgets["housing-ingest-evidence"] ?? [])
    .filter(row => row.record_type === "receipt" && row.receipt_source !== null && row.receipt_source !== undefined)
  assert.equal(rows.length, 5)
  assert.equal(new Set(rows.map(row => row.evidence)).size, 5)
  const ranked = [...rows].sort((left, right) => severity[statuses[right.applied_status]] - severity[statuses[left.applied_status]] || right.receipt_count - left.receipt_count)
  assert.equal(ranked[0].applied_status, "blocked")
  assert.equal(ranked[1].applied_status, "partial")
  assert.equal(statuses.blocked, "critical")
  assert.equal(statuses.partial, "warning")
  assert.equal(statuses.complete, "ok")
  assert.ok(ranked.slice(0, widget.config.rank.limit).some(row => row.receipt_count === 0), "true zero remains in the bounded outcome rank")
})

test("uses canonical drain, rig freshness and portal states with deliberate severity", () => {
  const drain = widgets.get("housing-rig-drain")
  assert.deepEqual(Object.fromEntries(mapping(drain, "last_drain_outcome").map(entry => [entry.value, entry.status])), {
    queue_empty: "ok", budget: "ok", no_progress: "warning", max_rounds: "warning", lock_held: "warning",
    cancelled: "unknown", stopped: "unknown", preflight_failed: "critical", hung: "critical", internal_error: "critical", unknown: "unknown",
  })
  assert.deepEqual(drain.config.rank, { status: "last_drain_outcome", order: "descending", rail: false })
  assert.equal(drain.config.rank.limit, undefined, "every drain outcome remains visible")
  assert.equal(drain.config.showRowNumbers, false)
  assertMappings(widgets.get("housing-rig-state"), "liveness", { online: "ok", stale: "warning", offline: "critical", unknown: "unknown" })
  const portals = widgets.get("housing-portal-status")
  assertMappings(portals, "portal_status", {
    blocked: "critical", closed: "ok", open_without_deadline: "warning", unknown_clock: "unknown", cooldown_over_probing_next: "warning",
  })
  const rows = fixtures.cases.flatMap(entry => entry.widgets["housing-portals"] ?? [])
  for (const status of ["blocked", "closed", "open_without_deadline", "unknown_clock", "cooldown_over_probing_next"]) {
    assert.ok(rows.some(row => row.portal_status === status), `missing portal boundary ${status}`)
  }
  const rigRows = fixtures.cases.flatMap(entry => entry.widgets["housing-rig-state"] ?? [])
  assert.ok(rigRows.some(row => row.liveness === "stale" && row.rig_id === "rig-clock"))
})

test("preserves unique source rows and real multi-portal rig evidence", () => {
  const active = fixtures.cases.find(entry => entry.id === "active")
  for (const id of tableIDs.filter(id => operationByWidget[id] === "admin_housing_rigs")) {
    assert.ok(expectedColumns[id].includes("portal_source"), `${id} must identify rig×portal rows`)
    const rows = active.widgets[id]?.filter(row => row.rig_id === "rig-active") ?? []
    assert.deepEqual(rows.map(row => row.portal_source), ["rea", "domain"], `${id} keeps both active portals`)
  }
  for (const id of ["housing-source-read", "housing-source-generated", ...tableIDs.filter(id => operationByWidget[id] === "admin_housing_ingest")]) {
    for (const entry of fixtures.cases) {
      const rows = entry.widgets[id] ?? []
      const keys = rows.map(row => JSON.stringify(expectedColumns[id].map(column => row[column] ?? null)))
      assert.equal(new Set(keys).size, keys.length, `${entry.id} ${id} has an indistinguishable duplicate`)
    }
  }
})

test("synthetic fixtures cover degraded boundaries with exact expected widget evidence", () => {
  assert.equal(fixtures.synthetic, true)
  assert.equal(fixtures.liveHealth, false)
  assert.deepEqual(fixtures.cases.map(entry => entry.id), ["fresh", "stale", "active", "failed", "expired", "partial", "unknown", "true-zero", "null"])
  const coveredWidgets = new Set()
  for (const entry of fixtures.cases) {
    assert.ok(entry.description && entry.description.length > 10, entry.id)
    for (const [id, rows] of Object.entries(entry.widgets)) {
      coveredWidgets.add(id)
      assert.ok(newIDs.includes(id), `${entry.id} unknown widget ${id}`)
      const allowed = new Set([...baseColumns, ...operationColumns[operationByWidget[id]]])
      assert.ok(Array.isArray(rows) && rows.length > 0, `${entry.id} ${id} rows`)
      for (const row of rows) {
        for (const column of baseColumns) assert.ok(Object.hasOwn(row, column), `${entry.id} ${id} lacks ${column}`)
        for (const column of Object.keys(row)) assert.ok(allowed.has(column), `${entry.id} ${id} unknown field ${column}`)
        if (id === "housing-queue-rows" && row.section_status === "available") {
          assert.equal(row.measure, "queue_rows")
          assert.equal(row.current_catalog, false)
        }
        if (id === "housing-catalog-coverage" && row.section_status === "available") {
          assert.equal(row.catalog_total, row.observed + row.never_observed, `${entry.id} catalog accounting`)
          assert.equal(row.observed, row.fresh + row.stale, `${entry.id} freshness accounting`)
        }
      }
    }
    assert.ok(entry.expected.length > 0, `${entry.id} expectations`)
    for (const expectation of entry.expected) {
      const rows = entry.widgets[expectation.widget]
      assert.ok(rows, `${entry.id} expectation targets missing ${expectation.widget}`)
      const row = rows.find(candidate => Object.entries(expectation.match).every(([key, value]) => candidate[key] === value))
      assert.ok(row, `${entry.id} expectation row ${JSON.stringify(expectation.match)}`)
      for (const [column, value] of Object.entries(expectation.values)) {
        const displayed = statWidgetValues[expectation.widget] ? [statWidgetValues[expectation.widget]] : widgets.get(expectation.widget)?.config.columns
        assert.ok(displayed?.includes(column), `${entry.id} expects hidden ${column}`)
        assert.deepEqual(row[column], value, `${entry.id} ${expectation.widget} ${column}`)
      }
    }
  }
  assert.deepEqual([...coveredWidgets].sort(), [...newIDs].sort())
  const zero = fixtures.cases.find(entry => entry.id === "true-zero")
  assert.equal(zero.widgets["housing-queue-rows"][0].count, 0)
  const unknown = fixtures.cases.find(entry => entry.id === "unknown")
  assert.equal(unknown.widgets["housing-catalog-coverage"][0].observed, null)
  assert.equal(unknown.widgets["housing-catalog-coverage"][0].section_status, "unknown")
})

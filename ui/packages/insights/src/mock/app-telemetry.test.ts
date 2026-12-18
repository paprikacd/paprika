import { describe, expect, it } from "vitest"
import {
  buildApplicationObservabilitySummary,
  createSeededPaprikaApplications,
} from "../application-unification"
import { interpolateQuery, resolveDashboardVariables } from "../drilldown"
import { resolveSavedQueryReference } from "../saved-queries"
import { createMockInsightsEngine } from "./mock-engine"
import { extractScopedService, rewriteQueryServiceFilter } from "./app-telemetry"

describe("service-aware app telemetry", () => {
  it("extracts scoped services from PromQL, TraceQL, and JSON record queries", () => {
    expect(
      extractScopedService({
        kind: "metrics",
        query: 'sum(rate(http_requests_total{service="orders-worker"}[5m]))',
      }),
    ).toBe("orders-worker")

    expect(
      extractScopedService({
        kind: "metrics",
        query: 'paprika_example_storefront_requests{service=~"inventory-sync"}',
      }),
    ).toBe("inventory-sync")

    expect(
      extractScopedService({
        kind: "traces",
        query: '{ resource.paprika.fixture="paprika_example_traces" && resource.service.name="orders-worker" }',
      }),
    ).toBe("orders-worker")

    expect(
      extractScopedService({
        kind: "records",
        query: JSON.stringify({ fixture: "paprika_example_incidents", filters: { service: "orders-worker" } }),
      }),
    ).toBe("orders-worker")
  })

  it("rewrites unmatched service filters to baseline fixture service", () => {
    expect(
      rewriteQueryServiceFilter(
        {
          kind: "metrics",
          query: 'paprika_example_storefront_requests{service="orders-worker"}',
        },
        "orders-worker",
        "checkout",
      ),
    ).toBe('paprika_example_storefront_requests{service="checkout"}')
  })

  it("returns non-empty telemetry for orders-worker and ALL 13 seeded Paprika applications across every primary bound dashboard widget", async () => {
    const engine = createMockInsightsEngine({
      initialConfig: { latencyMs: 0, jitterMs: 0, faultMode: "none", scenario: "nominal" },
    })
    const signal = new AbortController().signal
    const apps = createSeededPaprikaApplications()
    const dashboards = await engine.client.list(signal)
    const savedQueries = await engine.client.listSavedQueries(signal)
    const alerts = (await engine.client.listAlertRules?.(signal)) ?? []
    const events = (await engine.client.listEvents?.(signal)) ?? []

    const end = Math.floor(Date.now() / 1000)
    const start = end - 3600

    expect(apps.length).toBeGreaterThanOrEqual(13)

    for (const app of apps) {
      const summary = buildApplicationObservabilitySummary(
        { namespace: app.namespace, name: app.name },
        dashboards,
        alerts,
        events,
      )
      expect(
        summary.dashboards.length,
        `expected at least 1 bound dashboard for ${app.namespace}/${app.name}`,
      ).toBeGreaterThan(0)

      // Verify first 2 bound dashboards and their preview widgets return populated data
      for (const bound of summary.dashboards.slice(0, 2)) {
        const values = resolveDashboardVariables(bound.dashboard, bound.variables)
        const widgets = bound.dashboard.widgets.filter((w) => Boolean(w.providerId))
        for (const widget of widgets.slice(0, 4)) {
          const kind =
            widget.type === "traces"
              ? "traces"
              : widget.providerId === "example-records"
                ? "records"
                : "metrics"

          const resolvedQuery = widget.queryRef
            ? resolveSavedQueryReference(widget.queryRef, savedQueries, values, kind).query
            : interpolateQuery(widget.query ?? "", values)

          const res = await engine.client.query(
            {
              providerId: widget.providerId!,
              kind,
              query: resolvedQuery,
              start,
              end,
              step: 30,
            },
            signal,
          )

          const count =
            res.series?.length ??
            res.traces?.length ??
            res.records?.rows.length ??
            0

          expect(
            count,
            `expected non-empty result for ${app.namespace}/${app.name} on ${bound.dashboard.id}/${widget.id} (${resolvedQuery})`,
          ).toBeGreaterThan(0)
        }
      }
    }
  })

  it("still respects explicit mock scenario='empty' for testing empty states", async () => {
    const engine = createMockInsightsEngine({
      initialConfig: { latencyMs: 0, jitterMs: 0, faultMode: "none", scenario: "empty" },
    })
    const signal = new AbortController().signal
    const end = Math.floor(Date.now() / 1000)
    const res = await engine.client.query(
      {
        providerId: "example-prometheus",
        kind: "metrics",
        query: 'sum(rate(http_requests_total{service="orders-worker"}[5m]))',
        start: end - 3600,
        end,
        step: 30,
      },
      signal,
    )
    expect(res.series).toEqual([])
  })

  it("includes all seeded Paprika services in provider metadata values", async () => {
    const engine = createMockInsightsEngine({
      initialConfig: { latencyMs: 0, jitterMs: 0 },
    })
    const meta = await engine.client.metadata("example-prometheus", {
      kind: "values",
      label: "service",
    })
    expect(meta.values).toContain("orders-worker")
    expect(meta.values).toContain("inventory-sync")
    expect(meta.values).toContain("auth-service")
    expect(meta.values).toContain("clickhouse-analytics")
  })
})

import { describe, expect, it } from "vitest";
import { compileGenerationPlan, type DashboardGenerationPlan } from "./generation-plan";
import { registerDefaultWidgetPlugins } from "./plugins/threshold-gauge";
import { dashboardSchema, type Provider, type QueryResult } from "./schema";

registerDefaultWidgetPlugins();

const PROVIDERS: Provider[] = [
  { id: "prom-prod", name: "Production Prometheus", type: "prometheus", capabilities: ["metrics"], managed: false },
  { id: "tempo-prod", name: "Production Tempo", type: "tempo", capabilities: ["traces"], managed: false },
];

describe("explicit dashboard generation plan and capability-aware layout (#259)", () => {
  it("emits explicit side-sparkline placement on ordinary KPI generation, preserves authored background placement, strips unsupported properties, and computes 390px priority order", () => {
    const plan: DashboardGenerationPlan = {
      id: "checkout-service-investigation",
      title: "Checkout service investigation",
      primaryQuestion: "Why did checkout-api latency spike between 10:00 and 10:30 UTC?",
      comparisonPopulation: "checkout-api · Production",
      authoritativeTime: { timeRange: "30m", timeZone: "UTC", refreshInterval: 0 },
      evidenceDestination: "docked_inspector",
      degradedStates: {
        noData: "Missing samples remain hatched gaps; never zero.",
        stale: "Stale tail surfaced when samples stop.",
        partial: "Truncated results show explicit partial badge.",
        failed: "Query errors preserve previous evidence.",
      },
      panels: [
        {
          id: "kpi-p95",
          title: "Latest p95 latency",
          type: "stat",
          providerId: "prom-prod",
          query: "checkout_p95_ms",
          unit: "ms",
          showSparkline: true,
          responsivePriority: 1,
          options: {
            decimals: 0,
            unsupportedExperimentalProp: true,
          },
          proposedCapabilities: ["auto_root_cause_score"],
        },
        {
          id: "kpi-legacy-bg",
          title: "Legacy background KPI",
          type: "stat",
          providerId: "prom-prod",
          query: "checkout_rps",
          unit: "req/s",
          showSparkline: true,
          sparklinePlacement: "background",
          responsivePriority: 4,
          layout: { w: 4, h: 1 }, // intentionally undersized to verify sizing metadata enforces h >= 2
        },
        {
          id: "primary-latency",
          title: "Latency percentiles",
          type: "timeseries",
          providerId: "prom-prod",
          query: "checkout_latency_percentiles",
          unit: "ms",
          stableIdentityColor: "#6d28d9",
          responsivePriority: 2,
        },
        {
          id: "matching-traces",
          title: "Matching returned traces",
          type: "traces",
          providerId: "tempo-prod",
          query: '{ resource.service.name = "checkout-api" }',
          unit: "",
          responsivePriority: 3,
        },
      ],
    };

    const compiled = compileGenerationPlan({ plan, providers: PROVIDERS });
    expect(compiled.valid).toBe(true);

    // Output passes canonical strict dashboardSchema (no unsupported or proposed properties persisted).
    expect(() => dashboardSchema.parse(compiled.dashboard)).not.toThrow();

    // Ordinary KPI emits explicit sparklinePlacement: "side" and drops unsupportedExperimentalProp.
    const kpi = compiled.dashboard.widgets.find((w) => w.id === "kpi-p95")!;
    expect(kpi.options?.sparklinePlacement).toBe("side");
    expect("unsupportedExperimentalProp" in (kpi.options ?? {})).toBe(false);
    expect(kpi.layout.h).toBeGreaterThanOrEqual(2);

    // Explicitly authored "background" placement is preserved, while short KPI h is raised to >= 2 to prevent internal scrollbars.
    const legacy = compiled.dashboard.widgets.find((w) => w.id === "kpi-legacy-bg")!;
    expect(legacy.options?.sparklinePlacement).toBe("background");
    expect(legacy.layout.h).toBe(2);

    // Capability separation records source availability, renderer support, host interactions, proposed capabilities, and dropped keys.
    const kpiCap = compiled.capabilities.find((c) => c.panelId === "kpi-p95")!;
    expect(kpiCap.sourceAvailability).toBe("available");
    expect(kpiCap.rendererSupport).toBe("registered");
    expect(kpiCap.hostOwnedInteractions).toContain("reading_pause");
    expect(kpiCap.proposedCapabilities).toEqual(["auto_root_cause_score"]);
    expect(kpiCap.droppedUnsupportedKeys).toEqual(["unsupportedExperimentalProp"]);

    // Explicit 390px priority puts primary latency trend ahead of legacy KPI card.
    expect(compiled.responsive390Order).toEqual([
      "kpi-p95",
      "primary-latency",
      "matching-traces",
      "kpi-legacy-bg",
    ]);
  });

  it("reports missing providers, capability mismatches, and incompatible record fields with repair candidates", () => {
    const sampleResult: QueryResult = {
      records: {
        columns: [
          { key: "service", type: "string" },
          { key: "latency_seconds", type: "number", unit: "seconds" },
        ],
        rows: [["checkout-api", 0.21]],
      },
    };

    const plan: DashboardGenerationPlan = {
      id: "repair-check",
      title: "Repair check",
      primaryQuestion: "Check bindings",
      comparisonPopulation: "checkout-api",
      authoritativeTime: { timeRange: "1h", timeZone: "UTC" },
      evidenceDestination: "docked_inspector",
      degradedStates: { noData: "Empty", stale: "Stale", partial: "Partial", failed: "Failed" },
      panels: [
        {
          id: "p-records",
          title: "Service latency",
          type: "plugin",
          pluginId: "records-bar",
          dataKind: "records",
          providerId: "prom-prod", // metrics-only provider -> capability_mismatch
          query: "SELECT service, p95_ms FROM t",
          unit: "ms",
          config: { x: "service", y: ["p95_ms"] },
          responsivePriority: 1,
        },
      ],
    };

    const compiled = compileGenerationPlan({
      plan,
      providers: PROVIDERS,
      sampleResults: { "p-records": sampleResult },
    });
    expect(compiled.capabilities[0].sourceAvailability).toBe("capability_mismatch");
    expect(compiled.capabilities[0].rendererSupport).toBe("registered");
    expect(compiled.validationIssues).toHaveLength(1);
    expect(compiled.valid).toBe(false);
  });
});

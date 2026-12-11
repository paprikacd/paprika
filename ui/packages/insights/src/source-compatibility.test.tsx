// @vitest-environment jsdom
import { afterEach, describe, expect, it, vi } from "vitest";
import { cleanup, fireEvent, render, screen, within } from "@testing-library/react";
import {
  buildPanelHandoff,
  buildSourceCompatibilityReport,
} from "./source-compatibility";
import { SourceCompatibilityWorkbench } from "./source-compatibility-workbench";
import type { QueryResult, SavedQuery } from "./schema";
import { registerDefaultWidgetPlugins } from "./plugins/threshold-gauge";

registerDefaultWidgetPlugins();

afterEach(cleanup);

const T0 = Date.UTC(2026, 10, 11, 10, 0, 0);

/** Exact F04 fixture (docs/design/feature-catalogue/fixtures/f04.json / #220). */
const F04_RESULT: QueryResult = {
  series: [
    {
      name: "http_server_request_duration_seconds_bucket",
      labels: { __name__: "http_server_request_duration_seconds_bucket", le: "0.005", method: "GET", status: "200" },
      points: [{ timestamp: T0, value: 12 }],
    },
    {
      name: "http_server_request_duration_seconds_bucket",
      labels: { __name__: "http_server_request_duration_seconds_bucket", le: "0.010", method: "GET", status: "200" },
      points: [{ timestamp: T0, value: 27 }],
    },
    {
      name: "http_server_request_duration_seconds_bucket",
      labels: { __name__: "http_server_request_duration_seconds_bucket", le: "0.025", method: "GET", status: "200" },
      points: [{ timestamp: T0, value: 45 }],
    },
    {
      name: "http_server_request_duration_seconds_bucket",
      labels: { __name__: "http_server_request_duration_seconds_bucket", le: "0.050", method: "GET", status: "200" },
      points: [{ timestamp: T0, value: 63 }],
    },
  ],
  truncated: true,
};

const F04_QUERY: SavedQuery = {
  schemaVersion: 1,
  id: "q-http-duration",
  name: "Checkout request duration buckets",
  providerId: "prom-prod",
  kind: "metrics",
  query: 'http_server_request_duration_seconds_bucket{service="checkout-api",region="eu-west-1"}',
};

describe("source & visualization compatibility (#220 / F04)", () => {
  it("labels 128 inspected series as bounded sample with unknown global cardinality, inspects le string upper bound, and requires derived query for p95 latency", () => {
    const report = buildSourceCompatibilityReport({
      providerId: "prom-prod",
      providerKind: "Prometheus",
      dataKind: "metrics",
      query: F04_QUERY.query,
      result: F04_RESULT,
      metricInfo: {
        metric: "http_server_request_duration_seconds_bucket",
        type: "histogram",
        unit: "seconds",
        help: "Duration of HTTP requests.",
      },
      inspectedSeriesOverride: 128,
    });

    expect(report.inspectedSeries).toBe(128);
    expect(report.inspectionScope).toBe("bounded sample");
    expect(report.globalCardinality).toBe("unknown");
    expect(report.representation).toBe("Cumulative histogram buckets");
    expect(report.representationProvenance).toBe("provider_fact");
    expect(report.sourceUnit).toBe("seconds");
    expect(report.sourceUnitProvenance).toBe("provider_fact");

    // le is preserved as string with explicit parsing requirement.
    const leField = report.fields.find((f) => f.name === "le")!;
    expect(leField.sourceType).toBe("string");
    expect(leField.grainRole).toBe("bucket_upper_bound");
    expect(leField.requiresExplicitParsing).toBe(true);

    // p95 latency explicitly requires a real derived histogram_quantile query, NOT a field rename!
    const p95 = report.compatibility.find((c) => c.id === "timeseries-p95")!;
    expect(p95.status).toBe("needs_derived_query");
    expect(p95.derivedQueryHint).toContain("histogram_quantile(0.95");

    // Incompatible data kind views (e.g. records-bar, traces) explain mismatch reasons.
    const tracesView = report.compatibility.find((c) => c.id === "traces")!;
    expect(tracesView.status).toBe("unavailable");
    expect(tracesView.reasons[0]).toMatch(/Requires traces data; current source returned metrics/i);

    // Panel handoff builds canonical query with derived histogram_quantile without saving a dashboard.
    const handoff = buildPanelHandoff(F04_QUERY, p95, report.sourceUnit);
    expect(handoff.query.query).toContain("histogram_quantile(0.95");
    expect(handoff.widgetType).toBe("timeseries");
    expect(handoff.unit).toBe("s");
  });

  it("renders workbench with bounded-sample disclosure, keyboard field inspection, and panel handoff without silently saving", () => {
    const report = buildSourceCompatibilityReport({
      providerId: "prom-prod",
      providerKind: "Prometheus",
      dataKind: "metrics",
      query: F04_QUERY.query,
      result: F04_RESULT,
      metricInfo: {
        metric: "http_server_request_duration_seconds_bucket",
        type: "histogram",
        unit: "seconds",
      },
      inspectedSeriesOverride: 128,
    });
    const onUseInPanel = vi.fn();

    const { container } = render(
      <SourceCompatibilityWorkbench
        report={report}
        query={F04_QUERY}
        onUseInPanel={onUseInPanel}
      />,
    );

    expect(screen.getByText(/Sample observations \(128 series · bounded sample\)/i)).toBeTruthy();
    expect(screen.getByText("Global cardinality: Unknown")).toBeTruthy();

    // Selecting 'le' inspects its string type & upper-bound meaning.
    fireEvent.click(screen.getByRole("button", { name: "le" }));
    const fieldInspector = container.querySelector('[data-selected-field-inspector="le"]')!;
    expect(within(fieldInspector as HTMLElement).getByText("string")).toBeTruthy();
    expect(within(fieldInspector as HTMLElement).getByText(/requires explicit parsing/i)).toBeTruthy();

    // Clicking "Use derived query in panel" hands off derived histogram_quantile query cleanly.
    const p95Card = container.querySelector('[data-compat-view="timeseries-p95"]')!;
    fireEvent.click(within(p95Card as HTMLElement).getByRole("button", { name: /Use derived query in panel/i }));
    expect(onUseInPanel).toHaveBeenCalledWith(
      expect.objectContaining({
        widgetType: "timeseries",
        query: expect.objectContaining({
          query: expect.stringContaining("histogram_quantile(0.95"),
        }),
      }),
    );
  });
});

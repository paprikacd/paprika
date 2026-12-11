// @vitest-environment jsdom
import { afterEach, describe, expect, it } from "vitest";
import { cleanup, fireEvent, render, screen, within } from "@testing-library/react";
import {
  buildEvidenceCoverageMatrix,
  classifyIntervalCoverage,
  coverageAtTimestamp,
  formatSamplingCoverageSummary,
  type EvidenceCoverageMatrix,
} from "./evidence-coverage";
import { EvidenceCoverageView } from "./evidence-coverage-view";

afterEach(cleanup);

const MIN = 60_000;
const T_0941 = Date.UTC(2026, 10, 11, 9, 41, 0);
const T_0947 = Date.UTC(2026, 10, 11, 9, 47, 0);
const T_0950 = Date.UTC(2026, 10, 11, 9, 50, 0);
const T_0953 = Date.UTC(2026, 10, 11, 9, 53, 0);

/** Exact F03 fixture (docs/design/feature-catalogue/fixtures/f03.json / #216). */
function buildF03Matrix(serviceOverride = "checkout-api"): EvidenceCoverageMatrix {
  return buildEvidenceCoverageMatrix({
    scope: {
      service: serviceOverride,
      environment: "production",
      region: "eu-west-1",
      route: "/checkout",
    },
    windowStartMs: T_0941,
    windowEndMs: T_0953,
    binMs: MIN,
    tracks: [
      {
        id: "checkout-metrics",
        service: serviceOverride,
        signal: "metrics",
        providerId: "prom-prod",
        query: `rate(http_requests_total{service="${serviceOverride}",route="/checkout"}[1m])`,
        expectation: { kind: "expected_bins", binSeconds: 60, expectedBins: 12 },
        receivedIntervals: [{ startMs: T_0941, endMs: T_0953 }],
      },
      {
        id: "checkout-trace",
        service: serviceOverride,
        signal: "trace",
        providerId: "tempo-prod",
        query: `{resource.service.name="${serviceOverride}"}`,
        expectation: { kind: "none" },
        sampling: { configuredPercent: 10, basis: "configured", collectionCoverage: "unknown" },
      },
      {
        id: "payment-heartbeat-log",
        service: "payment-svc",
        signal: "heartbeat-log",
        providerId: "loki-prod",
        query: 'service="payment-svc" AND signal="heartbeat-log"',
        expectation: { kind: "expected_heartbeat", binSeconds: 60 },
        receivedIntervals: [
          { startMs: T_0941, endMs: T_0947 },
          { startMs: T_0950, endMs: T_0953 },
        ],
        absentIntervals: [{ startMs: T_0947, endMs: T_0950 }],
      },
      {
        id: "payment-event-log",
        service: "payment-svc",
        signal: "ordinary-log",
        providerId: "loki-prod",
        query: 'service="payment-svc" AND level="error"',
        // Ordinary logs have no periodic heartbeat expectation; quiet intervals stay no_data, never missing_expected.
        expectation: { kind: "event_driven" },
        absentIntervals: [{ startMs: T_0941, endMs: T_0953 }],
      },
      {
        id: "bank-gateway-request",
        service: "bank-gateway",
        signal: "request",
        instrumentation: "uninstrumented",
        expectation: { kind: "none" },
      },
    ],
    conclusions: [
      {
        id: "c-observed",
        kind: "observed",
        text: "Heartbeat-log not received from payment-svc for [09:47, 09:50).",
        trackId: "payment-heartbeat-log",
        highlightStartMs: T_0947,
        highlightEndMs: T_0950,
      },
      {
        id: "c-candidate",
        kind: "candidate_explanation",
        text: "A lapse in heartbeat emission from payment-svc during the interval.",
        trackId: "payment-heartbeat-log",
        highlightStartMs: T_0947,
        highlightEndMs: T_0950,
      },
      {
        id: "c-missing",
        kind: "missing_evidence",
        text: "Service-internal confirmation of heartbeat emission for payment-svc within [09:47, 09:50).",
        trackId: "payment-heartbeat-log",
        highlightStartMs: T_0947,
        highlightEndMs: T_0950,
      },
    ],
  });
}

describe("evidence coverage contract (#216 / F03)", () => {
  it("models the exact F03 fixture: 12 metric bins, [09:47,09:50) heartbeat gap only, 10% sampling != coverage, ordinary log silence != outage", () => {
    const matrix = buildF03Matrix();
    expect(matrix.bins).toHaveLength(12);

    const metrics = matrix.tracks.find((t) => t.id === "checkout-metrics")!;
    expect(metrics.expectedBins).toBe(12);
    expect(metrics.receivedBins).toBe(12);
    expect(metrics.missingExpectedIntervals).toEqual([]);

    // Only the heartbeat-log track has a missing_expected gap [09:47, 09:50).
    const heartbeat = matrix.tracks.find((t) => t.id === "payment-heartbeat-log")!;
    expect(heartbeat.missingExpectedIntervals).toEqual([
      {
        startMs: T_0947,
        endMs: T_0950,
        state: "missing_expected",
        detail: "Missing expected heartbeat-log",
      },
    ]);
    expect(heartbeat.receivedBins).toBe(9);
    expect(heartbeat.expectedBins).toBe(12);

    // Ordinary event-driven logs with zero records produce no_data, NEVER missing_expected.
    const ordinary = matrix.tracks.find((t) => t.id === "payment-event-log")!;
    expect(ordinary.missingExpectedIntervals).toEqual([]);
    expect(ordinary.cells.every((c) => c.state === "no_data")).toBe(true);

    // 10% trace sampling policy never claims measured 10% collection coverage.
    const traces = matrix.tracks.find((t) => t.id === "checkout-trace")!;
    expect(traces.cells.every((c) => c.state === "sampled")).toBe(true);
    expect(formatSamplingCoverageSummary(traces.sampling!)).toEqual({
      policyText: "10%",
      coverageText: "Unknown",
    });

    // External bank-gateway stays uninstrumented.
    const bank = matrix.tracks.find((t) => t.id === "bank-gateway-request")!;
    expect(bank.cells.every((c) => c.state === "uninstrumented")).toBe(true);

    // coverageAtTimestamp exposes the exact heartbeat gap at 09:47:00.485 (consumed by #217).
    const atTimeout = coverageAtTimestamp(matrix, "payment-svc", "heartbeat-log", T_0947 + 485);
    expect(atTimeout?.state).toBe("missing_expected");
    expect(atTimeout?.interval?.startMs).toBe(T_0947);
    expect(atTimeout?.interval?.endMs).toBe(T_0950);
  });

  it("keeps no-data, failed-query, zero-valued, partial, stale, and missing-expected states strictly distinct", () => {
    expect(classifyIntervalCoverage({ expectation: "event_driven", observedCount: 0 })).toBe("no_data");
    expect(classifyIntervalCoverage({ expectation: "expected_bins", observedCount: 0 })).toBe("missing_expected");
    expect(classifyIntervalCoverage({ expectation: "expected_bins", observedCount: 1, observedZero: true })).toBe("zero_valued");
    expect(classifyIntervalCoverage({ expectation: "expected_bins", observedCount: 0, queryFailed: true })).toBe("failed");
    expect(classifyIntervalCoverage({ expectation: "expected_bins", observedCount: 1, truncated: true })).toBe("partial");
    expect(classifyIntervalCoverage({ expectation: "expected_bins", observedCount: 0, stale: true })).toBe("stale");
  });
});

describe("EvidenceCoverageView component (#216 / F03)", () => {
  it("renders matrix, highlights interval on selection/conclusion without moving matrix, separates 10% sampling from unknown coverage, provides exact table, and clears selection on scope change", () => {
    const matrix = buildF03Matrix("checkout-api");
    const { container, rerender } = render(<EvidenceCoverageView matrix={matrix} />);

    expect(screen.getByText("checkout-api / production / eu-west-1 / /checkout")).toBeTruthy();
    expect(screen.getByText("[09:41, 09:53) UTC")).toBeTruthy();
    expect(screen.getByText("12/12 expected 1-minute bins")).toBeTruthy();

    // Sampling policy (10%) and Collection coverage (Unknown) are rendered separately.
    const traceSection = container.querySelector("[data-trace-sampling-section]")!;
    const dts = Array.from(traceSection.querySelectorAll("dt")).map((el) => el.textContent);
    const dds = Array.from(traceSection.querySelectorAll("dd")).map((el) => el.textContent);
    expect(dts).toEqual(["Sampling policy", "Collection coverage"]);
    expect(dds).toEqual(["10%", "Unknown"]);

    // Click heartbeat gap cell at 09:47 (bin index 6) and inspect provenance.
    const gapCell = container.querySelector('[data-coverage-cell="payment-heartbeat-log:6"]') as HTMLButtonElement;
    fireEvent.click(gapCell);

    const inspector = screen.getByRole("region", { name: "Selected source provenance inspector" });
    expect(within(inspector).getByText("[09:47, 09:50) UTC")).toBeTruthy();
    expect(within(inspector).getByText("payment-svc")).toBeTruthy();
    expect(within(inspector).getByText("heartbeat-log")).toBeTruthy();
    expect(within(inspector).getByText('service="payment-svc" AND signal="heartbeat-log"')).toBeTruthy();

    // All three bins [09:47, 09:48, 09:49] in the gap are highlighted together.
    for (const idx of [6, 7, 8]) {
      const btn = container.querySelector(`[data-coverage-cell="payment-heartbeat-log:${idx}"]`);
      expect(btn).toHaveAttribute("data-interval-highlighted", "true");
    }

    // Keyboard arrow navigation moves focus across grid cells.
    gapCell.focus();
    fireEvent.keyDown(gapCell, { key: "ArrowRight" });
    const nextCell = container.querySelector('[data-coverage-cell="payment-heartbeat-log:7"]');
    expect(document.activeElement).toBe(nextCell);

    // Switch to non-color-only Exact table mode.
    fireEvent.click(screen.getByRole("button", { name: "Exact table" }));
    const exactTable = screen.getByRole("table", { name: "Exact evidence coverage table" });
    expect(within(exactTable).getByText("[09:47, 09:50)")).toBeTruthy();
    expect(within(exactTable).getByText(/Sampling policy: 10% · Collection coverage: Unknown/)).toBeTruthy();

    // Changing scope invalidates transient selection cleanly.
    rerender(<EvidenceCoverageView matrix={buildF03Matrix("orders-api")} />);
    expect(screen.getByText(/Select a cell in the matrix or an evidence item/i)).toBeTruthy();
  });
});

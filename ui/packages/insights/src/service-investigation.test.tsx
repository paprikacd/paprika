import { describe, expect, it, vi } from "vitest";
import { fireEvent, render, screen, within } from "@testing-library/react";
import {
  SERVICE_INVESTIGATION_MOBILE_ORDER,
  buildServiceInvestigationModel,
  createStudy05ServiceInvestigationFixture,
} from "./service-investigation-data";
import { ServiceInvestigationView } from "./service-investigation-view";

describe("ServiceInvestigationView (#260 Studies 05/06/08)", () => {
  it("separates Latest (10:30 UTC) from Selected (10:18 UTC) and keeps metric vs trace coverage distinct", () => {
    const fixture = createStudy05ServiceInvestigationFixture();
    const model = buildServiceInvestigationModel(fixture);

    expect(model.metricCoverage.expectedCount).toBe(31);
    expect(model.metricCoverage.observedCount).toBe(28);
    expect(model.metricCoverage.missingCount).toBe(3);
    expect(model.metricCoverage.label).toBe("Metric samples 28/31");
    expect(model.traceCoverageLabel).toBe("Partial result · 3 returned · total unknown");
    // Missing gap splits every series into 2 disjoint observed segments (no line bridged across 10:22–10:24)
    expect(model.segments.p50).toHaveLength(2);
    expect(model.segments.p95).toHaveLength(2);
    expect(model.segments.p99).toHaveLength(2);
    expect(model.segments.requests).toHaveLength(2);
    expect(model.segments.errorRatio).toHaveLength(2);

    render(<ServiceInvestigationView input={fixture} theme="light" />);

    expect(screen.getByTestId("latest-timestamp")).toHaveTextContent("Latest · 10:30 UTC");
    expect(screen.getByTestId("latest-p95")).toHaveTextContent("197 ms");
    expect(screen.getByTestId("latest-requests")).toHaveTextContent("1.20k req/s");
    expect(screen.getByTestId("latest-5xx")).toHaveTextContent("0.18%");
    expect(screen.getByTestId("metric-coverage-label")).toHaveTextContent("Metric samples 28/31");

    const inspector = screen.getByRole("region", { name: "Selected observation inspector" });
    expect(within(inspector).getByTestId("selected-timestamp")).toHaveTextContent("Selected · 10:18 UTC");
    const readings = within(inspector).getByTestId("selected-readings");
    expect(readings).toHaveTextContent("126 ms");
    expect(readings).toHaveTextContent("284 ms");
    expect(readings).toHaveTextContent("511 ms");
    expect(readings).toHaveTextContent("1,240 req/s");
    expect(readings).toHaveTextContent("0.42%");
    expect(within(inspector).getByTestId("selected-availability")).toHaveTextContent(
      "Selected sample available",
    );

    expect(screen.getByTestId("trace-coverage-label")).toHaveTextContent(
      "Partial result · 3 returned · total unknown",
    );
    expect(screen.getByText("7f9a2e6d6b0a")).toBeInTheDocument();
    expect(screen.getByText("2b3c8d1f9e77")).toBeInTheDocument();
    expect(screen.getByText("a9e0c4b3d118")).toBeInTheDocument();
    expect(screen.getByTestId("annotation-release-v2.8.1")).toHaveTextContent("Release v2.8.1");
    expect(screen.getAllByTestId("missing-sample-band")).toHaveLength(3);
  });

  it("preserves identical deterministic content, values, gaps, and coverage across Light and Dark themes", () => {
    const fixture = createStudy05ServiceInvestigationFixture();
    const { container: lightContainer } = render(
      <ServiceInvestigationView input={fixture} theme="light" />,
    );
    const lightText = lightContainer.textContent;

    const { container: darkContainer } = render(
      <ServiceInvestigationView input={fixture} theme="dark" />,
    );
    const darkText = darkContainer.textContent;

    expect(darkContainer.querySelector("[data-gamma-theme='dark']")).not.toBeNull();
    expect(lightContainer.querySelector("[data-gamma-theme='light']")).not.toBeNull();
    expect(darkText).toBe(lightText);
  });

  it("supports keyboard stepping across observed and missing samples, exact data table, and Escape focus restore", () => {
    const fixture = createStudy05ServiceInvestigationFixture();
    render(<ServiceInvestigationView input={fixture} />);

    const plot = screen.getByRole("group", { name: /Latency percentiles plot/i });
    plot.focus();

    // Step forward from 10:18 -> 10:22 (missing sample)
    for (let i = 0; i < 4; i += 1) {
      fireEvent.keyDown(plot, { key: "ArrowRight" });
    }
    expect(screen.getByTestId("selected-timestamp")).toHaveTextContent("Selected · 10:22 UTC");
    expect(screen.getByTestId("selected-availability")).toHaveTextContent("Selected sample missing");

    // Toggle exact data table and confirm 10:22 is highlighted as Missing while 10:18 is Observed
    fireEvent.click(screen.getByRole("button", { name: "Inspect exact data" }));
    const exactPanel = screen.getByTestId("exact-data-panel");
    expect(exactPanel).toHaveTextContent("28 observed / 31 expected");
    const rows = within(exactPanel).getAllByRole("row");
    // 1 header + 31 expected minute buckets
    expect(rows).toHaveLength(32);

    // Click 10:18 row in exact table -> returns selection to 10:18 UTC
    fireEvent.click(within(exactPanel).getByRole("button", { name: "10:18" }));
    expect(screen.getByTestId("selected-timestamp")).toHaveTextContent("Selected · 10:18 UTC");
    expect(screen.getByTestId("selected-availability")).toHaveTextContent(
      "Selected sample available",
    );

    // Escape from inspector clears selection and restores focus to the plot opener
    const inspector = screen.getByRole("region", { name: "Selected observation inspector" });
    fireEvent.keyDown(inspector, { key: "Escape" });
    expect(screen.queryByTestId("selected-timestamp")).toBeNull();
    expect(document.activeElement).toBe(plot);
  });

  it("declares deliberate narrow-screen priority order and supports pause, trace selection, long titles, empty and error states", () => {
    const fixture = createStudy05ServiceInvestigationFixture();
    const onSelectTrace = vi.fn();
    const { container, rerender } = render(
      <ServiceInvestigationView
        input={{
          ...fixture,
          title: "Checkout API Production Regional Service Investigation With Extended Operational Title",
          service: "checkout-api-primary-gateway-australia-southeast-2",
        }}
        onSelectTrace={onSelectTrace}
      />,
    );

    const workspace = container.querySelector("[data-mobile-order]")!;
    expect(workspace.getAttribute("data-mobile-order")).toBe(
      SERVICE_INVESTIGATION_MOBILE_ORDER.join(","),
    );
    // Primary latency precedes docked inspector, supporting tracks, and traces
    expect(SERVICE_INVESTIGATION_MOBILE_ORDER.indexOf("latency-primary")).toBeLessThan(
      SERVICE_INVESTIGATION_MOBILE_ORDER.indexOf("selected-inspector"),
    );
    expect(SERVICE_INVESTIGATION_MOBILE_ORDER.indexOf("selected-inspector")).toBeLessThan(
      SERVICE_INVESTIGATION_MOBILE_ORDER.indexOf("supporting-tracks"),
    );

    // Session pause freezes snapshot without duplicating per-panel pause buttons
    const pauseButtons = screen.getAllByRole("button", { name: "Pause" });
    expect(pauseButtons).toHaveLength(1);
    fireEvent.click(pauseButtons[0]!);
    expect(screen.getByTestId("paused-indicator")).toHaveTextContent("Paused · 10:30");
    expect(screen.getByRole("button", { name: "Resume" })).toBeInTheDocument();

    // Selecting a trace forwards preserved scope
    fireEvent.click(screen.getByRole("button", { name: "7f9a2e6d6b0a" }));
    expect(onSelectTrace).toHaveBeenCalledTimes(1);
    expect(onSelectTrace.mock.calls[0]![1]).toMatchObject({
      service: "checkout-api-primary-gateway-australia-southeast-2",
      environment: "Production",
      rangeStartMs: fixture.rangeStartMs,
      rangeEndMs: fixture.rangeEndMs,
    });

    // Empty state
    rerender(
      <ServiceInvestigationView
        input={{
          ...fixture,
          samples: [],
          traces: [],
          traceCoverage: { status: "empty", returnedCount: 0, totalKnown: false },
          initialSelectedTimestampMs: null,
        }}
      />,
    );
    expect(screen.getByRole("status")).toHaveTextContent(/No metric or trace observations/i);
    expect(screen.getByTestId("trace-coverage-label")).toHaveTextContent("0 returned · total unknown");

    // Error state
    rerender(
      <ServiceInvestigationView
        input={{
          ...fixture,
          status: "error",
          errorMessage: "Prometheus query timed out after 30s",
        }}
      />,
    );
    expect(screen.getByRole("alert")).toHaveTextContent("Prometheus query timed out after 30s");
  });
});

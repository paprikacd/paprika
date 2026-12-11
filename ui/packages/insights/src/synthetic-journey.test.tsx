import { describe, expect, it, vi } from "vitest";
import { fireEvent, render, screen, within } from "@testing-library/react";
import {
  createF13SyntheticJourneyFixture,
  evaluateJourneyComparisonEligibility,
  reconcileJourneyStepDurations,
  summarizeSyntheticJourneys,
} from "./synthetic-journey";
import { SyntheticJourneyView } from "./synthetic-journey-view";

describe("SyntheticJourneyView (#237 F13)", () => {
  it("reconciles the exact F13 fixture (60 scheduled, 59 executed, 57 passed, 2 failed, 1 missing; 1,700 ms healthy vs 2,230 ms timeout with Confirmation Not run)", () => {
    const { runs, scheduleManifest, locationOrder } = createF13SyntheticJourneyFixture();
    const summary = summarizeSyntheticJourneys(runs, scheduleManifest, locationOrder);

    expect(summary.trafficClass).toBe("test_traffic");
    expect(summary.scheduleCoverageKnown).toBe(true);
    expect(summary.scheduledRuns).toBe(60);
    expect(summary.executedRuns).toBe(59);
    expect(summary.passedRuns).toBe(57);
    expect(summary.failedRuns).toBe(2);
    expect(summary.missingRuns).toBe(1);

    const healthy = runs.find((r) => r.runId === "frk-001")!;
    const failed = runs.find((r) => r.runId === "frk-002")!;
    expect(reconcileJourneyStepDurations(healthy)).toEqual({
      reconciles: true,
      executedStepSumMs: 1700,
    });
    expect(reconcileJourneyStepDurations(failed)).toEqual({
      reconciles: true,
      executedStepSumMs: 2230,
    });
    expect(failed.steps[4]!.status).toBe("not_run");
    expect(failed.steps[4]!.durationMs).toBeNull();

    const onOpenVerifiedTrace = vi.fn();
    render(
      <SyntheticJourneyView
        runs={runs}
        scheduleManifest={scheduleManifest}
        locationOrder={locationOrder}
        onOpenVerifiedTrace={onOpenVerifiedTrace}
      />,
    );

    expect(screen.getByTestId("test-traffic-badge")).toHaveTextContent("Test traffic");
    const totals = screen.getByTestId("journey-totals");
    expect(totals).toHaveTextContent("60");
    expect(totals).toHaveTextContent("59");
    expect(totals).toHaveTextContent("57");
    expect(screen.getByTestId("selected-run-elapsed")).toHaveTextContent("2,230 ms");
    expect(screen.getByTestId("step-not-run-Confirmation")).toHaveTextContent("Not run");
    expect(screen.getByTestId("healthy-run-comparison")).toHaveTextContent("1,700 ms");
    expect(screen.getByTestId("retained-evidence-panel")).toHaveTextContent('"code": "TIMEOUT"');

    fireEvent.click(screen.getByRole("button", { name: /Verified trace 7f9a2e6d6b0a/i }));
    expect(onOpenVerifiedTrace).toHaveBeenCalledTimes(1);

    // First slice is read-only: no runner provisioning or journey execution buttons
    expect(screen.queryByRole("button", { name: /provision runner/i })).toBeNull();
    expect(screen.queryByRole("button", { name: /execute journey/i })).toBeNull();
  });

  it("reports unknown missing coverage without a schedule manifest and checks version/assertion comparison eligibility", () => {
    const { runs, locationOrder } = createF13SyntheticJourneyFixture();

    const noManifestSummary = summarizeSyntheticJourneys(runs, null, locationOrder);
    expect(noManifestSummary.scheduleCoverageKnown).toBe(false);
    expect(noManifestSummary.missingRuns).toBeNull();

    const runA = runs[0]!;
    const runB = {
      ...runs[0]!,
      browserVersion: "chromium-132",
      assertionRevision: "assert-v5",
    };
    const elig = evaluateJourneyComparisonEligibility(runA, runB);
    expect(elig.eligible).toBe(false);
    expect(elig.mismatches).toHaveLength(2);

    render(<SyntheticJourneyView runs={runs} scheduleManifest={null} locationOrder={locationOrder} />);
    expect(screen.getByTestId("missing-schedule-notice")).toHaveTextContent(
      /No schedule manifest supplied; missing-run coverage is unknown/i,
    );
    expect(within(screen.getByTestId("journey-totals")).getByText("Coverage unknown")).toBeInTheDocument();
  });
});

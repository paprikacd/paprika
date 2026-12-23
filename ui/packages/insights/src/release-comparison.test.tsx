import { describe, expect, it, vi } from "vitest";
import { fireEvent, render, screen, within } from "@testing-library/react";
import {
  createF02ReleaseComparisonFixture,
  evaluateReleaseComparison,
} from "./release-comparison";
import { ReleaseComparisonView } from "./release-comparison-view";

describe("ReleaseComparisonView (#218 F02)", () => {
  it("computes exact F02 fixture ratios (0.4%, 6.2%, +5.8 percentage points) and independent p95 summaries (210 ms vs 940 ms)", () => {
    const fixture = createF02ReleaseComparisonFixture();
    const result = evaluateReleaseComparison(fixture);

    expect(result.control.errorPercent).toBe(0.4);
    expect(result.canary.errorPercent).toBe(6.2);
    expect(result.delta.errorsDelta).toBe(5800);
    expect(result.delta.errorPercentagePoints).toBe(5.8);
    expect(result.delta.p95DeltaMs).toBe(730);
    expect(result.delta.p95Comparable).toBe(true);
    expect(result.eligibilityStatus).toBe("review_required");

    render(<ReleaseComparisonView input={fixture} />);

    expect(screen.getByTestId("control-error-ratio")).toHaveTextContent("0.4%");
    expect(screen.getByTestId("canary-error-ratio")).toHaveTextContent("6.2%");
    expect(screen.getByTestId("delta-error-pp")).toHaveTextContent("+5.8 points");
    expect(screen.getByTestId("error-delta-verbose")).toHaveTextContent("+5.8 more failures in every 100 requests");
    expect(screen.getByTestId("control-p95")).toHaveTextContent("210 ms");
    expect(screen.getByTestId("canary-p95")).toHaveTextContent("940 ms");
    expect(screen.getByTestId("delta-p95")).toHaveTextContent("+730 ms");
    expect(screen.getByText(/never averaged across instances/i)).toBeInTheDocument();
  });

  it("rejects averaged-instance p95s and incompatible latency units instead of silently comparing them", () => {
    const fixture = createF02ReleaseComparisonFixture();
    const averaged = evaluateReleaseComparison({
      ...fixture,
      canary: {
        ...fixture.canary,
        p95Provenance: "averaged_instance_p95",
      },
    });
    expect(averaged.eligibilityStatus).toBe("ineligible");
    expect(averaged.delta.p95Comparable).toBe(false);
    expect(averaged.delta.p95DeltaMs).toBeNull();
    expect(
      averaged.checks.find((c) => c.id === "percentile_aggregation")?.status,
    ).toBe("fail");

    const unitMismatch = evaluateReleaseComparison({
      ...fixture,
      canary: { ...fixture.canary, latencyUnit: "s", p95Ms: 0.94 },
    });
    expect(unitMismatch.eligibilityStatus).toBe("ineligible");
    expect(unitMismatch.delta.p95Comparable).toBe(false);
    expect(unitMismatch.checks.find((c) => c.id === "units")?.status).toBe("fail");
  });

  it("keeps partial and unmatched cohorts inspectable without marking them eligible, and preserves context on drilldown", () => {
    const fixture = createF02ReleaseComparisonFixture();
    const partialFixture = {
      ...fixture,
      canary: {
        ...fixture.canary,
        instrumentationStatus: "verified" as const,
        completeness: "partial" as const,
        completenessDetail: "2 of 5 canary pods missed scrape window 09:47–09:49 UTC",
      },
    };
    const onOpenRelatedEvidence = vi.fn();

    render(
      <ReleaseComparisonView
        input={partialFixture}
        onOpenRelatedEvidence={onOpenRelatedEvidence}
      />,
    );

    // Partial cohort cannot appear fully eligible
    expect(screen.getByTestId("eligibility-status-badge")).toHaveTextContent("Partial coverage");
    expect(screen.getByTestId("eligibility-status-badge")).toHaveAttribute("data-state", "partial");

    // Switching cohort selection updates the inspector while preserving context
    fireEvent.click(screen.getByRole("button", { name: "v2.8.0" }));
    const inspector = screen.getByTestId("selected-population-details");
    expect(inspector).toHaveTextContent("v2.8.0");
    expect(inspector).toHaveTextContent("210 ms");

    fireEvent.click(screen.getByRole("button", { name: "Open related evidence" }));
    expect(onOpenRelatedEvidence).toHaveBeenCalledTimes(1);
    expect(onOpenRelatedEvidence).toHaveBeenCalledWith({
      scope: partialFixture.scope,
      window: partialFixture.window,
      selectedRole: "control",
      controlVersion: "v2.8.0",
      canaryVersion: "v2.8.1",
      eligibilityStatus: "partial",
    });

    // Unmatched cohort: inspectable, ineligible, ratio delta unavailable
    const unmatched = evaluateReleaseComparison({
      ...fixture,
      canary: {
        ...fixture.canary,
        route: "/payments",
        completeness: "unmatched",
      },
    });
    expect(unmatched.eligibilityStatus).toBe("ineligible");
    expect(unmatched.delta.errorRatioComparable).toBe(false);
    expect(unmatched.delta.errorPercentagePoints).toBeNull();
    expect(unmatched.checks.find((c) => c.id === "route")?.status).toBe("fail");
    expect(within(screen.getByTestId("eligibility-checklist")).getByText(/Nobody left out/i)).toBeInTheDocument();
  });
});

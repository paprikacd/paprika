import { describe, expect, it } from "vitest";
import { render, screen, within } from "@testing-library/react";
import {
  LIVE_BOUNDED_READER_SERIES_CAP,
  compareCardinalitySnapshots,
  createF14CardinalityFixture,
  projectLabelOmission,
} from "./cardinality-comparison";
import { CardinalityComparisonView } from "./cardinality-comparison-view";

describe("CardinalityComparisonView (#229 F14)", () => {
  it("computes the exact F14 fixture (10,000→14,000 = +40%, Omit request_id: 10,000→2,000 keys, 8,000 excess rows, 14,000→6,000 combined) and retains full source identities", () => {
    const { before, after } = createF14CardinalityFixture();
    const cmp = compareCardinalitySnapshots(before, after);

    expect(cmp.eligibility).toBe("eligible_exact");
    expect(cmp.beforeTotalSeries).toBe(10_000);
    expect(cmp.afterTotalSeries).toBe(14_000);
    expect(cmp.growthPercent).toBe(40);

    const proj = projectLabelOmission(after, ["request_id"]);
    const reqProj = proj.perMetric.find((m) => m.metric === "requests_total")!;
    const bucketProj = proj.perMetric.find((m) => m.metric === "duration_bucket")!;

    expect(reqProj.inputRows).toBe(10_000);
    expect(reqProj.projectedKeys).toBe(2_000);
    expect(reqProj.collisionGroupCount).toBe(2_000);
    expect(reqProj.excessRows).toBe(8_000);
    expect(reqProj.collisionGroups[0]!.sourceIdentities).toHaveLength(5);

    expect(bucketProj.inputRows).toBe(4_000);
    expect(bucketProj.projectedKeys).toBe(4_000);
    expect(bucketProj.excessRows).toBe(0);

    expect(proj.allInputRows).toBe(14_000);
    expect(proj.allProjectedKeys).toBe(6_000);
    expect(proj.totalExcessRows).toBe(8_000);

    render(<CardinalityComparisonView before={before} after={after} />);

    expect(screen.getByTestId("cardinality-growth")).toHaveTextContent("+40%");
    expect(screen.getByTestId("projection-total-row")).toHaveTextContent("14,000");
    expect(screen.getByTestId("projection-total-row")).toHaveTextContent("6,000");
    expect(screen.getByTestId("projection-total-row")).toHaveTextContent("8,000");
    expect(
      within(screen.getByTestId("colliding-source-identities")).getAllByRole("listitem"),
    ).toHaveLength(5);

    // Explicit 1,000-series bounded live reader disclosure & zero collector mutation buttons
    expect(screen.getByText(/bounded to 1,000 returned series/i)).toBeInTheDocument();
    expect(LIVE_BOUNDED_READER_SERIES_CAP).toBe(1000);
    expect(screen.queryByRole("button", { name: /drop label/i })).toBeNull();
    expect(screen.queryByRole("button", { name: /mutate collector/i })).toBeNull();
  });

  it("refuses exact growth percentage for two truncated lower bounds and flags mismatched scopes as ineligible", () => {
    const { before, after } = createF14CardinalityFixture();

    const lowerBound = compareCardinalitySnapshots(
      { ...before, completeness: "bounded_sample_lower_bound", readerCapApplied: 1000 },
      { ...after, completeness: "bounded_sample_lower_bound", readerCapApplied: 1000 },
    );
    expect(lowerBound.eligibility).toBe("lower_bound_only");
    expect(lowerBound.growthPercent).toBeNull();

    const mismatched = compareCardinalitySnapshots(before, {
      ...after,
      scope: { ...after.scope, environment: "staging" },
    });
    expect(mismatched.eligibility).toBe("ineligible_scope");
    expect(mismatched.growthPercent).toBeNull();
  });
});

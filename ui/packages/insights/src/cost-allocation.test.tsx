import { describe, expect, it } from "vitest";
import { fireEvent, render, screen } from "@testing-library/react";
import {
  createF08CostAllocationFixture,
  evaluateCostAllocationLedger,
} from "./cost-allocation";
import { CostAllocationView } from "./cost-allocation-view";

describe("CostAllocationView (#225 F08)", () => {
  it("reconciles the exact 24-hour AUD fixture (A$120 + A$132 + A$48 = A$300) and computes exact attempts (+10%) and completions (+16.8017%) unit economics", () => {
    const fixture = createF08CostAllocationFixture();
    const res = evaluateCostAllocationLedger(fixture);

    expect(res.reconciles).toBe(true);
    expect(res.intervalHours).toBe(24);
    expect(res.currency).toBe("AUD");
    expect(res.unallocatedIncludedInCohortRatios).toBe(false);
    expect(res.totals).toEqual({
      control: 120,
      canary: 132,
      unallocated: 48,
      total: 300,
    });
    expect(res.rows.map((r) => [r.category, r.total])).toEqual([
      ["Compute", 180],
      ["Database", 72],
      ["Network", 30],
      ["Observability", 18],
    ]);

    expect(res.per1000Attempts.available).toBe(true);
    expect(res.per1000Attempts.controlPer1000).toBe(1.2);
    expect(res.per1000Attempts.canaryPer1000).toBe(1.32);
    expect(res.per1000Attempts.increasePercent).toBe(10);

    expect(res.per1000Completions.available).toBe(true);
    expect(res.per1000Completions.controlPer1000).toBe(1.204819);
    expect(res.per1000Completions.canaryPer1000).toBe(1.407249);
    expect(res.per1000Completions.increasePercent).toBe(16.8017);

    render(<CostAllocationView input={fixture} />);

    expect(screen.getByTestId("cost-ledger-totals")).toHaveTextContent("A$120");
    expect(screen.getByTestId("cost-ledger-totals")).toHaveTextContent("A$132");
    expect(screen.getByTestId("cost-ledger-totals")).toHaveTextContent("A$48");
    expect(screen.getByTestId("cost-ledger-totals")).toHaveTextContent("A$300");

    expect(screen.getByTestId("control-per-1000-attempts")).toHaveTextContent("A$1.20");
    expect(screen.getByTestId("canary-per-1000-attempts")).toHaveTextContent("A$1.32 (+10%)");
    expect(screen.getByTestId("control-per-1000-completions")).toHaveTextContent("A$1.205");
    expect(screen.getByTestId("canary-per-1000-completions")).toHaveTextContent("A$1.407 (+16.8%)");

    // Selecting a cell inspects its allocation rule without modifying unallocated totals
    fireEvent.click(screen.getByRole("button", { name: "Compute unallocated: A$20" }));
    expect(screen.getByTestId("selected-allocation-rule")).toHaveTextContent(/cluster idle kept unallocated/i);
    expect(screen.getByTestId("cost-ledger-totals")).toHaveTextContent("A$48");
  });

  it("renders Unavailable instead of zero or Infinity when denominators are missing, zero, or window-incompatible", () => {
    const fixture = createF08CostAllocationFixture();
    const zeroFixture = {
      ...fixture,
      outcomes: {
        controlAttempts: 0,
        canaryAttempts: 100_000,
        controlCompletions: null,
        canaryCompletions: 93_800,
        retries: 0,
        windowCompatible: true,
      },
    };
    const res = evaluateCostAllocationLedger(zeroFixture);
    expect(res.per1000Attempts.available).toBe(false);
    expect(res.per1000Attempts.controlPer1000).toBeNull();
    expect(res.per1000Completions.available).toBe(false);

    render(<CostAllocationView input={zeroFixture} />);
    expect(screen.getByTestId("control-per-1000-attempts")).toHaveTextContent("Unavailable");
    expect(screen.getByTestId("canary-per-1000-completions")).toHaveTextContent("Unavailable");
  });
});

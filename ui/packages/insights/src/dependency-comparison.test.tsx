import { describe, expect, it } from "vitest";
import { fireEvent, render, screen } from "@testing-library/react";
import {
  canonicalNodeKey,
  compareDependencyWindows,
  createF12DependencyComparisonFixture,
  type ObservedDependencyEdgeInput,
} from "./dependency-comparison";
import { DependencyComparisonView } from "./dependency-comparison-view";

describe("DependencyComparisonView (#228 F12)", () => {
  it("classifies the exact F12 fixture (5 before, 6 after, 4 persisting, 2 newly observed, 1 no longer observed) with identical union-locked node coordinates", () => {
    const fixture = createF12DependencyComparisonFixture();
    const result = compareDependencyWindows(fixture);

    expect(result.counts).toEqual({
      before: 5,
      after: 6,
      persisting: 4,
      changed: 0,
      newlyObserved: 2,
      noLongerObserved: 1,
    });
    expect(result.defaultPath?.labels).toEqual(["payment", "risk", "bank"]);
    expect(result.defaultPath?.observedBefore).toBe(false);
    expect(result.defaultPath?.observedAfter).toBe(true);

    render(<DependencyComparisonView input={fixture} />);

    expect(screen.getByTestId("count-before")).toHaveTextContent("5");
    expect(screen.getByTestId("count-after")).toHaveTextContent("6");
    expect(screen.getByTestId("count-persisting")).toHaveTextContent("4");
    expect(screen.getByTestId("count-newly-observed")).toHaveTextContent("2");
    expect(screen.getByTestId("count-no-longer-observed")).toHaveTextContent("1");

    // Verify union-locked coordinates: checkout, payment, inventory, orders, bank, fulfilment
    // have identical (x, y) in both Before and After SVGs!
    const beforeSvg = screen.getByTestId("dependency-graph-before");
    const afterSvg = screen.getByTestId("dependency-graph-after");
    for (const service of ["checkout", "payment", "inventory", "orders", "bank", "fulfilment"]) {
      const key = canonicalNodeKey({
        service,
        environment: "production",
        provider: "tempo:prod-eu-west-1",
      });
      const bNode = beforeSvg.querySelector(`[data-node="${key}"]`);
      const aNode = afterSvg.querySelector(`[data-node="${key}"]`);
      expect(bNode).not.toBeNull();
      expect(aNode).not.toBeNull();
      expect(bNode!.getAttribute("data-x")).toBe(aNode!.getAttribute("data-x"));
      expect(bNode!.getAttribute("data-y")).toBe(aNode!.getAttribute("data-y"));
    }

    // Missing edge explicitly labeled "No longer observed", never deleted / zero traffic
    expect(screen.getByTestId("related-no-longer-observed")).toHaveTextContent("payment → bank");
    expect(
      screen.getByText(/does not establish deletion or zero traffic/i),
    ).toBeInTheDocument();

    // Selecting an edge from the keyboard-accessible table keeps focus/selection clean
    const edgeBtn = screen.getByRole("button", { name: "payment → bank" });
    fireEvent.click(edgeBtn);
    expect(edgeBtn).toHaveAttribute("aria-pressed", "true");
  });

  it("retains service+environment+provider canonical identity, discloses graph caps, and gates metric deltas on compatibility", () => {
    const prodCheckout = { service: "checkout", environment: "production", provider: "tempo-a" };
    const stagingCheckout = { service: "checkout", environment: "staging", provider: "tempo-a" };
    const prodPayment = { service: "payment", environment: "production", provider: "tempo-a" };

    const result = compareDependencyWindows({
      beforeWindow: { label: "09:00–09:15 UTC", samplingPolicy: "10%", pairingFailures: 3 },
      afterWindow: { label: "09:15–09:30 UTC", samplingPolicy: "50%", partialCoverage: true },
      beforeEdges: [
        {
          source: prodCheckout,
          target: prodPayment,
          metric: { definition: "p95_ms", unit: "ms", population: "all", value: 120 },
        },
        {
          source: stagingCheckout,
          target: prodPayment,
          metric: { definition: "p95_ms", unit: "ms", population: "all", value: 80 },
        },
      ],
      afterEdges: [
        {
          source: prodCheckout,
          target: prodPayment,
          metric: { definition: "p95_ms", unit: "ms", population: "all", value: 195 },
        },
        {
          source: stagingCheckout,
          target: prodPayment,
          metric: { definition: "p95_ms", unit: "s", population: "all", value: 0.09 },
        },
      ],
    });

    // Two distinct canonical nodes despite sharing short name "checkout"
    expect(result.nodes.filter((n) => n.identity.service === "checkout")).toHaveLength(2);
    expect(result.windowEligible).toBe(false);
    expect(result.eligibilityNotes.length).toBeGreaterThanOrEqual(2);

    const prodEdge = result.edges.find((e) => e.source.environment === "production")!;
    expect(prodEdge.status).toBe("changed");
    expect(prodEdge.metricDelta?.compatible).toBe(true);
    expect(prodEdge.metricDelta?.delta).toBe(75);

    const stagingEdge = result.edges.find((e) => e.source.environment === "staging")!;
    expect(stagingEdge.metricDelta?.compatible).toBe(false);
    expect(stagingEdge.metricDelta?.incompatibilityReason).toMatch(/Unit differs/i);

    // Verify graph cap disclosure when exceeding maxNodes
    const manyEdges: ObservedDependencyEdgeInput[] = Array.from({ length: 10 }, (_, i) => ({
      source: { service: `svc-${i}`, environment: "prod", provider: "tempo" },
      target: { service: `svc-${i + 1}`, environment: "prod", provider: "tempo" },
    }));
    const capped = compareDependencyWindows({
      beforeWindow: { label: "before" },
      afterWindow: { label: "after" },
      beforeEdges: manyEdges,
      afterEdges: manyEdges,
      maxNodes: 4,
    });
    expect(capped.limits.collapsedNodes).toBe(7);
    expect(capped.limits.collapsedEdges).toBeGreaterThan(0);

    render(
      <DependencyComparisonView
        input={{
          beforeWindow: { label: "before" },
          afterWindow: { label: "after" },
          beforeEdges: manyEdges,
          afterEdges: manyEdges,
          maxNodes: 4,
        }}
      />,
    );
    expect(screen.getByTestId("graph-limit-disclosure")).toHaveTextContent("7 collapsed nodes");
  });
});

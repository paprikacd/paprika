import { describe, it } from "vitest";
import assert from "node:assert/strict";
import {
  computeHeatmapIdealHeight,
  computeMonitorGridIdealHeight,
  idealHeightToDashboardRows,
} from "./status-grid-sizing";
import { placementModel, resourceGroups } from "./plugins/kubernetes-data";
import type { QueryResult } from "./schema";

describe("status-grid-sizing", () => {
  it("expands heatmap ideal height across densities without clipping", () => {
    const compact = computeHeatmapIdealHeight({ count: 16, width: 640, cellSize: "compact" });
    const medium = computeHeatmapIdealHeight({ count: 16, width: 640, cellSize: "comfortable" });
    const spacious = computeHeatmapIdealHeight({ count: 16, width: 640, cellSize: "spacious" });

    assert.ok(compact.idealHeight < medium.idealHeight, "medium should be taller than compact");
    assert.ok(medium.idealHeight < spacious.idealHeight, "spacious should be taller than medium");
    assert.equal(compact.fitsAll, true);
    assert.equal(medium.fitsAll, true);
  });

  it("fits monitor status grid tightly in dots mode and snaps to whole rows when capped", () => {
    const dots = computeMonitorGridIdealHeight({ count: 64, width: 720, cellSize: "compact", maxFields: 0 });
    const cards = computeMonitorGridIdealHeight({ count: 64, width: 720, cellSize: "comfortable", maxFields: 2 });
    const huge = computeMonitorGridIdealHeight({ count: 180, width: 720, cellSize: "spacious", maxFields: 3, maxPx: 520 });

    assert.equal(dots.fitsAll, true);
    assert.ok(dots.idealHeight < 220, `dots mode should stay compact, got ${dots.idealHeight}`);
    assert.ok(cards.idealHeight > dots.idealHeight, "card view should expand above dots view");
    assert.equal(huge.fitsAll, false);
    const expectedScroll = huge.visibleRows * huge.rowHeight + (huge.visibleRows - 1) * huge.gapY + 4;
    assert.equal(huge.scrollViewportHeight, Math.ceil(expectedScroll));
  });

  it("converts pixel height to bounded dashboard rows", () => {
    assert.ok(idealHeightToDashboardRows(140) >= 2);
    assert.ok(idealHeightToDashboardRows(900) <= 12);
  });
});

describe("kubernetes-data enhancements", () => {
  it("parses deployment, zone, resource=memory, groupBy and colorBy in placementModel", () => {
    const now = 1_700_000_000_000;
    const result: QueryResult = {
      series: [
        { name: "node-a", labels: { node: "node-a", zone: "zone-a", signal: "cpu-allocatable" }, points: [{ timestamp: now, value: 8 }] },
        { name: "node-a", labels: { node: "node-a", zone: "zone-a", signal: "memory-allocatable" }, points: [{ timestamp: now, value: 16e9 }] },
        { name: "node-a", labels: { node: "node-a", zone: "zone-a", signal: "node-ready" }, points: [{ timestamp: now, value: 1 }] },
        { name: "checkout-api-1", labels: { node: "node-a", namespace: "checkout", deployment: "checkout-api", pod: "checkout-api-1", signal: "cpu-request" }, points: [{ timestamp: now, value: 2 }] },
        { name: "checkout-api-1", labels: { node: "node-a", namespace: "checkout", deployment: "checkout-api", pod: "checkout-api-1", signal: "memory-request" }, points: [{ timestamp: now, value: 8e9 }] },
      ],
    };

    const { model, issues } = placementModel(result, { resource: "memory", groupBy: "deployment", colorBy: "pressure" });
    assert.equal(issues.length, 0);
    assert.equal(model.resource, "memory");
    assert.equal(model.groupBy, "deployment");
    assert.equal(model.colorBy, "pressure");
    assert.equal(model.nodes[0].pressure, 0.5);
    assert.equal(model.nodes[0].pods[0].deployment, "checkout-api");
    assert.equal(model.nodes[0].pods[0].zone, "zone-a");
  });

  it("aggregates distinct workloads when grouping by tier/team while preserving exact duplicate detection", () => {
    const now = 1_700_000_000_000;
    const result: QueryResult = {
      series: [
        { name: "svc-a", labels: { service: "svc-a", tier: "edge", team: "web", signal: "cpu-usage" }, points: [{ timestamp: now, value: 1.2 }] },
        { name: "svc-a", labels: { service: "svc-a", tier: "edge", team: "web", signal: "cpu-request" }, points: [{ timestamp: now, value: 2.0 }] },
        { name: "svc-b", labels: { service: "svc-b", tier: "edge", team: "platform", signal: "cpu-usage" }, points: [{ timestamp: now, value: 0.8 }] },
        { name: "svc-b", labels: { service: "svc-b", tier: "edge", team: "platform", signal: "cpu-request" }, points: [{ timestamp: now, value: 1.0 }] },
        { name: "svc-c", labels: { service: "svc-c", tier: "data", team: "core", signal: "cpu-usage" }, points: [{ timestamp: now, value: 0.5 }] },
        { name: "svc-c", labels: { service: "svc-c", tier: "data", team: "core", signal: "cpu-request" }, points: [{ timestamp: now, value: 1.0 }] },
      ],
    };

    const { model, issues } = resourceGroups(result, { groupLabel: "tier", labelTheme: "badge-pills" });
    assert.equal(issues.length, 0);
    assert.deepEqual(model.availableGroupLabels, ["service", "tier", "team"]);
    const edge = model.groups.find((g) => g.name === "edge");
    assert.ok(edge);
    assert.equal(edge.memberCount, 2);
    assert.ok(Math.abs((edge.cpuUsage ?? 0) - 2.0) < 1e-6);
    assert.ok(Math.abs((edge.cpuRequest ?? 0) - 3.0) < 1e-6);
    assert.equal(edge.cpuLimit, null);

    // Exact duplicate entity + signal should still report an issue
    const dupResult: QueryResult = {
      series: [
        ...result.series!,
        { name: "svc-a-dup", labels: { service: "svc-a", tier: "edge", team: "web", signal: "cpu-usage" }, points: [{ timestamp: now, value: 1.2 }] },
      ],
    };
    const dup = resourceGroups(dupResult, { groupLabel: "tier" });
    assert.equal(dup.issues.length, 1);
    assert.match(dup.issues[0].message, /Duplicate cpu-usage/);
  });
});

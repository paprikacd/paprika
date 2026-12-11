// @vitest-environment jsdom
import { afterEach, describe, expect, it, vi } from "vitest";
import { cleanup, fireEvent, render, screen, within } from "@testing-library/react";
import {
  analyzeBindingRepairs,
  applyBindingRepairToFrame,
  executeUnitConversion,
  findSupportedUnitConversion,
  isPresentationOnlyEdit,
  reconcileSaveConflict,
} from "./binding-repair";
import { SaveConflictReconciliationPanel } from "./binding-repair-panel";
import { PluginConfigEditor } from "./plugin-config-editor";
import type { Dashboard, QueryResult, RecordFrame, Widget } from "./schema";
import type { WidgetDefinition } from "./widget-registry";

afterEach(cleanup);

const F05_DEFINITION: WidgetDefinition = {
  type: "plugin",
  id: "records-bar",
  label: "Records bar",
  description: "Bar chart from record columns",
  dataKind: "records",
  render: () => null,
  configFields: [
    { key: "x", label: "Category", kind: "text", binding: { types: ["string"] } },
    { key: "y", label: "Latency value", kind: "text", binding: { types: ["number"], unit: "ms" } },
  ],
};

/** Exact F05 fixture (docs/design/feature-catalogue/fixtures/f05.json / #219). */
const F05_FRAME: RecordFrame = {
  columns: [
    { key: "source", type: "string" },
    { key: "latency_seconds", type: "number", unit: "seconds" },
    { key: "requests_per_sec", type: "number", unit: "req/s" },
  ],
  rows: [
    ["src-001", 0.21, 1200],
    ["src-002", 0.94, 980],
  ],
};

const F05_RESULT: QueryResult = { records: F05_FRAME };

describe("panel binding repair & executable unit conversion (#219 / F05)", () => {
  it("repairs missing p95_ms -> latency_seconds only with executable x1000 conversion (0.210 s -> 210 ms, 0.940 s -> 940 ms) and rejects unsupported conversions", () => {
    const conv = findSupportedUnitConversion("seconds", "milliseconds");
    expect(conv).not.toBeNull();
    expect(conv?.factor).toBe(1000);
    expect(executeUnitConversion([0.21, 0.94, null], conv!)).toEqual([210, 940, null]);

    // Unsupported unit conversion (req/s -> ms) is NEVER advertised as executable.
    expect(findSupportedUnitConversion("req/s", "ms")).toBeNull();

    const analysis = analyzeBindingRepairs(
      F05_DEFINITION,
      { x: "source", y: "p95_ms" },
      F05_RESULT,
      undefined,
      "ms",
    );
    expect(analysis.canApply).toBe(false);
    expect(analysis.invalidRoles).toHaveLength(1);
    const yRole = analysis.invalidRoles[0];
    expect(yRole.expectedField).toBe("p95_ms");
    expect(yRole.status).toBe("missing_field");

    const latencyCandidate = yRole.candidates.find((c) => c.columnKey === "latency_seconds")!;
    expect(latencyCandidate.executable).toBe(true);
    expect(latencyCandidate.conversion?.factor).toBe(1000);
    expect(latencyCandidate.previewSamples.map((s) => [s.sourceValue, s.convertedValue])).toEqual([
      [0.21, 210],
      [0.94, 940],
    ]);

    const reqRateCandidate = yRole.candidates.find((c) => c.columnKey === "requests_per_sec")!;
    expect(reqRateCandidate.executable).toBe(false);
    expect(reqRateCandidate.conversion).toBeNull();

    // Executing the repair transforms actual frame data rather than just relabelling suffixes.
    const repairedFrame = applyBindingRepairToFrame(F05_FRAME, {
      sourceColumn: "latency_seconds",
      targetColumn: "p95_ms",
      conversion: latencyCandidate.conversion,
    });
    expect(repairedFrame.columns[1]).toEqual({ key: "p95_ms", type: "number", unit: "ms" });
    expect(repairedFrame.rows.map((r) => r[1])).toEqual([210, 940]);
  });

  it("identifies presentation-only edits so results are reused without re-querying providers", () => {
    const base: Widget = {
      id: "w-1",
      title: "Latency",
      type: "plugin",
      pluginId: "records-bar",
      dataKind: "records",
      providerId: "sql",
      query: "SELECT source, latency_seconds FROM metrics",
      unit: "ms",
      config: { x: "source", y: "latency_seconds" },
      layout: { x: 0, y: 0, w: 6, h: 4 },
    };
    const presentationEdit: Widget = {
      ...base,
      title: "Checkout p95 Latency",
      options: { decimals: 1, showLegend: false },
    };
    const queryEdit: Widget = {
      ...base,
      query: "SELECT source, p99_ms FROM metrics",
    };
    expect(isPresentationOnlyEdit(base, presentationEdit)).toBe(true);
    expect(isPresentationOnlyEdit(base, queryEdit)).toBe(false);
  });

  it("reconciles a simulated r7->r8 save conflict retaining local binding repair and preserving newer r8 title for r9", () => {
    const baseWidget: Widget = {
      id: "w-latency",
      title: "Checkout latency",
      type: "plugin",
      pluginId: "records-bar",
      dataKind: "records",
      providerId: "sql",
      query: "SELECT source, latency_seconds FROM t",
      unit: "ms",
      config: { x: "source", y: "p95_ms" },
      layout: { x: 0, y: 0, w: 6, h: 4 },
    };
    const baseDashboard: Dashboard = {
      schemaVersion: 1,
      id: "checkout-overview",
      title: "Checkout overview",
      description: "v7",
      timeRange: "1h",
      refreshInterval: 0,
      widgets: [baseWidget],
    };
    const remoteR8: Dashboard = {
      ...baseDashboard,
      title: "Checkout overview (Production EU)",
      description: "Updated in r8",
    };
    const localWithRepair: Dashboard = {
      ...baseDashboard,
      widgets: [{ ...baseWidget, config: { x: "source", y: "latency_seconds" } }],
    };

    const reconciliation = reconcileSaveConflict({
      baseRevision: 7,
      remoteRevision: 8,
      baseDashboard,
      localDashboard: localWithRepair,
      remoteDashboard: remoteR8,
      repairedWidgetId: "w-latency",
    });

    expect(reconciliation.nextRevision).toBe(9);
    expect(reconciliation.mergedDashboard.title).toBe("Checkout overview (Production EU)");
    expect(reconciliation.mergedDashboard.widgets[0].config).toEqual({ x: "source", y: "latency_seconds" });

    const onSave = vi.fn();
    const onDiscard = vi.fn();
    render(
      <SaveConflictReconciliationPanel
        reconciliation={reconciliation}
        onReconcileAndSave={onSave}
        onDiscardToApplied={onDiscard}
      />,
    );
    expect(screen.getByText(/Save conflict: revision r7 → r8/i)).toBeTruthy();
    expect(screen.getByText(/Checkout overview \(Production EU\)/)).toBeTruthy();
    fireEvent.click(screen.getByRole("button", { name: /Reconcile and save as r9/i }));
    expect(onSave).toHaveBeenCalledTimes(1);
    fireEvent.click(screen.getByRole("button", { name: /Discard to applied session/i }));
    expect(onDiscard).toHaveBeenCalledTimes(1);
  });

  it("renders BindingRepairRail inside PluginConfigEditor, blocks unsupported candidates, and applies supported x1000 repair", () => {
    const onChange = vi.fn();
    const onAcceptConversion = vi.fn();
    render(
      <PluginConfigEditor
        definition={F05_DEFINITION}
        value={JSON.stringify({ x: "source", y: "p95_ms" })}
        onChange={onChange}
        result={F05_RESULT}
        widgetUnit="ms"
        onAcceptConversion={onAcceptConversion}
      />,
    );

    const rail = screen.getByRole("region", { name: "Panel binding repair" });
    expect(within(rail).getByText(/Invalid draft · Apply blocked/i)).toBeTruthy();
    expect(within(rail).getByText(/Last valid preview remains visible/i)).toBeTruthy();
    expect(within(rail).getByText("0.21 s")).toBeTruthy();
    expect(within(rail).getByText("210 ms")).toBeTruthy();
    expect(within(rail).getByText("0.94 s")).toBeTruthy();
    expect(within(rail).getByText("940 ms")).toBeTruthy();

    // Unsupported candidate button is disabled.
    const unresolvedBtn = within(rail).getByRole("button", { name: /Unresolved \(conversion unsupported\)/i });
    expect(unresolvedBtn).toBeDisabled();

    // Clicking the supported ×1000 repair updates the mapping & fires conversion callback.
    fireEvent.click(within(rail).getByRole("button", { name: /Repair with ×1000 \(s → ms\)/i }));
    expect(onChange).toHaveBeenCalledWith(expect.stringContaining('"y": "latency_seconds"'));
    expect(onAcceptConversion).toHaveBeenCalledTimes(1);
  });
});

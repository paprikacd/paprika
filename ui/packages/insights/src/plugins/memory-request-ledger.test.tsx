// @vitest-environment jsdom
import { afterEach, describe, expect, it, vi } from "vitest";
import { cleanup, fireEvent, render, screen, within } from "@testing-library/react";
import type { QueryResult, Widget } from "../schema";
import { DashboardTimeZoneProvider } from "../dashboard-time-zone";
import { DashboardWindowProvider } from "../dashboard-window";
import { KubernetesResourceBars } from "./kubernetes-widgets";
import {
  formatRatioPercent,
  MEMORY_REQUEST_LIMIT_NOTICE,
  memoryRequestLedger,
  toMiB,
} from "./memory-request-ledger-data";
import { MemoryRequestLedger } from "./memory-request-ledger";

afterEach(cleanup);

const MIB = 1024 * 1024;
const T_START = Date.UTC(2026, 10, 11, 9, 30, 0);
const T_END = Date.UTC(2026, 10, 11, 10, 30, 0);
const MIN = 60_000;

/**
 * Exact Study 07 fixture (#261):
 * - telemetry-exporter-78d94f86c5-k2v9x: 942 / 200 MiB = 471.0% (Above request)
 * - search-indexer-6d7c8b95b7-r4p2z:     772 / 300 MiB = 257.3% (Above request)
 * - checkout-api-7f6b9c4d8-r2x7m:        615 / 400 MiB = 153.8% (Above request, history gap 09:56–10:03)
 * - idle-worker-648f9d87b6-t5n2v:          0 / 400 MiB = 0.0%   (Observed zero)
 * - queue-runner-5c9f86d7d8-p7m3q:       304 / Not set = —      (Request absent)
 * - batch-worker-76c8b97f46-v2k9m:       128 / 0       = —      (Zero request)
 * - cache-reader-55b9f7846d-h6w2n: No sample / 256     = —      (Usage unavailable)
 */
function study07Fixture(): QueryResult {
  const checkoutHistory: { timestamp: number; value: number | null }[] = [];
  for (let m = 0; m <= 60; m++) {
    const ts = T_START + m * MIN;
    if (m >= 26 && m <= 33) {
      checkoutHistory.push({ timestamp: ts, value: null });
    } else {
      const mib = 450 + Math.round((165 * m) / 60);
      checkoutHistory.push({ timestamp: ts, value: (m === 60 ? 615 : mib) * MIB });
    }
  }

  return {
    series: [
      // Deliberately shuffled input order to prove deterministic descending ratio sorting.
      {
        name: "memory-usage",
        labels: { signal: "memory-usage", pod: "idle-worker-648f9d87b6-t5n2v", namespace: "commerce" },
        points: [{ timestamp: T_END, value: 0 }],
      },
      {
        name: "memory-request",
        labels: { signal: "memory-request", pod: "idle-worker-648f9d87b6-t5n2v", namespace: "commerce" },
        points: [{ timestamp: T_END, value: 400 * MIB }],
      },
      {
        name: "memory-usage",
        labels: { signal: "memory-usage", pod: "checkout-api-7f6b9c4d8-r2x7m", namespace: "commerce" },
        points: checkoutHistory,
      },
      {
        name: "memory-request",
        labels: { signal: "memory-request", pod: "checkout-api-7f6b9c4d8-r2x7m", namespace: "commerce" },
        points: [
          { timestamp: T_START, value: 400 * MIB },
          { timestamp: T_END, value: 400 * MIB },
        ],
      },
      {
        name: "memory-usage",
        labels: { signal: "memory-usage", pod: "telemetry-exporter-78d94f86c5-k2v9x", namespace: "observability" },
        points: [{ timestamp: T_END, value: 942 * MIB }],
      },
      {
        name: "memory-request",
        labels: { signal: "memory-request", pod: "telemetry-exporter-78d94f86c5-k2v9x", namespace: "observability" },
        points: [{ timestamp: T_END, value: 200 * MIB }],
      },
      {
        name: "memory-usage",
        labels: { signal: "memory-usage", pod: "search-indexer-6d7c8b95b7-r4p2z", namespace: "search" },
        points: [{ timestamp: T_END, value: 772 * MIB }],
      },
      {
        name: "memory-request",
        labels: { signal: "memory-request", pod: "search-indexer-6d7c8b95b7-r4p2z", namespace: "search" },
        points: [{ timestamp: T_END, value: 300 * MIB }],
      },
      {
        name: "memory-usage",
        labels: { signal: "memory-usage", pod: "queue-runner-5c9f86d7d8-p7m3q", namespace: "jobs" },
        points: [{ timestamp: T_END, value: 304 * MIB }],
      },
      {
        name: "memory-usage",
        labels: { signal: "memory-usage", pod: "batch-worker-76c8b97f46-v2k9m", namespace: "jobs" },
        points: [{ timestamp: T_END, value: 128 * MIB }],
      },
      {
        name: "memory-request",
        labels: { signal: "memory-request", pod: "batch-worker-76c8b97f46-v2k9m", namespace: "jobs" },
        points: [{ timestamp: T_END, value: 0 }],
      },
      {
        name: "memory-usage",
        labels: { signal: "memory-usage", pod: "cache-reader-55b9f7846d-h6w2n", namespace: "cache" },
        points: [{ timestamp: T_END, value: null }],
      },
      {
        name: "memory-request",
        labels: { signal: "memory-request", pod: "cache-reader-55b9f7846d-h6w2n", namespace: "cache" },
        points: [{ timestamp: T_END, value: 256 * MIB }],
      },
    ],
  };
}

function makeWidget(config: Widget["config"] = { displayMode: "memory-request-ledger" }): Widget {
  return {
    id: "w-memory-ledger",
    title: "Memory request comparison",
    type: "plugin",
    pluginId: "kubernetes-resource-bars",
    dataKind: "metrics",
    providerId: "prom",
    query: "memory",
    unit: "",
    layout: { x: 0, y: 0, w: 12, h: 8 },
    config,
  };
}

describe("memoryRequestLedger pure adapter (#261 / Study 07)", () => {
  it("computes exact Study 07 ratios sorted descending and distinguishes all unavailable/zero states", () => {
    const { model, issues } = memoryRequestLedger(study07Fixture());
    expect(issues).toEqual([]);
    expect(model.totalPods).toBe(7);
    expect(model.aboveRequestCount).toBe(3);
    expect(model.unavailableRatioCount).toBe(3);
    expect(model.scaleMaxPercent).toBe(500);
    expect(model.referencePercent).toBe(100);
    expect(model.referencePositionPercent).toBeCloseTo(20, 4);
    expect(model.ticks).toEqual([0, 100, 250, 500]);

    expect(model.validRows.map(r => [r.pod, formatRatioPercent(r.ratioPercent), r.state])).toEqual([
      ["telemetry-exporter-78d94f86c5-k2v9x", "471.0%", "above_request"],
      ["search-indexer-6d7c8b95b7-r4p2z", "257.3%", "above_request"],
      ["checkout-api-7f6b9c4d8-r2x7m", "153.8%", "above_request"],
      ["idle-worker-648f9d87b6-t5n2v", "0.0%", "observed_zero"],
    ]);

    expect(model.unavailableRows.map(r => [r.pod, r.usedMiB, r.requestMiB, r.ratioPercent, r.state])).toEqual([
      ["queue-runner-5c9f86d7d8-p7m3q", 304, null, null, "request_absent"],
      ["batch-worker-76c8b97f46-v2k9m", 128, 0, null, "zero_request"],
      ["cache-reader-55b9f7846d-h6w2n", null, 256, null, "usage_unavailable"],
    ]);

    // Checkout pod retains its exact history gap (09:56–10:03 UTC).
    const checkout = model.validRows.find(r => r.pod === "checkout-api-7f6b9c4d8-r2x7m");
    expect(checkout?.gaps).toEqual([{ startMs: T_START + 26 * MIN, endMs: T_START + 33 * MIN }]);
  });

  it("rejects non-pod workload aggregates instead of mixing pod and workload grains", () => {
    const mixed: QueryResult = {
      series: [
        ...study07Fixture().series!,
        {
          name: "memory-usage",
          labels: { signal: "memory-usage", deployment: "checkout-api", namespace: "commerce" },
          points: [{ timestamp: T_END, value: 1800 * MIB }],
        },
      ],
    };
    const { model, issues } = memoryRequestLedger(mixed);
    expect(model.totalPods).toBe(7);
    expect(model.excludedAggregates).toBe(1);
    expect(issues.some(i => /pod-grain only/i.test(i.message))).toBe(true);
  });

  it("converts compatible MiB/GiB/bytes units and rejects incompatible units", () => {
    expect(toMiB(1024 * 1024, "B").mib).toBeCloseTo(1, 6);
    expect(toMiB(2, "GiB").mib).toBe(2048);
    expect(toMiB(615, "MiB").mib).toBe(615);
    expect(toMiB(4, "cores").mib).toBeNull();
    expect(toMiB(4, "cores").error).toMatch(/not compatible/i);

    const incompatible: QueryResult = {
      series: [
        {
          name: "memory-usage",
          labels: { signal: "memory-usage", pod: "bad-unit-pod", unit: "cores" },
          points: [{ timestamp: T_END, value: 2 }],
        },
        {
          name: "memory-request",
          labels: { signal: "memory-request", pod: "bad-unit-pod", unit: "MiB" },
          points: [{ timestamp: T_END, value: 256 }],
        },
      ],
    };
    const { model, issues } = memoryRequestLedger(incompatible);
    expect(issues.some(i => /not compatible/i.test(i.message))).toBe(true);
    expect(model.rows[0].ratioPercent).toBeNull();
    expect(model.rows[0].state).toBe("usage_unavailable");
  });

  it("expands the shared linear scale when a pod exceeds 500% so all bars stay on one consistent scale", () => {
    const high: QueryResult = {
      series: [
        {
          name: "memory-usage",
          labels: { signal: "memory-usage", pod: "burst-pod-a", unit: "MiB" },
          points: [{ timestamp: T_END, value: 650 }],
        },
        {
          name: "memory-request",
          labels: { signal: "memory-request", pod: "burst-pod-a", unit: "MiB" },
          points: [{ timestamp: T_END, value: 100 }],
        },
      ],
    };
    const { model } = memoryRequestLedger(high);
    expect(model.scaleMaxPercent).toBe(700);
    expect(model.referencePositionPercent).toBeCloseTo(100 / 7, 4);
  });
});

describe("MemoryRequestLedger component (#261)", () => {
  it("renders full pod identities, consistent 0-500% scale with 100% reference line, non-interactive statuses, and limit disclaimer", () => {
    const longPod = "checkout-payment-reconciliation-worker-canary-7f6b9c4d8-abcdef12345";
    const fixture: QueryResult = {
      series: [
        ...study07Fixture().series!,
        {
          name: "memory-usage",
          labels: { signal: "memory-usage", pod: longPod, namespace: "commerce-payments" },
          points: [{ timestamp: T_END, value: 200 * MIB }],
        },
        {
          name: "memory-request",
          labels: { signal: "memory-request", pod: longPod, namespace: "commerce-payments" },
          points: [{ timestamp: T_END, value: 400 * MIB }],
        },
      ],
    };

    const { container } = render(
      <DashboardTimeZoneProvider timeZone="UTC">
        <DashboardWindowProvider value={{ rangeStart: T_START, rangeEnd: T_END, apply: vi.fn() }}>
          <KubernetesResourceBars widget={makeWidget()} result={fixture} />
        </DashboardWindowProvider>
      </DashboardTimeZoneProvider>,
    );

    // Full pod identity including very long name rendered verbatim without truncation.
    expect(screen.getByText(longPod)).toBeTruthy();
    expect(screen.getByText("telemetry-exporter-78d94f86c5-k2v9x")).toBeTruthy();

    // Exact Study 07 ratios in descending order + within-request 50.0% + observed zero 0.0%.
    const rows = Array.from(container.querySelectorAll("tr[data-pod-row]"));
    expect(rows.map(tr => tr.getAttribute("data-pod-row"))).toEqual([
      "telemetry-exporter-78d94f86c5-k2v9x",
      "search-indexer-6d7c8b95b7-r4p2z",
      "checkout-api-7f6b9c4d8-r2x7m",
      longPod,
      "idle-worker-648f9d87b6-t5n2v",
      "queue-runner-5c9f86d7d8-p7m3q",
      "batch-worker-76c8b97f46-v2k9m",
      "cache-reader-55b9f7846d-h6w2n",
    ]);

    // Every valid bar uses the exact same shared 0–500% linear scale and 20.00% (100/500) reference line.
    const tracks = Array.from(container.querySelectorAll("[data-scale-max]"));
    expect(tracks).toHaveLength(5);
    for (const track of tracks) {
      expect(track.getAttribute("data-scale-max")).toBe("500");
      expect(track.getAttribute("data-reference-pct")).toBe("20.00");
      const refLine = track.querySelector('[data-reference-line="100%"]') as HTMLElement;
      expect(refLine.style.left).toBe("20%");
    }

    // Observed zero has a distinct hairline bar; unavailable rows render "—" with no bar.
    const zeroRow = container.querySelector('tr[data-pod-row="idle-worker-648f9d87b6-t5n2v"]')!;
    expect(zeroRow.querySelector('[data-observed-zero="true"]')).toBeTruthy();
    expect(within(zeroRow as HTMLElement).getByText("0.0%")).toBeTruthy();
    expect(within(zeroRow as HTMLElement).getByText("Observed zero")).toBeTruthy();

    for (const pod of [
      "queue-runner-5c9f86d7d8-p7m3q",
      "batch-worker-76c8b97f46-v2k9m",
      "cache-reader-55b9f7846d-h6w2n",
    ]) {
      const tr = container.querySelector(`tr[data-pod-row="${pod}"]`)!;
      expect(tr.querySelector("[data-scale-max]")).toBeNull();
      expect(tr.querySelector(`[data-ratio-value="${pod}"]`)?.textContent).toBe("—");
    }

    // Status labels are plain non-interactive text spans (never buttons or focusable controls).
    const statusNodes = Array.from(container.querySelectorAll("span[data-state]"));
    expect(statusNodes.length).toBeGreaterThanOrEqual(8);
    for (const node of statusNodes) {
      expect(node.tagName).toBe("SPAN");
      expect(node.getAttribute("role")).toBeNull();
      expect(node.getAttribute("tabindex")).toBeNull();
    }

    // Explicit limit disclaimer present.
    expect(screen.getByText("Request is not a memory limit")).toBeTruthy();
    expect(screen.getByText(MEMORY_REQUEST_LIMIT_NOTICE)).toBeTruthy();
  });

  it("supports keyboard selection, selected-pod history with gap bands, sort controls, and Escape focus return", () => {
    const onActivate = vi.fn();
    const { container } = render(
      <DashboardTimeZoneProvider timeZone="UTC">
        <DashboardWindowProvider value={{ rangeStart: T_START, rangeEnd: T_END, apply: vi.fn() }}>
          <MemoryRequestLedger widget={makeWidget()} result={study07Fixture()} onActivate={onActivate} />
        </DashboardWindowProvider>
      </DashboardTimeZoneProvider>,
    );

    // Sort by pod name ascending and verify ordering updates.
    const sortSelect = screen.getByLabelText("Sort pods") as HTMLSelectElement;
    fireEvent.change(sortSelect, { target: { value: "pod_asc" } });
    const sortedValidPods = Array.from(container.querySelectorAll('tr[data-pod-row]'))
      .slice(0, 4)
      .map(tr => tr.getAttribute("data-pod-row"));
    expect(sortedValidPods).toEqual([
      "checkout-api-7f6b9c4d8-r2x7m",
      "idle-worker-648f9d87b6-t5n2v",
      "search-indexer-6d7c8b95b7-r4p2z",
      "telemetry-exporter-78d94f86c5-k2v9x",
    ]);

    // Select checkout-api pod via its row action button.
    const podButton = screen.getByRole("button", { name: /Inspect checkout-api-7f6b9c4d8-r2x7m/i });
    fireEvent.click(podButton);
    expect(podButton.getAttribute("aria-pressed")).toBe("true");

    const inspector = screen.getByRole("region", { name: /Selected pod inspection: checkout-api-7f6b9c4d8-r2x7m/i });
    const dl = inspector.querySelector("dl")!;
    expect(within(dl).getByText("615 MiB")).toBeTruthy();
    expect(within(dl).getByText("400 MiB")).toBeTruthy();
    expect(within(dl).getByText("153.8%")).toBeTruthy();
    expect(within(dl).getByText("not supplied")).toBeTruthy();
    expect(within(inspector).getByText("Selected pod memory history")).toBeTruthy();
    expect(inspector.querySelector("[data-history-gap]")).toBeTruthy();
    expect(inspector.querySelector('[data-request-reference="400"]')).toBeTruthy();

    // Open pod drilldown invokes host activation with exact pod/namespace context.
    fireEvent.click(within(inspector).getByRole("button", { name: "Open pod" }));
    expect(onActivate).toHaveBeenCalledWith(
      expect.objectContaining({
        series: "checkout-api-7f6b9c4d8-r2x7m",
        labels: { pod: "checkout-api-7f6b9c4d8-r2x7m", namespace: "commerce" },
      }),
    );

    // Escape closes the inspector and returns focus to the triggering pod button.
    fireEvent.keyDown(window, { key: "Escape" });
    expect(screen.queryByRole("region", { name: /Selected pod inspection/i })).toBeNull();
    expect(document.activeElement).toBe(podButton);
  });
});

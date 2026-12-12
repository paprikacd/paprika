// @vitest-environment jsdom
import { useState } from "react";
import { afterEach, describe, expect, it, vi } from "vitest";
import { cleanup, fireEvent, render, screen, within } from "@testing-library/react";
import { DashboardTimeZoneProvider } from "./dashboard-time-zone";
import { ChartDataInspector } from "./chart-data-inspector";
import {
  DockedCanvasLayout,
  DockedInspectionProvider,
  useDockedInspectionActions,
  type DockedObservation,
} from "./docked-inspector";
import { ObservationTooltip } from "./observation-tooltip";
import type { Widget } from "./schema";

afterEach(() => {
  cleanup();
  delete document.documentElement.dataset.motion;
  vi.restoreAllMocks();
});

const T_1017 = Date.UTC(2026, 10, 11, 10, 17, 0);
const T_1018 = Date.UTC(2026, 10, 11, 10, 18, 0);
const T_1019 = Date.UTC(2026, 10, 11, 10, 19, 0);
const T_1022 = Date.UTC(2026, 10, 11, 10, 22, 0);

const SAMPLE_WIDGET: Widget = {
  id: "w-latency",
  title: "Latency percentiles",
  type: "timeseries",
  dataKind: "metrics",
  providerId: "prom-prod",
  query: "checkout_latency_p95",
  unit: "ms",
  layout: { x: 0, y: 0, w: 12, h: 6 },
};

const SAMPLES = [
  { timestamp: T_1017, value: 221 },
  { timestamp: T_1018, value: 284 },
  { timestamp: T_1019, value: 234 },
  { timestamp: T_1022, value: null },
];

function Study08Harness({ narrow = false }: { narrow?: boolean }) {
  const dock = useDockedInspectionActions()!;
  const [hovered, setHovered] = useState(false);
  const [anchorEl, setAnchorEl] = useState<HTMLButtonElement | null>(null);
  const [exactOpen, setExactOpen] = useState(false);
  const [exactTs, setExactTs] = useState<number | undefined>(undefined);
  const [index, setIndex] = useState(1); // 10:18 UTC, 284 ms

  const makeObs = (idx: number, opener: HTMLElement | null): DockedObservation => {
    const sample = SAMPLES[idx];
    const observed = sample.value !== null;
    return {
      widgetId: SAMPLE_WIDGET.id,
      widgetTitle: SAMPLE_WIDGET.title,
      seriesIdentity: "checkout-api|p95",
      seriesLabel: "checkout-api · p95",
      timestamp: sample.timestamp,
      value: sample.value,
      formattedValue: observed ? `${sample.value} ms` : "No data",
      exactValue: observed ? `${sample.value}.0 ms` : "No data",
      unit: "ms",
      color: "#6d28d9",
      availability: observed ? "observed" : "missing",
      provenance: {
        coverage: "Window coverage 28/31 samples",
        scope: "checkout-api · Production",
        source: "prom-prod",
      },
      peers: [
        { seriesIdentity: "checkout-api|p50", label: "p50", formattedValue: "126 ms", exactValue: "126 ms", color: "#2563eb" },
        { seriesIdentity: "checkout-api|p99", label: "p99", formattedValue: "511 ms", exactValue: "511 ms", color: "#ea580c" },
      ],
      opener,
      canStepPrev: idx > 0,
      canStepNext: idx < SAMPLES.length - 1,
      onStep: (delta) => {
        const nextIdx = Math.max(0, Math.min(SAMPLES.length - 1, idx + delta));
        setIndex(nextIdx);
        dock.pin(makeObs(nextIdx, opener));
      },
      onOpenExactData: () => {
        setExactTs(sample.timestamp);
        setExactOpen(true);
      },
    };
  };

  return (
    <DockedCanvasLayout narrow={narrow}>
      <div>
        <button
          ref={setAnchorEl}
          type="button"
          onPointerEnter={() => setHovered(true)}
          onPointerLeave={() => setHovered(false)}
          onClick={(e) => {
            setHovered(false);
            dock.pin(makeObs(index, e.currentTarget));
          }}
        >
          Select 10:18 observation
        </button>
        <button
          type="button"
          onClick={() => dock.reconcile(SAMPLE_WIDGET.id, null)}
        >
          Simulate refresh drop
        </button>
        <button
          type="button"
          onClick={() =>
            dock.reconcile(SAMPLE_WIDGET.id, {
              ...makeObs(index, anchorEl),
              value: 291,
              formattedValue: "291 ms",
              exactValue: "291.4 ms",
            })
          }
        >
          Simulate refresh update
        </button>

        {hovered && anchorEl && (
          <ObservationTooltip
            id="transient-preview"
            anchor={anchorEl}
            pinned={false}
            onDismiss={() => setHovered(false)}
          >
            <span>284 ms · transient hover</span>
          </ObservationTooltip>
        )}

        <ChartDataInspector
          widget={SAMPLE_WIDGET}
          series={[{ name: "p95", labels: { service: "checkout-api" }, points: SAMPLES }]}
          externalOpen={exactOpen ? true : undefined}
          onExternalClose={() => setExactOpen(false)}
          highlightTimestamp={exactTs}
        />
      </div>
    </DockedCanvasLayout>
  );
}

describe("DockedInspectionProvider and DockedInspectorPanel (#258 / Study 08)", () => {
  it("separates transient tooltip semantics from pinned region semantics, exposes immediate values, steps observations, and returns focus on Escape/Clear", () => {
    render(
      <DashboardTimeZoneProvider timeZone="UTC">
        <DockedInspectionProvider>
          <Study08Harness narrow={false} />
        </DockedInspectionProvider>
      </DashboardTimeZoneProvider>,
    );

    const trigger = screen.getByRole("button", { name: "Select 10:18 observation" });

    // Transient hover renders passive role="tooltip" with data-inspection-mode="transient".
    fireEvent.pointerEnter(trigger);
    const transient = screen.getByRole("tooltip");
    expect(transient).toHaveAttribute("data-inspection-mode", "transient");
    expect(transient).toHaveTextContent("284 ms · transient hover");

    // Clicking pins to the host-owned docked desktop inspector with role="region" (never role="tooltip").
    fireEvent.click(trigger);
    expect(screen.queryByRole("tooltip")).toBeNull();
    const region = screen.getByRole("region", { name: /Pinned observation inspector: Latency percentiles/i });
    expect(region).toHaveAttribute("data-dock-layout", "desktop");
    expect(within(region).getByText("284 ms")).toBeTruthy();
    expect(within(region).getByText("Exact: 284.0 ms")).toBeTruthy();
    expect(within(region).getByText("Observed")).toBeTruthy();
    expect(within(region).getByText("Window coverage 28/31 samples")).toBeTruthy();
    expect(within(region).getByText("checkout-api · Production")).toBeTruthy();
    expect(within(region).getByText("126 ms")).toBeTruthy();
    expect(within(region).getByText("511 ms")).toBeTruthy();

    // Stepping Next moves immediately to 10:19 (234 ms) and then 10:22 (Missing).
    fireEvent.click(within(region).getByRole("button", { name: "Next" }));
    expect(within(region).getByText("234 ms")).toBeTruthy();
    fireEvent.click(within(region).getByRole("button", { name: "Next" }));
    expect(within(region).getByText("Missing")).toBeTruthy();
    expect(within(region).getByText("No data")).toBeTruthy();

    // Stepping Previous returns to 10:19.
    fireEvent.click(within(region).getByRole("button", { name: "Previous" }));
    expect(within(region).getByText("234 ms")).toBeTruthy();

    // Escape dismisses the docked inspector and returns focus to the triggering control.
    fireEvent.keyDown(window, { key: "Escape" });
    expect(screen.queryByRole("region", { name: /Pinned observation inspector/i })).toBeNull();
    expect(document.activeElement).toBe(trigger);

    // Re-pin and verify reachable Clear selection button also dismisses and restores focus.
    fireEvent.click(trigger);
    const reopened = screen.getByRole("region", { name: /Pinned observation inspector/i });
    fireEvent.click(within(reopened).getByRole("button", { name: "Clear selection" }));
    expect(screen.queryByRole("region", { name: /Pinned observation inspector/i })).toBeNull();
    expect(document.activeElement).toBe(trigger);
  });

  it("preserves pinned selection identity across desktop -> 390px narrow reflow and settles synchronously under reduced motion", () => {
    document.documentElement.dataset.motion = "reduced";
    const { rerender } = render(
      <DashboardTimeZoneProvider timeZone="UTC">
        <DockedInspectionProvider>
          <Study08Harness narrow={false} />
        </DockedInspectionProvider>
      </DashboardTimeZoneProvider>,
    );

    fireEvent.click(screen.getByRole("button", { name: "Select 10:18 observation" }));
    const desktopPanel = screen.getByRole("region", { name: /Pinned observation inspector/i });
    expect(desktopPanel).toHaveAttribute("data-dock-layout", "desktop");
    expect(desktopPanel).toHaveAttribute("data-transition-phase", "entered");
    expect(desktopPanel).toHaveAttribute("data-observation-series", "checkout-api|p95");
    expect(desktopPanel).toHaveAttribute("data-observation-timestamp", String(T_1018));

    // Reflow to 390px narrow mode without losing selection identity or values.
    rerender(
      <DashboardTimeZoneProvider timeZone="UTC">
        <DockedInspectionProvider>
          <Study08Harness narrow={true} />
        </DockedInspectionProvider>
      </DashboardTimeZoneProvider>,
    );

    const narrowPanel = screen.getByRole("region", { name: /Pinned observation inspector/i });
    expect(narrowPanel).toHaveAttribute("data-dock-layout", "narrow");
    expect(narrowPanel).toHaveAttribute("data-observation-series", "checkout-api|p95");
    expect(narrowPanel).toHaveAttribute("data-observation-timestamp", String(T_1018));
    expect(within(narrowPanel).getByText("284 ms")).toBeTruthy();
  });

  it("reconciles refreshed observations cleanly and announces when a new result drops the selected observation", () => {
    render(
      <DashboardTimeZoneProvider timeZone="UTC">
        <DockedInspectionProvider>
          <Study08Harness narrow={false} />
        </DockedInspectionProvider>
      </DashboardTimeZoneProvider>,
    );

    fireEvent.click(screen.getByRole("button", { name: "Select 10:18 observation" }));
    const region = screen.getByRole("region", { name: /Pinned observation inspector/i });
    expect(within(region).getByText("284 ms")).toBeTruthy();

    // Reconciled update keeps selection open with updated exact value.
    fireEvent.click(screen.getByRole("button", { name: "Simulate refresh update" }));
    expect(within(region).getByText("291 ms")).toBeTruthy();
    expect(within(region).getByText("Exact: 291.4 ms")).toBeTruthy();

    // Refresh drop clears selection and renders an explicit polite status notice.
    fireEvent.click(screen.getByRole("button", { name: "Simulate refresh drop" }));
    expect(screen.queryByRole("region", { name: /Pinned observation inspector/i })).toBeNull();
    const notice = screen.getByRole("status");
    expect(notice).toHaveAttribute("data-selection-cleared-notice", "refresh");
    expect(notice).toHaveTextContent(/Selection cleared after refresh/i);
  });

  it("opens the exact-data table from the docked inspector with Observed/Missing availability and highlighted selected timestamp", () => {
    // jsdom <dialog> does not implement showModal/close natively.
    HTMLDialogElement.prototype.showModal = vi.fn(function (this: HTMLDialogElement) {
      this.setAttribute("open", "");
    });
    HTMLDialogElement.prototype.close = vi.fn(function (this: HTMLDialogElement) {
      this.removeAttribute("open");
    });

    render(
      <DashboardTimeZoneProvider timeZone="UTC">
        <DockedInspectionProvider>
          <Study08Harness narrow={false} />
        </DockedInspectionProvider>
      </DashboardTimeZoneProvider>,
    );

    fireEvent.click(screen.getByRole("button", { name: "Select 10:18 observation" }));
    const region = screen.getByRole("region", { name: /Pinned observation inspector/i });
    fireEvent.click(within(region).getByRole("button", { name: "Exact data" }));

    const dialog = screen.getByRole("dialog");
    expect(within(dialog).getByText("Availability")).toBeTruthy();
    const highlighted = dialog.querySelector('tr[data-selected-row="true"]');
    expect(highlighted).toBeTruthy();
    expect(highlighted).toHaveTextContent("284 ms");
    expect(highlighted).toHaveTextContent("Observed");

    // Missing sample at 10:22 is explicitly labelled Missing rather than zero.
    const missingCell = dialog.querySelector('td[data-observation-availability="missing"]');
    expect(missingCell).toHaveTextContent("Missing");
  });

  it("disables docking context and marks the shell display:contents without remounting the canvas across focus transitions", () => {
    function ContextProbe() {
      const dock = useDockedInspectionActions();
      return <div data-testid="dock-context">{dock ? "active" : "disabled"}</div>;
    }

    const { container, rerender } = render(
      <DockedInspectionProvider scopeKey="dash-1" disabled={false}>
        <DockedCanvasLayout narrow={false} disabled={false}>
          <div data-testid="dashboard-canvas">
            <ContextProbe />
          </div>
        </DockedCanvasLayout>
      </DockedInspectionProvider>,
    );

    const canvasNode = screen.getByTestId("dashboard-canvas");
    const shell = container.querySelector("[data-dock-shell]");
    expect(shell).not.toBeNull();
    expect(shell).not.toHaveAttribute("data-dock-disabled");
    expect(screen.getByTestId("dock-context")).toHaveTextContent("active");

    rerender(
      <DockedInspectionProvider scopeKey="dash-1" disabled={true}>
        <DockedCanvasLayout narrow={false} disabled={true}>
          <div data-testid="dashboard-canvas">
            <ContextProbe />
          </div>
        </DockedCanvasLayout>
      </DockedInspectionProvider>,
    );

    expect(screen.getByTestId("dashboard-canvas")).toBe(canvasNode);
    expect(shell).toHaveAttribute("data-dock-disabled", "true");
    expect(screen.getByTestId("dock-context")).toHaveTextContent("disabled");

    rerender(
      <DockedInspectionProvider scopeKey="dash-1" disabled={false}>
        <DockedCanvasLayout narrow={false} disabled={false}>
          <div data-testid="dashboard-canvas">
            <ContextProbe />
          </div>
        </DockedCanvasLayout>
      </DockedInspectionProvider>,
    );

    expect(screen.getByTestId("dashboard-canvas")).toBe(canvasNode);
    expect(shell).not.toHaveAttribute("data-dock-disabled");
    expect(screen.getByTestId("dock-context")).toHaveTextContent("active");
  });
});

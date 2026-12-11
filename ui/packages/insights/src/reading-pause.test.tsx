import { act, cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react";
import { useRef, useState } from "react";
import { afterEach, describe, expect, it, vi } from "vitest";
import { AttentionStoreProvider, useAttentionPublisher } from "./attention-store";
import { AttentionStrip, refreshLabel } from "./attention-strip";
import { DashboardTimeZoneProvider } from "./dashboard-time-zone";
import { MOTION_PROPERTY_OWNERS, useOwnedTransition } from "./motion-ownership";
import { useWidgetQuery, type QueryFetcher } from "./query";
import { ReadingPauseButton, ReadingPauseProvider, useReadingPause } from "./reading-pause";
import type { QueryResult, Widget } from "./schema";

afterEach(() => {
  cleanup();
  delete document.documentElement.dataset.motion;
  vi.useRealTimers();
});

const metricWidget: Widget = {
  id: "w-cpu",
  title: "CPU usage",
  type: "timeseries",
  providerId: "prometheus",
  query: "cpu_usage",
  unit: "%",
  layout: { x: 0, y: 0, w: 6, h: 4 },
};

function QueryHost({ fetcher, start, end }: { fetcher: QueryFetcher; start: number; end: number }) {
  const { paused } = useReadingPause();
  const q = useWidgetQuery(metricWidget, {
    fetcher,
    start,
    end,
    step: 60,
    enabled: true,
    paused,
  });
  return (
    <div>
      <span data-testid="loading">{String(q.loading)}</span>
      <span data-testid="value">{q.data?.series?.[0]?.points[0]?.value ?? "none"}</span>
    </div>
  );
}

function StripWithReadingPause() {
  const [paused, setPaused] = useState(false);
  const onResume = vi.fn();
  const ref = useRef<HTMLDivElement>(null);
  return (
    <DashboardTimeZoneProvider timeZone="UTC">
      <ReadingPauseProvider paused={paused} setPaused={setPaused} onResume={onResume}>
        <AttentionStoreProvider>
          <ReadingPauseButton />
          <StripSeeder />
          <AttentionStrip widgets={[{ id: "w-cpu" }]} scopeRef={ref} autoRefresh={{ mode: "every", seconds: 30 }} />
          <div ref={ref} />
        </AttentionStoreProvider>
      </ReadingPauseProvider>
    </DashboardTimeZoneProvider>
  );
}

function StripSeeder() {
  const pub = useAttentionPublisher();
  if (pub) {
    // Minimal seed so strip shows settled status
  }
  return null;
}

describe("#262 session reading pause", () => {
  it("freezes the displayed reading snapshot with visible frozen time and Resume without mutating saved refresh config", () => {
    const initialSearch = window.location.search;
    render(<StripWithReadingPause />);

    const pauseBtn = screen.getByRole("button", { name: "Pause live updates" });
    expect(pauseBtn).toHaveAttribute("aria-pressed", "false");
    expect(screen.getByText("Refreshes every 30 s")).toBeInTheDocument();

    fireEvent.click(pauseBtn);

    expect(screen.getByRole("button", { name: "Resume live updates" })).toHaveAttribute("aria-pressed", "true");
    expect(screen.getByText(/Frozen at \d{2}:\d{2}:\d{2}/)).toBeInTheDocument();
    const strip = screen.getByLabelText("Dashboard attention");
    expect(strip).toHaveAttribute("data-reading-paused", "true");
    // Session pause never mutates the URL query string.
    expect(window.location.search).toBe(initialSearch);

    // Inline Resume restores live updates.
    fireEvent.click(screen.getByRole("button", { name: "Resume live reading" }));
    expect(screen.getByText("Refreshes every 30 s")).toBeInTheDocument();
    expect(strip).not.toHaveAttribute("data-reading-paused");
  });

  it("aborts in-flight fetches on pause, preserves known evidence with zero skeleton drop, and refreshes on resume", async () => {
    let abortSignal: AbortSignal | undefined;
    let call = 0;
    const fetcher: QueryFetcher = vi.fn((_req, signal) => {
      call++;
      if (call === 1) {
        return Promise.resolve<QueryResult>({
          series: [{ name: "cpu", labels: {}, points: [{ timestamp: 1000, value: 42 }] }],
        });
      }
      if (call === 2) {
        abortSignal = signal;
        return new Promise<QueryResult>(() => {});
      }
      return Promise.resolve<QueryResult>({
        series: [{ name: "cpu", labels: {}, points: [{ timestamp: 2000, value: 77 }] }],
      });
    });

    function Harness() {
      const [paused, setPaused] = useState(false);
      const [end, setEnd] = useState(1000);
      return (
        <ReadingPauseProvider paused={paused} setPaused={setPaused} onResume={() => setEnd((e) => e + 60)}>
          <ReadingPauseButton />
          <button type="button" onClick={() => setEnd((e) => e + 30)}>Advance</button>
          <QueryHost fetcher={fetcher} start={0} end={end} />
        </ReadingPauseProvider>
      );
    }

    render(<Harness />);
    await waitFor(() => expect(screen.getByTestId("value")).toHaveTextContent("42"));

    // Start a second in-flight fetch, then immediately Pause.
    fireEvent.click(screen.getByRole("button", { name: "Advance" }));
    await waitFor(() => expect(call).toBe(2));
    fireEvent.click(screen.getByRole("button", { name: "Pause live updates" }));

    expect(abortSignal?.aborted).toBe(true);
    // Known evidence stays visible and loading settles false immediately.
    expect(screen.getByTestId("value")).toHaveTextContent("42");
    expect(screen.getByTestId("loading")).toHaveTextContent("false");

    // Resuming advances and fetches fresh evidence.
    fireEvent.click(screen.getByRole("button", { name: "Resume live updates" }));
    await waitFor(() => expect(screen.getByTestId("value")).toHaveTextContent("77"));
  });

  it("formats paused refresh labels with explicit frozen time in the dashboard timezone", () => {
    const label = refreshLabel({ mode: "paused", frozenAt: Date.UTC(2026, 10, 11, 10, 18, 45) }, "UTC");
    expect(label).toContain("Frozen at 10:18:45");
    expect(label).toContain("UTC");
  });
});

describe("#262 purposeful motion ownership", () => {
  it("assigns one owner per animated property and keeps measured evidence & crosshairs immediate", () => {
    expect(MOTION_PROPERTY_OWNERS.measuredEvidence.owner).toBe("immediate");
    expect(MOTION_PROPERTY_OWNERS.measuredEvidence.properties).toEqual([]);
    expect(MOTION_PROPERTY_OWNERS.crosshairAndSelection.owner).toBe("immediate");
    expect(MOTION_PROPERTY_OWNERS.chartPathEntrance.replaysOnRefresh).toBe(false);
    expect(MOTION_PROPERTY_OWNERS.inspectorDockTransition.owner).toBe("useOwnedTransition");
  });

  it("reaches exact final state synchronously under reduced motion and leaves zero orphan timers on rapid reversal or unmount", () => {
    vi.useFakeTimers();

    function TransitionProbe({ open }: { open: boolean }) {
      const state = useOwnedTransition(open, { durationMs: 160 });
      return <div data-testid="probe" data-mounted={String(state.mounted)} data-phase={state.phase} data-reduced={String(state.reduced)} />;
    }

    // Normal motion: rapid open -> close -> open reversal cleans up cleanly; unmount leaves zero active timers.
    const { rerender, unmount } = render(<TransitionProbe open={false} />);
    expect(screen.getByTestId("probe")).toHaveAttribute("data-phase", "exited");
    rerender(<TransitionProbe open={true} />);
    rerender(<TransitionProbe open={false} />);
    expect(screen.getByTestId("probe")).toHaveAttribute("data-phase", "exiting");
    rerender(<TransitionProbe open={true} />);
    act(() => { vi.advanceTimersByTime(200); });
    unmount();
    expect(vi.getTimerCount()).toBe(0);

    // Reduced motion: reaches exact final layout synchronously with zero timers.
    document.documentElement.dataset.motion = "reduced";
    const reducedView = render(<TransitionProbe open={false} />);
    expect(screen.getByTestId("probe")).toHaveAttribute("data-phase", "exited");
    expect(screen.getByTestId("probe")).toHaveAttribute("data-reduced", "true");
    reducedView.rerender(<TransitionProbe open={true} />);
    expect(screen.getByTestId("probe")).toHaveAttribute("data-phase", "entered");
    expect(screen.getByTestId("probe")).toHaveAttribute("data-mounted", "true");
    expect(vi.getTimerCount()).toBe(0);
    reducedView.unmount();
  });
});

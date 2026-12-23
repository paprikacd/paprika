import { cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import type { Widget } from "./schema";

// The trace dialog chunk fails while `failures.count` is above zero. Reading the export rejects the lazy import, as a
// failed chunk does (see geographic-plot-failure.test.tsx).
const failures = vi.hoisted(() => ({ count: 0 }));
vi.mock("./trace-dialog", async (original) => {
  const real = await original<typeof import("./trace-dialog")>();
  return {
    get TraceDialog() {
      if (failures.count > 0) {
        failures.count--;
        throw new Error("Failed to load chunk trace-dialog");
      }
      return real.TraceDialog;
    },
  };
});

type Prefetch = (load: () => Promise<unknown>, connection?: { saveData?: boolean }) => () => void;
const prefetch = vi.hoisted(() => ({ run: false, settled: undefined as Promise<unknown> | undefined }));
vi.mock("./idle-prefetch", async (original) => ({
  ...(await original<typeof import("./idle-prefetch")>()),
  // Runs the warm-up at once (when asked to), so a test can fail it before the trace is opened.
  prefetchModuleWhenIdle: vi.fn<Prefetch>((load) => {
    if (prefetch.run) prefetch.settled = load().catch(() => undefined);
    return () => undefined;
  }),
}));

const trace = { traceId: "a".repeat(32), service: "api", operation: "GET /orders", durationMs: 12, startTime: 1000, status: "ok" };
const widget: Widget = { id: "traces", title: "Traces", type: "traces", providerId: "traces", query: "traces", unit: "", layout: { x: 0, y: 0, w: 6, h: 4 } } as Widget;

// React.lazy keeps a rejected load for the module's life, so each test renders a fresh copy of the renderers.
let WidgetVisualization: typeof import("./charts").WidgetVisualization;
beforeEach(async () => {
  vi.resetModules();
  ({ WidgetVisualization } = await import("./charts"));
  failures.count = 0;
  prefetch.run = false;
  prefetch.settled = undefined;
  vi.spyOn(console, "error").mockImplementation(() => undefined);
});
afterEach(() => {
  cleanup();
  vi.restoreAllMocks();
});

describe("the lazily loaded trace dialog", () => {
  it("contains a failed chunk in the lazy-panel failure, with a reload, not the widget configuration error", async () => {
    failures.count = Number.POSITIVE_INFINITY;
    render(<WidgetVisualization widget={widget} result={{ traces: [trace] }} />);
    fireEvent.click(screen.getByRole("button", { name: "Waterfall" }));
    expect(await screen.findByRole("heading", { name: "Trace detail did not load" }, { timeout: 10000 })).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Reload the page" })).toBeInTheDocument();
    expect(screen.queryByText("Widget could not render")).not.toBeInTheDocument();
    // The list stays mounted, and going back closes the failure.
    expect(screen.getByText("GET /orders")).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "Back to dashboard" }));
    expect(screen.queryByRole("alert")).not.toBeInTheDocument();
  });

  it("opens the dialog after a warm-up that failed, because a failed prefetch is not kept", async () => {
    failures.count = 1;
    prefetch.run = true;
    render(<WidgetVisualization widget={widget} result={{ traces: [trace] }} />);
    await prefetch.settled;
    expect(failures.count).toBe(0);
    fireEvent.click(screen.getByRole("button", { name: "Waterfall" }));
    // The first import of the dialog module is transformed on demand, which can take over a second.
    await waitFor(() => expect(screen.getByRole("button", { name: "Close trace detail" })).toBeInTheDocument(), { timeout: 10000 });
    expect(screen.queryByRole("alert")).not.toBeInTheDocument();
  });

  it("paints the waterfall view on first render, without a loading state", () => {
    render(<WidgetVisualization widget={{ ...widget, options: { traceView: "waterfall" } }} result={{ traces: [trace] }} />);
    expect(screen.queryByText("Loading waterfall…")).not.toBeInTheDocument();
    expect(document.querySelector("[data-trace-view='waterfall']")).not.toBeNull();
    expect(screen.getByRole("group", { name: "Select trace waterfall" })).toBeInTheDocument();
  });

  it("scrolls the inline waterfall in a named region a keyboard can reach", async () => {
    const { TraceFetcherProvider } = await import("./trace-fetcher");
    const spans = [{ spanId: "root", service: "api", operation: "GET /orders", startTime: 1000, durationMs: 12, status: "ok" }];
    render(<TraceFetcherProvider fetchTrace={async () => ({ spans })}><WidgetVisualization widget={{ ...widget, options: { traceView: "waterfall" } }} result={{ traces: [trace] }} /></TraceFetcherProvider>);
    const region = screen.getByRole("region", { name: "Traces waterfall" });
    expect(region).toHaveAttribute("tabindex", "0");
    expect(region.className).toContain("overflow-auto");
    await waitFor(() => expect(region.querySelector("[aria-label='Trace timeline']")).not.toBeNull());
  });

  it("draws no spans the source did not return", async () => {
    render(<WidgetVisualization widget={{ ...widget, options: { traceView: "waterfall" } }} result={{ traces: [trace] }} />);
    expect(screen.getByText("The spans of this trace cannot be read from here.")).toBeInTheDocument();
    expect(document.querySelector("[data-span-id]")).toBeNull();
  });
});

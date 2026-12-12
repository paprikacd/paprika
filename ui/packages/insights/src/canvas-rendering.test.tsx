import { act, cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react";
import { afterEach, expect, it, vi } from "vitest";
import type { ReactNode } from "react";
import type { Layout } from "react-grid-layout";
import { DashboardCanvas, type PreviewFootprints } from "./canvas";
import { useDockedInspectionActions } from "./docked-inspector";
import { tileFootprint } from "./responsive-layout";
import { exampleDashboard, exampleProviders } from "./example";
import type { QueryResult, Widget } from "./schema";

const probe = vi.hoisted(() => ({
  render: vi.fn(), layout: [] as Layout, width: 1100,
  containerRef: undefined as undefined | { current: HTMLDivElement | null },
  resizeConfig: undefined as { enabled: boolean; handles: string[] } | undefined,
  onResizeStart: undefined as undefined | ((...args: unknown[]) => void),
}));
vi.mock("./charts", () => ({
  WidgetVisualization: (props: { widget: Widget; result?: QueryResult }) => {
    const dock = useDockedInspectionActions();
    probe.render(props);
    return (
      <>
        <output data-testid="reading">{props.result?.series?.[0].points[0].value}</output>
        <span data-testid="dock-state">{dock ? "active" : "disabled"}</span>
      </>
    );
  },
}));
vi.mock("react-grid-layout", async () => {
  const { useRef } = await import("react");
  const core = await import("react-grid-layout/core");
  return {
    default: ({ children, layout, resizeConfig, onResizeStart }: { children: ReactNode; layout: Layout; resizeConfig?: { enabled: boolean; handles: string[] }; onResizeStart?: (...args: unknown[]) => void }) => {
      probe.layout = layout;
      probe.resizeConfig = resizeConfig;
      probe.onResizeStart = onResizeStart;
      return <div>{children}<span className="react-resizable-handle" data-testid="resize" /></div>;
    },
    useContainerWidth: () => {
      const containerRef = useRef<HTMLDivElement | null>(null);
      probe.containerRef = containerRef;
      return { width: probe.width, containerRef, mounted: true };
    },
    verticalCompactor: core.verticalCompactor,
  };
});
afterEach(() => { cleanup(); vi.unstubAllGlobals(); probe.render.mockClear(); probe.containerRef = undefined; });

it("keeps the focused query engaged when its chart is offscreen, without querying other tiles", async () => {
  vi.stubGlobal("IntersectionObserver", class { observe() {} disconnect() {} });
  const widget = exampleDashboard.widgets[0];
  const fetcher = vi.fn(async () => ({ series: [{ name: "primary", labels: {}, points: [{ timestamp: 3500000, value: 42 }] }] }));
  const props = { dashboard: exampleDashboard, providers: exampleProviders, fetcher, end: 3600, editing: true, selected: widget.id, onSelect: vi.fn(), onLayout: vi.fn() };
  const view = render(<DashboardCanvas {...props} />);
  expect(fetcher).not.toHaveBeenCalled();
  const focus = { widget, render: (preview: ReactNode) => <section>{preview}</section> };
  view.rerender(<DashboardCanvas {...props} focus={focus} />);
  await waitFor(() => expect(screen.getByTestId("reading")).toHaveTextContent("42"));
  expect(fetcher).toHaveBeenCalledTimes(1);
  view.rerender(<DashboardCanvas {...props} focus={{ ...focus, widget: { ...widget, query: "updated_query" } }} />);
  await waitFor(() => expect(fetcher).toHaveBeenCalledTimes(2));
  expect(fetcher).toHaveBeenLastCalledWith(expect.objectContaining({ query: "updated_query" }), expect.any(AbortSignal));
  view.rerender(<DashboardCanvas {...props} active={false} focus={{ ...focus, widget: { ...widget, query: "paused_query" } }} />);
  expect(fetcher).toHaveBeenCalledTimes(2);
});

it("moves loaded charts without rebuilding them, while size, style, data and callback changes remain live", async () => {
  vi.stubGlobal("IntersectionObserver", undefined);
  let dashboard = { ...exampleDashboard, widgets: [{ ...exampleDashboard.widgets[0], layout: { x: 0, y: 0, w: 6, h: 4 } }] };
  let value = 42;
  const fetcher = vi.fn(async () => ({ series: [{ name: "primary", labels: {}, points: [{ timestamp: 3500000, value }] }] }));
  const props = { providers: exampleProviders, fetcher, end: 3600, editing: true, onSelect: vi.fn(), onLayout: vi.fn() };
  const view = render(<DashboardCanvas {...props} dashboard={dashboard} />);
  await waitFor(() => expect(screen.getByTestId("reading")).toHaveTextContent("42"));
  const count = probe.render.mock.calls.length;
  dashboard = { ...dashboard, widgets: dashboard.widgets.map(widget => ({ ...widget, layout: { ...widget.layout, x: 6, y: 4 } })) };
  view.rerender(<DashboardCanvas {...props} dashboard={dashboard} />);
  expect(probe.layout[0]).toMatchObject({ x: 6, y: 4 });
  expect(probe.render).toHaveBeenCalledTimes(count);
  expect(fetcher).toHaveBeenCalledTimes(1);

  dashboard = { ...dashboard, widgets: dashboard.widgets.map(widget => ({ ...widget, color: "#2867b9", layout: { ...widget.layout, h: 5 } })) };
  view.rerender(<DashboardCanvas {...props} dashboard={dashboard} />);
  expect(probe.render.mock.calls.at(-1)?.[0].widget).toMatchObject({ color: "#2867b9", layout: { h: 5 } });
  expect(probe.render.mock.calls.length).toBeGreaterThan(count);
  const selected = vi.fn();
  value = 73;
  view.rerender(<DashboardCanvas {...props} end={3700} onSelect={selected} dashboard={dashboard} />);
  await waitFor(() => expect(screen.getByTestId("reading")).toHaveTextContent("73"));
  fireEvent.click(screen.getByRole("button", { name: `Edit ${dashboard.widgets[0].title}` }));
  expect(selected).toHaveBeenCalledWith(dashboard.widgets[0].id);
  expect(props.onSelect).not.toHaveBeenCalled();
});

it("offers south, east, west and south-east resize handles only while the wide canvas is being edited", () => {
  const dashboard = { ...exampleDashboard, widgets: [exampleDashboard.widgets[0]] };
  const props = { dashboard, providers: exampleProviders, fetcher: vi.fn(), end: 3600, onSelect: vi.fn(), onLayout: vi.fn(), active: false };
  const view = render(<DashboardCanvas {...props} editing />);
  expect(probe.resizeConfig).toEqual({ enabled: true, handles: ["s", "e", "w", "se"], enableUserSelectHack: false });
  view.rerender(<DashboardCanvas {...props} editing={false} />);
  expect(probe.resizeConfig).toMatchObject({ enabled: false });
});

it("names the grabbed handle on the canvas so the resize cursor follows the axis", () => {
  const dashboard = { ...exampleDashboard, widgets: [exampleDashboard.widgets[0]] };
  const props = { dashboard, providers: exampleProviders, fetcher: vi.fn(), end: 3600, onSelect: vi.fn(), onLayout: vi.fn(), active: false };
  render(<DashboardCanvas {...props} editing />);
  const canvas = screen.getByTestId("dashboard-canvas");
  const handle = document.createElement("span");
  handle.className = "react-resizable-handle react-resizable-handle-w";
  const event = new Event("mousedown");
  Object.defineProperty(event, "target", { value: handle });
  act(() => probe.onResizeStart?.(probe.layout, null, null, null, event, null));
  expect(canvas).toHaveAttribute("data-layout-resizing", "true");
  expect(canvas).toHaveAttribute("data-layout-resize", "w");
});

it("suppresses native selection only on edit handles and clears a gesture when editing ends", () => {
  const dashboard = { ...exampleDashboard, widgets: [exampleDashboard.widgets[0]] };
  const props = { dashboard, providers: exampleProviders, fetcher: vi.fn(), end: 3600, onSelect: vi.fn(), onLayout: vi.fn(), active: false };
  const view = render(<DashboardCanvas {...props} editing />);
  expect(fireEvent.mouseDown(document.querySelector(".insights-drag-handle")!, { button: 0 })).toBe(false);
  expect(fireEvent.mouseDown(screen.getByTestId("resize"), { button: 0 })).toBe(false);
  expect(fireEvent.mouseDown(screen.getByRole("heading", { name: dashboard.widgets[0].title }), { button: 0 })).toBe(true);
  const canvas = screen.getByTestId("dashboard-canvas");
  canvas.setAttribute("data-layout-interacting", "true");
  canvas.setAttribute("data-layout-resizing", "true");
  view.rerender(<DashboardCanvas {...props} editing={false} />);
  expect(canvas).not.toHaveAttribute("data-layout-interacting");
  expect(canvas).not.toHaveAttribute("data-layout-resizing");
});

it("keeps chart DOM and focus in place during editing, then restores visual reading order for viewing", () => {
  const first = { ...exampleDashboard.widgets[0], id: "first", title: "First", layout: { x: 0, y: 0, w: 12, h: 4 } };
  const second = { ...first, id: "second", title: "Second", layout: { ...first.layout, y: 4 } };
  const dashboard = { ...exampleDashboard, widgets: [second, first] };
  const props = { providers: exampleProviders, fetcher: vi.fn(), end: 3600, onSelect: vi.fn(), onLayout: vi.fn(), active: false };
  const view = render(<DashboardCanvas {...props} dashboard={dashboard} editing />);
  const order = () => screen.getAllByRole("article").map(node => node.getAttribute("aria-label"));
  expect(order()).toEqual(["First", "Second"]);
  const focused = screen.getByRole("article", { name: "First" }); focused.focus();
  const moved = { ...dashboard, widgets: [{ ...second, layout: { ...second.layout, y: 0 } }, { ...first, layout: { ...first.layout, y: 4 } }] };
  view.rerender(<DashboardCanvas {...props} dashboard={moved} editing />);
  expect(order()).toEqual(["First", "Second"]);
  expect(document.activeElement).toBe(focused);
  view.rerender(<DashboardCanvas {...props} dashboard={moved} editing={false} />);
  expect(order()).toEqual(["Second", "First"]);
});

it("keeps a side panel's narrower width out of the focused preview's footprint", () => {
  vi.stubGlobal("IntersectionObserver", undefined);
  const widget = { ...exampleDashboard.widgets[0], layout: { x: 0, y: 0, w: 3, h: 1 } };
  const dashboard = { ...exampleDashboard, widgets: [widget] };
  const seen: Array<PreviewFootprints | undefined> = [];
  const focus = {
    widget,
    render: (preview: ReactNode, footprints?: PreviewFootprints) => { seen.push(footprints); return <section>{preview}</section>; },
  };
  const fetcher = vi.fn(async () => ({ series: [{ name: "primary", labels: {}, points: [{ timestamp: 3500000, value: 42 }] }] }));
  const props = { dashboard, providers: exampleProviders, fetcher, end: 3600, editing: true, onSelect: vi.fn(), onLayout: vi.fn() };
  try {
    const view = render(<DashboardCanvas {...props} />);
    // The side panel narrows the canvas to 700px. Its measurement must not replace the full-grid width.
    probe.width = 700;
    view.rerender(<DashboardCanvas {...props} sidePanelOpen />);
    view.rerender(<DashboardCanvas {...props} sidePanelOpen focus={focus} />);
    expect(seen.at(-1)?.dashboard).toEqual(tileFootprint([widget], widget.id, { mode: "wide", width: 1100 }));
  } finally {
    probe.width = 1100;
  }
});

it("has no footprint when a side panel was open before any full-grid measurement, so the preview says approximate", () => {
  vi.stubGlobal("IntersectionObserver", undefined);
  const widget = { ...exampleDashboard.widgets[0], layout: { x: 0, y: 0, w: 3, h: 1 } };
  const dashboard = { ...exampleDashboard, widgets: [widget] };
  const seen: Array<PreviewFootprints | undefined> = [];
  const focus = {
    widget,
    render: (preview: ReactNode, footprints?: PreviewFootprints) => { seen.push(footprints); return <section>{preview}</section>; },
  };
  const props = { dashboard, providers: exampleProviders, fetcher: vi.fn(async () => ({ series: [] })), end: 3600, editing: true, onSelect: vi.fn(), onLayout: vi.fn() };
  try {
    // The panel is open from the start, so no measurement of the full grid is ever taken.
    probe.width = 700;
    const view = render(<DashboardCanvas {...props} sidePanelOpen />);
    view.rerender(<DashboardCanvas {...props} sidePanelOpen focus={focus} />);
    expect(seen.at(-1)?.dashboard).toBeUndefined();
  } finally {
    probe.width = 1100;
  }
});

it("gives a focused preview the tile footprint from the last measurement taken without focus", () => {
  vi.stubGlobal("IntersectionObserver", undefined);
  const widget = { ...exampleDashboard.widgets[0], layout: { x: 0, y: 0, w: 3, h: 1 } };
  const dashboard = { ...exampleDashboard, widgets: [widget] };
  const seen: Array<PreviewFootprints | undefined> = [];
  const focus = {
    widget,
    render: (preview: ReactNode, footprints?: PreviewFootprints) => { seen.push(footprints); return <section>{preview}</section>; },
  };
  const fetcher = vi.fn(async () => ({ series: [{ name: "primary", labels: {}, points: [{ timestamp: 3500000, value: 42 }] }] }));
  const props = { dashboard, providers: exampleProviders, fetcher, end: 3600, editing: true, onSelect: vi.fn(), onLayout: vi.fn() };
  const view = render(<DashboardCanvas {...props} focus={focus} />);
  // Nothing was measured with the dashboard on screen, so the preview has no footprint yet.
  expect(seen.at(-1)).toBeUndefined();
  view.rerender(<DashboardCanvas {...props} />);
  view.rerender(<DashboardCanvas {...props} focus={focus} />);
  expect(seen.at(-1)?.dashboard).toEqual(tileFootprint([widget], widget.id, { mode: "wide", width: 1100 }));
  expect(seen.at(-1)?.compact).toEqual(tileFootprint([widget], widget.id, { mode: "wide", width: 1100, dense: true }));
});

it("preserves the canvas containerRef DOM node and toggles docked inspection cleanly across focus enter/exit transitions", async () => {
  vi.stubGlobal("IntersectionObserver", undefined);
  const widget = { ...exampleDashboard.widgets[0], layout: { x: 0, y: 0, w: 6, h: 4 } };
  const dashboard = { ...exampleDashboard, widgets: [widget] };
  const fetcher = vi.fn(async () => ({ series: [{ name: "primary", labels: {}, points: [{ timestamp: 3500000, value: 42 }] }] }));
  const focus = { widget, render: (preview: ReactNode) => <section>{preview}</section> };
  const props = { dashboard, providers: exampleProviders, fetcher, end: 3600, editing: true, onSelect: vi.fn(), onLayout: vi.fn() };

  const view = render(<DashboardCanvas {...props} />);
  await waitFor(() => expect(screen.getByTestId("reading")).toHaveTextContent("42"));
  const initialCanvas = screen.getByTestId("dashboard-canvas");
  const dockShell = initialCanvas.closest("[data-dock-shell]");
  expect(probe.containerRef?.current).toBe(initialCanvas);
  expect(dockShell).not.toBeNull();
  expect(dockShell).not.toHaveAttribute("data-dock-disabled");
  expect(screen.getByTestId("dock-state")).toHaveTextContent("active");

  // Entering focus mode (Widget Editor / Chart Explorer / Embed View) must keep the same
  // containerRef DOM element (so useContainerWidth's ResizeObserver never detaches), mark the
  // dock shell display:contents via data-dock-disabled, and disable the docked context so
  // floating pinned tooltips stay enabled.
  view.rerender(<DashboardCanvas {...props} focus={focus} />);
  expect(screen.getByTestId("dashboard-canvas")).toBe(initialCanvas);
  expect(probe.containerRef?.current).toBe(initialCanvas);
  expect(dockShell).toHaveAttribute("data-dock-disabled", "true");
  expect(screen.getByTestId("dock-state")).toHaveTextContent("disabled");

  // Leaving focus mode back to the dashboard grid must keep the exact same canvas DOM node
  // and re-enable docked inspection without collapsing grid width to zero.
  view.rerender(<DashboardCanvas {...props} />);
  expect(screen.getByTestId("dashboard-canvas")).toBe(initialCanvas);
  expect(probe.containerRef?.current).toBe(initialCanvas);
  expect(dockShell).not.toHaveAttribute("data-dock-disabled");
  expect(screen.getByTestId("dock-state")).toHaveTextContent("active");
});

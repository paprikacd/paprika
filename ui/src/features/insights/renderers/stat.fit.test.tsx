import { cleanup, render } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import type { StatBox } from "../chart-kit/fit";
import { EmbeddedWidgetProvider } from "../widget-presentation";
import { WidgetVisualization } from "../charts";
import { DashboardWindowProvider } from "../dashboard-window";
import type { QueryResult, Widget } from "../schema";

// The card measures two boxes in a fixed order on every render: its body first, then its reading. jsdom has no layout,
// so each test sets the body box it wants and the reading's width.
const measured = vi.hoisted(() => ({ body: undefined as StatBox | undefined, readingWidth: 90, calls: 0 }));

vi.mock("../chart-kit/fit", async (importOriginal) => {
  const actual = await importOriginal<typeof import("../chart-kit/fit")>();
  return {
    ...actual,
    useBox: () => {
      const index = measured.calls++ % 2;
      return index === 0 ? measured.body : { width: measured.readingWidth, height: 46 };
    },
  };
});

afterEach(cleanup);
beforeEach(() => {
  measured.body = undefined;
  measured.readingWidth = 90;
  measured.calls = 0;
});

const base = { id: "rate", title: "Requests", type: "stat", providerId: "p", query: "q", unit: "req/s", layout: { x: 0, y: 0, w: 3, h: 2 } } as const;
const series = (count: number, value = 112): QueryResult => ({
  series: Array.from({ length: count }, (_, index) => ({ name: `s${index}`, labels: {}, points: [{ timestamp: 1_000_000, value: value + index }] })),
});
const widgetWith = (options: Widget["options"]) => ({ ...base, options }) as unknown as Widget;
const renderCard = (widget: Widget, result: QueryResult, embedded = false) => {
  const card = (
    <DashboardWindowProvider value={{ rangeEnd: 1_000_000 }}>
      <WidgetVisualization widget={widget} result={result} />
    </DashboardWindowProvider>
  );
  return render(embedded ? <EmbeddedWidgetProvider>{card}</EmbeddedWidgetProvider> : card);
};

describe("stat card sizes itself", () => {
  it("takes the compact tier and the side trend's pixel height from its measured body", () => {
    measured.body = { width: 1900, height: 103 };
    const { container } = renderCard(widgetWith({ showSparkline: true, sparklinePlacement: "side", decimals: 0 }), series(1));
    const root = container.querySelector<HTMLElement>("[data-stat-summary]")!.parentElement!;
    expect(root).toHaveAttribute("data-stat-density", "compact");
    expect(root).toHaveAttribute("data-stat-fit", "measured");
    const trend = container.querySelector("[data-stat-sparkline]");
    expect(trend).toHaveAttribute("height", "103");
    expect(trend?.getAttribute("class") ?? "").not.toMatch(/stat-sparkline|plot/);
  });

  it("renders the unmeasured default until a box is measured", () => {
    const { container } = renderCard(widgetWith({ showSparkline: true, sparklinePlacement: "side", decimals: 0 }), series(1));
    const root = container.querySelector<HTMLElement>("[data-stat-summary]")!.parentElement!;
    expect(root).toHaveAttribute("data-stat-density", "regular");
    expect(root).toHaveAttribute("data-stat-fit", "default");
    expect(container.querySelector("[data-stat-sparkline]")).not.toHaveAttribute("height");
  });

  it("keeps an embedded stat (a tooltip's view) on the regular tier whatever box it has", () => {
    measured.body = { width: 300, height: 27 };
    const { container } = renderCard(widgetWith({ showSparkline: true, sparklinePlacement: "side", decimals: 0 }), series(1), true);
    const root = container.querySelector<HTMLElement>("[data-stat-summary]")!.parentElement!;
    expect(root).toHaveAttribute("data-stat-density", "regular");
    expect(root).toHaveAttribute("data-stat-fit", "default");
  });

  it("keeps the bar inline and drops the extra rows in a one-row card, keeping the reading and a spoken note for the rest", () => {
    measured.body = { width: 300, height: 27 };
    const { container } = renderCard(widgetWith({ showSparkline: true, sparklinePlacement: "side", showStatBar: true, min: 0, max: 200, decimals: 0 }), series(5));
    const root = container.querySelector<HTMLElement>("[data-stat-summary]")!.parentElement!;
    expect(root).toHaveAttribute("data-stat-density", "one-row");
    expect(container.querySelector("[data-stat-bar]")).toBeInTheDocument();
    expect(container.querySelector("[data-stat-extras]")).toBeNull();
    expect(container.querySelector("[data-stat-compact-note]")).toHaveTextContent("4 more series");
    expect(container.querySelector("[data-metric-value]")).toBeInTheDocument();
  });

  it("shows the bar and two extra rows in a regular card with five series", () => {
    measured.body = { width: 300, height: 152 };
    const { container } = renderCard(widgetWith({ sparklinePlacement: "background", showStatBar: true, min: 0, max: 200, decimals: 0 }), series(5));
    const root = container.querySelector<HTMLElement>("[data-stat-summary]")!.parentElement!;
    expect(root).toHaveAttribute("data-stat-density", "regular");
    expect(container.querySelector("[data-stat-bar]")).toBeInTheDocument();
    expect(container.querySelectorAll("[data-stat-extras] > div")).toHaveLength(2);
  });
});

import { cleanup, render, screen } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";
import { WidgetVisualization } from "./charts";
import type { QueryResult, Widget } from "./schema";

afterEach(() => {
  cleanup();
  vi.restoreAllMocks();
});

const widget: Widget = { id: "latency", title: "Latency", type: "timeseries", providerId: "metrics", query: "latency", unit: "ms", layout: { x: 0, y: 0, w: 6, h: 4 } };
// A ramp to exactly 500, a nice tick, so the top tick sits on the plot's top edge.
const result: QueryResult = { series: [{ name: "p95", labels: {}, points: Array.from({ length: 12 }, (_, index) => ({ timestamp: (index + 1) * 60_000, value: index === 11 ? 500 : 100 + index * 30 })) }] };

/** jsdom has no layout: every element is laid out at this size, so the plot measures it. */
function layOut(width: number, height: number) {
  vi.spyOn(Element.prototype, "getBoundingClientRect").mockReturnValue({ x: 0, y: 0, top: 0, left: 0, bottom: height, right: width, width, height, toJSON: () => ({}) } as DOMRect);
}

// The y tick labels are 10.5 px text centred on their tick (a 13 px line box), so a tick on the plot's top edge needs at
// least 6.5 px above it inside the SVG, or its label is cut by the plot frame.
const HALF_TICK_LABEL = 6.5;

describe("the time-series plot's top inset", () => {
  it.each([120, 180, 300])("keeps the top y tick label whole in a %i px plot", (height) => {
    layOut(600, height);
    render(<WidgetVisualization widget={widget} result={result} />);
    const chart = screen.getByRole("img", { name: "Latency" });
    const ticks = [...chart.querySelectorAll("text")].filter((text) => /ms$/.test(text.textContent ?? "") && text.getAttribute("y") !== null);
    expect(ticks.length).toBeGreaterThan(1);
    const top = Math.min(...ticks.map((text) => Number(text.getAttribute("y"))));
    expect(top).toBeGreaterThanOrEqual(HALF_TICK_LABEL);
  });
});

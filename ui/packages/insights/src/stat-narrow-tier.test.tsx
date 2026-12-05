import { cleanup, render } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";
import { WidgetVisualization } from "./charts";
import type { Widget } from "./schema";

afterEach(() => {
  cleanup();
  vi.restoreAllMocks();
});

const widget = { id: "narrow", title: "Narrow errors", type: "stat", providerId: "p", query: "q", unit: "Mb/s", layout: { x: 0, y: 0, w: 1, h: 2 }, options: { decimals: 2 } } as unknown as Widget;

// jsdom has no layout: the stat root (the element that holds the summary) is laid out at the given body size.
function layOutBody(width: number, height: number) {
  vi.spyOn(Element.prototype, "getBoundingClientRect").mockImplementation(function (this: Element) {
    const root = this.querySelector(":scope > [data-stat-summary]") !== null;
    const [w, h] = root ? [width, height] : [0, 0];
    return { x: 0, y: 0, top: 0, left: 0, bottom: h, right: w, width: w, height: h, toJSON: () => ({}) } as DOMRect;
  });
}

const readingClass = (container: HTMLElement) => container.querySelector("[data-metric-value]")!.className;

describe("a one-column stat on the 52/10 grid", () => {
  // A one-column card at 1440 px has a 91 px body. The compact reading (24 px at least, after an 8 px inset) needs about
  // 94 px for "42.34 Mb/s", so cards up to 100 px take the tiny reading, which scales with the card.
  it.each([91, 100])("takes the tiny reading in a %i px body, so its reading stays inside the card", (width) => {
    layOutBody(width, 86);
    const { container } = render(<WidgetVisualization widget={widget} result={{ series: [{ name: "api", labels: {}, points: [{ timestamp: 1000, value: 42.34 }] }] }} />);
    expect(readingClass(container)).toContain("text-[clamp(13px,26cqw,20px)]");
  });

  it("keeps the compact reading in a card wider than 100 px", () => {
    layOutBody(101, 86);
    const { container } = render(<WidgetVisualization widget={widget} result={{ series: [{ name: "api", labels: {}, points: [{ timestamp: 1000, value: 42.34 }] }] }} />);
    expect(readingClass(container)).toContain("text-[clamp(24px,11cqw,32px)]");
  });
});

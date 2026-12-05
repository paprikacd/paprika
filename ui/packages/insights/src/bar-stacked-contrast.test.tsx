import { cleanup, render, screen } from "@testing-library/react";
import { afterEach, describe, expect, it } from "vitest";
import { contrastRatio } from "./appearance";
import { WidgetVisualization } from "./charts";
import type { Widget } from "./schema";
import { segmentInk, segmentSurfaceHex } from "./bar-stacked";
import { SERIES_SLOTS, seriesHex, seriesSlot } from "./series-palette";
import { statusHex } from "./status";

afterEach(cleanup);

/** jsdom normalises inline colours to rgb(); the contrast helper reads six-digit hex. */
function hex(color: string) {
  const match = /^rgb\((\d+), (\d+), (\d+)\)$/.exec(color);
  if (!match) return color.toLowerCase();
  return `#${match.slice(1).map((channel) => Number(channel).toString(16).padStart(2, "0")).join("")}`;
}

const PALE_YELLOW = "#fff59d";
const DEEP_BLUE = "#1f3a5f";

const widget: Widget = {
  id: "mix",
  title: "Traffic mix",
  type: "bar",
  providerId: "metrics",
  query: "mix",
  unit: "",
  layout: { x: 0, y: 0, w: 6, h: 4 },
  options: {
    stacked: true,
    seriesColors: [
      { label: "route", value: "light", color: PALE_YELLOW },
      { label: "route", value: "dark", color: DEEP_BLUE },
    ],
  },
};

const series = (route: string, value: number) => ({
  name: route,
  labels: { route },
  points: [{ timestamp: 1000, value }],
});

describe("stacked bar segment labels", () => {
  it("keeps every segment label at 4.5:1 or better on its own fill, and keeps white where white reads", () => {
    render(<WidgetVisualization widget={widget} result={{ series: [series("light", 50), series("dark", 50)] }} />);
    const segment = (name: string) => screen.getByRole("button", { name: new RegExp(`^${name}: `) });

    const pale = segment("light");
    expect(hex(pale.style.backgroundColor)).toBe(PALE_YELLOW);
    expect(contrastRatio(hex(pale.style.color), PALE_YELLOW)).toBeGreaterThanOrEqual(4.5);

    const dark = segment("dark");
    expect(hex(dark.style.backgroundColor)).toBe(DEEP_BLUE);
    expect(hex(dark.style.color)).toBe("#ffffff");
  });

  it.each(["light", "dark"] as const)("measures a palette slot, a status threshold and a token fallback by their %s hex", (theme) => {
    for (let slot = 0; slot < SERIES_SLOTS; slot++) {
      const surface = segmentSurfaceHex({ color: seriesSlot(slot), slot }, undefined, theme);
      expect(surface).toBe(seriesHex(slot, theme));
      expect(contrastRatio(segmentInk(surface), surface!)).toBeGreaterThanOrEqual(4.5);
    }
    const warning = segmentSurfaceHex({ color: seriesSlot(0), slot: 0 }, { status: "warning" }, theme);
    expect(warning).toBe(statusHex(theme, "warning"));
    expect(contrastRatio(segmentInk(warning), warning!)).toBeGreaterThanOrEqual(4.5);
    // A token with a hex fallback and no slot is measured by its fallback.
    expect(segmentSurfaceHex({ color: "var(--custom, #fff59d)" }, undefined, theme)).toBe(PALE_YELLOW);
  });
});

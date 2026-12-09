import { cleanup, render, waitFor } from "@testing-library/react";
import type { ReactNode } from "react";
import type { Layout } from "react-grid-layout";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { contrastRatio } from "./appearance";
import { DashboardCanvas } from "./canvas";
import { WidgetVisualization } from "./charts";
import { exampleProviders } from "./example";
import { INSIGHTS_THEME_KEY } from "./insights-theme";
import type { Dashboard, QueryRequest, QueryResult, Widget } from "./schema";
import { statAccent } from "./stat-accent";
import { statusHex, statusLevels } from "./status";

vi.mock("react-grid-layout", async () => {
  const { useRef } = await import("react");
  const core = await import("react-grid-layout/core");
  return {
    default: ({ children }: { children: ReactNode; layout: Layout }) => <div>{children}</div>,
    useContainerWidth: () => ({ width: 1100, containerRef: useRef(null), mounted: true }),
    verticalCompactor: core.verticalCompactor,
  };
});

/** jsdom normalises inline colours to rgb(); the contrast helper reads six-digit hex. */
function hex(color: string) {
  const match = /^rgb\((\d+), (\d+), (\d+)\)$/.exec(color);
  if (!match) return color.toLowerCase();
  return `#${match.slice(1).map((channel) => Number(channel).toString(16).padStart(2, "0")).join("")}`;
}

/** `color-mix(in srgb, paint 86%, shade)`, the far end of the accent tile's gradient. */
function mix(paint: string, shade: string, share: number) {
  const channels = (value: string) => [1, 3, 5].map((offset) => Number.parseInt(value.slice(offset, offset + 2), 16));
  const [a, b] = [channels(paint), channels(shade)];
  return `#${a.map((channel, index) => Math.round(channel * share + b[index] * (1 - share)).toString(16).padStart(2, "0")).join("")}`;
}

const THEMES = ["light", "dark"] as const;
const LEVELS = ["ok", "warning", "critical"] as const;

describe("accent stat ink", () => {
  it.each(THEMES)("reaches 4.5:1 on every status mark across the whole %s tile gradient", (theme) => {
    for (const level of statusLevels) {
      const accent = statAccent({ status: level }, undefined, theme);
      expect(accent.surface).toBe(statusHex(theme, level));
      expect(contrastRatio(accent.ink, accent.surface)).toBeGreaterThanOrEqual(4.5);
      expect(contrastRatio(accent.ink, mix(accent.surface, accent.shade, 0.86))).toBeGreaterThanOrEqual(4.5);
      expect(accent.background).toContain(`${accent.shade}) 100%`);
    }
  });

  it("keeps the dark ink readable on the compact dark marks too", () => {
    for (const level of statusLevels)
      expect(contrastRatio(statAccent({ status: level }, undefined, "dark").ink, statusHex("compact", level))).toBeGreaterThanOrEqual(4.5);
  });

  it("measures a hue override, a widget colour and the default teal by their own hex", () => {
    for (const color of ["#fff59d", "#808080", "#1f3a5f", "#d98219"]) {
      const band = statAccent({ status: "warning", color }, undefined, "dark");
      expect(band.surface).toBe(color);
      expect(contrastRatio(band.ink, color)).toBeGreaterThanOrEqual(4.5);
      expect(contrastRatio(band.ink, mix(color, band.shade, 0.86))).toBeGreaterThanOrEqual(4.5);
      const widget = statAccent(undefined, color, "light");
      expect(widget.surface).toBe(color);
      expect(contrastRatio(widget.ink, color)).toBeGreaterThanOrEqual(4.5);
    }
    expect(statAccent(undefined, undefined, "light").surface).toBe("#0e7490");
  });
});

const provider = exampleProviders[0].id;
const at = 3_500_000;
const values: Record<string, number> = { ok: 1, warning: 6, critical: 9 };
const thresholds = [
  { value: 0, status: "ok" as const, label: "Healthy" },
  { value: 5, status: "warning" as const, label: "Elevated" },
  { value: 8, status: "critical" as const, label: "Breached" },
];
const accentStat = (level: (typeof LEVELS)[number]): Widget => ({
  id: level, title: `Errors ${level}`, type: "stat", providerId: provider, query: level, unit: "%",
  layout: { x: 0, y: 0, w: 3, h: 2 }, options: { statTone: "accent", thresholds },
} as Widget);
const fetcher = vi.fn(async (request: QueryRequest): Promise<QueryResult> =>
  ({ series: [{ name: request.query, labels: {}, points: [{ timestamp: at, value: values[request.query] }] }] }));

beforeEach(() => vi.stubGlobal("IntersectionObserver", undefined));
afterEach(() => { cleanup(); localStorage.clear(); vi.unstubAllGlobals(); });

describe.each(THEMES)("accent stat tiles in the %s theme", (theme) => {
  beforeEach(() => localStorage.setItem(INSIGHTS_THEME_KEY, theme));

  it.each(LEVELS)("inks the %s tile's title and reading at 4.5:1 or better on its status mark", async (level) => {
    const dashboard = { schemaVersion: 1, id: "accent", title: "Accent", timeRange: "1h", refreshInterval: 0, widgets: [accentStat(level)] } as unknown as Dashboard;
    const view = render(
      <DashboardCanvas dashboard={dashboard} providers={exampleProviders} fetcher={fetcher} end={3600} editing={false} selected="" onSelect={vi.fn()} onLayout={vi.fn()} />,
    );
    const tile = () => view.container.querySelector<HTMLElement>(`article[data-widget-id="${level}"]`)!;
    await waitFor(() => expect(tile().querySelector("[data-metric-value]")).not.toBeNull());
    const mark = statusHex(theme, level);
    const title = tile().querySelector("h3")!;
    expect(contrastRatio(hex(title.style.color), mark)).toBeGreaterThanOrEqual(4.5);
    const reading = tile().querySelector<HTMLElement>("[data-metric-value]")!;
    expect(contrastRatio(hex(reading.style.color), mark)).toBeGreaterThanOrEqual(4.5);
    // The unit is text in the same ink, not a faded copy of it.
    const unit = reading.querySelector("span")!;
    expect(unit.style.opacity === "" || Number(unit.style.opacity) === 1).toBe(true);
  });

  it.each(LEVELS)("paints an embedded %s accent reading with ink measured against its mark", (level) => {
    render(<WidgetVisualization widget={accentStat(level)} result={{ series: [{ name: level, labels: {}, points: [{ timestamp: at, value: values[level] }] }] }} />);
    const reading = document.querySelector<HTMLElement>("[data-metric-value]")!;
    expect(contrastRatio(hex(reading.style.color), statusHex(theme, level))).toBeGreaterThanOrEqual(4.5);
  });
});

import { expect, it } from "vitest";
import { readFileSync } from "node:fs";
import { join } from "node:path";
const read = (name: string) => readFileSync(join(process.cwd(), "src/features/insights", name), "utf8");
const stat = read("renderers/stat.tsx");
const sparkline = read("stat-sparkline.tsx");
const comparison = read("stat-comparison.tsx");
const fit = read("chart-kit/fit.ts");
const shell = read("insights.module.css");
const charts = read("charts.module.css");

it("reserves the full two-row KPI body for an adequately sized number and sparkline", () => {
  // The reading's size follows the tier: a side trend's reading is 26 to 38 px, a background card's 28 to 44 px.
  expect(stat).toContain("text-[clamp(26px,8cqw,38px)]");
  expect(stat).toContain("text-[clamp(28px,10cqw,44px)]");
  // The side trend is a lane of its own, sized in pixels from the measured body and capped at 132 px.
  expect(stat).toContain("grid-cols-[minmax(0,auto)_minmax(48px,1fr)]");
  expect(fit).toContain("132");
  expect(sparkline).toContain("PLOT_SIDE_UNSIZED = \"h-[96px] w-[calc(100%-8px)]\"");
  // Phone and tooltip layouts keep their fixed lane.
  expect(sparkline).toContain("PLOT_FIXED = \"h-12 w-full\"");
  expect(stat).toContain("grid-cols-[minmax(0,auto)_minmax(96px,1fr)]");
  expect(stat).toContain("text-[28px]");
});

it("puts the change on a line under the reading wherever a card has room for two lines", () => {
  // Beside the reading, the change widened the reading's lane and left the trend a corner of the card. A one-row card
  // has no second line, so its figure stays in one row.
  expect(stat).toContain('"flex-col items-start gap-y-px"');
  expect(stat).toContain('"flex-nowrap items-center"');
  // A change the fit hides keeps its words for assistive technology.
  expect(comparison).toContain("data-[stat-delta-fit=hidden]:sr-only");
});

it("separates compact history without changing the authored background rule at larger heights", () => {
  // The background trend stays behind the reading; the side trend is static in its lane.
  expect(sparkline).toContain("absolute inset-0 z-0 h-full w-full");
  expect(sparkline).toContain("static mr-2 max-w-full self-center justify-self-start");
  // A compact card, or a card of 90 px or less, keeps the 4 px gap the previous layout gave it.
  expect(stat).toContain('compact || tiny ? "gap-1"');
});

it("never scrolls the card body and sizes the one-row reading target without vertical padding", () => {
  expect(stat).toContain("h-full overflow-hidden");
  expect(stat).not.toMatch(/overflow-auto|overflow:\s*auto/);
  expect(stat).toContain("min-h-0 pl-[var(--stat-reading-inset,0px)] pr-3");
  // Without a trend the one-row card keeps the previous layout's 2 px below its reading and none above.
  expect(stat).toContain('"pt-0 pb-0.5"');
});

it("allocates a full reading lane inside compact desktop one-track cards", () => {
  const header = shell.match(/\.root\[data-compact-shell\] \.tile\[data-compact-stat="true"\] \.tileHeader\s*\{([^}]+)\}/)?.[1];
  expect(header).toContain("min-height: 23px");
  expect(header).toContain("padding-top: 4px");
  expect(header).not.toContain("font-size");
  expect(header).not.toContain("overflow");
});

it("does not center compact empty or failed-query messages below the clipped body", () => {
  const compact = charts.slice(charts.lastIndexOf("@container insight-widget (max-height: 40px)"));
  expect(compact).toContain("min-height: 0");
  expect(compact).toContain("justify-content: flex-start");
  expect(compact).toContain("overflow: auto");
  expect(compact).toContain(".state > * { flex-shrink: 0; }");
});

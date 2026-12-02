// A stat card with a side sparkline must fit its tile at every tile width. The sparkline is an SVG with an
// intrinsic aspect ratio, so a wide tile (a wide monitor, or a card spanning many columns) is where it can
// outgrow the card body and push the reading out of view. Measured through the real document API and browser layout.
import assert from "node:assert/strict";
import { resolve } from "node:path";
import { fileURLToPath } from "node:url";
import { chromium } from "playwright";
import { createReferenceDashboardEnvironment } from "./fixtures/reference-dashboard-environment.mjs";
import { assertStatPartsInsideBody, measureStatCards } from "./stat-card-parts.mjs";

const repository = resolve(fileURLToPath(new URL("../../", import.meta.url)));
const environment = await createReferenceDashboardEnvironment(repository, process.env.INSIGHTS_E2E_URL || "http://127.0.0.1:3015");
const browser = await chromium.launch({ headless: true });
try {
  const providerId = environment.providerIds.metrics;
  const widget = (id, layout, options = {}) => ({ id, title: `Accounts ${id}`, type: "stat", providerId, query: id, unit: "", layout,
    options: { showSparkline: true, sparklinePlacement: "side", decimals: 0, ...options } });
  const dashboard = { schemaVersion: 1, id: "stat-wide-tile", title: "Stat wide tile", timeRange: "6h", refreshInterval: 0, widgets: [
    widget("quarter-a", { x: 0, y: 0, w: 3, h: 2 }),
    widget("quarter-b", { x: 3, y: 0, w: 3, h: 2 }),
    widget("half", { x: 6, y: 0, w: 6, h: 2 }),
    widget("full", { x: 0, y: 2, w: 12, h: 2 }),
    widget("tall", { x: 0, y: 4, w: 6, h: 3 }),
    widget("background", { x: 6, y: 4, w: 6, h: 2 }, { sparklinePlacement: "background" }),
    { ...widget("third", { x: 0, y: 7, w: 4, h: 2 }, { decimals: 2, showTooltip: true }), unit: "req/s", color: "#557EAA" },
  ] };
  await environment.api(`dashboards/${dashboard.id}`, "PUT", dashboard, { "If-None-Match": "*" });
  const ids = dashboard.widgets.map(({ id }) => id);
  // A step in the history, so the card draws a trend and not the "Steady" label.
  const now = Date.now();
  const points = Array.from({ length: 24 }, (_, index) => ({ timestamp: now - (23 - index) * 900_000, value: index < 14 ? 120 : 168 }));
  for (const viewport of [{ width: 1512, height: 900 }, { width: 1920, height: 1080 }, { width: 2560, height: 1200 }, { width: 3840, height: 1400 }, { width: 390, height: 844 }]) {
    for (const theme of ["dark", "light"]) {
      const context = await browser.newContext({ viewport, colorScheme: theme, ...(viewport.width < 600 ? { isMobile: true, hasTouch: true } : {}) });
      const page = await context.newPage();
      await environment.installQueryFixture(page, () => ({ series: [{ name: "accounts", labels: {}, points }] }));
      try {
        await page.goto(`${environment.baseURL}/dashboard/insights/?dashboard=${dashboard.id}`, { waitUntil: "networkidle" });
        for (const id of ids) await page.locator(`[data-widget-id="${id}"] [data-stat-sparkline]`).waitFor();
        const cards = await page.evaluate(widgetIds => widgetIds.map(id => {
          const card = document.querySelector(`[data-widget-id="${id}"]`);
          const box = node => { const r = node.getBoundingClientRect(); return { left: r.left, right: r.right, top: r.top, bottom: r.bottom, width: r.width, height: r.height }; };
          const stat = card.querySelector("[data-stat-summary]").parentElement;
          return { id, card: box(card), stat: box(stat), scrollHeight: stat.scrollHeight, clientHeight: stat.clientHeight,
            scrollWidth: stat.scrollWidth, clientWidth: stat.clientWidth,
            value: box(card.querySelector("[data-metric-value]")), plot: box(card.querySelector("[data-stat-sparkline]")) };
        }), ids);
        const inside = (a, b) => a.left >= b.left - 1 && a.right <= b.right + 1 && a.top >= b.top - 1 && a.bottom <= b.bottom + 1;
        // Every visible part of every card, and its reading, lies inside the card body (the shared check that catches a cut part).
        assertStatPartsInsideBody(await measureStatCards(page, ids), `${theme} ${viewport.width}`);
        if (viewport.width === 390) {
          // On a phone the six readings start at the same inset inside their tiles, so no card sits flush against its edge.
          for (const card of cards) assert.ok(card.value.left - card.card.left >= 8, `${theme} 390 ${card.id}: the reading must sit at least 8px inside its tile: ${JSON.stringify({ value: card.value, card: card.card })}`);
          const lefts = cards.map(card => card.value.left);
          assert.ok(Math.max(...lefts) - Math.min(...lefts) <= 2, `${theme} 390: the six reading left edges must agree within 2px: ${JSON.stringify(lefts)}`);
        }
        for (const card of cards) {
          const where = `${theme} ${viewport.width} ${card.id} ${JSON.stringify(card)}`;
          assert.ok(card.scrollHeight <= card.clientHeight + 1, `Stat card scrolls vertically: ${where}`);
          assert.ok(card.scrollWidth <= card.clientWidth + 1, `Stat card scrolls horizontally: ${where}`);
          assert.ok(inside(card.value, card.stat), `Reading is outside the card body: ${where}`);
          assert.ok(inside(card.plot, card.stat), `Sparkline is outside the card body: ${where}`);
          assert.ok(card.plot.height >= 20, `Sparkline is too short to read: ${where}`);
        }
        await page.screenshot({ path: `/tmp/paprika-stat-wide-tile-${theme}-${viewport.width}.png` });
        console.log(`PASS stat wide tile ${theme} ${viewport.width}`);
      } finally { await context.close(); }
    }
  }
} finally { await browser.close(); await environment.close(); }

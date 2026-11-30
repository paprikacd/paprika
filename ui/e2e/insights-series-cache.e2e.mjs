// Browser check for the Insights series store and saved snapshots: refreshes after the first merge ask the
// provider for a few steps only, a reload paints the saved result before any query answers, an old saved
// result is shown with its age, and insightsCache=off turns both off. The workspace is real, provider data
// is a deterministic function of time so any requested range can be answered.
import assert from "node:assert/strict";
import { mkdir } from "node:fs/promises";
import { resolve } from "node:path";
import { fileURLToPath } from "node:url";
import { chromium } from "playwright";
import { createReferenceDashboardEnvironment } from "./fixtures/reference-dashboard-environment.mjs";
import { until } from "./insights-portable-fixture.mjs";

const repository = resolve(fileURLToPath(new URL("../../", import.meta.url)));
const staticURL = process.env.INSIGHTS_E2E_URL || "http://127.0.0.1:3015";
const artifacts = resolve(repository, "ui/artifacts/insights/series-cache");
const environment = await createReferenceDashboardEnvironment(repository, staticURL);
const browser = await chromium.launch({ headless: true });
const contexts = [];
const sleep = ms => new Promise(done => setTimeout(done, ms));

// The value the provider reports at a time, in seconds.
const valueAt = seconds => Math.round(seconds) % 997;
const log = [];
let delayMs = 0;
let firstResolvedAt;
// Calls are tagged with the generation that was current when they arrived. Only a call of the current generation sets
// the "first answer" marker, so a call from before a reload that resolves late cannot set it.
let generation = 0;
let inflight = 0;
async function resolver(request) {
  const call = { at: Date.now(), request, span: request.end - request.start, generation };
  log.push(call);
  inflight++;
  try {
    if (delayMs > 0) await sleep(delayMs);
  } finally {
    inflight--;
  }
  if (call.generation === generation) firstResolvedAt ??= Date.now();
  const points = [];
  for (let k = 0; request.start + k * request.step <= request.end; k++) {
    const t = request.start + k * request.step;
    points.push({ timestamp: Math.round(t * 1000), value: valueAt(t) });
  }
  call.lastTime = points.length ? points[points.length - 1].timestamp / 1000 : undefined;
  return { series: [{ name: request.query, labels: {}, points }] };
}
// Waits until every earlier call has resolved, then sets the delay, starts a new generation and clears the marker.
async function arm(delay) {
  // Later calls answer at once while the earlier, delayed ones drain.
  delayMs = 0;
  await until(() => inflight === 0, "Earlier calls should have resolved", 45000);
  delayMs = delay;
  generation++;
  firstResolvedAt = undefined;
}
// Calls from one refresh tick start within a few seconds of each other; a gap of 5 s or more starts the next tick.
function ticks(calls) {
  const groups = [];
  for (const call of calls) {
    const last = groups[groups.length - 1];
    if (last && call.at - last[last.length - 1].at < 5000) last.push(call);
    else groups.push([call]);
  }
  return groups;
}
async function open(options = {}) {
  const context = await browser.newContext({ viewport: { width: 1512, height: 900 }, reducedMotion: "reduce", ...options });
  contexts.push(context);
  const page = await context.newPage();
  await environment.installQueryFixture(page, resolver);
  return { context, page };
}

try {
  const providerId = environment.providerIds.metrics;
  const dashboard = { schemaVersion: 1, id: "series-cache", title: "Series cache", timeRange: "24h", refreshInterval: 15, widgets: [
    { id: "series", title: "Series", type: "timeseries", providerId, query: "cache_series", unit: "", layout: { x: 0, y: 0, w: 8, h: 4 } },
    { id: "stat", title: "Stat", type: "stat", providerId, query: "cache_stat", unit: "", layout: { x: 8, y: 0, w: 4, h: 2 } },
  ] };
  await environment.api(`dashboards/${dashboard.id}`, "PUT", dashboard, { "If-None-Match": "*" });
  const url = `${environment.baseURL}/dashboard/insights/?dashboard=${dashboard.id}`;
  const chart = page => page.locator('[data-widget-id="series"] svg.ts-chart');

  // Checks 1 to 3 share one browser context, so the database written by the first load is there on reload.
  const { context, page } = await open();
  await mkdir(artifacts, { recursive: true });

  // Check 1: after the third tick a refresh asks for a few steps, apart from one full-range self-check.
  const start1 = log.length;
  await page.goto(url, { waitUntil: "networkidle" });
  await chart(page).waitFor();
  await until(() => ticks(log.slice(start1)).length >= 7, "Seven refresh ticks should happen", 150000);
  await sleep(4500);
  const tickList = ticks(log.slice(start1));
  const later = tickList.slice(3).flat().filter(call => call.request.query === "cache_series");
  assert.ok(later.length >= 3, `Expected series calls after the third tick, got ${later.length}`);
  const full = later.filter(call => call.span > 600);
  assert.ok(full.length <= 1, `At most one full-range call after the third tick; spans: ${later.map(call => call.span).join(",")}`);
  assert.ok(later.filter(call => call.span <= 600).length >= later.length - 1);
  const statCalls = log.slice(start1).filter(call => call.request.query === "cache_stat");
  const newest = statCalls[statCalls.length - 1];
  const expected = String(valueAt(newest.lastTime));
  await until(async () => {
    const latest = log.slice(start1).filter(call => call.request.query === "cache_stat").at(-1);
    return await page.locator('[data-widget-id="stat"] [data-metric-value]').first().getAttribute("data-metric-value") === String(valueAt(latest.lastTime));
  }, `Stat should show the value for the newest window end (${expected})`);
  console.log(`PASS series store: ${tickList.length} ticks, spans after tick 3: ${later.map(call => call.span).join(",")}; stat ${expected}`);

  // Check 2: a reload paints the saved result before any query has been answered.
  await arm(3000);
  await page.reload({ waitUntil: "domcontentloaded" });
  await chart(page).waitFor();
  const chartAt = Date.now();
  assert.equal(firstResolvedAt, undefined, "The chart must paint from the saved result before any query is answered");
  // The saved result is seconds old, but it is a restored result: dated, and out of attention until a live result settles.
  const restored = page.locator('[data-widget-id="series"]');
  assert.equal(await restored.getAttribute("data-stale"), "true", "A restored result is dated whatever its age");
  assert.equal(await restored.getAttribute("data-attention"), "pending", "A restored result is out of attention");
  const databases = await page.evaluate(async () => (await indexedDB.databases()).map(database => database.name));
  assert.ok(databases.includes("paprika-insights"), `Databases: ${databases}`);
  await until(() => firstResolvedAt !== undefined, "The delayed query should answer", 20000);
  assert.ok(firstResolvedAt > chartAt);
  console.log(`PASS snapshot paint: chart visible ${firstResolvedAt - chartAt} ms before the first answer; databases ${databases}`);

  // Check 3: a saved result ten minutes old is marked stale, with its age, and the tile header still fits.
  await sleep(1500);
  await page.clock.setSystemTime(new Date(Date.now() + 10 * 60 * 1000));
  await arm(15000);
  await page.reload({ waitUntil: "domcontentloaded" });
  const tile = page.locator('[data-widget-id="series"]');
  await chart(page).waitFor();
  await tile.waitFor();
  await until(async () => await tile.getAttribute("data-stale") === "true", "The tile should be stale", 8000);
  assert.equal(firstResolvedAt, undefined, "Still waiting on the provider");
  assert.match(await tile.locator("time").first().innerText(), /^as of \d\d:\d\d$/);
  assert.equal(await tile.getAttribute("data-attention"), "pending");
  const box = () => chart(page).evaluate(node => { const r = node.getBoundingClientRect(); return { x: r.x, y: r.y, width: r.width, height: r.height }; });
  let staleBox;
  for (const width of [1512, 1024, 768, 390]) {
    await page.setViewportSize({ width, height: 900 });
    await sleep(300);
    assert.equal(firstResolvedAt, undefined, "The resolver should still be waiting while the tile is measured");
    const overflowing = await page.evaluate(() => [...document.querySelectorAll("[data-widget-id]")].map(node => {
      const header = node.querySelector('[class*="tileHeader"]');
      return { id: node.getAttribute("data-widget-id"), found: !!header, scrollWidth: header?.scrollWidth, clientWidth: header?.clientWidth };
    }));
    for (const header of overflowing) {
      assert.ok(header.found, `Tile ${header.id} has a header`);
      assert.ok(header.scrollWidth <= header.clientWidth + 1, `Header of ${header.id} overflows at ${width}: ${header.scrollWidth} > ${header.clientWidth}`);
    }
    if (width === 1512) staleBox = await box();
    await page.screenshot({ path: resolve(artifacts, `stale-${width}.png`), fullPage: true });
  }
  await until(async () => await tile.getAttribute("data-stale") === null, "Staleness should clear when the live result arrives", 30000);
  assert.equal(await tile.locator("time").count(), 0, "The age label goes with the stale mark");
  await page.setViewportSize({ width: 1512, height: 900 });
  await sleep(500);
  const liveBox = await box();
  console.log(`chart box stale: ${JSON.stringify(staleBox)}`);
  console.log(`chart box live:  ${JSON.stringify(liveBox)}`);
  for (const side of ["x", "y", "width", "height"]) {
    assert.ok(Math.abs(staleBox[side] - liveBox[side]) <= 0.5, `The chart's ${side} moved when the live result settled: ${staleBox[side]} -> ${liveBox[side]}`);
  }
  console.log("PASS stale presentation: as-of label, pending attention, headers fit at 1512, 1024, 768 and 390");

  // Check 5: with the switch off the page does not read saved snapshots either, though this context has a database.
  await arm(3000);
  await page.goto(`${url}&insightsCache=off`, { waitUntil: "domcontentloaded" });
  await page.locator('[data-widget-id="series"]').waitFor();
  await sleep(1500);
  assert.equal(firstResolvedAt, undefined, "Still waiting on the provider");
  assert.equal(await chart(page).count(), 0, "With the switch off no chart is drawn before the first answer");
  await until(() => firstResolvedAt !== undefined, "The delayed query should answer", 20000);
  await chart(page).waitFor();
  console.log("PASS switch off ignores saved snapshots");

  // Timing, printed only: reload to the first chart in the time-series tile, with and without snapshots.
  await arm(0);
  const reloadTimes = async address => {
    await page.goto(address, { waitUntil: "networkidle" });
    await chart(page).waitFor();
    const samples = [];
    for (let index = 0; index < 5; index++) {
      await until(() => inflight === 0, "Queries should be idle before a reload", 30000);
      const started = Date.now();
      await page.reload({ waitUntil: "commit" });
      await chart(page).first().waitFor({ state: "visible", timeout: 60000 });
      samples.push(Date.now() - started);
    }
    return samples;
  };
  const median = values => [...values].sort((a, b) => a - b)[Math.floor(values.length / 2)];
  const withSnapshots = await reloadTimes(url);
  const withoutSnapshots = await reloadTimes(`${url}&insightsCache=off`);
  console.log(`reload to first chart, snapshots on: [${withSnapshots.join(", ")}] median ${median(withSnapshots)} ms`);
  console.log(`reload to first chart, snapshots off: [${withoutSnapshots.join(", ")}] median ${median(withoutSnapshots)} ms`);
  await context.close();

  // Check 4: the switch turns the store and the snapshots off, in a browser that has no database yet.
  delayMs = 0;
  const fresh = await open();
  const start4 = log.length;
  await fresh.page.goto(`${url}&insightsCache=off`, { waitUntil: "networkidle" });
  await chart(fresh.page).waitFor();
  await until(() => ticks(log.slice(start4)).length >= 5, "Five refresh ticks should happen", 120000);
  await sleep(4500);
  const offCalls = ticks(log.slice(start4)).slice(3).flat().filter(call => call.request.query === "cache_series");
  assert.ok(offCalls.length >= 2, "Expected series calls after the third tick");
  for (const call of offCalls) assert.ok(Math.abs(call.span - 86400) <= 300, `With the switch off every call spans the range, got ${call.span}`);
  const offDatabases = await fresh.page.evaluate(async () => (await indexedDB.databases()).map(database => database.name));
  assert.ok(!offDatabases.includes("paprika-insights"), `Databases: ${offDatabases}`);
  assert.ok(fresh.page.url().includes("insightsCache=off"), fresh.page.url());
  console.log(`PASS switch off: spans ${offCalls.map(call => call.span).join(",")}; no database; URL keeps the switch`);
} finally {
  for (const context of contexts) await context.close().catch(() => {});
  await browser.close();
  await environment.close();
}

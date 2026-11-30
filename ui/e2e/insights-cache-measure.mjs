// Measures what one dashboard costs per refresh tick in the browser. Each range
// gets its own copy of the dashboard, opened in a fresh context, so the numbers
// before and after a client-side cache change come from the same procedure.
// Run by hand; it is not part of the e2e suite.
import { execFileSync } from "node:child_process";
import { resolve } from "node:path";
import { fileURLToPath } from "node:url";
import { chromium } from "playwright";

const repository = resolve(fileURLToPath(new URL("../../", import.meta.url)));
const options = parseArguments(process.argv.slice(2));
const commit = execFileSync("git", ["rev-parse", "--short", "HEAD"], { cwd: repository, encoding: "utf8" }).trim();
const tickMs = 15_000;
const settleQuietMs = 1_000;
const tileSelector = "[data-widget-id] svg.ts-chart, [data-widget-id] [data-metric-value]";

const browser = await chromium.launch({ headless: true });
const api = await browser.newContext();
const results = [];
try {
  for (const range of options.ranges) {
    const result = await measureRange(range);
    results.push(result);
    console.log(JSON.stringify(result));
  }
} finally {
  await api.close();
  await browser.close();
}
console.log("");
console.log(table(results));

function parseArguments(args) {
  const read = name => {
    const index = args.indexOf(name);
    return index === -1 ? undefined : args[index + 1];
  };
  const url = read("--url");
  const label = read("--label");
  if (!url || !label) throw new Error("usage: --url <origin> --label <text> [--dashboard <id>] [--ranges 1h,24h,7d] [--ticks 6] [--query key=value]");
  const queries = args.flatMap((arg, index) => (arg === "--query" ? [args[index + 1]] : []));
  return {
    url: url.replace(/\/$/, ""),
    label,
    dashboard: read("--dashboard") ?? "local-gallery-service-pulse",
    ranges: (read("--ranges") ?? "1h,24h,7d").split(",").map(range => range.trim()).filter(Boolean),
    ticks: Number(read("--ticks") ?? 6),
    delay: Number(read("--delay") ?? 0),
    queries,
  };
}

async function measureRange(range) {
  const id = `cache-measure-${range}`;
  await saveCopy(range, id);

  const context = await browser.newContext({ viewport: { width: 1512, height: 900 }, reducedMotion: "reduce" });
  const page = await context.newPage();
  const queries = [];
  const pending = new Map();
  if (options.delay > 0) {
    // Holds each query response before the page receives it, to model a slower provider.
    await page.route("**/api/insights/query", async route => {
      await new Promise(resolve => setTimeout(resolve, options.delay));
      await route.continue();
    });
  }
  page.on("request", request => {
    if (request.method() !== "POST" || !new URL(request.url()).pathname.endsWith("/api/insights/query")) return;
    const entry = { startedAt: Date.now(), status: 0, bytes: 0, points: 0, rows: 0, providerMs: 0, steps: requestedSteps(request) };
    queries.push(entry);
    pending.set(request, entry);
  });
  page.on("response", response => {
    const entry = pending.get(response.request());
    if (!entry) return;
    entry.status = response.status();
    entry.body = response.body().then(buffer => {
      entry.bytes = buffer.length;
      try {
        const body = JSON.parse(buffer.toString("utf8"));
        entry.points = (body.series ?? []).reduce((sum, series) => sum + (series.points?.length ?? 0), 0);
        entry.rows = body.records?.rows?.length ?? 0;
        entry.providerMs = body.diagnostics?.totalMs ?? 0;
      } catch {
        // A refused or non-JSON response keeps zero points; its status still counts.
      }
    }).catch(() => {});
  });

  const pageURL = new URL(`${options.url}/dashboard/insights/`);
  pageURL.searchParams.set("dashboard", id);
  for (const query of options.queries) {
    const [key, ...rest] = query.split("=");
    pageURL.searchParams.set(key, rest.join("="));
  }
  await page.goto(pageURL.toString(), { waitUntil: "load" });
  await waitForSettled(page);
  const settledAt = Date.now();
  const firstLoadEnd = settledAt;

  // Ticks are consecutive 15 s windows that start once the first load has settled.
  await page.waitForTimeout(options.ticks * tickMs + settleQuietMs - (Date.now() - settledAt));
  await Promise.all(queries.map(entry => entry.body ?? Promise.resolve()));

  const firstLoad = queries.filter(entry => entry.startedAt < firstLoadEnd);
  const observed = queries.filter(entry => entry.startedAt >= settledAt && entry.startedAt < settledAt + options.ticks * tickMs);
  const observedTotals = totals(observed);

  const reloadFirstDataMs = await measureReload(page);
  await context.close();

  return {
    label: options.label,
    commit,
    range,
    delay: options.delay,
    firstLoad: totals(firstLoad, ["requests", "bytes", "points", "providerMs", "steps"]),
    perTick: {
      requests: mean(observedTotals.requests, options.ticks),
      bytes: mean(observedTotals.bytes, options.ticks),
      points: mean(observedTotals.points, options.ticks),
      steps: mean(observedTotals.steps, options.ticks),
      providerMs: mean(observedTotals.providerMs, options.ticks),
      refusals: observedTotals.refusals,
    },
    reloadFirstDataMs,
  };
}

async function saveCopy(range, id) {
  const source = await api.request.get(`${options.url}/api/insights/dashboards/${options.dashboard}`);
  if (!source.ok()) throw new Error(`Reading ${options.dashboard} failed with ${source.status()}`);
  const copy = await source.json();
  delete copy.customTimeRange;
  copy.id = id;
  copy.timeRange = range;
  copy.refreshInterval = 15;

  const target = `${options.url}/api/insights/dashboards/${id}`;
  let put = await api.request.put(target, { data: copy, headers: { "If-None-Match": "*" } });
  if (put.status() === 412) {
    const existing = await api.request.get(target);
    const etag = existing.headers().etag;
    if (!etag) throw new Error(`Copy ${id} exists but returned no ETag`);
    put = await api.request.put(target, { data: copy, headers: { "If-Match": etag } });
  }
  if (!put.ok()) throw new Error(`Saving ${id} failed with ${put.status()}: ${await put.text()}`);
}

async function waitForSettled(page) {
  await page.waitForSelector("[data-widget-id]", { timeout: 60_000 });
  let quietSince;
  const deadline = Date.now() + 120_000;
  while (Date.now() < deadline) {
    const busy = await page.locator('[data-widget-id] [aria-busy="true"]').count();
    if (busy === 0) {
      quietSince ??= Date.now();
      if (Date.now() - quietSince >= settleQuietMs) return;
    } else {
      quietSince = undefined;
    }
    await page.waitForTimeout(100);
  }
  throw new Error("The dashboard never stopped loading within 120 s");
}

async function measureReload(page) {
  const started = Date.now();
  await page.reload({ waitUntil: "load" });
  await page.locator(tileSelector).first().waitFor({ state: "visible", timeout: 120_000 });
  return Date.now() - started;
}

function requestedSteps(request) {
  try {
    const { start, end, step } = request.postDataJSON();
    if (!(step > 0)) return 0;
    return Math.floor((end - start) / step) + 1;
  } catch {
    // A body that is not JSON requests no steps.
    return 0;
  }
}

function totals(entries, keys = ["requests", "bytes", "points", "providerMs", "steps", "refusals"]) {
  const all = {
    requests: entries.length,
    bytes: entries.reduce((sum, entry) => sum + entry.bytes, 0),
    points: entries.reduce((sum, entry) => sum + entry.points, 0),
    providerMs: entries.reduce((sum, entry) => sum + entry.providerMs, 0),
    steps: entries.reduce((sum, entry) => sum + entry.steps, 0),
    refusals: entries.filter(entry => entry.status === 429).length,
  };
  return Object.fromEntries(keys.map(key => [key, all[key]]));
}

// The mean over the observed ticks, rounded to one decimal place.
function mean(total, ticks) {
  return Math.round((total / ticks) * 10) / 10;
}

function table(rows) {
  const header = "| Label | Range | Delay ms | First load requests | First load points | First load steps | Per tick requests | Per tick bytes | Per tick points | Per tick steps | Per tick provider ms | Per tick 429s | Reload to first data ms |";
  const divider = "|---|---|---|---|---|---|---|---|---|---|---|---|---|";
  const lines = rows.map(row => [
    row.label,
    row.range,
    row.delay,
    row.firstLoad.requests,
    row.firstLoad.points,
    row.firstLoad.steps,
    row.perTick.requests,
    row.perTick.bytes,
    row.perTick.points,
    row.perTick.steps,
    row.perTick.providerMs,
    row.perTick.refusals,
    row.reloadFirstDataMs,
  ].join(" | "));
  return [header, divider, ...lines.map(line => `| ${line} |`)].join("\n");
}

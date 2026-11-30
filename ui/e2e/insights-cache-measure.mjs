// Measures what one dashboard costs per refresh burst in the browser. Each range
// gets its own copy of the dashboard, opened in a fresh context, so the numbers
// before and after a client-side cache change come from the same procedure.
// The page does not name its build; pass --build so the output says what was served.
// Run by hand; it is not part of the e2e suite.
import { chromium } from "playwright";

const options = parseArguments(process.argv.slice(2));
const tickMs = 15_000;
const burstGapMs = 5_000;
const settleQuietMs = 1_000;
const tileSelector = "[data-widget-id] svg.ts-chart, [data-widget-id] [data-metric-value]";
const isQueryURL = url => new URL(url).pathname.endsWith("/api/insights/query");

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
for (const row of results) {
  console.log(`${row.range} steps per burst: warm-up [${row.warmupSteps.join(", ")}], counted [${row.burstSteps.join(", ")}]`);
  console.log(`${row.range} settle ms per burst: warm-up [${row.warmupSettleMs.join(", ")}], counted [${row.burstSettleMs.join(", ")}]`);
  console.log(`${row.range} metric steps per burst: warm-up [${row.warmupMetricSteps.join(", ")}], counted [${row.burstMetricSteps.join(", ")}]`);
}

function parseArguments(args) {
  const read = name => {
    const index = args.indexOf(name);
    return index === -1 ? undefined : args[index + 1];
  };
  const url = read("--url");
  const label = read("--label");
  const build = read("--build");
  if (!url || !label || !build) {
    throw new Error("usage: --url <origin> --label <text> --build <text> [--dashboard <id>] [--ranges 1h,24h,7d] [--ticks 6] [--warmup 0] [--delay <ms>] [--reloads 5] [--query key=value]");
  }
  const ticks = integerOption(read("--ticks") ?? "6", "--ticks", 1);
  const reloads = integerOption(read("--reloads") ?? "5", "--reloads", 1);
  const warmup = integerOption(read("--warmup") ?? "0", "--warmup", 0);
  const delay = Number(read("--delay") ?? "0");
  if (!Number.isFinite(delay) || delay < 0) throw new Error(`--delay must be a number of at least 0, got ${read("--delay")}`);
  const queries = args.flatMap((arg, index) => (arg === "--query" ? [args[index + 1]] : []));
  return {
    url: url.replace(/\/$/, ""),
    label,
    build,
    dashboard: read("--dashboard") ?? "local-gallery-service-pulse",
    ranges: (read("--ranges") ?? "1h,24h,7d").split(",").map(range => range.trim()).filter(Boolean),
    ticks,
    warmup,
    reloads,
    delay,
    queries,
  };
}

function integerOption(value, name, minimum) {
  const number = Number(value);
  if (!Number.isInteger(number) || number < minimum) throw new Error(`${name} must be an integer of at least ${minimum}, got ${value}`);
  return number;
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
    await page.route(isQueryURL, async route => {
      await sleep(options.delay);
      await route.continue();
    });
  }
  page.on("request", request => {
    if (request.method() !== "POST" || !isQueryURL(request.url())) return;
    const entry = { startedAt: Date.now(), status: 0, bytes: 0, points: 0, rows: 0, providerMs: 0, steps: requestedSteps(request), kind: requestKind(request), bodyRead: false, bodyError: undefined, endedAt: undefined };
    queries.push(entry);
    pending.set(request, entry);
  });
  page.on("response", response => {
    const entry = pending.get(response.request());
    if (!entry) return;
    entry.status = response.status();
    entry.body = response.body().then(buffer => {
      // Bytes are the decoded body size that Playwright returns, not the bytes on the wire.
      entry.bytes = buffer.length;
      try {
        const body = JSON.parse(buffer.toString("utf8"));
        entry.points = (body.series ?? []).reduce((sum, series) => sum + (series.points?.length ?? 0), 0);
        entry.rows = body.records?.rows?.length ?? 0;
        entry.providerMs = body.diagnostics?.totalMs ?? 0;
      } catch {
        // A refused or non-JSON response keeps zero points; its status still counts.
      }
      entry.bodyRead = true;
      entry.endedAt = Date.now();
    }).catch(error => {
      entry.endedAt = Date.now();
      entry.bodyRead = true;
      entry.bodyError = String(error);
    });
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

  const { warmupBursts, counted } = await observeBursts(queries, settledAt);
  const warmupEntries = warmupBursts.flat();
  const countedEntries = counted.flat();
  const firstLoad = queries.filter(entry => entry.startedAt < settledAt);
  await waitForResponses([...firstLoad, ...warmupEntries, ...countedEntries]);
  const observedTotals = totals(countedEntries);

  const reloadSamplesMs = await measureReloads(page);
  await context.close();

  return {
    label: options.label,
    build: options.build,
    range,
    delay: options.delay,
    bursts: counted.length,
    warmup: warmupBursts.length,
    warmupSteps: warmupBursts.map(burst => totals(burst).steps),
    warmupRequests: warmupBursts.map(burst => burst.length),
    warmupSettleMs: warmupBursts.map(settleMs),
    burstSettleMs: counted.map(settleMs),
    burstSteps: counted.map(burst => totals(burst).steps),
    burstRequests: counted.map(burst => burst.length),
    warmupMetricSteps: warmupBursts.map(burst => totals(burst).metricSteps),
    burstMetricSteps: counted.map(burst => totals(burst).metricSteps),
    firstLoad: totals(firstLoad, ["requests", "bytes", "points", "providerMs", "steps", "metricRequests", "metricSteps", "rows"]),
    perTick: {
      requests: mean(observedTotals.requests, options.ticks),
      bytes: mean(observedTotals.bytes, options.ticks),
      points: mean(observedTotals.points, options.ticks),
      steps: mean(observedTotals.steps, options.ticks),
      metricRequests: mean(observedTotals.metricRequests, options.ticks),
      metricSteps: mean(observedTotals.metricSteps, options.ticks),
      providerMs: mean(observedTotals.providerMs, options.ticks),
      settleMs: mean(counted.map(settleMs).reduce((sum, value) => sum + value, 0), counted.length),
      rows: mean(observedTotals.rows, options.ticks),
      refusals: observedTotals.refusals,
    },
    reloadFirstDataMs: median(reloadSamplesMs),
    reloadSamplesMs,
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

// Waits until options.warmup + options.ticks complete refresh bursts have been seen after settle.
// The first options.warmup are returned apart, and are observed but not averaged.
// A request that starts 5 s or more after the previous one begins a new burst,
// and a burst is complete once 5 s have passed since its last request started.
async function observeBursts(queries, settledAt) {
  const needed = options.warmup + options.ticks;
  const deadline = settledAt + (needed + 2) * tickMs;
  for (;;) {
    const complete = completeBursts(queries, settledAt, Date.now());
    if (complete.length >= needed) {
      return {
        warmupBursts: complete.slice(0, options.warmup),
        counted: complete.slice(options.warmup, needed),
      };
    }
    if (Date.now() >= deadline) {
      throw new Error(`Saw ${complete.length} complete refresh bursts after settle, needed ${needed} (${options.warmup} warm-up and ${options.ticks} counted), within ${(needed + 2) * tickMs / 1000} s`);
    }
    await sleep(250);
  }
}

function completeBursts(queries, settledAt, now) {
  const starts = queries.filter(entry => entry.startedAt >= settledAt).sort((a, b) => a.startedAt - b.startedAt);
  const bursts = [];
  for (const entry of starts) {
    const last = bursts.at(-1);
    if (last && entry.startedAt - last.at(-1).startedAt < burstGapMs) last.push(entry);
    else bursts.push([entry]);
  }
  return bursts.filter(burst => now - burst.at(-1).startedAt >= burstGapMs);
}

// Every counted request must have a status and a read body before anything is totalled.
async function waitForResponses(entries) {
  const deadline = Date.now() + options.delay + 10_000;
  while (entries.some(entry => !entry.bodyRead) && Date.now() < deadline) await sleep(100);
  const missing = entries.filter(entry => entry.status === 0 || !entry.bodyRead);
  if (missing.length > 0) {
    throw new Error(`${missing.length} of ${entries.length} counted requests had no response within ${options.delay + 10_000} ms`);
  }
  const failed = entries.filter(entry => entry.bodyError);
  if (failed.length > 0) throw new Error(`${failed.length} counted responses failed to read: ${failed[0].bodyError}`);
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

async function measureReloads(page) {
  const samples = [];
  for (let index = 0; index < options.reloads; index += 1) {
    await waitForSettled(page);
    const started = Date.now();
    await page.reload({ waitUntil: "commit" });
    await page.locator(tileSelector).first().waitFor({ state: "visible", timeout: 120_000 });
    samples.push(Date.now() - started);
  }
  return samples;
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

// The request body's kind; only "metrics" range queries are evaluated per step.
function requestKind(request) {
  try {
    return request.postDataJSON().kind ?? "";
  } catch {
    return "";
  }
}

// How long a burst took to settle: from its first request starting to its last response ending.
function settleMs(burst) {
  const started = Math.min(...burst.map(entry => entry.startedAt));
  const ended = Math.max(...burst.map(entry => entry.endedAt ?? entry.startedAt));
  return ended - started;
}

function totals(entries, keys = ["requests", "bytes", "points", "providerMs", "steps", "metricRequests", "metricSteps", "rows", "refusals"]) {
  const metrics = entries.filter(entry => entry.kind === "metrics");
  const all = {
    requests: entries.length,
    bytes: entries.reduce((sum, entry) => sum + entry.bytes, 0),
    points: entries.reduce((sum, entry) => sum + entry.points, 0),
    providerMs: entries.reduce((sum, entry) => sum + entry.providerMs, 0),
    steps: entries.reduce((sum, entry) => sum + entry.steps, 0),
    metricRequests: metrics.length,
    metricSteps: metrics.reduce((sum, entry) => sum + entry.steps, 0),
    rows: entries.reduce((sum, entry) => sum + entry.rows, 0),
    refusals: entries.filter(entry => entry.status === 429).length,
  };
  return Object.fromEntries(keys.map(key => [key, all[key]]));
}

// The mean over the observed bursts, rounded to one decimal place.
function mean(total, bursts) {
  return Math.round((total / bursts) * 10) / 10;
}

function median(values) {
  const sorted = [...values].sort((a, b) => a - b);
  const middle = Math.floor(sorted.length / 2);
  return sorted.length % 2 ? sorted[middle] : (sorted[middle - 1] + sorted[middle]) / 2;
}

function sleep(ms) {
  return new Promise(resolve => setTimeout(resolve, ms));
}

function table(rows) {
  const header = "| Label | Build | Range | Delay ms | Warm-up | Bursts | First load requests | First load points | First load steps | Per tick requests | Per tick bytes | Per tick points | Per tick steps | Per tick metric requests | Per tick metric steps | Per tick provider ms | Per tick settle ms | Per tick 429s | Reload median ms |";
  const divider = "|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|";
  const lines = rows.map(row => [
    row.label,
    row.build,
    row.range,
    row.delay,
    row.warmup,
    row.bursts,
    row.firstLoad.requests,
    row.firstLoad.points,
    row.firstLoad.steps,
    row.perTick.requests,
    row.perTick.bytes,
    row.perTick.points,
    row.perTick.steps,
    row.perTick.metricRequests,
    row.perTick.metricSteps,
    row.perTick.providerMs,
    row.perTick.settleMs,
    row.perTick.refusals,
    row.reloadFirstDataMs,
  ].join(" | "));
  return [header, divider, ...lines.map(line => `| ${line} |`)].join("\n");
}

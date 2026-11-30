# Insights Data Layer (Track 1) Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** A dashboard tile asks its provider only for samples it does not already hold, and a tile that was seen before paints its last data at once with its age.

**Architecture:** A series store wraps the existing query scheduler as a `QueryFetcher`. It keeps samples per series on an absolute time grid and turns a sliding window into a small tail request plus a head request. A snapshot store saves each widget's last result in IndexedDB, and `useWidgetQuery` reports when the result on screen is old. Nothing changes on the server.

**Tech Stack:** TypeScript, React 19, Vitest (happy-dom), Playwright 1.61 e2e, IndexedDB. No new dependency.

**Spec:** `docs/superpowers/specs/2026-11-30-insights-engine-uplift-design.md`, section "Track 1: data layer". Read it with this plan.

## Global Constraints

- Work in the worktree `.worktrees/insights-data-layer` on branch `issue/insights-data-layer`, created from `origin/master`. All paths below are relative to that worktree.
- Node: every `npm`, `npx` and `node` command in `ui/` runs with the pinned version first on `PATH`: prefix it with `PATH="$HOME/.nvm/versions/node/v$(cat ../.nvmrc)/bin:$PATH"`. The commands below leave the prefix out.
- Shell: an `rtk` hook rewrites some commands. If `grep`, `ls`, `find`, `tail` or `wc` misbehaves, prefix the command with `rtk proxy`.
- No new npm dependency.
- None of the new modules imports `./client`. `query.ts` and `canvas.tsx` must not import it either (Widget Lab type-checks them without the generated protobuf code).
- First-view budget: `node scripts/check-insights-budget.mjs` passes with its limits unchanged (`jsGzip` 733,000, `cssGzip` 44,900).
- Exact values: a merged result holds the provider's values unchanged. Nothing is interpolated, rounded or filled.
- A stale reading never raises or clears attention and is never shown without its age.
- New CSS transitions use the Gamma duration tokens, which are zero under reduced motion.
- `aria-busy` and the "Widget waiting to load" label keep their meaning.
- Snapshots belong to the signed-in principal and are removed on sign-out.
- Constants from the spec: `SETTLE_SECONDS` 300; self-check on the first merged answer and every 20th after; store cap 16 MB; snapshot age 24 h, 1 MB per entry, 32 MB total, one write per widget per 30 s; database name `paprika-insights`; stale after 90 s; switch `?insightsCache=off`; warm-up after 150 ms on six widgets.
- Commits: conventional style, `feat(insights): …`, `test(insights): …`, `docs(insights): …`. The pre-commit hook runs from the main checkout. If it fails for a reason unrelated to the staged change, run `bash .githooks/pre-commit` in the worktree; if that passes, commit with `--no-verify`.
- Pushes, pull requests and deploys need the owner's go-ahead. Everything else in this plan is local.

## Review Focus

Each line names an input the spec implies and the task whose tests pin it.

1. A series appears or disappears between ticks (pods restart). The merged result drops values a newer response no longer returns and adds the new series. Task 4, test `drops values a later response no longer returns, and appends a new series`.
2. The tab was hidden longer than the window (a laptop slept). Stored samples no longer overlap the new window, so the store fetches the whole window and serves nothing older. Task 4, test `fetches the whole window when stored samples no longer overlap it`.
3. IndexedDB is unavailable or throws (private window, blocked storage, full quota). The dashboard works as it does today and shows no error. Task 7, test `a backend that fails on every call degrades to no snapshots`.
4. Another person signs in on the same browser. Their page never shows the first person's snapshot, and the first person's records are deleted. Task 7, test `removes another principal's records on creation`.
5. A slow response lands after a newer one. The older response does not replace newer samples. Task 4, test `an older response never replaces newer samples`.

## File Structure

| File | Responsibility |
|---|---|
| `ui/src/features/insights/series-grid.ts` (new) | Pure grid arithmetic: grid window, missing range, tail and head requests, settled range. |
| `ui/src/features/insights/series-store.ts` (new) | `createSeriesStore`: per-identity samples, planning, merging, refusal, self-check, eviction. |
| `ui/src/features/insights/query.ts` | Call options (priority, receipt), `QuerySource`, `record`, age of the shown result in `useWidgetQuery`. |
| `ui/src/features/insights/query-diagnostics.ts`, `query-inspector.tsx` | `reuse: "store" \| "tail"` and its display. |
| `ui/src/lib/insights-storage.ts` (new) | The snapshot database name and `deleteInsightsSnapshots()`. |
| `ui/src/features/insights/snapshot-store.ts` (new) | Snapshot policy: bounds, throttle, principal scope, pruning, memory backend. |
| `ui/src/features/insights/snapshot-idb.ts` (new) | The IndexedDB backend. |
| `ui/src/features/insights/shell/workspace-backend.ts` | Carries `seriesStore` and `snapshots` to the shell. |
| `ui/src/features/insights/shell/use-dashboard-data.ts` | Puts the store between the resolved fetcher and the scheduler. |
| `ui/src/features/insights/canvas.tsx`, `insights.module.css` | Snapshot read and write, stale presentation, prefetch priority. |
| `ui/src/features/insights/use-dashboard-warmup.ts` (new) | Warm-up on hover or focus. |
| `ui/e2e/insights-cache-measure.mjs` (new) | The measurement script. |
| `ui/e2e/insights-series-cache.e2e.mjs` (new) | Browser checks for the store and snapshots. |
| `docs/design/insights/client-cache.md` (new) | What is cached, its bounds and switches. |
| `docs/design/insights/receipts/client-cache-measurements.md` (new) | Before and after numbers. |

The shell passes values between hooks positionally, and `shell/shell-contract.test.ts` checks that call sites and definitions list the same names. Add a parameter by adding the same name at the definition, at the call in `insights-app.tsx`, and in `shell/types.ts` where a tuple is named.

---

### Task 1: Branch, measurement script and baseline

**Files:**
- Create: `ui/e2e/insights-cache-measure.mjs`
- Create: `docs/design/insights/receipts/client-cache-measurements.md`
- Move in: the spec and this plan, which are untracked in the main checkout

**Interfaces:**
- Produces: `node e2e/insights-cache-measure.mjs --url <origin> --label <text> [--dashboard <id>] [--ranges 1h,24h,7d] [--ticks 6] [--query key=value]`. It prints one JSON line per range and a Markdown table. `--query` adds a parameter to the dashboard URL it opens.

- [ ] **Step 1: Create the worktree and commit the documents**

```bash
cd /Users/benebsworth/projects/paprika
git fetch origin
git worktree add .worktrees/insights-data-layer -b issue/insights-data-layer origin/master
mkdir -p .worktrees/insights-data-layer/docs/superpowers/specs .worktrees/insights-data-layer/docs/superpowers/plans
mv docs/superpowers/specs/2026-11-30-insights-engine-uplift-design.md .worktrees/insights-data-layer/docs/superpowers/specs/
mv docs/superpowers/plans/2026-11-30-insights-data-layer.md .worktrees/insights-data-layer/docs/superpowers/plans/
cd .worktrees/insights-data-layer
git add docs/superpowers && git commit -m "docs(insights): engine uplift design and data-layer plan"
cd ui && npm ci
```

- [ ] **Step 2: Write `ui/e2e/insights-cache-measure.mjs`**

A Playwright script, not a suite (no `.e2e.mjs` suffix, so the suite manifest ignores it). For each range it:

1. Reads `GET {url}/api/insights/dashboards/{dashboard}` with `page.request` (default `local-gallery-service-pulse`), and writes a copy with `PUT {url}/api/insights/dashboards/cache-measure-{range}` and header `If-None-Match: *` (on 412, read the copy's ETag and send `If-Match`). The copy sets `id`, `timeRange: range`, `refreshInterval: 15` and removes `customTimeRange`.
2. Opens `{url}/dashboard/insights/?dashboard=cache-measure-{range}` in a fresh context (viewport 1512×900, `reducedMotion: "reduce"`) and waits until no `[data-widget-id] [aria-busy="true"]` remains.
3. Listens to every response for `POST /api/insights/query`. For each it records the body byte length, `series[].points.length` summed, `records.rows.length`, `diagnostics.totalMs` and the HTTP status.
4. Reports the first load apart from the ticks, then observes `--ticks` refresh ticks of 15 s and reports the median per tick of: requests, bytes, points, provider milliseconds, and the count of 429s.
5. Reloads and reports `reloadFirstDataMs`: the time from calling `page.reload()` to the first `[data-widget-id] svg.ts-chart, [data-widget-id] [data-metric-value]` being visible.

Output per range: `{ label, commit, range, firstLoad: { requests, bytes, points, providerMs }, perTick: { requests, bytes, points, providerMs, refusals }, reloadFirstDataMs }`.

- [ ] **Step 3: Record the baseline**

Check free disk first: `df -h /System/Volumes/Data` must show at least 30 GB free. From the worktree root, start the gallery stack in the background: `node demo/insights-gallery/up.mjs --rebuild-ui`. It prints `Open: http://127.0.0.1:<port>/…`. Confirm the listener is the process just started: `lsof -nP -iTCP:<port> -sTCP:LISTEN`.

Run: `cd ui && node e2e/insights-cache-measure.mjs --url http://127.0.0.1:<port> --label baseline`
Expected: exit 0, three rows. For the 24h row `perTick.points` is about 289 times the number of metric widgets on the board.

Write the table to `docs/design/insights/receipts/client-cache-measurements.md` under a heading `## Baseline (<commit>)`, with the date and the command. Stop the stack, then restore the tracked files it rewrites: `git checkout -- demo/insights-gallery/__pycache__`.

- [ ] **Step 4: Commit**

```bash
git add ui/e2e/insights-cache-measure.mjs docs/design/insights/receipts/client-cache-measurements.md
git commit -m "test(insights): measure dashboard query cost per refresh tick"
```

---

### Task 2: Grid arithmetic

**Files:**
- Create: `ui/src/features/insights/series-grid.ts`
- Test: `ui/src/features/insights/series-grid.test.ts`

**Interfaces:**
- Produces:

```ts
/** Samples younger than this are provisional and are read again on the next tick. */
export const SETTLE_SECONDS = 300
/** A window with fewer grid points passes through. An SLO widget asks for one step that spans its range. */
export const MIN_GRID_POINTS = 8
/** Seconds. `last` is the newest sample the request itself would return: start + floor((end − start) / step) × step. */
export interface GridWindow { step: number; g0: number; g1: number; last: number }
/** Inclusive grid times in seconds. */
export interface GridRange { from: number; to: number }

export function gridWindow(request: { start: number; end: number; step: number }): GridWindow | null
export function missingRange(window: GridWindow, settled: readonly GridRange[]): GridRange | null
export function coveredRanges(settled: readonly GridRange[], added: GridRange, step: number): GridRange[]
export function tailRequest(missing: GridRange, step: number): { start: number; end: number }
export function headRequest(window: GridWindow): { start: number; end: number } | null
export function settledRange(fetched: GridRange, step: number, dispatchedAtSeconds: number): GridRange | null
export function onGrid(timestampMs: number, step: number): boolean
```

- [ ] **Step 1: Write the failing tests**

```ts
import { describe, expect, it } from "vitest"
import { coveredRanges, gridWindow, headRequest, missingRange, onGrid, settledRange, tailRequest } from "./series-grid"

// A 24 h window that ends 215 s past a 300 s grid line.
const live = { start: 1_700_000_015, end: 1_700_086_415, step: 300 }
const window = { step: 300, g0: 1_700_000_100, g1: 1_700_086_200, last: 1_700_086_415 }

describe("gridWindow", () => {
  it("finds the grid inside a window and the request's own newest sample", () => {
    expect(gridWindow(live)).toEqual(window)
  })
  it("keeps a window that already sits on the grid", () => {
    expect(gridWindow({ start: 1_700_000_100, end: 1_700_086_500, step: 300 }))
      .toEqual({ step: 300, g0: 1_700_000_100, g1: 1_700_086_500, last: 1_700_086_500 })
  })
  it("reads an exclusive end: the newest sample is a step before it", () => {
    expect(gridWindow({ start: 1_699_913_615, end: 1_700_000_014.999, step: 300 }))
      .toEqual({ step: 300, g0: 1_699_913_700, g1: 1_699_999_800, last: 1_699_999_715 })
  })
  it.each([
    ["a fractional step", { start: 0, end: 86_400, step: 7.5 }],
    ["a zero step", { start: 0, end: 86_400, step: 0 }],
    ["a bound that is not finite", { start: 0, end: Number.NaN, step: 300 }],
    ["one step that spans the range", { start: 1_700_000_000, end: 1_700_003_600, step: 3600 }],
    ["fewer than eight grid points", { start: 100, end: 2_199, step: 300 }],
  ])("returns null for %s", (_name, request) => expect(gridWindow(request)).toBeNull())
  it("accepts exactly eight steps", () => expect(gridWindow({ start: 0, end: 2_400, step: 300 })).not.toBeNull())
})

describe("missingRange", () => {
  const g0 = window.g0, g1 = window.g1
  it("is the whole grid when nothing is settled", () => expect(missingRange(window, [])).toEqual({ from: g0, to: g1 }))
  it("is the newest sample when the rest is settled", () => expect(missingRange(window, [{ from: g0, to: g1 - 300 }])).toEqual({ from: g1, to: g1 }))
  it("is null when every grid time is settled", () => expect(missingRange(window, [{ from: g0 - 900, to: g1 + 300 }])).toBeNull())
  it("is a hole in the middle", () => expect(missingRange(window, [{ from: g0, to: g0 + 600 }, { from: g0 + 1500, to: g1 }])).toEqual({ from: g0 + 900, to: g0 + 1200 }))
  it("bounds holes on both sides", () => expect(missingRange(window, [{ from: g0 + 900, to: g1 - 900 }])).toEqual({ from: g0, to: g1 }))
})

describe("requests", () => {
  it("pads a one-sample tail a step to the left, because the server refuses end <= start", () => {
    expect(tailRequest({ from: 1_700_086_200, to: 1_700_086_200 }, 300)).toEqual({ start: 1_700_085_900, end: 1_700_086_200 })
    expect(tailRequest({ from: 1_700_085_600, to: 1_700_086_200 }, 300)).toEqual({ start: 1_700_085_600, end: 1_700_086_200 })
  })
  it("asks for the head only when the newest sample is off the grid", () => {
    expect(headRequest(window)).toEqual({ start: 1_700_086_115, end: 1_700_086_415 })
    expect(headRequest({ step: 300, g0: 1_700_000_100, g1: 1_700_086_500, last: 1_700_086_500 })).toBeNull()
    expect(headRequest({ step: 300, g0: 1_699_913_700, g1: 1_699_999_800, last: 1_699_999_715 })).toBeNull()
  })
})

describe("settledRange", () => {
  it("settles samples at least 300 s older than the fetch", () => {
    expect(settledRange({ from: 1_700_085_600, to: 1_700_086_200 }, 300, 1_700_086_415)).toEqual({ from: 1_700_085_600, to: 1_700_085_900 })
    expect(settledRange({ from: 1_700_086_200, to: 1_700_086_200 }, 300, 1_700_086_415)).toBeNull()
  })
})

describe("coveredRanges", () => {
  it("joins ranges one step apart and keeps others apart", () => {
    expect(coveredRanges([{ from: 0, to: 600 }], { from: 900, to: 1200 }, 300)).toEqual([{ from: 0, to: 1200 }])
    expect(coveredRanges([{ from: 0, to: 600 }], { from: 1500, to: 1800 }, 300)).toEqual([{ from: 0, to: 600 }, { from: 1500, to: 1800 }])
    expect(coveredRanges([{ from: 0, to: 900 }, { from: 1800, to: 2400 }], { from: 600, to: 1800 }, 300)).toEqual([{ from: 0, to: 2400 }])
  })
})

describe("onGrid", () => {
  it("accepts whole grid milliseconds only", () => {
    expect(onGrid(1_700_086_200_000, 300)).toBe(true)
    expect(onGrid(1_700_086_215_000, 300)).toBe(false)
    expect(onGrid(1_700_086_200_500, 300)).toBe(false)
  })
})
```

- [ ] **Step 2: Run to confirm failure**

Run: `cd ui && npx vitest run src/features/insights/series-grid.test.ts`
Expected: FAIL, the module does not exist.

- [ ] **Step 3: Implement the seven functions in `series-grid.ts`**

`gridWindow` returns null unless `step` is a positive integer, both bounds are finite, and `(end − start) / step >= MIN_GRID_POINTS`. No imports.

- [ ] **Step 4: Run to confirm pass**

Run: `cd ui && npx vitest run src/features/insights/series-grid.test.ts`
Expected: PASS, 19 tests.

- [ ] **Step 5: Commit**

```bash
git add ui/src/features/insights/series-grid.ts ui/src/features/insights/series-grid.test.ts
git commit -m "feat(insights): grid arithmetic for incremental series fetches"
```

---

### Task 3: Scheduler call options, priority and receipts

**Files:**
- Modify: `ui/src/features/insights/query.ts:30-65` (types, `createResolvedQueryFetcher`), `:85-100` (`PendingQuery`), `:154-408` (`createQueryScheduler`)
- Modify: `ui/src/features/insights/query-diagnostics.ts:17-48`
- Modify: `ui/src/features/insights/query-inspector.tsx:40-41`, `:89`, `:137`, `:143`, `:178`
- Modify: `docs/design/insights/query-diagnostics.md`
- Test: `ui/src/features/insights/query-priority.test.ts` (new), `ui/src/features/insights/query-inspector.test.tsx`

**Interfaces:**
- Produces, in `query.ts`:

```ts
export type QueryPriority = "interactive" | "background"
export interface QueryCallOptions {
  /** Defaults to "interactive". */
  priority?: QueryPriority
  /** Set by the series store. Copied onto the receipt of the execution this call starts. */
  receipt?: { reuse: "tail"; reusedPoints: number }
}
/** The transport a scheduler runs. */
export type QuerySource = (request: QueryRequest, signal: AbortSignal) => Promise<QueryResult>
export type QueryFetcher = ((request: QueryRequest, signal: AbortSignal, options?: QueryCallOptions) => Promise<QueryResult>) & {
  requestIdentity?: (request: QueryRequest) => string
  requestRevision?: QueryFetcher
  diagnostics?: QueryDiagnosticStore
  /** Adds a receipt for an answer that made no request. A scheduler provides it. */
  record?: (request: QueryRequest, data: QueryResult, reusedPoints: number) => void
}
export function createQueryScheduler(source: QuerySource, options?: QuerySchedulerOptions): QueryFetcher
```

- In `query-diagnostics.ts`: `reuse: "none" | "cache" | "store" | "tail"` and `readonly reusedPoints?: number`.
- `createResolvedQueryFetcher` forwards `options` to the scheduler and copies `record`.

Scheduler rules:
- An entry has a priority. A caller that joins a queued entry with `"interactive"` makes the entry interactive.
- `drain` starts the first queued interactive entry that is not held. It starts a background entry only when no startable interactive entry is queued and `active < concurrency − min(1, concurrency − 1)`, so one slot stays free unless concurrency is 1.
- `record` adds a finished receipt: `reuse: "store"`, `reusedPoints`, the counts of `data`, and zero durations.

- [ ] **Step 1: Write the failing tests in `query-priority.test.ts`**

Use the conventions of `query-capacity.test.ts` (fake timers, `request` and `data` constants). A helper `gate()` returns a source whose calls stay pending until `release(query)` is called, and records the order in which queries start.

```ts
it("starts a queued interactive query before a background one queued earlier", async () => {
  const { source, started, release } = gate()
  const scheduler = createQueryScheduler(source, { concurrency: 2, cacheTTL: 0 })
  const run = (query: string, priority?: QueryPriority) => scheduler({ ...request, query }, new AbortController().signal, { priority })
  void run("a"); void run("b")
  void run("background", "background"); void run("interactive")
  await vi.advanceTimersByTimeAsync(0)
  expect(started).toEqual(["a", "b"])
  release("a"); await vi.advanceTimersByTimeAsync(0)
  expect(started).toEqual(["a", "b", "interactive"])
})
it("keeps one slot free of background work", async () => {
  // concurrency 2: of two background queries, only the first starts until it finishes
  expect(started).toEqual(["first"]); release("first"); await vi.advanceTimersByTimeAsync(0)
  expect(started).toEqual(["first", "second"])
})
it("runs background work when concurrency is 1 and nothing interactive waits", …)   // started equals ["only"]
it("raises a queued background entry that an interactive caller joins", …)          // order: ["a", "b", "shared", "other"] where "shared" was queued as background before "other" (interactive) and then joined
it("copies a tail receipt onto the execution it starts", async () => {
  await scheduler(request, signal, { receipt: { reuse: "tail", reusedPoints: 287 } })
  expect(scheduler.diagnostics!.getSnapshot().at(-1)).toMatchObject({ reuse: "tail", reusedPoints: 287, state: "complete" })
})
it("records an answer that made no request", () => {
  scheduler.record!(request, { series: [{ name: "a", labels: {}, points: [{ timestamp: 1, value: 1 }] }] }, 289)
  expect(scheduler.diagnostics!.getSnapshot().at(-1)).toMatchObject({ reuse: "store", reusedPoints: 289, state: "complete", totalMs: 0, counts: { series: 1, points: 1 } })
  expect(source).not.toHaveBeenCalled()
})
it("forwards call options through a resolved fetcher", …)   // createResolvedQueryFetcher(scheduler, r => r) passes { priority: "background" } to a spy scheduler and exposes its record
```

In `query-inspector.test.tsx` add one test that renders the inspector with a `reuse: "store"` receipt (`reusedPoints: 289`) and a `reuse: "tail"` receipt (`reusedPoints: 287`) and expects:
- the row label `Series cache` for the store receipt;
- after selecting it: `Answered from the series cache: 289 samples, no request.`
- after selecting the tail receipt: `Fetched only the newest samples. 287 earlier samples came from the series cache.`
- the execution count counts the tail receipt and not the store receipt.

- [ ] **Step 2: Run to confirm failure**

Run: `cd ui && npx vitest run src/features/insights/query-priority.test.ts src/features/insights/query-inspector.test.tsx`
Expected: FAIL on the new tests.

- [ ] **Step 3: Implement**

Change the types, `PendingQuery`, `schedule`, `drain` and `createResolvedQueryFetcher` as the Interfaces block says. In the inspector treat `"store"` as `"cache"` is treated today for the icon, the timeline marker and the aria-label word (`series cache`), and count executions as `reuse === "none" || reuse === "tail"`. Add a paragraph to `docs/design/insights/query-diagnostics.md` that names the two new values.

- [ ] **Step 4: Run the scheduler's whole neighbourhood**

Run: `cd ui && npx vitest run src/features/insights/query-priority.test.ts src/features/insights/query.test.tsx src/features/insights/query-capacity.test.ts src/features/insights/query-diagnostics.test.ts src/features/insights/query-inspector.test.tsx src/features/insights/idle-prefetch.test.ts`
Expected: PASS, with no change to an existing test.

- [ ] **Step 5: Commit**

```bash
git add ui/src/features/insights/query.ts ui/src/features/insights/query-diagnostics.ts ui/src/features/insights/query-inspector.tsx ui/src/features/insights/query-priority.test.ts ui/src/features/insights/query-inspector.test.tsx docs/design/insights/query-diagnostics.md
git commit -m "feat(insights): query priorities and receipts for reused series"
```

---

### Task 4: Series store

**Files:**
- Create: `ui/src/features/insights/series-store.ts`
- Modify: `ui/src/features/insights/schema.ts:1048` (`QueryResult`)
- Test: `ui/src/features/insights/series-store.test.ts`

**Interfaces:**
- Consumes: Task 2's functions; Task 3's `QueryFetcher`, `QueryCallOptions`, `record`.
- Produces:

```ts
// schema.ts, on QueryResult
/** Set by the series store on a merged answer. `step` is in seconds; `settledUntil` is the newest settled grid sample in Unix milliseconds, absent when none is settled. */
grid?: { step: number; settledUntil?: number }

// series-store.ts
export interface SeriesStoreOptions {
  /** Whether a request may be answered from stored samples. The host checks the provider; the store checks the grid. */
  eligible: (request: QueryRequest) => boolean
  /** Unix seconds. Defaults to () => Date.now() / 1000. */
  now?: () => number
  /** Estimated bytes held before the least recently used identity is dropped. Default 16 * 1024 * 1024. */
  maxBytes?: number
  /** Merged answers between self-checks after the first. Default 20. */
  checkEvery?: number
}
export interface SeriesStoreStats { identities: number; samples: number; bytes: number; mismatches: number; unmergeable: number }
export type SeriesStoreFetcher = QueryFetcher & { stats: () => SeriesStoreStats }
export function createSeriesStore(scheduler: QueryFetcher, options: SeriesStoreOptions): SeriesStoreFetcher
/** True when the request's provider publishes minStepSeconds and the step is at least that. */
export function providerEligibility(providers: () => readonly Provider[]): (request: QueryRequest) => boolean
```

Behaviour, in the order the store decides:

1. **Pass through.** Call `scheduler(request, signal, options)` and return its result unchanged when `request.kind !== "metrics"`, `request.traceId` is set, `!eligible(request)`, `gridWindow(request)` is null, or the identity is marked unmergeable.
2. **Identity.** `JSON.stringify([providerId, query, step])`. The requests that reach the store are already resolved.
3. **First sight.** The identity holds no sample in `[g0, g1]` and has not been seen:
   - start and end are on the grid: run the request, store it, return it with `grid`;
   - priority is `"background"`: seed (rule 4);
   - otherwise: mark the identity seen and pass through.
4. **Seed or merge.** `missing = missingRange(window, settled)`. Send `tailRequest(missing)` when `missing` is not null and `headRequest(window)` when it is not null, the tail first and without waiting for it, each as `scheduler({ ...request, start, end }, signal, { priority, receipt: { reuse: "tail", reusedPoints } })`, where `reusedPoints` is the number of stored settled samples inside the window. When neither is needed, call `scheduler.record?.(request, merged, reusedPoints)` and resolve at once.
5. **Apply a response** for the range it asked for:
   - refuse it when it is truncated (`truncated` or `truncation`), two of its series share `seriesKey`, or a timestamp is not `onGrid`. A refusal marks the identity unmergeable, drops its samples, and answers this call by passing the original request through;
   - otherwise delete every stored value in the range, for every series, then insert the response's values, and add `settledRange(range, step, dispatchedAt)` to the settled ranges, where `dispatchedAt` is `now()` when the request was sent;
   - a response dispatched before the last one applied fills grid times that hold no value and replaces nothing.
6. **Answer.** Every stored value in `[g0, g1]`, plus the head response's sample at `last`, as `{ series, grid }`. A series with no point in the window is left out. Series keep the order of the latest response that covered the whole window; a series first seen in a tail is appended. The head sample is not stored.
7. **Self-check.** After the first answer that used a sample stored by an earlier call, and after every `checkEvery`-th such answer, send `{ ...request, start: g0, end: g1 }` at `"background"` priority with the store's own abort signal. When it returns, compare it with the answer at every settled timestamp, per `seriesKey`, with `Object.is` on values. A difference adds one to `mismatches`, drops the identity and marks it unmergeable. A match is applied as a response. A failed check changes nothing and the next merged answer checks again. The check never delays or changes an answer.
8. **Evict.** Per identity, keep the windows asked for in the last 600 s; drop samples older than the smallest `g0` among them. Estimate 16 bytes per sample plus 2 bytes per character of each series key. Over `maxBytes`, drop the least recently used identity.
9. **Abort and errors.** Sub-requests get the caller's signal. A rejected sub-request rejects the call with its error; a sub-response that did succeed is still applied.

The returned fetcher exposes `diagnostics` from the scheduler and sets no `requestIdentity`.

- [ ] **Step 1: Write the failing tests**

A harness at the top of `series-store.test.ts`:

```ts
const STEP = 300
/** A fake scheduler over a provider whose value at second t is t % 997. `series(t)` names the series alive at t. */
function harness(options: { series?: (t: number) => string[]; value?: (name: string, t: number, request: QueryRequest) => number; store?: Partial<SeriesStoreOptions> } = {}): {
  store: SeriesStoreFetcher
  /** Every request the scheduler saw, with its call options, in order. */
  calls: { request: QueryRequest; options?: QueryCallOptions }[]
  record: Mock
  /** Sets the clock in Unix seconds. */
  at(seconds: number): void
  /** A 24 h metrics request ending at `end`. */
  day(end: number, extra?: Partial<QueryRequest>): QueryRequest
  ask(request: QueryRequest, options?: QueryCallOptions): Promise<QueryResult>
}
/** The scheduler's answer: one point per series at request.start + k × step, up to request.end, timestamps in milliseconds. */
```

Ranges below use `T = 1_700_086_415` (215 s past a grid line), `G1 = 1_700_086_200`, `G0 = 1_700_000_100`.

```ts
it("passes an ineligible request through unchanged", …)
// for each of: eligible false, kind "records", traceId set, step 7.5, start/end/step = 0/3600/3600:
// calls has exactly the original request, the result has no `grid`

it("passes the first off-grid request through and seeds on the next", async () => {
  h.at(T); const first = await h.ask(h.day(T))
  expect(h.calls.map(c => [c.request.start, c.request.end])).toEqual([[T - 86_400, T]])
  expect(first.grid).toBeUndefined()
  h.at(T + 15); const second = await h.ask(h.day(T + 15))
  expect(h.calls.slice(1).map(c => [c.request.start, c.request.end])).toEqual([[G0, G1], [T + 15 - 300, T + 15]])
  expect(second.grid).toEqual({ step: 300, settledUntil: (G1 - 300) * 1000 })
  expect(second.series![0].points).toHaveLength(289)                      // 288 grid samples and the head
  expect(second.series![0].points.at(-1)).toEqual({ timestamp: (T + 15) * 1000, value: (T + 15) % 997 })
})

it("fetches only the provisional tail and the head on a later tick", async () => {
  // after the two calls above
  h.at(T + 30); const third = await h.ask(h.day(T + 30))
  const sent = h.calls.slice(3).filter(c => c.options?.priority !== "background")
  expect(sent.map(c => [c.request.start, c.request.end])).toEqual([[G1 - 300, G1], [T + 30 - 300, T + 30]])
  expect(sent[0].options?.receipt).toEqual({ reuse: "tail", reusedPoints: 287 })
  expect(third.series![0].points.map(p => p.value)).toEqual(expected(G0, G1, T + 30))   // t % 997 at each grid time, then the head
})

it("seeds at once when the request is already on the grid", …)
// day(G1 + 300) with the clock at G1 + 300 (start is on the grid too): one call, result.grid defined;
// a second on-grid call 300 s later sends one non-background request [G1 + 300, G1 + 600] and no head

it("seeds at once for a background request", …)
// first sight with { priority: "background" }: calls are [G0, G1] and the head, both with priority "background"

it("answers with no request when every sample is settled", async () => {
  // a fixed window in the past, on the grid, asked twice with the clock an hour after its end
  expect(h.calls.filter(c => c.options?.priority !== "background")).toHaveLength(1)   // the second answer sends only its self-check
  expect(h.record).toHaveBeenCalledWith(expect.objectContaining({ start: FROM, end: TO }), expect.anything(), 289)
})

it("drops values a later response no longer returns, and appends a new series", …)
// series "a" alive until G1 − 300; series "b" alive from G1. After the merged tick: "a" has no point at G1,
// "b" is the second series and has exactly the points the provider returned for it

it("fetches the whole window when stored samples no longer overlap it", …)
// seed at T + 15; then at T + 3 × 86_400 ask day(T + 3 × 86_400): one non-background request spans the new [g0, g1],
// no returned point is older than the new g0, and stats().samples is at most 290

it("an older response never replaces newer samples", …)
// two overlapping calls; the first tail resolves last with value 1 at G1, the second resolved first with value 2:
// a later answer has 2 at G1

it("refuses a truncated response, duplicate series or off-grid timestamps", …)
// each case: the call resolves with the original request's own answer, stats().unmergeable is 1,
// and the next call is a pass-through

it("disables merging for an identity whose self-check disagrees", …)
// value() returns t % 997 + 1 for a full-range request made after the seed. After the check resolves:
// stats().mismatches is 1 and the next call passes through

it("checks the first merged answer and every 20th after", …)
// over 41 merged ticks, exactly 3 background requests span [g0, g1]

it("gives sub-requests the caller's priority and the tail receipt", …)
it("rejects with an AbortError when the caller aborts, and passes its signal on", …)
it("drops the least recently used identity over maxBytes", …)   // maxBytes 20_000, three identities, stats().identities stays below 3
it("exposes the scheduler's diagnostics", …)

describe("providerEligibility", () => {
  it("needs a provider that publishes its minimum step, and a step at or above it", () => {
    const eligible = providerEligibility(() => [{ id: "prom", name: "P", type: "prometheus", capabilities: ["metrics"], minStepSeconds: 15 }, { id: "pg", name: "G", type: "postgresql", capabilities: ["metrics"] }])
    expect(eligible({ ...metrics, providerId: "prom", step: 15 })).toBe(true)
    expect(eligible({ ...metrics, providerId: "prom", step: 10 })).toBe(false)
    expect(eligible({ ...metrics, providerId: "pg", step: 60 })).toBe(false)
    expect(eligible({ ...metrics, providerId: "gone", step: 60 })).toBe(false)
  })
})
```

- [ ] **Step 2: Run to confirm failure**

Run: `cd ui && npx vitest run src/features/insights/series-store.test.ts`
Expected: FAIL, the module does not exist.

- [ ] **Step 3: Implement `series-store.ts` and add `grid` to `QueryResult`**

Follow the nine rules. Import `seriesKey` from `./time-window`. Do not import `./client`.

- [ ] **Step 4: Run to confirm pass**

Run: `cd ui && npx vitest run src/features/insights/series-store.test.ts src/features/insights/series-grid.test.ts`
Expected: PASS.

- [ ] **Step 5: Commit**

```bash
git add ui/src/features/insights/series-store.ts ui/src/features/insights/series-store.test.ts ui/src/features/insights/schema.ts
git commit -m "feat(insights): series store that fetches only the tail of a sliding window"
```

---

### Task 5: Use the store in the live workspace

**Files:**
- Modify: `ui/src/features/insights/insights-app.tsx:86-98` (`InsightsAppProps`), the `useWorkspaceBackend` call near `:153`
- Modify: `ui/src/features/insights/shell/workspace-backend.ts`
- Modify: `ui/src/features/insights/shell/use-dashboard-data.ts:27-55`
- Modify: `ui/src/features/insights/query.ts:410-423` (`WidgetQueryOptions`), `:583` (the fetch call)
- Modify: `ui/src/features/insights/canvas.tsx:415-423`
- Create: `docs/design/insights/client-cache.md`
- Test: `ui/src/features/insights/canvas-series-store.test.tsx` (new), `ui/src/features/insights/shell/workspace-backend.test.ts`

**Interfaces:**
- Consumes: `createSeriesStore`, `providerEligibility` (Task 4).
- Produces:

```ts
// insights-app.tsx, on InsightsAppProps
/** Client-side caching. Both default to true. The URL parameter insightsCache=off turns both off. */
cache?: { seriesStore?: boolean; snapshots?: boolean }

// workspace-backend.ts, on WorkspaceBackend
/** Whether dashboard queries go through the series store. False for sample data and when the host or the URL turns it off. */
readonly seriesStore: boolean
export function liveBackend(client: InsightsClient, cache?: { seriesStore?: boolean }): WorkspaceBackend
export function useWorkspaceBackend(client: InsightsClient, activeExample: RepositoryWorkspace | null, cache: InsightsAppProps["cache"]): readonly [WorkspaceBackend]

// query.ts, on WidgetQueryOptions
/** The scheduler class of this widget's requests. A prefetching tile uses "background". */
priority?: QueryPriority
```

- `useDashboardData` builds the scheduler and the store in one `useMemo` with the same dependencies as today, so a manual refresh empties the store. The store is `backend.seriesStore ? createSeriesStore(scheduler, { eligible: providerEligibility(() => providersRef.current) }) : scheduler`. `createResolvedQueryFetcher` wraps the store. `scheduledFetcher`, which tooltips and variable loaders use, stays the bare scheduler.
- `canvas.tsx` passes `priority: prefetching ? "background" : "interactive"` to the tile's primary `useWidgetQuery`.

- [ ] **Step 1: Write the failing tests**

`canvas-series-store.test.tsx`, modelled on `canvas-refresh-retention.test.tsx` (same `react-grid-layout` mock and `IntersectionObserver` stub). The fetcher is `createResolvedQueryFetcher(createSeriesStore(createQueryScheduler(source, { cacheTTL: 0 }), { eligible: () => true, now }), request => request)` over a `source` spy that answers any range with `t % 997`. The dashboard has one time series on a `24h` range.

```ts
it("after two ticks a refresh asks only for the tail and the head, and the chart stays mounted", async () => {
  // render at end = T, rerender at T + 15, then T + 30, waiting for each to settle
  const third = source.mock.calls.slice(3).map(([request]) => request.end - request.start)
  expect(third.filter(span => span <= 600)).toHaveLength(2)          // the tail and the head
  expect(third.filter(span => span > 600).length).toBeLessThanOrEqual(1)   // at most the self-check
  expect(plotted(container)).toBe(chart)                             // the same svg element as after the first render
})
it("a manual refresh fetches the full range again", …)
// rebuild the fetcher (a new scheduler and store), rerender: the next source call spans 86_400 s
it("a prefetching tile asks at background priority", …)
// a second widget below the fold with IntersectionObserver reporting it not visible and useIdlePrefetch granting it:
// the scheduler spy sees options.priority === "background" for that widget's query
```

In `shell/workspace-backend.test.ts`:

```ts
it("turns the series store off for sample data, for the host option and for the URL switch", () => {
  expect(liveBackend(client).seriesStore).toBe(true)
  expect(liveBackend(client, { seriesStore: false }).seriesStore).toBe(false)
  expect(exampleBackend(client, runtime, undefined).seriesStore).toBe(false)
  // with window.location.search = "?insightsCache=off", renderHook(() => useWorkspaceBackend(client, null, undefined)) yields seriesStore false
})
```

- [ ] **Step 2: Run to confirm failure**

Run: `cd ui && npx vitest run src/features/insights/canvas-series-store.test.tsx src/features/insights/shell/workspace-backend.test.ts`
Expected: FAIL on the new tests.

- [ ] **Step 3: Implement**

Wire the pieces as the Interfaces block says. Write `docs/design/insights/client-cache.md`: what the series store holds, the eligibility rules, the settle window, the self-check, its bounds, what a manual refresh does, and the two switches.

- [ ] **Step 4: Run the affected suites**

Run: `cd ui && npx vitest run src/features/insights/canvas-series-store.test.tsx src/features/insights/canvas-refresh-retention.test.tsx src/features/insights/canvas-lazy-query.test.tsx src/features/insights/canvas-zoom-refine.test.tsx src/features/insights/canvas-stat-comparison.test.tsx src/features/insights/shell src/features/insights/insights-app.test.tsx`
Expected: PASS. `insights-app.test.tsx > the tile actions menu > moves focus to a menu copy…` is a known flaky test; rerun it once if it alone fails.

- [ ] **Step 5: Measure**

Start the gallery stack as in Task 1 and run `node e2e/insights-cache-measure.mjs --url http://127.0.0.1:<port> --label series-store`. Add the table to the measurements file under `## After the series store (<commit>)`.

Expected, against the baseline: `perTick.points` for 24h and 7d falls by at least 90%; `perTick.requests` is at most twice the baseline; `perTick.refusals` is not higher; `reloadFirstDataMs` and `firstLoad` are within 10%. If requests more than double or refusals rise, stop and report the numbers instead of tuning.

Then run with the switch: `--url http://127.0.0.1:<port> --label switched-off --query insightsCache=off`. Expected: the numbers match the baseline.

- [ ] **Step 6: Commit**

```bash
git add ui/src/features/insights docs/design/insights/client-cache.md docs/design/insights/receipts/client-cache-measurements.md ui/e2e/insights-cache-measure.mjs
git commit -m "feat(insights): live dashboards fetch only new samples on refresh"
```

- [ ] **Step 7: Gate A**

Run the Gate (end of this plan). This is the first point a pull request can be opened. Ask the owner before pushing.

---

### Task 6: The age of the result on screen

**Files:**
- Modify: `ui/src/features/insights/query.ts:425-456` (`RetainedQuery`, `QueryState`), `:528-535` (initial state), `:556-617` (`run`), `:628-661` (restore and series change), `:689-701` (return value)
- Test: `ui/src/features/insights/query-stale.test.tsx` (new)

**Interfaces:**
- Produces:

```ts
/** A result that settled longer ago than this, while its request has not settled, is stale. */
export const STALE_AFTER_MS = 90_000

// on RetainedQuery
/** When the kept result settled and the window it answered (Unix ms; Unix seconds). It survives a revoked request. */
shown?: { asOf: number; start: number; end: number }

// added to what useWidgetQuery returns
/** The result on screen settled more than STALE_AFTER_MS ago and the current request has not settled. */
stale: boolean
/** When the result on screen settled, in Unix milliseconds. */
asOf?: number
/** The range end the result on screen answered, in Unix seconds. */
shownEnd?: number
```

Rules:
- Every settled success writes `shown: { asOf: Date.now(), start, end }` to retention beside the result, and keeps it in state.
- Age is judged when a load starts and when state is first built from retention, not on every render.
- A settle clears `stale`. An error clears the data as it does today, so `stale` is false.
- When the series changes and retention holds a record for the new series, that record's result is shown. Today the tile starts empty.

- [ ] **Step 1: Write the failing tests**

Use `renderHook` with fake timers, a deferred fetcher, and a `retention` object over a local variable. Take the series string from the first `retention.write` of a live run, then build records from it.

```ts
it("is stale while it shows a ten-minute-old result and the request has not settled", async () => {
  kept = { series, result: old, shown: { asOf: Date.now() - 600_000, start: 0, end: 3600 } }
  const { result } = renderHook(() => useWidgetQuery(widget, { fetcher, start: 600, end: 4200, step: 15, retention }))
  expect(result.current).toMatchObject({ data: old, stale: true, asOf: kept.shown!.asOf, shownEnd: 3600, loading: true })
  await settle(fresh)
  expect(result.current).toMatchObject({ data: fresh, stale: false, shownEnd: 4200 })
  expect(kept.shown).toMatchObject({ start: 600, end: 4200 })
})
it("is not stale for a result that settled 20 s ago", …)                     // stale false while loading
it("is not stale across an ordinary refresh tick", …)                        // settle, advance 30 s, move the window: stale stays false
it("becomes stale when a paused tile resumes after ten minutes", …)          // enabled false, advance 600 s, enabled true: stale true until settle
it("shows a kept result for the new series when the series changes", …)      // rerender with another query whose record is in retention
it("starts empty when the kept result belongs to another series", …)
it("keeps `shown` when a run revokes the kept request", …)                   // after a run starts, retention has request undefined and shown intact
```

- [ ] **Step 2: Run to confirm failure**

Run: `cd ui && npx vitest run src/features/insights/query-stale.test.tsx`
Expected: FAIL: `stale` is undefined.

- [ ] **Step 3: Implement in `useWidgetQuery`**

- [ ] **Step 4: Run to confirm pass, with the hook's existing tests**

Run: `cd ui && npx vitest run src/features/insights/query-stale.test.tsx src/features/insights/query.test.tsx src/features/insights/query-series.test.tsx src/features/insights/canvas-refresh-retention.test.tsx`
Expected: PASS.

- [ ] **Step 5: Commit**

```bash
git add ui/src/features/insights/query.ts ui/src/features/insights/query-stale.test.tsx
git commit -m "feat(insights): a widget query reports the age of the result it shows"
```

---

### Task 7: Snapshot store

**Files:**
- Create: `ui/src/lib/insights-storage.ts`
- Modify: `ui/src/lib/browser-session.ts:350` (`logoutSession`)
- Create: `ui/src/features/insights/snapshot-store.ts`
- Create: `ui/src/features/insights/snapshot-idb.ts`
- Test: `ui/src/features/insights/snapshot-store.test.ts` (new), `ui/src/lib/insights-storage.test.ts` (new), `ui/src/lib/browser-session.test.ts`

**Interfaces:**
- Consumes: `RetainedQuery` with `shown` (Task 6).
- Produces:

```ts
// lib/insights-storage.ts
export const INSIGHTS_SNAPSHOT_DB = "paprika-insights"
export const INSIGHTS_SNAPSHOT_STORE = "widget-snapshots"
/** Deletes every saved Insights snapshot in this browser. Never throws. */
export function deleteInsightsSnapshots(): void

// snapshot-store.ts
export const SNAPSHOT_MAX_AGE_MS = 24 * 60 * 60 * 1000
export const SNAPSHOT_MAX_ENTRY_BYTES = 1024 * 1024
export const SNAPSHOT_MAX_TOTAL_BYTES = 32 * 1024 * 1024
export const SNAPSHOT_WRITE_INTERVAL_MS = 30_000
export const SNAPSHOT_PRELOAD_WAIT_MS = 100
export type SnapshotKey = readonly [principal: string, dashboardId: string, widgetId: string]
export interface SnapshotRecord {
  format: 1
  principal: string; dashboardId: string; widgetId: string
  series: string
  /** Without diagnostics. */
  result: QueryResult
  asOf: number; start: number; end: number
  /** Length of the result as JSON. */
  bytes: number
}
export interface SnapshotBackend {
  load(principal: string, dashboardId: string): Promise<SnapshotRecord[]>
  put(record: SnapshotRecord): Promise<void>
  remove(keys: readonly SnapshotKey[]): Promise<void>
  index(): Promise<{ key: SnapshotKey; asOf: number; bytes: number }[]>
}
export function memorySnapshotBackend(): SnapshotBackend
export interface WidgetSnapshots {
  /** Loads a dashboard's records into memory. Resolves when loaded or after SNAPSHOT_PRELOAD_WAIT_MS. Never rejects. */
  preload(dashboardId: string): Promise<void>
  /** The loaded record for a widget as a retained query: series, result and shown, with no request. */
  peek(dashboardId: string, widgetId: string): RetainedQuery | undefined
  /** Offers a settled outcome for saving. */
  offer(dashboardId: string, widgetId: string, retained: RetainedQuery): void
  /** Writes every pending record now. */
  flush(): void
  /** Removes one widget's record, or a dashboard's. */
  forget(dashboardId: string, widgetId?: string): void
}
export function createWidgetSnapshots(options: { backend: SnapshotBackend; principal: string; now?: () => number }): WidgetSnapshots

// snapshot-idb.ts
/** The IndexedDB backend, or null where IndexedDB does not exist. Key path: ["principal", "dashboardId", "widgetId"]. */
export function idbSnapshotBackend(): SnapshotBackend | null
```

Rules:
- `offer` ignores an outcome with an error, without a result, without `shown`, or with a truncated result (`truncated`, `truncation` or `records.truncated`).
- A widget is written at most once per `SNAPSHOT_WRITE_INTERVAL_MS`. An offer inside the interval replaces the pending record, which is written by the next offer after the interval or by `flush`. No timer is used.
- The size is computed when a record is written. A record over `SNAPSHOT_MAX_ENTRY_BYTES` is not written.
- On creation the store reads `index()` and removes records of another principal, records older than `SNAPSHOT_MAX_AGE_MS`, and then the oldest records until the total is at most `SNAPSHOT_MAX_TOTAL_BYTES`.
- `peek` returns nothing for a record older than `SNAPSHOT_MAX_AGE_MS`.
- Every backend failure is swallowed. The store then behaves as if it held nothing.
- `logoutSession` calls `deleteInsightsSnapshots()` right after it writes the logged-out state.

- [ ] **Step 1: Write the failing tests**

```ts
it("returns a saved record to a later page as a retained query without a request", async () => {
  const backend = memorySnapshotBackend()
  const first = createWidgetSnapshots({ backend, principal: "p", now })
  first.offer("board", "w", { series: "s", result, shown: { asOf: now(), start: 0, end: 3600 }, request: { key: "k", revision: fetcher, settledAt: now() } })
  const second = createWidgetSnapshots({ backend, principal: "p", now })
  await second.preload("board")
  expect(second.peek("board", "w")).toEqual({ series: "s", result, shown: { asOf: now(), start: 0, end: 3600 } })
})
it("writes a widget at most once in 30 s and flushes the pending record", …)   // puts: 1 after two offers, 2 after flush, 3 after an offer 30 s later
it("skips errors, truncated results and results over 1 MB", …)                 // backend.index() stays empty
it("stores the result without its diagnostics", …)
it("removes another principal's records on creation", async () => {
  // principal "a" saves a record; createWidgetSnapshots({ backend, principal: "b" }) is created and settles
  expect(await backend.index()).toEqual([])
  expect(b.peek("board", "w")).toBeUndefined()
})
it("removes records older than 24 h and then the oldest over 32 MB", …)
it("does not return a record older than 24 h", …)
it("a backend that fails on every call degrades to no snapshots", async () => {
  // load, put, remove and index all reject
  await expect(store.preload("board")).resolves.toBeUndefined()
  expect(store.peek("board", "w")).toBeUndefined()
  expect(() => { store.offer("board", "w", kept); store.flush(); store.forget("board") }).not.toThrow()
  // and no unhandled rejection is reported
})
it("preload resolves after 100 ms when the backend never answers", …)          // fake timers
it("forgets one widget or a whole dashboard", …)
```

In `lib/insights-storage.test.ts`: `deleteInsightsSnapshots()` calls `indexedDB.deleteDatabase("paprika-insights")` on a stubbed global, and does not throw when `indexedDB` is undefined or `deleteDatabase` throws.

In `lib/browser-session.test.ts`: with `./insights-storage` mocked, `logoutSession()` calls `deleteInsightsSnapshots` once.

- [ ] **Step 2: Run to confirm failure**

Run: `cd ui && npx vitest run src/features/insights/snapshot-store.test.ts src/lib/insights-storage.test.ts src/lib/browser-session.test.ts`
Expected: FAIL on the new tests.

- [ ] **Step 3: Implement the four modules**

`snapshot-idb.ts` opens the database at version 1 and creates the object store in `onupgradeneeded`. `load` reads a key range over the first two key parts. It has no unit test, because the test environment has no IndexedDB; Task 8's browser check exercises it.

- [ ] **Step 4: Run to confirm pass**

Run: `cd ui && npx vitest run src/features/insights/snapshot-store.test.ts src/lib/insights-storage.test.ts src/lib/browser-session.test.ts`
Expected: PASS.

- [ ] **Step 5: Commit**

```bash
git add ui/src/lib/insights-storage.ts ui/src/lib/insights-storage.test.ts ui/src/lib/browser-session.ts ui/src/lib/browser-session.test.ts ui/src/features/insights/snapshot-store.ts ui/src/features/insights/snapshot-idb.ts ui/src/features/insights/snapshot-store.test.ts
git commit -m "feat(insights): save each widget's last result per signed-in principal"
```

---

### Task 8: Snapshots on the canvas and the stale presentation

**Files:**
- Modify: `ui/src/features/insights/shell/workspace-backend.ts`
- Modify: `ui/src/features/insights/shell/use-workspace-boot.ts:114-120`, `ui/src/features/insights/shell/use-document-actions.ts:237-241`
- Modify: `ui/src/features/insights/shell/canvas-area.tsx:114`
- Modify: `ui/src/features/insights/canvas.tsx:125-153` (`memoryFor`), `:415-423`, `:460`, `:520-534`, `:712-761`, `:908-980`
- Modify: `ui/src/features/insights/insights.module.css` (near `.tile`, `:535`)
- Modify: `docs/design/insights/client-cache.md`
- Test: `ui/src/features/insights/canvas-snapshot.test.tsx` (new)
- Create: `ui/e2e/insights-series-cache.e2e.mjs`; modify `ui/e2e/insights-suites.json`

**Interfaces:**
- Consumes: `WidgetSnapshots`, `createWidgetSnapshots`, `idbSnapshotBackend` (Task 7); `stale`, `asOf`, `shownEnd` (Task 6).
- Produces:

```ts
// workspace-backend.ts, on WorkspaceBackend
/** Saved widget results for this principal. Undefined for sample data, when switched off, without a principal, or without IndexedDB. */
readonly snapshots: WidgetSnapshots | undefined
export function useWorkspaceBackend(client, activeExample, cache, principal: string | undefined): readonly [WorkspaceBackend]

// canvas.tsx, on DashboardCanvas
snapshots?: WidgetSnapshots
```

Behaviour:
- `useWorkspaceBackend` creates the snapshots once per principal: `createWidgetSnapshots({ backend, principal })` when `cache?.snapshots !== false`, the URL switch is not set, `principal` is set and `idbSnapshotBackend()` is not null.
- Boot and `openDashboard` run `backend.snapshots?.preload(id)` in parallel with the document read and wait for both.
- In `memoryFor`, the primary `retention.read` falls back to `snapshots.peek(dashboardId, widgetId)` when the memory holds no result, and `retention.write` also calls `snapshots.offer`. The earlier-window, baseline and annotation retentions are unchanged.
- The canvas calls `snapshots.flush()` on `pagehide`, and `snapshots.forget(dashboard.id, widgetId)` for a widget removed from the dashboard.
- A stale tile:
  - carries `data-stale="true"` on its `article`;
  - shows `<time class={styles.staleMark} dateTime={ISO}>as of 14:02</time>` after the title, in the dashboard's time zone with a 24-hour clock, and a `title` of `Showing data from <full date and time>. Loading the latest.`;
  - gives attention no result (`result: savedQueryLoading || stale ? undefined : data`) and no sample time, so its state is `pending`;
  - passes `rangeEnd: shownEnd * 1000` to `DashboardWindowProvider`;
  - draws its visualization at 60% opacity, with a transition of `var(--gamma-duration-base)`.

- [ ] **Step 1: Write the failing tests in `canvas-snapshot.test.tsx`**

Same mocks as `canvas-refresh-retention.test.tsx`. Snapshots come from `createWidgetSnapshots({ backend: memorySnapshotBackend(), principal: "p", now })`, filled by a first canvas render that settles, with `now` then moved forward ten minutes for a second render over a new store on the same backend (after `preload`).

```ts
it("paints a saved result at once and marks it stale until the live result settles", async () => {
  const tile = container.querySelector('[data-widget-id="requests"]')!
  expect(plotted(container)).not.toBeNull()
  expect(container.querySelector("[data-loading-family]")).toBeNull()
  expect(tile.getAttribute("data-stale")).toBe("true")
  expect(tile.querySelector("time")!.textContent).toMatch(/^as of \d\d:\d\d$/)
  expect(tile.getAttribute("data-attention")).toBe("pending")
  live.resolve(series([5, 6, 7, 8])); await waitFor(() => expect(tile.hasAttribute("data-stale")).toBe(false))
  expect(tile.querySelector("time")).toBeNull()
})
it("a stale breach does not raise attention", …)
// a stat with a critical threshold at 5 whose saved value is 9: data-attention is "pending" while stale and the strip
// shows no critical count; after a live value of 1 it is "ok"
it("ignores a record saved for another query", …)                 // the widget's query differs: the placeholder is shown
it("draws no 'No samples since' band over time it has not loaded", …)   // a record two hours old on a 1h window: the text is absent while stale
it("saves a settled result and flushes it when the page is hidden", …)   // backend.index() has the record after a pagehide event
it("forgets a widget removed from the dashboard", …)
```

- [ ] **Step 2: Run to confirm failure**

Run: `cd ui && npx vitest run src/features/insights/canvas-snapshot.test.tsx`
Expected: FAIL: `snapshots` is not a prop.

- [ ] **Step 3: Implement**

Add the `snapshots` section to `docs/design/insights/client-cache.md`: what is saved, where, for whom, its bounds, when it is removed and how to switch it off.

- [ ] **Step 4: Run the canvas suites**

Run: `cd ui && npx vitest run src/features/insights/canvas-snapshot.test.tsx src/features/insights/canvas-attention.test.tsx src/features/insights/canvas-attention-strip.test.tsx src/features/insights/canvas-refresh-retention.test.tsx src/features/insights/canvas-rendering.test.tsx src/features/insights/shell src/features/insights/insights-app.test.tsx`
Expected: PASS.

- [ ] **Step 5: Write the browser check `ui/e2e/insights-series-cache.e2e.mjs`**

Modelled on `e2e/insights-lazy-widget.e2e.mjs`: `createReferenceDashboardEnvironment`, a dashboard written through `environment.api`, and `environment.installQueryFixture(page, resolver)`. The dashboard has `timeRange: "24h"`, `refreshInterval: 15`, one time series and one stat on `environment.providerIds.metrics`. The resolver answers any range with one point per step whose value is `timestampSeconds % 997`.

Checks:
1. After the third refresh tick, every later query call for the time series spans at most 600 s, except at most one call that spans the whole grid. The stat shows the value for the window's end.
2. On a reload with the resolver delayed by 3 s, the time series tile shows `svg.ts-chart` before any query call since the reload has been answered, and `indexedDB.databases()` lists `paprika-insights`.
3. With the page clock moved ten minutes ahead before a reload (Playwright's clock API; look up the exact call for 1.61 through Context7), the tile has `data-stale="true"` and shows `as of`. At viewport widths 1512, 1024, 768 and 390 the tile header does not overflow (`scrollWidth <= clientWidth`), and a screenshot of each is saved under `ui/artifacts/insights/series-cache/`.
4. With `&insightsCache=off`, every query call spans the whole range after three ticks, and `indexedDB.databases()` does not list `paprika-insights`.

Add `{ "file": "e2e/insights-series-cache.e2e.mjs", "tags": ["full"], "needs": ["go", "ui"], "server": "dev", "timeoutSeconds": 600 }` to `e2e/insights-suites.json`.

Run: `cd ui && node e2e/run-insights.mjs e2e/insights-series-cache.e2e.mjs && node --test e2e/insights-suites.test.mjs`
Expected: four `PASS` lines, and the manifest test passes. Look at the four screenshots: the "as of" text is readable and nothing is clipped, including on a one-row stat.

- [ ] **Step 6: Measure**

Run the measurement script with `--label snapshots` as in Task 5 and add the table under `## After snapshots (<commit>)`.
Expected: `reloadFirstDataMs` is lower than the baseline for every range. The per-tick numbers match Task 5's.

- [ ] **Step 7: Commit**

```bash
git add ui/src/features/insights ui/e2e/insights-series-cache.e2e.mjs ui/e2e/insights-suites.json docs/design/insights
git commit -m "feat(insights): tiles paint their last result at once and show its age"
```

- [ ] **Step 8: Gate B**

Run the Gate. Ask the owner before pushing.

---

### Task 9: Warm-up on intent

Cut this task first if time is short. Nothing else depends on it.

**Files:**
- Create: `ui/src/features/insights/use-dashboard-warmup.ts`
- Modify: `ui/src/features/insights/dashboard-library.tsx:62-74`, `:136-160`
- Modify: `ui/src/features/insights/shell/insights-sidebar.tsx:145`, `ui/src/features/insights/shell/use-dashboard-data.ts` (return the store fetcher), `ui/src/features/insights/insights-app.tsx`
- Test: `ui/src/features/insights/use-dashboard-warmup.test.tsx` (new), `ui/src/features/insights/dashboard-library.test.tsx`

**Interfaces:**
- Consumes: the series store fetcher (Task 5), `QueryCallOptions` (Task 3).
- Produces:

```ts
export const WARMUP_DELAY_MS = 150
export const WARMUP_WIDGETS = 6
export const WARMUP_REPEAT_MS = 60_000
export function useDashboardWarmup(options: {
  /** False for sample data, with the cache switched off, and with Save-Data. */
  enabled: boolean
  load: (item: Dashboard) => Promise<{ dashboard: Dashboard }>
  /** The series store, below the resolved fetcher. */
  fetcher: QueryFetcher
  providers: readonly Provider[]
  /** Unix seconds. */
  now: () => number
}): { intent: (item: Dashboard) => void; cancel: () => void }

// dashboard-library.tsx, on DashboardTree
onIntent?: (dashboard: Dashboard) => void
onIntentEnd?: () => void
```

Rules:
- `intent` starts a 150 ms timer. `cancel` clears it and aborts any warm-up in flight.
- When the timer fires: `load(item)`; stop when the dashboard has more than `PREFETCH_MAX_WIDGETS` widgets or was warmed in the last 60 s.
- Take the first six widgets in reading order (layout `y`, then `x`) that have no `queryRef`, a provider in `providers`, and a query with no `{{` left after `interpolateQuery(widget.query, resolveDashboardVariables(dashboard))`. A widget whose interpolation throws is skipped.
- For each, call `fetcher(effectiveWidgetRequest(widget, range), signal, { priority: "background" })`, where `range` uses `alignedDashboardEnd`, `dashboardRange` and `queryStep(span, DEFAULT_TARGET_POINTS, provider.minStepSeconds)`. Errors are ignored.
- `DashboardTree` calls `onIntent` on `pointerenter` and `focus` of a dashboard button, and `onIntentEnd` on `pointerleave` and `blur`.

- [ ] **Step 1: Write the failing tests**

```ts
it("does nothing when the pointer leaves within 150 ms", …)             // load is not called
it("loads the dashboard and warms six widgets at background priority", …)   // 6 calls, each options.priority === "background"
it("skips saved-query widgets, unknown providers and unresolved variables", …)
it("does not warm a dashboard of more than 24 widgets", …)
it("does nothing when disabled", …)
it("aborts in-flight requests on cancel", …)                           // each signal.aborted is true
it("warms a dashboard at most once in 60 s", …)
```

In `dashboard-library.test.tsx`: hovering a dashboard button calls `onIntent` with that dashboard; leaving calls `onIntentEnd`; focus and blur do the same.

- [ ] **Step 2: Run to confirm failure**

Run: `cd ui && npx vitest run src/features/insights/use-dashboard-warmup.test.tsx src/features/insights/dashboard-library.test.tsx`
Expected: FAIL on the new tests.

- [ ] **Step 3: Implement and wire it**

`enabled` is `backend.seriesStore && navigator.connection?.saveData !== true`. `load` is `backend.load`.

- [ ] **Step 4: Run to confirm pass**

Run: `cd ui && npx vitest run src/features/insights/use-dashboard-warmup.test.tsx src/features/insights/dashboard-library.test.tsx src/features/insights/shell`
Expected: PASS.

- [ ] **Step 5: Commit**

```bash
git add ui/src/features/insights
git commit -m "feat(insights): warm a dashboard's first tiles on hover or focus"
```

- [ ] **Step 6: Gate C**

Run the Gate. Ask the owner before pushing.

---

## Gate

Run at Gate A, B and C, from the worktree. Every command must pass before a push is proposed.

- [ ] Unit tests: `cd ui && npx vitest run src/features/insights src/lib`. Expected: all pass. Rerun once if only the known flaky `insights-app.test.tsx > the tile actions menu > moves focus to a menu copy…` fails.
- [ ] Types: `cd ui && npx tsc --noEmit -p .`. Expected: the same errors as on `origin/master` and no others. Record the count on `origin/master` first.
- [ ] Lint: `cd ui && npm run lint`.
- [ ] Widget Lab: `cd labs/widget-lab && npx -p typescript@5 tsc --noEmit --explainFiles | grep features/insights/client.ts` prints nothing, and `npx -p typescript@5 tsc --noEmit` passes.
- [ ] Budget: `cd ui && npm run build && node scripts/check-insights-budget.mjs`. Expected: within the unchanged limits. Note the measured `jsGzip` in the measurements file.
- [ ] Browser: `cd ui && node e2e/run-insights.mjs --tag smoke --retries 1`, and from Gate B on `node e2e/run-insights.mjs e2e/insights-series-cache.e2e.mjs`. For a suite that fails, rerun it at `origin/master` before treating it as a regression.
- [ ] Local CI: check `df -h /System/Volumes/Data` shows at least 40 GB free, then `task ci` from the worktree root. Expected: every job passes, or `fleet-scale` reports its recorded UI waiver.
- [ ] Report the measurements table and the gate results to the owner, and ask before `git push` and before opening a pull request.

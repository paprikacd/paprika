# Insights engine uplift: client cache, motion, chart kit and AI sketches

- Date: 2026-11-30
- Base: `origin/master` at `0c502bfa`
- Status: draft, awaiting owner approval
- Touches: `ui/src/features/insights`, `labs/widget-lab`, `internal/insights`, `internal/observabilitygateway`, `plugins/paprika-observe`

## Intent

Make Insights dashboards feel instant and look premium, and make a dashboard something an AI agent can produce in seconds.

The owner asked for four things:

1. Intelligent client-side caching.
2. Good chart loading animations.
3. Charts in the class of Bklit UI (bklit.com), but better, with more visualisations.
4. An AI authoring layer in the spirit of Vercel's generative-UI work, so a model generates a dashboard quickly and cheaply, plus improvements for advanced charting, ease of use and AI-based management.

Decided by the owner on 2026-11-30: the model is run by the user's own agent (Claude over the Observe MCP server). Paprika never calls a model. This keeps the 2026-11-24 "no server-side LLM" decision.

Everything about how each track is built is my call; the owner delegated it. Those calls are listed under "Calls made for the owner to check".

## Size

This is a project of four tracks. Each track gets its own implementation plan and its own PR series through local CI (`task ci`). This document is the shared design; the first plan written from it is Track 1.

## What exists today

Read or measured at `0c502bfa`. File references are relative to the repo root.

### Data path

- The query scheduler keeps results in memory only: 100 entries, 5 s lifetime, keyed on the exact `start`, `end` and `step` (`ui/src/features/insights/query.ts:154-171`, `:329-338`). It also de-duplicates in-flight requests and backs off on 429s.
- `useWidgetQuery` keeps a widget's last result visible while the same series reloads, and a per-canvas `Map` restores it on remount (`query.ts:493`, `canvas.tsx:975`). That map survives a dashboard switch inside one mounted app. Nothing survives a page reload.
- A relative window ends on a grain of `min(policy step, 15 s)` and starts at `end − span` (`query-step.ts:56-64`, `time-range.tsx:12-27`). The grain ignores the provider's minimum step, but the request does not: a widget asks for `queryStep(span, 300, provider.minStepSeconds)` (`canvas.tsx:419`), and every Prometheus provider publishes a minimum of 15 s unless configured otherwise (`internal/insights/providers.go:61-75`).

  | Range | Policy step | End grain | Step sent to Prometheus | Is the window on the step grid? |
  |---|---|---|---|---|
  | 15m | 2 s | 2 s | 15 s | only when `end` is a multiple of 15 |
  | 30m | 5 s | 5 s | 15 s | only when `end` is a multiple of 15 |
  | 1h | 10 s | 10 s | 15 s | only when `end` is a multiple of 15 |
  | 6h | 60 s | 15 s | 60 s | one tick in four |
  | 24h | 300 s | 15 s | 300 s | one tick in twenty |
  | 7d | 1800 s | 15 s | 1800 s | one tick in 120 |
  | 30d | 7200 s | 15 s | 7200 s | one tick in 480 |

  So for a Prometheus provider no preset keeps its samples on a stable grid from tick to tick.
- On every refresh tick each visible widget requests its whole range again, and on most ticks every sample is evaluated at a shifted timestamp.
- The server holds results for 15 s, keyed on scope, query, `start`, `end` and `step` (`internal/insights/result_cache.go:33`, `:113-120`). The query route has no ETag and no partial-range support.
- `InsightsApp` is keyed by the signed-in identity (`ui/src/app/dashboard/insights/page.tsx:29`), so all in-memory state is already dropped when the identity changes.
- Idle prefetch warms up to 24 widgets on the open board, two at a time (`idle-prefetch.ts`).

### Loading and motion

- Loading shows one of five placeholder outlines (line, bar, table, matrix, topology), chosen by a regular expression over the widget or plugin id (`widget-loading.tsx:23-34`), with a 1.6 s opacity pulse and the text "Querying data source…".
- A chart draws in once, with a 600 ms left-to-right CSS clip (`chart-entrance.ts`, `chart-entrance.module.css`). The clip targets class names that belong to the chart library (`ts-chart__line`, `__area`, `__bar`).
- Nothing animates when data changes. The chart library's own animation is switched off at all three call sites (`time-series-chart.tsx:610`, `bar-chart.tsx:254`, `tooltip-widgets.tsx:624`). Git history gives no reason; the setting dates from the commit that introduced the charts.
- Motion tokens exist: 130, 200, 360 and 600 ms, with two easing curves (`gamma/gamma-theme.module.css:113-121`). Reduced motion zeroes them for the OS setting and for any `data-motion="reduced"` scope.
- The render worker captures with `reducedMotion: "reduce"` and Playwright's `animations: "disabled"`, and waits until no tile matches `[aria-busy="true"]` or "Widget waiting to load" (`ui/render-worker.mjs:80`, `:142`, `:290`).

### Charts

- Six built-in widgets and 25 plugins (`docs/design/insights/widget-plugins.json`).
- Time series and bars are built on `@tanstack/charts` 1.1.0, using only its area, line, bar, crosshair, focus and tooltip entries. Most plugins are hand-drawn SVG with `d3-shape` or `d3-hierarchy`.
- The same installed package also exports marks that Insights does not use: `dot`, `box`, `violin`, `polar` (pie, radial arc, radial bar, radial line and area), `hierarchy/sunburst`, `hierarchy/treemap`, `network/sankey`, `regression`, `transform/bin`, `transform/waterfall`, `interaction/brush`, `interaction/zoom`, `legend`, and a `motion` renderer with tween and spring transitions, entrance choreography, keyed exit and a "rolling" path mode for live series. Its docs ship inside the package (`ui/node_modules/@tanstack/charts/docs`).
- Missing compared with Bklit: scatter and bubble, radar, radial bars and rings, sankey, sunburst, funnel, candlestick, and a combined bars-and-lines chart. `directional-traffic` is a mirrored time plot and `pipeline-topology` is a node-link graph; neither is a sankey.
- Widget Lab (`labs/widget-lab`) has hand-drawn lab-only versions of funnel, scatter, histogram, violin, box plot, waterfall, parallel coordinates, flame graph and treemap. None use `@tanstack/charts`.
- The built-in time series has no log-scale option and no trend line (43 option keys in `widgetOptionsSchema`, `schema.ts:540-589`).

### Size budget

- `ui/scripts/check-insights-budget.mjs` caps first-view JavaScript at 733,000 bytes gzip. The script records 718,184 measured, which leaves 14,816 bytes.
- Measured for this design with esbuild (minified, React external), on top of the chart entries Insights imports today (44,814 bytes gzip):

  | Added entry | Extra gzip bytes |
  |---|---|
  | `motion` renderer with the `react/core` adapter | 13,790 |
  | `polar` | 9,041 |
  | `hierarchy/sunburst` | 7,154 |
  | `network/sankey` | 5,988 |
  | `dot` | 1,341 |

  The motion renderer alone would use 93% of the first-view headroom, so it cannot be in the first view.

### AI authoring

- The Observe MCP server (`internal/observabilitygateway/insights_tools.go`) offers 17 document tools, plus `render_dashboard` when a renderer is configured. Transport is streamable HTTP with JSON responses.
- `get_insights_schema` for a dashboard returns a 21,797-byte compact JSON Schema plus about 8 KB of prose notes. The response is capped at 64 KiB.
- A saved widget costs 540 to 820 bytes of compact JSON in three of the four starters, and 2,150 in the SLO starter (`internal/insights/starters`).
- The agent computes every `x`, `y`, `w` and `h` itself. MCP writes never compact the layout; only an overlapping `add` is moved to the first free slot (`internal/observabilitygateway/insights_patch.go:424`). The UI compacts on its own saves, so the two paths store different layouts for the same intent.
- There are 35 lint rules. None applies a fix; each carries fix prose.
- `validate_dashboard` takes a whole document or an id. A patch cannot be checked without rebuilding the whole document.
- `render_dashboard` renders saved dashboards only, one width and one theme per call.
- Four starters, 16 repository examples, the starter queries, style presets and threshold presets are not reachable through MCP, although the plugin's skill tells agents to start from a starter.
- An open dashboard polls for document changes every 5 s and adopts them silently when it has no unsaved edits (`use-workspace-refresh.ts:5`, `shell/use-live-sync.ts`).
- The in-app AI panel builds a prompt from an OpenUI Lang catalog where each widget is a call with 16 positional arguments, and accepts only a complete reply (`openui.ts:109-118`, `:183-191`).

## Goals

- A tile that has been seen before paints its last data at once, on return and after a reload, and says how old it is.
- A refresh tick asks the provider only for samples it does not already hold.
- Loading shows the real frame of the widget and the true state of its query.
- Charts animate on first draw and when data changes, and never draw a shape that the data did not have.
- At least ten new chart types, all on one shared kit, each a registered plugin with a strict configuration.
- An agent creates a working eight-widget dashboard from a named service in at most four tool calls, reading at most 6 KB of contract, and the user watches it assemble.
- Every change keeps the existing guarantees listed under Constraints.

## Non-goals

- A model call inside Paprika, a prompt box, or any model configuration.
- A second saved dashboard format. The saved document stays as it is.
- A server-side delta or chunked-range protocol on the query route.
- A free-form grammar widget that accepts arbitrary mark specifications.
- WebGL or particle effects, 3D bars, React Native charts.
- A choropleth with political boundaries. It needs an atlas dataset and is a separate decision.
- Rewriting hand-drawn plugins that already work. Only pie and the threshold gauge move to the kit, because arcs benefit from the library's motion.
- Removing the OpenUI Lang path.

## Anti-goals

These would make the work a failure even if it ships.

- Stale data that looks live. A cached reading must never raise or clear attention, and must never be shown without its age.
- Animation that invents data: a path morph that passes through shapes no query returned, or a number that ticks through values with the wrong precision.
- A merged series that differs from what a full query would return, with no check that would catch it.
- First paint that gets slower, or a first-view budget that is raised to make room.
- A screenshot from the render worker that catches a chart mid-animation.
- An agent path that is fast but saves dashboards the linter would reject.

## Constraints

- Exact values. Tooltips, tables and the inspector show what the provider returned.
- Number formatting. Every displayed number honours the widget's decimals setting; Auto never shows float noise.
- Reduced motion. The OS setting and `data-motion="reduced"` both mean no movement, with the same information shown.
- Render worker readiness. `aria-busy` and the "Widget waiting to load" label keep their meaning.
- First-view budget. Fix by loading later or by removing weight, not by raising a limit.
- Widget Lab type-checks product files. `query.ts` and `canvas.tsx` must not import `client.ts`.
- TypeScript and Go share contracts through generated artifacts and conformance fixtures in `docs/design/insights`. A rule that exists on both sides changes on both sides with its fixture.
- Responsive widths: 1512, 1024, 768 and 390, plus narrow tiles.
- Access. Query results belong to the signed-in identity. MCP writes need `paprika:insights:write`, the human Insights write permission and an exact ETag.
- `@tanstack/charts` stays pinned at exactly 1.1.0. Only its documented exports are used.

## Approaches

For each track: what was considered, what was chosen and why. The owner delegated these choices.

### Track 1, cache

| Approach | Trade-off |
|---|---|
| A. Move widget queries to TanStack Query with a persister | Mature stale-while-revalidate. But it caches exact keys, so it cannot fetch the tail of a window, and the scheduler's capacity backoff, provider holds, diagnostics ledger and viewport gating would need rebuilding on top of it. |
| **B. A time-aware series store under the existing scheduler, plus saved snapshots** | Keeps every existing behaviour and the `useWidgetQuery` contract. All new logic is client-side and can be switched off. Needs its own correctness check. |
| C. A delta protocol on the server (split and cache by aligned chunks) | Shared across viewers and more robust. Changes the Go server, the gateway, capacity accounting and conformance fixtures, and the request was for client-side caching. Worth revisiting after B is measured. |

Chosen: B.

### Track 2, motion and loading

| Approach | Trade-off |
|---|---|
| A. Adopt Bklit's components from its shadcn registry | The look comes ready-made. But they are Tailwind and Motion components; Insights renderers are CSS modules on a different chart engine, and the weight would not fit the first-view budget. |
| B. CSS only: better keyframes for the skeleton and the entrance | No JavaScript cost. Cannot animate a data change, a value or an arc. |
| **C. The chart library's own motion renderer, loaded after first paint, with CSS for skeletons** | No new dependency. Gives entrance choreography, keyed updates, springs and a rolling mode for live series. Costs 13.8 KB gzip after first paint. Charts that mount before it arrives stay static. |

Chosen: C.

### Track 3, chart types

| Approach | Trade-off |
|---|---|
| A. Promote lab charts one at a time as hand-drawn SVG plugins | Matches today's pattern. Each chart repeats axes, tooltips, motion and loading, and they drift apart visually. |
| **B. A shared chart kit over the library's marks; each new chart is a named family with a strict configuration** | One owner for frame, theme, tooltip, legend, motion and skeleton. A family is a data adapter plus a mark composition. Lab charts supply data models and fixtures. |
| C. One grammar widget whose configuration is a mark specification | Any chart without a new plugin, which suits AI. But lint, inspection, field binding and validation are per family today, and a grammar is a very large contract to validate in two languages. |

Chosen: B. A combined chart (bars, lines and areas in layers with two axes) covers most of what C would be asked for.

### Track 4, AI authoring

| Approach | Trade-off |
|---|---|
| A. Trim the existing path: a smaller schema response and better guidance | Small change. The agent still writes whole canonical documents and computes layout. |
| **B. A compact intent-level "sketch" compiled in Go to the canonical document, with drafts the browser follows live, and scaffolding tools** | One saved format, one linter. The agent writes a fraction of the text, never computes layout, and gets the check results in the same call. Needs a compiler, a decompiler and a draft store. |
| C. Adopt json-render's packages with a Paprika catalog | Streaming render and a catalog-to-prompt generator come for free. But it renders component trees in the browser from model output; Paprika's document is saved, linted in Go, queried on the server and rendered by a worker. It would be a second document model. |

Chosen: B. It borrows three ideas from json-render: the catalog is the allowlist, the model names things and never writes code, and edits are small keyed operations.

## Design

### Track 1: data layer

Three parts. Each can ship alone.

#### 1a. Series store

A new module, `series-store.ts`, wraps the scheduler as a `QueryFetcher` and sits between `createResolvedQueryFetcher` and `createQueryScheduler` in `shell/use-dashboard-data.ts`. `useWidgetQuery` does not change.

It stores samples per series identity. The identity is the request without its window, as `withoutWindow` already defines it, plus the step and the scheduler revision. Requests that differ only in window share one entry.

Eligible requests: `kind: "metrics"` range queries through a provider that publishes `minStepSeconds`, with a whole-second step and a window at least eight steps long. The provider rule is the one zoom-refine already uses (`canvas.tsx:459`). Records and traces are not eligible. An SLO widget asks for one step that spans its range, so the eight-point rule passes it through.

First sight. The first request for an identity passes through unchanged, exactly as today, unless its start and end already sit on the grid. The store therefore never changes the first paint and never issues more full-range requests than today. The next request for that identity seeds the store on the grid, and merging starts with the one after. A first request at background priority (prefetch, warm-up) seeds on the grid at once, because no paint is waiting on it.

For an eligible request over `[start, end]` with `step`:

1. Grid. `G0 = ceil(start / step) × step` and `G1 = floor(end / step) × step`. History is only ever requested on this absolute grid, so sample timestamps are stable from tick to tick.
2. Tail. Request the smallest range that covers every grid time in `[G0, G1]` with no settled sample. A sample is settled when the fetch that returned it was made at least `SETTLE_SECONDS` after the sample's time. `SETTLE_SECONDS` is 300. A sample younger than that is provisional and is read again on the next tick. The server rejects a range whose end is not after its start (`internal/insights/providers.go:528`), so a one-sample tail is padded one step to the left.
3. Head. Let `L = start + floor((end − start) / step) × step`, the newest sample the request itself would return today. When `L > G1`, request `[L − step, L]` at the same step and keep only the sample at `L`. For a dashboard window `L` is `end`, so the newest point stays exactly at the window end as it is today. A window that ends on the grid needs no head, and neither does an earlier-period window with an exclusive end.
4. Merge. The answer is every stored grid sample in `[G0, G1]`, plus the head sample, as one `QueryResult`. Series pair by name and labels, using `seriesKey` from `time-window.ts`. The result also carries `grid: { step, settledUntil }`, so a renderer can tell settled grid samples from provisional ones and from the head.
5. Evict. Samples older than the oldest window still in use are dropped. Samples older than every window asked for in the last 600 s are dropped, and the store is capped at an estimated 16 MB and 500 queries, least recently used first.

By construction, a 24h window drops from 289 requested samples per tick to at most four (up to two provisional grid samples and a two-sample head request), and a 30d window issues no tail request at all for most of each two-hour step.

The store refuses to merge, and passes the request through unchanged, when either side is truncated, when two series share a key, or when a response's timestamps are off the grid. That identity is then marked unmergeable for the session.

Self-check. The first merged tick of each identity also runs the full grid-aligned request and compares it with the merged result: same timestamps, and equal values for every settled sample. This costs nothing over today, because today that tick would have fetched the full range anyway. After that, one tick in twenty is checked. A mismatch disables merging for that identity, drops its samples and records a diagnostic.

Requests per tick. A merged tick sends a tail request, a head request, or both, where today it sends one full-range request. The measurement below records requests per tick beside samples per tick, and a rise in capacity refusals is a reason to stop and report.

Diagnostics. Execution receipts gain two `reuse` values beside `"cache"`: `"store"` for an answer with no request and `"tail"` for a tail or head request, with the count of samples reused. The query inspector shows them.

Scheduler priority. Entries get a class: interactive (visible tiles, manual refresh) or background (prefetch, self-checks, hover warm-up). `drain` starts a background entry only when no interactive entry is queued and at least one slot would stay free.

Manual refresh. Pressing Refresh already rebuilds the scheduler (`shell/use-dashboard-data.ts:27-32`), and the store is keyed on that revision, so a manual refresh empties the store and fetches every full range again. This is intended: Refresh means "show me the truth now".

Switch. A host option and a `?insightsCache=off` query parameter bypass the store completely.

#### 1b. Saved snapshots

The last successful result of each widget is saved in IndexedDB so a reload or a first visit of the day paints at once.

- Database `paprika-insights`, one object store, key `[principal, dashboardId, widgetId]`. The principal is the signed-in identity key alone, which is stable across token renewals and reloads. The page passes it as `cache.snapshotOwner`. A session with no identity (anonymous, or still loading) has no store, so it saves nothing and prunes nothing.
- Value: the widget's `series` string from `useWidgetQuery`, the window, the result without diagnostics, `settledAt`, a format version and the byte size.
- Written after a settled success, at most once per widget per 30 s, and flushed on `pagehide`.
- Read when a canvas mounts. Entries land in the canvas memory as `RetainedQuery` values with no `request`, so they are shown and never suppress the fetch. That is the existing rule: only a settled, exactly matching request may suppress a fetch.
- A snapshot is used only when its `series` string equals the widget's current one, so a changed query or variable never shows old data.
- Bounds: 24 hours of age, 1 MB per entry, 32 MB in total with the oldest dropped first. Errors and partial results are not saved.
- Removed whenever the session loses or changes its identity, by any path (sign-out here or in another tab, a rejected or expired session, an account switch). Not used by embeds, example workspaces or anonymous sessions.
- A host option turns it off; the default is on.

Stale presentation. `RetainedQuery` gains the time its result settled and the window it answered. `useWidgetQuery` returns `stale: true` while the result on screen settled more than 90 s ago and the current request has not settled. The rule is by age, so it covers a snapshot after a reload, a return to a dashboard and a tile that was paused, and it never fires on an ordinary refresh tick (the longest refresh interval is 60 s). A stale tile shows "as of 14:02" on its title line (the label takes no height of its own, so nothing moves when it goes), draws at reduced contrast, and keeps the range end of the window its data answered (so a chart draws no "No samples since" band for time it has not loaded).

Attention follows where the result came from, not its age. A restored result is labelled, dimmed and out of attention whatever its age. A result restored from a saved snapshot does not count toward the attention strip, the tile's status rail, a stat's status chip or a time series' breach summary until a live result settles: the page has not yet seen the source in this session. A tile that is reloading a result it settled in this session keeps its last verdict, so a manual refresh or a return to a hidden tab never blinks a live alarm off. A stat's comparison is not drawn from a stale reading, because it would compare an old value with the current window's earlier period. Content that is the visualisation itself (an SLO state, a gauge, a status grid) stays on screen, dimmed and under the age label.

#### 1c. Warm-up on intent

Hovering or focusing a dashboard in the library or sidebar for 150 ms fetches its document through the existing ETag read and warms its first six widgets at background priority. It respects Save-Data and the existing 24-widget prefetch limit. This part is last and is cut first if time is short.

#### Measurement

Before any change, record a baseline on the local gallery stack (`node demo/insights-gallery/up.mjs --rebuild-ui`, which runs real Prometheus, Tempo and PostgreSQL) for the 1h, 24h and 7d presets: requests per tick, samples and bytes transferred per tick, summed provider time from execution receipts, and time from navigation to the first tile with data on a reload. Repeat after each part and report both sets of numbers in the PR. No gain is claimed without them. A reading from a live board after deploy is a confirmation, not a requirement.

As built, the script reports requested steps for metrics queries (the provider's evaluation work, whatever history the synthetic data holds), skips the cache's warm-up refreshes, and compares each build with the same build opened with `?insightsCache=off`. The gallery stack is anonymous, so it saves no snapshots; the paint-before-the-query gain of snapshots is timed in the signed-in browser check (`ui/e2e/insights-series-cache.e2e.mjs`) instead. Results are in `docs/design/insights/receipts/client-cache-measurements.md`.

### Track 2: motion and loading

Depends on Track 1 for stable sample identity and for snapshots.

#### 2a. One motion module

`chart-motion.ts` names every transition a chart may use and maps each to the Gamma tokens: enter (600 ms, emphasised easing), update (a spring with no overshoot), roll (linear, for a live series), exit (130 ms) and stagger (35 ms per series, at most 300 ms in total). It is the single place that decides whether motion is allowed: the OS setting, a `data-motion="reduced"` scope and the render worker all yield none. The constant in `chart-entrance.ts` that must equal a CSS token by comment only is replaced by a test.

#### 2b. Chart host

A `PlotChart` component in `chart-kit/` wraps the library's renderer-accepting React entry. The static SVG renderer is in the first view. The motion renderer is a dynamic import started during workspace boot, in parallel with the first document and provider reads. A chart chooses its renderer once, when it mounts: motion when the chunk has arrived and motion is allowed, otherwise static. It does not swap afterwards, so nothing remounts mid-life.

There is one exception. A ghost drawn from a snapshot on a cold reload usually mounts before the motion chunk arrives, so it is static. When its live result lands and the chunk has loaded, the static ghost is replaced by a motion chart with a 130 ms cross-fade and no entrance. When the ghost was already on the motion renderer (a return to a board within one session), the same chart tweens into the live result.

Time series, bars and tooltip sub-widgets move onto `PlotChart`. The first-view budget must not grow by more than the measured cost of the adapter change, and stays under its current limit.

#### 2c. Entrance

On the motion renderer, lines and areas grow from their baseline, bars grow from zero in sequence, and arcs sweep through their angle. The entrance still plays once per widget per canvas, using the existing `ChartEntranceSlot`. The CSS clip stays as the fallback for the static renderer and for hand-drawn plugins. A test pins the library class names the clip depends on.

#### 2d. Data changes

- Time series on a refresh tick use the library's rolling mode: the path slides left by one step and the new sample enters at the right edge, with the y-axis reprojected. The library only rolls when the retained samples are unchanged, one sample enters for each that leaves, and the plot bounds are stable (`ui/node_modules/@tanstack/charts/docs/reference/motion.md:286-332`). A window that creeps 15 s per tick with a head sample replaced every tick would fail that on almost every tick. So, for a result that carries `grid`:
  - The plot's time domain is snapped to the step: its right edge is `ceil(end / step) × step` and its left edge is one span earlier. Between grid advances the axis and the path do not move at all. The right edge can sit up to one step ahead of now, which is at most 0.4% of the plot width on every preset.
  - The path holds grid samples only, with one extra sample kept beyond the left clip edge. When a step completes, one sample enters and one leaves, and the path rolls left by exactly one step.
  - The head is not part of the path. It is drawn as a live point joined to the last grid sample by a dashed segment, and it tweens to its new position each tick. This is also the "incomplete bucket" cue from 3a.
  - A provisional sample whose value changed on re-read breaks the contract for that tick, and the chart snaps. That is the correct outcome.
- When the rolling contract does not hold for any other reason (a monotone curve, a changed margin, a result without `grid`), the chart snaps. A time series never morphs between two unrelated paths.
- Bars, pie slices, gauge and radial marks tween their geometry by key. Both end states are real.
- A different series (new query, new variable value) fades the old marks out in 130 ms and plays the entrance.
- A stat value tweens over 360 ms through the widget's own formatter and decimals, in tabular figures, with the final value in a visually hidden node for screen readers. A change that formats as "≈0" does not tween.
- The crosshair and tooltip follow the pointer with the renderer's spring. Hovering a legend entry dims the other series.

#### 2e. Loading

Three states, chosen by what is true.

1. Ghost. A snapshot or retained result exists. The real chart is drawn at once at reduced contrast with its "as of" time. When the live result lands, the chart rolls or tweens into it. There is no skeleton.
2. Skeleton. Nothing is known yet. The tile draws what is already certain: its title and unit, the real time-axis ticks for the window, the y-axis gutter and legend space its options imply, and a placeholder shape for its family inside the plot. The family comes from a new `loading` field on the widget definition; the regular expression remains only as a fallback. New families: arc, scatter, flow and stat. One light sweep crosses each placeholder on a shared clock, offset by tile position, so it reads as a single wave across the board. It uses only transform and opacity, pauses in a hidden tab and is absent under reduced motion.
3. Slow. After one second the tile adds a status line with the true state from the scheduler's receipt: queued and how many are ahead, running and for how long, or waiting for capacity and when it retries. Before one second there is no text.

Hand-off. The skeleton fades out in 130 ms while the entrance plays. The placeholder shape never morphs into the data. A result that arrives within 120 ms of mount skips the skeleton. On the first load of a board, tile entrances stagger in reading order, 30 ms apart, 300 ms at most.

Refresh. Data stays on screen. A hairline progress mark appears at the tile's top edge only when a refresh passes one second. `aria-busy` behaves as it does now.

#### 2f. Look study before rollout

The first deliverable of this track is a Widget Lab page that shows the new look and motion on the reference tiles (time series, bars, stat, pie, gauge) and every loading state, in light and dark, at 1512, 1024, 768 and 390. The owner reviews it there. Product renderers change only after that review.

### Track 3: chart kit and chart types

Depends on the `PlotChart` host from Track 2.

#### 3a. Chart kit

`chart-kit/` grows from its current three helpers into the shared owner of: the `PlotChart` host, the theme adapter from Gamma tokens, axis presets, the HTML legend now inside the time-series renderer, the binding to the existing observation tooltip and inspection lifecycle, skeletons, the empty state and motion. A new family is a data adapter, a mark composition, a configuration schema and its field bindings. The target is about 200 lines per family, plus configuration.

The default look, to be settled in the look study: horizontal hairline grid; area fills that fade to the baseline and at the left and right edges; a dashed last segment or hatched last bar when the newest bucket is still incomplete; a value pill on the y-axis at the crosshair; dimming of unhovered series.

#### 3b. Rows from either data kind

Most new families read rows. A shared adapter gives every family the same input: a records result is used as it is, and a metrics result becomes one row per series holding its labels, its name, its latest value and that value's timestamp. A sankey of request volume by `source_workload` and `destination_workload` then works from a single PromQL query.

For this, a plugin may declare more than one accepted data kind. `dataKind` stays as the default and a new `acceptsKinds` lists the others. The widget's own `dataKind` selects one. The registry, the renderer guard in `charts.tsx`, the provider checks in `openui.ts`, `widget-plugins.json` and the Go plugin lint all learn the list together.

#### 3c. New families

Each is a product plugin with a strict configuration, field bindings, lint coverage, a catalogue entry, a lab fixture, a loading family and tests through the production `WidgetVisualization` path.

Wave 1:

| Plugin id | Draws | Input |
|---|---|---|
| `combo` | Bars, lines and areas in layers on one time or category axis, with an optional right axis | Metrics. Series are assigned to a layer and an axis by label rules. |
| `scatter` | Points by two numeric fields, with optional size, colour group and regression line | Rows |
| `funnel` | Ordered stages with step conversion and drop | Rows |
| `sankey` | Weighted flows between named nodes. Cycles are rejected with a pointer to `pipeline-topology`. | Rows with source, target and value |
| `radar` | Up to 12 axes on one shared scale, one polygon per group | Rows |
| `radial-bars` | Concentric rings or radial bars against a maximum | Rows |

Wave 2:

| Plugin id | Draws | Input |
|---|---|---|
| `sunburst` | A hierarchy of two to four levels with drill-down and a breadcrumb | Rows with path fields and a value |
| `candlestick` | Open, high, low and close per bucket, and a range-band mode for minimum, maximum and average | Rows |
| `distribution` | Histogram, box plot or violin of raw samples | Rows |
| `waterfall` | Signed contributions to a total | Rows |

#### 3d. Existing renderers

Time series and bars adopt the kit in Track 2. Pie and the threshold gauge move to the library's polar marks so their arcs animate. The built-in time series gains a log-scale option and an optional trend line. Other hand-drawn plugins keep their drawing code and adopt the shared skeleton and motion tokens.

New-family chunks load with their widget type, as plugin renderers do today, and stay out of the first view.

### Track 4: sketches

Independent of Tracks 1 to 3 until the catalogue lists the new families.

The name is "sketch" because "blueprint" already names the main console's visual style in this repo.

#### 4a. Catalogue

A compact description of everything an agent may use, generated from the widget registry into `docs/design/insights/catalog.json`, embedded in Go and served by a new MCP tool, `get_insights_catalog`. About 41 kinds will not fit in a small response with their full configuration (the plugin configuration schema alone is 14,365 bytes compact), so the catalogue has two levels.

- Index, returned by default. One line per kind: its alias, a one-line purpose, the accepted data kinds, its default size and its required fields. The six built-in kinds, which need no plugin configuration, are listed in full with their looks. The index also holds the named threshold sets, the unit list, the sketch grammar and one worked example. A test caps the index at 6 KB, in the way the schema response is capped at 64 KiB.
- Detail, returned for `kinds: [...]`. The config fields with their bindings and defaults, and the looks, for the named kinds. Each kind's detail is capped at 1 KB.

The index response also lists the caller's providers with their type and kinds, up to 20, outside the 6 KB cap; beyond 20 it gives the count and points to `list_insights_providers`. One call therefore starts a session. An agent needs a detail call only when it writes a plugin family by hand; blocks from `suggest_blocks` and from starters arrive with their configuration filled in. The full schema stays available.

#### 4b. Sketch format

A sketch is JSON. The in-app panel also accepts YAML.

```json
{
  "sketch": 1,
  "id": "checkout-health",
  "title": "Checkout health",
  "range": "6h",
  "refresh": 30,
  "source": "prom-main",
  "vars": [{ "name": "service", "from": { "label": "service", "metric": "http_requests_total" } }],
  "rows": [
    { "h": 2, "blocks": [
      { "stat": "Error rate", "q": "…", "unit": "%", "bands": { "warn": 1, "crit": 5 } },
      { "stat": "p95 latency", "q": "…", "unit": "s", "compare": "1d" },
      { "stat": "Requests", "q": "…", "unit": "req/s", "spark": true }
    ] },
    { "blocks": [
      { "line": "Requests by route", "q": "…", "unit": "req/s", "span": 8, "look": "area" },
      { "bar": "Top routes", "q": "…", "span": 4 }
    ] }
  ]
}
```

Rules:

- A block is `{ "<kind>": "<title>", … }`. The kind is an alias from the catalogue. `q` is the query, or `ref` names a saved query with bindings.
- Layout. Rows run top to bottom. Blocks in a row share its 12 columns equally unless `span` is given. Height comes from the block's own `h`, or else the row's `h`, or else the kind's default size; a row is as tall as its tallest block and shorter blocks sit at its top. The compiler writes `x`, `y`, `w` and `h`; overlap is impossible.
- Exact placement. A block may carry `at: [x, y, w, h]`, which the compiler uses as given and checks for overlap. The decompiler emits it only for a layout that rows cannot express, such as a tall tile beside two stacked ones (`shorted-operations` in the repository examples has these). The grammar tells agents to keep an existing `at` and not to write new ones.
- Ids. A widget id is the slug of its title, made unique. It is stable across compiles, so edits by id keep working. A block may set `id`.
- Defaults. `source` applies to every block that does not name its own. The data kind comes from the catalogue and the provider.
- `look` names a style preset. `bands` names a threshold set or gives `warn` and `crit` values, which compile to thresholds with statuses.
- Escape hatch. A block may carry raw `options` and `config`, merged last and checked by the canonical schema. Nothing in the saved document is unreachable.

#### 4c. Compiler and decompiler

One implementation, in Go, in a new package `internal/insights/sketch`. There is no TypeScript twin; the browser calls the server.

- `compile(sketch)` returns the canonical dashboard, a map from sketch path to widget id, and diagnostics with a path, a message and, where one exists, a fix.
- `decompile(dashboard)` returns a sketch. Anything it cannot express goes into `options` or `config`.
- Round trip: `compile(decompile(d))` equals `d` after normalisation, for every starter and every repository example. This is a required test and the main guard against drift.
- REST: `POST /api/sketches/compile` and `GET /api/dashboards/{id}?as=sketch`. Conformance fixtures live in `docs/design/insights/conformance/sketch`.

#### 4d. MCP tools

New tools in `internal/observabilitygateway`:

| Tool | Does |
|---|---|
| `get_insights_catalog` | Returns the catalogue and the caller's providers. |
| `suggest_blocks` | Given a provider and a subject (a service, a namespace or a metric prefix), inspects metric names, types and labels with a bounded number of metadata calls and returns ready blocks from a recipe library, with real queries, only for metrics that exist. No model is involved. |
| `compose_dashboard` | Takes a sketch and a mode: `check`, `draft` or `save`. Compiles, lints, applies the safe fixes, runs each query once within a budget, and returns per block: its id, whether it returned data, the series count, the latest value or the error. It also returns the findings, the fixes it applied, the ETag and the link. |
| `edit_dashboard` | Takes a draft or a dashboard id, block-level operations in sketch terms (add after a block or into a row, update fields, move, remove, set dashboard fields) and a mode. On a draft it edits the draft. On a saved dashboard, mode `draft` (the default) opens a draft of it and edits that; mode `save` writes straight through with the exact ETag, as `patch_dashboard` does today. It reflows the layout and returns what `compose_dashboard` returns for the changed blocks. |
| `review_dashboard` | For upkeep: one call returns lint findings and, per widget, no data, error, slow or truncated. |
| `list_starters`, `get_starter` | Expose the existing starters, as sketches. |

Changes to existing tools: `get_dashboard` accepts `as: "sketch"`. `render_dashboard` accepts a draft, takes several widths in one call, and returns its check findings without images unless images are asked for. `validate_dashboard` accepts an id with `widget_edits`, so a patch can be checked without rebuilding the document.

Recipes are data files in `internal/insights/recipes`. Each names what it needs (metric name patterns, types and labels) and the blocks it emits. The first set covers HTTP and gRPC request rate, errors and duration; container and node utilisation and saturation; Kubernetes workload health; and SLO burn. The four starters seed it.

The intended agent loop for a new dashboard is four calls: catalogue, suggest, compose as a draft, render checks.

#### 4e. Drafts and live preview

A draft is an unsaved dashboard held by the Insights server.

- It belongs to one principal. It lives in the document store in its own collection, is never listed in the library, expires after 24 hours, and each principal may hold ten.
- Creating or editing a draft needs the same write scope and human write permission as a saved dashboard.
- `compose_dashboard` in draft mode returns a link, `/dashboard/insights?draft=<id>`. The page shows the draft read-only under a banner with Save as dashboard, Discard and a note that an agent is editing.
- While a draft is open and the tab is visible, the page polls it once a second with `If-None-Match`. Each change is applied by widget id through the existing dashboard diff, so only new and changed tiles draw in and only their queries run. There is no new transport.
- A draft of a saved dashboard remembers its origin: that dashboard's id and the ETag it was made from. Its banner offers "Apply to <title>" beside "Save as new". Apply shows the widget-level diff the AI panel already has, then saves with the remembered ETag. If the dashboard changed in the meantime, the save reports the conflict and the user chooses between rebasing the draft onto the new version and saving as new.
- Saving a draft goes through the existing import review and checks. A draft never replaces a saved dashboard by itself; a person applies it, or the agent uses mode `save` under the same scope, permission and ETag rules as today's write tools.

This is what makes the build visible: each agent call lands within a second and its tiles start loading while the agent writes the next one. A later in-product prompt box could stream the same operations into the same endpoints.

#### 4f. Fixes the server applies

Lint rules gain an optional machine fix, expressed as widget edits. The compiler applies the fixes that cannot change meaning: closing layout holes with the existing `compactBoxes`, ordering thresholds, and adding the bounds a stat bar requires when the unit implies them. Every other fix is returned as a suggested operation. MCP `create`, `update` and `patch` also compact the layout as the UI does, so both paths store the same document.

#### 4g. In the app and in the plugin

- The AI panel accepts a pasted sketch, and its hand-off text becomes the four-call loop, ending with the draft link. Opening that link shows the draft assembling.
- The source editor gains a read-only "as sketch" view of the open dashboard.
- The plugin skill (`plugins/paprika-observe/skills/paprika-observe/SKILL.md`) and the MCP server instructions are rewritten around the catalogue and sketches. The instructions stay under the 4,096-character limit.

#### Measurement

Before any change, fix three tasks ("a service overview for one named service with eight widgets", "add an error-budget row to an existing dashboard", "fix a dashboard with three lint findings") and record for the current tools: tool calls, input and output tokens, wall time, and whether the first save passes lint and returns data in every widget. Repeat with the new tools. The round-trip corpus also reports the size of each example as a canonical document and as a sketch.

## Order and dependencies

1. Track 1: 1a, then 1b, then 1c.
2. Track 2: the look study, then the host and entrance, then data changes and loading.
3. Track 3: the kit and rows adapter, wave 1, the existing-renderer moves, wave 2.
4. Track 4: catalogue, compiler and decompiler, `compose_dashboard` and drafts, then `suggest_blocks`, `edit_dashboard`, fixes, review and the plugin rewrite.

Track 4 touches mostly Go and can run beside Tracks 1 to 3. Its catalogue is regenerated when Track 3 adds families.

## Other findings from the review

Found while reading the engine. Each is fixed inside the track named, or listed as open.

- The entrance clip depends on chart-library class names with no test (Track 2).
- `CHART_REVEAL_MS` must equal a CSS token and nothing enforces it (Track 2).
- The loading family is a regular expression over ids, so a new plugin gets the line placeholder unless its name happens to match (Track 2).
- MCP writes and UI saves store different layouts for the same dashboard (Track 4).
- A patch cannot be validated without rebuilding the document (Track 4).
- Starters and examples are unreachable through MCP while the skill tells agents to use them (Track 4).
- On most ticks every sample is evaluated at a shifted timestamp, so no result can be reused from one tick to the next (Track 1).
- The loading bar's `travel` animation (`charts.module.css:253`) stops for the OS reduced-motion setting (`:592-594`) but not inside a `data-motion="reduced"` scope: that scope only zeroes the duration tokens and transitions, and this animation has a literal 1.1 s duration. Only the placeholder has a scope rule (`:731`). Fixed by the single motion decision in Track 2.

## Calls made for the owner to check

1. Order changed from the first proposal: cache before motion, because update animation needs stable sample times.
2. Snapshots are saved in the browser by default, scoped to the identity, removed on sign-out, 24 hours and 32 MB at most, with a host switch to turn them off.
3. The settle window is 300 s. Samples younger than that are read again on each tick.
4. Tail fetching applies only to metrics providers that publish a minimum step, and checks itself against a full query on the first merged tick and one tick in twenty after.
5. The motion renderer loads after first paint and adds 13.8 KB gzip to the page's total transfer. The first-view limit is not raised.
6. A time series rolls or snaps on update and never morphs. To make rolling possible, a time series from the store snaps its time axis to the step, so its right edge can sit up to one step ahead of now, and the newest reading is drawn as a separate live point.
7. A manual Refresh empties the series store and fetches full ranges.
8. The look is reviewed in Widget Lab before any product renderer changes.
9. Ten new families in two waves, as listed. Choropleth, parallel coordinates and flame graph are left out.
10. A plugin may accept more than one data kind.
11. The format is called a sketch. The compiler lives only in Go.
12. Drafts need the write scope and are followed by one-second polling, not a new streaming transport.
13. An agent's edit to a saved dashboard opens a draft for review by default. Writing straight through stays possible with mode `save`, under today's rules.
14. The catalogue has a 6 KB index and per-kind detail on request.
15. OpenUI Lang stays, but the hand-off no longer leads with it.

## Left to the builder

- Exact import paths and renderer wiring for the library's `react/core` entry and its SVG renderer; the package docs are the reference.
- Spring constants, easing choices and the sweep's exact timing, tuned in the look study.
- How IndexedDB access is wrapped and tested, and where the sign-out hook lives.
- The store's memory estimate and eviction bookkeeping.
- Whether attention already ignores unsettled results or needs the `stale` flag wired in.
- Each new family's configuration field names and defaults, following the existing plugin patterns.
- Which of the 35 lint rules get machine fixes beyond the three named.
- The on-disk layout of the draft collection and its garbage collection.
- The recipe file format and the bound on metadata calls in `suggest_blocks`.
- PR slicing inside each track.

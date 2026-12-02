# Insights Fit Foundation Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Make it impossible for a chart or stat to scroll inside, or draw outside, its tile at any tile size or screen width, and move the stat card to Tailwind and a measured layout.

**Architecture:** Gamma tokens become Tailwind theme values shared by the console and the Widget Lab. A pure `statTier` function picks the stat card's layout from its measured box; the card writes the tier as a data attribute and Tailwind variants style each tier. One browser suite (the fit suite) renders every widget kind at a grid of tile sizes and widths and asserts the fit rules, with a known-failure list that may only shrink. `render_dashboard` gains a 2560 px capture.

**Tech Stack:** Next 16, React 19, Tailwind 4 (`@theme inline`), CSS modules (being removed for the stat card), vitest, Playwright scripts under `ui/e2e`, Go (`internal/observabilitygateway`).

**Spec:** `docs/superpowers/specs/2026-12-02-insights-chart-look-effects-and-families-design.md`, section 6. This plan is the first half of that spec's pull request 1; the effects model and look options get their own plan.

## Global Constraints

- CSS budget 44,900 bytes gzip and JS budget 733,000 bytes gzip are not raised. The stat card's module rules are deleted in the same commit that adds its utilities.
- Every existing `data-stat-*`, `data-metric-value`, `data-sparkline-placement`, `data-latest-missing`, `data-stale-observation` and `data-partial-observation` attribute keeps its name and meaning; other suites read them.
- Chart and stat bodies never scroll. Tables, logs, lists and text keep their scrolling.
- Never run the visual matrix with `--update` on macOS; a baseline change is merged from the Linux runner.
- Read `ui/node_modules/next/dist/docs/` before changing anything Next-specific (`ui/AGENTS.md`).
- Run e2e suites with `cd ui && npm run e2e:insights -- <suite name>`; after starting any server, confirm the LISTEN pid with `lsof -nP -iTCP:<port> -sTCP:LISTEN`.
- Commit after each task. Do not push.

## Review Focus

1. A stat tile one column wide on a 390 px phone with a long reading ("1,234,567.89 requests/s"): the reading stays at least partly visible and nothing scrolls. (Task 2 unit test, Task 4 suite.)
2. A stat with sparkline, stat bar, comparison delta and four extra series in an `h=1` tile: the tier drops parts in a fixed order and never scrolls. (Task 2.)
3. A tile resized by drag in edit mode: the tier follows the box without a render loop (a tier change must not change the measured box in a way that flips it back). (Task 3 test.)
4. A stat embedded in a tooltip (`useEmbeddedWidget()` true) has no tile to measure against: it uses the `regular` tier and its sparkline draws at the tooltip's fixed size. (Task 3.)
5. Server render and the first client frame, before any measurement: the card renders the `regular` tier without layout shift larger than the sparkline lane. (Task 3.)

---

### Task 1: Gamma tokens as Tailwind theme values

**Files:**
- Create: `ui/src/features/insights/gamma/tailwind-theme.css`
- Modify: `ui/src/app/globals.css` (import the file after `shadcn/tailwind.css`)
- Modify: `labs/widget-lab/src/insights-utilities.css` (import the same file after the theme layer import)
- Test: `ui/src/features/insights/gamma/tailwind-theme.test.ts`

**Interfaces:**
- Produces: utilities `text-gamma-ink`, `text-gamma-muted`, `bg-gamma-bg`, `bg-gamma-page`, `border-gamma-border`, `border-gamma-hairline`, `text-gamma-accent`, `text-gamma-danger`, `stroke-gamma-chart-grid`, `stroke-gamma-chart-axis`, `rounded-gamma-small|control|panel|pill`, `font-gamma-ui`, `font-gamma-code`. Each maps to the matching `--gamma-*` custom property with the fallback the modules use today.

- [ ] **Step 1: Write the failing test.** It reads `tailwind-theme.css` and `gamma-theme.module.css` as text and asserts: the file contains one `@theme inline` block; every `var(--gamma-…)` it references is declared in `gamma-theme.module.css`; the names in the Interfaces list each have a `--color-gamma-*`, `--radius-gamma-*` or `--font-gamma-*` entry.
- [ ] **Step 2: Run** `cd ui && npx vitest run src/features/insights/gamma/tailwind-theme.test.ts`. Expected: FAIL, file missing.
- [ ] **Step 3: Write `tailwind-theme.css`** as a single `@theme inline { … }` block, for example `--color-gamma-ink: var(--gamma-ink, #27332e);`. Import it in both stylesheets.
- [ ] **Step 4: Run the test (PASS), then** `cd ui && npm run build` and `cd labs/widget-lab && npm run build`. Expected: both succeed. Record the CSS gzip size the build's budget check prints.
- [ ] **Step 5: Commit** `feat(ui): Gamma tokens as Tailwind theme values`.

### Task 2: The stat tier rule

**Files:**
- Create: `ui/src/features/insights/chart-kit/fit.ts`
- Modify: `ui/src/features/insights/chart-kit/index.ts` (export)
- Test: `ui/src/features/insights/chart-kit/fit.test.ts`

**Interfaces:**
- Produces:

```ts
export type StatDensity = "one-row" | "compact" | "regular";
export interface StatBox { width: number; height: number }
export interface StatParts { sparkline: "none" | "background" | "side"; bar: boolean; delta: boolean; extraSeries: number; readingWidth: number }
export interface StatFit {
  density: StatDensity;
  /** Pixel size of the side trend lane; undefined when there is no side trend. */
  trend?: { width: number; height: number };
  sparkline: "none" | "background" | "side";
  bar: boolean; delta: boolean; caption: boolean;
  /** Extra series rows shown; the rest are counted in a note. */
  extraRows: number;
}
export const REGULAR_STAT_FIT: (parts: StatParts) => StatFit;
export function statFit(box: StatBox, parts: StatParts): StatFit;
export function useBox(ref: RefObject<Element | null>): StatBox | undefined;
```

- Rules, in pixels of the card body: `one-row` when height ≤ 40; `compact` when height ≤ 110; else `regular`. Side trend height = `min(132, height)` in `regular` and `compact`, `min(28, height)` in `one-row`, never above `height`. Side trend width = `width − readingWidth − gap − 8`, gap 14 (4 when width ≤ 220); when that is under 48 (28 when width ≤ 220) the sparkline is `"none"`. Parts drop in this order as height runs out, using line heights 46 (reading), 16 (caption), 18 (delta), 12 (bar), 20 (each extra row): extra rows, then bar, then caption, then delta. The reading never drops. `REGULAR_STAT_FIT` is the unmeasured default: `regular`, everything requested shown, `extraRows = min(extraSeries, 3)`, no `trend` size.

- [ ] **Step 1: Write the failing tests** (`describe("statFit")`): the table below, plus a property test over width 40–4000 and height 20–900 (step 37) asserting `trend.height <= box.height`, `trend.width >= 28` whenever `trend` is set, and that the summed line heights of the kept parts never exceed `box.height` unless only the reading is kept.

| box | parts | expect |
|---|---|---|
| 300×103 | side sparkline, reading 90 | `compact`, trend 188×103 |
| 1900×103 | side sparkline, reading 90 | trend height 103 (not 132) |
| 900×240 | side sparkline, reading 90 | `regular`, trend height 132 |
| 120×103 | side sparkline, reading 90 | sparkline `"none"` |
| 300×27 | side sparkline, bar, delta, 4 extras | `one-row`, bar false, caption false, extraRows 0 |
| 300×148 | bar, 5 extras | `regular`, extraRows 2 |

- [ ] **Step 2: Run** `npx vitest run src/features/insights/chart-kit/fit.test.ts`. Expected: FAIL.
- [ ] **Step 3: Implement `statFit`, `REGULAR_STAT_FIT` and `useBox`.** `useBox` follows `usePlotSize` in `measure.ts` (ResizeObserver, rounded values, same-value bail-out) but returns `undefined` until the first measurement and has no 48 px floor.
- [ ] **Step 4: Run the tests.** Expected: PASS.
- [ ] **Step 5: Commit** `feat(ui): stat card layout tier from its measured box`.

### Task 3: Stat card on the tier rule and Tailwind

**Files:**
- Modify: `ui/src/features/insights/renderers/stat.tsx`, `ui/src/features/insights/stat-sparkline.tsx`, `ui/src/features/insights/stat-comparison.tsx` (only if `useStatDeltaFit` duplicates the tier's delta rule; then remove it)
- Delete: `ui/src/features/insights/stat-sparkline.module.css`
- Modify: `ui/src/features/insights/charts.module.css` (delete every `.stat*` rule except `.state`, `.status*`, and any `.stat*` class still imported by another file; list what stayed in the commit message)
- Test: `ui/src/features/insights/renderers/stat.fit.test.tsx`; suites `insights-compact-stat`, `insights-compact-stat-compare`, `insights-presentation`, `insights-stat-wide-tile` (cherry-pick commit `3f05813b`'s suite file and manifest entries first if master does not have them yet)

**Interfaces:**
- Consumes: `statFit`, `REGULAR_STAT_FIT`, `useBox` from Task 2; utilities from Task 1.
- Produces: the stat root carries `data-stat-density="one-row|compact|regular"` and `data-stat-fit="measured|default"`; `StatSparkline` takes `size?: { width: number; height: number }` and, when given, sets the SVG's `width` and `height` attributes in pixels and no CSS height.

- [ ] **Step 1: Write the failing component test.** Render `<Stat>` with a mocked `useBox` returning 1900×103 and a side sparkline: assert the SVG `[data-stat-sparkline]` has `height="103"`, the root has `data-stat-density="compact"` and no element's class list contains a CSS-module stat class. With `useBox` returning `undefined`: `data-stat-fit="default"`. With `useEmbeddedWidget` true: `data-stat-density="regular"`. Re-render with 300×27: bar and extras absent from the DOM, `[data-stat-compact-note]` present when there are extra series.
- [ ] **Step 2: Run it.** Expected: FAIL.
- [ ] **Step 3: Rewrite the card.** The root is `relative flex h-full min-h-0 flex-col justify-center overflow-hidden`; layout differences between tiers use `data-[stat-density=…]:` variants; sizes that come from the fit (trend lane, reading inset) are inline styles. Parts the fit drops are not rendered. Keep every attribute in Global Constraints, the reading's font rule `clamp(28px, 10cqw, 44px)` as an arbitrary value, tabular numerals, and the background placement's mask. `readingWidth` is measured from `[data-stat-reading]` with a second `useBox`.
- [ ] **Step 4: Run** the component test, `npx vitest run src/features/insights`, `npx tsc --noEmit`, `npm run lint`, then the four suites. Expected: all PASS. A suite that asserted scrolling behaviour which no longer exists is changed to assert the replacement (part dropped), never deleted.
- [ ] **Step 5: Screenshots.** Save before (from `origin/master`) and after at 1512, 1024, 768 and 390 px, light and dark, of the `stat-wide-tile` dashboard to `.playwright-mcp/stat-fit/`. List any visible difference in the commit message.
- [ ] **Step 6: Run** `npm run build`; the CSS gzip size must be at or below Task 1's figure. **Commit** `refactor(ui): stat card sizes itself and uses Tailwind`.

### Task 4: The fit suite

**Files:**
- Create: `ui/e2e/insights-fit.e2e.mjs`, `ui/e2e/fixtures/fit-dashboard.mjs`, `ui/e2e/fit-known-failures.json`
- Modify: `ui/e2e/insights-suites.json`, `ui/e2e/insights-suites.test.mjs`
- Test: `ui/e2e/fixtures/fit-dashboard.test.mjs`

**Interfaces:**
- Produces: `fitDashboards(providerIds) → Dashboard[]`, one dashboard per tile size, each holding one widget per kind; `FIT_KINDS` (the six built-in types and every built-in plugin id, read from the generated `docs/design/insights/dashboard.schema.json` so a new kind cannot be left out); known failures as `[{ "kind": "…", "size": "w3h2", "width": 3840, "rule": "scroll|outside|reading" }]`.

- Tile sizes: w 1, 2, 3, 4, 6, 12 × h 1, 2, 3, 6. Widths: 390, 768, 1024, 1512, 2560, 3840. Themes: dark and light at 1512 and 3840, dark only elsewhere.
- Rules per widget whose kind is a chart or stat (not `table`, `logs`, `trace-list`, text or record lists): the body and every descendant have `scrollHeight ≤ clientHeight + 1` and `scrollWidth ≤ clientWidth + 1` unless the element is `overflow: hidden` or `clip`; every `svg`, `canvas` and `[data-metric-value]` rectangle is inside the tile rectangle within 1 px; `[data-metric-value]`, when present, intersects the tile body by at least 8×8 px.
- A failure in the known list is reported as `KNOWN` and does not fail the run. A listed entry that now passes fails the run with "remove this entry". Unlisted failures fail the run.

- [ ] **Step 1: Write `fit-dashboard.test.mjs`:** `FIT_KINDS` equals the set of widget types and plugin ids in the generated schema; every dashboard validates against that schema; 24 dashboards.
- [ ] **Step 2: Run** `node --test ui/e2e/fixtures/fit-dashboard.test.mjs`. Expected: FAIL.
- [ ] **Step 3: Write the fixture and the suite,** modelled on `insights-stat-wide-tile.e2e.mjs` (same environment helper, query fixture, PUT with `If-None-Match: *`). Each plugin's `config` comes from the example library entry for that plugin.
- [ ] **Step 4: Run** the suite with an empty known list, write every failure it reports into `fit-known-failures.json`, and run again. Expected: PASS, with zero `stat` entries in the list. Register the suite with tags `full` (not smoke: record its run time in the manifest's timeout).
- [ ] **Step 5: Commit** `test(ui): fit suite for every widget kind at every tile size`, with the known-failure count by kind in the message.

### Task 5: `render_dashboard` at 2560 px

**Files:**
- Modify: `internal/observabilitygateway/insights_render.go:142-150` (accept 2560), its test file, the tool description text at line 159, the render worker's viewport table (find it from `ui/e2e/insights-render-worker.e2e.mjs`), and the MCP guidance line that says "render at 1512px and 390px" (add "and 2560px").
- Test: the existing Go test for the width check; `insights-render-worker` suite.

- [ ] **Step 1: Add failing cases:** Go, width 2560 is accepted and 2000 is refused with the existing message listing 390, 768, 1512, 2560; render worker suite, a 2560 capture of a dashboard with a `w=3,h=2` side-sparkline stat reports no "Widget body scrolls vertically inside its tile" finding.
- [ ] **Step 2: Run** `go test ./internal/observabilitygateway/ -run Render` and the suite. Expected: FAIL.
- [ ] **Step 3: Implement.** The 2560 capture height is 1440.
- [ ] **Step 4: Run both again, then** `go test ./internal/...` for packages that pin the tool description. Expected: PASS. Keep the MCP instructions within 4096 characters.
- [ ] **Step 5: Commit** `feat(insights): render_dashboard captures at 2560 px`.

### Task 6: Whole-change check

- [ ] **Step 1:** `cd ui && npx vitest run && npx tsc --noEmit && npm run lint && npm run build`; `go test ./internal/observabilitygateway/... ./internal/insights/...`; `npm run e2e:insights -- --tag smoke`.
- [ ] **Step 2:** Add to `labs/widget-lab/DESIGN.md` a short "Fit" section stating the four rules of spec section 6 and that the fit suite's known-failure list only shrinks.
- [ ] **Step 3: Commit** `docs(insights): the fit rules`.

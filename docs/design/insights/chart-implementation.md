# Lightweight Chart Implementation Guide

Internal engineering reference for building, extending, and optimizing chart renderers inside `@paprika/insights-ui`.

## 1. Core philosophy: own the renderer, never import charting bloat

Paprika builds its visualization primitives in-tree. External charting libraries (Visx, Recharts, Chart.js, ECharts, ApexCharts, Highcharts, Plotly, Nivo, Vega, etc.) are **reference material only** — study their visual idioms, scales, or geometry algorithms, then implement a minimal, Paprika-native renderer directly in `ui/packages/insights/src/plugins/` or `src/renderers/`.

Why:
- **Bundle weight**: dashboard first-view JS/CSS and static demo bundles have strict automated size budgets (`ui/scripts/check-insights-budget.mjs` and `hack/verify-landing-demo.mjs`). Wrapper libraries duplicate scales, tooltips, theming, resize observers, and animation runtimes that Paprika already owns.
- **Unified UX**: every chart shares Gamma CSS tokens (`--gamma-*`), light/dark/system theme locking (`InsightsThemeLock`), shadow-DOM-safe portaling (`usePortalContainer` + `inheritGammaTheme`), exact-value inspection (`ObservationTooltip` + `TooltipSubWidget`), and click-to-filter semantics (`useAppliedFilter`).
- **Predictable performance**: direct React SVG (or Canvas when mark counts exceed SVG comfort) gives full control over DOM node counts, memoization boundaries, and frame budget.

### Approved runtime dependencies

Reuse only the minimal math/layout dependencies already pinned in `ui/packages/insights/package.json`:

| Package | Permitted use | Notes |
| --- | --- | --- |
| `@tanstack/charts` | Core built-in `timeseries` / `bar` scene grammar & scales | Pinned; granular subpath imports only |
| `d3-shape` | Path/arc/stack/link math (`area`, `pie`, `arc`, `stack`, `linkHorizontal`, curves) | Pure math, tree-shakeable, zero DOM access |
| `d3-hierarchy` | Treemap and tree layouts (`hierarchy`, `treemap`, `tree`) | Pure math, tree-shakeable, zero DOM access |
| `topojson-client` + `world-atlas` / `us-atlas` | Geographic outline decoding for map plugins | **Must** remain behind dynamic `import()` so atlas geometry never enters first-view chunks |

Adding any other charting, layout, or graphics dependency requires explicit owner approval and must pass `cd ui && npm run build && npm run check:insights-budget`.

> **Historical note:** `src/plugins/visx-charts*.{ts,tsx,css}` were named after the Visx designs that inspired them, but import **zero** `@visx/*` packages — they are 100% custom React SVG built on `d3-shape` and `d3-hierarchy`.

---

## 2. Three-file plugin architecture

Every non-trivial chart family splits cleanly into three layers so registration metadata stays tiny, math stays pure, and heavy views load on demand:

1. **Eager registration shell (`src/plugins/<family>.tsx`)**
   - Exports `register*Plugins()` and Zod `configSchema`, `defaultConfig`, `styleControls`, `configFields`, `sizing`, and `icon`.
   - Loads the renderer lazily with `React.lazy(() => import("./<family>-view").then(...))`.
   - Never imports renderer views, CSS modules, or atlas JSON eagerly.
2. **Pure data & geometry module (`src/plugins/<family>-data.ts`)**
   - Zero React, DOM, or browser imports (`window`, `document`, `ResizeObserver` forbidden).
   - Parses `widget.config`, validates/bounds incoming `QueryResult` rows or series, computes scales/ticks/layouts/quantiles, and outputs plain immutable structs.
   - Tested directly in fast unit tests without rendering a DOM.
3. **Lean presentation view (`src/plugins/<family>-view.tsx` + `<family>.module.css`)**
   - Renders direct SVG/HTML marks using CSS custom properties (`--gamma-*`).
   - Isolates optional plugin CSS out of first-view bundles using `import "../lazy-style-boundary.css?<family>"` whenever a plugin adds substantial stylesheets.

---

## 3. Runtime performance & 60fps checklist

### Split data work from interaction state
- Memoize pure extraction (`useMemo(() => extract*(result, widget.config), [result, widget.config])`) so pointer hover, scrub index, and focus changes **never** re-parse Zod schemas, re-sort records, or recompute stack/tree layouts.
- Keep hover/scrub state (`hoveredId`, `scrubIndex`) scoped to the leaf chart component so moving the pointer never re-renders sibling dashboard tiles.

### Zero layout thrash & React Compiler safety
- Never call `getBoundingClientRect()`, `getComputedStyle()`, or read `ref.current` during render (`react-hooks/refs`).
- Measure container bounds in `ResizeObserver` / `useLayoutEffect` and bail out of `setState` when rounded `width`/`height` are unchanged (`prev.width === w && prev.height === h ? prev : ...`).
- Keep all React hooks strictly above any early `if (...) return <EmptyState />` guard (`react-hooks/rules-of-hooks`).

### Bound DOM & SVG mark counts
- Cap series (`maxSeries`, typically `6`–`24`), bars/cells (`slice(0, 100)` or pagination), and samples (`MAX_TOOLTIP_POINTS = 240`, `MAX_TOOLTIP_SERIES = 12`).
- Prefer a single `<path>` per series/ribbon over thousands of individual `<circle>` nodes; only draw explicit point markers when `options.showPoints` is enabled or sample count is small.
- Keep `<svg>` geometry simple (avoid expensive SVG `<filter>` blur/drop-shadow chains on every mark; reserve subtle effects for the single active/hovered mark).
- Honor reduced motion (`prefers-reduced-motion` and `[data-motion="reduced"]` copied by `inheritGammaTheme`).

### Keep first-view and embed bundles lean
- Check first-view budgets with `cd ui && npm run build && npm run check:insights-budget` (limits in `ui/scripts/check-insights-budget.mjs`: `jsRaw <= 2,832,000`, `jsGzip <= 830,300`, `cssRaw <= 289,000`, `cssGzip <= 44,900`).
- Never import editors, Build with AI, or dashboard history from renderers or `src/embed/viewer.tsx` (`src/embed/viewer.test.tsx` guards the embed module graph).
- Never add heavy synchronous work on initial mount; defer non-critical discovery/secondary tooltips until user hover/interaction.

---

## 4. Shared Paprika styling, theming & tooltip primitives

Do not invent parallel color palettes, theme hooks, or tooltip engines inside a chart plugin. Reuse the canonical owners:

- **Palette & density colors**:
  - Categorical series: `assignSeriesColors(...)` (`src/series-colors.ts`) and `seriesSlot(index, options?.palette)` (`src/series-palette.ts`).
  - Continuous magnitude ramps: `sampleDensityHex(options?.colorRamp, ratio, resolvedTheme)` (`src/density-palette.ts`) with `useInsightsTheme()` (`src/insights-theme.tsx`).
  - Status & thresholds: `thresholdForValue(value, options?.thresholds)` (`src/chart-kit/threshold.ts`) and `thresholdPaint` / `thresholdText` / `thresholdInk` (`src/status.ts`).
- **Canonical options over new schema fields**:
  - Before adding any new field to `widgetOptionsSchema` (which requires TS + Go + JSON Schema parity), check whether an existing canonical option already expresses the visual control: `palette`, `colorRamp`, `seriesColorMode`, `thresholds`, `referenceLines`, `showGrid`, `gridX`, `gridStyle`, `showLabels`, `showValues`, `showPoints`, `showLegend`, `display`, `curve`, `lineWidth`, `fillOpacity`, `barRadius`, `barGap`, `stacked`, `pipelineStyle`, `tooltipTitle`, `tooltipPlacement`, `tooltipMaxWidth`, `tooltipView`.
- **Tooltips & embedded sub-charts**:
  - Use `<ObservationTooltip>` / `<ObservationDetails>` (or `usePortalContainer()` + `inheritGammaTheme()` for custom SVG overlays) so tooltips never clip at tile boundaries and preserve theme tokens inside shadow-DOM embeds.
  - Render `<TooltipSubWidget>` inside tooltips when `!embedded && widget.options?.tooltipView` is set; recursion is guarded automatically by `TooltipDepth` (`src/tooltip-widgets.tsx`).
  - Always honor `widget.options?.showTooltip === false` and `embedded === true` (embedded charts inside tooltips stay static and non-interactive).

---

## 5. Checklist when adding or updating a chart

Any new chart type, plugin `config` field, `options.*` styling control, or Gamma palette/status token must stay synced across **both** the browser UI (`ui/packages/insights`) **and** the built-in pure-Go native renderer (`internal/insights/render`). Full sync matrix: [native-renderer-contract.md](native-renderer-contract.md).

1. **Capabilities & contracts**:
   - Declare `annotations`, `tooltipView`, and `selection` in `src/plugins/plugin-capabilities.ts`.
   - Regenerate artifacts:
     - `UPDATE_WIDGET_PLUGINS=1 npx vitest run --project contract src/widget-plugin-list.contract.test.ts`
     - `UPDATE_PLUGIN_CAPABILITY_CONFORMANCE=1 npx vitest run --project contract src/plugin-capability-conformance.contract.test.ts`
     - `npm --prefix ui/packages/insights run schema:generate` (if any schema or plugin config changed)
   - If you added a `widget.options.*` field, also update `internal/insights/contract_shapes.go` and `internal/insights/widget_style_options.go`.
2. **Chart Browser & Style Studio**:
   - Register icon in `src/chart-browser/chart-icons.ts` and notes/specimens in `src/chart-browser/chart-types.ts`.
   - Add scenario-aware randomization and summary tokens in `src/chart-browser/style-randomizer.ts` and interactive controls in `src/chart-browser/chart-browser.tsx`.
   - Update allowed host plugin-id references in `src/plugin-id-literals.contract.test.ts` if needed.
3. **Pure-Go Native Renderer Sync (`internal/insights/render/`)**:
   - Implement or update the Go painter (`charts.go`, `charts_extra.go`, or `charts_specialized.go`) honoring the chart's schema `config.*` keys, `options.*` styling, and `AssignSeriesColors` / Gamma tokens.
   - Register or update the chart's `ChartSpec` in `internal/insights/render/registry.go` (`ID`, `DataKind`, `Fidelity`, `SupportedOptions`, `SupportedConfigKeys`, `Paint`).
   - Add or update `render.WidgetOptions` in `internal/insights/render/model.go` (exact JSON tag from `dashboard.schema.json`) and `ValidateDashboard` in `validate.go` if adding a new option.
   - Add or update the chart's canonical fixture in `fixtureForChartSpec` inside `internal/insights/render/conformance_test.go`.
4. **Verification gates**:
   - Fast UI loop: `npm --prefix ui/packages/insights run check:fast` (typecheck, eslint, package boundary, scripts).
   - UI unit + contract tests: `npm --prefix ui/packages/insights run test`.
   - Go schema parity + 36-chart native renderer compliance (with race detector): `go test -race ./internal/insights/render/... ./docs/design/insights/... -count=1` and `go test ./internal/insights/... ./internal/observabilitygateway/... -count=1`.
   - Zero-CGo VKE cross-compile check: `CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build ./cmd/...`.
   - Bundle budget (when touching chunks/styles/deps): `cd ui && npm run build && npm run check:insights-budget`.
   - Visual verification: `task insights:dev:check` plus real browser inspection across light/dark themes and narrow/wide tiles, and `PAPRIKA_WRITE_RENDER_SAMPLES=/tmp/paprika-native-samples go test ./internal/insights/render -run TestRender -count=1` to inspect native 2× PNGs.

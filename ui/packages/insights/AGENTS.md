# @paprika/insights-ui agent rules

Package README: `README.md` (setup, tasks, public API). This file holds only the rules to keep.

## Boundary

- Import only inside the package. No `@/` alias, no paths outside it, no Next imports, no `process.env` in source.
  `scripts/check-boundary.mjs` enforces it (`task boundary`).
- Code elsewhere in the repository imports the package only through `@paprika/insights-ui`, `/core`, `/app`, `/mock`,
  `/embed`, `/testing` or `/trace`, never `src/` paths. Outside `ui/` (`hack/`, `demo/`) use `hack/insights-ui-testing.mjs` for `/testing`.
- Load `/app` behind a dynamic import. Keep `/core` dependency-light. The first-view budget
  (`ui/scripts/check-insights-budget.mjs`) must stay green; raising it needs the owner's approval.
- Reach repository files from tests only through `src/contract-paths.ts` (`repoPath(...)`), and only in
  `*.contract.test.ts(x)` files.

## Chart implementation principles (lightweight, fast, zero bloat)

Full internal architecture guide: `docs/design/insights/chart-implementation.md`.

- **Own the renderer in-tree — never add charting wrapper libraries.** Do not add `@visx/*`, Recharts, Chart.js, ECharts,
  ApexCharts, Highcharts, Plotly, Nivo, Vega, or similar libraries. Use external libraries only as visual/algorithmic
  references, then implement lean React SVG (or Canvas for dense plots) directly inside `src/plugins/` or `src/renderers/`.
- **Stick to existing math primitives.** Reuse only what is already pinned in `package.json`: `@tanstack/charts` (core
  built-in grammar), `d3-shape` and `d3-hierarchy` (pure tree-shakeable path/stack/layout math), and lazy-loaded
  `topojson-client` + `world-atlas`/`us-atlas` for maps. Any new dependency needs explicit owner approval and a green
  `cd ui && npm run check:insights-budget` check.
- **Lazy-load views & split pure data from rendering.** Keep plugin registration files (`src/plugins/*.tsx`) eager and
  tiny (Zod `configSchema`, metadata, `React.lazy` view loader). Put pure, DOM-free transforms in `*-data.ts` and SVG
  views in `*-view.tsx`, isolating heavy CSS behind `lazy-style-boundary.css`.
- **Keep interaction 60fps & layout-thrash free.** Memoize data extraction separately from hover/scrub state; never read
  `ref.current` or `getBoundingClientRect()` during render (`react-hooks/refs`); bound rendered series, marks, and
  tooltip samples (`maxSeries`, pagination, downsampling); honor `prefers-reduced-motion` / `data-motion`.
- **Reuse canonical styling, theming, and tooltips.** Prefer existing `widgetOptionsSchema` options (`palette`,
  `colorRamp`, `thresholds`, `gridStyle`, `fillOpacity`, `lineWidth`, `barRadius`, `curve`, `pipelineStyle`,
  `tooltipView`) over new schema fields. Reuse Gamma `--gamma-*` tokens, `assignSeriesColors`/`seriesSlot`,
  `sampleDensityHex`, `thresholdPaint`, `ObservationTooltip` (or `usePortalContainer()` + `inheritGammaTheme()`), and
  `TooltipSubWidget` (always honoring `embedded` and `showTooltip === false`). Keep `src/plugins/plugin-capabilities.ts`,
  `src/chart-browser/style-randomizer.ts`, contract artifacts (`widget-plugins.json`, `plugin-capabilities.json`,
  `dashboard.schema.json`, `widget-plugin-configs.schema.json`), **and the pure-Go native renderer**
  (`internal/insights/render/registry.go`, `model.go`, `theme.go`, `conformance_test.go`) in sync — see
  `docs/design/insights/native-renderer-contract.md`.

## Before claiming done

- Run `task insights:check` from the repository root (or `task check` here). Not `vitest` alone.
- `task insights:verify` is the gate for embed and shell changes: `src/embed/`, `embed.css`, `vite.config.ts`,
  `embed-sandbox/`, `dev/`, `src/mock/`, `scripts/{embed,dev}-check.mjs`, `src/platform/`, `src/shell/`,
  `insights-app.tsx`, and anything that portals, locks scrolling or listens on `document`. It adds the lab tests and
  build, the embed build, the embed isolation check and the dev host smoke test.
- Any visible change: `task insights:dev:check` (every dev host view on mock data, no console errors, scenario switch)
  is the quick automated stand-up; then look at the view yourself (see "Visual checks").
- Changes to the widget lab also need `task insights:lab:test` and `task insights:lab:build`.
- Changes to the console's page or bundle: `cd ui && npm run check:insights-budget` after `npm run build`.
- Any change to chart types, plugin `config`, `widget.options.*`, Gamma status tokens, or series/density palettes:
  update `internal/insights/render/` and run `go test -race ./internal/insights/render/... ./internal/insights/... -count=1`
  (enforces 36/36 chart coverage, option JSON-tag reflection, plugin config key parity, and hex-for-hex token parity).

## Host and embed rules

- No module-level host state. The host bridge comes from `useHostBridge()` (or is passed in), so two embeds on one page
  keep their own `basePath`, routing and `onNavigate`.
- Under `routing: "memory"` (the embed) nothing writes `location`, `history` or `document.title`; read the view from
  the bridge's `initialView`, and send links out through `HostLink` / `onNavigate`.
- Anything rendered outside its own tree (menus, tooltips, floating panels) portals to `usePortalContainer()`, and scroll
  locks take it too. Document-level keyboard listeners listen on `useShortcutTarget()`. Outside-click and focus tests on
  document listeners read `composedTarget(event)`, because a shadow root retargets events to its host.
- The viewer (`src/embed/viewer.tsx`) must not import the editors, Build with AI or dashboard history;
  `src/embed/viewer.test.tsx` checks its module graph. Load anything heavy and optional lazily.
- The embed's theme comes only from its `theme` prop (`InsightsThemeLock`); never read or write the host's `<html>`
  class or follow `prefers-color-scheme` inside it.
- `src/embed/embed.css` copies the console's tokens from `ui/src/app/globals.css`; keep them in step.

## Run it locally

| What | Here | Repository root |
| --- | --- | --- |
| Dev host on mock data (4317) | `task dev` / `npm run dev` | `task insights:dev` |
| Hosted / container preview (0.0.0.0:3000, HMR off) | `task dev:hosted` / `npm run dev:hosted` | `task insights:dev:hosted` |
| Fast inner-loop gate (typecheck, lint, boundary, scripts) | `task check:fast` / `npm run check:fast` | `task insights:check:fast` |
| Dev host smoke test | `task dev:check` / `npm run dev:check` | `task insights:dev:check` |
| Embed sandbox (4318) | `task build && task embed:sandbox` | `task insights:build && task insights:embed:sandbox` |
| Embed isolation check | `task build && task embed:check` | `task insights:build && task insights:embed:check` |
| Widget lab (3000) | `task lab:dev` | `task insights:lab:dev` |
| Full gate | `task verify` | `task insights:verify` |

The servers refuse a busy port and print their LISTEN pid; `dev:check` and `embed:check` start and stop their own.
Confirm a pid with `lsof -nP -iTCP:<port> -sTCP:LISTEN` before trusting a result, and stop every server you start.

## Fast iteration and hosted previews

- **Inner loop**: run `npm run check:fast` plus targeted Vitest (`npm run test:unit -- <file>`) while iterating, then
  run `task insights:check` (or `npm run check:unit` in standalone checkouts) and `npm run dev:check` before finishing.
- **Port isolation**: `vite.config.ts` defaults to `127.0.0.1:4317` and reads `INSIGHTS_DEV_HOST`, `INSIGHTS_DEV_PORT`,
  `INSIGHTS_DEV_ALLOWED_HOSTS` and `DISABLE_HMR` (never ambient `PORT`). Keep a hosted preview on port 3000 running
  while `dev:check` (4317) and `embed:check` (4318) run side by side.
- **Disabled HMR**: `dev:hosted` sets `DISABLE_HMR=true` for iframe/proxy previews; restart the dev server after edits
  before visually inspecting port 3000.
- **Container Chromium**: `dev:check` and `embed:check` honour `PLAYWRIGHT_CHROMIUM_EXECUTABLE_PATH` and fall back to a
  pre-installed `chrome-headless-shell` under `PLAYWRIGHT_BROWSERS_PATH` when Playwright's default binary is absent.

## Generated files

- Never hand-edit `src/gen/` (protobuf; regenerate with `make generate-proto`) or the example and schema JSON under
  `src/repository-examples/`. Regenerate with `npm run schema:generate` and commit the result.
- Data models are protobuf. Add fields to the proto, then regenerate.

## Visual checks

For any visible change, look at it in the real app or lab, not just in tests: light and dark themes, and widths 1512,
1024, 768 and 390 (also narrow tiles). Number display honours the decimals setting.

## react-grid-layout patch

`patches/react-grid-layout+2.3.0.patch` is load-bearing and the version is pinned. On a version bump, regenerate the
patch against the new source or replace it with an upstream option; never drop it silently. See `patches/README.md`.

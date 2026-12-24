# Native Go Dashboard Renderer Contract (`internal/insights/render`)

Paprika's `render_dashboard` and `render_chart` MCP tools run in a **hybrid two-tier architecture**:

1. **Built-in pure-Go native renderer (`internal/insights/render`)** — zero Playwright, zero Chromium, zero Node, zero CGo. Always registered on `/observe/mcp` whenever Insights is configured; renders Gamma light/dark 1×/2× PNGs (~140 ms) and standalone vector SVGs (<2 ms).
2. **Optional Playwright/Chromium sidecar (`ui/render-worker.mjs`)** — pixel-exact React DOM rendering, live tooltip inspection (`inspect: true` / `focus_widget`), and automated DOM visual QA (`checks_only`).

Because the native Go renderer and the React/SVG Insights UI render the same saved dashboard documents, **zero silent drift** is enforced mechanically by the shared contract artifacts under `docs/design/insights/`.

---

## 1. Single-Source-of-Truth Guarantees

Every contract gate below runs automatically in `go test ./internal/insights/render/...` ([conformance_test.go](../../../internal/insights/render/conformance_test.go)):

| Drift Risk | Authoritative Source | Automated Enforcement Gate |
| --- | --- | --- |
| New or renamed chart type / plugin | `docs/design/insights/dashboard.schema.json` + `widget-plugins.json` | `TestRegistryCoversEveryBuiltInWidgetTypeAndPlugin` requires 1:1 equality across all **6 built-in widget types + 30 built-in plugins** in `internal/insights/render/registry.go`. |
| Renamed plugin `config.*` key or changed `dataKind` | `docs/design/insights/widget-plugin-configs.schema.json` | `TestRegistryPluginDataKindsAndConfigKeysMatchPublishedSchema` checks every `ChartSpec.DataKind == x-dataKind` and verifies every `SupportedConfigKeys` entry exists in `$defs/<pluginId>/properties`. |
| Renamed or mistyped `options.*` field | `docs/design/insights/dashboard.schema.json` | `TestWidgetOptionsStructTagsAndRegistryOptionsMatchDashboardSchema` reflects over `render.WidgetOptions`, `ThresholdBand`, `ReferenceLine`, `SLOColors`, `SeriesColorRule`, and `TraceIconRule` JSON tags and requires 100% membership in the published schema. `insights_render_native.go` decodes directly into `render.WidgetOptions` (no duplicate struct). |
| Gamma status or series palette hex drift | `docs/design/insights/status-tokens.json` + `ui/packages/insights/src/series-palette.ts` | `TestThemeStatusTokensAndPalettesMatchPublishedDesignTokens` and `TestSeriesPalettesMatchTypeScriptSourceOfTruth` enforce hex-for-hex parity across all 30 light/dark status tokens, 16 default light/dark series slots, 6 named palettes, and 6 density ramps. |
| Series color assignment drift | `ui/packages/insights/src/series-colors.ts` | `TestAssignSeriesColorsMatchesTypeScriptAlgorithm` verifies the Go port of `fnv1a32` + `fmix32` identity hashing, well-known `2xx`/`4xx`/`5xx`/`p50`/`p95`/`p99` role slots, authored `seriesColors` rules, and order independence in `name` mode. |
| Default stroke, corner, gap or axis text drift | `ui/packages/insights/src/chart-kit/defaults.ts` | `TestMarkDefaultsMatchTypeScriptSourceOfTruth` reads `MARKS` and compares it with `internal/insights/render/defaults.go`. Names and figures use the console's Barlow Condensed, embedded from `internal/insights/render/fonts` (SIL Open Font License). |
| Silent empty or broken chart painter | All 36 registered `ChartSpec`s | `TestAll36RegisteredChartsRenderValidNonBlankPNGAndSVG` renders every chart in dark & light PNG + SVG, asserts `State == "ready"`, `DrawnElements >= 2`, **non-uniform rendered pixels inside each widget body**, valid XML SVG, empty/error states, and `NaN`/`Inf`/long-title resilience. |
| Real dashboard regression or out-of-bounds layout | `ui/packages/insights/src/repository-examples/catalog.json` | `TestRepositoryExampleCatalogRendersWithoutPanicsOrOutOfBoundsGeometry` renders every catalog dashboard in PNG & SVG and asserts zero fallback widgets and strict bounding-box containment inside `[0, width] × [0, height]`. |

---

## 2. Change-Type Sync Workflow (How UI & Native Go Stay in Lockstep)

Any change to charts, schemas, styling options, or Gamma visual tokens follows a single repeatable loop: **Zod/UI source → Regenerate published contracts → Update Go validator & native renderer → Run cross-stack conformance + visual review.**

| Change you are making | Files to update in UI / Contracts | Files to sync in Go Native Renderer | Gate that catches drift if missed |
| --- | --- | --- | --- |
| **Add a new chart / plugin (37+)** | 1. Implement `src/plugins/<family>{,-data,-view}.*` and register it.<br>2. Update `src/plugins/plugin-capabilities.ts`, `src/chart-browser/*`, `src/plugin-id-literals.contract.test.ts`.<br>3. Regenerate `widget-plugins.json`, `plugin-capabilities.json`, and `widget-plugin-configs.schema.json`. | 1. Add dedicated painter in `internal/insights/render/` (`charts*.go`).<br>2. Register `ChartSpec` in `registry.go` (`ID`, `DataKind`, `Fidelity`, `SupportedOptions`, `SupportedConfigKeys`, `Paint`).<br>3. Add canonical fixture in `fixtureForChartSpec` (`conformance_test.go`). | `TestRegistryCoversEveryBuiltInWidgetTypeAndPlugin` & `TestAll36RegisteredChartsRenderValidNonBlankPNGAndSVG` |
| **Add / rename a plugin `config.*` key** | 1. Update plugin `configSchema` in `src/plugins/*.tsx`.<br>2. Regenerate `widget-plugin-configs.schema.json` (`npm run schema:generate`).<br>3. Update `internal/insights/contract_parity_test.go` notes if needed. | 1. Read the new key via `cfgString`/`cfgFloat`/`cfgBool` in the plugin's Go painter.<br>2. Update `SupportedConfigKeys` in `registry.go`.<br>3. Exercise the key in `conformance_test.go` / `render_test.go`. | `TestRegistryPluginDataKindsAndConfigKeysMatchPublishedSchema` |
| **Add / rename a `widget.options.*` styling option** | 1. Update `widgetOptionsSchema` in `ui/packages/insights/src/schema.ts`.<br>2. Regenerate `dashboard.schema.json` (`npm run schema:generate`).<br>3. Update `internal/insights/contract_shapes.go` & `widget_style_options.go`. | 1. Add the field (exact schema JSON tag) to `render.WidgetOptions` in `model.go`.<br>2. Honor it in the relevant painter(s) and list it in `ChartSpec.SupportedOptions` (`registry.go`).<br>3. Add enum check in `validate.go` if bounded enum. | `TestWidgetOptionsStructTagsAndRegistryOptionsMatchDashboardSchema` & `internal/insights/TestContractShapesMatchThePublishedDashboardSchema` |
| **Change Gamma status, series, or ramp hex tokens** | 1. Edit `gamma-theme.module.css`, `series-palette.ts`, or `density-palette.ts`.<br>2. Sync `docs/design/insights/status-tokens.json` (`insights-theme.contract.test.tsx`). | 1. Sync matching hexes in `internal/insights/render/theme.go` (`lightTheme`, `darkTheme`, `namedPalettes`, `rampStops`). | `TestThemeStatusTokensAndPalettesMatchPublishedDesignTokens` & `TestSeriesPalettesMatchTypeScriptSourceOfTruth` |
| **Change series color assignment rules** | 1. Edit `ui/packages/insights/src/series-colors.ts` & `docs/design/insights/conformance/colors.json`. | 1. Mirror the exact change in `internal/insights/render/series_colors.go`. | `TestAssignSeriesColorsMatchesTypeScriptAlgorithm` |
| **Update a chart's visual presentation / layout** | 1. Edit React SVG view in `ui/packages/insights/src/`. | 1. Mirror visual refinements in the corresponding Go painter in `internal/insights/render/`.<br>2. Visually inspect rendered 2× PNGs (`PAPRIKA_WRITE_RENDER_SAMPLES=...`). | Visual side-by-side inspection (Native Go 2× PNG vs Chromium UI) |

---

## 3. End-to-End Validation Process (Run Before Pushing)

### Step A — Regenerate Contracts (when schemas, plugins, or capabilities changed)

```sh
cd ui/packages/insights
UPDATE_WIDGET_PLUGINS=1 npx vitest run --project contract src/widget-plugin-list.contract.test.ts
UPDATE_PLUGIN_CAPABILITY_CONFORMANCE=1 npx vitest run --project contract src/plugin-capability-conformance.contract.test.ts
npm run schema:generate
```

### Step B — UI & Plugin Contract Gates

```sh
npm --prefix ui/packages/insights run check:fast          # tsc, eslint, boundary, scripts
npm --prefix ui/packages/insights run test                # unit + contract vitest suites
node --test internal/api/mcp/ui/tests/observe-plugin.test.ts ui/dashboard-probe.test.mjs ui/render-worker.test.mjs
```

### Step C — Go Schema, Native Renderer & MCP Gateway Gates

```sh
go build ./...
CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build ./cmd/...  # verifies zero CGo portability for VKE
go vet ./internal/... ./cmd/...
go test -race ./internal/insights/render/... ./docs/design/insights/... -count=1
go test ./internal/insights/... ./internal/observabilitygateway/... ./cmd -run TestObservabilityDashboardAdmission -count=1
```

### Step D — Visual Inspection of Native Go Renders (when changing chart visuals or themes)

```sh
mkdir -p /tmp/paprika-native-samples
PAPRIKA_WRITE_RENDER_SAMPLES=/tmp/paprika-native-samples go test -v ./internal/insights/render -run "TestRender" -count=1
```

Inspect the generated `dark-2x-desktop.png`, `light-2x-desktop.png`, `styling-showcase-dark-2x.png`, `styling-showcase-light-2x.png`, `extra-viz-2x.png`, `single-chart-2x.png`, `dark-1x-mobile.png`, and `dark-svg.svg` directly to confirm crisp typography, zero clipping, and visual harmony with the live Insights UI.

---

## 4. Fidelity Transparency

Every registered `ChartSpec` declares an explicit `Fidelity` tier reported in `StructuredContent.widgets[].fidelity`:

- **`full`**: Dedicated native painter honoring the chart's layout, series/record semantics, options, and schema config keys (**36 of 36** built-in types, including `geo-heatmap` and `connection-map` over the embedded Natural Earth 1:110m world land outline and all 15 regional viewports).
- **`summary`**: Reserved for structured visual summaries when a future custom/experimental painter intentionally omits full geometry.
- **`fallback`**: Any third-party/custom plugin outside the 36 built-in types.

Native renders ALWAYS report `"source": "native"` and `"visualStatus": "not_run"` — they never claim DOM visual QA passed without running the browser probe.

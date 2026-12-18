# @paprika/insights-ui

The Insights UI: dashboards, the chart browser, the query and dashboard editors, the widget lab, a mock engine, a
standalone dev host and an embeddable read-only viewer. It lives in the Paprika repository under
`ui/packages/insights` as an npm workspace package and is written to stand alone, so it can later move to its own
repository (see "Extraction boundary").

The console imports it from source at build time (`/core` statically, `/app` behind `next/dynamic`). Other products
embed the prebuilt viewer bundle (`dist/embed`) or import `./embed`.

## Run it locally

Needs Node and [Task](https://taskfile.dev). Every view runs on the mock engine; nothing needs the console or a
control plane. Set up once:

```sh
task insights:setup    # npm ci in ui/ (workspace + react-grid-layout patch) and lab/, and Playwright's Chromium
```

| What | From this folder | From the repository root |
| --- | --- | --- |
| Dev host on mock data, http://localhost:4317/ | `task dev` | `task insights:dev` |
| Hosted / container preview, http://0.0.0.0:3000/ | `task dev:hosted` | `task insights:dev:hosted` |
| Smoke-test every dev host view in Chromium | `task dev:check` | `task insights:dev:check` |
| Embed sandbox (hostile host CSS), http://localhost:4318/ | `task build && task embed:sandbox` | `task insights:build && task insights:embed:sandbox` |
| Embed isolation check in Chromium | `task build && task embed:check` | `task insights:build && task insights:embed:check` |
| Widget lab, http://localhost:3000/ | `task lab:dev` | `task insights:lab:dev` |
| Everything: check, lab, build, embed check, dev check | `task verify` | `task insights:verify` |
| Fast inner-loop gate (typecheck, lint, boundary, scripts) | `task check:fast` | `task insights:check:fast` |
| No browser, no server (what `task ci` runs) | `task check` | `task insights:check` |

`dev:check` (`scripts/dev-check.mjs`) starts the dev host on 4317, confirms the LISTEN pid is its own, and opens each
view in a fresh Chromium context: the Workspace dashboard, the dashboard list (it opens a second dashboard from the
library), Explore, Data sources, Examples, Chart Browser, Embed Widget and Integration (the embed in a shadow root).
Each must render mock data with no error-boundary text and no console error. It then switches the scenario to
`incident-outage` and checks the charts change, and it stops the server on exit, also when a check fails. Screenshots
go to `dist/dev-check/`.

## Public API

`package.json` `exports` is the only supported surface. Import from these entries, never from `src/` paths.

| Entry | Contents |
| --- | --- |
| `@paprika/insights-ui` | The package index. |
| `@paprika/insights-ui/core` | Dependency-light host helpers: the `InsightsClient` factory and types, `readEmbedRequest`, the host bridge, snapshot deletion. Safe to import eagerly. |
| `@paprika/insights-ui/app` | `InsightsApp`, the full workspace. Heavy: load it behind a dynamic import (`next/dynamic` with `ssr: false` in the console) so the first view stays within the budget. |
| `@paprika/insights-ui/mock` | `createMockInsightsEngine`, an in-memory `InsightsClient` with seeded data (below). |
| `@paprika/insights-ui/embed` | `InsightsViewer`, `mountInsightsEmbed`, `defineInsightsElement` (`<paprika-insights>`), `INSIGHTS_MFE_MANIFEST`. |
| `@paprika/insights-ui/testing` | Node-loadable helpers and fixtures for tooling (`ui/e2e`, `hack/`, `demo/`). |
| `@paprika/insights-ui/trace` | `TraceWaterfall` and `TraceFetcherProvider` alone, for console pages outside the workspace (the Compute pod detail). |
| `@paprika/insights-ui/charts` | Sampling, gradients, series colours, density ramps, event lookup, time windows and plot coordinates. No React or runtime dependencies. |
| `@paprika/insights-ui/charts/math` | Pure statistical & financial overlay transforms (SMA, EMA, Bollinger bands, z-score, rate of change, drawdown, rolling correlation, percentile rank, rebased index, spread, ratio, `applyOverlayTransform`, `transformPoints`). No React or runtime dependencies. |
| `@paprika/insights-ui/charts/metrics` | Truthful series summaries (`summarizeSeries`), asynchronous as-of `alignSeries`, `niceDomain` ticks, and unit-aware `formatMetricValue`. No React or runtime dependencies. |
| `@paprika/insights-ui/charts/cache` | Bounded LRU + TTL + stale-while-revalidate + in-flight coalescing `createSeriesCache` with hit-rate telemetry. No React or runtime dependencies. |
| `@paprika/insights-ui/charts/react` | SVG event ticks, linked cursors and local chart zoom. |
| `@paprika/insights-ui/charts/studio` | Chart Browser controls, authored looks and seeded random styles. |
| `@paprika/insights-ui/charts/series` | D3 curve factories, `seriesPath`, and `areaPath` for gap-safe observed runs. |
| `@paprika/insights-ui/charts/pie` | Ordered slices, donut geometry, stationary hit targets and optional lift. |
| `@paprika/insights-ui/charts/sparkline` | Stat trend geometry, missing observations, area fill and points. |

Repository folders outside `ui/` reach `./testing` through `hack/insights-ui-testing.mjs`, because only `ui/` has the
workspace symlink in its `node_modules`.

### Charts in another app

Use the entries above directly in the workspace. For a compiled, ready-to-install npm package (ESM `.js` + `.d.ts` + `package.json` + `LICENSE`), run
`npm run build:charts -- /tmp/chart-kit` (pass `--version X.Y.Z --public` for publishing, then `npm pack` inside the directory). For a raw TypeScript source export instead, run
`npm run export:charts -- /tmp/kit` here with a new directory. The result is a private source package.
Copy the Apache 2.0 licence from Paprika with it. Install the directory locally or map the entries you need in your bundler.
Use a bundler that transpiles TypeScript and JSX in this package. The standalone entries support ES2022 with DOM types. The core needs no runtime dependencies. Use React 18 or 19 for `/react`, `/studio`, `/sparkline` and `/pie`.
For `/series`, `/sparkline` and `/pie`, install `d3-shape@^3.2.0` and the matching `@types/d3-shape` for TypeScript.
You can import the core and style controls without installing D3.
`npm run export:charts -- /tmp/kit --check` verifies the sources against this checkout without changing files.

```tsx
import { assignSeriesColors, downsamplePoints } from "@paprika/chart-kit"
import { ChartCursorProvider, EventTicks } from "@paprika/chart-kit/react"
```

A small host can share the Chart Browser controls and supply its own preview, buttons and state. Give the controls CSS classes from the host theme. Pass `preview` to `StylePresets` to replace its palette chips with thumbnails.

```tsx
import { STYLE_LOOKS, StyleActions, StylePresets, createSeededRng, randomSeriesStyle, type ChartLook } from "@paprika/chart-kit/studio"

type Appearance = ChartLook["patch"] | ReturnType<typeof randomSeriesStyle>

export function Looks({ apply, reset }: { apply: (look: Appearance) => void; reset: () => void }) {
  return (
    <>
      <StylePresets looks={STYLE_LOOKS} onSelect={look => apply(look.patch)} />
      <StyleActions
        onRandomise={() => apply(randomSeriesStyle(createSeededRng(Math.floor(Math.random() * 2 ** 32))))}
        onReset={reset}
      />
    </>
  )
}
```

Keep the metric and query outside appearance state. Copy only the patch fields your chart supports when saving. A patch can include settings for several widget types. Use `seriesPath` once per observed run so a line never bridges missing measurements. For a stat trend, pass millisecond timestamps and numeric or null values to `sparklineLayout`. Render `SparklineMarks` inside an SVG with `viewBox="0 0 240 64"`, a unique gradient ID and an accessible title. For a pie, call `pieLayout` with finite nonnegative values, then render a `PieSlice` in a translated group for each arc. Keep selection and accessible legend buttons in the host.

Assign colours before hiding any series. Sample only the path and inspect the original points at the cursor.
Wrap related panels in the same provider, using milliseconds since epoch for cursor timestamps and
ISO dates for event records. Render `EventTicks` inside the plot SVG. Pass an x scale in milliseconds,
the visible range and the top and bottom of the plot. Set the `--gamma-muted` and
`--gamma-status-{info,warning,critical}` CSS colours on the host. The inspector owns hit testing and accessible text.

For a named palette on a custom surface, pass its six-digit hex colour and the surface hex to
`chartMarkColor(colour, surface)`. Use the result for both the mark and its legend. It preserves colours already at 3:1 contrast.

Use `useChartTimeWindow(extent, revision, minimumSpan)` from the React entry to zoom within observations already in memory.
Pass millisecond bounds and a stable revision such as the report ID. Change the revision to reset the window when the
data changes. The hook tracks undo and reset locally. It never issues a query. For a pointer selection, pass the drag endpoints,
plot geometry and current extent to `timeWindowFromPixels` and commit the returned bounds if present.

### Host bridge

A host talks to Insights only through an `InsightsClient` and an `InsightsHostBridge`, given with
`<HostBridgeProvider bridge={...}>` (or the embed's `hostBridge` prop). Each provider is its own instance, so two
embeds on one page keep their own settings.

| Field | Meaning |
| --- | --- |
| `basePath` | The host's Insights route; dashboard links are written under it (the console passes `${NEXT_PUBLIC_BASE_PATH}/dashboard/insights/`). |
| `observabilityPath` | The host's provider-management route. |
| `demoHome` | The public demo's return URL; set, the workspace opens dark and links home. |
| `LinkComponent` | A framework link (for example `next/link`) for host-owned links. Source hosts only: `mountInsightsEmbed` and `<paprika-insights>` ignore it, because the prebuilt bundle has its own React. |
| `onNavigate(href)` | Called for host-owned links and, in the embed, for drilldowns and "Open dashboard". Under `"memory"` routing with no `onNavigate`, links are inert or hidden and drilldowns open in place. |
| `onEvent(event)` | Lifecycle events: `navigate`, `open-application`, `dashboard-change` and others. |
| `routing` | `"url"` (default): the view lives in the address and browser history. `"memory"`: it stays in memory and the address is never written. |
| `initialView` | Under `"memory"`, the view to open with, as a search string (`"?dashboard=ops&range=6h"`). |

## Mock engine

`createMockInsightsEngine(options?)` returns a `MockInsightsEngine`: `engine.client` is an `InsightsClient` backed by
seeded example dashboards, saved queries, providers, revisions (with ETag checks) and a Terraform-managed dashboard.
The same seed and scenario always give the same query results.

```ts
import { createMockInsightsEngine } from "@paprika/insights-ui/mock"

const engine = createMockInsightsEngine({
  initialConfig: { scenario: "incident-outage", seed: 42, latencyMs: 0, jitterMs: 0 },
  storage: null, // or a Storage: the workspace persists across reloads (default: localStorage in a browser)
})
await engine.client.list()
engine.updateConfig({ faultMode: "rate-limit-429" })
engine.subscribe(() => console.log(engine.getConfig(), engine.getTraceLog()))
engine.resetWorkspace()
```

| Config | Values |
| --- | --- |
| `scenario` | `nominal`, `latency-spike` (mid-window p95/p99 surge), `degraded-node` (saturation, availability dips), `incident-outage` (5xx storm, dropped throughput, failing checks), `empty` (no series, traces or records). |
| `faultMode` | `none`, `rate-limit-429`, `partial-failure` (a `faultRate` share of queries fail), `auth-401`, `timeout`. |
| `catalogMode` | `healthy`, `busy`, `forbidden`, `unavailable` (the provider catalog's answer). |
| `seed`, `latencyMs`, `jitterMs` | The PRNG seed and the simulated latency. |
| `includeUnsupportedProvider` | Adds a provider of a type Insights cannot query. |
| `overrides` | Per-query rules: a substring or regex `match`, then `scale` by `factor`, a `constant` value, or an `error`. |

`getTraceLog()` lists every call (operation, provider, query, duration, status). In the dev host, the **Mock Engine**
drawer edits all of this live.

## Dev host

`task dev` serves `dev/` (Vite, port 4317, `strictPort`) on the mock engine. It prints the URL and the LISTEN line from
`lsof`, and refuses to start if the port is taken. Views: **Workspace** (the full `InsightsApp`), **Chart Browser**,
**Embed Widget** (the viewer's single-widget view) and **Integration** (the embed mounted live in a shadow root, with
host snippets). `?view=charts` and `?hostView=embed|integration` open a view directly.

## Embedding the viewer

The embed is a **read-only dashboard viewer**: a saved dashboard with its time range, variables and refresh controls,
one widget of it, or the chart browser. There is no editor, Build with AI, saved-query authoring, history or manage
panel. It renders in an open shadow root, so the host's CSS and the embed's CSS do not reach each other, and its menus,
tooltips and dialogs open inside that root. It **never writes the host's URL or history**: its routing is always
`"memory"`, and drilldowns and links go out through `hostBridge.onNavigate`, so the host decides where they lead.

Props (`InsightsEmbedProps`):

```ts
{
  client: InsightsClient
  hostBridge?: InsightsHostBridge         // routing is forced to "memory"
  theme?: "light" | "dark"                // default "light"; the host page's theme and prefers-color-scheme never change it
} & (
  | { view: "dashboard"; dashboardId: string; initialView?: string }   // initialView: "?vars=…&range=6h"
  | { view: "widget"; dashboardId: string; widgetId: string; initialView?: string }
  | { view: "charts" }
)
```

With the prebuilt bundle (React and all CSS included):

```html
<script type="module" src="/vendor/paprika-insights/element.js"></script>
<paprika-insights id="ops" style="height: 640px"></paprika-insights>
<script type="module">
  const element = document.getElementById("ops")
  element.props = {
    client,                                   // an InsightsClient for your Paprika API
    view: "dashboard",
    dashboardId: "service-overview",
    theme: "light",
    hostBridge: {
      basePath: "/insights/",
      onNavigate: (href) => router.push(href),  // drilldowns and "Open dashboard" arrive here
      onEvent: (event) => console.debug(event), // view changes arrive as "dashboard-change"
    },
  }
</script>
```

Serve the whole `dist/embed` folder: `element.js` loads `chunks/` (the chart browser, the example library) relative to
itself. `props` may be set before or after the element connects; moving the element (remove and re-insert in the same
task) keeps its state, and removing it unmounts React and removes its listeners.

From source, in a bundler: `import { mountInsightsEmbed } from "@paprika/insights-ui/embed"`, then
`const handle = mountInsightsEmbed(element, props)`, `handle.update({ theme: "dark" })`, `handle.unmount()`. `unmount`
finishes in a microtask, so a React host can call it from an effect cleanup. Calling
`defineInsightsElement()` registers `<paprika-insights>`. From source the host compiles the CSS: the bundle registers its
stylesheet with `registerEmbedStyles`, which a source host must call with its own compiled `src/embed/embed.css`.

Styles: `src/embed/embed.css` is Tailwind plus the console's tokens (copied from `ui/src/app/globals.css`, scoped to
`:host` and the embed's containers). It and every CSS module compile into one sheet, `dist/embed/insights-embed.css`,
which each shadow root adopts as a constructable stylesheet (or a `<style>`). The embed's containers reset inherited
properties, so host text settings do not leak in. `@font-face` (Barlow, from `@fontsource`, declared as "Paprika Insights Barlow" and "Paprika Insights Barlow Condensed" so they never clash with a host's own faces) and Tailwind's
`@property` rules only work at document level, so the bundle adds them to `document.head` once
(`<style data-paprika-insights-fonts>`). The version is `INSIGHTS_MFE_MANIFEST.version` and the element's
`data-mfe-version`, both the `package.json` version.

## Tasks

Run as `task <name>` here, or `task insights:<name>` from the repository root.

| Task | Does |
| --- | --- |
| `setup` | `npm ci` in `ui/` (applies the patch) and in `lab/`, then installs Playwright's Chromium. Idempotent. |
| `dev` | The dev host on the mock engine at http://localhost:4317/. |
| `dev:hosted` | The dev host on `0.0.0.0:3000` with `DISABLE_HMR=true` for hosted/container previews. |
| `dev:check` | The Playwright smoke test of every dev host view (`scripts/dev-check.mjs`); starts and stops its own server. |
| `test` | Both vitest projects (`unit`, `contract`). |
| `test:unit` | The unit project only. Needs nothing outside this folder. |
| `test:contract` | The contract project: tests that read repository files (Go schemas, examples, docs). |
| `test:scripts` | Node tests for `scripts/` (the boundary check) and `./testing` loadability. |
| `typecheck` | `tsc --noEmit` over `src/`, `dev/`, `embed-sandbox/` and the configs. |
| `lint` | `eslint .`. |
| `boundary` | The extraction boundary check. |
| `build` | `typecheck`, then the embed bundle into `dist/embed`. |
| `pack` | `build`, then `npm pack` into `dist/paprika-insights-ui-<version>.tgz`. |
| `embed:sandbox` | Builds the sandbox (`embed-sandbox/`: two embeds beside hostile host CSS) and serves it at http://localhost:4318/. Needs `build`. |
| `embed:check` | The Playwright isolation check (`scripts/embed-check.mjs`) against the sandbox; starts and stops its own server. Needs `build`. Screenshots go to `dist/embed-check/`. |
| `lab:dev`, `lab:build`, `lab:test` | The widget lab (`lab/`, its own `package.json`): dev server at http://localhost:3000/, gallery build, tests. |
| `check:fast` | typecheck, lint, boundary and test:scripts (fast inner loop; no Vitest or browser). |
| `check` | `check:fast`, then `test`. No browser, no server. The root `task ci` runs it. |
| `verify` | `check`, then `lab:test`, `lab:build`, `build`, `embed:check` and `dev:check`: the full stand-up-and-test run. |

Servers (`dev` 4317, `embed:sandbox` 4318, `lab:dev` 3000) and the checks that start them (`dev:check`, `embed:check`)
use Vite's `strictPort`, print their URL and LISTEN pid, and
refuse an occupied port. Before testing against one, confirm its pid with `lsof -nP -iTCP:<port> -sTCP:LISTEN`.

`embed:check` asserts that a widget's computed styles are the same with and without the host's stylesheets, that a
host button keeps its own style, that the time-range menu, a chart tooltip and the data dialog open inside the shadow
root, that variables, the time range and a drilldown leave `location.href` and `history.length` unchanged while the
drilldown reaches `onNavigate`, that a light embed stays light on a dark host page, that two embeds navigate under
their own `basePath`, and that `data-mfe-version` is the package version.

## Cutting a version

1. Bump `version` in `package.json` (the bundle, `INSIGHTS_MFE_MANIFEST` and `data-mfe-version` read it at build time).
2. `task pack`: it builds and writes `dist/paprika-insights-ui-<version>.tgz`. `files` limits the tarball to
   `dist/embed`, `src`, `README.md`, the patch and its postinstall script. That postinstall
   (`scripts/apply-patch.mjs`) applies the react-grid-layout patch only when the dependency is installed nested, in the
   package's own `node_modules/react-grid-layout`. A consumer whose package manager hoists `react-grid-layout` to its
   own `node_modules` (npm and pnpm workspaces usually do) gets no patch from it and must apply
   `patches/react-grid-layout+2.3.0.patch` itself, for example with `patch-package --patch-dir
   node_modules/@paprika/insights-ui/patches` in its own postinstall, as `ui/` does. The prebuilt `dist/embed` bundle is
   built from a patched install and carries the patched code, so a host that only serves it needs nothing.
3. Commit the version bump. Choosing a registry and publishing are a separate, later decision; the console keeps
   building from source and picks up the change when it redeploys.

## Contract tests

`*.contract.test.ts(x)` assert agreement with the rest of the repository (Go-served schemas, starter dashboards,
design docs). They are the only code that needs the surrounding repository, and they find it only through
`src/contract-paths.ts` (`repoPath(...)`). The repository root defaults to four folders above `src/`; set
`PAPRIKA_REPO_ROOT` to point at it from elsewhere. Outside the repository, run `npm run test:unit`.

## Extraction boundary

`node scripts/check-boundary.mjs` (`task boundary`) enforces four rules:

- **out**: nothing in `src/`, `dev/`, `embed-sandbox/` or `scripts/` imports a path outside the package, including the
  console's `@/` alias. Contract tests are exempt, through `contract-paths.ts`.
- **in**: nothing else in the repository imports a path inside the package. Importers use the package name and a
  declared entry.
- **next**: package source does not import Next.
- **env**: package source does not read `process.env`, except tests and `src/contract-paths.ts`.

`lab/` is the package's own tooling and may import `src/` internals.

To check extraction for real, copy this folder (without `node_modules`, `lab/node_modules` and `dist`) somewhere else,
run `npm install` there (its postinstall, `scripts/apply-patch.mjs`, applies the react-grid-layout patch when the
package is installed on its own), then `npm run test:unit && npm run typecheck && npm run lint && npm run build`. Only
`test:contract` needs the repository. The widget lab installs separately (`cd lab && npm ci`); its postinstall applies
the patch from `../patches`, so keep `patches/` beside `lab/` when moving the folder. `embed:check` also needs
`npx playwright install chromium`.

## Generated files

- `src/gen/` holds protobuf output from `buf generate --template buf.gen.insights-ui.yaml` (run by
  `make generate-proto`). Do not edit it.
- The example catalog and schema artifacts under `src/repository-examples/` are written by
  `npm run schema:generate`. Do not edit them by hand.

## react-grid-layout patch

`patches/react-grid-layout+2.3.0.patch` forwards `enableUserSelectHack` through the grid's drag and resize
config. `ui/`'s postinstall (`--patch-dir packages/insights/patches`) and the lab's (`--patch-dir ../patches`)
apply it, and installation fails on a mismatch. A standalone copy applies it through its own postinstall. Details and the upgrade rule are in `patches/README.md`.

For bucketed plots, use `bucketEventStarts(events, starts, { from, to, step })`. Times are milliseconds, `from` is inclusive and `to` is exclusive. The returned map uses original bucket indices and preserves event types. Use `EventTicks` with an optional `color(event)` to apply product colors.

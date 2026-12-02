# Insights charts: look, effects and new families

Date: 2026-12-02. Status: awaiting owner approval.

This design extends `2026-11-30-insights-engine-uplift-design.md` (the "uplift spec"). Tracks 2 (motion and loading) and 3 (chart kit and new families) of that spec stand as written unless this document changes them. Where the two disagree, this one wins.

## Intent

The owner studied Bklit UI (bklit.com) and wants Insights charts to look as good, to offer the chart types Bklit has and we lack, and to be configurable so a chart can be made to look the same. On 2026-12-02 the owner decided:

- The look uplift, the new chart types and the motion work go ahead together as one project.
- Effects such as glow, springs and animated data changes are no longer banned. They must be easy to switch off globally, per dashboard and per chart.

## Goals

1. A better default look on every existing chart, judged by before and after screenshots.
2. Every Bklit look that suits operational data is reachable through documented options, with one named preset that applies the whole set.
3. One effects model with three levels of control: viewer (global), dashboard, widget.
4. The ten families in the uplift spec's §3c, plus the additions in "Families" below.
5. Dashboards written before this change render with no document edits and no validation errors.

## Non-goals

- WebGL particle lines, 3D depth bars and choropleth maps. The existing hex and connection maps stay as they are.
- A Bklit dependency. We keep `@tanstack/charts` and `d3-shape`; Bklit is a visual reference only.
- A protobuf model for the dashboard document. The Zod schema in `schema.ts` stays the source of truth, with the generated JSON Schema and the Go mirror.
- Track 4 (sketch authoring) of the uplift spec.

## Anti-goals

- An effect that makes a value harder to read: glow that thickens a line across neighbouring series, a pattern that hides a threshold band, a fade that hides the newest sample.
- An effect a viewer cannot turn off, or one that ignores the operating system's reduced-motion setting.
- Interpolated values presented as readings. A tween may move geometry; a tooltip, a legend reading and a stat's accessible value always show a real sample.
- Captures that differ run to run. The render worker and the visual matrix always render with effects off.
- Growth of the first-view bundle beyond the uplift spec's size budget.

## Constraints

- `DESIGN.md` currently forbids glow, blur, overshoot and re-animation on refresh (lines 132 and 134) and limits glow to "a modest plot-local glow" (lines 94-96). This project rewrites those lines to describe the effects model instead.
- The document is validated in three places that must change together: `ui/src/features/insights/schema.ts`, the generated `docs/design/insights/dashboard.schema.json`, and the Go mirror (`internal/insights/contract_shapes.go` for option keys, `checks.go:43` `dashboardOptionalFields` and the validator table at `schema_extensions.go:29` for the new top-level `appearance` key, plus the lint rules).
- Dashboards as code (YAML, JSON, TypeScript SDK, Terraform) wrap the same document, so each adapter must accept the new fields. Terraform already passes `options` and unknown top-level keys through. The TypeScript SDK types are generated from `dashboard.schema.json` and are regenerated in the pull request that changes the schema.
- The observation tooltip, cursor sharing and pin rules in `docs/design/insights/UX-CONTRACT.md` do not change. The tooltip panel keeps moving immediately, with no transition (`tooltip-motion.test.ts`).
- The Insights CSS budget (44,900 bytes gzip, 40,799 used) is not raised. Palettes other than the default are TypeScript data applied as custom properties on the Insights scope, not extra CSS blocks.
- Every displayed number honours the widget's decimals setting, including numbers that tween.
- New UI is checked at 1512, 1024, 768 and 390 px, in light and dark, and in narrow tiles.

## Approaches

1. Look and options first, families later. Fastest visible result, but the look would be built on renderers that Track 2 then replaces.
2. Families first. Closes the type gap, but existing charts keep their look for longest.
3. Everything as one project (chosen by the owner). One design, one effects model that every renderer and family shares from the start, delivered as a sequence of pull requests.

Within approach 3, the effects model had two candidate shapes:

- A single level per scope (`off`, `subtle`, `full`). Simple, but it cannot express "glow on, motion off".
- A level plus named switches (chosen). The level sets every switch; any switch can then be set on its own. Authors who want one knob use the level.

## Design

### 1. Effects model

An effect is decoration or motion that carries no data. Eight named effects:

| Effect | What it does | Default |
|---|---|---|
| `entrance` | Marks draw in once when a widget first shows | on |
| `transitions` | Geometry tweens when data changes; time series roll | on |
| `cursor` | The crosshair line, its dot and the axis pills follow the pointer with a spring. The tooltip panel does not. | on |
| `hoverDim` | Hovering a series or legend entry dims the others | on |
| `gradient` | Area and bar fills use a vertical gradient that reaches zero at the baseline. This is today's area fill. Off, a fill is flat at `fillOpacity`. | on |
| `fade` | The edge fade and the bottom fade of section 2 (`fadeEdges`, `fadeBottom`) | on |
| `glow` | Soft halo behind lines, arcs, markers and the crosshair dot | off |
| `shimmer` | Light sweep across loading placeholders | on |

Levels: `off` sets all eight off. `subtle` is the table above. `full` sets all eight on.

The four motion effects are `entrance`, `transitions`, `cursor` and `shimmer`. The other four are static decoration: they draw the same on every render.

**Document shape.** One schema, `effectsSchema`, used at two places:

```ts
effects?: {
  level?: "off" | "subtle" | "full"
  entrance?: boolean; transitions?: boolean; cursor?: boolean; hoverDim?: boolean
  gradient?: boolean; fade?: boolean; glow?: boolean; shimmer?: boolean
}
```

- Dashboard: a new optional `appearance` object on `dashboardSchema`, holding `effects`, `palette` and `look` (sections 2 and 3).
- Widget: `options.effects`.

**Viewer (global) control.** A browser preference beside theme and density: "Chart effects: Follow dashboard, Subtle, Off". It is stored in `localStorage` like `paprika-insights-theme` and is never saved in a document. A deployment can set the starting value for browsers with no stored choice through a build variable, as the public demo does for theme.

**Resolution.** For each effect:

1. Start from the level `subtle`, then the effects level of the dashboard's `appearance.look` preset, if it names one.
2. Apply the dashboard's `appearance.effects`: its level, then its switches.
3. Apply the widget's `options.effects` the same way.
4. Apply the viewer cap. `Off` forces every effect off. `Subtle` forces off every effect that `subtle` has off (today, `glow`). `Follow dashboard` changes nothing.
5. Apply hard stops. The OS reduced-motion setting, a `data-motion="reduced"` scope, the render worker and the visual matrix force the four motion effects off. They leave static decoration alone, so a capture is repeatable and still shows glow, gradient and fade for visual checks.

A viewer's choice can only remove effects, so an author cannot override a viewer who turned them off. One function, `resolveEffects(dashboard, widget, viewer, environment)` in `chart-kit/`, is the only place that decides; renderers receive the resolved set and never read the preference or media query themselves. It replaces the decision the uplift spec gave to `chart-motion.ts` in §2a. That module, which does not exist yet and is created in Track 2, keeps the durations and easings.

**Motion values.** Springs are allowed. Defaults are critically damped (no overshoot). `full` permits a small overshoot on bars, arcs and gauge needles only; a time series never overshoots, because overshoot would draw values that were not measured.

**Editor.** There is no dashboard settings panel today. A new "Appearance" popover opens from the dashboard toolbar in edit mode (effects level, switches under "Customise", palette, look), and the source editor accepts the same fields. The widget Style tab gains an "Effects" block showing the inherited value for each switch and a per-switch override. A switch a renderer does not implement is not shown, following the existing rule that guided settings expose only what a renderer implements.

### 2. Look options

New keys on `widgetOptionsSchema`. Every key is optional and its absence keeps today's rendering unless "Default look" below says otherwise.

| Key | Values | Applies to |
|---|---|---|
| `display` | adds `"bar"` | time series |
| `markers` | `"none" \| "all" \| "last"`; ring markers | time series, records-line |
| `dashedTail` | boolean; marks a newest bucket that is still incomplete: a short-dash segment ending in a hollow point for a line, a hatched bar for bars. It applies only when the result carries `grid`. The dash must read differently from the previous-period line, which is already dashed. | time series (line, area and bar display), `records-bar` on a time axis |
| `fadeEdges` | 0–40, per cent of plot width. The left edge fades the fill and the line. The right edge fades the fill only, never the line, the newest sample or the live point. | time series, sparkline |
| `fadeBottom` | 0–100, per cent of plot height | time series (area) |
| `strokeGradient` | boolean; line colour ramps along x from a lighter tint | time series |
| `backdrop` | `"none" \| "dots" \| "grid" \| "wash"` | time series, bar |
| `fillPattern` | `"none" \| "diagonal" \| "dots" \| "grid"` | area, bar, pie, heatmap cells |
| `gridStyle` | `"solid" \| "dashed"` | time series, bar |
| `barRadius` | 0–16 px | bar, time series bars |
| `barCap` | `"square" \| "round"` | bar |
| `barGap` | 0–0.8, fraction of the band | bar |
| `barShape` | `"bar" \| "lollipop" \| "squares"` | bar |
| `legendPosition` | `"bottom" \| "right" \| "top"` | built-ins with a legend |
| `datePill` | boolean; the crosshair's time shown as a pill on the x-axis | time series |
| `valuePill` | boolean; the crosshair's value shown as a pill on the y-axis | time series |
| `logScale` | boolean | time series (uplift spec §3d) |
| `trendLine` | boolean | time series (uplift spec §3d) |

`gradient`, `fade` and `glow` in the effects model gate the matching look options: `fadeEdges: 15` with `fade` off draws no fade. Look keys live in `options` for built-ins and plugins alike; plugin `config` gains no look keys. Pie, gauge and the stat sparkline read the keys that apply to their marks. Two plugins already have `config.legendPosition` (`stacked-timeseries`, `directional-traffic`): it stays valid and wins over `options.legendPosition` when both are set.

**Dashboard defaults.** `appearance.look` is a stored preset name, resolved when the board renders and applied to every widget before its own options. A board with no `look` gets `standard`. In the widget Style tab the same presets work as presets do today: choosing one writes its keys, and its effects level as `options.effects.level`, into the widget. `appearance.palette` picks the series palette for the board.

**Presets** (extend `style-presets.ts`; each is a set of the keys above plus an effects level):

- `standard`: the new default look.
- `classic`: today's look, frozen. A board that must not change sets this.
- `vivid`: the closest match to Bklit. Monotone curves, 2.5 px lines, 15% edge fade, dashed grid, round bar caps, date pill, ring marker on the last point, effects level `full`.
- `quiet`: no gradient, no fade, solid hairline grid, effects level `off`. For wallboards and dense boards.

**Palettes.** Named sets of eight series colours with light, dark and compact-dark values: the current palette as `standard`, plus `ocean`, `sunset`, `grove` and `vivid`. Each must pass the contrast and colour-distance tests in `insights-theme.test.tsx`; a monochrome palette cannot, so there is none. Status colours never change with the palette. Series roles (2xx, 5xx, p99 and the rest) always take the `standard` palette's role colours, whichever palette the board uses.

**Default look.** Settled in the look study (section 5), starting from: horizontal hairline grid; today's area gradient; 6% edge fade; a dashed tail on an incomplete bucket; hover dimming; value pill at the crosshair; bar radius 3 as today. Line width, curve and palette do not change by default, because existing boards were tuned against them on 2026-11-30.

### 3. Motion and loading

The uplift spec's Track 2 (§2a–2f), with these changes:

- §2a's "is motion allowed" decision moves to `resolveEffects`.
- §2c entrance runs only when `entrance` is on; §2d only when `transitions` is on; the crosshair spring only when `cursor` is on; the §2e sweep only when `shimmer` is on. With an effect off the chart shows the end state at once.
- `DESIGN.md`'s rule that refreshes never re-animate is replaced by §2d's rules. The rule that a time series never morphs between unrelated paths stays.

### 4. Families

The uplift spec's Track 3 (§3a–3d), all ten families: `combo`, `scatter`, `funnel`, `sankey`, `radar`, `radial-bars`, `sunburst`, `candlestick`, `distribution`, `waterfall`. Additions from the Bklit study:

- `threshold-gauge` gains `display: "notch"` (a dial of ticks) and an optional needle.
- `pie` gains `display: "ticks"` (a ring of radial ticks), `padAngle` and `cornerRadius`.
- `radial-bars` covers Bklit's ring chart (concentric progress rings with a legend) and radial clock: values grouped by hour of day across the whole window, on a 24-hour circle.
- The stat sparkline gains `sparklineDisplay: "line" | "area" | "bar"`.
- `combo` includes a profit and loss mode: a line coloured by sign around a zero baseline.
- Bklit's live line is the rolling mode of §2d, not a new family.

Every family honours the effects model and the look keys that apply to its marks, and declares which ones in its widget definition so the editor and the lint know.

### 5. Look study and review

Before any product default changes, a Widget Lab page shows, for time series, bars, stat, pie and gauge: today's look, the new `standard`, `vivid` and `quiet`, each effects level, and every loading state. It is rendered in light and dark at 1512, 1024, 768 and 390 px. This is the uplift spec's §2f, widened to cover look options and effects.

There are two owner reviews, each with before and after screenshots:

1. Static look, at the end of pull request 1: the presets, palettes, look options and static effects. Until this review, a board with no `look` renders as `classic`. The default becomes `standard`, as amended by the review, in the same pull request.
2. Motion, at the end of pull request 2: entrance, data changes, cursor spring, hover dimming and loading states. Until this review these effects run only in the lab page; they become defaults in the same pull request.

### 6. Styling and components that fit themselves

Owner decision, 2026-12-02, after a stat card's sparkline outgrew its tile on a wide monitor (pull request #406): Insights should style with Tailwind and its components should size themselves.

**Styling.** Everything this project adds is styled with Tailwind utilities, not new CSS modules: the chart kit, the new families, the look study page, the Appearance popover and the viewer preference. Gamma tokens are exposed as Tailwind theme colours and spacing in `globals.css` (`@theme inline`), so a utility such as `text-gamma-muted` reads the same custom property the modules read today. Values that come from data or from a resolved look (series colour, measured size, an effect switch) are inline custom properties or SVG attributes. An existing CSS module moves to Tailwind when this project rewrites its component, and its rules are deleted in the same change; the other modules stay. The Widget Lab loads the same Tailwind entry, so a shared renderer looks the same there as in the product.

**The fit contract.** Every chart and stat drawn through the chart kit follows four rules:

1. It measures its own box (`usePlotSize`) and draws in the pixels it measured. No mark is sized by a CSS percentage against a track that content can size, and no SVG relies on its `viewBox` ratio for its height.
2. It picks a layout tier from the measured box, not from the viewport: for example a stat is `stacked`, `side` or `value-only`; a chart drops its legend, then its axis labels, then its axes as the box shrinks. The tier is a pure function of width, height and content, with unit tests.
3. Its body never scrolls. Chart and stat bodies are `overflow: hidden`; what does not fit a tier is dropped by the tier rule, and the exact value stays reachable in the tooltip or the expanded view. Tables, logs, lists and text keep their scrolling.
4. It never draws outside its tile.

**The fit suite.** One browser suite renders every widget kind and every built-in plugin in a grid of tile sizes (1 to 12 columns, 1 to 6 rows) at 390, 768, 1024, 1512, 2560 and 3840 px, in light and dark, and asserts rules 3 and 4 on each: no scroll in either axis, every mark and reading inside the body, and the primary reading at least partly visible. A new family joins the suite by being registered; a family that is not in it fails a manifest test. `render_dashboard` gains a 2560 px capture and runs the same two assertions on the saved dashboard.

**Existing components.** The stat card moves to the fit contract and Tailwind in pull request 1, replacing `stat-sparkline.module.css` and the stat rules in `charts.module.css`. The time series and bar renderers move in pull request 2, when the chart host arrives. Each hand-drawn plugin moves when its pull request touches it; until then the fit suite lists its known failures by name, and the list may only shrink.

### 7. Delivery

One project, five pull requests, each passing `task ci` on its own:

1. Effects model and look options: the Tailwind theme tokens, the fit contract, the fit suite and the stat card on both; schema, Go mirror, generated artefacts, `resolveEffects`, viewer preference, editor controls, presets, palettes, and the options on the existing renderers that need no new chart host. Includes the look study page and the regenerated TypeScript SDK types. Ends with owner review 1.
2. Motion and loading (Track 2): chart host, motion renderer, entrance, data changes, loading states. Ends with owner review 2.
3. Chart kit and wave 1 families (`combo`, `scatter`, `funnel`, `sankey`, `radar`, `radial-bars`).
4. Wave 2 families, the gauge and pie additions, and pie and gauge on polar marks.
5. Examples and documentation: example library entries and chart browser notes for every new family and preset, `DESIGN.md`, `UX-CONTRACT.md`, the dashboard design skill, MCP guidance text, and the dashboards-as-code adapters.

Each pull request that changes rendering carries before and after screenshots. Deploys stay with the owner.

## Verification

- Unit: `resolveEffects` over every combination of level, switch, viewer cap and hard stop; schema round trips; an old document parses unchanged, and with `appearance.look: "classic"` it renders the same DOM probe as before this project.
- Contract: `npm run schema:generate`, the Go conformance fixtures and lint rules agree on every new key and range.
- Browser: one e2e suite per effect proving it is present when on and absent when off, at each of the three scopes; the visual matrix baseline changes only where a default changed, and is merged by the Linux runner, never with `--update` on macOS.
- Fit: the fit suite of section 6 passes with a known-failure list that only shrinks.
- Size: the first-view bundle stays within the uplift spec's budget; the motion renderer and each family load as separate chunks.

## Calls made by the author (not owner decisions)

- Viewer control is a browser preference, not a server setting, matching theme and density.
- A viewer can only remove effects.
- Captures (render worker, visual matrix) switch off motion only, so they still show static decoration.
- Today's area gradient belongs to the `gradient` effect; switching it off gives a flat fill.
- No `natural` curve: it draws values between samples that were never measured and it stops a live series from rolling.
- The cursor spring moves the crosshair and axis pills, never the tooltip panel.
- Look keys live in `options`, not in plugin `config`.
- Series roles keep one set of colours across palettes; no monochrome palette.
- A `classic` preset freezes today's look.
- The dashboard Appearance controls are a toolbar popover in edit mode.
- Two owner reviews, one for the static look and one for motion.
- `glow` is off by default and on in `vivid` and at level `full`.
- Time series never overshoot, at any level.
- Preset and palette names; none is named after Bklit.
- WebGL particles, 3D bars and choropleth are out of scope.
- Line width, curve and palette defaults do not change.
- Five pull requests in the order above.
- Tailwind arrives with new and rewritten components, not as one rewrite of all 62 modules.
- A chart or stat body never scrolls; what does not fit is dropped by tier.
- The fit suite's sizes and widths, and the 2560 px capture in `render_dashboard`.

## Left to the builder

- Exact gradient stops, fade curves, glow radius and spring constants, within the look study's outcome.
- Whether a look key on a hand-drawn plugin is implemented in the plugin or by moving the plugin onto the chart kit.
- File layout inside `chart-kit/`.
- Palette hex values, subject to the contrast tests.

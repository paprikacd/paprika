import { useEffect, useId, useRef, type ReactNode, type Ref } from "react";
import { StylePresetChoices } from "./chart-appearance-presets";
import { ArrowRight, Plus, Trash2 } from "lucide-react";
import type { Widget, QueryResult, WidgetOptions } from "./schema";
import { capabilitiesOf, getWidgetDefinition, optionSectionsFor, supportsThresholds, type StyleSectionId } from "./widget-registry";
import { SeriesColorEditor } from "./plugins/series-color-editor";
import { GammaSwitch } from "./gamma/switch";
import { GammaButton } from "./gamma/button";
import { TraceIconConfigEditor } from "./trace-icon-config-editor";
import { GammaInput } from "./gamma/input";
import { GammaSelect } from "./gamma/select";
import { contrastRatio, DEFAULT_WIDGET_BACKGROUND, DEFAULT_WIDGET_TEXT, widgetTextColor } from "./appearance";
import { DEFAULT_HEATMAP_THRESHOLDS } from "./chart-renderers";
import { thresholdHex, type StatusTheme } from "./status";
import { ThresholdListEditor } from "./threshold-list-editor";
import { ThresholdPresetChoices } from "./threshold-preset-choices";
import { useInsightsTheme } from "./insights-theme";
import { seriesHex, type SeriesTheme } from "./series-palette";
import { widgetColorSeriesIndex, widgetSeriesColors, type SeriesColorRule } from "./series-colors";
import { MAP_REGION_OPTIONS, type MapRegionId } from "./map-regions";
import { supportsTooltipSettings, tooltipPresentation } from "./widget-editor-tooltips";
import "./lazy-style-boundary.css?editor";
import styles from "./editor.module.css";

const THEME_BLOCKS: readonly StatusTheme[] = ["light", "dark"];

/** Labelled horizontal rules on a time series. Each value joins the y range, so no rule is clipped. */
function ReferenceLinesEditor({ options, onChange }: {
  options: WidgetOptions;
  onChange: (options: Partial<WidgetOptions>) => void;
}) {
  const lines = options.referenceLines ?? [];
  const replace = (index: number, patch: Partial<NonNullable<WidgetOptions["referenceLines"]>[number]>) =>
    onChange({ referenceLines: lines.map((line, position) => (position === index ? { ...line, ...patch } : line)) });
  return <fieldset className={styles.thresholds}>
    <legend>Reference lines</legend>
    <p className={styles.hint}>Up to eight horizontal rules with an optional label. Explicit axis bounds can still hide a rule outside them.</p>
    {lines.map((line, index) => <div className={styles.threshold} key={index}>
      <label className={styles.field}>Value
        <GammaInput type="number" step="any" aria-label={`Reference line ${index + 1} value`} value={line.value}
          onChange={(event) => { if (event.target.value !== "" && Number.isFinite(Number(event.target.value))) replace(index, { value: Number(event.target.value) }); }} />
      </label>
      <label className={styles.field}>Label
        <GammaInput aria-label={`Reference line ${index + 1} label`} value={line.label ?? ""} maxLength={80} placeholder="Value only"
          onChange={(event) => replace(index, { label: event.target.value || undefined })} />
      </label>
      <label className={styles.field}>Colour
        <GammaInput type="color" aria-label={`Reference line ${index + 1} colour`} value={line.color ?? "#c08a2b"}
          onChange={(event) => replace(index, { color: event.target.value })} />
      </label>
      <GammaButton type="button" variant="quiet" size="sm" aria-label={`Remove reference line ${index + 1}`}
        onClick={() => onChange({ referenceLines: lines.filter((_, position) => position !== index) })}>
        <Trash2 size={14} aria-hidden="true" /> Remove
      </GammaButton>
    </div>)}
    <GammaButton type="button" variant="secondary" disabled={lines.length >= 8}
      onClick={() => onChange({ referenceLines: [...lines, { value: 0 }] })}>
      <Plus size={14} aria-hidden="true" /> Add reference line
    </GammaButton>
  </fieldset>;
}

/**
 * What the widget draws without its own colour: "series" when its series take identity colours, "chart2" when it draws
 * the second slot, and "none" when no palette slot applies (record tables, connection maps and other plugins that
 * colour cells or nodes by their own rules).
 */
function paletteDrawing(widget: Widget): "series" | "chart2" | "none" {
  if (widget.type === "stat" || widget.type === "timeseries" || widget.type === "bar") return "series";
  return capabilitiesOf(widget).colorFallback ?? "none";
}

/** Rich metrics reads its colour rules from its plugin configuration, and the other series widgets from their options. */
function pluginSeriesRules(widget: Widget): SeriesColorRule[] | undefined {
  const config = widget.config as { seriesColors?: unknown } | undefined;
  return widget.type === "plugin" && Array.isArray(config?.seriesColors) ? (config.seriesColors as SeriesColorRule[]) : undefined;
}

/**
 * The colour the widget draws without an authored colour, in one appearance, or undefined when no palette slot applies.
 * Series charts show the series the widget colour would replace; stat sparklines and series plugins use the same rule.
 */
function paletteSwatch(widget: Widget, result: QueryResult | undefined, theme: SeriesTheme): string | undefined {
  const drawing = paletteDrawing(widget);
  if (drawing === "none") return undefined;
  if (drawing === "chart2") return seriesHex(1, theme);
  const series = result?.series ?? [];
  const index = widgetColorSeriesIndex(series, widget.options?.seriesColorMode);
  const choice = index >= 0 ? widgetSeriesColors(series, { options: widget.options }, pluginSeriesRules(widget))[index] : undefined;
  if (choice?.slot !== undefined) return seriesHex(choice.slot, theme);
  return choice?.color ?? seriesHex(0, theme);
}

export function StyleEditor({
  widget,
  onChange,
  onConfigureTooltips,
  result,
}: {
  widget: Widget;
  onChange: (widget: Widget) => void;
  onConfigureTooltips: () => void;
  result?: QueryResult;
}) {
  // The swatch shows the appearance the author is viewing.
  const { resolvedTheme } = useInsightsTheme();
  const options = widget.options ?? {};
  const update = (patch: Partial<WidgetOptions>) =>
    onChange({ ...widget, options: { ...options, ...patch } });
  const presets = getWidgetDefinition(widget)?.stylePresets ?? [];
  // Turning on the value bar does not invent bounds. Focus the minimum field
  // once it renders; the existing draft alert explains what is missing.
  const barHintId = useId();
  const barMinimumRef = useRef<HTMLInputElement>(null);
  const barMaximumRef = useRef<HTMLInputElement>(null);
  const focusBarBound = useRef<"min" | "max" | null>(null);
  useEffect(() => {
    const target = focusBarBound.current;
    if (!target) return;
    focusBarBound.current = null;
    (target === "min" ? barMinimumRef : barMaximumRef).current?.focus();
  });
  const numeric = (
    label: string,
    field: "min" | "max" | "decimals" | "lineWidth" | "fillOpacity" | "staleAfterSeconds" | "plotInsetLeft" | "plotInsetRight" | "tooltipOffset" | "tooltipMaxWidth" | "tooltipMaxHeight",
    min?: number,
    max?: number,
    step: number | "any" = 1,
  ) => (
    <label className={styles.field}>
      {label}
      <GammaInput
        type="number"
        value={options[field] ?? ""}
        placeholder="Auto"
        min={min}
        max={max}
        step={step}
        onChange={(event) =>
          update({
            [field]:
              event.target.value === ""
                ? undefined
                : Number(event.target.value),
          })
        }
      />
    </label>
  );
  // A value bar has no default scale. A missing bound stays empty, says what is
  // missing next to the input, and is wired to it for assistive technology.
  const barBound = (label: string, field: "min" | "max", inputRef: Ref<HTMLInputElement>) => {
    const missing = options[field] === undefined;
    const hintId = `${barHintId}-${field}`;
    return (
      <div className={styles.boundField}>
        <label className={styles.field}>
          {label}
          <GammaInput
            ref={inputRef}
            type="number"
            value={options[field] ?? ""}
            placeholder="Required"
            step="any"
            required={missing}
            aria-invalid={missing || undefined}
            aria-describedby={missing ? hintId : undefined}
            onChange={(event) =>
              update({
                [field]: event.target.value === "" ? undefined : Number(event.target.value),
              })
            }
          />
        </label>
        {missing && (
          <small id={hintId} className={styles.boundHint}>
            {field === "min" ? "Enter the minimum for the bar." : "Enter the maximum for the bar."}
          </small>
        )}
      </div>
    );
  };
  const chart = widget.type === "timeseries" || widget.type === "bar";
  const bounded = capabilitiesOf(widget).bounds === true;
  const pluginControls = getWidgetDefinition(widget)?.styleControls ?? [];
  const hasStyleControl = (control: (typeof pluginControls)[number]) =>
    widget.type !== "plugin" || pluginControls.includes(control);
  const foreground = widgetTextColor(options) ?? DEFAULT_WIDGET_TEXT;
  const background = options.background ?? DEFAULT_WIDGET_BACKGROUND;
  const textContrast = contrastRatio(foreground, background);
  const heatmapTextVisible =
    widget.type === "heatmap" &&
    (options.showLabels !== false || options.showValues !== false);
  const lowContrastCells =
    heatmapTextVisible &&
    options.textColor &&
    (options.thresholds?.length
      ? options.thresholds
      : DEFAULT_HEATMAP_THRESHOLDS
    ).some((threshold) =>
      // A status resolves to a different mark in each appearance, so every block is checked, not only the active one.
      THEME_BLOCKS.some((theme) => {
        const hex = thresholdHex(threshold, theme);
        return hex !== undefined && contrastRatio(options.textColor!, hex) < 4.5;
      }),
    );
  // The swatch shows the colour the chart actually draws, in this appearance, unless the author chose a colour.
  const palette = paletteDrawing(widget);
  const paletteColor = paletteSwatch(widget, result, resolvedTheme === "dark" ? "dark" : "light");
  const seriesCount = result?.series?.length ?? 0;
  // A chosen colour draws only on a single-series widget, or on any widget in index mode (where it applies to position 0).
  const colourApplies = widget.options?.seriesColorMode === "index" || palette !== "series" || seriesCount <= 1;
  const customColor = widget.color !== undefined && colourApplies;
  const seriesModeRow = palette === "series" && widget.type !== "stat";
  // Each section keeps the controls it had in the flat stack, moved unchanged. The renderer's optionSections order
  // decides which sections show and in what order; the visible predicate is the one each control already had.
  const styleId = useId();
  const blocks: Record<StyleSectionId, { title: string; visible: boolean; content: ReactNode }> = {
    highlight: {
      title: "Highlight",
      visible: supportsThresholds(widget),
      content: <fieldset className={styles.thresholds}>
        <legend>Value thresholds</legend>
        <p className={styles.hint}>
          {widget.type === "timeseries" ? "List values in ascending order. Thresholds appear as horizontal guides; explicit axis bounds can hide guides outside the range." : "List values in ascending order. A value uses the highest threshold it reaches. Below the first threshold, its status or colour still applies."}
          {(widget.type === "heatmap" || capabilitiesOf(widget).defaultStatusThresholds === true) &&
            " Without custom thresholds, heatmaps are critical below 1 and ok from 1."}
        </p>
        <ThresholdPresetChoices
          unit={widget.unit}
          thresholds={options.thresholds ?? []}
          onChoose={(thresholds) => update({ thresholds })}
        />
        <ThresholdListEditor
          thresholds={options.thresholds ?? []}
          onChange={(thresholds) => update({ thresholds })}
        />
      </fieldset>,
    },
    value: {
      title: "Value",
      visible: hasStyleControl("unit") || hasStyleControl("decimals") || widget.type === "stat" || widget.type === "timeseries" || widget.type === "traces",
      content: <>
        {(hasStyleControl("unit") || hasStyleControl("decimals")) && (
          <div className={styles.row}>
            {widget.type !== "traces" && hasStyleControl("unit") && (
              <label className={styles.field}>
                Unit
                <GammaInput
                  value={widget.unit}
                  maxLength={24}
                  placeholder="ms, %, req/s"
                  onChange={(event) =>
                    onChange({ ...widget, unit: event.target.value })
                  }
                />
              </label>
            )}
            {hasStyleControl("decimals") && numeric("Decimal places", "decimals", 0, 8)}
          </div>
        )}
        {hasStyleControl("decimals") && (
          <p className={styles.hint}>
            Use 0–8 decimal places, or leave blank for automatic precision.
          </p>
        )}
        {(widget.type === "stat" || widget.type === "timeseries") && <>
          {numeric(widget.type === "stat" ? "Warn when last valid sample is older than (seconds)" : "Hatch after latest sample when older than (seconds)", "staleAfterSeconds", 1, 2678400)}
          <p className={styles.hint}>{widget.type === "stat" ? "Optional. Compared with the end of the selected time range; this describes returned samples, not the source’s scrape health." : "Time series: hatch the time after the latest sample when it is older than this before the range end. Leave blank to use two expected sample intervals."}</p>
        </>}
        {widget.type === "traces" && (
          <p className={styles.hint}>
            Trace duration is displayed in milliseconds.
          </p>
        )}
      </>,
    },
    color: {
      title: "Color",
      visible: true,
      content: <>
        {(["timeseries", "bar", "stat"].includes(widget.type) || pluginControls.includes("color")) && (
          <div className={styles.row}>
            <label className={styles.field}>
              Series color
              <GammaInput
                type="color"
                value={widget.color ?? paletteColor ?? "#000000"}
                onChange={(event) =>
                  onChange({ ...widget, color: event.target.value })
                }
              />
            </label>
            {palette !== "none" && (
              <div role="group" aria-label="Series color source" className={styles.row}>
                <GammaButton
                  type="button"
                  variant="secondary"
                  aria-pressed={!customColor}
                  onClick={() => onChange({ ...widget, color: undefined })}
                >
                  Palette
                </GammaButton>
                <GammaButton
                  type="button"
                  variant="secondary"
                  aria-pressed={customColor}
                  disabled={!seriesCount && palette === "series"}
                  onClick={() => onChange({ ...widget, color: widget.color ?? paletteColor })}
                >
                  Custom
                </GammaButton>
              </div>
            )}
            {palette === "none" && <p className={styles.hint}>No palette colour applies to this widget. Choose a colour to set one.</p>}
            {palette === "series" && !seriesCount && (
              <p className={styles.hint}>Palette shows the colour the first series draws. Custom becomes available once data loads.</p>
            )}
            {palette === "series" && seriesCount > 1 && widget.options?.seriesColorMode !== "index" && widget.color !== undefined && (
              <p className={styles.hint}>A chosen colour applies only when this widget draws one series. These series keep their identity colours.</p>
            )}
          </div>
        )}
        {seriesModeRow && (
          <div role="group" aria-label="Series color by" className={styles.row}>
            <GammaButton
              type="button"
              variant="secondary"
              aria-pressed={options.seriesColorMode !== "index"}
              onClick={() => update({ seriesColorMode: undefined })}
            >
              By name
            </GammaButton>
            <GammaButton
              type="button"
              variant="secondary"
              aria-pressed={options.seriesColorMode === "index"}
              onClick={() => update({ seriesColorMode: "index" })}
            >
              By position
            </GammaButton>
            <p className={styles.hint}>By name keeps a series’ colour across widgets and refreshes. By position follows result order.</p>
          </div>
        )}
        <div className={styles.row}>
          <label className={styles.field}>
            Background
            <GammaInput
              type="color"
              value={background}
              onChange={(event) => update({ background: event.target.value })}
            />
          </label>
          <label className={styles.field}>
            Text color
            <GammaInput
              type="color"
              value={foreground}
              onChange={(event) => update({ textColor: event.target.value })}
            />
          </label>
        </div>
        {(textContrast < 4.5 || lowContrastCells) && (
          <p className={styles.contrastHint} role="status">
            {textContrast < 4.5
              ? `Text contrast is ${textContrast.toFixed(1)}:1 on this background. Aim for at least 4.5:1.`
              : "Text needs more contrast on a heatmap color. Choose a different text or threshold color."}
          </p>
        )}
      </>,
    },
    lines: {
      title: "Lines",
      visible: widget.type === "timeseries",
      content: widget.type === "timeseries" && <>
        <div className={styles.row}>
          <label className={styles.field}>
            Display
            <GammaSelect
              aria-label="Display"
              value={options.display ?? "line"}
              onValueChange={(value) =>
                update({
                  display: value as WidgetOptions["display"],
                })
              }
              options={[
                { value: "line", label: "Line" },
                { value: "area", label: "Area" },
              ]}
            />
          </label>
          <label className={styles.field}>
            Curve
            <GammaSelect
              aria-label="Curve"
              value={options.curve ?? "linear"}
              onValueChange={(value) =>
                update({
                  curve: value as WidgetOptions["curve"],
                })
              }
              options={[
                { value: "linear", label: "Linear" },
                { value: "monotone", label: "Smooth" },
                { value: "step", label: "Step" },
              ]}
            />
          </label>
        </div>
        <SeriesColorEditor config={{ seriesColors: options.seriesColors ?? [] }} onChange={(config) => update({ seriesColors: config.seriesColors as WidgetOptions["seriesColors"] })} />
        <div className={styles.row}>
          {numeric("Line width", "lineWidth", 0.5, 8, 0.5)}
          {options.display === "area" &&
            numeric("Fill opacity", "fillOpacity", 0, 1, 0.05)}
        </div>
      </>,
    },
    axes: {
      title: "Axes",
      visible: chart || bounded,
      content: <>
        {widget.type === "timeseries" && <>
          <div className={styles.row}>
            <label className={styles.field}>
              Time axis
              <GammaSelect
                aria-label="Time axis"
                value={options.timeAxis ?? "calendar"}
                onValueChange={(value) => update({ timeAxis: value as WidgetOptions["timeAxis"] })}
                options={[
                  { value: "linear", label: "Elapsed time" },
                  { value: "calendar", label: "Calendar" },
                ]}
              />
            </label>
            {numeric("Left inset (px)", "plotInsetLeft", 8, 240)}
            {numeric("Right inset (px)", "plotInsetRight", 8, 120)}
          </div>
          <p className={styles.hint}>
            Calendar ticks fall on local days, weeks and months in the dashboard time zone, and each is placed at its true time, so a daylight-saving change shows as a jump in the labels. Matching insets line charts up on one time axis.
          </p>
          <GammaSwitch
            label="Vertical gridlines"
            checked={options.gridX === true}
            onChange={(gridX) => update({ gridX })}
          />
          <GammaSwitch
            label="Show zero line"
            checked={options.showZeroLine === true}
            onChange={(showZeroLine) => update({ showZeroLine })}
          />
          <label className={styles.field}>
            Baseline band
            <GammaSelect aria-label="Baseline band" value={options.baseline?.window ?? "off"}
              onValueChange={(value) => update({ baseline: value === "off" ? undefined : { window: value as NonNullable<WidgetOptions["baseline"]>["window"], ...(options.baseline?.band ? { band: options.baseline.band } : {}) } })}
              options={[
                { value: "off", label: "Off" }, { value: "previous", label: "Previous period" },
                { value: "1d", label: "1 day earlier" }, { value: "7d", label: "7 days earlier" },
                { value: "rolling", label: "Rolling: 12 samples before the last 6" },
              ]} />
          </label>
          {options.baseline && <>
            <label className={styles.field}>
              Band
              <GammaSelect aria-label="Band" value={options.baseline.band ?? "range"}
                onValueChange={(value) => update({ baseline: { window: options.baseline!.window, band: value as NonNullable<WidgetOptions["baseline"]>["band"] } })}
                options={[{ value: "range", label: "Range" }, { value: "p10p90", label: "10th to 90th percentile" }]} />
            </label>
            <p className={styles.hint}>Shades the usual range of each series and marks runs of two or more samples outside it. These describe past samples, not alerts.</p>
          </>}
          <ReferenceLinesEditor options={options} onChange={update} />
        </>}
        {chart && (
          <>
            <div className={styles.row}>
              <label className={styles.field}>
                X axis label
                <GammaInput
                  value={options.xAxisLabel ?? ""}
                  maxLength={80}
                  onChange={(event) => update({ xAxisLabel: event.target.value })}
                />
              </label>
              <label className={styles.field}>
                Y axis label
                <GammaInput
                  value={options.yAxisLabel ?? ""}
                  maxLength={80}
                  onChange={(event) => update({ yAxisLabel: event.target.value })}
                />
              </label>
            </div>
            {chart && (
              <>
                <div className={styles.row}>
                  {numeric("Y minimum", "min")}
                  {numeric("Y maximum", "max")}
                </div>
                <div className={styles.row}>
                  <label className={styles.field}>
                    Y-axis unit
                    <GammaSelect
                      aria-label="Y-axis unit"
                      value={options.axisUnit ?? "auto"}
                      onValueChange={(value) => update({ axisUnit: value as WidgetOptions["axisUnit"] })}
                      options={[
                        { value: "auto", label: "Automatic" },
                        { value: "ticks", label: "In tick labels" },
                        { value: "caption", label: "Caption above the plot" },
                      ]}
                    />
                  </label>
                </div>
                <GammaSwitch
                  label="Show grid"
                  checked={options.showGrid !== false}
                  onChange={(showGrid) => update({ showGrid })}
                />
              </>
            )}
          </>
        )}
        {bounded && (
          <div className={styles.row}>
            {numeric("Minimum", "min")}
            {numeric("Maximum", "max")}
          </div>
        )}
      </>,
    },
    card: {
      title: "Value details",
      visible: widget.type === "stat",
      content: widget.type === "stat" && <>
        <GammaSwitch
          label="Show value bar"
          description="Shows the current value on an explicit scale. Enter both bounds; threshold colors apply to the observed value."
          checked={options.showStatBar === true}
          onChange={(showStatBar) => {
            focusBarBound.current = showStatBar
              ? options.min === undefined ? "min" : options.max === undefined ? "max" : null
              : null;
            update({ showStatBar });
          }}
        />
        {options.showStatBar && <div className={styles.row}>
          {barBound("Bar minimum", "min", barMinimumRef)}
          {barBound("Bar maximum", "max", barMaximumRef)}
        </div>}
        <GammaSwitch
          label="Show sparkline"
          checked={options.showSparkline === true}
          onChange={(showSparkline) => update({ showSparkline, ...(showSparkline && !options.sparklinePlacement ? { sparklinePlacement: "side" } : {}) })}
        />
        {options.showSparkline && <label className={styles.field}>
          Sparkline placement
          <GammaSelect aria-label="Sparkline placement" value={options.sparklinePlacement ?? "background"}
            onValueChange={(value) => update({ sparklinePlacement: value as WidgetOptions["sparklinePlacement"] })}
            options={[{ value: "background", label: "Behind value" }, { value: "side", label: "Beside value" }]} />
        </label>}
        <label className={styles.field}>
          Compare with
          <GammaSelect aria-label="Compare with" value={options.compare?.window ?? "off"}
            onValueChange={(value) => update({ compare: value === "off" ? undefined : { window: value as "previous" | "1d" | "7d", ...(options.compare?.good ? { good: options.compare.good } : {}) } })}
            options={[
              { value: "off", label: "Off" }, { value: "previous", label: "Previous range" },
              { value: "1d", label: "1 day earlier" }, { value: "7d", label: "7 days earlier" },
            ]} />
        </label>
        {options.compare && <>
          <label className={styles.field}>
            Higher is
            <GammaSelect aria-label="Higher is" value={options.compare.good ?? "neutral"}
              onValueChange={(value) => update({ compare: { window: options.compare!.window, ...(value === "neutral" ? {} : { good: value as "up" | "down" }) } })}
              options={[{ value: "neutral", label: "Neutral" }, { value: "up", label: "Better" }, { value: "down", label: "Worse" }]} />
          </label>
          <p className={styles.hint}>Shows the change from the earlier window. Each refresh runs one more query for this stat.</p>
        </>}
        <label className={styles.field}>
          Icon
          <GammaSelect aria-label="Stat icon" value={options.statIcon ?? "none"}
            onValueChange={(value) => update({ statIcon: value === "none" ? undefined : value as WidgetOptions["statIcon"] })}
            options={[
              { value: "none", label: "None" }, { value: "arrow-down", label: "Arrow down" },
              { value: "arrow-up", label: "Arrow up" }, { value: "shield", label: "Shield" },
              { value: "network", label: "Network" }, { value: "activity", label: "Activity" },
              { value: "target", label: "Target" }, { value: "pie", label: "Pie" },
            ]} />
        </label>
        <label className={styles.field}>
          Card tone
          <GammaSelect aria-label="Card tone" value={options.statTone ?? "surface"}
            onValueChange={(value) => update({ statTone: value as WidgetOptions["statTone"] })}
            options={[
              { value: "surface", label: "Surface" },
              { value: "subtle-fill", label: "Full subtle fill" },
              { value: "accent", label: "Full solid fill" },
            ]} />
        </label>
        <label className={styles.field}>
          Label position
          <GammaSelect aria-label="Label position" value={options.statLabelPosition ?? "top-left"}
            onValueChange={(value) => update({ statLabelPosition: value as WidgetOptions["statLabelPosition"] })}
            options={[
              { value: "top-left", label: "Top left" },
              { value: "top-right", label: "Top right" },
            ]} />
        </label>
      </>,
    },
    cells: {
      title: "Cells",
      visible: widget.type === "heatmap",
      content: widget.type === "heatmap" && <>
        <GammaSwitch
          label="Show labels"
          checked={options.showLabels !== false}
          onChange={(showLabels) => update({ showLabels })}
        />
        <GammaSwitch
          label="Show values"
          checked={options.showValues !== false}
          onChange={(showValues) => update({ showValues })}
        />
      </>,
    },
    legend: {
      title: "Legend and grid",
      visible: ["timeseries", "bar", "heatmap"].includes(widget.type) || pluginControls.includes("legend") || (!chart && pluginControls.includes("grid")),
      content: <>
        {!chart && pluginControls.includes("grid") && (
          <GammaSwitch label="Show grid" checked={options.showGrid !== false} onChange={(showGrid) => update({ showGrid })} />
        )}
        {(["timeseries", "bar", "heatmap"].includes(widget.type) || pluginControls.includes("legend")) && (
          <GammaSwitch
            label="Show legend"
            checked={options.showLegend !== false}
            onChange={(showLegend) => update({ showLegend })}
          />
        )}
      </>,
    },
  };
  return (
    <div className={styles.stack}>
      {presets.length > 0 && <StylePresetChoices presets={presets} options={options} onChange={update} />}
      {supportsTooltipSettings(widget) && (
        <div className={styles.tooltipShortcut}>
          <GammaButton
            type="button"
            variant="secondary"
            onClick={onConfigureTooltips}
          >
            Configure tooltips <ArrowRight size={14} />
          </GammaButton>
        </div>
      )}
      {optionSectionsFor(widget).map((id) => {
        const block = blocks[id];
        if (!block.visible) return null;
        const headingId = `${styleId}-${id}`;
        return <section key={id} aria-labelledby={headingId} className="grid gap-2.5 border-t border-[var(--gamma-border)] pt-3">
          <h3 id={headingId} className="m-0 text-[13px] font-semibold">{block.title}</h3>
          {block.content}
        </section>;
      })}
      {capabilitiesOf(widget).mapControls === true && (
        <section aria-labelledby={`${styleId}-map-cartography`} className="grid gap-2.5 border-t border-[var(--gamma-border)] pt-3">
          <h3 id={`${styleId}-map-cartography`} className="m-0 text-[13px] font-semibold">Map &amp; cartography</h3>
          <div className={styles.row}>
            <label className={styles.field}>
              Region focus
              <GammaSelect
                aria-label="Map region focus"
                value={options.mapRegion ?? "global"}
                onValueChange={(value) => update({ mapRegion: value as MapRegionId })}
                options={MAP_REGION_OPTIONS.map((item) => ({ value: item.id, label: item.label }))}
              />
            </label>
            <label className={styles.field}>
              Cartographic style
              <GammaSelect
                aria-label="Cartographic style"
                value={options.mapStyle ?? "editorial"}
                onValueChange={(value) => update({ mapStyle: value as WidgetOptions["mapStyle"] })}
                options={[
                  { value: "editorial", label: "Editorial atlas" },
                  { value: "radar", label: "Radar telemetry" },
                  { value: "topo", label: "Topographic" },
                  { value: "minimal", label: "Minimal blueprint" },
                ]}
              />
            </label>
          </div>
          <GammaSwitch
            label="Interactive zoom & pan"
            description="Show map zoom controls (+, −, Reset) and allow dragging, double-click zoom, and wheel zoom."
            checked={options.mapZoomEnabled !== false}
            onChange={(mapZoomEnabled) => update({ mapZoomEnabled })}
          />
          {options.mapZoomEnabled !== false && (
            <div className={styles.row}>
              <label className={styles.field}>
                Max zoom
                <GammaSelect
                  aria-label="Maximum map zoom"
                  value={String(options.mapMaxZoom ?? 8)}
                  onValueChange={(value) => update({ mapMaxZoom: Number(value) })}
                  options={[
                    { value: "2", label: "2×" },
                    { value: "4", label: "4×" },
                    { value: "8", label: "8×" },
                    { value: "12", label: "12×" },
                    { value: "16", label: "16×" },
                  ]}
                />
              </label>
              <label className={styles.field}>
                Initial zoom
                <GammaSelect
                  aria-label="Initial map zoom"
                  value={String(options.mapInitialZoom ?? 1)}
                  onValueChange={(value) => update({ mapInitialZoom: Number(value) })}
                  options={[
                    { value: "1", label: "1× (fit region)" },
                    { value: "1.5", label: "1.5×" },
                    { value: "2", label: "2×" },
                    { value: "3", label: "3×" },
                  ]}
                />
              </label>
            </div>
          )}
          <GammaSwitch
            label="Country borders"
            checked={options.mapShowCountryBorders !== false}
            onChange={(mapShowCountryBorders) => update({ mapShowCountryBorders })}
          />
          <GammaSwitch
            label="State & province borders"
            description="Show US states, Australian states, Canadian provinces, and UK nations."
            checked={options.mapShowStateBorders === true}
            onChange={(mapShowStateBorders) => update({ mapShowStateBorders })}
          />
          <GammaSwitch
            label="Region & state labels"
            checked={options.mapShowLabels === true}
            onChange={(mapShowLabels) => update({ mapShowLabels })}
          />
        </section>
      )}
      {widget.type === "traces" && (
        <section aria-labelledby={`${styleId}-trace-display`} className="grid gap-3 border-t border-[var(--gamma-border)] pt-3">
          <h3 id={`${styleId}-trace-display`} className="m-0 text-[13px] font-semibold">Trace display &amp; icons</h3>
          <div className={styles.row}>
            <label className={styles.field}>
              View mode
              <GammaSelect
                aria-label="Trace view mode"
                value={options.traceView ?? "list"}
                onValueChange={(value) => update({ traceView: value as WidgetOptions["traceView"] })}
                options={[
                  { value: "list", label: "Trace list" },
                  { value: "waterfall", label: "Inline waterfall" },
                ]}
              />
            </label>
            <label className={styles.field}>
              Bar coloring
              <GammaSelect
                aria-label="Trace bar coloring"
                value={options.traceColorMode ?? "service"}
                onValueChange={(value) => update({ traceColorMode: value as WidgetOptions["traceColorMode"] })}
                options={[
                  { value: "service", label: "By service" },
                  { value: "status", label: "By status" },
                  { value: "duration", label: "By duration" },
                ]}
              />
            </label>
          </div>
          <TraceIconConfigEditor
            mode={options.traceIconMode ?? "auto"}
            rules={options.traceIcons ?? []}
            faviconTemplate={options.traceFaviconTemplate}
            onChangeMode={(traceIconMode) => update({ traceIconMode })}
            onChangeRules={(traceIcons) => update({ traceIcons: traceIcons.length > 0 ? traceIcons : undefined })}
            onChangeFaviconTemplate={(traceFaviconTemplate) => update({ traceFaviconTemplate })}
          />
        </section>
      )}
      <GammaButton
        type="button"
        variant="quiet"
        onClick={() =>
          onChange({
            ...widget,
            options: {
              ...getWidgetDefinition(widget)?.defaultOptions,
              ...tooltipPresentation(options),
              ...(options.tooltipView
                ? { tooltipView: options.tooltipView }
                : {}),
              ...(options.showTooltip !== undefined
                ? { showTooltip: options.showTooltip }
                : {}),
            },
            color: undefined,
          })
        }
      >
        Reset appearance
      </GammaButton>
    </div>
  );
}

"use client"

import { useEffect, useMemo, useState } from "react"
import { StyleSegment, CURVES, GRID_STYLES } from "../chart-kit/studio"
import type { ColorRampName } from "../density-palette"
import { GammaSelect } from "../gamma/select"
import type { Widget } from "../schema"
import { seriesHex, seriesSlot, type SeriesPaletteName } from "../series-palette"
import type { RepositoryWorkspace } from "../shell/lazy-panels"
import { TraceIconConfigEditor } from "../trace-icon-config-editor"
import {
  availableTooltipPresets,
  buildStaticReferenceLines,
  buildThresholdsForScheme,
  buildTooltipViewPreset,
  COLOR_RAMP_OPTIONS,
  describeWidgetStyle,
  inferTooltipPresetId,
  MAP_REGION_OPTIONS,
  PALETTE_OPTIONS,
  RESOURCE_LABEL_THEME_OPTIONS,
  SLO_COLOR_PRESETS,
  STYLE_LOOKS,
  THRESHOLD_COLOR_SCHEMES,
  TOOLTIP_HEIGHT_OPTIONS,
  TOOLTIP_PLACEMENT_OPTIONS,
  widgetKindId,
  type CellSizeOption,
  type CurveOption,
  type GridStyleOption,
  type MapRegionOption,
  type MapStyleOption,
  type PipelineStyleOption,
  type PlacementColorByOption,
  type PlacementGroupByOption,
  type RecordCardMediaOption,
  type RecordCardStyleOption,
  type RecordGaugeModeOption,
  type RecordSparklineStyleOption,
  type RecordStatusStyleOption,
  type ResourceLabelThemeOption,
  type StatToneOption,
  type TableDisplayOption,
  type TooltipHeightOption,
  type TooltipPlacementOption,
  type TooltipPresetId,
  type TraceColorModeOption,
  type TraceIconModeOption,
  type TraceViewOption,
  type TreemapSizeByOption,
  type WidgetStylePatch,
} from "./style-randomizer"
import css from "./style-studio.module.css"

/** No palette of its own: ink first, then steel. A named palette is an authored choice. */
const DEFAULT_PALETTE = "default"
const NO_LOOK = "none"

const Swatches = ({ palette }: { palette?: SeriesPaletteName | null }) => (
  <span className={css.paletteSwatches}>
    {[0, 1, 2].map((slot) => <i key={slot} style={{ background: seriesSlot(slot, palette ?? undefined) }} />)}
  </span>
)

/** The look of the chart beside it, one row for each thing its author can set. The chart changes as they are pressed. */
export function StyleStudio({
  widget,
  baseWidget,
  workspace,
  end,
  isCustomized,
  activeLook,
  onRandomise,
  onRandomiseTooltip,
  onReset,
  onLook,
  onPatch,
}: {
  widget: Widget
  baseWidget?: Widget
  workspace?: RepositoryWorkspace
  end: number
  isCustomized: boolean
  activeLook: string
  onRandomise: () => void
  onRandomiseTooltip: () => void
  onReset: () => void
  onLook: (lookId: string) => void
  onPatch: (patch: WidgetStylePatch) => void
}) {
  const options = widget.options ?? {}
  const cfg = (widget.config && typeof widget.config === "object" && !Array.isArray(widget.config)
    ? widget.config
    : {}) as Record<string, unknown>
  const baseCfg = (baseWidget?.config && typeof baseWidget.config === "object" && !Array.isArray(baseWidget.config)
    ? baseWidget.config
    : cfg) as Record<string, unknown>
  const palette: SeriesPaletteName = options.palette ?? "paprika"
  const summary = describeWidgetStyle(widget)
  const kind = widgetKindId(widget)

  const isLineArea =
    kind === "timeseries" ||
    kind === "stacked-timeseries" ||
    kind === "directional-traffic" ||
    kind === "records-line" ||
    kind === "small-multiples"
  const isBar = kind === "bar" || kind === "records-bar"
  const isPie = kind === "pie"
  const isStat = kind === "stat"
  const isTable = kind === "table"
  const isHeatmap = kind === "heatmap"
  const isStatusGrid = kind === "status-grid"
  const isGauge = kind === "threshold-gauge"
  const isSlo = kind === "slo-summary"
  const isTraces = kind === "traces"
  const isDistHeatmap = kind === "distribution-heatmap"
  const isMap = kind === "connection-map"
  const isHexmap = kind === "geo-heatmap"
  const isPipeline = kind === "pipeline-topology"
  const isRecordTable = kind === "record-table"
  const isRecordList = kind === "record-list"
  const isTreemap = kind === "record-treemap"
  const isMatrix = kind === "record-matrix"
  const isIncidentCalendar = kind === "incident-calendar"
  const isK8sPlacement = kind === "kubernetes-placement"
  const isK8sBars = kind === "kubernetes-resource-bars"
  const isK8sThrottle = kind === "kubernetes-throttle-matrix"
  const isK8sTrend = kind === "kubernetes-resource-trend"
  const isK8s = kind.startsWith("kubernetes-")
  const isScatter = kind === "scatter-quadrant"
  const isHistogram = kind === "histogram"
  const isBoxPlot = kind === "box-plot"
  const isLockTree = kind === "lock-tree"
  const isStreamgraph = kind === "streamgraph"
  const isSmallMultiples = kind === "small-multiples"
  const isStatusHistory = kind === "status-history"
  const tooltipPresets = availableTooltipPresets(widget)
  const canTooltipSubChart = tooltipPresets.length > 0
  const activeTooltipPreset = inferTooltipPresetId(options.tooltipView)
  const isStatusItem =
    isHeatmap ||
    isStatusGrid ||
    isGauge ||
    isTable ||
    isStat ||
    isStatusHistory ||
    kind === "uptime-calendar" ||
    kind === "uptime-timeline" ||
    isIncidentCalendar

  // Discover available numeric columns on record-treemap fixtures so users can switch sizing/color dimensions.
  const [discoveredTreemapColumns, setTreemapColumns] = useState<{ key: string; label: string }[]>([])
  const discoverTreemapColumns = isTreemap && Boolean(workspace) && Boolean(widget.query)
  const treemapColumns = discoverTreemapColumns ? discoveredTreemapColumns : []
  useEffect(() => {
    if (!isTreemap || !workspace || !widget.query) return
    let active = true
    const controller = new AbortController()
    workspace
      .repositoryWorkspaceQuery(
        {
          providerId: widget.providerId || "sample-records",
          kind: "records",
          query: widget.query,
          start: end - 3_600_000,
          end,
          step: 60,
        },
        controller.signal,
      )
      .then((res) => {
        if (!active) return
        const cols = (res.records?.columns ?? [])
          .filter((col) => col.type === "number")
          .map((col) => ({ key: col.key, label: col.label ?? col.key }))
        setTreemapColumns(cols)
      })
      .catch(() => {
        if (active) setTreemapColumns([])
      })
    return () => {
      active = false
      controller.abort()
    }
  }, [isTreemap, workspace, widget.providerId, widget.query, end])

  // Discover available groupBy labels on kubernetes-resource-bars fixtures (e.g. service/tier/team/region or pod/deployment/node).
  const [discoveredK8sGroupLabels, setK8sGroupLabels] = useState<string[]>([])
  const discoverK8sGroupLabels = isK8sBars && Boolean(workspace) && Boolean(widget.query)
  const k8sGroupLabels = discoverK8sGroupLabels ? discoveredK8sGroupLabels : []
  useEffect(() => {
    if (!isK8sBars || !workspace || !widget.query) return
    let active = true
    const controller = new AbortController()
    const resolvedQuery = widget.query.replace(/\{\{\s*namespace\s*\}\}/g, '"payments"').replace(/\{\{\s*deployment\s*\}\}/g, '"payments-api"')
    workspace
      .repositoryWorkspaceQuery(
        {
          providerId: widget.providerId || "example-prometheus",
          kind: "metrics",
          query: resolvedQuery,
          start: end - 3_600,
          end,
          step: 60,
        },
        controller.signal,
      )
      .then((res) => {
        if (!active) return
        const keys = new Set<string>()
        for (const s of res.series ?? []) {
          for (const [k, v] of Object.entries(s.labels ?? {})) {
            if (k !== "signal" && k !== "__name__" && v) keys.add(k)
          }
        }
        const priority = ["service", "pod", "deployment", "node", "namespace", "tier", "team", "region", "zone"]
        const sorted = [...keys].sort((a, b) => {
          const ai = priority.indexOf(a)
          const bi = priority.indexOf(b)
          if (ai !== -1 || bi !== -1) return (ai === -1 ? 999 : ai) - (bi === -1 ? 999 : bi)
          return a.localeCompare(b)
        })
        setK8sGroupLabels(sorted)
      })
      .catch(() => {
        if (active) setK8sGroupLabels([])
      })
    return () => {
      active = false
      controller.abort()
    }
  }, [isK8sBars, workspace, widget.providerId, widget.query, end])

  const showPalette =
    isLineArea ||
    isBar ||
    isPie ||
    isStat ||
    isTraces ||
    isMap ||
    isPipeline ||
    isRecordTable ||
    isRecordList ||
    isTreemap ||
    isMatrix ||
    (isK8s && !isK8sThrottle) ||
    (!isSlo && !isDistHeatmap && !isHexmap && !isStatusGrid && !isGauge && !isStatusItem && !isK8sThrottle)

  const showThresholdScheme =
    isStatusItem ||
    isDistHeatmap ||
    isMap ||
    isHexmap ||
    isPipeline ||
    isTraces ||
    isRecordTable ||
    isRecordList ||
    isTreemap ||
    isMatrix ||
    isScatter ||
    isHistogram ||
    isBoxPlot ||
    isLockTree

  const activeThresholdSchemeId = useMemo(() => {
    const firstColor = options.thresholds?.[0]?.color?.toLowerCase()
    const lastColor = options.thresholds?.[options.thresholds.length - 1]?.color?.toLowerCase()
    if (!firstColor) return ""
    return (
      THRESHOLD_COLOR_SCHEMES.find(
        (s) =>
          s.ok.toLowerCase() === firstColor ||
          s.critical.toLowerCase() === firstColor ||
          s.critical.toLowerCase() === lastColor,
      )?.id ?? ""
    )
  }, [options.thresholds])

  const activeSloPresetId = useMemo(() => {
    const ok = options.sloColors?.ok?.toLowerCase()
    if (!ok) return ""
    return SLO_COLOR_PRESETS.find((p) => p.colors.ok.toLowerCase() === ok)?.id ?? ""
  }, [options.sloColors])

  const hasRefLines = Boolean(options.referenceLines && options.referenceLines.length > 0)
  const [traceIconsOpen, setTraceIconsOpen] = useState(false)
  const traceRuleCount = options.traceIcons?.length ?? 0

  return (
    <section className={css.styleStudio} data-testid="chart-style-studio" aria-label="Style">
      <div className={css.styleStudioTop}>
        <h2>Style</h2>
        <button type="button" data-testid="randomise-style" title="Draw this chart in a look picked at random" onClick={onRandomise}>Shuffle</button>
        {canTooltipSubChart && (
          <button type="button" data-testid="randomise-tooltip" title="Pick another tooltip chart and place at random" onClick={onRandomiseTooltip}>Shuffle tooltip</button>
        )}
        {isCustomized && <button type="button" data-testid="reset-style" onClick={onReset}>Reset</button>}
      </div>

      <div className={css.styleControls}>
        <div className={css.styleField}>
          <span className={css.styleFieldLabel}>Look</span>
          <GammaSelect
            size="sm"
            aria-label="Style presets"
            value={activeLook || NO_LOOK}
            onValueChange={(value) => (value === NO_LOOK ? onReset() : onLook(value))}
            options={[
              { value: NO_LOOK, label: isCustomized ? "Your own" : "As drawn" },
              ...STYLE_LOOKS.map((look) => ({ value: look.id, label: look.label, description: look.summary, icon: <Swatches palette={look.patch.palette} /> })),
            ]}
          />
        </div>
        {showPalette && (
          <span className={css.styleField}>
            <span className={css.styleFieldLabel}>Palette</span>
            <GammaSelect
              size="sm"
              aria-label="Chart palette"
              value={options.palette ?? DEFAULT_PALETTE}
              onValueChange={(value) => {
                if (value === DEFAULT_PALETTE) {
                  onPatch({ palette: null, ...(isStat ? { color: null } : {}) })
                  return
                }
                const nextPalette = value as SeriesPaletteName
                onPatch({
                  palette: nextPalette,
                  ...(isStat ? { color: seriesHex(0, "light", nextPalette) } : {}),
                })
              }}
              options={[
                { value: DEFAULT_PALETTE, label: "Default", icon: <Swatches /> },
                ...PALETTE_OPTIONS.map((item) => ({ value: item.value, label: item.label, icon: <Swatches palette={item.value} /> })),
              ]}
            />
          </span>
        )}

        {isLineArea && (
          <>
            {(kind === "timeseries" || kind === "records-line" || kind === "small-multiples") && (
              <span className={css.styleField}>
                <span className={css.styleFieldLabel}>Fill</span>
                <span className={css.styleSegment} role="group" aria-label="Series display">
                  {(["line", "area"] as const).map((mode) => (
                    <button
                      key={mode}
                      type="button"
                      aria-pressed={(options.display ?? "line") === mode}
                      onClick={() =>
                        onPatch({
                          display: mode,
                          ...(mode === "area" ? { fillOpacity: options.fillOpacity ?? 0.22 } : {}),
                        })
                      }
                    >
                      {mode === "line" ? "Line" : "Area"}
                    </button>
                  ))}
                </span>
              </span>
            )}

            <span className={css.styleField}>
              <span className={css.styleFieldLabel}>Curve</span>
              <StyleSegment label="Line curve" className={css.styleSegment} options={CURVES}
                value={options.curve ?? "linear"} onChange={curve => onPatch({ curve })}>
                {curve => curve === "linear" ? "Linear" : curve === "monotone" ? "Smooth" : "Step"}
              </StyleSegment>
            </span>

            <span className={css.styleField}>
              <span className={css.styleFieldLabel}>Grid</span>
              <StyleSegment label="Grid line style" className={css.styleSegment} options={GRID_STYLES}
                value={options.gridStyle ?? "solid"} onChange={gridStyle => onPatch({ showGrid: true, gridStyle })}>
                {style => style[0].toUpperCase() + style.slice(1)}
              </StyleSegment>
            </span>

            <button
              type="button"
              className={css.styleToggle}
              aria-pressed={hasRefLines}
              onClick={() =>
                onPatch({
                  referenceLines: hasRefLines ? null : buildStaticReferenceLines(widget, THRESHOLD_COLOR_SCHEMES[0]),
                })
              }
            >
              Threshold lines
            </button>

            {(kind === "timeseries" || kind === "records-line") && (
              <button
                type="button"
                className={css.styleToggle}
                aria-pressed={Boolean(options.showPoints)}
                onClick={() => onPatch({ showPoints: !options.showPoints })}
              >
                Points
              </button>
            )}
            {kind === "timeseries" && (
              <button
                type="button"
                className={css.styleToggle}
                aria-pressed={Boolean(options.legendStats)}
                onClick={() => onPatch({ showLegend: true, legendStats: !options.legendStats })}
              >
                Legend stats
              </button>
            )}
          </>
        )}

        {isBar && (
          <>
            <span className={css.styleField}>
              <span className={css.styleFieldLabel}>Layout</span>
              <span className={css.styleSegment} role="group" aria-label="Bar layout">
                <button
                  type="button"
                  aria-pressed={!options.stacked}
                  onClick={() => onPatch({ stacked: false })}
                >
                  Unstacked
                </button>
                <button
                  type="button"
                  aria-pressed={Boolean(options.stacked)}
                  onClick={() => onPatch({ stacked: true })}
                >
                  Stacked
                </button>
              </span>
            </span>

            <span className={css.styleField}>
              <span className={css.styleFieldLabel}>Gap</span>
              <span className={css.styleSegment} role="group" aria-label="Bar separation">
                {([
                  [0.06, "Tight"],
                  [0.2, "Medium"],
                  [0.42, "Wide"],
                ] as const).map(([gap, label]) => (
                  <button
                    key={label}
                    type="button"
                    aria-pressed={Math.abs((options.barGap ?? 0.2) - gap) < 0.06}
                    onClick={() => onPatch({ barGap: gap })}
                  >
                    {label}
                  </button>
                ))}
              </span>
            </span>

            <span className={css.styleField}>
              <span className={css.styleFieldLabel}>Corners</span>
              <span className={css.styleSegment} role="group" aria-label="Bar corner radius">
                {[0, 3, 6, 9].map((radius) => (
                  <button
                    key={radius}
                    type="button"
                    aria-pressed={(options.barRadius ?? 3) === radius}
                    onClick={() => onPatch({ barRadius: radius })}
                  >
                    {radius === 0 ? "Sharp" : `${radius}px`}
                  </button>
                ))}
              </span>
            </span>

            <span className={css.styleField}>
              <span className={css.styleFieldLabel}>Grid</span>
              <span className={css.styleSegment} role="group" aria-label="Grid line style">
                {(["solid", "dashed", "dotted"] as readonly GridStyleOption[]).map((gridStyle) => (
                  <button
                    key={gridStyle}
                    type="button"
                    aria-pressed={(options.gridStyle ?? "solid") === gridStyle}
                    onClick={() => onPatch({ showGrid: true, gridStyle })}
                  >
                    {gridStyle[0].toUpperCase() + gridStyle.slice(1)}
                  </button>
                ))}
              </span>
            </span>

            {kind === "records-bar" && (
              <button
                type="button"
                className={css.styleToggle}
                aria-pressed={hasRefLines}
                onClick={() =>
                  onPatch({
                    referenceLines: hasRefLines ? null : buildStaticReferenceLines(widget, THRESHOLD_COLOR_SCHEMES[0]),
                  })
                }
              >
                Threshold lines
              </button>
            )}
          </>
        )}

        {isPie && (
          <>
            <span className={css.styleField}>
              <span className={css.styleFieldLabel}>Shape</span>
              <span className={css.styleSegment} role="group" aria-label="Pie shape">
                <button
                  type="button"
                  aria-pressed={!cfg.donut}
                  onClick={() => onPatch({ configPatch: { donut: false } })}
                >
                  Pie
                </button>
                <button
                  type="button"
                  aria-pressed={Boolean(cfg.donut)}
                  onClick={() => onPatch({ configPatch: { donut: true } })}
                >
                  Donut
                </button>
              </span>
            </span>
            <button
              type="button"
              className={css.styleToggle}
              aria-pressed={options.pieHoverRaise !== false}
              onClick={() => onPatch({ pieHoverRaise: options.pieHoverRaise === false })}
            >
              Hover raise
            </button>
            <button
              type="button"
              className={css.styleToggle}
              aria-pressed={options.pieCallout !== false}
              onClick={() => onPatch({ pieCallout: options.pieCallout === false })}
            >
              Outside callout
            </button>
            <button
              type="button"
              className={css.styleToggle}
              aria-pressed={options.showTooltip !== false}
              onClick={() => onPatch({ showTooltip: options.showTooltip === false })}
            >
              Tooltip
            </button>
          </>
        )}

        {isStat && (
          <>
            <span className={css.styleField}>
              <span className={css.styleFieldLabel}>Sparkline</span>
              <span className={css.styleSegment} role="group" aria-label="Sparkline placement">
                <button
                  type="button"
                  aria-pressed={options.showSparkline !== false && (options.sparklinePlacement ?? "side") === "background"}
                  onClick={() => onPatch({ showSparkline: true, sparklinePlacement: "background" })}
                >
                  Behind
                </button>
                <button
                  type="button"
                  aria-pressed={options.showSparkline !== false && (options.sparklinePlacement ?? "side") === "side"}
                  onClick={() => onPatch({ showSparkline: true, sparklinePlacement: "side" })}
                >
                  Next to
                </button>
                <button
                  type="button"
                  aria-pressed={options.showSparkline === false}
                  onClick={() => onPatch({ showSparkline: false })}
                >
                  Off
                </button>
              </span>
            </span>
            <span className={css.styleField}>
              <span className={css.styleFieldLabel}>Tone</span>
              <span className={css.styleSegment} role="group" aria-label="Stat card tone">
                {([
                  ["surface", "Surface"],
                  ["subtle-fill", "Subtle fill"],
                  ["accent", "Solid fill"],
                ] as readonly [StatToneOption, string][]).map(([tone, label]) => (
                  <button
                    key={tone}
                    type="button"
                    aria-pressed={(options.statTone ?? "surface") === tone}
                    onClick={() => onPatch({ statTone: tone })}
                  >
                    {label}
                  </button>
                ))}
              </span>
            </span>
            <span className={css.styleField}>
              <span className={css.styleFieldLabel}>Label</span>
              <span className={css.styleSegment} role="group" aria-label="Stat label position">
                {([
                  ["top-left", "Top left"],
                  ["top-right", "Top right"],
                ] as const).map(([pos, label]) => (
                  <button
                    key={pos}
                    type="button"
                    aria-pressed={(options.statLabelPosition ?? "top-left") === pos}
                    onClick={() => onPatch({ statLabelPosition: pos })}
                  >
                    {label}
                  </button>
                ))}
              </span>
            </span>
          </>
        )}

        {isTable && (
          <span className={css.styleField}>
            <span className={css.styleFieldLabel}>Cells</span>
            <span className={css.styleSegment} role="group" aria-label="Table cell display">
              {([
                ["gauge", "Basic"],
                ["gradient-gauge", "Gradient"],
                ["lcd-gauge", "LCD"],
                ["color-bg", "Color bg"],
                ["plain", "Plain"],
              ] as readonly [TableDisplayOption, string][]).map(([mode, label]) => (
                <button
                  key={mode}
                  type="button"
                  aria-pressed={(options.tableDisplay ?? "plain") === mode}
                  onClick={() =>
                    onPatch({
                      tableDisplay: mode,
                      ...(mode !== "plain" && !options.thresholds?.length
                        ? { thresholds: buildThresholdsForScheme(widget, THRESHOLD_COLOR_SCHEMES[0]) }
                        : {}),
                    })
                  }
                >
                  {label}
                </button>
              ))}
            </span>
          </span>
        )}

        {isRecordTable && (
          <>
            <span className={css.styleField}>
              <span className={css.styleFieldLabel}>Sparkline</span>
              <span className={css.styleSegment} role="group" aria-label="Record table sparkline style">
                {([
                  ["line", "Line"],
                  ["area", "Area"],
                  ["smooth-area", "Smooth"],
                ] as readonly [RecordSparklineStyleOption, string][]).map(([mode, label]) => (
                  <button
                    key={mode}
                    type="button"
                    aria-pressed={(options.recordSparklineStyle ?? "line") === mode}
                    onClick={() => onPatch({ recordSparklineStyle: mode })}
                  >
                    {label}
                  </button>
                ))}
              </span>
            </span>

            <span className={css.styleField}>
              <span className={css.styleFieldLabel}>Gauge</span>
              <span className={css.styleSegment} role="group" aria-label="Record table bar gauge mode">
                {([
                  ["basic", "Basic"],
                  ["gradient", "Gradient"],
                  ["lcd", "LCD"],
                  ["segments", "Segments"],
                ] as readonly [RecordGaugeModeOption, string][]).map(([mode, label]) => (
                  <button
                    key={mode}
                    type="button"
                    aria-pressed={(options.recordGaugeMode ?? "basic") === mode}
                    onClick={() =>
                      onPatch({
                        recordGaugeMode: mode,
                        ...(!options.thresholds?.length
                          ? { thresholds: buildThresholdsForScheme(widget, THRESHOLD_COLOR_SCHEMES[0]) }
                          : {}),
                      })
                    }
                  >
                    {label}
                  </button>
                ))}
              </span>
            </span>

            <span className={css.styleField}>
              <span className={css.styleFieldLabel}>Status</span>
              <span className={css.styleSegment} role="group" aria-label="Record table status style">
                {([
                  ["pill", "Badge"],
                  ["solid", "Solid"],
                  ["dot", "Dot"],
                  ["subtle", "Subtle"],
                ] as readonly [RecordStatusStyleOption, string][]).map(([mode, label]) => (
                  <button
                    key={mode}
                    type="button"
                    aria-pressed={(options.recordStatusStyle ?? "pill") === mode}
                    onClick={() => onPatch({ recordStatusStyle: mode })}
                  >
                    {label}
                  </button>
                ))}
              </span>
            </span>
          </>
        )}

        {isRecordList && (
          <>
            <span className={css.styleField}>
              <span className={css.styleFieldLabel}>Layout</span>
              <span className={css.styleSegment} role="group" aria-label="Record card layout">
                {([
                  ["editorial", "Editorial"],
                  ["grid", "Grid"],
                  ["compact", "Compact"],
                  ["featured", "Featured"],
                ] as readonly [RecordCardStyleOption, string][]).map(([mode, label]) => (
                  <button
                    key={mode}
                    type="button"
                    aria-pressed={(options.recordCardStyle ?? "editorial") === mode}
                    onClick={() => onPatch({ recordCardStyle: mode })}
                  >
                    {label}
                  </button>
                ))}
              </span>
            </span>

            <span className={css.styleField}>
              <span className={css.styleFieldLabel}>Visuals</span>
              <span className={css.styleSegment} role="group" aria-label="Record card visuals">
                {([
                  ["auto", "Auto"],
                  ["emoji", "Emoji"],
                  ["icon", "Icons"],
                  ["image", "Banner"],
                  ["none", "None"],
                ] as readonly [RecordCardMediaOption, string][]).map(([mode, label]) => (
                  <button
                    key={mode}
                    type="button"
                    aria-pressed={(options.recordCardMedia ?? "auto") === mode}
                    onClick={() => onPatch({ recordCardMedia: mode })}
                  >
                    {label}
                  </button>
                ))}
              </span>
            </span>
          </>
        )}

        {isTreemap && (
          <>
            <span className={css.styleField}>
              <span className={css.styleFieldLabel}>Scale</span>
              <span className={css.styleSegment} role="group" aria-label="Treemap area scale">
                {([
                  ["value", "Linear"],
                  ["sqrt", "Sqrt"],
                  ["log", "Log"],
                  ["equal", "Equal"],
                ] as readonly [TreemapSizeByOption, string][]).map(([mode, label]) => (
                  <button
                    key={mode}
                    type="button"
                    aria-pressed={(options.treemapSizeBy ?? "value") === mode}
                    onClick={() => onPatch({ treemapSizeBy: mode })}
                  >
                    {label}
                  </button>
                ))}
              </span>
            </span>

            {treemapColumns.length > 1 && (
              <span className={css.styleField}>
                <span className={css.styleFieldLabel}>Size by</span>
                <GammaSelect
                  size="sm"
                  aria-label="Treemap sizing column"
                  value={String(cfg.value ?? treemapColumns[0].key)}
                  onValueChange={(value) => onPatch({ configPatch: { value } })}
                  options={treemapColumns.map((col) => ({ value: col.key, label: col.label }))}
                />
              </span>
            )}

            {typeof baseCfg.group === "string" && baseCfg.group.length > 0 && (
              <button
                type="button"
                className={css.styleToggle}
                aria-pressed={Boolean(cfg.group)}
                onClick={() => onPatch({ configPatch: { group: cfg.group ? "" : baseCfg.group } })}
              >
                Group tiles
              </button>
            )}
          </>
        )}

        {(isTable || isHeatmap || isStatusGrid || isRecordTable || isMatrix) && (
          <span className={css.styleField}>
            <span className={css.styleFieldLabel}>Cell size</span>
            <span className={css.styleSegment} role="group" aria-label="Cell density">
              {([
                ["compact", "Compact"],
                ["comfortable", "Medium"],
                ["spacious", "Spacious"],
              ] as readonly [CellSizeOption, string][]).map(([size, label]) => (
                <button
                  key={size}
                  type="button"
                  aria-pressed={(options.cellSize ?? (isStatusGrid ? "compact" : "comfortable")) === size}
                  onClick={() => onPatch({ cellSize: size })}
                >
                  {label}
                </button>
              ))}
            </span>
          </span>
        )}

        {isStatusGrid && (
          <span className={css.styleField}>
            <span className={css.styleFieldLabel}>Fields</span>
            <span className={css.styleSegment} role="group" aria-label="Fields per monitor cell">
              {([
                [0, "Dots"],
                [1, "Name"],
                [2, "+Value"],
                [3, "Full"],
              ] as const).map(([count, label]) => (
                <button
                  key={count}
                  type="button"
                  aria-pressed={(options.maxFields ?? 0) === count}
                  onClick={() => onPatch({ maxFields: count })}
                >
                  {label}
                </button>
              ))}
            </span>
          </span>
        )}

        {(isTable || isHeatmap) && (
          <>
            <span className={css.styleField}>
              <span className={css.styleFieldLabel}>X text</span>
              <input
                type="text"
                className={css.styleTextInput}
                aria-label="X axis label"
                placeholder="Reading…"
                value={options.xAxisLabel ?? ""}
                onChange={(event) => onPatch({ xAxisLabel: event.target.value })}
              />
            </span>
            <span className={css.styleField}>
              <span className={css.styleFieldLabel}>Y text</span>
              <input
                type="text"
                className={css.styleTextInput}
                aria-label="Y axis label"
                placeholder="Series…"
                value={options.yAxisLabel ?? ""}
                onChange={(event) => onPatch({ yAxisLabel: event.target.value })}
              />
            </span>
          </>
        )}

        {isGauge && (
          <>
            <span className={css.styleField}>
              <span className={css.styleFieldLabel}>Display</span>
              <span className={css.styleSegment} role="group" aria-label="Gauge display">
                {(["linear", "segmented", "radial"] as const).map((mode) => (
                  <button
                    key={mode}
                    type="button"
                    aria-pressed={(cfg.display ?? "linear") === mode}
                    onClick={() => onPatch({ configPatch: { display: mode } })}
                  >
                    {mode[0].toUpperCase() + mode.slice(1)}
                  </button>
                ))}
              </span>
            </span>
            {cfg.display === "segmented" && (
              <span className={css.styleField}>
                <span className={css.styleFieldLabel}>Segments</span>
                <span className={css.styleSegment} role="group" aria-label="Segment count">
                  {[12, 20, 28, 36].map((seg) => (
                    <button
                      key={seg}
                      type="button"
                      aria-pressed={(cfg.segments ?? 24) === seg}
                      onClick={() => onPatch({ configPatch: { segments: seg } })}
                    >
                      {seg}
                    </button>
                  ))}
                </span>
              </span>
            )}
          </>
        )}

        {isSlo && (
          <span className={css.styleField}>
            <span className={css.styleFieldLabel}>SLO colors</span>
            <span className={css.schemeList} role="group" aria-label="SLO color scheme">
              {SLO_COLOR_PRESETS.map((preset) => (
                <button
                  key={preset.id}
                  type="button"
                  className={css.styleLookButton}
                  data-active={activeSloPresetId === preset.id ? "true" : undefined}
                  onClick={() => onPatch({ sloColors: { ...preset.colors } })}
                >
                  <span className={css.paletteSwatches} aria-hidden="true">
                    <i style={{ background: preset.colors.ok }} />
                    <i style={{ background: preset.colors.warning }} />
                    <i style={{ background: preset.colors.critical }} />
                  </span>
                  {preset.label}
                </button>
              ))}
            </span>
          </span>
        )}

        {isTraces && (
          <>
            <span className={css.styleField}>
              <span className={css.styleFieldLabel}>View</span>
              <span className={css.styleSegment} role="group" aria-label="Trace view">
                {([
                  ["list", "List"],
                  ["waterfall", "Waterfall"],
                ] as readonly [TraceViewOption, string][]).map(([view, label]) => (
                  <button
                    key={view}
                    type="button"
                    aria-pressed={(options.traceView ?? "list") === view}
                    onClick={() => onPatch({ traceView: view })}
                  >
                    {label}
                  </button>
                ))}
              </span>
            </span>
            <span className={css.styleField}>
              <span className={css.styleFieldLabel}>Color by</span>
              <span className={css.styleSegment} role="group" aria-label="Trace coloring">
                {([
                  ["service", "Service"],
                  ["status", "Status"],
                  ["duration", "Duration"],
                ] as readonly [TraceColorModeOption, string][]).map(([mode, label]) => (
                  <button
                    key={mode}
                    type="button"
                    aria-pressed={(options.traceColorMode ?? "service") === mode}
                    onClick={() =>
                      onPatch({
                        traceColorMode: mode,
                        ...(mode === "duration" && !options.thresholds?.length
                          ? { thresholds: buildThresholdsForScheme(widget, THRESHOLD_COLOR_SCHEMES[0]) }
                          : {}),
                      })
                    }
                  >
                    {label}
                  </button>
                ))}
              </span>
            </span>
            <span className={css.styleField}>
              <span className={css.styleFieldLabel}>Icons</span>
              <span className={css.styleSegment} role="group" aria-label="Trace icon mode">
                {([
                  ["auto", "Auto"],
                  ["icons", "Icons"],
                  ["favicons", "Favicons"],
                  ["emoji", "Emoji"],
                  ["none", "Off"],
                ] as readonly [TraceIconModeOption, string][]).map(([mode, label]) => (
                  <button
                    key={mode}
                    type="button"
                    aria-pressed={(options.traceIconMode ?? "auto") === mode}
                    onClick={() => onPatch({ traceIconMode: mode })}
                  >
                    {label}
                  </button>
                ))}
              </span>
            </span>
            <button
              type="button"
              className={css.styleToggle}
              aria-expanded={traceIconsOpen}
              aria-pressed={traceIconsOpen || traceRuleCount > 0}
              data-testid="configure-trace-favicons"
              onClick={() => setTraceIconsOpen((prev) => !prev)}
            >
              {traceRuleCount > 0 ? `Favicons & rules (${traceRuleCount})` : "Configure favicons"}
            </button>
          </>
        )}

        {(isDistHeatmap || isHexmap || isTreemap || isMatrix || isIncidentCalendar || isK8sThrottle) && (
          <span className={css.styleField}>
            <span className={css.styleFieldLabel}>Ramp</span>
            <GammaSelect
              size="sm"
              aria-label="Density color ramp"
              value={options.colorRamp ?? "paprika"}
              onValueChange={(value) =>
                onPatch({
                  colorRamp: value as ColorRampName,
                  thresholds: null,
                  ...(isIncidentCalendar ? { configPatch: { colorMode: "intensity" } } : {}),
                })
              }
              options={COLOR_RAMP_OPTIONS.map((item) => ({ value: item.value, label: item.label }))}
            />
          </span>
        )}

        {isDistHeatmap && (
          <span className={css.styleField}>
            <span className={css.styleFieldLabel}>Scale</span>
            <span className={css.styleSegment} role="group" aria-label="Density scale">
              {(["linear", "logarithmic"] as const).map((scale) => (
                <button
                  key={scale}
                  type="button"
                  aria-pressed={(cfg.colorScale ?? "linear") === scale}
                  onClick={() => onPatch({ configPatch: { colorScale: scale } })}
                >
                  {scale === "linear" ? "Linear" : "Log"}
                </button>
              ))}
            </span>
          </span>
        )}

        {(isMap || isHexmap) && (
          <>
            <span className={css.styleField}>
              <span className={css.styleFieldLabel}>Region</span>
              <GammaSelect
                size="sm"
                aria-label="Map region zoom"
                value={options.mapRegion ?? "global"}
                onValueChange={(value) =>
                  onPatch({
                    mapRegion: value as MapRegionOption,
                    ...(isHexmap && cfg.mode === "grid" ? { configPatch: { mode: "map" } } : {}),
                  })
                }
                options={MAP_REGION_OPTIONS.map((item) => ({ value: item.id, label: item.label }))}
              />
            </span>

            <span className={css.styleField}>
              <span className={css.styleFieldLabel}>Map style</span>
              <span className={css.styleSegment} role="group" aria-label="Map cartographic style">
                {([
                  ["editorial", "Editorial"],
                  ["radar", "Radar"],
                  ["topo", "Topo"],
                  ["minimal", "Minimal"],
                ] as readonly [MapStyleOption, string][]).map(([ms, label]) => (
                  <button
                    key={ms}
                    type="button"
                    aria-pressed={(options.mapStyle ?? "editorial") === ms}
                    onClick={() => onPatch({ mapStyle: ms })}
                  >
                    {label}
                  </button>
                ))}
              </span>
            </span>

            <button
              type="button"
              className={css.styleToggle}
              aria-pressed={options.mapZoomEnabled !== false}
              onClick={() => onPatch({ mapZoomEnabled: options.mapZoomEnabled === false })}
            >
              Zoom &amp; pan
            </button>

            <button
              type="button"
              className={css.styleToggle}
              aria-pressed={options.mapShowCountryBorders !== false}
              onClick={() => onPatch({ mapShowCountryBorders: options.mapShowCountryBorders === false })}
            >
              Countries
            </button>

            <button
              type="button"
              className={css.styleToggle}
              aria-pressed={options.mapShowStateBorders === true}
              onClick={() => onPatch({ mapShowStateBorders: options.mapShowStateBorders !== true })}
            >
              States
            </button>

            <button
              type="button"
              className={css.styleToggle}
              aria-pressed={options.mapShowLabels === true}
              onClick={() => onPatch({ mapShowLabels: options.mapShowLabels !== true })}
            >
              Labels
            </button>
          </>
        )}

        {isMap && (
          <>
            <span className={css.styleField}>
              <span className={css.styleFieldLabel}>Mode</span>
              <span className={css.styleSegment} role="group" aria-label="Map display mode">
                <button
                  type="button"
                  aria-pressed={cfg.display !== "density"}
                  onClick={() => onPatch({ configPatch: { display: "markers" } })}
                >
                  Markers
                </button>
                <button
                  type="button"
                  aria-pressed={cfg.display === "density"}
                  onClick={() => onPatch({ configPatch: { display: "density" } })}
                >
                  Density
                </button>
              </span>
            </span>
            <button
              type="button"
              className={css.styleToggle}
              aria-pressed={cfg.showGrid !== false}
              onClick={() => onPatch({ configPatch: { showGrid: cfg.showGrid === false } })}
            >
              Grid
            </button>
          </>
        )}

        {isHexmap && (
          <>
            <span className={css.styleField}>
              <span className={css.styleFieldLabel}>Layout</span>
              <span className={css.styleSegment} role="group" aria-label="Hexmap layout">
                <button
                  type="button"
                  aria-pressed={(cfg.mode ?? "map") === "map"}
                  onClick={() => onPatch({ configPatch: { mode: "map" } })}
                >
                  World map
                </button>
                <button
                  type="button"
                  aria-pressed={cfg.mode === "grid"}
                  onClick={() => onPatch({ configPatch: { mode: "grid" } })}
                >
                  Honeycomb
                </button>
              </span>
            </span>
            {(cfg.mode ?? "map") === "map" && (
              <span className={css.styleField}>
                <span className={css.styleFieldLabel}>Hex size</span>
                <span className={css.styleSegment} role="group" aria-label="Hexagon radius">
                  {[12, 16, 22, 28].map((r) => (
                    <button
                      key={r}
                      type="button"
                      aria-pressed={(cfg.radius ?? 18) === r}
                      onClick={() => onPatch({ configPatch: { radius: r } })}
                    >
                      {r}px
                    </button>
                  ))}
                </span>
              </span>
            )}
          </>
        )}

        {isPipeline && (
          <span className={css.styleField}>
            <span className={css.styleFieldLabel}>Style</span>
            <span className={css.styleSegment} role="group" aria-label="Pipeline diagram style">
              {([
                ["editorial", "Editorial"],
                ["flow", "Flow"],
                ["compact", "Compact"],
              ] as readonly [PipelineStyleOption, string][]).map(([ps, label]) => (
                <button
                  key={ps}
                  type="button"
                  aria-pressed={(options.pipelineStyle ?? "editorial") === ps}
                  onClick={() => onPatch({ pipelineStyle: ps })}
                >
                  {label}
                </button>
              ))}
            </span>
          </span>
        )}

        {isK8sPlacement && (
          <>
            <span className={css.styleField}>
              <span className={css.styleFieldLabel}>Size by</span>
              <span className={css.styleSegment} role="group" aria-label="Placement sizing resource">
                {(["cpu", "memory"] as const).map((res) => (
                  <button
                    key={res}
                    type="button"
                    aria-pressed={(cfg.resource ?? "cpu") === res}
                    onClick={() => onPatch({ configPatch: { resource: res } })}
                  >
                    {res === "cpu" ? "CPU" : "Memory"}
                  </button>
                ))}
              </span>
            </span>

            <span className={css.styleField}>
              <span className={css.styleFieldLabel}>Group by</span>
              <span className={css.styleSegment} role="group" aria-label="Placement grouping">
                {([
                  ["zone", "Zone"],
                  ["node", "Node"],
                  ["namespace", "Namespace"],
                  ["deployment", "Deployment"],
                ] as readonly [PlacementGroupByOption, string][]).map(([gb, label]) => (
                  <button
                    key={gb}
                    type="button"
                    aria-pressed={(cfg.groupBy ?? "zone") === gb}
                    onClick={() => onPatch({ configPatch: { groupBy: gb } })}
                  >
                    {label}
                  </button>
                ))}
              </span>
            </span>

            <span className={css.styleField}>
              <span className={css.styleFieldLabel}>Color by</span>
              <span className={css.styleSegment} role="group" aria-label="Placement tile color">
                {([
                  ["namespace", "Namespace"],
                  ["node", "Node"],
                  ["pod", "Pod"],
                  ["pressure", "Pressure"],
                ] as readonly [PlacementColorByOption, string][]).map(([cb, label]) => (
                  <button
                    key={cb}
                    type="button"
                    aria-pressed={(cfg.colorBy ?? "namespace") === cb}
                    onClick={() => onPatch({ configPatch: { colorBy: cb } })}
                  >
                    {label}
                  </button>
                ))}
              </span>
            </span>

            <button
              type="button"
              className={css.styleToggle}
              aria-pressed={cfg.showPods !== false}
              onClick={() => onPatch({ configPatch: { showPods: cfg.showPods === false } })}
            >
              Pod labels
            </button>
          </>
        )}

        {isK8sBars && (
          <>
            <span className={css.styleField}>
              <span className={css.styleFieldLabel}>Label theme</span>
              <span className={css.styleSegment} role="group" aria-label="Resource comparison label theme">
                {RESOURCE_LABEL_THEME_OPTIONS.map((item) => {
                  const activeTheme = (options.resourceLabelTheme ?? (typeof cfg.labelTheme === "string" ? cfg.labelTheme : "editorial")) as ResourceLabelThemeOption
                  return (
                    <button
                      key={item.value}
                      type="button"
                      aria-pressed={activeTheme === item.value}
                      onClick={() =>
                        onPatch({
                          resourceLabelTheme: item.value,
                          configPatch: { labelTheme: item.value },
                        })
                      }
                    >
                      {item.label}
                    </button>
                  )
                })}
              </span>
            </span>

            {k8sGroupLabels.length > 1 && (
              <span className={css.styleField}>
                <span className={css.styleFieldLabel}>Group by</span>
                <span className={css.styleSegment} role="group" aria-label="Resource comparison group label">
                  {k8sGroupLabels.slice(0, 5).map((labelKey) => (
                    <button
                      key={labelKey}
                      type="button"
                      aria-pressed={String(cfg.groupLabel ?? "pod") === labelKey}
                      onClick={() => onPatch({ configPatch: { groupLabel: labelKey } })}
                    >
                      {labelKey[0].toUpperCase() + labelKey.slice(1)}
                    </button>
                  ))}
                </span>
              </span>
            )}

            <button
              type="button"
              className={css.styleToggle}
              aria-pressed={cfg.showLimits !== false}
              onClick={() => onPatch({ configPatch: { showLimits: cfg.showLimits === false } })}
            >
              Limits
            </button>

            <button
              type="button"
              className={css.styleToggle}
              aria-pressed={cfg.showValues !== false}
              onClick={() => onPatch({ configPatch: { showValues: cfg.showValues === false } })}
            >
              Values
            </button>
          </>
        )}

        {isSmallMultiples && (
          <span className={css.styleField}>
            <span className={css.styleFieldLabel}>Columns</span>
            <span className={css.styleSegment} role="group" aria-label="Small multiples columns">
              {[2, 3, 4].map((cols) => (
                <button
                  key={cols}
                  type="button"
                  aria-pressed={Number(cfg.columns ?? 3) === cols}
                  onClick={() => onPatch({ configPatch: { columns: cols } })}
                >
                  {cols}
                </button>
              ))}
            </span>
          </span>
        )}

        {isStatusHistory && (
          <>
            <button
              type="button"
              className={css.styleToggle}
              aria-pressed={cfg.segmented === true}
              onClick={() => onPatch({ configPatch: { segmented: !cfg.segmented } })}
            >
              Segmented
            </button>
            <button
              type="button"
              className={css.styleToggle}
              aria-pressed={cfg.showTimeAxis !== false}
              onClick={() => onPatch({ configPatch: { showTimeAxis: cfg.showTimeAxis === false } })}
            >
              Time axis
            </button>
          </>
        )}

        {isK8sTrend && (
          <>
            <button
              type="button"
              className={css.styleToggle}
              aria-pressed={cfg.fill !== false}
              onClick={() => onPatch({ configPatch: { fill: cfg.fill === false } })}
            >
              Area fill
            </button>
            <button
              type="button"
              className={css.styleToggle}
              aria-pressed={cfg.showRequested !== false}
              onClick={() => onPatch({ configPatch: { showRequested: cfg.showRequested === false } })}
            >
              Requested
            </button>
            <button
              type="button"
              className={css.styleToggle}
              aria-pressed={cfg.showNetwork !== false}
              onClick={() => onPatch({ configPatch: { showNetwork: cfg.showNetwork === false } })}
            >
              Network
            </button>
          </>
        )}

        {isScatter && (
          <>
            <span className={css.styleField}>
              <span className={css.styleFieldLabel}>Color mode</span>
              <span className={css.styleSegment} role="group" aria-label="Scatter color mode">
                {([
                  ["thresholds", "Status"],
                  ["ramp", "Ramp"],
                  ["palette", "Palette"],
                ] as const).map(([mode, label]) => {
                  const activeMode = options.colorRamp
                    ? "ramp"
                    : options.seriesColorMode === "index"
                      ? "palette"
                      : "thresholds"
                  return (
                    <button
                      key={mode}
                      type="button"
                      aria-pressed={activeMode === mode}
                      onClick={() => {
                        if (mode === "ramp") {
                          onPatch({ colorRamp: options.colorRamp ?? "plasma", thresholds: null, seriesColorMode: "name" })
                        } else if (mode === "palette") {
                          onPatch({ colorRamp: null, thresholds: null, seriesColorMode: "index" })
                        } else {
                          onPatch({
                            colorRamp: null,
                            seriesColorMode: "name",
                            thresholds: options.thresholds?.length
                              ? options.thresholds
                              : buildThresholdsForScheme(widget, THRESHOLD_COLOR_SCHEMES[0]),
                          })
                        }
                      }}
                    >
                      {label}
                    </button>
                  )
                })}
              </span>
            </span>

            {options.colorRamp && (
              <span className={css.styleField}>
                <span className={css.styleFieldLabel}>Ramp</span>
                <GammaSelect
                  size="sm"
                  aria-label="Scatter color ramp"
                  value={options.colorRamp}
                  onValueChange={(next) => onPatch({ colorRamp: next as ColorRampName, thresholds: null, seriesColorMode: "name" })}
                  options={COLOR_RAMP_OPTIONS.map((item) => ({ value: item.value, label: item.label }))}
                />
              </span>
            )}

            <span className={css.styleField}>
              <span className={css.styleFieldLabel}>X scale</span>
              <span className={css.styleSegment} role="group" aria-label="Scatter X scale">
                {(["linear", "log"] as const).map((s) => (
                  <button
                    key={s}
                    type="button"
                    aria-pressed={(cfg.xScale ?? "linear") === s}
                    onClick={() => onPatch({ configPatch: { xScale: s } })}
                  >
                    {s === "linear" ? "Linear" : "Log"}
                  </button>
                ))}
              </span>
            </span>

            <span className={css.styleField}>
              <span className={css.styleFieldLabel}>Y scale</span>
              <span className={css.styleSegment} role="group" aria-label="Scatter Y scale">
                {(["linear", "log"] as const).map((s) => (
                  <button
                    key={s}
                    type="button"
                    aria-pressed={(cfg.yScale ?? "linear") === s}
                    onClick={() => onPatch({ configPatch: { yScale: s } })}
                  >
                    {s === "linear" ? "Linear" : "Log"}
                  </button>
                ))}
              </span>
            </span>

            <span className={css.styleField}>
              <span className={css.styleFieldLabel}>Fill</span>
              <span className={css.styleSegment} role="group" aria-label="Scatter bubble opacity">
                {([
                  [0.38, "Soft"],
                  [0.62, "Mid"],
                  [0.86, "Bold"],
                ] as const).map(([op, label]) => (
                  <button
                    key={label}
                    type="button"
                    aria-pressed={Math.abs((options.fillOpacity ?? 0.62) - op) < 0.08}
                    onClick={() => onPatch({ fillOpacity: op })}
                  >
                    {label}
                  </button>
                ))}
              </span>
            </span>

            <span className={css.styleField}>
              <span className={css.styleFieldLabel}>Grid</span>
              <span className={css.styleSegment} role="group" aria-label="Scatter grid style">
                {([
                  ["solid", "Solid"],
                  ["dashed", "Dashed"],
                  ["dotted", "Dotted"],
                  ["off", "Off"],
                ] as const).map(([gs, label]) => (
                  <button
                    key={gs}
                    type="button"
                    aria-pressed={gs === "off" ? options.showGrid === false : options.showGrid !== false && (options.gridStyle ?? "dashed") === gs}
                    onClick={() => onPatch(gs === "off" ? { showGrid: false } : { showGrid: true, gridStyle: gs })}
                  >
                    {label}
                  </button>
                ))}
              </span>
            </span>

            <button
              type="button"
              className={css.styleToggle}
              aria-pressed={options.showLabels !== false}
              onClick={() => onPatch({ showLabels: options.showLabels === false })}
            >
              Labels
            </button>

            <button
              type="button"
              className={css.styleToggle}
              aria-pressed={options.showValues === true}
              onClick={() => onPatch({ showValues: !options.showValues })}
            >
              Values
            </button>
          </>
        )}

        {isHistogram && (
          <>
            <span className={css.styleField}>
              <span className={css.styleFieldLabel}>Bar ramp</span>
              <GammaSelect
                size="sm"
                aria-label="Histogram bar color ramp"
                value={options.colorRamp ?? "none"}
                onValueChange={(next) => onPatch({ colorRamp: next === "none" ? null : (next as ColorRampName) })}
                options={[
                  { value: "none", label: "Palette solid" },
                  ...COLOR_RAMP_OPTIONS.map((item) => ({ value: item.value, label: item.label })),
                ]}
              />
            </span>

            <span className={css.styleField}>
              <span className={css.styleFieldLabel}>Corners</span>
              <span className={css.styleSegment} role="group" aria-label="Histogram bar corner radius">
                {[0, 3, 6, 9].map((r) => (
                  <button
                    key={r}
                    type="button"
                    aria-pressed={(options.barRadius ?? 4) === r}
                    onClick={() => onPatch({ barRadius: r })}
                  >
                    {r}px
                  </button>
                ))}
              </span>
            </span>

            <span className={css.styleField}>
              <span className={css.styleFieldLabel}>Gap</span>
              <span className={css.styleSegment} role="group" aria-label="Histogram bar gap">
                {([
                  [0.05, "Tight"],
                  [0.16, "Mid"],
                  [0.32, "Wide"],
                ] as const).map(([gap, label]) => (
                  <button
                    key={label}
                    type="button"
                    aria-pressed={Math.abs((options.barGap ?? 0.16) - gap) < 0.05}
                    onClick={() => onPatch({ barGap: gap })}
                  >
                    {label}
                  </button>
                ))}
              </span>
            </span>

            <button
              type="button"
              className={css.styleToggle}
              aria-pressed={cfg.showQuantiles !== false}
              onClick={() => onPatch({ configPatch: { showQuantiles: cfg.showQuantiles === false } })}
            >
              Quantiles
            </button>

            <button
              type="button"
              className={css.styleToggle}
              aria-pressed={cfg.showBaseline !== false}
              onClick={() => onPatch({ configPatch: { showBaseline: cfg.showBaseline === false } })}
            >
              Baseline
            </button>

            <button
              type="button"
              className={css.styleToggle}
              aria-pressed={options.showValues === true}
              onClick={() => onPatch({ showValues: !options.showValues })}
            >
              Counts
            </button>
          </>
        )}

        {isBoxPlot && (
          <>
            <span className={css.styleField}>
              <span className={css.styleFieldLabel}>Colors</span>
              <span className={css.styleSegment} role="group" aria-label="Box plot color mode">
                {([
                  ["name", "Status"],
                  ["index", "Palette"],
                ] as const).map(([mode, label]) => (
                  <button
                    key={mode}
                    type="button"
                    aria-pressed={(options.seriesColorMode ?? "name") === mode}
                    onClick={() => onPatch({ seriesColorMode: mode })}
                  >
                    {label}
                  </button>
                ))}
              </span>
            </span>

            <span className={css.styleField}>
              <span className={css.styleFieldLabel}>Fill</span>
              <span className={css.styleSegment} role="group" aria-label="Box fill opacity">
                {([
                  [0.14, "Light"],
                  [0.24, "Mid"],
                  [0.42, "Rich"],
                ] as const).map(([op, label]) => (
                  <button
                    key={label}
                    type="button"
                    aria-pressed={Math.abs((options.fillOpacity ?? 0.22) - op) < 0.06}
                    onClick={() => onPatch({ fillOpacity: op })}
                  >
                    {label}
                  </button>
                ))}
              </span>
            </span>

            <button
              type="button"
              className={css.styleToggle}
              aria-pressed={options.showPoints !== false}
              onClick={() => onPatch({ showPoints: options.showPoints === false })}
            >
              Outliers
            </button>

            <button
              type="button"
              className={css.styleToggle}
              aria-pressed={options.showValues === true}
              onClick={() => onPatch({ showValues: !options.showValues })}
            >
              Median labels
            </button>
          </>
        )}

        {isLockTree && (
          <>
            <span className={css.styleField}>
              <span className={css.styleFieldLabel}>Cards</span>
              <span className={css.styleSegment} role="group" aria-label="Lock tree card style">
                {(["editorial", "flow", "compact"] as readonly PipelineStyleOption[]).map((ps) => (
                  <button
                    key={ps}
                    type="button"
                    aria-pressed={(options.pipelineStyle ?? "editorial") === ps}
                    onClick={() => onPatch({ pipelineStyle: ps })}
                  >
                    {ps[0].toUpperCase() + ps.slice(1)}
                  </button>
                ))}
              </span>
            </span>

            <span className={css.styleField}>
              <span className={css.styleFieldLabel}>Links</span>
              <span className={css.styleSegment} role="group" aria-label="Lock tree link curve">
                {([
                  ["monotone", "Smooth"],
                  ["step", "Elbow"],
                  ["linear", "Straight"],
                ] as readonly [CurveOption, string][]).map(([c, label]) => (
                  <button
                    key={c}
                    type="button"
                    aria-pressed={(options.curve ?? "monotone") === c}
                    onClick={() => onPatch({ curve: c })}
                  >
                    {label}
                  </button>
                ))}
              </span>
            </span>

            <button
              type="button"
              className={css.styleToggle}
              aria-pressed={options.showGrid === true}
              onClick={() => onPatch({ showGrid: !options.showGrid })}
            >
              Depth guides
            </button>
          </>
        )}

        {isStreamgraph && (
          <>
            <span className={css.styleField}>
              <span className={css.styleFieldLabel}>Layout</span>
              <span className={css.styleSegment} role="group" aria-label="Streamgraph layout offset">
                {([
                  ["silhouette", "Silhouette"],
                  ["wiggle", "Wiggle"],
                  ["expand", "100%"],
                ] as const).map(([offset, label]) => (
                  <button
                    key={offset}
                    type="button"
                    aria-pressed={(cfg.offset ?? "silhouette") === offset}
                    onClick={() => onPatch({ configPatch: { offset } })}
                  >
                    {label}
                  </button>
                ))}
              </span>
            </span>

            <span className={css.styleField}>
              <span className={css.styleFieldLabel}>Opacity</span>
              <span className={css.styleSegment} role="group" aria-label="Streamgraph layer opacity">
                {([
                  [0.68, "Soft"],
                  [0.82, "Mid"],
                  [0.95, "Solid"],
                ] as const).map(([op, label]) => (
                  <button
                    key={label}
                    type="button"
                    aria-pressed={Math.abs((options.fillOpacity ?? 0.82) - op) < 0.06}
                    onClick={() => onPatch({ fillOpacity: op })}
                  >
                    {label}
                  </button>
                ))}
              </span>
            </span>

            <button
              type="button"
              className={css.styleToggle}
              aria-pressed={options.showLegend !== false}
              onClick={() => onPatch({ showLegend: options.showLegend === false })}
            >
              Legend
            </button>
          </>
        )}

        {canTooltipSubChart && (
          <>
            <span className={css.styleField}>
              <span className={css.styleFieldLabel}>Tooltip</span>
              <GammaSelect
                size="sm"
                aria-label="Tooltip sub-chart"
                value={activeTooltipPreset}
                onValueChange={(next) => {
                  const presetId = next as TooltipPresetId
                  const nextView = buildTooltipViewPreset(widget, presetId, {
                    palette,
                    height: (options.tooltipView?.height as TooltipHeightOption | undefined) ?? 120,
                    showGrid: options.tooltipView?.showGrid ?? true,
                    showAxis: options.tooltipView?.showAxis ?? true,
                  })
                  onPatch({
                    showTooltip: true,
                    tooltipView: nextView,
                  })
                }}
                options={tooltipPresets.map((item) => ({ value: item.id, label: item.label }))}
              />
            </span>

            {options.tooltipView && (
              <>
                <span className={css.styleField}>
                  <span className={css.styleFieldLabel}>Tip height</span>
                  <span className={css.styleSegment} role="group" aria-label="Tooltip sub-chart height">
                    {TOOLTIP_HEIGHT_OPTIONS.map((item) => (
                      <button
                        key={item.value}
                        type="button"
                        aria-pressed={(options.tooltipView?.height ?? 120) === item.value}
                        onClick={() =>
                          onPatch({
                            tooltipView: { ...options.tooltipView!, height: item.value },
                          })
                        }
                      >
                        {item.label}
                      </button>
                    ))}
                  </span>
                </span>

                <span className={css.styleField}>
                  <span className={css.styleFieldLabel}>Tip side</span>
                  <span className={css.styleSegment} role="group" aria-label="Tooltip placement">
                    {TOOLTIP_PLACEMENT_OPTIONS.map((item) => (
                      <button
                        key={item.value}
                        type="button"
                        aria-pressed={(options.tooltipPlacement ?? "auto") === item.value}
                        onClick={() => onPatch({ tooltipPlacement: item.value as TooltipPlacementOption })}
                      >
                        {item.label}
                      </button>
                    ))}
                  </span>
                </span>
              </>
            )}
          </>
        )}

        {showThresholdScheme && (
          <span className={css.styleField}>
            <span className={css.styleFieldLabel}>Thresholds</span>
            <span className={css.schemeList} role="group" aria-label="Threshold color scheme">
              {THRESHOLD_COLOR_SCHEMES.map((scheme) => (
                <button
                  key={scheme.id}
                  type="button"
                  className={css.styleLookButton}
                  data-active={activeThresholdSchemeId === scheme.id ? "true" : undefined}
                  title={`Apply ${scheme.label} threshold colors`}
                  onClick={() =>
                    onPatch({
                      thresholds: buildThresholdsForScheme(widget, scheme),
                      ...(kind === "incident-calendar" ? { configPatch: { colorMode: "thresholds" } } : {}),
                    })
                  }
                >
                  <span className={css.paletteSwatches} aria-hidden="true">
                    <i style={{ background: scheme.ok }} />
                    <i style={{ background: scheme.warning }} />
                    <i style={{ background: scheme.critical }} />
                  </span>
                  {scheme.label}
                </button>
              ))}
            </span>
          </span>
        )}

        {summary.length > 0 && (
          <span className={css.styleSummary} title={summary.join(" · ")}>
            {summary.join(" · ")}
          </span>
        )}
      </div>
      {isTraces && traceIconsOpen && (
        <div className={css.traceIconsPanel} data-testid="trace-favicon-config-panel">
          <TraceIconConfigEditor
            compact
            mode={options.traceIconMode ?? "auto"}
            rules={options.traceIcons ?? []}
            faviconTemplate={options.traceFaviconTemplate}
            onChangeRules={(nextRules) => onPatch({ traceIcons: nextRules.length ? nextRules : null })}
            onChangeFaviconTemplate={(template) => onPatch({ traceFaviconTemplate: template ?? null })}
          />
        </div>
      )}
    </section>
  )
}

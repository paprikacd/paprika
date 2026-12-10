import { PARTIAL_CHIP, staleChip, staleDetail } from "../benign-states";
import { useLayoutEffect, useMemo, useRef, useState, type RefObject } from "react";
import { REGULAR_STAT_FIT, statFit, useBox, type StatBox, type StatFit, type StatParts } from "../chart-kit/fit";
import { useDashboardWindow } from "../dashboard-window";
import { StatDelta, useStatComparison, useStatDeltaFit } from "../stat-comparison";
import { useDashboardTimeZone } from "../dashboard-time-zone";
import { exactMetric, formatMetric, formatMetricDetails, latestPoint, seriesName } from "../chart-data";
import { formatReading, joinReading } from "../units";
import { StatSparkline, isSteadySeries } from "../stat-sparkline";
import { useAnnotationEvents } from "../annotation-events";
import { useEmbeddedWidget } from "../widget-presentation";
import type { DrilldownContext } from "../drilldown";
import { widgetTextColor } from "../appearance";
import { statAccent } from "../stat-accent";
import { useInsightsTheme } from "../insights-theme";
import { metricContext, validTimestamp } from "../widget-context";
import type { QueryResult, Widget } from "../schema";
import { PALETTE, type Point, type Series } from "../chart-renderer-shared";
import { widgetSeriesColors } from "../series-colors";
import { thresholdPaint } from "../status";
import { StatusChip } from "../status-chip";
import { widgetAttention, useWidgetAttentionContext } from "../widget-attention";
import { sourceNotice, truncationOf } from "../truncation";
import { EmptyState } from "./empty-state";
import { useChartEntrance, useDataPopulation } from "../chart-entrance";
import configStyles from "../chart-styles.module.css";

// The status chip, and the colour-only and notice chips beside the reading. One-row cards draw them smaller.
const CHIP = "min-w-0 max-w-full flex-[0_1_auto] in-data-[stat-density=one-row]:text-[10px]";
const CHIP_BASE = "inline-flex min-w-0 max-w-full flex-[0_1_auto] items-center gap-[5px] text-[11px] leading-[1.4]";
const CHIP_TEXT = "min-w-0 overflow-hidden text-ellipsis whitespace-nowrap font-[550]";
/** The widest card body, in pixels, that takes the tiny reading. */
const TINY_STAT_WIDTH = 100;
const CHIP_DOT = "size-2 flex-none rounded-full bg-[var(--gamma-muted,#52636f)]";

export function Stat({
  widget,
  series,
  result,
  onContextChange,
}: {
  widget: Widget;
  series: Series[];
  /** The whole result, so a truncated response is seen as well as the series. */
  result?: QueryResult;
  onContextChange?: (context: DrilldownContext) => void;
}) {
  const embedded = useEmbeddedWidget();
  const { resolvedTheme } = useInsightsTheme();
  const timeZone = useDashboardTimeZone();
  const sampleTime = useMemo(() => new Intl.DateTimeFormat("en", { hour: "2-digit", minute: "2-digit", hour12: false, timeZone, timeZoneName: "short" }), [timeZone]);
  // The earlier sample can be days away, so its title carries the date as well as the time.
  const earlierSampleTime = useMemo(() => new Intl.DateTimeFormat("en", { year: "numeric", month: "short", day: "numeric", hour: "2-digit", minute: "2-digit", hour12: false, timeZone, timeZoneName: "short" }), [timeZone]);
  const { rangeEnd } = useDashboardWindow();
  // The change is the tile's, and an embedded stat (a tooltip's view) never shows one.
  const comparison = useStatComparison();
  const delta = embedded ? undefined : comparison;
  // Event ticks belong to the tile's own sparkline. A tooltip's or an embedded view's sparkline draws none.
  const annotationEvents = useAnnotationEvents();
  const statRef = useRef<HTMLDivElement>(null);
  // The tile evaluates its widget once and passes the verdict down. An embedded renderer shows another widget, so it evaluates its own.
  // Outside a tile, the renderer evaluates once itself; a tile's verdict is never recomputed here.
  const tileAttention = useWidgetAttentionContext();
  const attention = useMemo(
    () => !embedded && tileAttention ? tileAttention : widgetAttention(widget, { result: result ?? { series }, rangeEnd }),
    [embedded, tileAttention, widget, series, result, rangeEnd],
  );
  const entries = series
    .map((entry, index) => ({
      entry,
      index,
      name: seriesName(entry, index),
      point: latestPoint(entry),
    }))
    .filter((entry) => entry.point);
  const first = entries[0];
  // The card measures its body (the root, which fills its tile) and its reading. Both are read before the early return.
  const readingRef = useRef<HTMLDivElement>(null);
  const body = useBox(statRef);
  // The lane beside the reading is sized from the value and unit alone: a flex-none span whose width is its content in every
  // layout. The chips and the change are flexible, so they give way to the lane rather than the other way round.
  const valueRef = useRef<HTMLSpanElement>(null);
  const valueBox = useBox(valueRef);
  const intrinsic = useInsideIntrinsicTile(statRef);
  const entering = useChartEntrance({ disabled: embedded, anchor: statRef });
  const readingRevision = first?.point ? `${first.point.timestamp}:${first.point.value}` : "";
  const updating = useDataPopulation(readingRevision, { disabled: embedded || entering, anchor: statRef });
  useStatDeltaFit(statRef);
  if (!first?.point) return <EmptyState partial={attention.partial} />;
  // A Single value intentionally displays the last valid observation. A
  // newer missing observation must still be disclosed: otherwise an older
  // healthy value can be mistaken for a current reading. Match the dashboard
  // bundle's last-in-input rule for duplicate latest timestamps.
  let latestObservation: Point | undefined;
  for (const point of first.entry.points) {
    if (validTimestamp(point.timestamp) && (!latestObservation || point.timestamp >= latestObservation.timestamp)) latestObservation = point;
  }
  const latestMissing = latestObservation !== undefined && (typeof latestObservation.value !== "number" || !Number.isFinite(latestObservation.value));
  const extraSeries = entries.length - 1;
  const { ageSeconds, stale, band } = attention;
  const thresholds = widget.options?.thresholds;
  // Colour names the threshold's hue on the trend and the bar; the reading stays in ink (or an author's text colour).
  const textColor = widgetTextColor(widget.options);
  const color = textColor ?? thresholdPaint(band) ?? widget.color;
  const steady = !!widget.options?.showSparkline && isSteadySeries(first.entry);
  const minimum = widget.options?.min, maximum = widget.options?.max;
  const showBar = widget.options?.showStatBar === true && minimum !== undefined && maximum !== undefined && Number.isFinite(minimum) && Number.isFinite(maximum) && minimum < maximum;
  const boundedValue = showBar ? Math.max(minimum, Math.min(maximum, first.point.value)) : 0;
  const span = showBar ? maximum - minimum : 1;
  const magnitude = showBar ? Math.max(Math.abs(minimum), Math.abs(maximum), 1) : 1;
  const fraction = showBar ? Math.max(0, Math.min(1, Number.isFinite(span) ? (boundedValue - minimum) / span : (boundedValue / magnitude - minimum / magnitude) / (maximum / magnitude - minimum / magnitude))) : 0;
  // The layout tier comes from the measured body. An embedded stat (a tooltip's view) and an intrinsic phone stat have no
  // box that is free of their own content, so they take the regular tier with every requested part.
  const measuredBox: StatBox | undefined = embedded || intrinsic ? undefined : body;
  const parts: StatParts = {
    sparkline: !widget.options?.showSparkline ? "none" : widget.options?.sparklinePlacement === "side" ? "side" : "background",
    bar: showBar,
    delta: delta !== undefined,
    extraSeries,
    valueWidth: valueBox?.width ?? 0,
  };
  const fit: StatFit = measuredBox ? statFit(measuredBox, parts) : REGULAR_STAT_FIT(parts);
  const density = fit.density;
  const compact = density !== "regular";
  const oneRow = density === "one-row";
  const showTrend = fit.sparkline !== "none";
  // A phone's stat (no measured box) takes its trend as a lane beside the reading, as the old phone layout did, so a background trend
  // is never drawn through the reading there.
  const sideTrend = fit.sparkline === "side" || (intrinsic && fit.sparkline === "background");
  const width = measuredBox?.width;
  const narrowLane = width !== undefined && width <= 220;
  const hairline = width !== undefined && width <= 150;
  // The tiny tier is for a card too narrow for the compact reading (24 px at least, after its 8 px inset). The 52/10 grid
  // made one column wider than the 90 px this tier began at (91 px at 1440 px), so it reaches 100 px.
  const tiny = width !== undefined && width <= TINY_STAT_WIDTH;
  const extraRows = fit.extraRows;
  const shownSeries = extraRows + 1;
  // The reading may rescale its unit (ms to s, bytes to MiB), so the unit span shows the reading's unit, not the authored one.
  // Thresholds stay on their side of the rounded reading: 99.86 never reads 99.9 against a 99.9 threshold.
  const statReading = formatReading(first.point.value, widget.unit, { decimals: widget.options?.decimals, keepSides: (thresholds ?? []).map(threshold => threshold.value) });
  const barColor = thresholdPaint(band) ?? widget.color ?? "var(--gamma-chart-1)";
  // The status chip names a warning or critical band with its glyph and label. Every matched colour-only band gets a dot in
  // its hue, so the cue is never colour alone. Its text is its own label, or when unlabelled, its threshold value ("≥ 80%").
  // The first band has no value text ("≥ 0%" is noise): its dot alone, named "below" the next threshold.
  // A stale sample is a notice, not a breach: it takes the chip slot, so it never pushes the reading out of a one-row card.
  const sampleAge = ageSeconds === undefined ? "" : Math.floor(ageSeconds / 60) >= 1 ? `${Math.floor(ageSeconds / 60)} min` : `${Math.floor(ageSeconds)} sec`;
  const colourBand = band && band.status === undefined && band.color !== undefined ? band : undefined;
  const colourBandFirst = colourBand !== undefined && thresholds?.[0] !== undefined && colourBand.value <= thresholds[0].value;
  const colourBandOwnLabel = colourBand?.label?.trim() ?? "";
  const colourBandValue = colourBand ? formatMetric(colourBand.value, widget.unit, false, widget.options?.decimals) : "";
  const colourBandNext = colourBandFirst && thresholds?.[1] ? formatMetric(thresholds[1].value, widget.unit, false, widget.options?.decimals) : undefined;
  const colourBandText = colourBandOwnLabel || (colourBandFirst ? "" : `≥ ${colourBandValue}`);
  // A reading below a lone first band is named "below" it; a reading at or above it is "from" it, since "≥ 0%" is noise.
  const readingBelowBand = colourBand !== undefined && first.point.value < colourBand.value;
  const colourBandName = colourBandOwnLabel || (colourBandFirst && colourBandNext ? `below ${colourBandNext}`
    : colourBandFirst ? `${readingBelowBand ? "below" : "from"} ${colourBandValue}`
    : `≥ ${colourBandValue}`);
  // A row-capped result shows its first N by design, so it is not a partial reading.
  const statTruncation = truncationOf(result);
  const chip = <>
    {band?.status === "warning" || band?.status === "critical"
      ? <StatusChip status={band.status} color={band.color} label={band.label} className={CHIP} data-stat-chip={band.status} />
      : colourBand?.color
        ? <StatBandChip color={colourBand.color} text={colourBandText} name={colourBandName} />
        : null}
    {stale && <StatNoticeChip visible={staleChip(sampleAge)} full={staleDetail(sampleAge)} dataAttribute="data-stale-observation" />}
    {attention.partial && statTruncation !== "limit" && <StatNoticeChip visible={PARTIAL_CHIP} full={sourceNotice(statTruncation)} dataAttribute="data-partial-observation" />}
  </>;
  // The reading's size is one choice, so no two size classes compete on the same element. The tiers follow the previous layout's
  // rules: a card of TINY_STAT_WIDTH or less takes the tiny size and no letter-spacing, a side trend takes its own size and spacing, and a
  // one-row card (21 px at most) keeps the compact spacing, losing it only when it is tiny and has no side trend authored.
  const sideAuthored = widget.options?.sparklinePlacement === "side" && !embedded;
  const readingSize = intrinsic
    ? "text-[28px] font-semibold leading-[1.1] tracking-[-0.035em]"
    : embedded
      ? "text-[22px] font-[550] leading-[1.2] tracking-[-0.025em]"
      : oneRow
        ? `text-[clamp(16px,8cqw,21px)] font-semibold ${fit.tight ? "leading-none" : "leading-[1.1]"} ${tiny && !sideAuthored ? "tracking-normal" : "tracking-[-0.03em]"}`
        : sideTrend
          // A compact card keeps its tighter line height beside a side trend; only a regular card takes 1.15.
          ? `text-[clamp(26px,8cqw,38px)] font-semibold ${compact ? "leading-[1.08]" : "leading-[1.15]"} tracking-[-0.03em]`
          : tiny
            ? `text-[clamp(13px,26cqw,20px)] font-semibold ${compact ? "leading-[1.08]" : "leading-[1.15]"} tracking-normal`
            : compact
              ? "text-[clamp(24px,11cqw,32px)] font-semibold leading-[1.08] tracking-[-0.03em]"
              : "text-[clamp(28px,10cqw,44px)] font-semibold leading-[1.15] tracking-[-0.035em]";
  // A tiny card's unit takes the tiny tier, so it stays inside the card beside its reading.
  const unitSize = intrinsic
    ? "text-[12px] ml-[7px]"
    : tiny ? "text-[10px] ml-[2px]"
      : embedded || compact
        ? "text-[12px] ml-[5px]"
        : "text-[14px] ml-[7px]";
  // A shared or merged caption is hidden in every tier, a phone's included; the rest hide in a card without room for them.
  const metaCaption = latestMissing || (!intrinsic && (!fit.caption || sideTrend || showBar));
  const metaSize = tiny ? "text-[10px] leading-[1.25]" : compact ? "text-[11px] leading-[1.3] shrink-0" : "text-[11px] leading-[1.5]";
  // The summary's grid, by the trend's lane. One-row cards keep a 12px gap and reserve the inset in the summary.
  const sideGrid = oneRow
    ? "grid-cols-[minmax(0,auto)_minmax(28px,1fr)] grid-rows-[minmax(0,1fr)] gap-3 min-h-0 pl-[var(--stat-reading-inset,0px)] pr-3 [box-sizing:border-box]"
    : intrinsic
      // A phone's card sizes to its content, so its row is auto: a 1fr row has no height to share there.
      ? "grid-cols-[minmax(0,auto)_minmax(96px,1fr)] grid-rows-[auto] gap-3.5 pr-4 pl-[var(--stat-reading-inset,0px)]"
    : narrowLane
      ? "grid-cols-[minmax(0,auto)_minmax(28px,1fr)] grid-rows-[minmax(0,1fr)] gap-1 pr-2"
      : "grid-cols-[minmax(0,auto)_minmax(48px,1fr)] grid-rows-[minmax(0,1fr)] gap-3.5 pr-2";
  // A phone's card has no fixed height to share out, so its summary keeps its content's height.
  const summaryFlex = intrinsic && showTrend ? "flex-none" : showBar ? "flex-[1_1_0] min-h-0" : sideTrend ? "flex-[1_1_0] min-h-0" : showTrend ? "flex-[1_0_auto]" : "";
  const valuePadding = !showTrend
    ? ""
    : intrinsic || oneRow
      ? "p-0"
      : sideTrend
        ? "pl-[var(--stat-reading-inset,0px)] pr-0 py-0"
        : compact
          ? "px-[var(--stat-reading-inset,0px)] py-0.5"
          : "px-[var(--stat-reading-inset,0px)] pt-2 pb-3";
  const valueGap = embedded || compact && !sideTrend ? "gap-1" : intrinsic ? "gap-0.5" : sideTrend ? "gap-[3px]" : "gap-2.5";
  // The root's padding and gap, by tier, as the previous layout set them: a card with a trend has no padding, a card of TINY_STAT_WIDTH or
  // less has none beside its reading, and a one-row card has no gap (a bar sits in its own column).
  const sparkEnabled = !!widget.options?.showSparkline;
  const rootPadding = embedded || sparkEnabled
    ? "p-0"
    : intrinsic
      ? "px-1 py-0"
      : `${tiny ? "px-0" : density === "regular" ? "px-1.5" : "px-1"} ${density === "regular" ? "pt-0.5 pb-1.5" : "pt-0 pb-0.5"}`;
  const rootGap = embedded ? "gap-1.5"
    : intrinsic ? "gap-1"
    : oneRow ? (fit.bar ? "grid grid-cols-[minmax(0,auto)_minmax(32px,1fr)] items-center gap-2" : "gap-0")
    : showBar ? "gap-1.5"
    : compact || tiny ? "gap-1"
    : "gap-2.5";
  const statTone = widget.options?.statTone ?? "surface";
  // The accent ink is measured against the colour the tile is painted with in the active theme (stat-accent.ts).
  const accent = statAccent(band, widget.color, resolvedTheme);
  const accentPaint = accent.paint;
  const accentInk = statTone === "accent" ? (textColor ?? accent.ink) : textColor;
  const sparkColor = statTone === "accent"
    ? (accentInk === "#ffffff" ? "rgba(255,255,255,0.78)" : "rgba(17,24,39,0.5)")
    : (color ?? widgetSeriesColors(series, widget)[first.index]?.color ?? PALETTE[0]);
  const toneStyle =
    embedded && statTone === "accent"
      ? { background: accentPaint, color: accentInk, ["--widget-text" as string]: accentInk, borderRadius: "4px" }
      : statTone === "accent"
        ? { color: accentInk, ["--widget-text" as string]: accentInk }
        : undefined;
  return (
    // The caption's time is in the missing notice when the latest observation is missing, so the caption is visually
    // hidden (kept for assistive technology) exactly as for a shared sample.
    <div
      ref={statRef}
      style={toneStyle}
      className={[
        "relative min-h-0",
        oneRow && fit.bar && !intrinsic ? "" : "flex flex-col justify-center-safe",
        intrinsic ? "h-auto overflow-visible" : "h-full overflow-hidden",
        rootGap,
        rootPadding,
        embedded ? "embedded-stat" : "",
        configStyles.statMotion,
      ].join(" ")}
      data-chart-entering={entering || undefined}
      data-chart-updating={updating}
      data-stat-density={density}
      data-stat-tone={statTone}
      data-stat-fit={measuredBox ? "measured" : "default"}
      data-stat-sparkline-enabled={widget.options?.showSparkline || undefined}
      data-stat-bar-enabled={showBar || undefined}
      data-caption-merged={latestMissing || undefined}
    >
      {latestMissing && <div className={`min-w-0 overflow-hidden text-ellipsis whitespace-nowrap text-[11px] leading-[1.3] text-[var(--gamma-warning,#886827)] px-[var(--stat-reading-inset,0px)]`} role="status" data-latest-missing="" title="The latest returned observation is missing; the displayed value is the last valid sample.">Latest missing · last valid {sampleTime.format(new Date(first.point.timestamp))}</div>}
      <div
        className={[
          "min-w-0",
          showTrend ? (sideTrend ? "relative isolate grid items-center" : "relative isolate grid items-start pt-0.5") : "",
          summaryFlex,
          showTrend && sideTrend ? sideGrid : "",
          // A phone's background card keeps the side card's reading inset: the tile supplies it, as the reading lane's padding.
          intrinsic && showTrend && !sideTrend ? "pl-[var(--stat-reading-inset,0px)] pr-4" : "",
          embedded ? "items-start" : "",
        ].join(" ")}
        data-stat-summary=""
        data-sparkline-placement={widget.options?.sparklinePlacement ?? "background"}
      >
        {/* Anatomy, in order: reading and unit, status chip beside it, the latest valid sample's time, then the trend. */}
        <div
          ref={readingRef}
          className={["flex min-w-0 flex-col", valueGap, showTrend ? (sideTrend ? "max-w-none" : "relative z-[1] max-w-full pointer-events-none") : "", valuePadding].join(" ")}
          data-stat-reading=""
        >
          <div className={["flex min-w-0", fit.delta && !oneRow ? "flex-col items-start gap-y-px" : oneRow ? "flex-wrap items-center gap-y-0.5" : "flex-nowrap items-center", "gap-x-2"].join(" ")} data-stat-figure="">
            {/* The reading and its status chips stay one group. The change follows it: on a line beneath in a card with room for two lines, beside it in a one-row card. */}
            <span className="flex min-w-0 max-w-full flex-[0_1_auto] items-center gap-x-2">
              {/* Plain text: the reading is never a trigger, highlight or details owner. The sparkline inspects recorded samples. */}
              <span
                ref={valueRef}
                className={[
                  // The reading never shrinks: the status chip beside it gives way first.
                  "flex-none tabular-nums whitespace-normal [overflow-wrap:anywhere] text-[var(--widget-text,var(--gamma-ink,#223139))]",
                  readingSize,
                  showTrend && !intrinsic ? "self-start whitespace-nowrap pointer-events-auto" : "",
                  showTrend && !sideTrend && statTone !== "accent" ? "[text-shadow:0_1px_10px_var(--widget-background,var(--gamma-bg,#ffffff)),0_0_2px_var(--widget-background,var(--gamma-bg,#ffffff))]" : "",
                ].join(" ")}
                data-metric-value={String(first.point.value)}
                data-exact-title={`Exact value ${exactMetric(first.point.value, widget.unit)}`}
                title={`Exact value ${exactMetric(first.point.value, widget.unit)}`}
                // A tight one-row body shorter than the reading's one-em line caps the reading at its height (chart-kit/fit.ts).
                style={{ color: accentInk, ...(oneRow && fit.readingPx ? { fontSize: `min(${fit.readingPx}px, clamp(16px, 8cqw, 21px))` } : {}) }}
              >
                {statReading.value}
                <span className={`${unitSize} font-[450] tracking-normal text-[var(--widget-text,var(--gamma-muted,#52636f))]`} >{statReading.unit}</span>
              </span>
              {chip}
            </span>
            {fit.delta && delta && <StatDelta state={delta} formatTime={(timestamp) => earlierSampleTime.format(new Date(timestamp))} narrow={narrowLane} hairline={hairline} />}
          </div>
          <div
            className={[
              "overflow-hidden text-ellipsis whitespace-nowrap text-[var(--widget-text,var(--gamma-muted,#52636f))]",
              metaSize,
              // In a phone's lane the caption wraps inside the reading column, so it does not widen the column past its reading.
              // A phone's visible caption takes flow classes; a hidden one (merged, or shared) keeps the sr-only box, so the flow
              // classes step aside for it, including the shared sample's variant, which is forced back to the 1 px box.
              intrinsic && !metaCaption ? `static h-auto whitespace-normal overflow-visible [overflow-wrap:anywhere] ${sideTrend ? "w-0 min-w-full" : ""} in-data-[shared-sample]:!static in-data-[shared-sample]:!h-px in-data-[shared-sample]:!w-px in-data-[shared-sample]:!min-w-0 in-data-[shared-sample]:!overflow-hidden` : "",
              metaCaption ? "sr-only" : "",
              "in-data-[shared-sample]:sr-only",
            ].join(" ")}
            data-stat-caption=""
          >
            {entries.length > 1 ? `${first.name} · ` : ""}Latest valid sample ·{" "}
            <time dateTime={new Date(first.point.timestamp).toISOString()}>{sampleTime.format(new Date(first.point.timestamp))}</time>
          </div>
        </div>
        {showTrend && widget.options?.showSparkline && (steady ? (
          <span
            className={["whitespace-nowrap justify-self-start self-center text-[11px] leading-[1.3] text-[var(--widget-text,var(--gamma-muted,#52636f))]", sideTrend ? "" : "absolute right-4 top-1/2 -translate-y-1/2"].join(" ")}
            data-stat-steady=""
            title="Every valid sample in this range has the same value."
          >Steady</span>
        ) : (
          <StatSparkline widget={embedded ? undefined : widget}
            series={first.entry}
            events={embedded ? undefined : annotationEvents.events}
            name={first.name}
            unit={widget.unit}
            color={sparkColor}
            placement={sideTrend ? "side" : "background"}
            size={sideTrend ? fit.trend : undefined}
            fixedLane={embedded || intrinsic}
            onSelect={
              onContextChange
                ? () => onContextChange(metricContext(first.entry, first.index))
                : undefined
            }
          />
        ))}
      </div>
      {fit.bar && <div className={["h-[7px] min-w-0 mx-[var(--stat-reading-inset,0px)] overflow-hidden rounded-[3px] bg-[var(--gamma-surface-2,#eaf0f1)]", oneRow ? "mx-0 mr-2" : ""].join(" ")} role="meter" aria-label={`${widget.title} value on configured scale`}
        aria-valuemin={minimum} aria-valuemax={maximum} aria-valuenow={boundedValue}
        aria-valuetext={`${formatMetricDetails(first.point.value, widget.unit, widget.options?.decimals)}${first.point.value !== boundedValue ? " (outside configured scale)" : ""}`}
        data-stat-bar="" data-stat-bar-value={first.point.value} data-stat-bar-fraction={fraction}>
        <span className="block h-full rounded-[inherit] transition-[width,background-color] duration-200 ease-out motion-reduce:transition-none" style={{ width: `${fraction * 100}%`, backgroundColor: barColor }} />
      </div>}
      {(extraRows > 0 || (!compact && fit.note)) && (
        // The extra rows, and the note that counts the series they leave out when the card has room for it.
        <div className={["flex min-w-0 flex-col", intrinsic ? "gap-1" : "gap-0.5"].join(" ")} data-stat-extras="">
          {entries.slice(1, extraRows + 1).map((entry) => (
            <div className={["flex min-w-0 items-center justify-between gap-4 text-[11px] text-[var(--widget-text,var(--gamma-muted,#52636f))]", widget.options?.showSparkline ? "px-[var(--stat-reading-inset,0px)]" : ""].join(" ")} key={`${entry.name}-${entry.index}`}>
              <span className="overflow-hidden text-ellipsis whitespace-nowrap">{entry.name}</span>
              <strong className="whitespace-nowrap font-medium tabular-nums text-[var(--widget-text,var(--gamma-ink,#223139))]">
                {joinReading(formatReading(entry.point!.value, widget.unit, { decimals: widget.options?.decimals, keepSides: (thresholds ?? []).map(threshold => threshold.value) }))}
              </strong>
            </div>
          ))}
          {!compact && fit.note && (
            <span className="self-end text-right text-[11px] text-[var(--widget-text,var(--gamma-muted,#52636f))]" role="status">
              +{entries.length - shownSeries} more series. Switch to table to inspect.
            </span>
          )}
        </div>
      )}
      {/* In short cards the rows above are hidden and this one-line note stands in for them. It counts every extra series. */}
      {/* A note that does not fit is kept for assistive technology only, so it is never drawn cut. */}
      {compact && extraSeries > extraRows && (
        <span className={["block min-w-0 overflow-hidden text-ellipsis whitespace-nowrap text-[11px] leading-[1.3] text-[var(--widget-text,var(--gamma-muted,#52636f))]", fit.note ? "" : "sr-only"].join(" ")} data-stat-compact-note="">
          {extraSeries - extraRows} more series · Switch to table to inspect
        </span>
      )}
    </div>
  );
}


/**
 * A colour-only band: a dot in the band's hue, then its text when it has one. The dot is the named element, so the full
 * name ("Threshold ≥ 80%") reaches assistive technology even when the text is empty or cut by the card's width; the title
 * shows the same name on hover. Non-interactive, like the status chip.
 */
export function StatBandChip({ color, text, name }: { color: string; text: string; name: string }) {
  const full = `Threshold ${name}`;
  return (
    <span className={`${CHIP_BASE} in-data-[stat-density=one-row]:text-[10px] text-[var(--widget-text,var(--gamma-ink))]`} data-stat-chip="band" title={full}>
      <span className={CHIP_DOT} role="img" aria-label={full} style={{ background: color }} />
      {text && <span className={CHIP_TEXT} aria-hidden="true">{text}</span>}
    </span>
  );
}

/**
 * A neutral notice chip for a stat: a stale value is old, not bad, and a partial response is incomplete, not breached.
 * The visible text is short; screen readers hear the full sentence.
 */
export function StatNoticeChip({ visible, full, dataAttribute }: { visible: string; full: string; dataAttribute: string }) {
  return (
    <span className={`${CHIP_BASE} text-[var(--widget-text,var(--gamma-muted,#52636f))]`} role="status" {...{ [dataAttribute]: "" }}>
      <span className={CHIP_DOT} aria-hidden="true" />
      <span className={CHIP_TEXT}>{visible}</span>
      <span className="sr-only">{full}</span>
    </span>
  );
}

/**
 * Whether the stat sits in a tile that sizes itself to its content (a phone's stacked short statistic). The tile's flag is
 * read once per mount and then observed, so the stat does not check its ancestor on every render. A flag change (a phone's
 * stack starting or stopping) reaches the state through the observer, and a same value sets nothing, so it cannot loop.
 */
function useInsideIntrinsicTile(ref: RefObject<HTMLElement | null>): boolean {
  const [inside, setInside] = useState(false);
  useLayoutEffect(() => {
    // The flag is absent until the tile's stack sets it, so the tile itself (the widget's article) is observed, not the flag's element.
    const tile = ref.current?.closest("[data-widget-id]") ?? null;
    if (!tile) return;
    const read = () => setInside(tile.getAttribute("data-intrinsic-stat") === "true");
    read();
    if (typeof MutationObserver === "undefined") return;
    const observer = new MutationObserver(read);
    observer.observe(tile, { attributes: true, attributeFilter: ["data-intrinsic-stat"] });
    return () => observer.disconnect();
  }, [ref]);
  return inside;
}

"use client";

// The stacked composition view of the bar renderer: one horizontal bar split by each series' share of the total.

import { readableTextColor } from "./appearance";
import { formatMetric, formatMetricDetails } from "./chart-data";
import type { Series } from "./chart-renderer-shared";
import type { DrilldownContext } from "./drilldown";
import { useInsightsTheme } from "./insights-theme";
import type { WidgetOptions } from "./schema";
import type { SeriesColorChoice } from "./series-colors";
import { seriesHex, type SeriesPaletteName } from "./series-palette";
import { thresholdHex, type StatusMark } from "./status";
import { metricContext } from "./widget-context";
import chartEntrance from "./chart-entrance.module.css";

const HEX = /^#[0-9a-f]{6}$/i;
const VAR_FALLBACK = /,\s*(#[0-9a-f]{6})\s*\)\s*$/i;

/**
 * The opaque hex a segment is painted with in one theme, so its label can be measured against it. A threshold paints
 * its hue override or its status mark; otherwise the series colour is a hex, a palette slot, or a token with a hex
 * fallback.
 */
export function segmentSurfaceHex(
  choice: SeriesColorChoice,
  threshold: StatusMark | undefined,
  theme: "light" | "dark",
  palette?: SeriesPaletteName,
): string | undefined {
  const thresholdFill = thresholdHex(threshold, theme);
  if (thresholdFill) return thresholdFill;
  if (HEX.test(choice.color)) return choice.color;
  if (choice.slot !== undefined) return seriesHex(choice.slot, theme, palette);
  return VAR_FALLBACK.exec(choice.color)?.[1];
}

/** Label ink on a segment: white where it reaches 4.5:1, otherwise the readable fallback for that fill. */
export function segmentInk(surface: string | undefined) {
  return surface ? readableTextColor(surface) : "#ffffff";
}

export type StackedSegment = {
  name: string;
  displayName: string;
  seriesIndex: number;
  value: number;
  color: string;
  choice: SeriesColorChoice;
  threshold: StatusMark | undefined;
};

export function StackedComposition({ title, unit, options, rows, series, height, gap, onActivate, onContextChange }: {
  title: string;
  unit: string | undefined;
  options: WidgetOptions;
  rows: readonly StackedSegment[];
  series: readonly Series[];
  height: number;
  gap: number;
  onActivate?: (context: DrilldownContext) => void;
  onContextChange?: (context: DrilldownContext) => void;
}) {
  const { resolvedTheme } = useInsightsTheme();
  const total = rows.reduce((sum, row) => sum + row.value, 0);
  return (
    <div className="flex h-full w-full flex-col justify-center gap-3 px-2 py-2" role="group" aria-label={`${title} stacked composition`}>
      <div className="flex items-baseline justify-between gap-2 text-[11px] text-[var(--gamma-muted)]">
        <span>{options.xAxisLabel || "Stacked composition"}</span>
        <strong className="font-semibold tabular-nums text-[var(--gamma-ink)]">
          Total {formatMetric(total, unit, false, options.decimals)}
        </strong>
      </div>
      <div
        className={`flex w-full items-stretch ${chartEntrance.revealStack}`}
        style={{
          height: Math.max(36, Math.min(68, Math.round(height * 0.42))),
          gap: `${gap}px`,
        }}
      >
        {rows.map((row) => {
          const share = total > 0 ? (row.value / total) * 100 : 0;
          const radius = options.barRadius ?? 4;
          const ctx = metricContext(series[row.seriesIndex], row.seriesIndex);
          const ink = segmentInk(segmentSurfaceHex(row.choice, row.threshold, resolvedTheme, options.palette));
          // The shadow lifts white text off light edges; dark ink reads on its own.
          const shadow = ink === "#ffffff" ? " drop-shadow-[0_1px_1px_rgba(0,0,0,0.35)]" : "";
          return (
            <button
              key={row.seriesIndex}
              type="button"
              className="group relative flex min-w-[6px] cursor-pointer flex-col items-center justify-center overflow-hidden border-0 px-1.5 text-center transition-[flex-grow,background-color,filter] duration-200 ease-out motion-reduce:transition-none hover:brightness-105 focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-[var(--gamma-ink)]"
              style={{
                flexGrow: row.value,
                flexBasis: 0,
                backgroundColor: row.color,
                borderRadius: `${radius}px`,
                color: ink,
              }}
              title={`${row.name}: ${formatMetricDetails(row.value, unit, options.decimals)} (${share.toFixed(1)}%)`}
              aria-label={`${row.name}: ${formatMetricDetails(row.value, unit, options.decimals)}, ${share.toFixed(1)}%`}
              onClick={() => (onActivate ?? onContextChange)?.(ctx)}
              onFocus={() => onContextChange?.(ctx)}
            >
              {share >= 14 && (
                <span className={`truncate text-[11px] font-semibold leading-tight${shadow}`}>
                  {row.displayName}
                </span>
              )}
              {share >= 10 && (
                <span className={`tabular-nums text-[10px] font-medium${shadow}`}>
                  {share.toFixed(0)}%
                </span>
              )}
            </button>
          );
        })}
      </div>
      <div className="flex flex-wrap items-center justify-between gap-2 text-[10.5px] text-[var(--gamma-muted)] tabular-nums">
        <span>0%</span>
        <span>25%</span>
        <span>50%</span>
        <span>75%</span>
        <span>100%</span>
      </div>
    </div>
  );
}

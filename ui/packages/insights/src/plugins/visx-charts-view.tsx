"use client"

import { useEffect, useId, useLayoutEffect, useMemo, useRef, useState, type ReactNode, type RefObject } from "react"
import { createPortal } from "react-dom"
import { EmptyState, formatMetric } from "../chart-renderers"
import { formatTimeTick } from "../chart-data"
import { useDashboardTimeZone } from "../dashboard-time-zone"
import { useDashboardWindow } from "../dashboard-window"
import { useTimeWindowBrush } from "../chart-window-controls"
import { sampleDensityHex } from "../density-palette"
import { inheritGammaTheme } from "../gamma/inherit-theme"
import { useInsightsTheme } from "../insights-theme"
import { usePortalContainer } from "../platform/portal-container"
import type { Threshold } from "../schema"
import { useAppliedFilter } from "../selection-state"
import { assignSeriesColors } from "../series-colors"
import { seriesSlot } from "../series-palette"
import { thresholdPaint, thresholdText } from "../status"
import { TooltipSubWidget } from "../tooltip-widgets"
import type { WidgetRendererProps } from "../widget-registry"
import {
  boxPlotConfig,
  buildBezierLinkPath,
  buildStreamPath,
  extractBoxPlotData,
  extractHistogramData,
  extractLockTreeData,
  extractScatterQuadrantData,
  extractStreamgraphData,
  histogramConfig,
  lockTreeConfig,
  placeScatterLabels,
  scatterQuadrantConfig,
  streamgraphConfig,
} from "./visx-charts-data"
import "../lazy-style-boundary.css?visx-charts"
import styles from "./visx-charts.module.css"

function truncateText(text: string, maxChars: number): string {
  const limit = Math.max(4, Math.floor(maxChars))
  return text.length <= limit ? text : `${text.slice(0, limit - 1)}…`
}

function useElementSize<T extends HTMLElement>(fallback = { width: 560, height: 240 }) {
  const ref = useRef<T>(null)
  const [size, setSize] = useState(fallback)
  useEffect(() => {
    const el = ref.current
    if (!el) return
    const update = () => {
      const rect = el.getBoundingClientRect()
      if (rect.width > 40 && rect.height > 40) {
        const w = Math.round(rect.width)
        const h = Math.round(rect.height)
        setSize((prev) => (prev.width === w && prev.height === h ? prev : { width: w, height: h }))
      }
    }
    update()
    if (typeof ResizeObserver === "undefined") return
    const ro = new ResizeObserver(update)
    ro.observe(el)
    return () => ro.disconnect()
  }, [])
  return { ref, size }
}

function recordLabels(row: Record<string, string | number | boolean | null>): Record<string, string> {
  const out: Record<string, string> = {}
  for (const [k, v] of Object.entries(row)) {
    if (v !== null && v !== undefined) out[k] = String(v)
  }
  return out
}

type StatusTier = "ok" | "warning" | "critical"

function gridDashArray(gridStyle?: "solid" | "dashed" | "dotted"): string | undefined {
  if (gridStyle === "solid") return "none"
  if (gridStyle === "dashed") return "4 4"
  if (gridStyle === "dotted") return "1.5 3"
  return undefined
}

function statusTier(status: string | number | null | undefined): StatusTier | null {
  if (typeof status === "number") {
    if (status < 95) return "critical"
    if (status < 98.5) return "warning"
    return "ok"
  }
  const s = String(status ?? "").toLowerCase()
  if (s === "critical" || s === "blocker" || s === "degraded" || s === "high" || s === "error") {
    return "critical"
  }
  if (s === "warning" || s === "elevated" || s === "blocked" || s === "medium" || s === "lagging") {
    return "warning"
  }
  if (s === "ok" || s === "healthy" || s === "nominal" || s === "low" || s === "streaming") {
    return "ok"
  }
  return null
}

function findThresholdForTier(thresholds: readonly Threshold[] | undefined, tier: StatusTier): Threshold | undefined {
  if (!thresholds?.length) return undefined
  const direct = thresholds.find((t) => t.status === tier)
  if (direct) return direct
  if (thresholds.length >= 2) {
    if (tier === "ok") return thresholds[0]
    if (tier === "critical") return thresholds[thresholds.length - 1]
    return thresholds[Math.floor((thresholds.length - 1) / 2)]
  }
  return undefined
}

function resolveToneColor(
  status: string | number | null | undefined,
  fallback: string,
  thresholds?: readonly Threshold[],
): string {
  const tier = statusTier(status)
  if (!tier) return fallback
  const custom = thresholdPaint(findThresholdForTier(thresholds, tier))
  if (custom) return custom
  if (tier === "critical") return "var(--gamma-danger)"
  if (tier === "warning") return "var(--gamma-status-warning)"
  return "var(--gamma-status-ok)"
}

function resolveTierTextColor(
  thresholds: readonly Threshold[] | undefined,
  tier: StatusTier,
  fallback: string,
): string {
  return thresholdText(findThresholdForTier(thresholds, tier)) ?? fallback
}

function buildLinkPath(
  sx: number,
  sy: number,
  tx: number,
  ty: number,
  curve?: "linear" | "step" | "monotone",
): string {
  if (curve === "linear") {
    return `M ${sx.toFixed(1)},${sy.toFixed(1)} L ${tx.toFixed(1)},${ty.toFixed(1)}`
  }
  if (curve === "step") {
    const mx = (sx + tx) / 2
    return `M ${sx.toFixed(1)},${sy.toFixed(1)} H ${mx.toFixed(1)} V ${ty.toFixed(1)} H ${tx.toFixed(1)}`
  }
  return buildBezierLinkPath(sx, sy, tx, ty)
}

function compactTick(value: number, unit: string): string {
  if (Math.abs(value) >= 1_000_000) return `${(value / 1_000_000).toFixed(1)}M`
  if (Math.abs(value) >= 10_000) return `${Math.round(value / 1_000)}k`
  if (Math.abs(value) >= 1_000) return `${(value / 1_000).toFixed(1)}k`
  if (Number.isInteger(value)) return unit === "%" ? `${value}%` : `${value}`
  return `${Number(value.toFixed(1))}${unit === "%" ? "%" : ""}`
}

function tooltipPos(
  anchorX: number,
  anchorY: number,
  width: number,
  height: number,
  opts?: {
    hasSubChart?: boolean
    maxWidth?: number
    placement?: "auto" | "top" | "right" | "bottom" | "left"
    offset?: number
  },
) {
  const hasSub = Boolean(opts?.hasSubChart)
  const tipW = Math.min(opts?.maxWidth ?? (hasSub ? 320 : 240), Math.max(200, width - 16))
  const tipH = hasSub ? Math.min(250, Math.max(150, height - 16)) : 148
  const gap = opts?.offset ?? 14
  const placement = opts?.placement ?? "auto"
  let left: number
  let top: number
  if (placement === "left") {
    left = Math.max(8, anchorX - tipW - gap)
    top = Math.max(8, Math.min(height - tipH - 8, anchorY - 24))
  } else if (placement === "right") {
    left = Math.min(Math.max(8, width - tipW - 8), anchorX + gap)
    top = Math.max(8, Math.min(height - tipH - 8, anchorY - 24))
  } else if (placement === "top") {
    left = Math.max(8, Math.min(width - tipW - 8, anchorX - tipW / 2))
    top = Math.max(8, anchorY - tipH - gap)
  } else if (placement === "bottom") {
    left = Math.max(8, Math.min(width - tipW - 8, anchorX - tipW / 2))
    top = Math.max(8, Math.min(height - tipH - 8, anchorY + gap))
  } else {
    left = anchorX + gap + tipW > width ? Math.max(8, anchorX - tipW - gap) : Math.min(Math.max(8, width - tipW - 8), anchorX + gap)
    top = Math.max(8, Math.min(height - tipH - 8, anchorY - 24))
  }
  return {
    left,
    top,
    width: hasSub ? tipW : undefined,
    maxWidth: opts?.maxWidth ? `${opts.maxWidth}px` : undefined,
  }
}

function VisxFloatingTooltip({
  anchorRef,
  anchorX,
  anchorY,
  canvasWidth,
  canvasHeight,
  hasSubChart,
  maxWidth,
  placement,
  offset,
  children,
}: {
  anchorRef: RefObject<HTMLDivElement | null>
  anchorX: number
  anchorY: number
  canvasWidth: number
  canvasHeight: number
  hasSubChart: boolean
  maxWidth?: number
  placement?: "auto" | "top" | "right" | "bottom" | "left"
  offset?: number
  children: ReactNode
}) {
  const portalContainer = usePortalContainer()
  const panelRef = useRef<HTMLDivElement>(null)
  const [anchorBox, setAnchorBox] = useState<{ left: number; top: number; width: number; height: number } | null>(null)
  const [panelHeight, setPanelHeight] = useState<number | null>(null)

  useLayoutEffect(() => {
    const el = anchorRef.current
    if (!el) return
    const measure = () => {
      const r = el.getBoundingClientRect()
      if (r.width > 40 && r.height > 40) {
        setAnchorBox((prev) =>
          prev && prev.left === r.left && prev.top === r.top && prev.width === r.width && prev.height === r.height
            ? prev
            : { left: r.left, top: r.top, width: r.width, height: r.height },
        )
      }
    }
    measure()
    window.addEventListener("scroll", measure, true)
    window.addEventListener("resize", measure)
    return () => {
      window.removeEventListener("scroll", measure, true)
      window.removeEventListener("resize", measure)
    }
  }, [anchorRef, anchorX, anchorY])

  const usePortal = Boolean(portalContainer && anchorBox)

  useLayoutEffect(() => {
    if (!usePortal || !anchorRef.current || !panelRef.current) return
    const cleanup = inheritGammaTheme(anchorRef.current, panelRef.current)
    const measured = Math.round(panelRef.current.getBoundingClientRect().height)
    if (measured > 0) setPanelHeight((prev) => (prev === measured ? prev : measured))
    return cleanup
  }, [usePortal, anchorRef, anchorX, anchorY, hasSubChart])

  if (usePortal && anchorBox) {
    const vw = typeof window !== "undefined" ? window.innerWidth : 1280
    const vh = typeof window !== "undefined" ? window.innerHeight : 800
    const tipW = Math.min(maxWidth ?? (hasSubChart ? 348 : 250), Math.max(220, vw - 24))
    const tipH = panelHeight ?? (hasSubChart ? 350 : 170)
    const gap = offset ?? 16
    const ax = anchorBox.left + anchorX
    const ay = anchorBox.top + anchorY
    let left: number
    let top: number
    if (placement === "left") {
      left = Math.max(12, ax - tipW - gap)
      top = Math.max(12, Math.min(vh - tipH - 12, ay - 36))
    } else if (placement === "right") {
      left = Math.min(Math.max(12, vw - tipW - 12), ax + gap)
      top = Math.max(12, Math.min(vh - tipH - 12, ay - 36))
    } else if (placement === "top") {
      left = Math.max(12, Math.min(vw - tipW - 12, ax - tipW / 2))
      top = Math.max(12, ay - tipH - gap)
    } else if (placement === "bottom") {
      left = Math.max(12, Math.min(vw - tipW - 12, ax - tipW / 2))
      top = Math.max(12, Math.min(vh - tipH - 12, ay + gap))
    } else {
      left = ax + gap + tipW > vw - 12 ? Math.max(12, ax - tipW - gap) : Math.min(vw - tipW - 12, ax + gap)
      top = Math.max(12, Math.min(vh - tipH - 12, ay - 36))
    }
    return createPortal(
      <div
        ref={panelRef}
        className={`${styles.tooltip} ${hasSubChart ? styles.tooltipRich : ""} ${styles.tooltipPortal}`}
        style={{
          left,
          top,
          width: hasSubChart ? tipW : undefined,
          maxWidth: maxWidth ? `${maxWidth}px` : undefined,
        }}
      >
        {children}
      </div>,
      portalContainer,
    )
  }

  return (
    <div
      className={`${styles.tooltip} ${hasSubChart ? styles.tooltipRich : ""}`}
      style={tooltipPos(anchorX, anchorY, canvasWidth, canvasHeight, {
        hasSubChart,
        maxWidth,
        placement,
        offset,
      })}
    >
      {children}
    </div>
  )
}

// ===========================================================================
// 1. Distribution Histogram (Quantiles + SLA Cutoff + Prior-Period Baseline)
// ===========================================================================
export function DistributionHistogram({ widget, result, embedded, onContextChange }: WidgetRendererProps) {
  const uid = useId()
  const { resolvedTheme } = useInsightsTheme()
  const { ref, size } = useElementSize<HTMLDivElement>({ width: 580, height: 240 })
  const isApplied = useAppliedFilter()
  const [hovered, setHovered] = useState<number | null>(null)
  const frame = result.records

  const parsed = useMemo(() => {
    if (!frame?.rows.length) return undefined
    return {
      config: histogramConfig.parse(widget.config ?? {}),
      data: extractHistogramData(frame, widget.config),
    }
  }, [frame, widget.config])

  if (!parsed || parsed.data.bins.length === 0) {
    return <EmptyState />
  }

  const { config, data } = parsed
  const n = data.bins.length
  const roughStepX = Math.max(80, size.width - 48 - 16) / Math.max(1, n)
  const angleXLabels = roughStepX < 52 || data.bins.some((b) => b.label.length * 6.0 > roughStepX - 4)
  const pad = {
    top: 34,
    right: 16,
    bottom: angleXLabels ? (config.xLabel ? 56 : 42) : (config.xLabel ? 42 : 28),
    left: 48,
  }
  const plotW = Math.max(80, size.width - pad.left - pad.right)
  const plotH = Math.max(80, size.height - pad.top - pad.bottom)
  const stepX = plotW / n
  const gapFraction = widget.options?.barGap ?? 0.16
  const barGap = Math.max(1, Math.min(18, stepX * gapFraction))
  const barW = Math.max(4, stepX - barGap)
  const barRadius = widget.options?.barRadius !== undefined ? Math.min(widget.options.barRadius, barW / 2) : Math.min(4, barW / 3)
  const barFillOpacity = widget.options?.fillOpacity ?? 1
  const showGrid = widget.options?.showGrid !== false
  const gridDash = gridDashArray(widget.options?.gridStyle)
  const showValues = widget.options?.showValues === true
  const thresholds = widget.options?.thresholds
  const colorRamp = widget.options?.colorRamp
  const showTooltip = widget.options?.showTooltip !== false
  const tooltipView = !embedded ? widget.options?.tooltipView : undefined

  const primaryColor = widget.color ?? seriesSlot(0, widget.options?.palette)
  const slaColor = resolveToneColor("critical", "var(--gamma-danger)", thresholds)
  const slaTextColor = resolveTierTextColor(thresholds, "critical", "var(--gamma-status-critical-text)")
  const quantileColors: Record<"p50" | "p95" | "p99", string> = {
    p50: resolveTierTextColor(thresholds, "ok", "var(--gamma-status-ok-text)"),
    p95: resolveTierTextColor(thresholds, "warning", "var(--gamma-status-warning-text)"),
    p99: slaTextColor,
  }

  const yCeiling = Math.max(1, data.yDomain[1])
  const yTicks = data.yTicks.map((val) => ({
    val,
    y: pad.top + plotH * (1 - val / yCeiling),
  }))

  const hasAnyFilter = data.bins.some((b) => isApplied({ labels: recordLabels(b.row), value: b.count, series: b.label }))
  const activeBin = hovered !== null ? data.bins[hovered] : null

  const baselinePoints = data.hasBaseline
    ? data.bins
        .map((b, i) => {
          if (b.baseline === null) return null
          const cx = pad.left + i * stepX + stepX / 2
          const cy = pad.top + plotH * (1 - b.baseline / yCeiling)
          return `${cx.toFixed(1)},${cy.toFixed(1)}`
        })
        .filter(Boolean)
        .join(" ")
    : ""

  const slaX = data.slaBinIndex !== null ? pad.left + data.slaBinIndex * stepX : null
  const labelStride = angleXLabels
    ? Math.max(1, Math.ceil((n * 22) / plotW))
    : Math.max(1, Math.ceil((n * 54) / plotW))
  const unit = widget.unit || data.countUnit
  const tipUnit = widget.options?.tooltipShowUnit === false ? "" : unit
  const tipDecimals = widget.options?.tooltipDecimals ?? widget.options?.decimals

  return (
    <div className={styles.root} data-visx-chart="histogram">
      <div ref={ref} className={styles.canvasWrap} onMouseLeave={() => setHovered(null)}>
        <svg className={styles.svg} viewBox={`0 0 ${size.width} ${size.height}`} role="img" aria-label={widget.title}>
          <defs>
            <linearGradient id={`${uid}-bar`} x1="0" y1="0" x2="0" y2="1">
              <stop offset="0%" stopColor={primaryColor} stopOpacity={Math.min(1, 0.92 * barFillOpacity)} />
              <stop offset="100%" stopColor={primaryColor} stopOpacity={Math.max(0.2, 0.58 * barFillOpacity)} />
            </linearGradient>
            <linearGradient id={`${uid}-sla`} x1="0" y1="0" x2="0" y2="1">
              <stop offset="0%" stopColor={slaColor} stopOpacity={Math.min(1, 0.9 * barFillOpacity)} />
              <stop offset="100%" stopColor={slaColor} stopOpacity={Math.max(0.2, 0.52 * barFillOpacity)} />
            </linearGradient>
          </defs>

          {/* Horizontal grid + Y ticks */}
          {yTicks.map((t, i) => (
            <g key={i}>
              {showGrid && (
                <line
                  x1={pad.left}
                  x2={pad.left + plotW}
                  y1={t.y}
                  y2={t.y}
                  strokeDasharray={gridDash}
                  className={styles.gridLine}
                />
              )}
              <text x={pad.left - 8} y={t.y + 3.5} textAnchor="end" className={styles.axisTick}>
                {compactTick(t.val, unit)}
              </text>
            </g>
          ))}

          {/* SLA breach tail region */}
          {slaX !== null && (
            <>
              <rect
                x={slaX}
                y={pad.top}
                width={Math.max(0, pad.left + plotW - slaX)}
                height={plotH}
                fill={slaColor}
                fillOpacity={0.11}
                className={styles.slaShade}
              />
              <line
                x1={slaX}
                x2={slaX}
                y1={pad.top - 5}
                y2={pad.top + plotH}
                stroke={slaColor}
                className={styles.slaLine}
              />
              <text
                x={pad.left + plotW - slaX < 76 ? slaX - 5 : slaX + 5}
                y={pad.top + 12}
                textAnchor={pad.left + plotW - slaX < 76 ? "end" : "start"}
                className={styles.quantileBadge}
                fill={slaTextColor}
              >
                {config.slaLabel ?? `SLA ${config.slaThreshold}${data.bucketUnit}`}
              </text>
            </>
          )}

          {/* Bars */}
          {data.bins.map((bin, i) => {
            const x = pad.left + i * stepX + barGap / 2
            const h = Math.max(bin.count > 0 ? 2 : 0, (bin.count / yCeiling) * plotH)
            const y = pad.top + plotH - h
            const ctx = { labels: recordLabels(bin.row), value: bin.count, series: bin.label }
            const filtered = isApplied(ctx)
            const dimmed = (hasAnyFilter && !filtered) || (hovered !== null && hovered !== i)
            const rampColor = colorRamp ? sampleDensityHex(colorRamp, (i + 0.5) / Math.max(1, n), resolvedTheme) : null
            const barFill = bin.aboveSla
              ? `url(#${uid}-sla)`
              : rampColor ?? `url(#${uid}-bar)`
            const strokeColor = filtered ? "var(--gamma-ink)" : hovered === i ? (rampColor ?? primaryColor) : "none"
            return (
              <g
                key={bin.index}
                role="button"
                tabIndex={0}
                aria-label={`${bin.label}: ${formatMetric(bin.count, unit, false, widget.options?.decimals)} (${bin.sharePct.toFixed(1)}%)`}
                data-hist-bin={bin.label}
                data-filtered={filtered ? "true" : undefined}
                onMouseEnter={() => setHovered(i)}
                onFocus={() => setHovered(i)}
                onBlur={() => setHovered(null)}
                onClick={() => onContextChange?.(ctx)}
                onKeyDown={(e) => {
                  if (e.key === "Enter" || e.key === " ") {
                    e.preventDefault()
                    onContextChange?.(ctx)
                  }
                }}
              >
                <rect x={pad.left + i * stepX} y={pad.top} width={stepX} height={plotH} fill="transparent" />
                <rect
                  x={x}
                  y={y}
                  width={barW}
                  height={h}
                  rx={barRadius}
                  fill={barFill}
                  fillOpacity={rampColor && !bin.aboveSla ? barFillOpacity : undefined}
                  stroke={strokeColor}
                  strokeWidth={filtered ? 1.8 : hovered === i ? 1.2 : 0}
                  opacity={dimmed ? 0.34 : 1}
                  className={styles.histBar}
                />
                {showValues && bin.count > 0 && (
                  <text
                    x={pad.left + i * stepX + stepX / 2}
                    y={Math.max(pad.top + 10, y - 4)}
                    textAnchor="middle"
                    className={styles.valueCallout}
                  >
                    {compactTick(bin.count, "")}
                  </text>
                )}
                {i % labelStride === 0 && (
                  angleXLabels ? (
                    <text
                      x={pad.left + i * stepX + stepX / 2 + 2}
                      y={pad.top + plotH + 12}
                      textAnchor="end"
                      transform={`rotate(-28 ${pad.left + i * stepX + stepX / 2 + 2} ${pad.top + plotH + 12})`}
                      className={styles.axisTick}
                    >
                      {bin.label}
                    </text>
                  ) : (
                    <text
                      x={pad.left + i * stepX + stepX / 2}
                      y={pad.top + plotH + 15}
                      textAnchor="middle"
                      className={styles.axisTick}
                    >
                      {bin.label}
                    </text>
                  )
                )}
              </g>
            )
          })}

          {/* Baseline ghost curve */}
          {baselinePoints && <polyline points={baselinePoints} className={styles.histBaselineLine} />}

          {/* Quantile vertical markers */}
          {data.quantiles
            .reduce<Array<{ label: string; qx: number; color: string; badgeY: number; stagger: boolean }>>((acc, q) => {
              const qx = pad.left + Math.min(n - 0.08, Math.max(0.08, q.fractionalIndex)) * stepX
              const prev = acc[acc.length - 1]
              const stagger = prev && qx - prev.qx < 26 ? !prev.stagger : false
              acc.push({
                label: q.label,
                qx,
                color: quantileColors[q.label],
                badgeY: stagger ? pad.top - 22 : pad.top - 10,
                stagger,
              })
              return acc
            }, [])
            .map((marker) => (
              <g key={marker.label}>
                <line x1={marker.qx} x2={marker.qx} y1={marker.badgeY + 4} y2={pad.top + plotH} stroke={marker.color} className={styles.quantileLine} />
                <text x={marker.qx} y={marker.badgeY} textAnchor="middle" fill={marker.color} className={styles.quantileBadge}>
                  {marker.label}
                </text>
              </g>
            ))}

          {/* Baseline X axis */}
          <line x1={pad.left} x2={pad.left + plotW} y1={pad.top + plotH} y2={pad.top + plotH} className={styles.axisLine} />
          {config.xLabel && (
            <text x={pad.left + plotW / 2} y={size.height - 6} textAnchor="middle" className={styles.axisTitle}>
              {config.xLabel}
            </text>
          )}
        </svg>

        {activeBin && showTooltip && (
          <VisxFloatingTooltip
            anchorRef={ref}
            anchorX={pad.left + activeBin.index * stepX + stepX / 2}
            anchorY={pad.top + 28}
            canvasWidth={size.width}
            canvasHeight={size.height}
            hasSubChart={Boolean(tooltipView)}
            maxWidth={widget.options?.tooltipMaxWidth}
            placement={widget.options?.tooltipPlacement}
            offset={widget.options?.tooltipOffset}
          >
            <div className={styles.tooltipTitle}>
              {widget.options?.tooltipTitle ? `${widget.options.tooltipTitle} · ${activeBin.label}` : activeBin.label}
            </div>
            <div className={styles.tooltipRows}>
              <span className={styles.tooltipKey}>{widget.options?.tooltipValueLabel || "Observations"}</span>
              <span className={styles.tooltipVal}>{formatMetric(activeBin.count, tipUnit, false, tipDecimals)}</span>
              <span className={styles.tooltipKey}>Share of total</span>
              <span className={styles.tooltipVal}>{activeBin.sharePct.toFixed(1)}%</span>
              <span className={styles.tooltipKey}>Cumulative</span>
              <span className={styles.tooltipVal}>p{Math.min(99.9, activeBin.cumPct).toFixed(1)}</span>
              {activeBin.baseline !== null && (
                <>
                  <span className={styles.tooltipKey}>Prior window</span>
                  <span className={styles.tooltipVal}>{formatMetric(activeBin.baseline, tipUnit, false, tipDecimals)}</span>
                </>
              )}
              {activeBin.aboveSla && (
                <>
                  <span className={styles.tooltipKey}>SLA status</span>
                  <span className={styles.tooltipVal} style={{ color: slaTextColor }}>Above SLA tail</span>
                </>
              )}
            </div>
            {tooltipView && (
              <div className={styles.tooltipSubWrap}>
                <TooltipSubWidget
                  view={tooltipView}
                  series={{ name: activeBin.label, labels: recordLabels(activeBin.row), points: [] }}
                  point={{ timestamp: Number.NaN, value: activeBin.count }}
                  unit={unit}
                  color={activeBin.aboveSla ? slaColor : primaryColor}
                />
              </div>
            )}
          </VisxFloatingTooltip>
        )}
      </div>

      <div className={styles.footer}>
        <div className={styles.summaryStats}>
          {data.quantiles.map((q) => (
            <span key={q.label} className={styles.statChip}>
              <i className={styles.legendSwatch} style={{ background: quantileColors[q.label] }} />
              {q.label}: {q.binLabel}
            </span>
          ))}
          {data.hasBaseline && (
            <span>- - Prior baseline</span>
          )}
        </div>
        <div className={styles.summaryStats}>
          <span>n = {compactTick(data.totalCount, "")}</span>
          {data.aboveSlaPct !== null && (
            <span className={`${styles.statChip} ${data.aboveSlaPct > 1 ? styles.statChipCritical : ""}`}>
              {data.aboveSlaPct.toFixed(2)}% above SLA
            </span>
          )}
        </div>
      </div>
    </div>
  )
}

// ===========================================================================
// 2. Box & Whisker Distribution Plot (Visx BoxPlot)
// ===========================================================================
export function BoxPlotChart({ widget, result, embedded, onContextChange }: WidgetRendererProps) {
  const { ref, size } = useElementSize<HTMLDivElement>({ width: 580, height: 240 })
  const isApplied = useAppliedFilter()
  const [hovered, setHovered] = useState<number | null>(null)
  const frame = result.records

  const parsed = useMemo(() => {
    if (!frame?.rows.length) return undefined
    return {
      config: boxPlotConfig.parse(widget.config ?? {}),
      data: extractBoxPlotData(frame, widget.config),
    }
  }, [frame, widget.config])

  if (!parsed || parsed.data.items.length === 0) {
    return <EmptyState />
  }

  const { data } = parsed
  const roughStepX = Math.max(80, size.width - 50 - 16) / Math.max(1, data.items.length)
  const angleXLabels = roughStepX < 92 || data.items.some((item) => item.category.length * 6.1 > roughStepX - 6)
  const pad = { top: 20, right: 16, bottom: angleXLabels ? 50 : 32, left: 50 }
  const plotW = Math.max(80, size.width - pad.left - pad.right)
  const plotH = Math.max(80, size.height - pad.top - pad.bottom)
  const [domLo, domHi] = data.domain
  const span = Math.max(1e-9, domHi - domLo)
  const yOf = (v: number) => pad.top + plotH * (1 - (v - domLo) / span)
  const stepX = plotW / data.items.length
  const boxW = Math.max(14, Math.min(44, stepX * 0.44))
  const unit = widget.unit || data.unit
  const showGrid = widget.options?.showGrid !== false
  const gridDash = gridDashArray(widget.options?.gridStyle)
  const thresholds = widget.options?.thresholds
  const boxRadius = widget.options?.barRadius ?? 3.5
  const boxFillOpacity = widget.options?.fillOpacity ?? 0.22
  const strokeW = widget.options?.lineWidth ?? 1.6
  const showOutliers = widget.options?.showPoints !== false
  const showValues = widget.options?.showValues === true
  const showTooltip = widget.options?.showTooltip !== false
  const tooltipView = !embedded ? widget.options?.tooltipView : undefined
  const tipUnit = widget.options?.tooltipShowUnit === false ? "" : unit
  const tipDecimals = widget.options?.tooltipDecimals ?? widget.options?.decimals
  const slaColor = resolveToneColor("critical", "var(--gamma-danger)", thresholds)
  const slaTextColor = resolveTierTextColor(thresholds, "critical", "var(--gamma-status-critical-text)")
  const colorForItem = (item: (typeof data.items)[number], idx: number) =>
    widget.options?.seriesColorMode === "index"
      ? seriesSlot(idx, widget.options?.palette)
      : resolveToneColor(item.status, seriesSlot(idx, widget.options?.palette), thresholds)

  const hasAnyFilter = data.items.some((item) =>
    isApplied({ labels: recordLabels(item.row), value: item.median, series: item.category }),
  )
  const activeItem = hovered !== null ? data.items[hovered] : null

  return (
    <div className={styles.root} data-visx-chart="box-plot">
      <div ref={ref} className={styles.canvasWrap} onMouseLeave={() => setHovered(null)}>
        <svg className={styles.svg} viewBox={`0 0 ${size.width} ${size.height}`} role="img" aria-label={widget.title}>
          {data.ticks.map((t, i) => {
            const y = yOf(t)
            return (
              <g key={i}>
                {showGrid && (
                  <line
                    x1={pad.left}
                    x2={pad.left + plotW}
                    y1={y}
                    y2={y}
                    strokeDasharray={gridDash}
                    className={styles.gridLine}
                  />
                )}
                <text x={pad.left - 8} y={y + 3.5} textAnchor="end" className={styles.axisTick}>
                  {compactTick(t, unit)}
                </text>
              </g>
            )
          })}

          {data.slaThreshold !== undefined && (
            <g>
              <line
                x1={pad.left}
                x2={pad.left + plotW}
                y1={yOf(data.slaThreshold)}
                y2={yOf(data.slaThreshold)}
                stroke={slaColor}
                className={styles.slaLine}
              />
              <text
                x={pad.left + plotW - 4}
                y={yOf(data.slaThreshold) - 5}
                textAnchor="end"
                className={styles.quantileBadge}
                fill={slaTextColor}
              >
                {data.slaLabel ?? `SLA ${formatMetric(data.slaThreshold, unit, false, 0)}`}
              </text>
            </g>
          )}

          {data.items.map((item, i) => {
            const cx = pad.left + i * stepX + stepX / 2
            const baseColor = colorForItem(item, i)
            const ctx = { labels: recordLabels(item.row), value: item.median, series: item.category }
            const filtered = isApplied(ctx)
            const dimmed = (hasAnyFilter && !filtered) || (hovered !== null && hovered !== i)

            const yMin = yOf(item.min)
            const yQ1 = yOf(item.q1)
            const yMed = yOf(item.median)
            const yQ3 = yOf(item.q3)
            const yMax = yOf(item.max)

            return (
              <g
                key={item.category}
                role="button"
                tabIndex={0}
                aria-label={`${item.category}: median ${formatMetric(item.median, unit, false, widget.options?.decimals)}, IQR ${formatMetric(item.q1, unit, false, 1)}–${formatMetric(item.q3, unit, false, 1)}`}
                data-box-category={item.category}
                data-filtered={filtered ? "true" : undefined}
                className={`${styles.boxGroup} ${dimmed ? styles.boxGroupDimmed : ""} ${hovered === i || filtered ? styles.boxGroupActive : ""}`}
                onMouseEnter={() => setHovered(i)}
                onFocus={() => setHovered(i)}
                onBlur={() => setHovered(null)}
                onClick={() => onContextChange?.(ctx)}
                onKeyDown={(e) => {
                  if (e.key === "Enter" || e.key === " ") {
                    e.preventDefault()
                    onContextChange?.(ctx)
                  }
                }}
              >
                <rect x={pad.left + i * stepX} y={pad.top} width={stepX} height={plotH} fill="transparent" />
                {/* Whisker stem */}
                <line x1={cx} x2={cx} y1={yMax} y2={yMin} stroke={baseColor} strokeWidth={strokeW} />
                {/* Min / Max caps */}
                <line x1={cx - boxW * 0.34} x2={cx + boxW * 0.34} y1={yMax} y2={yMax} stroke={baseColor} strokeWidth={strokeW} />
                <line x1={cx - boxW * 0.34} x2={cx + boxW * 0.34} y1={yMin} y2={yMin} stroke={baseColor} strokeWidth={strokeW} />
                {/* IQR Box */}
                <rect
                  x={cx - boxW / 2}
                  y={Math.min(yQ3, yQ1)}
                  width={boxW}
                  height={Math.max(4, Math.abs(yQ1 - yQ3))}
                  rx={boxRadius}
                  fill={baseColor}
                  fillOpacity={boxFillOpacity}
                  stroke={filtered ? "var(--gamma-ink)" : baseColor}
                  strokeWidth={filtered ? strokeW + 0.6 : strokeW}
                  className={styles.boxRect}
                />
                {/* Median bar */}
                <line x1={cx - boxW / 2} x2={cx + boxW / 2} y1={yMed} y2={yMed} stroke={baseColor} strokeWidth={Math.max(2.2, strokeW + 1)} />
                {showValues && (
                  <text
                    x={cx + boxW / 2 + 4}
                    y={yMed + 3}
                    textAnchor="start"
                    className={styles.valueCallout}
                  >
                    {compactTick(item.median, unit)}
                  </text>
                )}
                {/* Mean diamond */}
                {item.mean !== null && (
                  <polygon
                    points={`${cx},${yOf(item.mean) - 4} ${cx + 4},${yOf(item.mean)} ${cx},${yOf(item.mean) + 4} ${cx - 4},${yOf(item.mean)}`}
                    fill="var(--gamma-surface)"
                    stroke={baseColor}
                    strokeWidth={strokeW}
                  />
                )}
                {/* Outlier dots */}
                {showOutliers &&
                  item.outliers.map((val, oIdx) => (
                    <circle
                      key={oIdx}
                      cx={cx + ((oIdx % 3) - 1) * 3.5}
                      cy={yOf(val)}
                      r={3.2}
                      fill={baseColor}
                      fillOpacity={0.88}
                      stroke="var(--gamma-surface)"
                      strokeWidth={1.35}
                    />
                  ))}
                {/* Category label */}
                {angleXLabels ? (
                  <text
                    x={cx + 3}
                    y={pad.top + plotH + 13}
                    textAnchor="end"
                    transform={`rotate(-24 ${cx + 3} ${pad.top + plotH + 13})`}
                    className={styles.axisTick}
                  >
                    {truncateText(item.category, 18)}
                  </text>
                ) : (
                  <text x={cx} y={pad.top + plotH + 17} textAnchor="middle" className={styles.axisTick}>
                    {truncateText(item.category, 16)}
                  </text>
                )}
              </g>
            )
          })}

          <line x1={pad.left} x2={pad.left + plotW} y1={pad.top + plotH} y2={pad.top + plotH} className={styles.axisLine} />
        </svg>

        {activeItem && showTooltip && (
          <VisxFloatingTooltip
            anchorRef={ref}
            anchorX={pad.left + hovered! * stepX + stepX / 2}
            anchorY={yOf(activeItem.q3)}
            canvasWidth={size.width}
            canvasHeight={size.height}
            hasSubChart={Boolean(tooltipView)}
            maxWidth={widget.options?.tooltipMaxWidth}
            placement={widget.options?.tooltipPlacement}
            offset={widget.options?.tooltipOffset}
          >
            <div className={styles.tooltipTitle}>
              {widget.options?.tooltipTitle ? `${widget.options.tooltipTitle} · ${activeItem.category}` : activeItem.category}
            </div>
            <div className={styles.tooltipRows}>
              <span className={styles.tooltipKey}>Max whisker</span>
              <span className={styles.tooltipVal}>{formatMetric(activeItem.max, tipUnit, false, tipDecimals)}</span>
              <span className={styles.tooltipKey}>Q3 (75th)</span>
              <span className={styles.tooltipVal}>{formatMetric(activeItem.q3, tipUnit, false, tipDecimals)}</span>
              <span className={styles.tooltipKey}>{widget.options?.tooltipValueLabel || "Median (p50)"}</span>
              <span className={styles.tooltipVal}>{formatMetric(activeItem.median, tipUnit, false, tipDecimals)}</span>
              <span className={styles.tooltipKey}>Q1 (25th)</span>
              <span className={styles.tooltipVal}>{formatMetric(activeItem.q1, tipUnit, false, tipDecimals)}</span>
              <span className={styles.tooltipKey}>Min whisker</span>
              <span className={styles.tooltipVal}>{formatMetric(activeItem.min, tipUnit, false, tipDecimals)}</span>
              {activeItem.mean !== null && (
                <>
                  <span className={styles.tooltipKey}>Mean (◇)</span>
                  <span className={styles.tooltipVal}>{formatMetric(activeItem.mean, tipUnit, false, tipDecimals)}</span>
                </>
              )}
              {activeItem.outliers.length > 0 && (
                <>
                  <span className={styles.tooltipKey}>Outliers ({activeItem.outliers.length})</span>
                  <span className={styles.tooltipVal}>max {formatMetric(Math.max(...activeItem.outliers), tipUnit, false, 1)}</span>
                </>
              )}
            </div>
            {tooltipView && (
              <div className={styles.tooltipSubWrap}>
                <TooltipSubWidget
                  view={tooltipView}
                  series={{ name: activeItem.category, labels: recordLabels(activeItem.row), points: [] }}
                  point={{ timestamp: Number.NaN, value: activeItem.median }}
                  unit={unit}
                  color={colorForItem(activeItem, hovered!)}
                />
              </div>
            )}
            {widget.selectionBindings?.length ? <div className={styles.tooltipHint}>Click box to filter dashboard</div> : null}
          </VisxFloatingTooltip>
        )}
      </div>

      <div className={styles.footer}>
        <div className={styles.summaryStats}>
          <span>Box = Q1–Q3 · Bar = Median · ◇ = Mean · ● = Outliers</span>
        </div>
        <span>{data.items.length} groups</span>
      </div>
    </div>
  )
}

// ===========================================================================
// 3. Scatter & Bubble Quadrant Plot (Visx Dots + Log/Linear Scales)
// ===========================================================================
export function ScatterQuadrantChart({ widget, result, embedded, onContextChange }: WidgetRendererProps) {
  const { resolvedTheme } = useInsightsTheme()
  const { ref, size } = useElementSize<HTMLDivElement>({ width: 580, height: 260 })
  const isApplied = useAppliedFilter()
  const [hoveredId, setHoveredId] = useState<string | null>(null)
  const frame = result.records

  const parsed = useMemo(() => {
    if (!frame?.rows.length) return undefined
    return {
      config: scatterQuadrantConfig.parse(widget.config ?? {}),
      data: extractScatterQuadrantData(frame, widget.config),
    }
  }, [frame, widget.config])

  if (!parsed || parsed.data.points.length === 0) {
    return <EmptyState />
  }

  const { data } = parsed
  const pad = { top: 22, right: 20, bottom: 40, left: 54 }
  const plotW = Math.max(80, size.width - pad.left - pad.right)
  const plotH = Math.max(80, size.height - pad.top - pad.bottom)
  const xOf = (nx: number) => pad.left + nx * plotW
  const yOf = (ny: number) => pad.top + (1 - ny) * plotH
  const splitX = xOf(data.xSplitPos)
  const splitY = yOf(data.ySplitPos)

  const showGrid = widget.options?.showGrid !== false
  const gridDash = gridDashArray(widget.options?.gridStyle)
  const thresholds = widget.options?.thresholds
  const colorRamp = widget.options?.colorRamp
  const bubbleFillOpacity = widget.options?.fillOpacity ?? 0.62
  const bubbleStrokeWidth = widget.options?.lineWidth ?? 1.5
  const showLabelsOpt = widget.options?.showLabels
  const showValues = widget.options?.showValues === true
  const showTooltip = widget.options?.showTooltip !== false
  const tooltipView = !embedded ? widget.options?.tooltipView : undefined
  const tipDecimals = widget.options?.tooltipDecimals ?? widget.options?.decimals ?? 1

  const hotWashColor = colorRamp
    ? sampleDensityHex(colorRamp, 0.88, resolvedTheme)
    : resolveToneColor("critical", "var(--gamma-danger)", thresholds)
  const hotLabelColor = colorRamp
    ? sampleDensityHex(colorRamp, 0.9, resolvedTheme)
    : resolveTierTextColor(thresholds, "critical", "var(--gamma-status-critical-text)")

  const sortedPoints = [...data.points].sort((a, b) => b.radius - a.radius)
  const colorForPoint = (pt: (typeof data.points)[number], idx: number) => {
    if (colorRamp) {
      const score = Math.max(0.08, Math.min(0.96, (pt.nx + pt.ny) / 2))
      return sampleDensityHex(colorRamp, score, resolvedTheme)
    }
    if (widget.options?.seriesColorMode === "index") {
      return seriesSlot(idx, widget.options?.palette)
    }
    return resolveToneColor(pt.colorValue, seriesSlot(idx, widget.options?.palette), thresholds)
  }

  const hasAnyFilter = data.points.some((p) => isApplied({ labels: recordLabels(p.row), value: p.y, series: p.label }))
  const activeIdx = hoveredId ? sortedPoints.findIndex((p) => p.id === hoveredId) : -1
  const activePoint = activeIdx >= 0 ? sortedPoints[activeIdx] : null
  const activeColor = activePoint ? colorForPoint(activePoint, activeIdx) : undefined

  return (
    <div className={styles.root} data-visx-chart="scatter-quadrant">
      <div ref={ref} className={styles.canvasWrap} onMouseLeave={() => setHoveredId(null)}>
        <svg className={styles.svg} viewBox={`0 0 ${size.width} ${size.height}`} role="img" aria-label={widget.title}>
          {/* Top-right priority quadrant subtle wash */}
          <rect
            x={splitX}
            y={pad.top}
            width={Math.max(0, pad.left + plotW - splitX)}
            height={Math.max(0, splitY - pad.top)}
            fill={hotWashColor}
            fillOpacity={0.075}
            className={styles.quadrantHot}
          />

          {/* Grid lines */}
          {data.xTicks.map((t, i) => {
            const x = xOf(t.pos)
            return (
              <g key={`x-${i}`}>
                {showGrid && (
                  <line
                    x1={x}
                    x2={x}
                    y1={pad.top}
                    y2={pad.top + plotH}
                    strokeDasharray={gridDash}
                    className={styles.gridLine}
                  />
                )}
                <text x={x} y={pad.top + plotH + 15} textAnchor="middle" className={styles.axisTick}>
                  {compactTick(t.value, data.xUnit)}
                </text>
              </g>
            )
          })}
          {data.yTicks.map((t, i) => {
            const y = yOf(t.pos)
            return (
              <g key={`y-${i}`}>
                {showGrid && (
                  <line
                    x1={pad.left}
                    x2={pad.left + plotW}
                    y1={y}
                    y2={y}
                    strokeDasharray={gridDash}
                    className={styles.gridLine}
                  />
                )}
                <text x={pad.left - 8} y={y + 3.5} textAnchor="end" className={styles.axisTick}>
                  {compactTick(t.value, data.yUnit)}
                </text>
              </g>
            )
          })}

          {/* Quadrant dividers & labels */}
          <line
            x1={splitX}
            x2={splitX}
            y1={pad.top}
            y2={pad.top + plotH}
            strokeDasharray={gridDash}
            className={styles.quadrantDivider}
          />
          <line
            x1={pad.left}
            x2={pad.left + plotW}
            y1={splitY}
            y2={splitY}
            strokeDasharray={gridDash}
            className={styles.quadrantDivider}
          />
          <text
            x={pad.left + plotW - 6}
            y={pad.top + 13}
            textAnchor="end"
            fill={hotLabelColor}
            className={`${styles.quadrantLabel} ${styles.quadrantLabelHot}`}
          >
            {data.quadrantLabels[0]}
          </text>
          <text x={pad.left + 6} y={pad.top + 13} textAnchor="start" className={styles.quadrantLabel}>
            {data.quadrantLabels[1]}
          </text>
          <text x={pad.left + plotW - 6} y={pad.top + plotH - 6} textAnchor="end" className={styles.quadrantLabel}>
            {data.quadrantLabels[2]}
          </text>
          <text x={pad.left + 6} y={pad.top + plotH - 6} textAnchor="start" className={styles.quadrantLabel}>
            {data.quadrantLabels[3]}
          </text>

          {/* Active point crosshairs */}
          {activePoint && (
            <>
              <line x1={xOf(activePoint.nx)} x2={xOf(activePoint.nx)} y1={pad.top} y2={pad.top + plotH} className={styles.crosshair} />
              <line x1={pad.left} x2={pad.left + plotW} y1={yOf(activePoint.ny)} y2={yOf(activePoint.ny)} className={styles.crosshair} />
            </>
          )}

          {/* Bubbles (largest behind smallest so small bubbles stay clickable) */}
          {(() => {
            const labelInputs = sortedPoints.flatMap((pt) => {
              const ctx = { labels: recordLabels(pt.row), value: pt.y, series: pt.label }
              const filtered = isApplied(ctx)
              const isHover = hoveredId === pt.id
              const showText =
                showLabelsOpt === true
                  ? true
                  : showLabelsOpt === false
                    ? isHover || filtered
                    : isHover || filtered || pt.quadrant === "topRight" || data.points.length <= 10
              if (!showText) return []
              const labelBase = truncateText(pt.label, 18)
              const labelWithValue = showValues ? `${labelBase} (${compactTick(pt.y, data.yUnit)})` : labelBase
              const priority = (isHover ? 2000 : 0) + (filtered ? 1000 : 0) + (pt.quadrant === "topRight" ? 200 : 0) + pt.radius
              return [
                {
                  id: pt.id,
                  cx: xOf(pt.nx),
                  cy: yOf(pt.ny),
                  radius: isHover ? pt.radius + 1.5 : pt.radius,
                  text: labelWithValue,
                  priority,
                  forceShow: isHover || filtered || showLabelsOpt === true,
                },
              ]
            })

            const labelPlacements = placeScatterLabels(labelInputs, {
              left: pad.left,
              top: pad.top,
              right: pad.left + plotW,
              bottom: pad.top + plotH,
              splitX,
              splitY,
            })

            return (
              <>
                {sortedPoints.map((pt, idx) => {
                  const cx = xOf(pt.nx)
                  const cy = yOf(pt.ny)
                  const color = colorForPoint(pt, idx)
                  const ctx = { labels: recordLabels(pt.row), value: pt.y, series: pt.label }
                  const filtered = isApplied(ctx)
                  const isHover = hoveredId === pt.id
                  const dimmed = (hasAnyFilter && !filtered) || (hoveredId !== null && !isHover)

                  return (
                    <g
                      key={pt.id}
                      role="button"
                      tabIndex={0}
                      aria-label={`${pt.label}: ${data.xLabel} ${formatMetric(pt.x, data.xUnit, false, 1)}, ${data.yLabel} ${formatMetric(pt.y, data.yUnit, false, 1)}`}
                      data-scatter-point={pt.label}
                      data-filtered={filtered ? "true" : undefined}
                      className={`${styles.bubbleGroup} ${dimmed ? styles.bubbleDimmed : ""}`}
                      onMouseEnter={() => setHoveredId(pt.id)}
                      onFocus={() => setHoveredId(pt.id)}
                      onBlur={() => setHoveredId(null)}
                      onClick={() => onContextChange?.(ctx)}
                      onKeyDown={(e) => {
                        if (e.key === "Enter" || e.key === " ") {
                          e.preventDefault()
                          onContextChange?.(ctx)
                        }
                      }}
                    >
                      {(isHover || filtered) && (
                        <circle cx={cx} cy={cy} r={pt.radius + 4} fill="none" stroke={color} strokeOpacity={0.45} strokeWidth={2} />
                      )}
                      <circle
                        cx={cx}
                        cy={cy}
                        r={isHover ? pt.radius + 1.5 : pt.radius}
                        fill={color}
                        fillOpacity={isHover || filtered ? Math.min(1, bubbleFillOpacity + 0.24) : bubbleFillOpacity}
                        stroke={filtered ? "var(--gamma-ink)" : color}
                        strokeWidth={filtered ? bubbleStrokeWidth + 0.6 : bubbleStrokeWidth}
                        className={styles.bubbleCircle}
                      />
                    </g>
                  )
                })}

                {/* Collision-avoided label layer painted above all bubbles */}
                {sortedPoints.map((pt) => {
                  const placed = labelPlacements.get(pt.id)
                  if (!placed || placed.hidden) return null
                  const ctx = { labels: recordLabels(pt.row), value: pt.y, series: pt.label }
                  const filtered = isApplied(ctx)
                  const isHover = hoveredId === pt.id
                  const dimmed = (hasAnyFilter && !filtered) || (hoveredId !== null && !isHover)
                  return (
                    <text
                      key={`lbl-${pt.id}`}
                      x={placed.x}
                      y={placed.y}
                      textAnchor={placed.textAnchor}
                      className={`${styles.bubbleLabel} ${dimmed ? styles.bubbleDimmed : ""}`}
                    >
                      {placed.text}
                    </text>
                  )
                })}
              </>
            )
          })()}

          {/* Axes & titles */}
          <line x1={pad.left} x2={pad.left + plotW} y1={pad.top + plotH} y2={pad.top + plotH} className={styles.axisLine} />
          <line x1={pad.left} x2={pad.left} y1={pad.top} y2={pad.top + plotH} className={styles.axisLine} />
          <text x={pad.left + plotW / 2} y={size.height - 6} textAnchor="middle" className={styles.axisTitle}>
            {data.xScale === "log" && !/\blog\b/i.test(data.xLabel) ? `${data.xLabel} (log)` : data.xLabel}
          </text>
          <text
            x={13}
            y={pad.top + plotH / 2}
            textAnchor="middle"
            transform={`rotate(-90 13 ${pad.top + plotH / 2})`}
            className={styles.axisTitle}
          >
            {data.yScale === "log" && !/\blog\b/i.test(data.yLabel) ? `${data.yLabel} (log)` : data.yLabel}
          </text>
        </svg>

        {activePoint && showTooltip && (
          <VisxFloatingTooltip
            anchorRef={ref}
            anchorX={xOf(activePoint.nx)}
            anchorY={yOf(activePoint.ny)}
            canvasWidth={size.width}
            canvasHeight={size.height}
            hasSubChart={Boolean(tooltipView)}
            maxWidth={widget.options?.tooltipMaxWidth}
            placement={widget.options?.tooltipPlacement}
            offset={widget.options?.tooltipOffset}
          >
            <div className={styles.tooltipTitle}>
              {widget.options?.tooltipTitle ? `${widget.options.tooltipTitle} · ${activePoint.label}` : activePoint.label}
            </div>
            {activePoint.group && <div className={styles.tooltipSub}>{activePoint.group}</div>}
            <div className={styles.tooltipRows}>
              <span className={styles.tooltipKey}>{data.xLabel}</span>
              <span className={styles.tooltipVal}>{formatMetric(activePoint.x, widget.options?.tooltipShowUnit === false ? "" : data.xUnit, false, tipDecimals)}</span>
              <span className={styles.tooltipKey}>{widget.options?.tooltipValueLabel || data.yLabel}</span>
              <span className={styles.tooltipVal}>{formatMetric(activePoint.y, widget.options?.tooltipShowUnit === false ? "" : data.yUnit, false, tipDecimals)}</span>
              {activePoint.size !== null && (
                <>
                  <span className={styles.tooltipKey}>{data.sizeLabel || "Size"}</span>
                  <span className={styles.tooltipVal}>{formatMetric(activePoint.size, widget.options?.tooltipShowUnit === false ? "" : data.sizeUnit, false, tipDecimals)}</span>
                </>
              )}
              {activePoint.colorValue !== null && (
                <>
                  <span className={styles.tooltipKey}>State / Signal</span>
                  <span className={styles.tooltipVal}>{String(activePoint.colorValue)}</span>
                </>
              )}
            </div>
            {tooltipView && (
              <div className={styles.tooltipSubWrap}>
                <TooltipSubWidget
                  view={tooltipView}
                  series={{ name: activePoint.label, labels: recordLabels(activePoint.row), points: [] }}
                  point={{ timestamp: Number.NaN, value: activePoint.y }}
                  unit={data.yUnit || widget.unit || ""}
                  color={activeColor}
                />
              </div>
            )}
            {widget.selectionBindings?.length ? <div className={styles.tooltipHint}>Click bubble to filter by table</div> : null}
          </VisxFloatingTooltip>
        )}
      </div>

      <div className={styles.footer}>
        <div className={styles.summaryStats}>
          {data.sizeLabel ? (
            <span className={styles.sizeLegend}>
              <svg className={styles.sizeLegendSvg} width="20" height="16" viewBox="0 0 20 16" aria-hidden="true">
                <circle cx="10" cy="8.5" r="7" fill="var(--gamma-muted)" fillOpacity="0.12" stroke="var(--gamma-muted)" strokeWidth="1" />
                <circle cx="10" cy="10.5" r="5" fill="var(--gamma-muted)" fillOpacity="0.14" stroke="var(--gamma-muted)" strokeWidth="1" />
                <circle cx="10" cy="12.5" r="3" fill="var(--gamma-muted)" fillOpacity="0.2" stroke="var(--gamma-muted)" strokeWidth="1" />
              </svg>
              <span>
                Bubble size = {data.sizeLabel}
                {data.sizeDomain
                  ? ` (${compactTick(data.sizeDomain[0], data.sizeUnit)}–${compactTick(data.sizeDomain[1], data.sizeUnit)}${data.sizeUnit && data.sizeUnit !== "%" ? ` ${data.sizeUnit}` : ""})`
                  : ""}
              </span>
            </span>
          ) : (
            <span>Quadrant scatter</span>
          )}
          <span>· Split at {compactTick(data.xSplit, data.xUnit)} × {compactTick(data.ySplit, data.yUnit)}</span>
        </div>
        <span>{data.points.length} items</span>
      </div>
    </div>
  )
}

// ===========================================================================
// 4. Lock-Chain & Hierarchy Tree (Visx Tree + Curved Bézier Links)
// ===========================================================================
export function LockTreeChart({ widget, result, embedded, onContextChange }: WidgetRendererProps) {
  const { ref, size } = useElementSize<HTMLDivElement>({ width: 640, height: 260 })
  const isApplied = useAppliedFilter()
  const [hoveredId, setHoveredId] = useState<string | null>(null)
  const frame = result.records

  const parsed = useMemo(() => {
    if (!frame?.rows.length) return undefined
    return {
      config: lockTreeConfig.parse(widget.config ?? {}),
      data: extractLockTreeData(frame, widget.config),
    }
  }, [frame, widget.config])

  const hoveredNode = hoveredId && parsed ? parsed.data.nodes.find((n) => n.id === hoveredId) ?? null : null
  const highlightIds = useMemo(() => {
    if (!hoveredNode) return null
    return new Set([...hoveredNode.ancestors, ...hoveredNode.descendants])
  }, [hoveredNode])

  if (!parsed || parsed.data.nodes.length === 0) {
    return <EmptyState />
  }

  const { data } = parsed
  const pipelineStyle = widget.options?.pipelineStyle ?? "editorial"
  const curve = widget.options?.curve ?? "monotone"
  const linkWidth = widget.options?.lineWidth ?? 2.4
  const thresholds = widget.options?.thresholds
  const showGrid = widget.options?.showGrid === true
  const gridDash = gridDashArray(widget.options?.gridStyle)
  const showTooltip = widget.options?.showTooltip !== false
  const tooltipView = !embedded ? widget.options?.tooltipView : undefined
  const tipDecimals = widget.options?.tooltipDecimals ?? widget.options?.decimals ?? 1

  const depthCols = Math.max(1, data.maxDepth + 1)
  const availCardW = depthCols === 1 ? 250 : Math.floor((size.width - 36 - (depthCols - 1) * 38) / depthCols)
  const cardW = Math.min(238, Math.max(146, availCardW))
  let minNormDy = 1
  for (let i = 0; i < data.nodes.length; i++) {
    for (let j = i + 1; j < data.nodes.length; j++) {
      if (data.nodes[i].depth === data.nodes[j].depth) {
        const dy = Math.abs(data.nodes[i].y - data.nodes[j].y)
        if (dy > 1e-4 && dy < minNormDy) minNormDy = dy
      }
    }
  }
  const desiredCardH = pipelineStyle === "compact" ? 40 : 54
  const maxSafeCardH = minNormDy < 1 ? Math.floor(((size.height - 16) * minNormDy - 8) / (1 + minNormDy)) : desiredCardH
  const cardH = Math.max(36, Math.min(desiredCardH, maxSafeCardH))
  const compactCard = pipelineStyle === "compact" || cardH < 48
  const cardRx = pipelineStyle === "compact" ? 16 : pipelineStyle === "flow" ? 10 : 8
  const pad = { top: cardH / 2 + 8, right: cardW / 2 + 14, bottom: cardH / 2 + 8, left: cardW / 2 + 14 }
  const plotW = Math.max(100, size.width - pad.left - pad.right)
  const plotH = Math.max(90, size.height - pad.top - pad.bottom)

  const xOf = (nx: number) => pad.left + nx * plotW
  const yOf = (ny: number) => pad.top + ny * plotH

  const unit = widget.unit || data.valueUnit
  const tipUnit = widget.options?.tooltipShowUnit === false ? "" : unit
  const rootColor = resolveToneColor("critical", "var(--gamma-danger)", thresholds)
  const rootTextColor = resolveTierTextColor(thresholds, "critical", "var(--gamma-status-critical-text)")
  const blockedColor = resolveToneColor("warning", "var(--gamma-status-warning)", thresholds)
  const colorForNode = (node: (typeof data.nodes)[number]) =>
    widget.options?.seriesColorMode === "index"
      ? seriesSlot(node.depth, widget.options?.palette)
      : resolveToneColor(node.status, node.isRoot ? rootColor : blockedColor, thresholds)
  const colorForLink = (link: (typeof data.links)[number]) =>
    widget.options?.seriesColorMode === "index"
      ? seriesSlot(1, widget.options?.palette)
      : resolveToneColor(link.status, blockedColor, thresholds)
  const depthColumns = showGrid
    ? Array.from(new Set(data.nodes.map((node) => Number(node.x.toFixed(3)))))
    : []

  return (
    <div className={styles.root} data-visx-chart="lock-tree" data-pipeline-style={pipelineStyle}>
      <div ref={ref} className={styles.canvasWrap} onMouseLeave={() => setHoveredId(null)}>
        <svg className={styles.svg} viewBox={`0 0 ${size.width} ${size.height}`} role="img" aria-label={widget.title}>
          {/* Optional depth guide lines */}
          {depthColumns.map((nx, idx) => (
            <line
              key={idx}
              x1={xOf(nx)}
              x2={xOf(nx)}
              y1={pad.top - 12}
              y2={pad.top + plotH + 12}
              strokeDasharray={gridDash}
              className={styles.gridLine}
            />
          ))}

          {/* Hierarchy links */}
          {data.links.map((link) => {
            const sx = xOf(link.sourceX) + cardW / 2
            const sy = yOf(link.sourceY)
            const tx = xOf(link.targetX) - cardW / 2
            const ty = yOf(link.targetY)
            const d = buildLinkPath(sx, sy, tx, ty, curve)
            const color = colorForLink(link)
            const inChain = !highlightIds || (highlightIds.has(link.sourceId) && highlightIds.has(link.targetId))
            return (
              <g key={link.id} className={!inChain ? styles.treeLinkDimmed : undefined}>
                <path d={d} stroke={color} strokeOpacity={pipelineStyle === "flow" ? 0.5 : 0.35} strokeWidth={linkWidth} className={styles.treeLink} />
                <path
                  d={d}
                  stroke={color}
                  strokeWidth={Math.max(1.5, linkWidth * 0.82)}
                  className={`${styles.treeLinkPulse} ${pipelineStyle === "flow" ? styles.treeLinkFlow : ""}`}
                />
              </g>
            )
          })}

          {/* Hierarchy node cards */}
          {data.nodes.map((node) => {
            const cx = xOf(node.x)
            const cy = yOf(node.y)
            const color = colorForNode(node)
            const ctx = { labels: recordLabels(node.row), value: node.value ?? undefined, series: node.table ?? node.label }
            const filtered = isApplied(ctx)
            const active = hoveredId === node.id || filtered
            const dimmed = highlightIds !== null && !highlightIds.has(node.id)
            const subParts = [node.mode, node.value !== null ? formatMetric(node.value, unit, false, 1) : null].filter(Boolean)
            const compactMetaParts = [...subParts, node.table].filter(Boolean)
            const titleMaxChars = Math.max(13, Math.floor((cardW - (node.isRoot ? 44 : 18)) / 5.7))
            const metaMaxChars = Math.max(18, Math.floor((cardW - 18) / 5.1))
            const tableMaxChars = Math.max(18, Math.floor((cardW - 18) / 5.3))
            const cardLeft = cx - cardW / 2
            const cardTop = cy - cardH / 2
            const hasWaitBar = data.maxValue > 0 && node.value !== null && node.value > 0
            const barTrackW = Math.max(24, cardW - 18)
            const barFillW = hasWaitBar ? Math.max(4, barTrackW * Math.min(1, (node.value ?? 0) / data.maxValue)) : 0

            return (
              <g
                key={node.id}
                role="button"
                tabIndex={0}
                aria-label={`${node.isRoot ? "Root blocker" : "Waiting session"} ${node.label}${node.mode ? `, ${node.mode}` : ""}`}
                data-tree-node={node.id}
                data-filtered={filtered ? "true" : undefined}
                className={`${styles.treeNode} ${dimmed ? styles.treeNodeDimmed : ""}`}
                onMouseEnter={() => setHoveredId(node.id)}
                onFocus={() => setHoveredId(node.id)}
                onBlur={() => setHoveredId(null)}
                onClick={() => onContextChange?.(ctx)}
                onKeyDown={(e) => {
                  if (e.key === "Enter" || e.key === " ") {
                    e.preventDefault()
                    onContextChange?.(ctx)
                  }
                }}
              >
                {pipelineStyle === "flow" && node.isRoot && (
                  <rect
                    x={cardLeft - 3}
                    y={cardTop - 3}
                    width={cardW + 6}
                    height={cardH + 6}
                    rx={cardRx + 2}
                    fill="none"
                    stroke={color}
                    strokeOpacity={0.35}
                    strokeWidth={1.6}
                  />
                )}
                <rect
                  x={cardLeft}
                  y={cardTop}
                  width={cardW}
                  height={cardH}
                  rx={cardRx}
                  className={`${styles.treeCard} ${active ? styles.treeCardActive : ""}`}
                  style={{ stroke: active ? color : pipelineStyle === "flow" ? color : undefined }}
                />
                {/* Left status stripe */}
                <rect
                  x={cardLeft}
                  y={cardTop}
                  width={pipelineStyle === "compact" ? 3.5 : 4.5}
                  height={cardH}
                  rx={2}
                  fill={color}
                />
                {/* Title */}
                <text
                  x={cardLeft + 10}
                  y={compactCard ? cy - 5 : cy - 11}
                  className={styles.treeNodeTitle}
                >
                  {truncateText(node.label, titleMaxChars)}
                </text>
                {/* Root badge */}
                {node.isRoot && (
                  <text
                    x={cardLeft + cardW - 7}
                    y={compactCard ? cy - 5 : cy - 11}
                    textAnchor="end"
                    className={styles.quantileBadge}
                    fill={rootTextColor}
                  >
                    ROOT
                  </text>
                )}
                {/* Lock mode & wait duration */}
                <text
                  x={cardLeft + 10}
                  y={compactCard ? cy + 8 : cy + 2}
                  className={styles.treeNodeMeta}
                >
                  {truncateText(
                    (compactCard ? compactMetaParts : subParts).join(" · "),
                    metaMaxChars,
                  )}
                </text>
                {/* Table relation on its own crisp row in non-compact modes */}
                {!compactCard && node.table && (
                  <text x={cardLeft + 10} y={cy + 14} className={styles.treeNodeTable}>
                    {truncateText(node.table, tableMaxChars)}
                  </text>
                )}
                {/* Subtle proportional wait-duration progress bar */}
                {hasWaitBar && (
                  <>
                    <rect
                      x={cardLeft + 10}
                      y={cardTop + cardH - 5.5}
                      width={barTrackW}
                      height={2.5}
                      rx={1.25}
                      className={styles.treeBarTrack}
                    />
                    <rect
                      x={cardLeft + 10}
                      y={cardTop + cardH - 5.5}
                      width={barFillW}
                      height={2.5}
                      rx={1.25}
                      fill={color}
                      fillOpacity={0.72}
                      className={styles.treeBarFill}
                    />
                  </>
                )}
              </g>
            )
          })}
        </svg>

        {hoveredNode && showTooltip && (
          <VisxFloatingTooltip
            anchorRef={ref}
            anchorX={xOf(hoveredNode.x) + cardW / 2}
            anchorY={yOf(hoveredNode.y)}
            canvasWidth={size.width}
            canvasHeight={size.height}
            hasSubChart={Boolean(tooltipView)}
            maxWidth={widget.options?.tooltipMaxWidth}
            placement={widget.options?.tooltipPlacement}
            offset={widget.options?.tooltipOffset}
          >
            <div className={styles.tooltipTitle}>
              {widget.options?.tooltipTitle ? `${widget.options.tooltipTitle} · ` : ""}
              {hoveredNode.label} {hoveredNode.isRoot ? "· Root Blocker" : ""}
            </div>
            {hoveredNode.detail && <div className={styles.tooltipSub}>{hoveredNode.detail}</div>}
            <div className={styles.tooltipRows}>
              {hoveredNode.table && (
                <>
                  <span className={styles.tooltipKey}>Table</span>
                  <span className={styles.tooltipVal}>{hoveredNode.table}</span>
                </>
              )}
              {hoveredNode.mode && (
                <>
                  <span className={styles.tooltipKey}>Lock mode</span>
                  <span className={styles.tooltipVal}>{hoveredNode.mode}</span>
                </>
              )}
              {hoveredNode.value !== null && (
                <>
                  <span className={styles.tooltipKey}>{widget.options?.tooltipValueLabel || data.valueLabel || "Wait time"}</span>
                  <span className={styles.tooltipVal}>{formatMetric(hoveredNode.value, tipUnit, false, tipDecimals)}</span>
                </>
              )}
              <span className={styles.tooltipKey}>Downstream blocked</span>
              <span className={styles.tooltipVal}>{hoveredNode.blockedCount} session{hoveredNode.blockedCount === 1 ? "" : "s"}</span>
            </div>
            {tooltipView && (
              <div className={styles.tooltipSubWrap}>
                <TooltipSubWidget
                  view={tooltipView}
                  series={{ name: hoveredNode.label, labels: recordLabels(hoveredNode.row), points: [] }}
                  point={{ timestamp: Number.NaN, value: hoveredNode.value }}
                  unit={unit}
                  color={colorForNode(hoveredNode)}
                />
              </div>
            )}
            {widget.selectionBindings?.length ? <div className={styles.tooltipHint}>Click node to filter by table</div> : null}
          </VisxFloatingTooltip>
        )}
      </div>

      <div className={styles.footer}>
        <div className={styles.summaryStats}>
          <span className={`${styles.statChip} ${styles.statChipCritical}`}>
            {data.rootCount} root blocker{data.rootCount === 1 ? "" : "s"}
          </span>
          <span>→ {data.totalBlocked} blocked session{data.totalBlocked === 1 ? "" : "s"}</span>
        </div>
        <span>Hover any PID to isolate wait chain</span>
      </div>
    </div>
  )
}

// ===========================================================================
// 5. Streamgraph Flow (Visx Streamgraph · d3-shape stackOffsetSilhouette/Wiggle)
// ===========================================================================
export function StreamgraphChart({ widget, result, embedded, onContextChange }: WidgetRendererProps) {
  const timeZone = useDashboardTimeZone()
  const { apply: applyDashboardWindow } = useDashboardWindow()
  const { ref, size } = useElementSize<HTMLDivElement>({ width: 580, height: 240 })
  const [hoveredLayer, setHoveredLayer] = useState<string | null>(null)
  const [scrubIndex, setScrubIndex] = useState<number | null>(null)

  const parsed = useMemo(() => {
    return {
      config: streamgraphConfig.parse(widget.config ?? {}),
      data: extractStreamgraphData(result, widget.config),
    }
  }, [result, widget.config])

  const colors = useMemo(
    () =>
      assignSeriesColors(
        parsed.data.layers.map((l) => ({ name: l.name, labels: l.labels })),
        { mode: widget.options?.seriesColorMode, palette: widget.options?.palette, widgetColor: widget.color },
      ),
    [parsed.data.layers, widget.color, widget.options?.palette, widget.options?.seriesColorMode],
  )

  const { data } = parsed
  const pad = { top: 14, right: 14, bottom: 26, left: 14 }
  const plotW = Math.max(80, size.width - pad.left - pad.right)
  const plotH = Math.max(80, size.height - pad.top - pad.bottom)
  const t0 = data.timestamps[0] ?? 0
  const t1 = data.timestamps[data.timestamps.length - 1] ?? t0
  const tSpan = Math.max(1, t1 - t0)

  const brush = useTimeWindowBrush({
    enabled: !embedded && !!applyDashboardWindow && data.timestamps.length >= 2 && t1 > t0 && plotW > 0,
    revision: result,
    window: { start: t0, end: t1 },
    point: (clientX, clientY) => {
      const box = ref.current?.getBoundingClientRect()
      if (!box) return null
      const localX = clientX - box.left
      const localY = clientY - box.top
      const clampedX = Math.max(pad.left, Math.min(pad.left + plotW, localX))
      const timestamp = t0 + ((clampedX - pad.left) / Math.max(1, plotW)) * tSpan
      const inPlot = localX >= pad.left && localX <= pad.left + plotW && localY >= pad.top && localY <= pad.top + plotH
      return { x: clampedX, y: localY, timestamp, inPlot }
    },
    commit: (candidate) => {
      const start = Math.min(candidate.start, candidate.end)
      const end = Math.max(candidate.start, candidate.end)
      if (end - start < 1000 || !applyDashboardWindow) return false
      applyDashboardWindow({ start, end })
      return true
    },
    onStart: () => setScrubIndex(null),
  })

  if (!data.layers.length || data.timestamps.length < 2) {
    return <EmptyState />
  }

  const ySpan = Math.max(1e-9, data.yMax - data.yMin)

  const xOf = (ts: number) => pad.left + ((ts - t0) / tSpan) * plotW
  const yOf = (v: number) => pad.top + plotH * (1 - (v - data.yMin) / ySpan)

  const tickIndices = [0, 0.25, 0.5, 0.75, 1].map((f) => Math.min(data.timestamps.length - 1, Math.round(f * (data.timestamps.length - 1))))
  const unit = widget.unit || ""
  const tipUnit = widget.options?.tooltipShowUnit === false ? "" : unit
  const tipDecimals = widget.options?.tooltipDecimals ?? widget.options?.decimals
  const showGrid = widget.options?.showGrid !== false
  const gridDash = gridDashArray(widget.options?.gridStyle)
  const baseFillOpacity = widget.options?.fillOpacity ?? 0.82
  const seamWidth = widget.options?.lineWidth ?? 0.9
  const showLegend = widget.options?.showLegend !== false
  const showTooltip = widget.options?.showTooltip !== false
  const tooltipView = !embedded ? widget.options?.tooltipView : undefined

  const handleMouseMove = (e: React.MouseEvent<SVGSVGElement>) => {
    if (brush.active) return
    const rect = e.currentTarget.getBoundingClientRect()
    const relX = e.clientX - rect.left - pad.left
    const frac = Math.max(0, Math.min(1, relX / plotW))
    const idx = Math.min(data.timestamps.length - 1, Math.round(frac * (data.timestamps.length - 1)))
    setScrubIndex(idx)
  }

  const activeTs = !brush.active && scrubIndex !== null ? data.timestamps[scrubIndex] : null
  const scrubX = activeTs !== null ? xOf(activeTs) : null
  const activeLayerIdx = (() => {
    if (hoveredLayer) {
      const i = data.layers.findIndex((l) => l.key === hoveredLayer)
      if (i >= 0) return i
    }
    if (scrubIndex !== null) {
      let best = 0
      let bestVal = -Infinity
      for (let i = 0; i < data.layers.length; i++) {
        const v = data.layers[i].values[scrubIndex] ?? 0
        if (v > bestVal) {
          bestVal = v
          best = i
        }
      }
      return best
    }
    return 0
  })()
  const focusLayer = data.layers[activeLayerIdx]
  const focusColor = colors[activeLayerIdx]?.color ?? seriesSlot(activeLayerIdx, widget.options?.palette)
  const focusSeries = focusLayer
    ? {
        name: focusLayer.name,
        labels: focusLayer.labels,
        points: data.timestamps.map((ts, idx) => ({ timestamp: ts, value: focusLayer.values[idx] ?? null })),
      }
    : undefined

  return (
    <div className={styles.root} data-visx-chart="streamgraph">
      <div
        ref={ref}
        className={styles.canvasWrap}
        {...brush.handlers}
        style={{ cursor: !embedded && applyDashboardWindow ? "crosshair" : undefined }}
        onMouseLeave={() => {
          setHoveredLayer(null)
          setScrubIndex(null)
        }}
      >
        <svg
          className={styles.svg}
          viewBox={`0 0 ${size.width} ${size.height}`}
          role="img"
          aria-label={widget.title}
          onMouseMove={handleMouseMove}
        >
          {/* Vertical time grid */}
          {tickIndices.map((ti, idx) => {
            const x = xOf(data.timestamps[ti])
            return (
              <g key={idx}>
                {showGrid && (
                  <line
                    x1={x}
                    x2={x}
                    y1={pad.top}
                    y2={pad.top + plotH}
                    strokeDasharray={gridDash}
                    className={styles.gridLine}
                  />
                )}
                <text x={x} y={pad.top + plotH + 16} textAnchor="middle" className={styles.axisTick}>
                  {formatTimeTick(data.timestamps[ti], tSpan, timeZone)}
                </text>
              </g>
            )
          })}

          {/* Organic stacked stream layers */}
          {data.layers.map((layer, idx) => {
            const color = colors[idx]?.color ?? seriesSlot(idx, widget.options?.palette)
            const d = buildStreamPath(layer.points, xOf, yOf)
            const dimmed = hoveredLayer !== null && hoveredLayer !== layer.key
            return (
              <path
                key={layer.key}
                d={d}
                fill={color}
                fillOpacity={hoveredLayer === layer.key ? Math.min(1, baseFillOpacity + 0.14) : baseFillOpacity}
                stroke="var(--gamma-surface)"
                strokeOpacity={0.85}
                strokeWidth={seamWidth}
                className={`${styles.streamLayer} ${dimmed ? styles.streamLayerDimmed : ""}`}
                onMouseEnter={() => setHoveredLayer(layer.key)}
                onClick={() => onContextChange?.({ labels: layer.labels, value: layer.latest, series: layer.name })}
              />
            )
          })}

          {/* Quiet inline volume/scale cue */}
          {data.peakTotal > 0 && (
            <text
              x={pad.left + plotW - 4}
              y={pad.top + 10}
              textAnchor="end"
              className={styles.streamScaleCue}
            >
              {data.offset === "expand"
                ? "100% normalized share"
                : `Peak ${formatMetric(data.peakTotal, unit, false, widget.options?.decimals ?? 1)} · Avg ${formatMetric(data.avgTotal, unit, false, widget.options?.decimals ?? 1)}`}
            </text>
          )}

          {/* Scrubber line */}
          {scrubX !== null && (
            <line x1={scrubX} x2={scrubX} y1={pad.top} y2={pad.top + plotH} className={styles.streamScrubber} />
          )}

          {/* Drag-to-zoom time window selection preview */}
          {brush.preview && (
            <rect
              x={Math.min(brush.preview.x1, brush.preview.x2)}
              y={pad.top}
              width={Math.max(2, Math.abs(brush.preview.x2 - brush.preview.x1))}
              height={plotH}
              fill="var(--gamma-accent)"
              fillOpacity={0.14}
              stroke="var(--gamma-accent)"
              strokeOpacity={0.65}
              strokeWidth={1}
              pointerEvents="none"
            />
          )}
        </svg>

        {scrubIndex !== null && activeTs !== null && showTooltip && (
          <VisxFloatingTooltip
            anchorRef={ref}
            anchorX={scrubX!}
            anchorY={pad.top + 16}
            canvasWidth={size.width}
            canvasHeight={size.height}
            hasSubChart={Boolean(tooltipView)}
            maxWidth={widget.options?.tooltipMaxWidth}
            placement={widget.options?.tooltipPlacement}
            offset={widget.options?.tooltipOffset}
          >
            <div className={styles.tooltipTitle}>
              {widget.options?.tooltipTitle
                ? `${widget.options.tooltipTitle} · ${formatTimeTick(activeTs, tSpan, timeZone)}`
                : formatTimeTick(activeTs, tSpan, timeZone)}
            </div>
            <div className={styles.tooltipRows}>
              {data.layers.map((layer, idx) => {
                const color = colors[idx]?.color ?? seriesSlot(idx, widget.options?.palette)
                const val = layer.values[scrubIndex] ?? 0
                const tot = data.totals[scrubIndex] || 1
                const pct = (val / tot) * 100
                return (
                  <div key={layer.key} style={{ display: "contents" }}>
                    <span className={styles.tooltipKey} style={{ display: "inline-flex", alignItems: "center", gap: 5 }}>
                      <i className={styles.legendSwatch} style={{ background: color }} />
                      {layer.name}
                    </span>
                    <span className={styles.tooltipVal}>
                      {formatMetric(val, tipUnit, false, tipDecimals)} ({pct.toFixed(0)}%)
                    </span>
                  </div>
                )
              })}
            </div>
            {tooltipView && focusSeries && (
              <div className={styles.tooltipSubWrap}>
                <TooltipSubWidget
                  view={tooltipView}
                  series={focusSeries}
                  seriesIndex={activeLayerIdx}
                  point={{ timestamp: activeTs, value: focusLayer?.values[scrubIndex] ?? null }}
                  unit={unit}
                  color={focusColor}
                />
              </div>
            )}
          </VisxFloatingTooltip>
        )}
      </div>

      {showLegend && (
        <div className={styles.footer}>
          <div className={styles.legend}>
            {data.layers.map((layer, idx) => {
              const color = colors[idx]?.color ?? seriesSlot(idx, widget.options?.palette)
              return (
                <button
                  key={layer.key}
                  type="button"
                  className={styles.legendItem}
                  onMouseEnter={() => setHoveredLayer(layer.key)}
                  onMouseLeave={() => setHoveredLayer(null)}
                  onClick={() => onContextChange?.({ labels: layer.labels, value: layer.latest, series: layer.name })}
                >
                  <i className={styles.legendSwatch} style={{ background: color }} />
                  <span>{layer.name}</span>
                  <span className={styles.legendValue}>{formatMetric(layer.latest, unit, false, widget.options?.decimals)}</span>
                </button>
              )
            })}
          </div>
        </div>
      )}
    </div>
  )
}

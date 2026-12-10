"use client"

import { useEffect, useId, useMemo, useRef, useState } from "react"
import { EmptyState, formatMetric } from "../chart-renderers"
import { formatTimeTick } from "../chart-data"
import { useDashboardTimeZone } from "../dashboard-time-zone"
import { useDashboardWindow } from "../dashboard-window"
import { useTimeWindowBrush } from "../chart-window-controls"
import { useAppliedFilter } from "../selection-state"
import { assignSeriesColors } from "../series-colors"
import { seriesSlot } from "../series-palette"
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
  scatterQuadrantConfig,
  streamgraphConfig,
} from "./visx-charts-data"
import styles from "./visx-charts.module.css"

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

function statusToneColor(status: string | number | null | undefined, fallback: string): string {
  if (typeof status === "number") {
    if (status < 95) return "var(--gamma-danger)"
    if (status < 98.5) return "var(--gamma-status-warning)"
    return "var(--gamma-status-ok)"
  }
  const s = String(status ?? "").toLowerCase()
  if (s === "critical" || s === "blocker" || s === "degraded" || s === "high" || s === "error") {
    return "var(--gamma-danger)"
  }
  if (s === "warning" || s === "elevated" || s === "blocked" || s === "medium" || s === "lagging") {
    return "var(--gamma-status-warning)"
  }
  if (s === "ok" || s === "healthy" || s === "nominal" || s === "low" || s === "streaming") {
    return "var(--gamma-status-ok)"
  }
  return fallback
}

function compactTick(value: number, unit: string): string {
  if (Math.abs(value) >= 1_000_000) return `${(value / 1_000_000).toFixed(1)}M`
  if (Math.abs(value) >= 10_000) return `${Math.round(value / 1_000)}k`
  if (Math.abs(value) >= 1_000) return `${(value / 1_000).toFixed(1)}k`
  if (Number.isInteger(value)) return unit === "%" ? `${value}%` : String(value)
  return `${Number(value.toFixed(1))}${unit === "%" ? "%" : ""}`
}

function tooltipPos(anchorX: number, anchorY: number, width: number, height: number) {
  const tipW = 240
  const tipH = 148
  const left = anchorX + 14 + tipW > width ? Math.max(8, anchorX - tipW - 14) : Math.min(width - tipW - 8, anchorX + 14)
  const top = Math.max(8, Math.min(height - tipH - 8, anchorY - 24))
  return { left, top }
}

// ===========================================================================
// 1. Distribution Histogram (Quantiles + SLA Cutoff + Prior-Period Baseline)
// ===========================================================================
export function DistributionHistogram({ widget, result, onContextChange }: WidgetRendererProps) {
  const uid = useId()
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
  const pad = { top: 26, right: 16, bottom: config.xLabel ? 42 : 28, left: 48 }
  const plotW = Math.max(80, size.width - pad.left - pad.right)
  const plotH = Math.max(80, size.height - pad.top - pad.bottom)
  const n = data.bins.length
  const stepX = plotW / n
  const barGap = Math.max(2, Math.min(8, stepX * 0.16))
  const barW = Math.max(4, stepX - barGap)

  const primaryColor = widget.color ?? seriesSlot(0, widget.options?.palette)
  const slaColor = "var(--gamma-danger)"
  const slaTextColor = "var(--gamma-status-critical-text)"
  const quantileColors: Record<"p50" | "p95" | "p99", string> = {
    p50: "var(--gamma-status-ok-text)",
    p95: "var(--gamma-status-warning-text)",
    p99: "var(--gamma-status-critical-text)",
  }

  const yTicks = [0, 0.25, 0.5, 0.75, 1].map((f) => ({
    val: data.maxCount * f,
    y: pad.top + plotH * (1 - f),
  }))

  const hasAnyFilter = data.bins.some((b) => isApplied({ labels: recordLabels(b.row), value: b.count, series: b.label }))
  const activeBin = hovered !== null ? data.bins[hovered] : null

  const baselinePoints = data.hasBaseline
    ? data.bins
        .map((b, i) => {
          if (b.baseline === null) return null
          const cx = pad.left + i * stepX + stepX / 2
          const cy = pad.top + plotH * (1 - b.baseline / data.maxCount)
          return `${cx.toFixed(1)},${cy.toFixed(1)}`
        })
        .filter(Boolean)
        .join(" ")
    : ""

  const slaX = data.slaBinIndex !== null ? pad.left + data.slaBinIndex * stepX : null
  const labelStride = Math.max(1, Math.ceil((n * 54) / plotW))
  const unit = widget.unit || data.countUnit

  return (
    <div className={styles.root} data-visx-chart="histogram">
      <div ref={ref} className={styles.canvasWrap} onMouseLeave={() => setHovered(null)}>
        <svg className={styles.svg} viewBox={`0 0 ${size.width} ${size.height}`} role="img" aria-label={widget.title}>
          <defs>
            <linearGradient id={`${uid}-bar`} x1="0" y1="0" x2="0" y2="1">
              <stop offset="0%" stopColor={primaryColor} stopOpacity="0.92" />
              <stop offset="100%" stopColor={primaryColor} stopOpacity="0.58" />
            </linearGradient>
            <linearGradient id={`${uid}-sla`} x1="0" y1="0" x2="0" y2="1">
              <stop offset="0%" stopColor={slaColor} stopOpacity="0.9" />
              <stop offset="100%" stopColor={slaColor} stopOpacity="0.52" />
            </linearGradient>
          </defs>

          {/* Horizontal grid + Y ticks */}
          {yTicks.map((t, i) => (
            <g key={i}>
              <line x1={pad.left} x2={pad.left + plotW} y1={t.y} y2={t.y} className={styles.gridLine} />
              <text x={pad.left - 8} y={t.y + 3.5} textAnchor="end" className={styles.axisTick}>
                {compactTick(t.val, unit)}
              </text>
            </g>
          ))}

          {/* SLA breach tail region */}
          {slaX !== null && (
            <>
              <rect x={slaX} y={pad.top} width={Math.max(0, pad.left + plotW - slaX)} height={plotH} className={styles.slaShade} />
              <line x1={slaX} x2={slaX} y1={pad.top - 4} y2={pad.top + plotH} className={styles.slaLine} />
              <text x={Math.min(pad.left + plotW - 4, slaX + 5)} y={pad.top + 10} className={styles.quantileBadge} fill={slaTextColor}>
                {config.slaLabel ?? `SLA ${config.slaThreshold}${data.bucketUnit}`}
              </text>
            </>
          )}

          {/* Bars */}
          {data.bins.map((bin, i) => {
            const x = pad.left + i * stepX + barGap / 2
            const h = Math.max(bin.count > 0 ? 2 : 0, (bin.count / data.maxCount) * plotH)
            const y = pad.top + plotH - h
            const ctx = { labels: recordLabels(bin.row), value: bin.count, series: bin.label }
            const filtered = isApplied(ctx)
            const dimmed = (hasAnyFilter && !filtered) || (hovered !== null && hovered !== i)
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
                  rx={Math.min(4, barW / 3)}
                  fill={bin.aboveSla ? `url(#${uid}-sla)` : `url(#${uid}-bar)`}
                  stroke={filtered ? "var(--gamma-ink)" : hovered === i ? primaryColor : "none"}
                  strokeWidth={filtered ? 1.8 : hovered === i ? 1.2 : 0}
                  opacity={dimmed ? 0.34 : 1}
                  className={styles.histBar}
                />
                {i % labelStride === 0 && (
                  <text
                    x={pad.left + i * stepX + stepX / 2}
                    y={pad.top + plotH + 15}
                    textAnchor="middle"
                    className={styles.axisTick}
                  >
                    {bin.label}
                  </text>
                )}
              </g>
            )
          })}

          {/* Baseline ghost curve */}
          {baselinePoints && <polyline points={baselinePoints} className={styles.histBaselineLine} />}

          {/* Quantile vertical markers */}
          {data.quantiles.map((q) => {
            const qx = pad.left + Math.min(n - 0.08, Math.max(0.08, q.fractionalIndex)) * stepX
            const color = quantileColors[q.label]
            return (
              <g key={q.label}>
                <line x1={qx} x2={qx} y1={pad.top - 6} y2={pad.top + plotH} stroke={color} className={styles.quantileLine} />
                <text x={qx} y={pad.top - 10} textAnchor="middle" fill={color} className={styles.quantileBadge}>
                  {q.label}
                </text>
              </g>
            )
          })}

          {/* Baseline X axis */}
          <line x1={pad.left} x2={pad.left + plotW} y1={pad.top + plotH} y2={pad.top + plotH} className={styles.axisLine} />
          {config.xLabel && (
            <text x={pad.left + plotW / 2} y={size.height - 6} textAnchor="middle" className={styles.axisTitle}>
              {config.xLabel}
            </text>
          )}
        </svg>

        {activeBin && (
          <div
            className={styles.tooltip}
            style={tooltipPos(pad.left + activeBin.index * stepX + stepX / 2, pad.top + 28, size.width, size.height)}
          >
            <div className={styles.tooltipTitle}>{activeBin.label}</div>
            <div className={styles.tooltipRows}>
              <span className={styles.tooltipKey}>Observations</span>
              <span className={styles.tooltipVal}>{formatMetric(activeBin.count, unit, false, widget.options?.decimals)}</span>
              <span className={styles.tooltipKey}>Share of total</span>
              <span className={styles.tooltipVal}>{activeBin.sharePct.toFixed(1)}%</span>
              <span className={styles.tooltipKey}>Cumulative</span>
              <span className={styles.tooltipVal}>p{Math.min(99.9, activeBin.cumPct).toFixed(1)}</span>
              {activeBin.baseline !== null && (
                <>
                  <span className={styles.tooltipKey}>Prior window</span>
                  <span className={styles.tooltipVal}>{formatMetric(activeBin.baseline, unit, false, widget.options?.decimals)}</span>
                </>
              )}
              {activeBin.aboveSla && (
                <>
                  <span className={styles.tooltipKey}>SLA status</span>
                  <span className={styles.tooltipVal} style={{ color: slaTextColor }}>Above SLA tail</span>
                </>
              )}
            </div>
          </div>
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
export function BoxPlotChart({ widget, result, onContextChange }: WidgetRendererProps) {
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
  const pad = { top: 18, right: 16, bottom: 32, left: 50 }
  const plotW = Math.max(80, size.width - pad.left - pad.right)
  const plotH = Math.max(80, size.height - pad.top - pad.bottom)
  const [domLo, domHi] = data.domain
  const span = Math.max(1e-9, domHi - domLo)
  const yOf = (v: number) => pad.top + plotH * (1 - (v - domLo) / span)
  const stepX = plotW / data.items.length
  const boxW = Math.max(14, Math.min(44, stepX * 0.44))
  const unit = widget.unit || data.unit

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
                <line x1={pad.left} x2={pad.left + plotW} y1={y} y2={y} className={styles.gridLine} />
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
                className={styles.slaLine}
              />
              <text
                x={pad.left + plotW - 4}
                y={yOf(data.slaThreshold) - 5}
                textAnchor="end"
                className={styles.quantileBadge}
                fill="var(--gamma-status-critical-text)"
              >
                {data.slaLabel ?? `SLA ${formatMetric(data.slaThreshold, unit, false, 0)}`}
              </text>
            </g>
          )}

          {data.items.map((item, i) => {
            const cx = pad.left + i * stepX + stepX / 2
            const baseColor = statusToneColor(item.status, seriesSlot(i, widget.options?.palette))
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
                <line x1={cx} x2={cx} y1={yMax} y2={yMin} stroke={baseColor} strokeWidth={1.6} />
                {/* Min / Max caps */}
                <line x1={cx - boxW * 0.34} x2={cx + boxW * 0.34} y1={yMax} y2={yMax} stroke={baseColor} strokeWidth={1.6} />
                <line x1={cx - boxW * 0.34} x2={cx + boxW * 0.34} y1={yMin} y2={yMin} stroke={baseColor} strokeWidth={1.6} />
                {/* IQR Box */}
                <rect
                  x={cx - boxW / 2}
                  y={Math.min(yQ3, yQ1)}
                  width={boxW}
                  height={Math.max(4, Math.abs(yQ1 - yQ3))}
                  rx={3.5}
                  fill={baseColor}
                  fillOpacity={0.22}
                  stroke={filtered ? "var(--gamma-ink)" : baseColor}
                  strokeWidth={filtered ? 2 : 1.6}
                  className={styles.boxRect}
                />
                {/* Median bar */}
                <line x1={cx - boxW / 2} x2={cx + boxW / 2} y1={yMed} y2={yMed} stroke={baseColor} strokeWidth={2.6} />
                {/* Mean diamond */}
                {item.mean !== null && (
                  <polygon
                    points={`${cx},${yOf(item.mean) - 4} ${cx + 4},${yOf(item.mean)} ${cx},${yOf(item.mean) + 4} ${cx - 4},${yOf(item.mean)}`}
                    fill="var(--gamma-bg)"
                    stroke={baseColor}
                    strokeWidth={1.6}
                  />
                )}
                {/* Outlier dots */}
                {item.outliers.map((val, oIdx) => (
                  <circle
                    key={oIdx}
                    cx={cx + ((oIdx % 3) - 1) * 3.5}
                    cy={yOf(val)}
                    r={3.2}
                    fill={baseColor}
                    fillOpacity={0.78}
                    stroke="var(--gamma-bg)"
                    strokeWidth={1}
                  />
                ))}
                {/* Category label */}
                <text x={cx} y={pad.top + plotH + 17} textAnchor="middle" className={styles.axisTick}>
                  {item.category.length > 13 ? `${item.category.slice(0, 12)}…` : item.category}
                </text>
              </g>
            )
          })}

          <line x1={pad.left} x2={pad.left + plotW} y1={pad.top + plotH} y2={pad.top + plotH} className={styles.axisLine} />
        </svg>

        {activeItem && (
          <div
            className={styles.tooltip}
            style={tooltipPos(pad.left + hovered! * stepX + stepX / 2, yOf(activeItem.q3), size.width, size.height)}
          >
            <div className={styles.tooltipTitle}>{activeItem.category}</div>
            <div className={styles.tooltipRows}>
              <span className={styles.tooltipKey}>Max whisker</span>
              <span className={styles.tooltipVal}>{formatMetric(activeItem.max, unit, false, widget.options?.decimals)}</span>
              <span className={styles.tooltipKey}>Q3 (75th)</span>
              <span className={styles.tooltipVal}>{formatMetric(activeItem.q3, unit, false, widget.options?.decimals)}</span>
              <span className={styles.tooltipKey}>Median (p50)</span>
              <span className={styles.tooltipVal}>{formatMetric(activeItem.median, unit, false, widget.options?.decimals)}</span>
              <span className={styles.tooltipKey}>Q1 (25th)</span>
              <span className={styles.tooltipVal}>{formatMetric(activeItem.q1, unit, false, widget.options?.decimals)}</span>
              <span className={styles.tooltipKey}>Min whisker</span>
              <span className={styles.tooltipVal}>{formatMetric(activeItem.min, unit, false, widget.options?.decimals)}</span>
              {activeItem.mean !== null && (
                <>
                  <span className={styles.tooltipKey}>Mean (◇)</span>
                  <span className={styles.tooltipVal}>{formatMetric(activeItem.mean, unit, false, widget.options?.decimals)}</span>
                </>
              )}
              {activeItem.outliers.length > 0 && (
                <>
                  <span className={styles.tooltipKey}>Outliers ({activeItem.outliers.length})</span>
                  <span className={styles.tooltipVal}>max {formatMetric(Math.max(...activeItem.outliers), unit, false, 1)}</span>
                </>
              )}
            </div>
            {widget.selectionBindings?.length ? <div className={styles.tooltipHint}>Click box to filter dashboard</div> : null}
          </div>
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
export function ScatterQuadrantChart({ widget, result, onContextChange }: WidgetRendererProps) {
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

  const hasAnyFilter = data.points.some((p) => isApplied({ labels: recordLabels(p.row), value: p.y, series: p.label }))
  const activePoint = hoveredId ? data.points.find((p) => p.id === hoveredId) ?? null : null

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
            className={styles.quadrantHot}
          />

          {/* Grid lines */}
          {data.xTicks.map((t, i) => {
            const x = xOf(t.pos)
            return (
              <g key={`x-${i}`}>
                <line x1={x} x2={x} y1={pad.top} y2={pad.top + plotH} className={styles.gridLine} />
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
                <line x1={pad.left} x2={pad.left + plotW} y1={y} y2={y} className={styles.gridLine} />
                <text x={pad.left - 8} y={y + 3.5} textAnchor="end" className={styles.axisTick}>
                  {compactTick(t.value, data.yUnit)}
                </text>
              </g>
            )
          })}

          {/* Quadrant dividers & labels */}
          <line x1={splitX} x2={splitX} y1={pad.top} y2={pad.top + plotH} className={styles.quadrantDivider} />
          <line x1={pad.left} x2={pad.left + plotW} y1={splitY} y2={splitY} className={styles.quadrantDivider} />
          <text x={pad.left + plotW - 6} y={pad.top + 13} textAnchor="end" className={`${styles.quadrantLabel} ${styles.quadrantLabelHot}`}>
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
          {[...data.points]
            .sort((a, b) => b.radius - a.radius)
            .map((pt, idx) => {
              const cx = xOf(pt.nx)
              const cy = yOf(pt.ny)
              const color = statusToneColor(pt.colorValue, seriesSlot(idx, widget.options?.palette))
              const ctx = { labels: recordLabels(pt.row), value: pt.y, series: pt.label }
              const filtered = isApplied(ctx)
              const isHover = hoveredId === pt.id
              const dimmed = (hasAnyFilter && !filtered) || (hoveredId !== null && !isHover)
              const showText = isHover || filtered || pt.quadrant === "topRight" || data.points.length <= 10
              const labelOnLeft = cx > pad.left + plotW * 0.72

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
                    fillOpacity={isHover || filtered ? 0.85 : 0.62}
                    stroke={filtered ? "var(--gamma-ink)" : color}
                    strokeWidth={filtered ? 2 : 1.5}
                    className={styles.bubbleCircle}
                  />
                  {showText && (
                    <text
                      x={labelOnLeft ? cx - pt.radius - 5 : cx + pt.radius + 5}
                      y={cy + 3.5}
                      textAnchor={labelOnLeft ? "end" : "start"}
                      className={styles.bubbleLabel}
                    >
                      {pt.label.length > 18 ? `${pt.label.slice(0, 17)}…` : pt.label}
                    </text>
                  )}
                </g>
              )
            })}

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

        {activePoint && (
          <div
            className={styles.tooltip}
            style={tooltipPos(xOf(activePoint.nx), yOf(activePoint.ny), size.width, size.height)}
          >
            <div className={styles.tooltipTitle}>{activePoint.label}</div>
            {activePoint.group && <div className={styles.tooltipSub}>{activePoint.group}</div>}
            <div className={styles.tooltipRows}>
              <span className={styles.tooltipKey}>{data.xLabel}</span>
              <span className={styles.tooltipVal}>{formatMetric(activePoint.x, data.xUnit, false, 1)}</span>
              <span className={styles.tooltipKey}>{data.yLabel}</span>
              <span className={styles.tooltipVal}>{formatMetric(activePoint.y, data.yUnit, false, 1)}</span>
              {activePoint.size !== null && (
                <>
                  <span className={styles.tooltipKey}>{data.sizeLabel || "Size"}</span>
                  <span className={styles.tooltipVal}>{formatMetric(activePoint.size, data.sizeUnit, false, 1)}</span>
                </>
              )}
              {activePoint.colorValue !== null && (
                <>
                  <span className={styles.tooltipKey}>State / Signal</span>
                  <span className={styles.tooltipVal}>{String(activePoint.colorValue)}</span>
                </>
              )}
            </div>
            {widget.selectionBindings?.length ? <div className={styles.tooltipHint}>Click bubble to filter by table</div> : null}
          </div>
        )}
      </div>

      <div className={styles.footer}>
        <div className={styles.summaryStats}>
          <span>{data.sizeLabel ? `Bubble size = ${data.sizeLabel}` : "Quadrant scatter"}</span>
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
export function LockTreeChart({ widget, result, onContextChange }: WidgetRendererProps) {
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
  const cardW = Math.min(182, Math.max(132, (size.width - 48) / Math.max(2.2, data.maxDepth + 1.35)))
  const cardH = 48
  const pad = { top: 28, right: cardW / 2 + 18, bottom: 26, left: cardW / 2 + 18 }
  const plotW = Math.max(100, size.width - pad.left - pad.right)
  const plotH = Math.max(90, size.height - pad.top - pad.bottom)

  const xOf = (nx: number) => pad.left + nx * plotW
  const yOf = (ny: number) => pad.top + ny * plotH

  const unit = widget.unit || data.valueUnit

  return (
    <div className={styles.root} data-visx-chart="lock-tree">
      <div ref={ref} className={styles.canvasWrap} onMouseLeave={() => setHoveredId(null)}>
        <svg className={styles.svg} viewBox={`0 0 ${size.width} ${size.height}`} role="img" aria-label={widget.title}>
          {/* Curved Bézier links */}
          {data.links.map((link) => {
            const sx = xOf(link.sourceX) + cardW / 2
            const sy = yOf(link.sourceY)
            const tx = xOf(link.targetX) - cardW / 2
            const ty = yOf(link.targetY)
            const d = buildBezierLinkPath(sx, sy, tx, ty)
            const color = statusToneColor(link.status, "var(--gamma-status-warning)")
            const inChain = !highlightIds || (highlightIds.has(link.sourceId) && highlightIds.has(link.targetId))
            return (
              <g key={link.id} className={!inChain ? styles.treeLinkDimmed : undefined}>
                <path d={d} stroke={color} strokeOpacity={0.35} strokeWidth={2.4} className={styles.treeLink} />
                <path d={d} stroke={color} strokeWidth={2} className={styles.treeLinkPulse} />
              </g>
            )
          })}

          {/* Hierarchy node cards */}
          {data.nodes.map((node) => {
            const cx = xOf(node.x)
            const cy = yOf(node.y)
            const color = statusToneColor(node.status, node.isRoot ? "var(--gamma-danger)" : "var(--gamma-status-warning)")
            const ctx = { labels: recordLabels(node.row), value: node.value ?? undefined, series: node.table ?? node.label }
            const filtered = isApplied(ctx)
            const active = hoveredId === node.id || filtered
            const dimmed = highlightIds !== null && !highlightIds.has(node.id)
            const subParts = [node.mode, node.value !== null ? formatMetric(node.value, unit, false, 1) : null, node.table].filter(Boolean)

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
                <rect
                  x={cx - cardW / 2}
                  y={cy - cardH / 2}
                  width={cardW}
                  height={cardH}
                  rx={8}
                  className={`${styles.treeCard} ${active ? styles.treeCardActive : ""}`}
                  style={{ stroke: active ? color : undefined }}
                />
                {/* Left status stripe */}
                <rect
                  x={cx - cardW / 2}
                  y={cy - cardH / 2}
                  width={4.5}
                  height={cardH}
                  rx={2}
                  fill={color}
                />
                {/* Title */}
                <text x={cx - cardW / 2 + 12} y={cy - 5} className={styles.treeNodeTitle}>
                  {node.label.length > 20 ? `${node.label.slice(0, 19)}…` : node.label}
                </text>
                {/* Root badge */}
                {node.isRoot && (
                  <text x={cx + cardW / 2 - 8} y={cy - 6} textAnchor="end" className={styles.quantileBadge} fill="var(--gamma-status-critical-text)">
                    ROOT
                  </text>
                )}
                {/* Sub-metadata */}
                <text x={cx - cardW / 2 + 12} y={cy + 12} className={styles.treeNodeMeta}>
                  {subParts.join(" · ").slice(0, 26)}
                </text>
              </g>
            )
          })}
        </svg>

        {hoveredNode && (
          <div
            className={styles.tooltip}
            style={tooltipPos(xOf(hoveredNode.x) + cardW / 2, yOf(hoveredNode.y), size.width, size.height)}
          >
            <div className={styles.tooltipTitle}>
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
                  <span className={styles.tooltipKey}>{data.valueLabel || "Wait time"}</span>
                  <span className={styles.tooltipVal}>{formatMetric(hoveredNode.value, unit, false, 1)}</span>
                </>
              )}
              <span className={styles.tooltipKey}>Downstream blocked</span>
              <span className={styles.tooltipVal}>{hoveredNode.blockedCount} session{hoveredNode.blockedCount === 1 ? "" : "s"}</span>
            </div>
            {widget.selectionBindings?.length ? <div className={styles.tooltipHint}>Click node to filter by table</div> : null}
          </div>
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
                <line x1={x} x2={x} y1={pad.top} y2={pad.top + plotH} className={styles.gridLine} />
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
                fillOpacity={hoveredLayer === layer.key ? 0.94 : 0.82}
                stroke="var(--gamma-bg)"
                strokeOpacity={0.55}
                strokeWidth={0.9}
                className={`${styles.streamLayer} ${dimmed ? styles.streamLayerDimmed : ""}`}
                onMouseEnter={() => setHoveredLayer(layer.key)}
                onClick={() => onContextChange?.({ labels: layer.labels, value: layer.latest, series: layer.name })}
              />
            )
          })}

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

        {scrubIndex !== null && activeTs !== null && (
          <div className={styles.tooltip} style={tooltipPos(scrubX!, pad.top + 16, size.width, size.height)}>
            <div className={styles.tooltipTitle}>{formatTimeTick(activeTs, tSpan, timeZone)}</div>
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
                      {formatMetric(val, unit, false, widget.options?.decimals)} ({pct.toFixed(0)}%)
                    </span>
                  </div>
                )
              })}
            </div>
          </div>
        )}
      </div>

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
    </div>
  )
}

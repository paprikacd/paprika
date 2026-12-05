import { pixelsToRows } from "./grid-geometry"

export type StatusGridDensity = "compact" | "comfortable" | "spacious"

export interface HeatmapSizingInput {
  /** Number of rendered cells (clamped to MAX_ROWS = 48). */
  count: number
  /** Available horizontal width of the grid container in pixels. */
  width: number
  cellSize?: StatusGridDensity
  hasText?: boolean
  showLegend?: boolean
  hasAxisLabels?: boolean
  /** Minimum height in pixels (e.g. tile's saved layout height floor). */
  floorPx?: number
  /** Maximum auto-expanded height in pixels before internal scrolling kicks in. */
  maxPx?: number
}

export interface HeatmapSizingResult {
  columns: number
  rows: number
  idealHeight: number
  fitsAll: boolean
}

const MAX_HEATMAP_CELLS = 48
/** Tile header + tile padding + heatmap wrapper vertical padding & gap overhead. */
const HEATMAP_TILE_CHROME_PX = 62
const HEATMAP_AXIS_BAR_PX = 24
const HEATMAP_LEGEND_PX = 36

const HEATMAP_ROW_METRICS: Record<
  StatusGridDensity,
  { rowHeight: number; colorOnlyHeight: number; gap: number; widthScale: number }
> = {
  compact: { rowHeight: 44, colorOnlyHeight: 34, gap: 4, widthScale: 1.25 },
  comfortable: { rowHeight: 62, colorOnlyHeight: 46, gap: 5, widthScale: 1 },
  spacious: { rowHeight: 84, colorOnlyHeight: 64, gap: 8, widthScale: 0.78 },
}

/** Mirrors `balancedHeatmapColumns` in renderers/heatmap.tsx so height calculations never drift from layout. */
export function computeBalancedHeatmapColumns(
  count: number,
  width: number,
  hasText = true,
): number {
  const safeWidth = Math.max(120, width)
  const gap = safeWidth <= 340 ? 4 : 6
  const minimum = hasText ? 120 : safeWidth <= 340 ? 48 : 64
  const maximum = Math.max(1, Math.floor((safeWidth + gap) / (minimum + gap)))
  const cells = Math.max(1, Math.min(MAX_HEATMAP_CELLS, count))
  return Math.ceil(cells / Math.ceil(cells / maximum))
}

/**
 * Computes an intelligent pixel height for a Status Grid (`heatmap`) tile so all rows render
 * cleanly without clipping cell names or values across Compact, Medium, and Spacious densities.
 */
export function computeHeatmapIdealHeight({
  count,
  width,
  cellSize = "comfortable",
  hasText = true,
  showLegend = true,
  hasAxisLabels = false,
  floorPx = 140,
  maxPx = 620,
}: HeatmapSizingInput): HeatmapSizingResult {
  const safeCount = Math.max(1, Math.min(MAX_HEATMAP_CELLS, count))
  const safeWidth = Math.max(200, width)
  const metrics = HEATMAP_ROW_METRICS[cellSize] ?? HEATMAP_ROW_METRICS.comfortable
  const columns = computeBalancedHeatmapColumns(safeCount, safeWidth * metrics.widthScale, hasText)
  const rows = Math.ceil(safeCount / columns)
  const cellWidth = (safeWidth - (columns - 1) * metrics.gap) / columns
  // Narrow cells wrap longer names onto 2 lines; add vertical breathing room so values never clip.
  const wrapBuffer = hasText && cellWidth < 145 ? 14 : 0
  const rowH = (hasText ? metrics.rowHeight : metrics.colorOnlyHeight) + wrapBuffer
  const gridHeight = rows * rowH + Math.max(0, rows - 1) * metrics.gap + 6
  const chrome =
    HEATMAP_TILE_CHROME_PX +
    (hasAxisLabels ? HEATMAP_AXIS_BAR_PX : 0) +
    (showLegend ? HEATMAP_LEGEND_PX : 0)
  const naturalHeight = Math.ceil(gridHeight + chrome)
  const fitsAll = naturalHeight <= maxPx
  if (fitsAll) {
    return {
      columns,
      rows,
      idealHeight: Math.max(floorPx, naturalHeight),
      fitsAll: true,
    }
  }
  // When capped at maxPx, snap to an exact whole number of visible rows so no row is clipped mid-card.
  const availableGrid = Math.max(rowH, maxPx - chrome - 6)
  const visibleRows = Math.max(1, Math.floor((availableGrid + metrics.gap) / (rowH + metrics.gap)))
  const snappedGrid = visibleRows * rowH + Math.max(0, visibleRows - 1) * metrics.gap + 6
  return {
    columns,
    rows,
    idealHeight: Math.max(floorPx, Math.ceil(snappedGrid + chrome)),
    fitsAll: false,
  }
}

export interface MonitorGridSizingInput {
  /** Number of rendered monitors. */
  count: number
  /** Available horizontal width of the grid container in pixels. */
  width: number
  cellSize?: StatusGridDensity
  /** 0 = Dots, 1 = Name, 2 = +Value, 3 = Full */
  maxFields?: number
  showLegend?: boolean
  /** Minimum height in pixels. */
  floorPx?: number
  /** Maximum height in pixels before clean row-snapped scrolling engages. */
  maxPx?: number
}

export interface MonitorGridSizingResult {
  columns: number
  rows: number
  visibleRows: number
  rowHeight: number
  gapY: number
  idealHeight: number
  scrollViewportHeight: number
  fitsAll: boolean
}

interface MonitorCellSpec {
  minColW: number
  rowH: number
  gapX: number
  gapY: number
}

/** Exact grid track dimensions matching plugins/status-grid.module.css. */
const MONITOR_GRID_SPECS: Record<number, Record<StatusGridDensity, MonitorCellSpec>> = {
  0: {
    compact: { minColW: 12, rowH: 11, gapX: 2, gapY: 3 },
    comfortable: { minColW: 18, rowH: 16, gapX: 4, gapY: 4 },
    spacious: { minColW: 26, rowH: 24, gapX: 5, gapY: 5 },
  },
  1: {
    compact: { minColW: 84, rowH: 26, gapX: 4, gapY: 4 },
    comfortable: { minColW: 98, rowH: 32, gapX: 5, gapY: 5 },
    spacious: { minColW: 116, rowH: 38, gapX: 6, gapY: 6 },
  },
  2: {
    compact: { minColW: 96, rowH: 40, gapX: 5, gapY: 5 },
    comfortable: { minColW: 112, rowH: 48, gapX: 6, gapY: 6 },
    spacious: { minColW: 132, rowH: 56, gapX: 7, gapY: 7 },
  },
  3: {
    compact: { minColW: 110, rowH: 52, gapX: 5, gapY: 5 },
    comfortable: { minColW: 128, rowH: 62, gapX: 6, gapY: 6 },
    spacious: { minColW: 148, rowH: 74, gapX: 8, gapY: 8 },
  },
}

const MONITOR_TILE_CHROME_PX = 62
const MONITOR_FOOTER_BASE_PX = 24
const MONITOR_LEGEND_EXTRA_PX = 14

/**
 * Computes an intelligent pixel height for a Monitor Status Grid tile:
 * - Tightly fits all monitors with zero wasted dead space when total height <= `maxPx` (e.g. Dots mode or smaller fleets).
 * - When a large fleet exceeds `maxPx` (e.g. 180 monitors in +Value or Full mode), snaps the scroll viewport
 *   to an exact integer number of complete rows so the bottom visible card is never sliced in half.
 */
export function computeMonitorGridIdealHeight({
  count,
  width,
  cellSize = "compact",
  maxFields = 0,
  showLegend = true,
  floorPx = 114,
  maxPx = 540,
}: MonitorGridSizingInput): MonitorGridSizingResult {
  const safeCount = Math.max(1, count)
  const safeWidth = Math.max(200, width)
  const clampedFields = Math.max(0, Math.min(3, Math.round(maxFields)))
  const spec = MONITOR_GRID_SPECS[clampedFields]?.[cellSize] ?? MONITOR_GRID_SPECS[0].compact
  // Account for 4px horizontal padding on .grid and 10px scrollbar gutter when overflowing.
  const innerWidth = Math.max(spec.minColW, safeWidth - 14)
  const columns = Math.max(1, Math.floor((innerWidth + spec.gapX) / (spec.minColW + spec.gapX)))
  const rows = Math.ceil(safeCount / columns)
  const fullGridHeight = rows * spec.rowH + Math.max(0, rows - 1) * spec.gapY + 4
  const footerHeight = MONITOR_FOOTER_BASE_PX + (showLegend && safeWidth < 560 ? MONITOR_LEGEND_EXTRA_PX : 0)
  const chrome = MONITOR_TILE_CHROME_PX + footerHeight
  const naturalHeight = Math.ceil(fullGridHeight + chrome)

  if (naturalHeight <= maxPx) {
    return {
      columns,
      rows,
      visibleRows: rows,
      rowHeight: spec.rowH,
      gapY: spec.gapY,
      idealHeight: Math.max(floorPx, naturalHeight),
      scrollViewportHeight: Math.ceil(fullGridHeight),
      fitsAll: true,
    }
  }

  // Snap to an exact whole number of visible rows inside the ceiling so no bottom row is half-cut.
  const availableGrid = Math.max(spec.rowH + 4, maxPx - chrome)
  const visibleRows = Math.max(2, Math.floor((availableGrid - 4 + spec.gapY) / (spec.rowH + spec.gapY)))
  const snappedGridHeight = visibleRows * spec.rowH + Math.max(0, visibleRows - 1) * spec.gapY + 4
  return {
    columns,
    rows,
    visibleRows,
    rowHeight: spec.rowH,
    gapY: spec.gapY,
    idealHeight: Math.max(floorPx, Math.ceil(snappedGridHeight + chrome)),
    scrollViewportHeight: Math.ceil(snappedGridHeight),
    fitsAll: false,
  }
}

/** Converts an ideal pixel height into standard or dense grid rows, bounded sensibly for dashboards. */
export function idealHeightToDashboardRows(
  idealHeightPx: number,
  dense = false,
  minRows = 2,
  maxRows = 12,
): number {
  const rows = pixelsToRows(idealHeightPx, dense)
  return Math.max(minRows, Math.min(maxRows, rows))
}

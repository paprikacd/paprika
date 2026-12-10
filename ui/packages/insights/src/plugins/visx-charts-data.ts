import { hierarchy, tree } from "d3-hierarchy"
import { area, curveCatmullRom, linkHorizontal, stack, stackOffsetExpand, stackOffsetSilhouette, stackOffsetWiggle, stackOrderInsideOut } from "d3-shape"
import { z } from "zod"
import type { QueryResult, RecordFrame } from "../schema"
import { niceDomain } from "../units"

const colKey = z.string().min(1).max(128)

// ---------------------------------------------------------------------------
// 1. Distribution Histogram (with p50/p95/p99 markers, SLA cutoff & baseline)
// ---------------------------------------------------------------------------
export const histogramConfig = z.strictObject({
  bucket: colKey,
  count: colKey,
  lower: colKey.optional(),
  upper: colKey.optional(),
  baseline: colKey.optional(),
  group: colKey.optional(),
  slaThreshold: z.number().finite().optional(),
  slaLabel: z.string().max(64).optional(),
  showQuantiles: z.boolean().optional(),
  showBaseline: z.boolean().optional(),
  xLabel: z.string().max(64).optional(),
  yLabel: z.string().max(64).optional(),
})
export type HistogramConfig = z.infer<typeof histogramConfig>

export interface HistogramBin {
  index: number
  label: string
  count: number
  baseline: number | null
  lower: number | null
  upper: number | null
  sharePct: number
  cumPct: number
  aboveSla: boolean
  groupValue: string | null
  row: Record<string, string | number | boolean | null>
}

export interface HistogramQuantile {
  label: "p50" | "p95" | "p99"
  pct: number
  binIndex: number
  binLabel: string
  fractionalIndex: number
}

export interface HistogramData {
  bins: HistogramBin[]
  totalCount: number
  maxCount: number
  aboveSlaPct: number | null
  slaBinIndex: number | null
  quantiles: HistogramQuantile[]
  hasBaseline: boolean
  countUnit: string
  bucketUnit: string
}

function rowToRecord(frame: RecordFrame, row: RecordFrame["rows"][number]): Record<string, string | number | boolean | null> {
  const out: Record<string, string | number | boolean | null> = {}
  frame.columns.forEach((col, i) => {
    out[col.key] = row[i] ?? null
  })
  return out
}

function colIndex(frame: RecordFrame, key: string | undefined, required = false): number {
  if (!key) return -1
  const idx = frame.columns.findIndex((c) => c.key === key)
  if (idx < 0 && required) throw new Error(`Missing chart column “${key}”.`)
  return idx
}

function toFinite(v: string | number | boolean | null | undefined): number | null {
  if (typeof v === "number" && Number.isFinite(v)) return v
  if (typeof v === "string" && v.trim() !== "") {
    const n = Number(v)
    if (Number.isFinite(n)) return n
  }
  return null
}

export function extractHistogramData(frame: RecordFrame, rawConfig: unknown): HistogramData {
  const config = histogramConfig.parse(rawConfig ?? {})
  const bIdx = colIndex(frame, config.bucket, true)
  const cIdx = colIndex(frame, config.count, true)
  const lIdx = colIndex(frame, config.lower)
  const uIdx = colIndex(frame, config.upper)
  const baseIdx = colIndex(frame, config.baseline)
  const gIdx = colIndex(frame, config.group)

  const rawBins = frame.rows
    .map((row, idx) => {
      const count = toFinite(row[cIdx])
      if (count === null || count < 0) return null
      const lower = lIdx >= 0 ? toFinite(row[lIdx]) : null
      const upper = uIdx >= 0 ? toFinite(row[uIdx]) : null
      const baseline = baseIdx >= 0 ? toFinite(row[baseIdx]) : null
      const label = String(row[bIdx] ?? `Bin ${idx + 1}`)
      const groupValue = gIdx >= 0 && row[gIdx] != null ? String(row[gIdx]) : null
      return {
        label,
        count,
        baseline,
        lower,
        upper,
        groupValue,
        row: rowToRecord(frame, row),
      }
    })
    .filter((b): b is NonNullable<typeof b> => b !== null)

  const totalCount = rawBins.reduce((sum, b) => sum + b.count, 0)
  let running = 0
  let slaBinIndex: number | null = null
  let aboveSlaCount = 0

  const bins: HistogramBin[] = rawBins.map((b, index) => {
    running += b.count
    const sharePct = totalCount > 0 ? (b.count / totalCount) * 100 : 0
    const cumPct = totalCount > 0 ? (running / totalCount) * 100 : 0
    const threshold = config.slaThreshold
    const aboveSla =
      threshold !== undefined &&
      ((b.lower !== null && b.lower >= threshold) ||
        (b.lower === null && b.upper !== null && b.upper > threshold))
    if (aboveSla && slaBinIndex === null) slaBinIndex = index
    if (aboveSla) aboveSlaCount += b.count
    return {
      index,
      label: b.label,
      count: b.count,
      baseline: b.baseline,
      lower: b.lower,
      upper: b.upper,
      sharePct,
      cumPct,
      aboveSla,
      groupValue: b.groupValue,
      row: b.row,
    }
  })

  const maxCount = Math.max(
    1,
    ...bins.map((b) => Math.max(b.count, config.showBaseline !== false && b.baseline !== null ? b.baseline : 0)),
  )

  const quantiles: HistogramQuantile[] = []
  if (config.showQuantiles !== false && totalCount > 0 && bins.length > 0) {
    const targets: readonly ("p50" | "p95" | "p99")[] = ["p50", "p95", "p99"]
    const pcts = [50, 95, 99]
    targets.forEach((label, tIdx) => {
      const targetPct = pcts[tIdx]
      let prevCum = 0
      for (const bin of bins) {
        if (bin.cumPct >= targetPct) {
          const span = Math.max(0.0001, bin.cumPct - prevCum)
          const frac = Math.min(1, Math.max(0, (targetPct - prevCum) / span))
          quantiles.push({
            label,
            pct: targetPct,
            binIndex: bin.index,
            binLabel: bin.label,
            fractionalIndex: bin.index + frac,
          })
          break
        }
        prevCum = bin.cumPct
      }
    })
  }

  return {
    bins,
    totalCount,
    maxCount,
    aboveSlaPct: config.slaThreshold !== undefined && totalCount > 0 ? (aboveSlaCount / totalCount) * 100 : null,
    slaBinIndex,
    quantiles,
    hasBaseline: config.showBaseline !== false && bins.some((b) => b.baseline !== null),
    countUnit: frame.columns[cIdx]?.unit ?? "",
    bucketUnit: (uIdx >= 0 ? frame.columns[uIdx]?.unit : frame.columns[bIdx]?.unit) ?? "",
  }
}

// ---------------------------------------------------------------------------
// 2. Box & Whisker Plot (Visx BoxPlot / Violin Stats)
// ---------------------------------------------------------------------------
export const boxPlotConfig = z.strictObject({
  category: colKey,
  min: colKey,
  q1: colKey,
  median: colKey,
  q3: colKey,
  max: colKey,
  mean: colKey.optional(),
  outliers: colKey.optional(),
  status: colKey.optional(),
  count: colKey.optional(),
  slaThreshold: z.number().finite().optional(),
  slaLabel: z.string().max(64).optional(),
})
export type BoxPlotConfig = z.infer<typeof boxPlotConfig>

export interface BoxPlotItem {
  category: string
  min: number
  q1: number
  median: number
  q3: number
  max: number
  mean: number | null
  outliers: number[]
  status: string | null
  count: number | null
  row: Record<string, string | number | boolean | null>
}

export interface BoxPlotData {
  items: BoxPlotItem[]
  domain: [number, number]
  ticks: number[]
  unit: string
  slaThreshold?: number
  slaLabel?: string
}

export function parseOutliers(raw: string | number | boolean | null | undefined): number[] {
  if (raw === null || raw === undefined || raw === "") return []
  if (typeof raw === "number") return Number.isFinite(raw) ? [raw] : []
  if (typeof raw === "string") {
    const trimmed = raw.trim()
    if (!trimmed) return []
    if (trimmed.startsWith("[")) {
      try {
        const parsed = JSON.parse(trimmed)
        if (Array.isArray(parsed)) {
          return parsed.map(Number).filter(Number.isFinite)
        }
      } catch {
        // Fall through to comma-separated parse
      }
    }
    return trimmed
      .split(/[\s,;]+/)
      .map(Number)
      .filter(Number.isFinite)
  }
  return []
}

export function extractBoxPlotData(frame: RecordFrame, rawConfig: unknown): BoxPlotData {
  const config = boxPlotConfig.parse(rawConfig ?? {})
  const catIdx = colIndex(frame, config.category, true)
  const minIdx = colIndex(frame, config.min, true)
  const q1Idx = colIndex(frame, config.q1, true)
  const medIdx = colIndex(frame, config.median, true)
  const q3Idx = colIndex(frame, config.q3, true)
  const maxIdx = colIndex(frame, config.max, true)
  const meanIdx = colIndex(frame, config.mean)
  const outIdx = colIndex(frame, config.outliers)
  const statusIdx = colIndex(frame, config.status)
  const countIdx = colIndex(frame, config.count)

  const items: BoxPlotItem[] = []
  const allValues: number[] = []

  for (const row of frame.rows) {
    const min = toFinite(row[minIdx])
    const q1 = toFinite(row[q1Idx])
    const median = toFinite(row[medIdx])
    const q3 = toFinite(row[q3Idx])
    const max = toFinite(row[maxIdx])
    if (min === null || q1 === null || median === null || q3 === null || max === null) continue
    const mean = meanIdx >= 0 ? toFinite(row[meanIdx]) : null
    const outliers = outIdx >= 0 ? parseOutliers(row[outIdx]) : []
    const status = statusIdx >= 0 && row[statusIdx] != null ? String(row[statusIdx]) : null
    const count = countIdx >= 0 ? toFinite(row[countIdx]) : null
    items.push({
      category: String(row[catIdx] ?? ""),
      min,
      q1,
      median,
      q3,
      max,
      mean,
      outliers,
      status,
      count,
      row: rowToRecord(frame, row),
    })
    allValues.push(min, q1, median, q3, max, ...outliers)
    if (mean !== null) allValues.push(mean)
  }

  if (config.slaThreshold !== undefined) allValues.push(config.slaThreshold)

  const lo = allValues.length ? Math.min(0, ...allValues) : 0
  const hi = allValues.length ? Math.max(...allValues) : 100
  const [domLo, domHi] = niceDomain([lo, hi === lo ? lo + 10 : hi])
  const step = (domHi - domLo) / 4
  const ticks = [0, 1, 2, 3, 4].map((i) => domLo + step * i)

  return {
    items,
    domain: [domLo, domHi],
    ticks,
    unit: frame.columns[medIdx]?.unit ?? "",
    slaThreshold: config.slaThreshold,
    slaLabel: config.slaLabel,
  }
}

// ---------------------------------------------------------------------------
// 3. Scatter & Bubble Quadrant Plot (Visx Dots + Log/Linear Scales)
// ---------------------------------------------------------------------------
export const scatterQuadrantConfig = z.strictObject({
  label: colKey,
  x: colKey,
  y: colKey,
  size: colKey.optional(),
  color: colKey.optional(),
  group: colKey.optional(),
  xScale: z.enum(["linear", "log"]).optional(),
  yScale: z.enum(["linear", "log"]).optional(),
  xLabel: z.string().max(64).optional(),
  yLabel: z.string().max(64).optional(),
  sizeLabel: z.string().max(64).optional(),
  xSplit: z.number().finite().optional(),
  ySplit: z.number().finite().optional(),
  quadrantLabels: z.tuple([z.string().max(48), z.string().max(48), z.string().max(48), z.string().max(48)]).optional(),
})
export type ScatterQuadrantConfig = z.infer<typeof scatterQuadrantConfig>

export interface ScatterPoint {
  id: string
  label: string
  x: number
  y: number
  size: number | null
  colorValue: string | number | null
  group: string | null
  nx: number // normalized [0..1]
  ny: number // normalized [0..1] (0 = bottom, 1 = top)
  radius: number
  quadrant: "topRight" | "topLeft" | "bottomRight" | "bottomLeft"
  row: Record<string, string | number | boolean | null>
}

export interface ScatterQuadrantData {
  points: ScatterPoint[]
  xDomain: [number, number]
  yDomain: [number, number]
  xTicks: { value: number; pos: number }[]
  yTicks: { value: number; pos: number }[]
  xSplit: number
  ySplit: number
  xSplitPos: number
  ySplitPos: number
  xScale: "linear" | "log"
  yScale: "linear" | "log"
  xUnit: string
  yUnit: string
  sizeUnit: string
  xLabel: string
  yLabel: string
  sizeLabel: string
  quadrantLabels: readonly [string, string, string, string]
}

function medianOf(nums: number[]): number {
  if (!nums.length) return 0
  const sorted = [...nums].sort((a, b) => a - b)
  const mid = Math.floor(sorted.length / 2)
  return sorted.length % 2 === 0 ? (sorted[mid - 1] + sorted[mid]) / 2 : sorted[mid]
}

function buildAxisScale(values: number[], mode: "linear" | "log", split?: number) {
  const finite = values.filter((v) => Number.isFinite(v) && (mode === "linear" || v > 0))
  if (mode === "log") {
    const minVal = Math.max(0.01, finite.length ? Math.min(...finite) : 1)
    const maxVal = Math.max(minVal * 10, finite.length ? Math.max(...finite) : 100)
    const loExp = Math.floor(Math.log10(minVal))
    const hiExp = Math.ceil(Math.log10(maxVal))
    const domLo = Math.pow(10, loExp)
    const domHi = Math.pow(10, Math.max(loExp + 1, hiExp))
    const norm = (v: number) => {
      const clamped = Math.max(domLo, Math.min(domHi, v))
      return (Math.log10(clamped) - Math.log10(domLo)) / (Math.log10(domHi) - Math.log10(domLo))
    }
    const ticks: { value: number; pos: number }[] = []
    for (let e = loExp; e <= Math.max(loExp + 1, hiExp); e++) {
      const val = Math.pow(10, e)
      ticks.push({ value: val, pos: norm(val) })
    }
    return { domain: [domLo, domHi] as [number, number], norm, ticks }
  }
  const all = split !== undefined ? [...finite, split] : finite
  const rawLo = all.length ? Math.min(0, ...all) : 0
  const rawHi = all.length ? Math.max(...all) : 100
  const pad = (rawHi - rawLo) * 0.08 || 1
  const [domLo, domHi] = niceDomain([rawLo === 0 ? 0 : rawLo - pad, rawHi + pad])
  const span = Math.max(1e-9, domHi - domLo)
  const norm = (v: number) => Math.max(0, Math.min(1, (v - domLo) / span))
  const ticks = [0, 1, 2, 3, 4].map((i) => {
    const val = domLo + (span / 4) * i
    return { value: val, pos: i / 4 }
  })
  return { domain: [domLo, domHi] as [number, number], norm, ticks }
}

export function extractScatterQuadrantData(frame: RecordFrame, rawConfig: unknown): ScatterQuadrantData {
  const config = scatterQuadrantConfig.parse(rawConfig ?? {})
  const lIdx = colIndex(frame, config.label, true)
  const xIdx = colIndex(frame, config.x, true)
  const yIdx = colIndex(frame, config.y, true)
  const sIdx = colIndex(frame, config.size)
  const cIdx = colIndex(frame, config.color)
  const gIdx = colIndex(frame, config.group)

  const xScaleMode = config.xScale ?? "linear"
  const yScaleMode = config.yScale ?? "linear"

  const rawPoints = frame.rows
    .map((row, idx) => {
      const x = toFinite(row[xIdx])
      const y = toFinite(row[yIdx])
      if (x === null || y === null) return null
      if (xScaleMode === "log" && x <= 0) return null
      if (yScaleMode === "log" && y <= 0) return null
      const size = sIdx >= 0 ? toFinite(row[sIdx]) : null
      const colorRaw = cIdx >= 0 ? row[cIdx] : null
      const colorValue = typeof colorRaw === "number" || typeof colorRaw === "string" ? colorRaw : null
      const group = gIdx >= 0 && row[gIdx] != null ? String(row[gIdx]) : null
      const label = String(row[lIdx] ?? `Point ${idx + 1}`)
      return { id: `${label}-${idx}`, label, x, y, size, colorValue, group, row: rowToRecord(frame, row) }
    })
    .filter((p): p is NonNullable<typeof p> => p !== null)

  const xs = rawPoints.map((p) => p.x)
  const ys = rawPoints.map((p) => p.y)
  const xSplit = config.xSplit ?? medianOf(xs)
  const ySplit = config.ySplit ?? medianOf(ys)

  const xAxis = buildAxisScale(xs, xScaleMode, xSplit)
  const yAxis = buildAxisScale(ys, yScaleMode, ySplit)

  const sizes = rawPoints.map((p) => p.size).filter((v): v is number => v !== null && v >= 0)
  const minS = sizes.length ? Math.min(...sizes) : 0
  const maxS = sizes.length ? Math.max(...sizes) : 1

  const points: ScatterPoint[] = rawPoints.map((p) => {
    const rNorm =
      p.size !== null && maxS > minS
        ? Math.sqrt((p.size - minS) / (maxS - minS))
        : 0.45
    const radius = sizes.length > 0 ? 7 + rNorm * 16 : 9
    const isRight = p.x >= xSplit
    const isTop = p.y >= ySplit
    const quadrant = isTop
      ? isRight
        ? "topRight"
        : "topLeft"
      : isRight
        ? "bottomRight"
        : "bottomLeft"
    return {
      ...p,
      nx: xAxis.norm(p.x),
      ny: yAxis.norm(p.y),
      radius,
      quadrant,
    }
  })

  return {
    points,
    xDomain: xAxis.domain,
    yDomain: yAxis.domain,
    xTicks: xAxis.ticks,
    yTicks: yAxis.ticks,
    xSplit,
    ySplit,
    xSplitPos: xAxis.norm(xSplit),
    ySplitPos: yAxis.norm(ySplit),
    xScale: xScaleMode,
    yScale: yScaleMode,
    xUnit: frame.columns[xIdx]?.unit ?? "",
    yUnit: frame.columns[yIdx]?.unit ?? "",
    sizeUnit: sIdx >= 0 ? (frame.columns[sIdx]?.unit ?? "") : "",
    xLabel: config.xLabel ?? frame.columns[xIdx]?.label ?? config.x,
    yLabel: config.yLabel ?? frame.columns[yIdx]?.label ?? config.y,
    sizeLabel: config.sizeLabel ?? (sIdx >= 0 ? (frame.columns[sIdx]?.label ?? config.size ?? "") : ""),
    quadrantLabels: config.quadrantLabels ?? ["High impact · Priority", "Slow tail · Low freq", "High volume · Fast", "Quiet · Nominal"],
  }
}

// ---------------------------------------------------------------------------
// 4. Lock-Chain & Hierarchy Tree (Visx Tree + Curved Bézier Links)
// ---------------------------------------------------------------------------
export const lockTreeConfig = z.strictObject({
  id: colKey,
  parent: colKey,
  label: colKey,
  mode: colKey.optional(),
  value: colKey.optional(),
  detail: colKey.optional(),
  table: colKey.optional(),
  status: colKey.optional(),
  valueLabel: z.string().max(48).optional(),
})
export type LockTreeConfig = z.infer<typeof lockTreeConfig>

export interface LockTreeNode {
  id: string
  parentId: string | null
  label: string
  mode: string | null
  value: number | null
  detail: string | null
  table: string | null
  status: string
  depth: number
  isRoot: boolean
  blockedCount: number
  x: number // normalized [0..1] horizontal
  y: number // normalized [0..1] vertical
  ancestors: string[]
  descendants: string[]
  row: Record<string, string | number | boolean | null>
}

export interface LockTreeLink {
  id: string
  sourceId: string
  targetId: string
  sourceX: number
  sourceY: number
  targetX: number
  targetY: number
  status: string
  mode: string | null
}

export interface LockTreeData {
  nodes: LockTreeNode[]
  links: LockTreeLink[]
  maxDepth: number
  rootCount: number
  totalBlocked: number
  valueUnit: string
  valueLabel: string
}

interface RawTreeItem {
  id: string
  parentId: string | null
  label: string
  mode: string | null
  value: number | null
  detail: string | null
  table: string | null
  status: string
  row: Record<string, string | number | boolean | null>
  children: RawTreeItem[]
}

export function extractLockTreeData(frame: RecordFrame, rawConfig: unknown): LockTreeData {
  const config = lockTreeConfig.parse(rawConfig ?? {})
  const idIdx = colIndex(frame, config.id, true)
  const parIdx = colIndex(frame, config.parent, true)
  const lblIdx = colIndex(frame, config.label, true)
  const modeIdx = colIndex(frame, config.mode)
  const valIdx = colIndex(frame, config.value)
  const detIdx = colIndex(frame, config.detail)
  const tblIdx = colIndex(frame, config.table)
  const stIdx = colIndex(frame, config.status)

  const byId = new Map<string, RawTreeItem>()
  for (const row of frame.rows) {
    const id = String(row[idIdx] ?? "").trim()
    if (!id || byId.has(id)) continue
    const rawPar = row[parIdx]
    const parentId = rawPar !== null && rawPar !== undefined && String(rawPar).trim() !== "" && String(rawPar).trim() !== id
      ? String(rawPar).trim()
      : null
    byId.set(id, {
      id,
      parentId,
      label: String(row[lblIdx] ?? id),
      mode: modeIdx >= 0 && row[modeIdx] != null ? String(row[modeIdx]) : null,
      value: valIdx >= 0 ? toFinite(row[valIdx]) : null,
      detail: detIdx >= 0 && row[detIdx] != null ? String(row[detIdx]) : null,
      table: tblIdx >= 0 && row[tblIdx] != null ? String(row[tblIdx]) : null,
      status: stIdx >= 0 && row[stIdx] != null ? String(row[stIdx]).toLowerCase() : parentId ? "warning" : "critical",
      row: rowToRecord(frame, row),
      children: [],
    })
  }

  // Attach children while preventing cycles
  const roots: RawTreeItem[] = []
  for (const item of byId.values()) {
    if (item.parentId && byId.has(item.parentId)) {
      // Check for ancestor cycle
      let cur: string | null = item.parentId
      let cyclic = false
      const seen = new Set<string>([item.id])
      while (cur) {
        if (seen.has(cur)) {
          cyclic = true
          break
        }
        seen.add(cur)
        cur = byId.get(cur)?.parentId ?? null
      }
      if (!cyclic) {
        byId.get(item.parentId)!.children.push(item)
        continue
      }
    }
    item.parentId = null
    roots.push(item)
  }

  if (roots.length === 0) {
    return {
      nodes: [],
      links: [],
      maxDepth: 0,
      rootCount: 0,
      totalBlocked: 0,
      valueUnit: valIdx >= 0 ? (frame.columns[valIdx]?.unit ?? "") : "",
      valueLabel: config.valueLabel ?? (valIdx >= 0 ? (frame.columns[valIdx]?.label ?? config.value ?? "") : ""),
    }
  }

  // Wrap roots under a virtual super-root if multiple roots exist
  const virtualRoot: RawTreeItem = {
    id: "__virtual_root__",
    parentId: null,
    label: "",
    mode: null,
    value: null,
    detail: null,
    table: null,
    status: "ok",
    row: {},
    children: roots,
  }

  const rootH = hierarchy(virtualRoot, (d) => d.children)
  const layout = tree<RawTreeItem>().size([1, 1])
  const laid = layout(rootH)

  const realNodes = laid.descendants().filter((d) => d.data.id !== "__virtual_root__")
  const depths = realNodes.map((d) => d.depth - 1)
  const maxDepth = Math.max(0, ...depths)

  const ys = realNodes.map((d) => d.x)
  const minY = Math.min(...ys)
  const maxY = Math.max(...ys)
  const ySpan = maxY - minY

  const posMap = new Map<string, { x: number; y: number }>()
  const nodes: LockTreeNode[] = realNodes.map((d) => {
    const depth = d.depth - 1
    const nx = maxDepth > 0 ? depth / maxDepth : 0.15
    const ny = ySpan > 1e-6 ? (d.x - minY) / ySpan : 0.5
    posMap.set(d.data.id, { x: nx, y: ny })
    const ancestors = d.ancestors().map((a) => a.data.id).filter((id) => id !== "__virtual_root__")
    const descendants = d.descendants().map((c) => c.data.id).filter((id) => id !== "__virtual_root__")
    return {
      id: d.data.id,
      parentId: d.data.parentId,
      label: d.data.label,
      mode: d.data.mode,
      value: d.data.value,
      detail: d.data.detail,
      table: d.data.table,
      status: d.data.status,
      depth,
      isRoot: depth === 0,
      blockedCount: Math.max(0, descendants.length - 1),
      x: nx,
      y: ny,
      ancestors,
      descendants,
      row: d.data.row,
    }
  })

  const links: LockTreeLink[] = []
  for (const node of nodes) {
    if (!node.parentId) continue
    const src = posMap.get(node.parentId)
    const dst = posMap.get(node.id)
    if (!src || !dst) continue
    links.push({
      id: `${node.parentId}->${node.id}`,
      sourceId: node.parentId,
      targetId: node.id,
      sourceX: src.x,
      sourceY: src.y,
      targetX: dst.x,
      targetY: dst.y,
      status: node.status,
      mode: node.mode,
    })
  }

  return {
    nodes,
    links,
    maxDepth,
    rootCount: roots.length,
    totalBlocked: Math.max(0, nodes.length - roots.length),
    valueUnit: valIdx >= 0 ? (frame.columns[valIdx]?.unit ?? "") : "",
    valueLabel: config.valueLabel ?? (valIdx >= 0 ? (frame.columns[valIdx]?.label ?? config.value ?? "") : ""),
  }
}

export function buildBezierLinkPath(sx: number, sy: number, tx: number, ty: number): string {
  const gen = linkHorizontal<{ source: [number, number]; target: [number, number] }, [number, number]>()
    .x((d) => d[0])
    .y((d) => d[1])
  return gen({ source: [sx, sy], target: [tx, ty] }) ?? `M${sx},${sy} L${tx},${ty}`
}

// ---------------------------------------------------------------------------
// 5. Streamgraph Flow (Visx Streamgraph via d3-shape stackOffsetSilhouette/Wiggle)
// ---------------------------------------------------------------------------
export const streamgraphConfig = z.strictObject({
  offset: z.enum(["silhouette", "wiggle", "expand"]).optional(),
  maxSeries: z.number().int().min(2).max(16).optional(),
  labelField: z.string().min(1).max(64).optional(),
})
export type StreamgraphConfig = z.infer<typeof streamgraphConfig>

export interface StreamLayer {
  index: number
  key: string
  name: string
  labels: Record<string, string>
  latest: number
  peak: number
  avg: number
  values: number[]
  points: { timestamp: number; y0: number; y1: number; raw: number }[]
}

export interface StreamgraphData {
  timestamps: number[]
  layers: StreamLayer[]
  yMin: number
  yMax: number
  totals: number[]
  offset: "silhouette" | "wiggle" | "expand"
}

export function extractStreamgraphData(result: QueryResult, rawConfig: unknown): StreamgraphData {
  const config = streamgraphConfig.parse(rawConfig ?? {})
  const maxSeries = config.maxSeries ?? 8
  const offsetMode = config.offset ?? "silhouette"
  const rawSeries = (result.series ?? []).slice(0, maxSeries)
  if (!rawSeries.length) {
    return { timestamps: [], layers: [], yMin: 0, yMax: 1, totals: [], offset: offsetMode }
  }

  const tsSet = new Set<number>()
  for (const s of rawSeries) {
    for (const pt of s.points) {
      if (pt.value !== null && Number.isFinite(pt.value)) tsSet.add(pt.timestamp)
    }
  }
  const timestamps = [...tsSet].sort((a, b) => a - b)
  if (timestamps.length < 2) {
    return { timestamps, layers: [], yMin: 0, yMax: 1, totals: [], offset: offsetMode }
  }

  const keys = rawSeries.map((s, idx) => {
    const labelVal = config.labelField ? s.labels?.[config.labelField] : undefined
    const name = labelVal || s.name || `Series ${idx + 1}`
    return { key: `s_${idx}`, name, labels: s.labels ?? {}, series: s }
  })

  // Build aligned value table
  const seriesMaps = keys.map((k) => {
    const m = new Map<number, number>()
    for (const pt of k.series.points) {
      if (pt.value !== null && Number.isFinite(pt.value)) m.set(pt.timestamp, Math.max(0, pt.value))
    }
    return m
  })

  const table: Record<string, number>[] = timestamps.map((ts) => {
    const row: Record<string, number> = { ts }
    keys.forEach((k, i) => {
      row[k.key] = seriesMaps[i].get(ts) ?? 0
    })
    return row
  })

  const totals = timestamps.map((_, ti) => keys.reduce((acc, k) => acc + (table[ti][k.key] ?? 0), 0))

  const stackGen = stack<Record<string, number>>()
    .keys(keys.map((k) => k.key))
    .order(stackOrderInsideOut)
    .offset(
      offsetMode === "wiggle"
        ? stackOffsetWiggle
        : offsetMode === "expand"
          ? stackOffsetExpand
          : stackOffsetSilhouette,
    )

  const stacked = stackGen(table)

  let yMin = Infinity
  let yMax = -Infinity
  const layers: StreamLayer[] = stacked.map((layer, layerIdx) => {
    const meta = keys.find((k) => k.key === layer.key)!
    const values = table.map((row) => row[meta.key] ?? 0)
    const points = layer.map((seg, ti) => {
      const y0 = Number.isFinite(seg[0]) ? seg[0] : 0
      const y1 = Number.isFinite(seg[1]) ? seg[1] : 0
      if (y0 < yMin) yMin = y0
      if (y1 > yMax) yMax = y1
      return { timestamp: timestamps[ti], y0, y1, raw: values[ti] }
    })
    const latest = values[values.length - 1] ?? 0
    const peak = Math.max(0, ...values)
    const avg = values.length ? values.reduce((a, b) => a + b, 0) / values.length : 0
    return {
      index: layerIdx,
      key: meta.key,
      name: meta.name,
      labels: meta.labels,
      latest,
      peak,
      avg,
      values,
      points,
    }
  })

  if (!Number.isFinite(yMin) || !Number.isFinite(yMax) || yMin === yMax) {
    yMin = -1
    yMax = 1
  }

  return { timestamps, layers, yMin, yMax, totals, offset: offsetMode }
}

export function buildStreamPath(
  points: { timestamp: number; y0: number; y1: number }[],
  xOf: (ts: number) => number,
  yOf: (v: number) => number,
): string {
  const gen = area<{ timestamp: number; y0: number; y1: number }>()
    .x((d) => xOf(d.timestamp))
    .y0((d) => yOf(d.y0))
    .y1((d) => yOf(d.y1))
    .curve(curveCatmullRom.alpha(0.5))
  return gen(points) ?? ""
}

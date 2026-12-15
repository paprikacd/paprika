import { z } from "zod"

const colKey = z.string().min(1).max(128)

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

export const streamgraphConfig = z.strictObject({
  offset: z.enum(["silhouette", "wiggle", "expand"]).optional(),
  maxSeries: z.number().int().min(2).max(16).optional(),
  labelField: z.string().min(1).max(64).optional(),
})
export type StreamgraphConfig = z.infer<typeof streamgraphConfig>

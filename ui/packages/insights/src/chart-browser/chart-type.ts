import type { WidgetDefinition } from "../widget-registry"
import type { ChartTypeNote } from "./chart-types"

export const KIND_LABELS = { metrics: "Metrics", traces: "Traces", records: "Records" } as const
export type DataKind = keyof typeof KIND_LABELS

/** A chart the widget library offers, with what the browser says about it. */
export interface ChartType {
  readonly definition: WidgetDefinition
  readonly note: ChartTypeNote
}

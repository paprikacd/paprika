import {
  CapacityDemandStatistic,
  CapacityHistoryState,
  CapacityResourceKind,
  type CapacityScenarioRow,
  type GetClusterCapacityScenariosResponse,
} from "@/gen/paprika/v1/api_pb"

export interface ScenarioQueryParams {
  resource: CapacityResourceKind
  statistic: CapacityDemandStatistic
  windowHours: number
  reservePercent: number
  growthPerWeek: number
  horizonWeeks: number
  addedCapacity: number | null
}

export const defaultScenario: ScenarioQueryParams = {
  resource: CapacityResourceKind.CPU,
  statistic: CapacityDemandStatistic.AGGREGATE_P95,
  windowHours: 168,
  reservePercent: 20,
  growthPerWeek: 5,
  horizonWeeks: 8,
  addedCapacity: null,
}

export function formatQty(value: number, unit: string): string {
  const rounded = Math.abs(value - Math.round(value)) < 0.005 ? Math.round(value).toString() : value.toFixed(1)
  return unit ? `${rounded} ${unit}` : rounded
}

export function statisticLabel(statistic: CapacityDemandStatistic | undefined): string {
  switch (statistic) {
    case CapacityDemandStatistic.AGGREGATE_P99: return "p99"
    case CapacityDemandStatistic.AGGREGATE_P50: return "p50"
    default: return "p95"
  }
}

export function historyWords(state: CapacityHistoryState | undefined): string {
  switch (state) {
    case CapacityHistoryState.SUFFICIENT: return "Enough history"
    case CapacityHistoryState.INSUFFICIENT: return "Too little history"
    case CapacityHistoryState.INCOMPATIBLE: return "History that does not fit"
    default: return "No history"
  }
}

/** A line can only be drawn from a demand that was measured. */
export const canProject = (data: GetClusterCapacityScenariosResponse) =>
  data.history?.state === CapacityHistoryState.SUFFICIENT && data.aggregateDemandValid

/** What the page says about one scenario. It is arithmetic on an assumption, and reads like one. */
export function scenarioSay(data: GetClusterCapacityScenariosResponse, row: CapacityScenarioRow) {
  const unit = data.unitLabel || "vCPU"
  if (!canProject(data) || !row.projectionEnabled) return "There is not enough history to say when. What it has now is still shown."
  const demand = `Demand is ${formatQty(data.aggregateDemand, unit)}. If it grows by ${formatQty(data.assumedGrowthPerWeek, "")} a week, it`
  if (!row.crossingAvailable) return `${demand} does not reach the ${formatQty(row.usableCapacity, unit)} that can be used.`
  if (row.crossingWeeks <= 0) return `Demand is ${formatQty(data.aggregateDemand, unit)}, and ${formatQty(row.usableCapacity, unit)} can be used.`
  return `${demand} reaches the ${formatQty(row.usableCapacity, unit)} that can be used in ${row.crossingWeeks.toFixed(1)} weeks.`
}

import { Station } from "@/components/line/station"
import type { CapacityScenarioRow, GetClusterCapacityScenariosResponse } from "@/gen/paprika/v1/api_pb"
import { canProject, formatQty, statisticLabel } from "./capacity-scenario-model"

/** Demand from today on, against what the cluster has and what of it may be used. */
export function CapacityScenarioChart({ data, row }: { data: GetClusterCapacityScenariosResponse; row: CapacityScenarioRow }) {
  const unit = data.unitLabel || "vCPU"
  const horizon = Math.max(1, data.horizonWeeks || 8)
  const projected = canProject(data)
  const most = Math.max(row.allocatable, projected ? data.aggregateDemand : 0, 1) * 1.12
  const top = (value: number) => 100 - (100 * Math.min(most, Math.max(0, value))) / most
  const growth = data.assumedGrowthPerWeek
  // The demand leaves the drawing at the top or at the last week, whichever is first.
  const lastWeek = growth > 0 ? Math.min(horizon, Math.max(0, (most - data.aggregateDemand) / growth)) : horizon
  const lastDemand = data.aggregateDemand + growth * lastWeek
  const crosses = projected && row.projectionEnabled && row.crossingAvailable && row.crossingWeeks >= 0 && row.crossingWeeks <= horizon
  const label = "absolute text-meta leading-4 whitespace-nowrap"
  return <div className="min-w-0">
    <div className="relative h-[230px]">
      <svg viewBox="0 0 100 100" preserveAspectRatio="none" role="img" aria-label={`Capacity scenario comparison plot in ${unit} across ${horizon} weeks`} className="absolute inset-0 size-full fill-none [&_path]:[vector-effect:non-scaling-stroke]">
        <path d={`M0 ${top(row.allocatable)}H100`} className="stroke-ahead" strokeWidth={1.5} strokeDasharray="6 5"/>
        <path d={`M0 ${top(row.usableCapacity)}H100`} className="stroke-status-degraded-line" strokeWidth={2.5}/>
        {projected && <path d={`M0 ${top(data.aggregateDemand)}L${(100 * lastWeek) / horizon} ${top(lastDemand)}`} className="stroke-line" strokeWidth={3} strokeDasharray="3 6"/>}
        <path d="M0 99.8H100" className="stroke-rule-strong" strokeWidth={1}/>
      </svg>
      <span className={`${label} left-0 -translate-y-full text-muted-foreground`} style={{ top: `${top(row.allocatable)}%` }}>{formatQty(row.allocatable, unit)} in all</span>
      <span className={`${label} left-0 pt-1 font-medium`} style={{ top: `${top(row.usableCapacity)}%` }}>{formatQty(row.usableCapacity, unit)} usable, {Math.round(row.reservePercent)}% kept free</span>
      {projected && <>
        <span aria-hidden="true" className="absolute -translate-y-1/2" style={{ top: `${top(data.aggregateDemand)}%` }}><i className="block size-2.5 rounded-full bg-line"/></span>
        <span className={`${label} left-4 pt-1.5 font-medium`} style={{ top: `${top(data.aggregateDemand)}%` }}>{formatQty(data.aggregateDemand, unit)} now, {statisticLabel(data.history?.statistic)}</span>
      </>}
      {crosses && <span className="absolute -translate-x-1/2 -translate-y-1/2" style={{ left: `${(100 * row.crossingWeeks) / horizon}%`, top: `${top(row.usableCapacity)}%` }}><Station state="warn"/></span>}
    </div>
    <p aria-hidden="true" className="flex justify-between pt-1.5 text-meta leading-4 text-muted-foreground"><span>today</span><span>in {formatQty(horizon / 2, "")} weeks</span><span>in {horizon} weeks</span></p>
  </div>
}

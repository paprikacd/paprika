"use client"

import { useState, type FormEvent, type ReactNode } from "react"

import { ConsoleButton } from "@/components/ui/console-button"
import { CapacityDemandStatistic, CapacityResourceKind } from "@/gen/paprika/v1/api_pb"
import { defaultScenario, type ScenarioQueryParams } from "./capacity-scenario-model"

const field = "h-9 w-full min-w-0 rounded-[4px] border border-rule-strong bg-card px-2.5 text-console font-normal text-foreground pointer-coarse:h-11"

function Labelled({ label, children }: { label: string; children: ReactNode }) {
  return <label className="grid min-w-0 content-start gap-1.5 text-note font-medium">{label}{children}</label>
}

const within = (text: string, low: number, high: number, fallback: number) => {
  const value = Number(text)
  return text.trim() !== "" && Number.isFinite(value) && value >= low && value <= high ? value : fallback
}

export function CapacityScenarioForm({ onApply }: { onApply: (params: ScenarioQueryParams) => void }) {
  const [resource, setResource] = useState<CapacityResourceKind>(CapacityResourceKind.CPU)
  const [statistic, setStatistic] = useState<CapacityDemandStatistic>(CapacityDemandStatistic.AGGREGATE_P95)
  const [windowHours, setWindowHours] = useState("168")
  const [reserve, setReserve] = useState("20")
  const [growth, setGrowth] = useState("5")
  const [added, setAdded] = useState("20")

  function pickResource(next: CapacityResourceKind) {
    setResource(next)
    // The first guesses fit the unit, unless the reader has changed them.
    if (next === CapacityResourceKind.MEMORY && growth === "5") {
      setGrowth("16")
      setAdded("64")
    } else if (next === CapacityResourceKind.CPU && growth === "16") {
      setGrowth("5")
      setAdded("20")
    }
  }

  function submit(event: FormEvent) {
    event.preventDefault()
    const more = Number(added)
    onApply({
      resource, statistic,
      windowHours: within(windowHours, 1, Infinity, defaultScenario.windowHours),
      reservePercent: within(reserve, 0, 95, defaultScenario.reservePercent),
      growthPerWeek: within(growth, 0, Infinity, defaultScenario.growthPerWeek),
      horizonWeeks: defaultScenario.horizonWeeks,
      addedCapacity: Number.isFinite(more) && more > 0 ? more : null,
    })
  }

  return <form onSubmit={submit} aria-label="Compare capacity scenario assumptions" className="mt-4 grid grid-cols-2 items-end gap-3 border-t border-rule pt-4 sm:grid-cols-3 xl:grid-cols-[repeat(6,minmax(0,1fr))_auto]">
    <Labelled label="Resource"><select className={field} value={String(resource)} onChange={event => pickResource(Number(event.target.value) as CapacityResourceKind)}>
      <option value={String(CapacityResourceKind.CPU)}>CPU (vCPU)</option><option value={String(CapacityResourceKind.MEMORY)}>Memory (GiB)</option>
    </select></Labelled>
    <Labelled label="Demand is"><select className={field} value={String(statistic)} onChange={event => setStatistic(Number(event.target.value) as CapacityDemandStatistic)}>
      <option value={String(CapacityDemandStatistic.AGGREGATE_P95)}>Its p95</option><option value={String(CapacityDemandStatistic.AGGREGATE_P99)}>Its p99</option><option value={String(CapacityDemandStatistic.AGGREGATE_P50)}>Its p50</option>
    </select></Labelled>
    <Labelled label="Over the last"><select className={field} value={windowHours} onChange={event => setWindowHours(event.target.value)}>
      <option value="24">24 hours</option><option value="168">7 days</option><option value="336">14 days</option>
    </select></Labelled>
    <Labelled label="Reserve (%)"><input className={field} type="number" min={0} max={95} step={1} value={reserve} onChange={event => setReserve(event.target.value)}/></Labelled>
    <Labelled label="Growth a week"><input className={field} type="number" min={0} step={0.5} value={growth} onChange={event => setGrowth(event.target.value)}/></Labelled>
    <Labelled label="Add capacity"><input className={field} type="number" min={1} step={1} value={added} onChange={event => setAdded(event.target.value)}/></Labelled>
    <ConsoleButton type="submit" tone="primary">Apply</ConsoleButton>
  </form>
}

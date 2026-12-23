"use client"

import type { PromiseClient } from "@connectrpc/connect"
import { useQuery } from "@tanstack/react-query"
import { useId, useMemo, useState } from "react"

import { Roster, RosterCell, RosterHead, RosterName, rosterNameClass, RosterRow } from "@/components/line/roster"
import { Facts, Section } from "@/components/line/section"
import { ConsoleButton } from "@/components/ui/console-button"
import { Seg } from "@/components/ui/seg"
import type { PaprikaService } from "@/gen/paprika/v1/api_connect"
import {
  CapacityScenarioDeltaInput,
  DataState,
  GetClusterCapacityScenariosRequest,
  type CapacityScenarioRow,
  type GetClusterCapacityScenariosResponse,
} from "@/gen/paprika/v1/api_pb"
import { getFleetClient } from "@/lib/fleet-client"
import { CapacityScenarioChart } from "./capacity-scenario-chart"
import { CapacityScenarioForm } from "./capacity-scenario-form"
import { canProject, defaultScenario, formatQty, historyWords, scenarioSay, statisticLabel } from "./capacity-scenario-model"

export type CapacityScenarioClient = Pick<
  PromiseClient<typeof PaprikaService>,
  "getClusterCapacityScenarios"
>

export interface CapacityScenarioPlannerProps {
  namespace: string
  clusterName: string
  client?: Partial<CapacityScenarioClient>
}

export function CapacityScenarioPlanner({ namespace, clusterName, client }: CapacityScenarioPlannerProps) {
  const resolved = useMemo(() => client ?? getFleetClient(), [client])
  const evaluate = resolved.getClusterCapacityScenarios
  const [params, setParams] = useState(defaultScenario)
  const [editing, setEditing] = useState(false)
  const [explaining, setExplaining] = useState(false)
  const [selectedId, setSelectedId] = useState("")
  const formId = useId()
  const workId = useId()

  const query = useQuery({
    queryKey: ["console", "cluster-capacity-scenarios", namespace, clusterName, params],
    queryFn: ({ signal }) => evaluate!(
      new GetClusterCapacityScenariosRequest({
        namespace,
        name: clusterName,
        resource: params.resource,
        statistic: params.statistic,
        historyWindowSeconds: BigInt(params.windowHours * 3600),
        reservePercent: params.reservePercent,
        assumedGrowthPerWeek: params.growthPerWeek,
        horizonWeeks: params.horizonWeeks,
        scenarios: params.addedCapacity ? [new CapacityScenarioDeltaInput({ id: `add-${params.addedCapacity}`, addedCapacity: params.addedCapacity })] : [],
      }),
      { signal },
    ),
    enabled: typeof evaluate === "function" && namespace !== "" && clusterName !== "",
  })
  if (typeof evaluate !== "function") return null

  const data = query.data
  const usable = data?.state === DataState.OK && data.scenarios.length > 0 ? data : undefined
  const row = usable?.scenarios.find(item => item.id === selectedId) ?? usable?.scenarios.find(item => item.isBaseline) ?? usable?.scenarios[0]

  return <Section title="When it runs out" meta="It only calculates. It adds no machines.">
    {query.isLoading ? <p role="status" className="py-4 text-muted-foreground">Reading what it has and what it used</p>
      : query.isError ? <p role="alert" className="py-4 text-status-failed-text">The capacity of {namespace}/{clusterName} could not be read.</p>
      : !usable || !row ? <p className="py-2 text-(--text-secondary)">This cannot be worked out here. {data?.unavailableReason || "Nothing reports what this cluster can hand out."}</p>
      : <>
        <div className="grid gap-x-9 gap-y-6 pt-2 md:grid-cols-[250px_minmax(0,1fr)]">
          <div>
            {canProject(usable) && row.projectionEnabled && row.crossingAvailable && row.crossingWeeks > 0
              ? <p className="font-cond text-title leading-[54px] font-semibold tracking-[-0.9px] whitespace-nowrap">{row.crossingWeeks.toFixed(1)} weeks</p>
              : <p className="font-cond text-[34px] leading-10 font-semibold">{!canProject(usable) || !row.projectionEnabled ? "Not known" : row.crossingAvailable ? "It is there now" : "It does not"}</p>}
            <p className="pt-1 text-(--text-secondary)">{scenarioSay(usable, row)}</p>
            {usable.scenarios.length > 1 && <div className="pt-3">
              <p className="pb-1.5 text-note text-muted-foreground">With</p>
              <Seg label="Capacity" value={row.id} onValueChange={setSelectedId} options={usable.scenarios.map(item => ({ value: item.id, label: item.isBaseline ? "What it has" : item.label }))}/>
            </div>}
          </div>
          <CapacityScenarioChart data={usable} row={row}/>
        </div>
        {!canProject(usable) && <p role="status" className="pt-4 text-status-degraded-text">{usable.history?.unavailableReason || "Too little of its use was kept to say when it runs out. A gap is never counted as zero."}</p>}
        <ScenarioTable data={usable} selected={row} onSelect={setSelectedId}/>
      </>}
    <div className="flex flex-wrap gap-2.5 pt-4">
      <ConsoleButton aria-expanded={editing} aria-controls={formId} onClick={() => setEditing(!editing)}>Try other numbers</ConsoleButton>
      {usable && <ConsoleButton tone="quiet" aria-expanded={explaining} aria-controls={workId} onClick={() => setExplaining(!explaining)}>How we work it out</ConsoleButton>}
    </div>
    <div id={formId}>{editing && <CapacityScenarioForm onApply={setParams}/>}</div>
    <div id={workId}>{explaining && usable && <Working data={usable}/>}</div>
  </Section>
}

function ScenarioTable({ data, selected, onSelect }: { data: GetClusterCapacityScenariosResponse; selected: CapacityScenarioRow; onSelect: (id: string) => void }) {
  const unit = data.unitLabel || "vCPU"
  return <Roster label="Capacity scenarios comparison" className="mt-5">
    <thead><tr>
      <RosterHead>Scenario</RosterHead><RosterHead wide end>In all</RosterHead><RosterHead wide end>Kept free</RosterHead><RosterHead wide end>Usable</RosterHead><RosterHead wide end>Demand</RosterHead><RosterHead end>Demand meets it</RosterHead>
    </tr></thead>
    <tbody>{data.scenarios.map(row => <RosterRow key={row.id} data-state={row.id === selected.id ? "selected" : undefined}>
      <RosterName note={`${formatQty(row.usableCapacity, unit)} usable of ${formatQty(row.allocatable, unit)}`}><button type="button" aria-pressed={row.id === selected.id} onClick={() => onSelect(row.id)} className={rosterNameClass}>{row.isBaseline ? "What it has" : row.label}</button></RosterName>
      <RosterCell wide end>{formatQty(row.allocatable, unit)}</RosterCell>
      <RosterCell wide end>{formatQty(row.reserveCapacity, unit)}, {Math.round(row.reservePercent)}%</RosterCell>
      <RosterCell wide end>{formatQty(row.usableCapacity, unit)}</RosterCell>
      <RosterCell wide end>{row.aggregateDemandValid ? formatQty(row.aggregateDemand, unit) : "Not known"}</RosterCell>
      <RosterCell end className="text-foreground">{row.intersectionLabel}</RosterCell>
    </RosterRow>)}</tbody>
  </Roster>
}

/** Every input behind the numbers, so the reader can check them. */
function Working({ data }: { data: GetClusterCapacityScenariosResponse }) {
  const unit = data.unitLabel || "vCPU"
  const { live, history } = data
  const known = (available: boolean | undefined, value: number | undefined) => available && value !== undefined ? formatQty(value, unit) : "Not known"
  const notes = [data.assumptionNotice, data.schedulabilityNotice, data.hpaNotice].filter(Boolean)
  return <div className="mt-4 grid gap-x-10 gap-y-5 border-t border-rule pt-4 md:grid-cols-2">
    <div>
      <h3 className="pb-1.5 font-cond text-count font-semibold">Now, and what is assumed</h3>
      <Facts items={[
        { label: "Can hand out", value: known(live?.allocatableAvailable, live?.allocatable) },
        { label: "Reserved by pods", value: known(live?.requestedAvailable, live?.requested) },
        { label: "In use", value: <>{known(live?.currentUsedAvailable, live?.currentUsed)}{live?.usageProvider && `, from ${live.usageProvider}`}</> },
        { label: "Demand", value: data.aggregateDemandValid ? formatQty(data.aggregateDemand, unit) : "Not known" },
        { label: "Kept free", value: `${Math.round(data.reservePercent)}%` },
        { label: "Growth", value: `${formatQty(data.assumedGrowthPerWeek, unit)} a week, in a straight line` },
      ]}/>
    </div>
    <div>
      <h3 className="pb-1.5 font-cond text-count font-semibold">Where demand comes from</h3>
      <Facts items={[
        { label: "History", value: historyWords(history?.state) },
        { label: "Statistic", value: `${statisticLabel(history?.statistic)} of the whole cluster over time` },
        { label: "Of", value: history?.population || data.scopeLabel || "Not known" },
        { label: "Over", value: history?.historyIntervalLabel || "Not known" },
        { label: "One reading every", value: history?.cadenceSeconds ? `${history.cadenceSeconds} s` : "Not known" },
        { label: "Readings kept", value: history ? `${history.validSampleCount} of ${history.expectedSampleCount}, ${history.coveragePercent.toFixed(1)}%` : "None" },
      ]}/>
    </div>
    {notes.length > 0 && <div className="max-w-[80ch] space-y-1.5 text-note text-(--text-secondary) md:col-span-2">{notes.map(note => <p key={note}>{note}</p>)}</div>}
  </div>
}

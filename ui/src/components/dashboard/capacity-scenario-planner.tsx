"use client"

import type { PromiseClient } from "@connectrpc/connect"
import { useQuery } from "@tanstack/react-query"
import {
  AlertTriangle,
  Box,
  GitBranch,
  Info,
  Layers,
  SlidersHorizontal,
} from "lucide-react"
import { useMemo, useState } from "react"

import { Blueprint, BoardHeader } from "@/components/ui/blueprint"
import { StatusPill } from "@/components/ui/status-chip"
import type { PaprikaService } from "@/gen/paprika/v1/api_connect"
import {
  CapacityDemandStatistic,
  CapacityHistoryState,
  CapacityResourceKind,
  CapacityScenarioDeltaInput,
  DataState,
  GetClusterCapacityScenariosRequest,
  type CapacityScenarioRow,
  type GetClusterCapacityScenariosResponse,
} from "@/gen/paprika/v1/api_pb"
import { getFleetClient } from "@/lib/fleet-client"
import { cn } from "@/lib/utils"

export type CapacityScenarioClient = Pick<
  PromiseClient<typeof PaprikaService>,
  "getClusterCapacityScenarios"
>

export interface CapacityScenarioPlannerProps {
  namespace: string
  clusterName: string
  boardIndex?: string
  client?: Partial<CapacityScenarioClient>
}

interface ScenarioQueryParams {
  resource: CapacityResourceKind
  statistic: CapacityDemandStatistic
  windowHours: number
  reservePercent: number
  growthPerWeek: number
  horizonWeeks: number
  addedCapacity: number | null
}

function formatQty(val: number, unit: string): string {
  const rounded = Math.abs(val - Math.round(val)) < 0.005
    ? Math.round(val).toString()
    : val.toFixed(1)
  return `${rounded} ${unit}`
}

function statisticShortLabel(stat: CapacityDemandStatistic | undefined): string {
  switch (stat) {
    case CapacityDemandStatistic.AGGREGATE_P99:
      return "p99"
    case CapacityDemandStatistic.AGGREGATE_P50:
      return "p50"
    case CapacityDemandStatistic.AGGREGATE_P95:
    default:
      return "p95"
  }
}

function historyStateLabel(state: CapacityHistoryState | undefined): {
  label: string
  tone: "healthy" | "degraded" | "unknown" | "failed"
} {
  switch (state) {
    case CapacityHistoryState.SUFFICIENT:
      return { label: "Sufficient history", tone: "healthy" }
    case CapacityHistoryState.INSUFFICIENT:
      return { label: "Insufficient history", tone: "degraded" }
    case CapacityHistoryState.INCOMPATIBLE:
      return { label: "Incompatible history", tone: "failed" }
    case CapacityHistoryState.MISSING:
    default:
      return { label: "No history", tone: "unknown" }
  }
}

function buildNiceTicks(maxVal: number): number[] {
  if (maxVal <= 0) return [0, 20, 40, 60, 80, 100]
  const rawStep = maxVal / 5
  const mag = 10 ** Math.floor(Math.log10(rawStep))
  const norm = rawStep / mag
  let step = mag
  if (norm > 5) step = 10 * mag
  else if (norm > 2) step = 5 * mag
  else if (norm > 1) step = 2 * mag
  const top = Math.ceil(maxVal / step) * step
  const ticks: number[] = []
  for (let v = 0; v <= top + step * 0.01; v += step) {
    ticks.push(Math.round(v * 100) / 100)
  }
  return ticks
}

function ScenarioComparisonChart({
  data,
  selectedScenarioId,
}: {
  data: GetClusterCapacityScenariosResponse
  selectedScenarioId: string
}) {
  const unit = data.unitLabel || "vCPU"
  const statShort = statisticShortLabel(data.history?.statistic)
  const scenarios = data.scenarios
  const baseline = scenarios.find((r) => r.isBaseline) ?? scenarios[0]
  const comparison =
    scenarios.find((r) => r.id === selectedScenarioId && !r.isBaseline) ??
    scenarios.find((r) => !r.isBaseline)

  const horizon = Math.max(1, data.horizonWeeks || 8)
  const maxAlloc = Math.max(
    baseline?.allocatable ?? 0,
    comparison?.allocatable ?? 0,
    data.aggregateDemandValid ? data.aggregateDemand : 0,
    10
  )
  const yTicks = buildNiceTicks(maxAlloc * 1.08)
  const yMax = yTicks[yTicks.length - 1] || maxAlloc

  // Pure in-tree SVG coordinates (zero external charting libraries).
  const svgW = 700
  const svgH = 266
  const padL = 52
  const padR = 205
  const padT = 26
  const padB = 38
  const plotW = svgW - padL - padR
  const plotH = svgH - padT - padB

  const xForWeek = (week: number) =>
    padL + (Math.max(0, Math.min(horizon, week)) / horizon) * plotW
  const yForVal = (val: number) =>
    padT + plotH - (Math.max(0, Math.min(yMax, val)) / yMax) * plotH

  const xTickCount = Math.min(8, Math.max(4, Math.round(horizon)))
  const xTicks = Array.from({ length: xTickCount + 1 }, (_, i) =>
    Math.round(((horizon * i) / xTickCount) * 10) / 10
  )

  const historySufficient =
    data.history?.state === CapacityHistoryState.SUFFICIENT &&
    data.aggregateDemandValid

  const growth = data.assumedGrowthPerWeek
  const aggStart = data.aggregateDemand
  const maxUsable = Math.max(
    baseline?.usableCapacity ?? 0,
    comparison?.usableCapacity ?? 0
  )

  // Compute demand line end coordinate cleanly clipped at either the highest
  // scenario's usable crossing or the chart horizon / yMax.
  let endWeek = horizon
  let endDemand = aggStart + growth * horizon
  if (historySufficient && growth > 0 && maxUsable > aggStart) {
    const topCross = (maxUsable - aggStart) / growth
    if (topCross <= horizon) {
      endWeek = topCross
      endDemand = maxUsable
    }
  }
  if (endDemand > yMax && growth > 0) {
    endWeek = Math.max(0, (yMax - aggStart) / growth)
    endDemand = yMax
  }

  const crossingRows = [baseline, comparison].filter(
    (r): r is CapacityScenarioRow =>
      Boolean(
        r &&
          historySufficient &&
          r.projectionEnabled &&
          r.crossingAvailable &&
          r.crossingWeeks >= 0 &&
          r.crossingWeeks <= horizon
      )
  )

  const legendX = padL + plotW + 16
  const legendItems = [
    ...(comparison
      ? [
          {
            label: `Allocatable (${comparison.label})`,
            sub: formatQty(comparison.allocatable, unit),
            stroke: "#3B6FA0",
            dashed: true,
          },
          {
            label: `Usable (${comparison.label})`,
            sub: formatQty(comparison.usableCapacity, unit),
            stroke: "#2F6396",
            dashed: false,
          },
        ]
      : []),
    ...(baseline
      ? [
          {
            label: "Allocatable (Baseline)",
            sub: formatQty(baseline.allocatable, unit),
            stroke: "#7B8898",
            dashed: true,
          },
          {
            label: "Usable (Baseline)",
            sub: formatQty(baseline.usableCapacity, unit),
            stroke: "#475569",
            dashed: false,
          },
        ]
      : []),
    ...(historySufficient
      ? [
          {
            label: `Demand (aggregate ${statShort})`,
            sub: `${formatQty(aggStart, unit)} + ${formatQty(growth, unit)}/wk`,
            stroke: "#2E8540",
            dashed: false,
          },
        ]
      : []),
  ]

  return (
    <div className="border border-rule bg-card">
      <div className="flex flex-wrap items-center justify-between gap-2 border-b border-rule px-3.5 py-2">
        <span className="font-mono text-kicker font-semibold tracking-[0.14em] text-neutral-800 uppercase">
          Scenario comparison (schematic)
        </span>
        <span className="font-mono text-kicker text-neutral-600">
          Declared linear assumptions · not a forecast
        </span>
      </div>

      <div className="p-3">
        <svg
          viewBox={`0 0 ${svgW} ${svgH}`}
          role="img"
          aria-label={`Capacity scenario comparison plot in ${unit} across ${horizon} weeks`}
          className="block h-auto w-full"
        >
          {/* Y-axis label */}
          <text
            x={padL - 8}
            y={padT - 10}
            textAnchor="end"
            fontSize="10"
            fill="#525B66"
            fontFamily="ui-monospace, SFMono-Regular, monospace"
          >
            {unit}
          </text>

          {/* Horizontal gridlines + Y ticks */}
          {yTicks.map((tick) => {
            const y = yForVal(tick)
            return (
              <g key={tick}>
                <line
                  x1={padL}
                  y1={y}
                  x2={padL + plotW}
                  y2={y}
                  stroke="#E5E9EF"
                  strokeWidth="1"
                />
                <text
                  x={padL - 8}
                  y={y + 3.5}
                  textAnchor="end"
                  fontSize="10"
                  fill="#525B66"
                  fontFamily="ui-monospace, SFMono-Regular, monospace"
                >
                  {tick}
                </text>
              </g>
            )
          })}

          {/* Axes */}
          <line
            x1={padL}
            y1={padT}
            x2={padL}
            y2={padT + plotH}
            stroke="#9AA4B2"
            strokeWidth="1.2"
          />
          <line
            x1={padL}
            y1={padT + plotH}
            x2={padL + plotW}
            y2={padT + plotH}
            stroke="#9AA4B2"
            strokeWidth="1.2"
          />

          {/* X ticks */}
          {xTicks.map((w) => {
            const x = xForWeek(w)
            return (
              <g key={w}>
                <line
                  x1={x}
                  y1={padT + plotH}
                  x2={x}
                  y2={padT + plotH + 4}
                  stroke="#9AA4B2"
                  strokeWidth="1"
                />
                <text
                  x={x}
                  y={padT + plotH + 17}
                  textAnchor="middle"
                  fontSize="10"
                  fill="#525B66"
                  fontFamily="ui-monospace, SFMono-Regular, monospace"
                >
                  {w.toFixed(1)}
                </text>
              </g>
            )
          })}
          <text
            x={padL + plotW + 18}
            y={padT + plotH + 17}
            textAnchor="start"
            fontSize="10"
            fill="#525B66"
            fontFamily="ui-monospace, SFMono-Regular, monospace"
          >
            Weeks
          </text>

          {/* Baseline allocatable (dashed gray) & usable (solid gray) */}
          {baseline ? (
            <>
              <line
                x1={padL}
                y1={yForVal(baseline.allocatable)}
                x2={padL + plotW}
                y2={yForVal(baseline.allocatable)}
                stroke="#7B8898"
                strokeWidth="1.4"
                strokeDasharray="5 4"
              />
              <line
                x1={padL}
                y1={yForVal(baseline.usableCapacity)}
                x2={padL + plotW}
                y2={yForVal(baseline.usableCapacity)}
                stroke="#475569"
                strokeWidth="1.8"
              />
            </>
          ) : null}

          {/* Expanded scenario allocatable (dashed steel-blue) & usable (solid steel-blue) */}
          {comparison ? (
            <>
              <line
                x1={padL}
                y1={yForVal(comparison.allocatable)}
                x2={padL + plotW}
                y2={yForVal(comparison.allocatable)}
                stroke="#3B6FA0"
                strokeWidth="1.6"
                strokeDasharray="5 4"
              />
              <line
                x1={padL}
                y1={yForVal(comparison.usableCapacity)}
                x2={padL + plotW}
                y2={yForVal(comparison.usableCapacity)}
                stroke="#2F6396"
                strokeWidth="2.1"
              />
            </>
          ) : null}

          {/* Aggregate demand assumption trajectory (ONLY when history is sufficient) */}
          {historySufficient ? (
            <>
              <line
                x1={xForWeek(0)}
                y1={yForVal(aggStart)}
                x2={xForWeek(endWeek)}
                y2={yForVal(endDemand)}
                stroke="#2E8540"
                strokeWidth="2.4"
              />
              <circle
                cx={xForWeek(0)}
                cy={yForVal(aggStart)}
                r="4"
                fill="#2E8540"
              />
            </>
          ) : null}

          {/* Scenario intersection markers + non-overlapping callout boxes */}
          {crossingRows.map((row, idx) => {
            const cx = xForWeek(row.crossingWeeks)
            const cy = yForVal(row.usableCapacity)
            const boxW = 136
            const boxH = 34
            const rawBoxX = cx - boxW / 2
            const boxX = Math.max(
              padL + 4,
              Math.min(padL + plotW - boxW - 4, rawBoxX)
            )
            // Keep callout cleanly below the intersection line, staggering if needed
            const baseBoxY = Math.min(
              padT + plotH - boxH - 8,
              cy + 16 + (idx === 1 && crossingRows.length > 1 && Math.abs(cx - xForWeek(crossingRows[0].crossingWeeks)) < 140 ? 40 : 0)
            )
            return (
              <g key={row.id}>
                <line
                  x1={cx}
                  y1={cy}
                  x2={cx}
                  y2={padT + plotH}
                  stroke="#94A3B8"
                  strokeWidth="1.2"
                  strokeDasharray="3 3"
                />
                <circle
                  cx={cx}
                  cy={cy}
                  r="4.2"
                  fill="#FFFFFF"
                  stroke={row.isBaseline ? "#1F2937" : "#2F6396"}
                  strokeWidth="2"
                />
                <rect
                  x={boxX}
                  y={baseBoxY}
                  width={boxW}
                  height={boxH}
                  rx="3"
                  fill="#FFFFFF"
                  fillOpacity="0.96"
                  stroke="#CBD5E1"
                  strokeWidth="1"
                />
                <text
                  x={boxX + boxW / 2}
                  y={baseBoxY + 13}
                  textAnchor="middle"
                  fontSize="9.5"
                  fill="#475569"
                  fontFamily="ui-sans-serif, system-ui, sans-serif"
                >
                  Scenario intersection
                </text>
                <text
                  x={boxX + boxW / 2}
                  y={baseBoxY + 26}
                  textAnchor="middle"
                  fontSize="9.5"
                  fontWeight="600"
                  fill="#0F172A"
                  fontFamily="ui-monospace, SFMono-Regular, monospace"
                >
                  {formatQty(row.usableCapacity, unit)} at{" "}
                  {row.crossingWeeks.toFixed(1)} wk
                </text>
              </g>
            )
          })}

          {/* Right-side schematic legend */}
          {legendItems.map((item, i) => {
            const y = padT + 14 + i * 38
            return (
              <g key={item.label}>
                <line
                  x1={legendX}
                  y1={y}
                  x2={legendX + 22}
                  y2={y}
                  stroke={item.stroke}
                  strokeWidth="2"
                  strokeDasharray={item.dashed ? "5 3" : undefined}
                />
                <text
                  x={legendX + 28}
                  y={y + 3}
                  fontSize="10"
                  fontWeight="600"
                  fill="#1E293B"
                  fontFamily="ui-sans-serif, system-ui, sans-serif"
                >
                  {item.label}
                </text>
                <text
                  x={legendX + 28}
                  y={y + 16}
                  fontSize="9.5"
                  fill="#64748B"
                  fontFamily="ui-monospace, SFMono-Regular, monospace"
                >
                  {item.sub}
                </text>
              </g>
            )
          })}
        </svg>

        {!historySufficient ? (
          <div
            role="status"
            className="mt-2.5 flex items-start gap-2 border border-status-degraded-line/60 bg-status-degraded-bg/50 px-3 py-2 text-note text-neutral-800"
          >
            <AlertTriangle className="mt-0.5 size-4 shrink-0 text-degraded" />
            <div>
              <p className="font-medium text-neutral-900">
                Projections disabled — live capacity boundaries retained
              </p>
              <p className="mt-0.5 text-neutral-700">
                {data.history?.unavailableReason ||
                  "Sufficient historical aggregate demand is required before computing scenario crossings. Missing values are never filled with zero."}
              </p>
            </div>
          </div>
        ) : null}
      </div>
    </div>
  )
}

function CapacitySummaryBars({
  scenarios,
  unit,
  reservePercent,
  selectedScenarioId,
}: {
  scenarios: CapacityScenarioRow[]
  unit: string
  reservePercent: number
  selectedScenarioId: string
}) {
  const maxAlloc = Math.max(...scenarios.map((s) => s.allocatable), 1)

  return (
    <div className="border border-rule bg-card">
      <div className="border-b border-rule px-3.5 py-2">
        <span className="font-mono text-kicker font-semibold tracking-[0.14em] text-neutral-800 uppercase">
          Capacity summary (schematic)
        </span>
      </div>
      <div className="flex flex-col gap-3 px-3.5 py-3">
        {scenarios.map((row) => {
          const totalPct = Math.max(8, (row.allocatable / maxAlloc) * 100)
          const usableShare =
            row.allocatable > 0
              ? (row.usableCapacity / row.allocatable) * 100
              : 100
          const reserveShare = Math.max(0, 100 - usableShare)
          const highlighted =
            !row.isBaseline || row.id === selectedScenarioId

          return (
            <div key={row.id} className="flex flex-col gap-1">
              <div className="flex items-baseline justify-between gap-2">
                <span className="font-mono text-meta font-medium text-neutral-800">
                  {row.label}
                </span>
                <span className="font-mono text-kicker tabular-nums text-neutral-600">
                  Allocatable: {formatQty(row.allocatable, unit)}
                </span>
              </div>
              <div className="w-full">
                <div
                  style={{ width: `${totalPct}%` }}
                  className="flex h-7 overflow-hidden border border-rule-strong bg-white"
                >
                  <div
                    style={{ width: `${usableShare}%` }}
                    className={cn(
                      "flex items-center px-2 font-mono text-[10px] font-medium whitespace-nowrap",
                      highlighted && !row.isBaseline
                        ? "bg-primary text-white"
                        : "bg-neutral-200 text-neutral-800"
                    )}
                  >
                    <span>Usable: {formatQty(row.usableCapacity, unit)}</span>
                  </div>
                  {reserveShare > 0 ? (
                    <div
                      style={{ width: `${reserveShare}%` }}
                      className="border-l border-dashed border-neutral-500 bg-neutral-50"
                      title={`Reserve: ${formatQty(row.reserveCapacity, unit)} (${row.reservePercent}%)`}
                    />
                  ) : null}
                </div>
              </div>
            </div>
          )
        })}

        <div className="mt-1 flex flex-wrap items-center gap-4 border-t border-rule pt-2 font-mono text-kicker text-neutral-600">
          <span className="inline-flex items-center gap-1.5">
            <span className="inline-block h-2.5 w-4 border border-rule-strong bg-neutral-200" />
            Usable capacity
          </span>
          <span className="inline-flex items-center gap-1.5">
            <span className="inline-block h-2.5 w-4 border border-dashed border-neutral-500 bg-neutral-50" />
            Reserve ({Math.round(reservePercent)}%)
          </span>
        </div>
      </div>
    </div>
  )
}

export function CapacityScenarioPlanner({
  namespace,
  clusterName,
  boardIndex = "06",
  client,
}: CapacityScenarioPlannerProps) {
  const resolved = useMemo(() => client ?? getFleetClient(), [client])
  const hasMethod = typeof resolved.getClusterCapacityScenarios === "function"

  const [showCompareEditor, setShowCompareEditor] = useState(false)
  const [highlightAssumptions, setHighlightAssumptions] = useState(false)
  const [selectedId, setSelectedId] = useState<string>("")

  const [queryParams, setQueryParams] = useState<ScenarioQueryParams>({
    resource: CapacityResourceKind.CPU,
    statistic: CapacityDemandStatistic.AGGREGATE_P95,
    windowHours: 168,
    reservePercent: 20,
    growthPerWeek: 5,
    horizonWeeks: 8,
    addedCapacity: null,
  })

  // Draft state for interactive scenario comparison form
  const [draftResource, setDraftResource] = useState<CapacityResourceKind>(
    CapacityResourceKind.CPU
  )
  const [draftStat, setDraftStat] = useState<CapacityDemandStatistic>(
    CapacityDemandStatistic.AGGREGATE_P95
  )
  const [draftWindowHours, setDraftWindowHours] = useState<string>("168")
  const [draftReserve, setDraftReserve] = useState<string>("20")
  const [draftGrowth, setDraftGrowth] = useState<string>("5")
  const [draftAdded, setDraftAdded] = useState<string>("20")

  const scenarioQuery = useQuery({
    queryKey: [
      "console",
      "cluster-capacity-scenarios",
      namespace,
      clusterName,
      queryParams,
    ],
    queryFn: ({ signal }) => {
      const fn = resolved.getClusterCapacityScenarios!
      return fn(
        new GetClusterCapacityScenariosRequest({
          namespace,
          name: clusterName,
          resource: queryParams.resource,
          statistic: queryParams.statistic,
          historyWindowSeconds: BigInt(queryParams.windowHours * 3600),
          reservePercent: queryParams.reservePercent,
          assumedGrowthPerWeek: queryParams.growthPerWeek,
          horizonWeeks: queryParams.horizonWeeks,
          scenarios:
            queryParams.addedCapacity && queryParams.addedCapacity > 0
              ? [
                  new CapacityScenarioDeltaInput({
                    id: `add-${queryParams.addedCapacity}`,
                    addedCapacity: queryParams.addedCapacity,
                  }),
                ]
              : [],
        }),
        { signal }
      )
    },
    enabled: hasMethod && namespace !== "" && clusterName !== "",
  })

  if (!hasMethod) {
    return null
  }

  const data = scenarioQuery.data
  const unit = data?.unitLabel || "vCPU"
  const statShort = statisticShortLabel(data?.history?.statistic)
  const scenarios = data?.scenarios ?? []
  const effectiveSelectedId =
    selectedId && scenarios.some((s) => s.id === selectedId)
      ? selectedId
      : (scenarios.find((s) => !s.isBaseline)?.id ?? scenarios[0]?.id ?? "")

  const handleApplyScenario = (e: React.FormEvent) => {
    e.preventDefault()
    const parsedWindow = Number(draftWindowHours)
    const parsedReserve = Number(draftReserve)
    const parsedGrowth = Number(draftGrowth)
    const parsedAdded = Number(draftAdded)

    setQueryParams({
      resource: draftResource,
      statistic: draftStat,
      windowHours: Number.isFinite(parsedWindow) && parsedWindow >= 1 ? parsedWindow : 168,
      reservePercent:
        Number.isFinite(parsedReserve) && parsedReserve >= 0 && parsedReserve <= 95
          ? parsedReserve
          : 20,
      growthPerWeek: Number.isFinite(parsedGrowth) && parsedGrowth >= 0 ? parsedGrowth : 5,
      horizonWeeks: 8,
      addedCapacity: Number.isFinite(parsedAdded) && parsedAdded > 0 ? parsedAdded : null,
    })
  }

  const historyBadge = historyStateLabel(data?.history?.state)

  return (
    <Blueprint>
      <BoardHeader
        index={boardIndex}
        title="Capacity: scenario planner"
        meta={data ? `${data.scopeLabel} · read-only` : "read-only"}
      />

      <div className="px-3.5 py-3">
        {/* Top bar: scope summary + F18 primary/secondary read-only actions */}
        <div className="flex flex-wrap items-center justify-between gap-3 border-b border-rule pb-3">
          <div className="min-w-0">
            <div className="flex flex-wrap items-center gap-2">
              {data ? (
                <StatusPill
                  tone={historyBadge.tone}
                  label={historyBadge.label}
                />
              ) : null}
              <span className="font-mono text-meta text-neutral-700">
                {data?.history?.population || `cluster ${namespace}/${clusterName}`}
              </span>
            </div>
            <p className="mt-0.5 font-mono text-kicker text-neutral-600">
              Read-only scenario comparison · no provisioning or scaling writes
            </p>
          </div>

          <div className="flex flex-wrap items-center gap-2">
            <button
              type="button"
              onClick={() => setShowCompareEditor((v) => !v)}
              aria-expanded={showCompareEditor}
              className="inline-flex items-center gap-1.5 border border-primary bg-primary px-3 py-1.5 font-mono text-meta font-medium text-white transition-colors hover:bg-primary/90"
            >
              <GitBranch className="size-3.5" />
              Compare scenario
            </button>
            <button
              type="button"
              onClick={() => setHighlightAssumptions((v) => !v)}
              aria-pressed={highlightAssumptions}
              className="inline-flex items-center gap-1.5 border border-rule-strong bg-card px-3 py-1.5 font-mono text-meta font-medium text-neutral-800 transition-colors hover:bg-inset"
            >
              <SlidersHorizontal className="size-3.5" />
              Inspect assumptions
            </button>
          </div>
        </div>

        {/* Interactive read-only scenario inputs */}
        {showCompareEditor ? (
          <form
            onSubmit={handleApplyScenario}
            aria-label="Compare capacity scenario assumptions"
            className="mt-3 grid grid-cols-1 gap-2.5 border border-rule bg-inset/60 p-3 sm:grid-cols-2 lg:grid-cols-6"
          >
            <label className="flex flex-col gap-1 font-mono text-kicker text-neutral-700">
              <span>Resource</span>
              <select
                value={String(draftResource)}
                onChange={(e) => {
                  const next = Number(e.target.value) as CapacityResourceKind
                  setDraftResource(next)
                  if (next === CapacityResourceKind.MEMORY && draftGrowth === "5") {
                    setDraftGrowth("16")
                    setDraftAdded("64")
                  } else if (next === CapacityResourceKind.CPU && draftGrowth === "16") {
                    setDraftGrowth("5")
                    setDraftAdded("20")
                  }
                }}
                className="border border-rule-strong bg-white px-2 py-1 font-mono text-meta text-foreground"
              >
                <option value={String(CapacityResourceKind.CPU)}>CPU (vCPU)</option>
                <option value={String(CapacityResourceKind.MEMORY)}>Memory (GiB)</option>
              </select>
            </label>

            <label className="flex flex-col gap-1 font-mono text-kicker text-neutral-700">
              <span>Statistic</span>
              <select
                value={String(draftStat)}
                onChange={(e) =>
                  setDraftStat(Number(e.target.value) as CapacityDemandStatistic)
                }
                className="border border-rule-strong bg-white px-2 py-1 font-mono text-meta text-foreground"
              >
                <option value={String(CapacityDemandStatistic.AGGREGATE_P95)}>
                  Aggregate p95
                </option>
                <option value={String(CapacityDemandStatistic.AGGREGATE_P99)}>
                  Aggregate p99
                </option>
                <option value={String(CapacityDemandStatistic.AGGREGATE_P50)}>
                  Aggregate p50
                </option>
              </select>
            </label>

            <label className="flex flex-col gap-1 font-mono text-kicker text-neutral-700">
              <span>History window</span>
              <select
                value={draftWindowHours}
                onChange={(e) => setDraftWindowHours(e.target.value)}
                className="border border-rule-strong bg-white px-2 py-1 font-mono text-meta text-foreground"
              >
                <option value="24">24 hours</option>
                <option value="168">7 days</option>
                <option value="336">14 days</option>
              </select>
            </label>

            <label className="flex flex-col gap-1 font-mono text-kicker text-neutral-700">
              <span>Reserve (%)</span>
              <input
                type="number"
                min={0}
                max={95}
                step={1}
                value={draftReserve}
                onChange={(e) => setDraftReserve(e.target.value)}
                className="border border-rule-strong bg-white px-2 py-1 font-mono text-meta text-foreground"
              />
            </label>

            <label className="flex flex-col gap-1 font-mono text-kicker text-neutral-700">
              <span>Growth / week</span>
              <input
                type="number"
                min={0}
                step={0.5}
                value={draftGrowth}
                onChange={(e) => setDraftGrowth(e.target.value)}
                className="border border-rule-strong bg-white px-2 py-1 font-mono text-meta text-foreground"
              />
            </label>

            <div className="flex items-end gap-2">
              <label className="flex min-w-0 flex-1 flex-col gap-1 font-mono text-kicker text-neutral-700">
                <span>Add capacity</span>
                <input
                  type="number"
                  min={1}
                  step={1}
                  value={draftAdded}
                  onChange={(e) => setDraftAdded(e.target.value)}
                  className="border border-rule-strong bg-white px-2 py-1 font-mono text-meta text-foreground"
                />
              </label>
              <button
                type="submit"
                className="border border-primary bg-primary px-2.5 py-1 font-mono text-meta font-medium text-white hover:bg-primary/90"
              >
                Apply
              </button>
            </div>
          </form>
        ) : null}

        {scenarioQuery.isLoading ? (
          <p role="status" className="py-6 text-reason text-muted-foreground">
            Evaluating live capacity and historical aggregate demand…
          </p>
        ) : scenarioQuery.isError ? (
          <p role="alert" className="py-6 text-reason text-status-failed-text">
            Could not load capacity scenarios for {namespace}/{clusterName}.
          </p>
        ) : !data || data.state !== DataState.OK ? (
          <div className="mt-3 border border-rule bg-inset/40 px-3.5 py-4 text-reason text-muted-foreground">
            <p className="font-medium text-foreground">
              Capacity scenario evaluation unavailable
            </p>
            <p className="mt-1">
              {data?.unavailableReason ||
                "Live allocatable capacity is not configured for this cluster."}
            </p>
          </div>
        ) : (
          <>
            {/* Distinct Live Quantities Strip (never conflated) */}
            <dl className="mt-3 grid grid-cols-2 gap-2 sm:grid-cols-4">
              <div className="border border-rule bg-inset/40 px-3 py-2">
                <dt className="font-mono text-kicker tracking-[0.12em] text-neutral-600 uppercase">
                  Allocatable (live)
                </dt>
                <dd className="mt-0.5 font-mono text-sm font-semibold tabular-nums text-foreground">
                  {data.live?.allocatableAvailable
                    ? formatQty(data.live.allocatable, unit)
                    : "Unavailable"}
                </dd>
              </div>
              <div className="border border-rule bg-inset/40 px-3 py-2">
                <dt className="font-mono text-kicker tracking-[0.12em] text-neutral-600 uppercase">
                  Requested (live)
                </dt>
                <dd className="mt-0.5 font-mono text-sm font-semibold tabular-nums text-foreground">
                  {data.live?.requestedAvailable
                    ? formatQty(data.live.requested, unit)
                    : "Unavailable"}
                </dd>
              </div>
              <div className="border border-rule bg-inset/40 px-3 py-2">
                <dt className="font-mono text-kicker tracking-[0.12em] text-neutral-600 uppercase">
                  Current used (live)
                </dt>
                <dd className="mt-0.5 font-mono text-sm font-semibold tabular-nums text-foreground">
                  {data.live?.currentUsedAvailable
                    ? formatQty(data.live.currentUsed, unit)
                    : "Unavailable"}
                </dd>
              </div>
              <div className="border border-rule bg-inset/40 px-3 py-2">
                <dt className="font-mono text-kicker tracking-[0.12em] text-neutral-600 uppercase">
                  Aggregate demand ({statShort})
                </dt>
                <dd className="mt-0.5 font-mono text-sm font-semibold tabular-nums text-foreground">
                  {data.aggregateDemandValid
                    ? formatQty(data.aggregateDemand, unit)
                    : "Unavailable"}
                </dd>
              </div>
            </dl>

            {/* Primary 2-column F18 working surface */}
            <div className="mt-3.5 grid grid-cols-1 gap-4 lg:grid-cols-12">
              {/* Left dominant column: Plot + Scenarios table + Notes */}
              <div className="flex flex-col gap-3.5 lg:col-span-8">
                <ScenarioComparisonChart
                  data={data}
                  selectedScenarioId={effectiveSelectedId}
                />

                {/* SCENARIOS comparison table (desktop) + stacked cards (mobile) */}
                <div className="border border-rule bg-card">
                  <div className="border-b border-rule px-3.5 py-2">
                    <span className="font-mono text-kicker font-semibold tracking-[0.14em] text-neutral-800 uppercase">
                      Scenarios
                    </span>
                  </div>

                  {/* Desktop table */}
                  <div className="hidden overflow-x-auto sm:block">
                    <table
                      className="w-full border-collapse text-left"
                      aria-label="Capacity scenarios comparison"
                    >
                      <thead>
                        <tr className="bg-inset">
                          {[
                            "Scenario",
                            "Allocatable",
                            "Reserve",
                            "Usable",
                            `Aggregate demand (${statShort})`,
                            "Scenario intersection",
                          ].map((heading) => (
                            <th
                              key={heading}
                              scope="col"
                              className="border-b border-rule-strong px-3 py-1.5 font-mono text-kicker font-normal tracking-[0.1em] text-muted-foreground uppercase"
                            >
                              {heading}
                            </th>
                          ))}
                        </tr>
                      </thead>
                      <tbody>
                        {scenarios.map((row) => {
                          const selected = row.id === effectiveSelectedId
                          return (
                            <tr
                              key={row.id}
                              onClick={() => setSelectedId(row.id)}
                              className={cn(
                                "cursor-pointer border-b border-rule-soft last:border-b-0 transition-colors",
                                selected
                                  ? "bg-primary/8 shadow-[inset_3px_0_0_0_var(--color-primary)]"
                                  : "hover:bg-inset/50"
                              )}
                            >
                              <th
                                scope="row"
                                className="px-3 py-2.5 font-sans text-note font-semibold text-foreground"
                              >
                                <span className="inline-flex items-center gap-1.5">
                                  <Box className="size-3.5 text-neutral-500" />
                                  {row.label}
                                </span>
                              </th>
                              <td className="px-3 py-2.5 font-mono text-note tabular-nums">
                                {formatQty(row.allocatable, unit)}
                              </td>
                              <td className="px-3 py-2.5 font-mono text-note tabular-nums">
                                {Math.round(row.reservePercent)}%
                              </td>
                              <td className="px-3 py-2.5 font-mono text-note font-medium tabular-nums">
                                {formatQty(row.usableCapacity, unit)}
                              </td>
                              <td className="px-3 py-2.5 font-mono text-note tabular-nums">
                                {row.aggregateDemandValid
                                  ? formatQty(row.aggregateDemand, unit)
                                  : "Unavailable"}
                              </td>
                              <td className="px-3 py-2.5 font-mono text-note font-medium tabular-nums text-foreground">
                                {row.intersectionLabel}
                              </td>
                            </tr>
                          )
                        })}
                      </tbody>
                    </table>
                  </div>

                  {/* Mobile cards (0 overflow at 390px) */}
                  <div className="flex flex-col divide-y divide-rule-soft sm:hidden">
                    {scenarios.map((row) => {
                      const selected = row.id === effectiveSelectedId
                      return (
                        <button
                          key={row.id}
                          type="button"
                          onClick={() => setSelectedId(row.id)}
                          className={cn(
                            "flex w-full flex-col gap-1.5 px-3 py-2.5 text-left",
                            selected &&
                              "bg-primary/8 shadow-[inset_3px_0_0_0_var(--color-primary)]"
                          )}
                        >
                          <div className="flex items-center justify-between gap-2">
                            <span className="inline-flex items-center gap-1.5 text-note font-semibold text-foreground">
                              <Box className="size-3.5 text-neutral-500" />
                              {row.label}
                            </span>
                            <span className="font-mono text-kicker font-semibold text-primary">
                              {row.intersectionLabel}
                            </span>
                          </div>
                          <div className="grid grid-cols-2 gap-x-3 gap-y-1 font-mono text-kicker text-neutral-600">
                            <span>
                              Allocatable: {formatQty(row.allocatable, unit)}
                            </span>
                            <span>
                              Reserve: {Math.round(row.reservePercent)}%
                            </span>
                            <span>
                              Usable: {formatQty(row.usableCapacity, unit)}
                            </span>
                            <span>
                              Demand ({statShort}):{" "}
                              {row.aggregateDemandValid
                                ? formatQty(row.aggregateDemand, unit)
                                : "Unavailable"}
                            </span>
                          </div>
                        </button>
                      )
                    })}
                  </div>
                </div>

                {/* Explicit schedulability, HPA & no-scaling-writes notice */}
                <div className="flex items-start gap-2.5 border border-rule bg-inset/40 px-3.5 py-3 text-note text-neutral-700">
                  <Info className="mt-0.5 size-4 shrink-0 text-neutral-500" />
                  <div className="space-y-1">
                    <p className="font-semibold text-neutral-900">Note</p>
                    <p>{data.assumptionNotice}</p>
                    <p>{data.schedulabilityNotice}</p>
                    <p>{data.hpaNotice}</p>
                  </div>
                </div>
              </div>

              {/* Right rail: Assumptions ledger + Intersections radio + Capacity summary */}
              <div className="flex flex-col gap-3.5 lg:col-span-4">
                <div
                  className={cn(
                    "border bg-card transition-colors",
                    highlightAssumptions
                      ? "border-primary ring-2 ring-primary/20"
                      : "border-rule"
                  )}
                >
                  <div className="flex items-start gap-2.5 border-b border-rule px-3.5 py-2.5">
                    <Layers className="mt-0.5 size-4 shrink-0 text-neutral-700" />
                    <div>
                      <h3 className="text-note font-semibold text-foreground">
                        Assumptions
                      </h3>
                      <p className="text-kicker text-neutral-600">
                        Exact inputs for the capacity scenarios.
                      </p>
                    </div>
                  </div>

                  <dl className="grid grid-cols-[minmax(0,1fr)_auto] gap-x-3 gap-y-1.5 px-3.5 py-3 text-note">
                    <dt className="font-medium text-neutral-700">
                      Baseline allocatable
                    </dt>
                    <dd className="text-right font-mono tabular-nums text-foreground">
                      {formatQty(data.live?.allocatable ?? 0, unit)}
                    </dd>

                    <dt className="font-medium text-neutral-700">Reserve</dt>
                    <dd className="text-right font-mono tabular-nums text-foreground">
                      {Math.round(data.reservePercent)}%
                    </dd>

                    <dt className="font-medium text-neutral-700">
                      Baseline usable
                    </dt>
                    <dd className="text-right font-mono tabular-nums text-foreground">
                      {formatQty(scenarios[0]?.usableCapacity ?? 0, unit)}
                    </dd>

                    <dt className="font-medium text-neutral-700">
                      Aggregate demand ({statShort})
                    </dt>
                    <dd className="text-right font-mono tabular-nums text-foreground">
                      {data.aggregateDemandValid
                        ? formatQty(data.aggregateDemand, unit)
                        : "Unavailable"}
                    </dd>

                    <dt className="font-medium text-neutral-700">
                      Demand growth
                    </dt>
                    <dd className="text-right font-mono tabular-nums text-foreground">
                      {formatQty(data.assumedGrowthPerWeek, unit)}/wk (linear)
                    </dd>
                  </dl>

                  {/* Explicit historical demand contract metadata */}
                  <div className="border-t border-rule bg-inset/40 px-3.5 py-2.5">
                    <p className="font-mono text-kicker font-semibold tracking-[0.12em] text-neutral-700 uppercase">
                      History contract
                    </p>
                    <dl className="mt-1.5 grid grid-cols-[auto_minmax(0,1fr)] gap-x-3 gap-y-1 font-mono text-kicker">
                      <dt className="text-neutral-500">Statistic</dt>
                      <dd className="truncate text-right text-neutral-800">
                        aggregate {statShort} (time series)
                      </dd>

                      <dt className="text-neutral-500">Population</dt>
                      <dd className="truncate text-right text-neutral-800">
                        {data.history?.population || "unknown"}
                      </dd>

                      <dt className="text-neutral-500">Interval</dt>
                      <dd className="text-right text-neutral-800">
                        {data.history?.historyIntervalLabel || "—"}
                      </dd>

                      <dt className="text-neutral-500">Cadence</dt>
                      <dd className="text-right text-neutral-800">
                        {data.history?.cadenceSeconds
                          ? `${data.history.cadenceSeconds}s`
                          : "—"}
                      </dd>

                      <dt className="text-neutral-500">Coverage</dt>
                      <dd className="text-right text-neutral-800">
                        {data.history
                          ? `${data.history.coveragePercent.toFixed(1)}% (${data.history.validSampleCount}/${data.history.expectedSampleCount})`
                          : "0%"}
                      </dd>
                    </dl>
                  </div>
                </div>

                {/* SCENARIO INTERSECTIONS radio card */}
                <div className="border border-rule bg-card">
                  <div className="border-b border-rule px-3.5 py-2">
                    <span className="font-mono text-kicker font-semibold tracking-[0.14em] text-neutral-800 uppercase">
                      Scenario intersections
                    </span>
                  </div>
                  <div className="px-3.5 py-2.5">
                    <p className="text-kicker text-neutral-600">
                      Points where aggregate demand ({statShort}) equals usable
                      capacity. These are scenario intersections, not forecasts.
                    </p>
                    <fieldset
                      aria-label="Scenario intersections"
                      className="mt-2.5 flex flex-col gap-2"
                    >
                      {scenarios.map((row) => {
                        const checked = row.id === effectiveSelectedId
                        return (
                          <label
                            key={row.id}
                            className="flex cursor-pointer items-center justify-between gap-2 text-note"
                          >
                            <span className="inline-flex items-center gap-2 font-medium text-foreground">
                              <input
                                type="radio"
                                name="capacity-scenario-intersection"
                                value={row.id}
                                checked={checked}
                                onChange={() => setSelectedId(row.id)}
                                className="accent-primary"
                              />
                              {row.label}
                            </span>
                            <span className="font-mono text-meta tabular-nums text-neutral-700">
                              {row.intersectionLabel}
                            </span>
                          </label>
                        )
                      })}
                    </fieldset>
                  </div>
                </div>

                {/* CAPACITY SUMMARY (SCHEMATIC) horizontal bar card */}
                <CapacitySummaryBars
                  scenarios={scenarios}
                  unit={unit}
                  reservePercent={data.reservePercent}
                  selectedScenarioId={effectiveSelectedId}
                />
              </div>
            </div>
          </>
        )}
      </div>
    </Blueprint>
  )
}

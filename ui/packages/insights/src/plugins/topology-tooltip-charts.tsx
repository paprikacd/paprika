"use client"

import { useId } from "react"
import type { DrilldownContext } from "../drilldown"
import type { Widget } from "../schema"
import { ObservationDrilldowns } from "../observation-drilldowns"
import { TooltipDetail, TooltipFact } from "../tooltip-content"
import {
  statusTone,
  type PipelineEdge,
  type PipelineNode,
  type PipelineNodePeer,
  type TopologyTrendPoint,
} from "./operational-records-data"
import "../lazy-style-boundary.css?operational-records"
import styles from "./operational-records.module.css"

function MiniSparkline({
  points,
  accent,
  unit,
  formatValue,
}: {
  points: TopologyTrendPoint[]
  accent: string
  unit: string
  formatValue: (value: number | null) => string
}) {
  const gradId = useId()
  if (points.length < 2) return null
  const values = points.map((pt) => pt.value)
  const minVal = Math.min(...values)
  const maxVal = Math.max(...values)
  const latest = values[values.length - 1]
  const first = values[0]
  const deltaPct = first !== 0 ? ((latest - first) / Math.abs(first)) * 100 : 0
  const span = Math.max(1e-9, maxVal - minVal)
  const w = 296
  const h = 42
  const padX = 4
  const padTop = 5
  const padBottom = 5
  const coords = values.map((v, i) => {
    const x = padX + (i / (values.length - 1)) * (w - padX * 2)
    const y = padTop + (1 - (v - minVal) / span) * (h - padTop - padBottom)
    return [x, y] as const
  })
  const lineD = coords.map(([x, y], i) => `${i === 0 ? "M" : "L"}${x.toFixed(1)},${y.toFixed(1)}`).join(" ")
  const areaD = `${lineD} L${coords[coords.length - 1][0].toFixed(1)},${(h - 2).toFixed(1)} L${coords[0][0].toFixed(1)},${(h - 2).toFixed(1)} Z`
  const [lastX, lastY] = coords[coords.length - 1]

  return (
    <div className={styles.subChartBlock} data-topology-subchart="sparkline">
      <div className={styles.subChartHeader}>
        <span>Throughput trend ({points.length} samples)</span>
        <span
          className={styles.subChartDelta}
          data-direction={deltaPct > 2 ? "up" : deltaPct < -2 ? "down" : "flat"}
        >
          {deltaPct >= 0 ? "+" : ""}
          {deltaPct.toFixed(1)}%
        </span>
      </div>
      <svg
        className={styles.subChartSvg}
        viewBox={`0 0 ${w} ${h}`}
        role="img"
        aria-label={`Trend from ${formatValue(minVal)} to ${formatValue(maxVal)}, latest ${formatValue(latest)}`}
      >
        <defs>
          <linearGradient id={gradId} x1="0" y1="0" x2="0" y2="1">
            <stop offset="0%" stopColor={accent} stopOpacity="0.28" />
            <stop offset="100%" stopColor={accent} stopOpacity="0.02" />
          </linearGradient>
        </defs>
        <line x1={padX} y1={padTop} x2={w - padX} y2={padTop} className={styles.subChartGuide} />
        <line x1={padX} y1={h / 2} x2={w - padX} y2={h / 2} className={styles.subChartGuide} />
        <line x1={padX} y1={h - padBottom} x2={w - padX} y2={h - padBottom} className={styles.subChartGuide} />
        <path d={areaD} fill={`url(#${gradId})`} />
        <path d={lineD} fill="none" stroke={accent} strokeWidth={1.85} strokeLinecap="round" strokeLinejoin="round" />
        <circle cx={lastX} cy={lastY} r={3.2} fill={accent} stroke="var(--gamma-surface, #f3f2ef)" strokeWidth={1.4} />
      </svg>
      <div className={styles.subChartAxis}>
        <span>Min {formatValue(minVal)}</span>
        <span>Peak {formatValue(maxVal)}</span>
        <span>
          Now <b>{formatValue(latest)}</b>
          {unit && !formatValue(latest).includes(unit) ? ` ${unit}` : ""}
        </span>
      </div>
    </div>
  )
}

function FlowSplitBar({
  inbound,
  outbound,
  formatValue,
}: {
  inbound: number | null
  outbound: number | null
  formatValue: (value: number | null) => string
}) {
  const inVal = inbound ?? 0
  const outVal = outbound ?? 0
  const total = Math.abs(inVal) + Math.abs(outVal)
  if (total <= 0) return null
  const inPct = Math.round((Math.abs(inVal) / total) * 100)
  const outPct = 100 - inPct

  return (
    <div className={styles.subChartBlock} data-topology-subchart="flow-split">
      <div className={styles.subChartHeader}>
        <span>Flow balance (Inbound vs. Outbound)</span>
        <span className={styles.subChartMuted}>
          {inPct}% / {outPct}%
        </span>
      </div>
      <div className={styles.flowSplitTrack} aria-hidden="true">
        {inPct > 0 && <span className={styles.flowSplitIn} style={{ width: `${inPct}%` }} />}
        {outPct > 0 && <span className={styles.flowSplitOut} style={{ width: `${outPct}%` }} />}
      </div>
      <div className={styles.flowSplitLegend}>
        <span>
          <i className={styles.flowDotIn} aria-hidden="true" />
          In <b>{inbound === null ? "—" : formatValue(inbound)}</b>
        </span>
        <span>
          <i className={styles.flowDotOut} aria-hidden="true" />
          Out <b>{outbound === null ? "—" : formatValue(outbound)}</b>
        </span>
      </div>
    </div>
  )
}

function PeerBars({
  title,
  peers,
  hasValue,
  formatValue,
}: {
  title: string
  peers: PipelineNodePeer[]
  hasValue: boolean
  formatValue: (value: number | null) => string
}) {
  if (!peers.length) return null
  const topPeers = peers.slice(0, 3)
  const maxMag = Math.max(1, ...topPeers.map((peer) => Math.abs(peer.value ?? peer.observations)))

  return (
    <div className={styles.subChartBlock} data-topology-subchart="peers">
      <div className={styles.subChartHeader}>
        <span>{title}</span>
        {peers.length > 3 && <span className={styles.subChartMuted}>+{peers.length - 3} more</span>}
      </div>
      <div className={styles.peerBarList}>
        {topPeers.map((peer) => {
          const mag = Math.abs(peer.value ?? peer.observations)
          const pct = Math.max(6, Math.round((mag / maxMag) * 100))
          const tone = statusTone(peer.status)
          return (
            <div key={peer.id} className={styles.peerBarRow}>
              <div className={styles.peerBarMeta}>
                <span className={styles.peerBarName}>
                  <i className={styles.peerStatusDot} data-tone={tone} aria-hidden="true" />
                  <span>{peer.id}</span>
                </span>
                <b className={styles.peerBarValue}>
                  {hasValue ? formatValue(peer.value) : `${peer.observations} rec`}
                </b>
              </div>
              <div className={styles.peerBarTrack} aria-hidden="true">
                <span className={styles.peerBarFill} data-tone={tone} style={{ width: `${pct}%` }} />
              </div>
            </div>
          )
        })}
      </div>
    </div>
  )
}

export function TopologyNodeTooltip({
  node,
  widget,
  context,
  accent,
  hasValue,
  unit,
  formatValue,
}: {
  node: PipelineNode
  widget: Widget
  context: DrilldownContext
  accent: string
  hasValue: boolean
  unit: string
  formatValue: (value: number | null) => string
}) {
  const roleLabel = node.cyclic
    ? "Cyclic stage"
    : node.incoming === 0
      ? "Entry stage"
      : node.outgoing === 0
        ? "Terminal stage"
        : "Intermediate stage"
  const primaryVolume = node.inboundTotal ?? node.outboundTotal
  const hasKpis = primaryVolume !== null || node.latencyMs !== null || node.errorPct !== null

  return (
    <TooltipDetail title={node.id}>
      <div className={styles.nodeTooltipBadges}>
        <span className={styles.nodeRoleBadge}>{roleLabel}</span>
        {node.status && (
          <span className={styles.status} data-tone={statusTone(node.status)}>
            <i aria-hidden="true" />
            {node.status}
          </span>
        )}
      </div>

      {hasKpis && (
        <div className={styles.nodeKpiStrip}>
          {primaryVolume !== null && (
            <div className={styles.nodeKpiCell}>
              <span>{node.inboundTotal !== null ? "Inbound" : "Outbound"}</span>
              <b>{formatValue(primaryVolume)}</b>
            </div>
          )}
          {node.latencyMs !== null && (
            <div className={styles.nodeKpiCell} data-tone={node.latencyMs >= 180 ? "warning" : "positive"}>
              <span>p95 Latency</span>
              <b>{node.latencyMs.toFixed(node.latencyMs >= 100 ? 0 : 1)} ms</b>
            </div>
          )}
          {node.errorPct !== null && (
            <div
              className={styles.nodeKpiCell}
              data-tone={node.errorPct >= 1 ? "critical" : node.errorPct >= 0.3 ? "warning" : "positive"}
            >
              <span>Error Rate</span>
              <b>{node.errorPct.toFixed(2)}%</b>
            </div>
          )}
        </div>
      )}

      {node.trend.length >= 2 && (
        <MiniSparkline points={node.trend} accent={accent} unit={unit} formatValue={formatValue} />
      )}

      {hasValue && <FlowSplitBar inbound={node.inboundTotal} outbound={node.outboundTotal} formatValue={formatValue} />}

      {(node.incomingPeers.length > 0 || node.outgoingPeers.length > 0) && (
        <div
          className={styles.peerGrid}
          data-single={node.incomingPeers.length === 0 || node.outgoingPeers.length === 0 ? "true" : undefined}
        >
          <PeerBars
            title={`Upstream (${node.incoming})`}
            peers={node.incomingPeers.slice(0, 2)}
            hasValue={hasValue}
            formatValue={formatValue}
          />
          <PeerBars
            title={`Downstream (${node.outgoing})`}
            peers={node.outgoingPeers.slice(0, 2)}
            hasValue={hasValue}
            formatValue={formatValue}
          />
        </div>
      )}

      {!hasKpis && (
        <>
          <TooltipFact label="Incoming connections">{node.incoming}</TooltipFact>
          <TooltipFact label="Outgoing connections">{node.outgoing}</TooltipFact>
        </>
      )}

      <ObservationDrilldowns widget={widget} context={context} />
    </TooltipDetail>
  )
}

export function TopologyEdgeTooltip({
  edge,
  widget,
  accent,
  hasValue,
  unit,
  formatValue,
}: {
  edge: PipelineEdge
  widget: Widget
  accent: string
  hasValue: boolean
  unit: string
  formatValue: (value: number | null) => string
}) {
  return (
    <TooltipDetail title={`${edge.source} → ${edge.target}`}>
      <TooltipFact label={hasValue ? "Sum of observed values" : "Records"}>
        {hasValue ? formatValue(edge.value) : edge.observations}
      </TooltipFact>
      {edge.latencyMs !== null && (
        <TooltipFact label="p95 Latency">{edge.latencyMs.toFixed(edge.latencyMs >= 100 ? 0 : 1)} ms</TooltipFact>
      )}
      {edge.errorPct !== null && <TooltipFact label="Error Rate">{edge.errorPct.toFixed(2)}%</TooltipFact>}
      <TooltipFact label="Source records">{edge.observations}</TooltipFact>
      {edge.status && (
        <span className={styles.status} data-tone={statusTone(edge.status)}>
          <i aria-hidden="true" />
          {edge.status}
        </span>
      )}
      {edge.trend.length >= 2 && (
        <MiniSparkline points={edge.trend} accent={accent} unit={unit} formatValue={formatValue} />
      )}
      <ObservationDrilldowns widget={widget} context={edge.context} />
    </TooltipDetail>
  )
}

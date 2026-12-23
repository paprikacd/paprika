import type { CSSProperties } from "react"
import type { ComparedDependencyEdge, PositionedDependencyNode } from "../dependency-comparison"
import { LineStart } from "./bench"
import "../lazy-style-boundary.css?connection-map"
import styles from "./connection-map.module.css"

export type MapSide = "changed" | "before" | "after"

const WIDTH = 1000
const TOP = 74
const ROW = 84

/** Columns are steps from the caller. The path in question takes the top row, so the line runs along it. */
function place(nodes: readonly PositionedDependencyNode[], path: readonly string[]) {
  const layers = [...new Set(nodes.map((node) => node.layer))].sort((a, b) => a - b)
  const places = new Map<string, { x: number; y: number; column: number; row: number }>()
  let rows = 1
  layers.forEach((layer, column) => {
    const here = nodes
      .filter((node) => node.layer === layer)
      .sort((a, b) => Number(path.includes(b.canonicalId)) - Number(path.includes(a.canonicalId)))
    rows = Math.max(rows, here.length)
    here.forEach((node, row) => {
      places.set(node.canonicalId, { x: 80 + (column / Math.max(1, layers.length - 1)) * (WIDTH - 170), y: TOP + row * ROW, column, row })
    })
  })
  return { places, height: TOP + (rows - 1) * ROW + 44 }
}

type Place = { x: number; y: number; column: number; row: number }

const over = (from: Place, to: Place) => from.row === to.row && Math.abs(to.column - from.column) > 1

/** A connection that skips a step in the same row goes over the ones it skips. */
function route(from: Place, to: Place): string {
  if (over(from, to)) {
    const high = from.y - 54
    return `M${from.x} ${from.y}C${from.x + 60} ${high} ${from.x + 60} ${high} ${(from.x + to.x) / 2} ${high}S${to.x - 60} ${high} ${to.x} ${to.y}`
  }
  const middle = (from.x + to.x) / 2
  return `M${from.x} ${from.y}C${middle} ${from.y} ${middle} ${to.y} ${to.x} ${to.y}`
}

function metricWords(edge: ComparedDependencyEdge, side: MapSide): string | null {
  const metric = edge.metricDelta
  if (!metric) return null
  // Measured in one window only: there is one value to give, and nothing to compare it with.
  const only = metric.compatible ? undefined : edge.presentBefore === edge.presentAfter ? undefined : (metric.afterValue ?? metric.beforeValue)
  if (!metric.compatible) return only === undefined ? null : `${edge.presentAfter ? "" : "was "}${only} ${metric.unit}`
  if (side === "before") return `${metric.beforeValue} ${metric.unit}`
  if (side === "after" || metric.beforeValue === metric.afterValue) return `${metric.afterValue} ${metric.unit}`
  return `${metric.beforeValue} to ${metric.afterValue} ${metric.unit}`
}

/** Who calls whom, as one map. Services keep their places whichever window is shown. */
export function ConnectionMap({
  nodes,
  edges,
  path,
  side,
  chosen,
  onChoose,
}: {
  nodes: readonly PositionedDependencyNode[]
  edges: readonly ComparedDependencyEdge[]
  path: readonly string[]
  side: MapSide
  chosen: string | null
  onChoose: (key: string) => void
}) {
  const { places, height } = place(nodes, path)
  const present = (item: { presentBefore: boolean; presentAfter: boolean }) =>
    side === "changed" || (side === "before" ? item.presentBefore : item.presentAfter)
  const shown = edges.filter(present)
  const words = side === "changed" ? "both windows" : side === "before" ? "the window before" : "the window after"

  return (
    <div className={styles.scroll}>
      <div className={styles.map} style={{ height }} data-testid={`dependency-graph-${side}`}>
        <LineStart top={`${TOP}px`} />
        <svg viewBox={`0 0 ${WIDTH} ${height}`} preserveAspectRatio="none" role="img" aria-label={`Connections seen in ${words}`}>
          <path className={styles.lead} vectorEffect="non-scaling-stroke" d={`M0 ${TOP}L80 ${TOP}`} />
          {shown.map((edge) => {
            const from = places.get(edge.sourceId)
            const to = places.get(edge.targetId)
            if (!from || !to) return null
            const status = side === "changed" ? edge.status : "persisting"
            const main = from.row === 0 && to.row === 0 && to.column - from.column === 1
            const d = route(from, to)
            return (
              <g key={edge.canonicalKey} data-edge={edge.canonicalKey}>
                <path className={styles.edge} data-status={status} data-main={main || undefined} data-chosen={edge.canonicalKey === chosen || undefined} vectorEffect="non-scaling-stroke" d={d} />
                <path className={styles.reach} vectorEffect="non-scaling-stroke" d={d} onClick={() => onChoose(edge.canonicalKey)} />
              </g>
            )
          })}
        </svg>
        {nodes.map((node) => {
          const at = places.get(node.canonicalId)!
          const fresh = side === "changed" && !node.presentBefore
          return (
            <span
              key={node.canonicalId}
              className={styles.node}
              data-node={node.canonicalId}
              data-x={at.x}
              data-y={at.y}
              data-absent={!present(node) || undefined}
              data-fresh={fresh || undefined}
              style={{ left: `${at.x / 10}%`, top: at.y } as CSSProperties}
            >
              {node.identity.service}
            </span>
          )
        })}
        {shown.map((edge) => {
          const from = places.get(edge.sourceId)
          const to = places.get(edge.targetId)
          const text = metricWords(edge, side)
          if (!from || !to || !text) return null
          return (
            <span key={edge.canonicalKey} className={styles.metric} style={{ left: `${(from.x + to.x) / 20}%`, top: over(from, to) ? from.y - 54 : (from.y + to.y) / 2 }}>
              {text}
            </span>
          )
        })}
      </div>
    </div>
  )
}

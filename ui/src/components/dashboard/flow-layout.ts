import { graphlib, layout } from "@dagrejs/dagre"

/** One stop of a drawn flow, and the stops it comes after. */
export interface FlowNode {
  id: string
  label: string
  after: readonly string[]
}

export interface FlowPoint {
  x: number
  y: number
}

export interface PlacedStop extends FlowPoint {
  id: string
  /** Room for the name and the note, up to the next column. */
  width: number
}

export interface PlacedLink {
  from: string
  to: string
  path: string
}

export interface FlowLayout {
  width: number
  height: number
  /** Where the line comes in, and the pieces that lead to the first stops. */
  entryY: number
  entries: { to: string; path: string }[]
  stops: PlacedStop[]
  links: PlacedLink[]
}

/** Between two lanes: a name above the line and a note under it. */
const LANE = 96
const TOP = 46
const BOTTOM = 40
/** The first piece of track, before the first stop. */
const LEAD = 8
/** A lane change takes this much of the column before the stop it leads to. */
const BEND = 72
const BEND_GAP = 18
const MIN_COLUMN = 116
const MAX_LABEL = 210
/** Barlow Condensed at 22px, a little generous. */
const CHARACTER = 9.6
const START = "\u0000start"

const EMPTY: FlowLayout = {
  width: 0,
  height: 0,
  entryY: 0,
  entries: [],
  stops: [],
  links: [],
}

/** How many stops lie before each one, on the longest way there. */
export function flowRanks(nodes: readonly FlowNode[]): Map<string, number> {
  const byId = new Map(nodes.map((node) => [node.id, node]))
  const ranks = new Map<string, number>()
  const visiting = new Set<string>()
  const rankOf = (id: string): number => {
    const known = ranks.get(id)
    if (known !== undefined) return known
    // A loop is not a flow; the way back is left out rather than followed.
    if (visiting.has(id)) return -1
    visiting.add(id)
    let rank = 0
    for (const before of byId.get(id)?.after ?? []) {
      if (byId.has(before) && before !== id) rank = Math.max(rank, rankOf(before) + 1)
    }
    visiting.delete(id)
    ranks.set(id, rank)
    return rank
  }
  for (const node of nodes) rankOf(node.id)
  return ranks
}

/**
 * Places a flow along one line, left to right: a column per rank, a lane per
 * branch. Dagre decides the lanes; the columns are ours, so that names fit.
 */
export function layoutFlow(nodes: readonly FlowNode[]): FlowLayout {
  if (nodes.length === 0) return EMPTY
  const ranks = flowRanks(nodes)
  const known = new Set(nodes.map((node) => node.id))

  const graph = new graphlib.Graph()
  graph.setDefaultEdgeLabel(() => ({}))
  graph.setGraph({ rankdir: "LR", nodesep: 0, ranksep: 10 })
  graph.setNode(START, { width: 1, height: LANE })
  for (const node of nodes) graph.setNode(node.id, { width: 1, height: LANE })

  // Every edge is cut into pieces one column long, so that a long one keeps a
  // lane of its own instead of running through the stops between.
  const ways: { from: string; to: string; through: string[] }[] = []
  const join = (from: string, to: string, fromRank: number, toRank: number) => {
    const through: string[] = []
    let previous = from
    for (let rank = fromRank + 1; rank < toRank; rank++) {
      const id = `\u0000${from}\u0000${to}\u0000${rank}`
      through.push(id)
      graph.setNode(id, { width: 1, height: LANE / 2 })
      graph.setEdge(previous, id)
      previous = id
    }
    graph.setEdge(previous, to)
    ways.push({ from, to, through })
  }
  for (const node of nodes) {
    const rank = ranks.get(node.id) ?? 0
    const before = [...new Set(node.after)].filter(
      (id) => known.has(id) && (ranks.get(id) ?? 0) < rank,
    )
    for (const id of before) join(id, node.id, ranks.get(id) ?? 0, rank)
    if (before.length === 0) join(START, node.id, -1, rank)
  }
  layout(graph)

  // Dagre is free to swap lanes. The first of two branches goes on top.
  let swapped = 0
  nodes.forEach((node, index) => {
    for (const other of nodes.slice(index + 1)) {
      if (ranks.get(node.id) !== ranks.get(other.id)) continue
      swapped += Math.sign(graph.node(node.id).y - graph.node(other.id).y)
    }
  })
  const side = swapped > 0 ? -1 : 1
  const yOf = (id: string) => side * (graph.node(id).y as number)
  const top = Math.min(...nodes.map((node) => yOf(node.id)), yOf(START))
  const y = (id: string) => Math.round((yOf(id) - top + TOP) * 10) / 10

  // A column is as wide as its longest name, with room for a lane change.
  const columns = Math.max(...ranks.values()) + 1
  const wide = new Array<number>(columns).fill(MIN_COLUMN)
  const bends = new Array<boolean>(columns + 1).fill(false)
  for (const way of ways) {
    const chain = [way.from, ...way.through, way.to]
    const first = way.from === START ? -1 : (ranks.get(way.from) ?? 0)
    for (let i = 1; i < chain.length; i++) {
      if (Math.abs(y(chain[i]) - y(chain[i - 1])) > 1) bends[first + i] = true
    }
  }
  for (const node of nodes) {
    const column = ranks.get(node.id) ?? 0
    const label = Math.min(MAX_LABEL, node.label.length * CHARACTER) + 28
    wide[column] = Math.max(wide[column], label + (bends[column + 1] ? BEND : 0))
  }
  const lefts: number[] = []
  let x = LEAD + (bends[0] ? BEND + BEND_GAP : 0)
  for (let column = 0; column < columns; column++) {
    lefts.push(x)
    x += wide[column]
  }
  const width = Math.ceil(x)

  const route = (chain: string[], firstColumn: number) => {
    const at = (index: number): FlowPoint => ({
      x: firstColumn + index < 0 ? 0 : lefts[firstColumn + index] + 9,
      y: y(chain[index]),
    })
    let from = at(0)
    let path = `M${from.x} ${from.y}`
    for (let i = 1; i < chain.length; i++) {
      const to = at(i)
      if (Math.abs(to.y - from.y) > 1) {
        const end = to.x - BEND_GAP
        const start = end - BEND
        const middle = (start + end) / 2
        path += `H${start}C${middle} ${from.y} ${middle} ${to.y} ${end} ${to.y}`
      }
      path += `H${to.x}`
      from = to
    }
    return path
  }

  const links: PlacedLink[] = []
  const entries: FlowLayout["entries"] = []
  for (const way of ways) {
    const chain = [way.from, ...way.through, way.to]
    if (way.from === START) entries.push({ to: way.to, path: route(chain, -1) })
    else {
      links.push({
        from: way.from,
        to: way.to,
        path: route(chain, ranks.get(way.from) ?? 0),
      })
    }
  }

  // In reading order: along the line, then from the top lane down.
  const stops = nodes
    .map((node) => {
      const column = ranks.get(node.id) ?? 0
      return {
        id: node.id,
        x: lefts[column],
        y: y(node.id),
        width: wide[column] - (bends[column + 1] ? BEND : 8),
      }
    })
    .sort((a, b) => a.x - b.x || a.y - b.y)
  const height = Math.max(...stops.map((stop) => stop.y)) + BOTTOM
  return { width, height, entryY: y(START), entries, stops, links }
}

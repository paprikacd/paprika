"use client"

import { useRef, type KeyboardEvent } from "react"

import type {
  WorkflowGraphSpecProto,
  WorkflowNodeSpecProto,
} from "@/gen/paprika/workflows/v1/workflows_pb"
import { useLineEntry } from "@/components/line/line-link"

/** What each piece is called, in the order they are offered. */
export const PIECES = [
  { kind: "trigger", label: "Start" },
  { kind: "action", label: "Action" },
  { kind: "agent", label: "Agent" },
  { kind: "condition", label: "Choice" },
  { kind: "wait", label: "Wait" },
  { kind: "fan_in", label: "Join" },
  { kind: "verify", label: "Check" },
] as const

export type PieceKind = (typeof PIECES)[number]["kind"]

export function pieceLabel(kind: string): string {
  return PIECES.find((piece) => piece.kind === kind)?.label ?? kind
}

/** Where the piece sits inside the space a node has always had. */
const ANCHOR_X = 24
const ANCHOR_Y = 32
const LABEL_WIDTH = 190

interface EdgeSpec {
  id: string
  fromId: string
  toId: string
  label?: string
  optional?: boolean
}

function nodePosition(node: WorkflowNodeSpecProto, index: number): { x: number; y: number } {
  const at = node.position
  const placed = at && (at.manual || at.x !== 0 || at.y !== 0)
  return placed
    ? { x: at.x + ANCHOR_X, y: at.y + ANCHOR_Y }
    : { x: 220 + ANCHOR_X, y: index * 116 + 32 + ANCHOR_Y }
}

function buildEdges(nodes: readonly WorkflowNodeSpecProto[]): EdgeSpec[] {
  const known = new Set(nodes.map((node) => node.id))
  const edges = new Map<string, EdgeSpec>()
  // The first to join two pieces wins, so a way out of a choice keeps its answer.
  const join = (fromId: string, toId: string, more: Partial<EdgeSpec> = {}) => {
    const id = `${fromId}>${toId}`
    if (!known.has(fromId) || !known.has(toId) || edges.has(id)) return
    edges.set(id, { id, fromId, toId, ...more })
  }
  for (const node of nodes) {
    if (node.kind !== "condition" || !node.condition) continue
    join(node.id, node.condition.trueTarget, { label: "yes" })
    join(node.id, node.condition.falseTarget, { label: "no" })
    join(node.id, node.condition.unknownTarget, {
      label: node.condition.unknownLabel.toLowerCase() || "can't tell",
    })
  }
  for (const node of nodes) {
    for (const id of node.optionalDepends) join(id, node.id, { optional: true })
    for (const id of node.fanIn?.optionalUpstream ?? []) join(id, node.id, { optional: true })
    for (const id of node.dependsOn) join(id, node.id)
    for (const id of node.fanIn?.requiredUpstream ?? []) join(id, node.id)
  }
  return [...edges.values()]
}

export function nodeSubtitle(node: WorkflowNodeSpecProto): string {
  if (node.actionRef) return `${node.actionRef.actionId}@v${node.actionRef.version}`
  if (node.kind === "condition") return node.condition?.expression || "asks nothing yet"
  if (node.kind === "agent" && node.agentConfig) {
    return `${node.agentConfig.maxToolCalls} calls, ${node.agentConfig.maxIterations} rounds at most`
  }
  if (node.kind === "fan_in" && node.fanIn) {
    return `${node.fanIn.requiredUpstream.length} needed, ${node.fanIn.optionalUpstream.length} optional`
  }
  return node.id
}

/** One piece of track. The shape says what kind it is. */
export function Piece({ kind }: { kind: string }) {
  const ring = { className: "fill-background stroke-line", strokeWidth: 5 }
  switch (kind) {
    case "trigger":
      return (
        <>
          <circle r={11} className="fill-line" />
          <path d="M-3.5-5.5 5.5 0-3.5 5.5Z" className="fill-background" />
        </>
      )
    case "agent":
      return <circle r={12} {...ring} />
    case "condition":
      return <rect x={-9} y={-9} width={18} height={18} transform="rotate(45)" {...ring} />
    case "wait":
      return (
        <>
          <rect x={-13} y={-8} width={26} height={16} className="fill-background" />
          <path d="M-13-8.5h26M-13 8.5h26" className="stroke-line" strokeWidth={5} />
        </>
      )
    case "fan_in":
      return <rect x={-18} y={-4} width={36} height={8} className="fill-line" />
    case "verify":
      return (
        <>
          <circle r={11} {...ring} />
          <circle r={3.5} className="fill-line" />
        </>
      )
    default:
      return <circle r={9} className="fill-line" />
  }
}

/** A piece on its own, beside its name in a list. */
export function PieceIcon({ kind }: { kind: string }) {
  return (
    <svg aria-hidden="true" viewBox="-20 -16 40 32" width={40} height={32} className="flex-none">
      <Piece kind={kind} />
    </svg>
  )
}

/** The workflow as track, every piece where its author put it. */
export function WorkflowStudioCanvas({
  draft,
  selectedNodeId,
  diagnosticNodeIds,
  onSelectNode,
  onNudgeNode,
}: {
  draft: WorkflowGraphSpecProto
  selectedNodeId: string | null
  diagnosticNodeIds: ReadonlySet<string>
  onSelectNode: (nodeId: string) => void
  onNudgeNode: (nodeId: string, dx: number, dy: number) => void
}) {
  const entryRef = useRef<HTMLDivElement>(null)
  useLineEntry(entryRef)

  const nodes = draft.nodes.filter((node) => node.kind !== "group")
  const places = new Map(nodes.map((node, index) => [node.id, nodePosition(node, index)]))
  const width = Math.max(720, ...[...places.values()].map((place) => place.x + LABEL_WIDTH + 24))
  const height = Math.max(320, ...[...places.values()].map((place) => place.y + 64))
  const first = nodes[0] ? places.get(nodes[0].id) : undefined
  const edges = buildEdges(nodes)

  const handleKeyDown = (nodeId: string, event: KeyboardEvent<SVGGElement>) => {
    const step = event.shiftKey ? 40 : 20
    const moves: Record<string, [number, number]> = {
      ArrowLeft: [-step, 0],
      ArrowRight: [step, 0],
      ArrowUp: [0, -step],
      ArrowDown: [0, step],
    }
    if (event.key === "Enter" || event.key === " ") {
      event.preventDefault()
      onSelectNode(nodeId)
    } else if (moves[event.key]) {
      event.preventDefault()
      onNudgeNode(nodeId, ...moves[event.key])
    }
  }

  return (
    <div
      data-testid="workflow-studio-canvas"
      className="relative max-h-[640px] overflow-auto lg:-ml-2"
      style={{
        backgroundImage: "radial-gradient(var(--ahead) 1px, transparent 1.5px)",
        backgroundSize: "24px 24px",
      }}
    >
      <div
        ref={entryRef}
        aria-hidden="true"
        data-line-entry
        className="absolute left-0 h-[5px] w-2 bg-line max-lg:hidden"
        style={{ top: (first?.y ?? 40) - 2.5 }}
      />
      <svg
        role="group"
        aria-label={`Workflow ${draft.title || "without a name"}, ${nodes.length} pieces`}
        width={width}
        height={height}
        viewBox={`0 0 ${width} ${height}`}
        className="block"
        fill="none"
      >
        {first ? (
          <path
            d={`M0 ${first.y}H${first.x}`}
            className="stroke-line max-lg:hidden"
            strokeWidth={5}
          />
        ) : null}
        {edges.map((edge) => {
          const from = places.get(edge.fromId)
          const to = places.get(edge.toId)
          if (!from || !to) return null
          const middle = (from.y + to.y) / 2
          const path =
            from.x === to.x
              ? `M${from.x} ${from.y}V${to.y}`
              : `M${from.x} ${from.y}C${from.x} ${middle} ${to.x} ${middle} ${to.x} ${to.y}`
          return (
            <g key={edge.id}>
              <path d={path} className="stroke-line" strokeWidth={5} />
              {edge.optional ? (
                <path d={path} className="stroke-background" strokeWidth={2.5} />
              ) : null}
              {edge.label ? (
                <text
                  // On the outside of the bend, clear of the track.
                  x={to.x + (from.x > to.x ? -14 : 14)}
                  y={to.y - 26}
                  textAnchor={from.x > to.x ? "end" : "start"}
                  className="fill-foreground stroke-background font-sans text-note font-semibold"
                  strokeWidth={4}
                  paintOrder="stroke"
                >
                  {edge.label}
                </text>
              ) : null}
            </g>
          )
        })}
        {nodes.map((node) => {
          const place = places.get(node.id)
          if (!place) return null
          const selected = selectedNodeId === node.id
          const wrong = diagnosticNodeIds.has(node.id)
          const name = node.title || node.id
          return (
            <g
              key={node.id}
              transform={`translate(${place.x} ${place.y})`}
              role="button"
              tabIndex={0}
              aria-label={`${pieceLabel(node.kind)}, ${name}${wrong ? ", needs a fix" : ""}. Arrow keys move it.`}
              aria-pressed={selected}
              onClick={() => onSelectNode(node.id)}
              onKeyDown={(event) => handleKeyDown(node.id, event)}
              className="cursor-pointer [&:focus-visible>rect]:stroke-ring"
            >
              <title>{name}</title>
              <rect
                x={-22}
                y={-22}
                width={LABEL_WIDTH + 24}
                height={44}
                rx={3}
                strokeWidth={2}
                className="stroke-transparent"
                pointerEvents="all"
              />
              {selected ? <circle r={19} className="stroke-line" strokeWidth={1.5} /> : null}
              <Piece kind={node.kind} />
              <text
                x={26}
                y={0}
                className={`fill-foreground stroke-background font-cond text-[17px] font-semibold ${selected ? "underline decoration-[3px] underline-offset-4" : ""}`}
                strokeWidth={4}
                paintOrder="stroke"
              >
                {name.length > 26 ? `${name.slice(0, 25)}…` : name}
              </text>
              <text
                x={26}
                y={18}
                className={`stroke-background font-sans text-meta ${wrong ? "fill-status-degraded-text" : "fill-muted-foreground"}`}
                strokeWidth={4}
                paintOrder="stroke"
              >
                {wrong ? "needs a fix" : nodeSubtitle(node).slice(0, 32)}
              </text>
            </g>
          )
        })}
      </svg>
    </div>
  )
}

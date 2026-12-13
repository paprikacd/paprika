"use client"

import type { KeyboardEvent } from "react"
import type { WorkflowGraphSpecProto, WorkflowNodeSpecProto } from "@/gen/paprika/workflows/v1/workflows_pb"

export const STUDIO_NODE_W = 216
export const STUDIO_NODE_H = 66

interface WorkflowStudioCanvasProps {
  draft: WorkflowGraphSpecProto
  selectedNodeId: string | null
  diagnosticNodeIds: ReadonlySet<string>
  onSelectNode: (nodeId: string) => void
  onNudgeNode: (nodeId: string, dx: number, dy: number) => void
}

interface EdgeSpec {
  id: string
  fromId: string
  toId: string
  label?: string
  tone: "required" | "optional" | "true" | "false" | "unknown"
}

const KIND_BADGE: Record<string, { label: string; border: string; bg: string; text: string }> = {
  trigger: { label: "TRIGGER", border: "#2f7d5b", bg: "#eef7f2", text: "#1f5a40" },
  action: { label: "ACTION", border: "#2b6cb0", bg: "#eef5fc", text: "#1e4e8c" },
  agent: { label: "AGENT", border: "#6b46c1", bg: "#f4f0fd", text: "#4f2fa0" },
  condition: { label: "CONDITION", border: "#b7791f", bg: "#fdf7eb", text: "#8c5a12" },
  wait: { label: "WAIT", border: "#9c4221", bg: "#fdf2ec", text: "#7b341e" },
  fan_in: { label: "FAN-IN", border: "#2c7a7b", bg: "#edf8f8", text: "#225e5f" },
  verify: { label: "VERIFY", border: "#2f855a", bg: "#eef8f2", text: "#226644" },
  group: { label: "GROUP", border: "#718096", bg: "#f7fafc", text: "#4a5568" },
}

const EDGE_STYLE: Record<EdgeSpec["tone"], { stroke: string; dash?: string; labelBg: string; labelText: string }> = {
  required: { stroke: "#64748b", labelBg: "#f8fafc", labelText: "#334155" },
  optional: { stroke: "#94a3b8", dash: "5 4", labelBg: "#f8fafc", labelText: "#475569" },
  true: { stroke: "#2f855a", labelBg: "#eef8f2", labelText: "#1f5a40" },
  false: { stroke: "#b83232", labelBg: "#fdf2f2", labelText: "#9b1c1c" },
  unknown: { stroke: "#b7791f", dash: "6 4", labelBg: "#fdf7eb", labelText: "#8c5a12" },
}

function nodePosition(node: WorkflowNodeSpecProto, index: number): { x: number; y: number } {
  const pos = node.position
  if (pos && (pos.manual || pos.x !== 0 || pos.y !== 0)) {
    return { x: pos.x, y: pos.y }
  }
  return { x: 220, y: index * 116 + 32 }
}

function buildEdges(nodes: readonly WorkflowNodeSpecProto[]): EdgeSpec[] {
  const validIds = new Set(nodes.map((n) => n.id))
  const edges: EdgeSpec[] = []
  const seen = new Set<string>()
  const push = (edge: EdgeSpec) => {
    if (!validIds.has(edge.fromId) || !validIds.has(edge.toId)) return
    if (seen.has(edge.id)) return
    seen.add(edge.id)
    edges.push(edge)
  }

  // Track explicit condition branches first so they carry three-valued labels instead of generic arrows.
  const condPairs = new Set<string>()
  for (const n of nodes) {
    if (n.kind === "condition" && n.condition) {
      if (n.condition.trueTarget) {
        condPairs.add(`${n.id}->${n.condition.trueTarget}`)
        push({ id: `cond-true:${n.id}->${n.condition.trueTarget}`, fromId: n.id, toId: n.condition.trueTarget, label: "True", tone: "true" })
      }
      if (n.condition.falseTarget) {
        condPairs.add(`${n.id}->${n.condition.falseTarget}`)
        push({ id: `cond-false:${n.id}->${n.condition.falseTarget}`, fromId: n.id, toId: n.condition.falseTarget, label: "False", tone: "false" })
      }
      if (n.condition.unknownTarget) {
        condPairs.add(`${n.id}->${n.condition.unknownTarget}`)
        push({
          id: `cond-unknown:${n.id}->${n.condition.unknownTarget}`,
          fromId: n.id,
          toId: n.condition.unknownTarget,
          label: n.condition.unknownLabel || "Unknown",
          tone: "unknown",
        })
      }
    }
  }

  for (const n of nodes) {
    for (const dep of n.dependsOn) {
      if (condPairs.has(`${dep}->${n.id}`)) continue
      push({ id: `req:${dep}->${n.id}`, fromId: dep, toId: n.id, tone: "required" })
    }
    for (const dep of n.optionalDepends) {
      push({ id: `opt:${dep}->${n.id}`, fromId: dep, toId: n.id, label: "optional", tone: "optional" })
    }
    if (n.fanIn) {
      for (const dep of n.fanIn.requiredUpstream) {
        push({ id: `fan-req:${dep}->${n.id}`, fromId: dep, toId: n.id, label: "required", tone: "required" })
      }
      for (const dep of n.fanIn.optionalUpstream) {
        push({ id: `fan-opt:${dep}->${n.id}`, fromId: dep, toId: n.id, label: "optional", tone: "optional" })
      }
    }
  }
  return edges
}

export function WorkflowStudioCanvas({
  draft,
  selectedNodeId,
  diagnosticNodeIds,
  onSelectNode,
  onNudgeNode,
}: WorkflowStudioCanvasProps) {
  const nodes = draft.nodes.filter((n) => n.kind !== "group")
  const posById = new Map<string, { x: number; y: number }>()
  let maxX = 760
  let maxY = 480

  nodes.forEach((n, idx) => {
    const pos = nodePosition(n, idx)
    posById.set(n.id, pos)
    if (pos.x + STUDIO_NODE_W + 48 > maxX) maxX = pos.x + STUDIO_NODE_W + 48
    if (pos.y + STUDIO_NODE_H + 64 > maxY) maxY = pos.y + STUDIO_NODE_H + 64
  })

  const edges = buildEdges(nodes)

  const handleNodeKeyDown = (nodeId: string, e: KeyboardEvent<SVGGElement>) => {
    if (e.key === "Enter" || e.key === " ") {
      e.preventDefault()
      onSelectNode(nodeId)
      return
    }
    const step = e.shiftKey ? 40 : 20
    if (e.key === "ArrowLeft") {
      e.preventDefault()
      onNudgeNode(nodeId, -step, 0)
    } else if (e.key === "ArrowRight") {
      e.preventDefault()
      onNudgeNode(nodeId, step, 0)
    } else if (e.key === "ArrowUp") {
      e.preventDefault()
      onNudgeNode(nodeId, 0, -step)
    } else if (e.key === "ArrowDown") {
      e.preventDefault()
      onNudgeNode(nodeId, 0, step)
    }
  }

  return (
    <div
      data-testid="workflow-studio-canvas"
      className="overflow-auto border border-rule bg-card"
      style={{
        backgroundImage:
          "linear-gradient(var(--color-rule-faint) 1px, transparent 1px), linear-gradient(90deg, var(--color-rule-faint) 1px, transparent 1px)",
        backgroundSize: "22px 22px",
      }}
    >
      <svg
        role="img"
        aria-label={`Workflow graph for ${draft.title || "untitled workflow"} with ${nodes.length} nodes`}
        width={maxX}
        height={maxY}
        viewBox={`0 0 ${maxX} ${maxY}`}
        className="block min-w-full"
      >
        <defs>
          <marker id="wf-arrow-required" viewBox="0 0 10 10" refX="9" refY="5" markerWidth="6" markerHeight="6" orient="auto-start-reverse">
            <path d="M 0 1 L 10 5 L 0 9 z" fill="#64748b" />
          </marker>
          <marker id="wf-arrow-optional" viewBox="0 0 10 10" refX="9" refY="5" markerWidth="6" markerHeight="6" orient="auto-start-reverse">
            <path d="M 0 1 L 10 5 L 0 9 z" fill="#94a3b8" />
          </marker>
          <marker id="wf-arrow-true" viewBox="0 0 10 10" refX="9" refY="5" markerWidth="6" markerHeight="6" orient="auto-start-reverse">
            <path d="M 0 1 L 10 5 L 0 9 z" fill="#2f855a" />
          </marker>
          <marker id="wf-arrow-false" viewBox="0 0 10 10" refX="9" refY="5" markerWidth="6" markerHeight="6" orient="auto-start-reverse">
            <path d="M 0 1 L 10 5 L 0 9 z" fill="#b83232" />
          </marker>
          <marker id="wf-arrow-unknown" viewBox="0 0 10 10" refX="9" refY="5" markerWidth="6" markerHeight="6" orient="auto-start-reverse">
            <path d="M 0 1 L 10 5 L 0 9 z" fill="#b7791f" />
          </marker>
        </defs>

        {edges.map((edge) => {
          const from = posById.get(edge.fromId)
          const to = posById.get(edge.toId)
          if (!from || !to) return null
          const x1 = from.x + STUDIO_NODE_W / 2
          const y1 = from.y + STUDIO_NODE_H
          const x2 = to.x + STUDIO_NODE_W / 2
          const y2 = to.y
          const midY = Math.round((y1 + y2) / 2)
          const style = EDGE_STYLE[edge.tone]
          const pathD = `M ${x1} ${y1} C ${x1} ${midY}, ${x2} ${midY}, ${x2} ${y2}`
          const labelX = Math.round((x1 + x2) / 2)
          const labelY = Math.round((y1 + y2) / 2) - 4

          return (
            <g key={edge.id}>
              <path
                d={pathD}
                fill="none"
                stroke={style.stroke}
                strokeWidth={1.6}
                strokeDasharray={style.dash}
                markerEnd={`url(#wf-arrow-${edge.tone})`}
              />
              {edge.label ? (
                <g transform={`translate(${labelX}, ${labelY})`}>
                  <rect
                    x={-Math.max(26, edge.label.length * 3.8 + 10)}
                    y={-10}
                    width={Math.max(52, edge.label.length * 7.6 + 20)}
                    height={18}
                    rx={3}
                    fill={style.labelBg}
                    stroke={style.stroke}
                    strokeWidth={0.8}
                  />
                  <text
                    textAnchor="middle"
                    y={3}
                    fill={style.labelText}
                    fontSize={10}
                    fontFamily="ui-monospace, SFMono-Regular, monospace"
                    fontWeight={600}
                  >
                    {edge.label}
                  </text>
                </g>
              ) : null}
            </g>
          )
        })}

        {nodes.map((node) => {
          const pos = posById.get(node.id) ?? { x: 40, y: 40 }
          const selected = selectedNodeId === node.id
          const hasDiag = diagnosticNodeIds.has(node.id)
          const badge = KIND_BADGE[node.kind] ?? KIND_BADGE.action
          const subtitle = node.actionRef
            ? `${node.actionRef.actionId}@v${node.actionRef.version}`
            : node.kind === "condition" && node.condition
              ? node.condition.expression || "3-way branch"
              : node.kind === "agent" && node.agentConfig
                ? `${node.agentConfig.maxToolCalls} calls · ${node.agentConfig.maxIterations} iter`
                : node.kind === "fan_in" && node.fanIn
                  ? `${node.fanIn.requiredUpstream.length} req · ${node.fanIn.optionalUpstream.length} opt`
                  : node.id

          return (
            <g
              key={node.id}
              transform={`translate(${pos.x}, ${pos.y})`}
              role="button"
              tabIndex={0}
              aria-label={`Select ${node.kind} node ${node.title || node.id}. Use arrow keys to reposition.`}
              aria-pressed={selected}
              onClick={() => onSelectNode(node.id)}
              onKeyDown={(e) => handleNodeKeyDown(node.id, e)}
              className="cursor-pointer outline-none"
            >
              <rect
                width={STUDIO_NODE_W}
                height={STUDIO_NODE_H}
                rx={4}
                fill="#ffffff"
                stroke={hasDiag ? "#c53030" : selected ? "#1d4ed8" : badge.border}
                strokeWidth={selected ? 2.2 : 1.2}
              />
              <rect x={0} y={0} width={5} height={STUDIO_NODE_H} rx={2} fill={hasDiag ? "#c53030" : badge.border} />
              <rect x={12} y={8} width={66} height={16} rx={2} fill={badge.bg} />
              <text
                x={16}
                y={19}
                fill={badge.text}
                fontSize={9}
                fontFamily="ui-monospace, SFMono-Regular, monospace"
                fontWeight={700}
              >
                {badge.label}
              </text>
              {node.position?.manual ? (
                <text
                  x={STUDIO_NODE_W - 10}
                  y={19}
                  textAnchor="end"
                  fill="#64748b"
                  fontSize={9}
                  fontFamily="ui-monospace, SFMono-Regular, monospace"
                >
                  ({pos.x},{pos.y})
                </text>
              ) : null}
              <text
                x={12}
                y={38}
                fill="#0f172a"
                fontSize={12}
                fontWeight={600}
              >
                {(node.title || node.id).slice(0, 26)}
              </text>
              <text
                x={12}
                y={54}
                fill="#475569"
                fontSize={10}
                fontFamily="ui-monospace, SFMono-Regular, monospace"
              >
                {subtitle.slice(0, 30)}
              </text>
            </g>
          )
        })}
      </svg>
    </div>
  )
}

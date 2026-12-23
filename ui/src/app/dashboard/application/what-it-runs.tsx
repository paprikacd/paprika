"use client"

import { useMemo, useState } from "react"

import { counted, Nothing, TEXT_LINK } from "@/components/dashboard/application-parts"
import {
  buildTree,
  filterAttention,
  flattenTree,
  resourceHealthTone,
  resourceNeedsAttention,
  resourceSyncTone,
  type FlatTreeNode,
} from "@/components/dashboard/resource-list-table"
import type { InspectedResource } from "@/components/dashboard/resource-detail-panel"
import { Section } from "@/components/line/section"
import { Seg } from "@/components/ui/seg"
import { StatusPill } from "@/components/ui/status-chip"
import { STATUS_TONES, type StatusTone } from "@/lib/status-tone"
import { cn } from "@/lib/utils"

const FIRST_ROWS = 10
const NOTHING_FOLDED: ReadonlySet<string> = new Set()

type View = "tree" | "look" | "kind"

export function inspected(node: FlatTreeNode): InspectedResource {
  return {
    kind: node.kind,
    name: node.name,
    namespace: node.namespace,
    syncStatus: node.syncStatus ?? "",
    health: node.health ?? "",
    healthMessage: node.healthMessage ?? "",
  }
}

/** One word for a row: what is wrong first, then what it differs in, then how many run. */
function rowState(node: FlatTreeNode): { tone: StatusTone; label: string } {
  const health = resourceHealthTone(node.health)
  const ready = typeof node.total === "number" && node.total > 0 ? `${node.ready ?? 0} of ${node.total}` : ""
  if (health === "failed" || health === "degraded" || health === "missing" || health === "progressing") {
    return { tone: health, label: ready || STATUS_TONES[health].label }
  }
  const sync = resourceSyncTone(node.syncStatus)
  if (sync === "degraded") return { tone: "degraded", label: "differs from Git" }
  if (sync === "missing") return { tone: "missing", label: "missing" }
  return { tone: health, label: ready || (health === "unknown" ? "not reported" : STATUS_TONES[health].label) }
}

/** The overview's short list of what the application put on the cluster. */
export function WhatItRuns({
  nodes,
  onSelect,
  onOpenAll,
}: {
  nodes: readonly FlatTreeNode[]
  onSelect: (resource: InspectedResource) => void
  onOpenAll: () => void
}) {
  const [view, setView] = useState<View>("tree")
  const [all, setAll] = useState(false)

  const rows = useMemo(() => {
    const roots = buildTree([...nodes])
    return flattenTree(view === "look" ? filterAttention(roots) : roots, NOTHING_FOLDED).rows
  }, [nodes, view])
  const kinds = useMemo(() => {
    const byKind = new Map<string, FlatTreeNode[]>()
    for (const node of nodes) byKind.set(node.kind, [...(byKind.get(node.kind) ?? []), node])
    return [...byKind].sort(([a], [b]) => a.localeCompare(b))
  }, [nodes])
  const shown = all ? rows : rows.slice(0, FIRST_ROWS)
  const look = nodes.filter(resourceNeedsAttention).length

  return (
    <Section
      title="What it runs"
      actions={
        <Seg
          label="What to list"
          value={view}
          onValueChange={setView}
          options={[
            { value: "tree", label: "Tree" },
            { value: "look", label: "Needs a look" },
            { value: "kind", label: "By kind" },
          ]}
        />
      }
    >
      {nodes.length === 0 ? <Nothing>No objects are reported for this application.</Nothing> : null}
      {view === "look" && nodes.length > 0 && rows.length === 0 ? (
        <Nothing>Everything reported is healthy and matches Git.</Nothing>
      ) : null}
      {view === "kind" ? (
        <ul className="list-none">
          {kinds.map(([kind, members]) => {
            const flagged = members.filter(resourceNeedsAttention).length
            return (
              <li key={kind} className="flex min-h-10 items-center gap-3 border-b border-rule py-2 last:border-b-0">
                <span className="flex-1 font-medium">{kind}</span>
                {flagged ? <StatusPill tone="degraded" label={`${flagged} to look at`} /> : null}
                <span className="w-7 text-right font-cond text-count font-semibold tabular-nums">{members.length}</span>
              </li>
            )
          })}
        </ul>
      ) : (
        <ul className="list-none pt-1.5">
          {shown.map((row) => {
            const state = rowState(row.node)
            return (
              <li key={row.id}>
                <button
                  type="button"
                  onClick={() => onSelect(inspected(row.node))}
                  className="relative flex min-h-[33px] w-full cursor-pointer items-center gap-2.5 text-left hover:bg-inset focus-visible:outline-2 focus-visible:-outline-offset-2 focus-visible:outline-ring pointer-coarse:min-h-11"
                  style={{ paddingLeft: row.depth * 26 }}
                >
                  {row.depth > 0 ? <Elbow left={row.depth * 26 - 19} /> : null}
                  <span
                    className={cn(
                      "min-w-0 truncate",
                      row.depth === 0 ? "font-cond text-[17px] leading-[22px] font-semibold" : "font-medium",
                    )}
                  >
                    {row.node.name}
                  </span>
                  <span className="mr-auto flex-none text-note text-muted-foreground">{row.node.kind}</span>
                  <StatusPill tone={state.tone} label={state.label} className="flex-none" />
                </button>
              </li>
            )
          })}
          {rows.length > shown.length ? (
            <li>
              <button type="button" onClick={() => setAll(true)} className={cn(TEXT_LINK, "min-h-[33px] text-note")}>
                Show {rows.length - shown.length} more
              </button>
            </li>
          ) : null}
        </ul>
      )}
      <p className="mt-auto flex flex-wrap items-center gap-x-4 gap-y-1 pt-3 text-note text-muted-foreground">
        <span className="mr-auto">
          {counted(nodes.length, "object")}
          {look ? `, ${look} to look at` : nodes.length ? ", none to look at" : ""}
        </span>
        <button type="button" onClick={onOpenAll} className={TEXT_LINK}>
          All resources
        </button>
      </p>
    </Section>
  )
}

/** The bend that ties a row to the one it belongs to. */
export function Elbow({ left }: { left: number }) {
  return (
    <i
      aria-hidden="true"
      className="absolute -top-2.5 h-[27px] w-[13px] rounded-bl-[8px] border-b-2 border-l-2 border-ahead"
      style={{ left }}
    />
  )
}

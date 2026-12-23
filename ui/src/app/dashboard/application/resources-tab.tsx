"use client"

import { useMemo, useState } from "react"

import { SMALL_BUTTON, useApplicationSay } from "@/components/dashboard/application-parts"
import { InvestigationTriage } from "@/components/dashboard/investigation-triage"
import type { InspectedResource } from "@/components/dashboard/resource-detail-panel"
import { ResourceGraph, type ResourceGraphNode } from "@/components/dashboard/resource-graph"
import {
  ResourceTree,
  collapsibleIds,
  resourceHealthTone,
  resourceKey,
  resourceNeedsAttention,
  type FlatTreeNode,
} from "@/components/dashboard/resource-list-table"
import { LineRule } from "@/components/line/line-link"
import { ConsoleButton } from "@/components/ui/console-button"
import { Seg } from "@/components/ui/seg"
import type { Application } from "@/gen/paprika/v1/api_pb"
import { applicationClient as client } from "@/lib/use-application-data"

/** What the release put on the cluster, in one sentence. */
export function resourcesSay(nodes: readonly FlatTreeNode[], differing: number | undefined): string {
  if (!nodes.length) return "No objects are reported for this application."
  const healthy = nodes.filter((node) => resourceHealthTone(node.health) === "healthy").length
  const silent = nodes.filter((node) => resourceHealthTone(node.health) === "unknown").length
  const health =
    silent === nodes.length
      ? "and none reports its health"
      : healthy === nodes.length
        ? "all healthy"
        : `${healthy} of them healthy`
  const git = differing === undefined ? "" : differing ? ` ${differing} ${differing === 1 ? "differs" : "differ"} from Git.` : " All match Git."
  return `${nodes.length} ${nodes.length === 1 ? "object" : "objects"} on the cluster, ${health}.${git}`
}

export function ResourcesTab({
  application,
  nodes,
  differing,
  selected,
  onSelect,
}: {
  application: Application
  nodes: FlatTreeNode[]
  differing: number | undefined
  selected: InspectedResource | null
  onSelect: (resource: InspectedResource) => void
}) {
  const [view, setView] = useState<"tree" | "graph">("tree")
  const [which, setWhich] = useState<"all" | "look">("all")
  const [collapsed, setCollapsed] = useState<ReadonlySet<string>>(new Set())
  const look = nodes.filter(resourceNeedsAttention).length
  const selectedId = selected ? resourceKey(selected) : null
  useApplicationSay(resourcesSay(nodes, differing))

  const graphNodes = useMemo<ResourceGraphNode[]>(
    () =>
      nodes.map((n) => ({
        kind: n.kind,
        name: n.name,
        namespace: n.namespace,
        syncStatus: n.syncStatus ?? "",
        health: n.health ?? "",
        healthMessage: n.healthMessage ?? "",
        parentKind: n.parentKind ?? "",
        parentName: n.parentName ?? "",
        uid: "",
        managed: n.managed ?? true,
        ready: n.ready,
        total: n.total,
      })),
    [nodes],
  )

  return (
    <>
      <div className="flex flex-wrap items-center gap-2.5 pb-2.5">
        <Seg
          label="How to draw them"
          value={view}
          onValueChange={setView}
          options={[
            { value: "tree", label: "Tree" },
            { value: "graph", label: "Graph" },
          ]}
        />
        {view === "tree" ? (
          <>
            <Seg
              label="Which to list"
              value={which}
              onValueChange={setWhich}
              options={[
                { value: "all", label: "All", hint: String(nodes.length) },
                { value: "look", label: "Needs a look", hint: String(look) },
              ]}
            />
            {which === "all" ? (
              <ConsoleButton
                tone="quiet"
                className={SMALL_BUTTON}
                onClick={() => setCollapsed(collapsed.size ? new Set() : collapsibleIds(nodes))}
              >
                {collapsed.size ? "Unfold all" : "Fold all"}
              </ConsoleButton>
            ) : null}
          </>
        ) : null}
        <span className="text-note text-muted-foreground sm:ml-auto">
          {nodes.length} {nodes.length === 1 ? "object" : "objects"}, {look} to look at
        </span>
      </div>
      <LineRule />
      <div className="grid gap-x-10 gap-y-8 pt-1.5 xl:grid-cols-[minmax(0,9fr)_minmax(0,4fr)]">
        <div className="min-w-0">
          {view === "graph" ? (
            <ResourceGraph
              nodes={graphNodes}
              selectedId={selectedId}
              onSelectNode={(n) =>
                onSelect({
                  kind: n.kind,
                  name: n.name,
                  namespace: n.namespace,
                  syncStatus: n.syncStatus,
                  health: n.health,
                  healthMessage: n.healthMessage,
                })
              }
            />
          ) : (
            <ResourceTree
              nodes={nodes}
              collapsed={collapsed}
              onCollapsedChange={setCollapsed}
              attentionOnly={which === "look"}
              onSelect={onSelect}
              selectedId={selectedId}
            />
          )}
        </div>
        <div className="min-w-0 pt-3 xl:[&>[data-slot=section]]:border-t-0 xl:[&>[data-slot=section]]:pt-0">
          <InvestigationTriage
            application={application}
            investigate={(resource) =>
              client.investigate({
                applicationNamespace: application.namespace,
                applicationName: application.name,
                resourceKind: resource.kind,
                resourceName: resource.name,
                resourceNamespace: resource.namespace,
              })
            }
            onSelectResource={onSelect}
          />
        </div>
      </div>
    </>
  )
}

"use client"

import { ChevronDown } from "lucide-react"
import { useCallback, useMemo, useRef, useState, type CSSProperties } from "react"

import { ResourceName } from "@/components/dashboard/resource-name"
import { StatusPill } from "@/components/ui/status-chip"
import type { StatusTone } from "@/lib/status-tone"
import { cn } from "@/lib/utils"

/**
 * One node of `GetResourceTreeDetailed`. `ready`/`total`, `phase` and
 * `message` are the fields the detailed RPC adds over the flat tree; they are
 * the only source of the per-row summary line, so a server that does not
 * populate them renders a row with no summary rather than an invented one.
 */
export interface FlatTreeNode {
  kind: string
  name: string
  namespace: string
  syncStatus?: string
  health?: string
  healthMessage?: string
  parentKind?: string
  parentName?: string
  managed?: boolean
  phase?: string
  ready?: number
  total?: number
  message?: string
  containers?: string[]
}

interface TreeNode extends FlatTreeNode {
  subRows?: TreeNode[]
}

/** The shape the inspector needs to open on a row. */
export interface MergedResource {
  kind: string
  name: string
  namespace: string
  syncStatus: string
  health: string
  healthMessage: string
}

export function mergeResourcesFromApplication(app: {
  resources?: { kind: string; name: string; namespace: string; status: string }[]
  resourceHealth?: {
    kind: string
    name: string
    namespace: string
    health: string
    message: string
  }[]
}): MergedResource[] {
  const healthMap = new Map<string, { health: string; message: string }>()
  for (const h of app.resourceHealth ?? []) {
    healthMap.set(`${h.kind}/${h.name}`, { health: h.health, message: h.message })
  }
  return (app.resources ?? []).map((r) => {
    const h = healthMap.get(`${r.kind}/${r.name}`)
    return {
      kind: r.kind,
      name: r.name,
      namespace: r.namespace,
      syncStatus: r.status,
      health: h?.health ?? "Unknown",
      healthMessage: h?.message ?? "",
    }
  })
}

/** Stable identity for a node, matching the parentKind/parentName join key. */
export function resourceKey(n: { kind: string; name: string }): string {
  return `${n.kind}/${n.name}`
}

/**
 * Build a parent → children tree index from a flat list using
 * parentKind/parentName. Roots are nodes whose parent isn't in the list;
 * orphan children become roots so nothing is silently dropped.
 */
export function buildTree(flat: FlatTreeNode[]): TreeNode[] {
  const byKindName = new Map<string, TreeNode>()
  flat.forEach((n) => byKindName.set(resourceKey(n), { ...n }))

  const roots: TreeNode[] = []
  flat.forEach((n) => {
    const node = byKindName.get(resourceKey(n))!
    const parentKey = `${n.parentKind}/${n.parentName}`
    if (n.parentKind && n.parentName && byKindName.has(parentKey)) {
      const parent = byKindName.get(parentKey)!
      parent.subRows = parent.subRows ?? []
      parent.subRows.push(node)
    } else {
      roots.push(node)
    }
  })
  return roots
}

/**
 * The API speaks Kubernetes health strings; the console speaks tones. Anything
 * unrecognised resolves to `unknown` rather than to a cheerful default.
 */
export function resourceHealthTone(health: string | undefined): StatusTone {
  switch ((health ?? "").trim().toLowerCase()) {
    case "healthy":
      return "healthy"
    case "progressing":
      return "progressing"
    case "degraded":
      return "degraded"
    case "failed":
    case "error":
      return "failed"
    case "missing":
      return "missing"
    case "suspended":
    case "pending":
      return "pending"
    default:
      return "unknown"
  }
}

export function resourceSyncTone(sync: string | undefined): StatusTone {
  switch ((sync ?? "").trim().toLowerCase()) {
    case "synced":
      return "healthy"
    case "outofsync":
    case "out_of_sync":
      return "degraded"
    case "missing":
      return "missing"
    case "pruned":
      return "pending"
    default:
      return "unknown"
  }
}

/** Sync has its own vocabulary: a drifted resource is not a "degraded" one. */
export function resourceSyncLabel(sync: string | undefined): string {
  const tone = resourceSyncTone(sync)
  if (tone === "healthy") return "Synced"
  if (tone === "degraded") return "Drifted"
  if (tone === "missing") return "Missing"
  if (tone === "pending") return "Pruned"
  return "Unknown"
}

/**
 * The row summary is assembled only from fields the server actually sent.
 * An unpopulated node gets no summary — never a `0/0` or an em dash standing
 * in for a reading nobody took.
 */
export function resourceSummary(n: FlatTreeNode): string {
  const parts: string[] = []
  if (typeof n.total === "number" && n.total > 0) {
    parts.push(`${n.ready ?? 0} of ${n.total} ready`)
  }
  if (n.phase) parts.push(n.phase)
  const message = n.message || n.healthMessage
  if (message) parts.push(message)
  return parts.join(", ")
}

/**
 * Whether a resource is worth an operator's attention: unhealthy, or drifted
 * / missing / pruned out from under the rendered manifest. Progressing and
 * unknown states are deliberately not "issues" — one is transient and the
 * other is unmeasured.
 */
export function resourceNeedsAttention(n: FlatTreeNode): boolean {
  const health = resourceHealthTone(n.health)
  if (health === "failed" || health === "degraded" || health === "missing") {
    return true
  }
  const sync = resourceSyncTone(n.syncStatus)
  return sync === "degraded" || sync === "missing"
}

/**
 * Keep nodes that need attention plus their ancestors, so a failing pod still
 * reads as belonging to its Deployment instead of floating as an orphan root.
 * Mutates `subRows` in place — safe because `buildTree` produces fresh nodes.
 */
export function filterAttention(nodes: readonly TreeNode[]): TreeNode[] {
  const keep = (node: TreeNode): boolean => {
    node.subRows = node.subRows?.filter(keep)
    return resourceNeedsAttention(node) || (node.subRows?.length ?? 0) > 0
  }
  return nodes.filter(keep)
}

interface VisibleRow {
  id: string
  node: TreeNode
  depth: number
  childCount: number
  collapsed: boolean
}

/**
 * Depth-first pre-order walk. A collapsed node still renders itself; only its
 * descendants are withheld. `limit` keeps the DOM bounded for a pathological
 * application — the count of what was withheld is reported, not hidden.
 */
export function flattenTree(
  roots: readonly TreeNode[],
  collapsed: ReadonlySet<string>,
  limit = MAX_TREE_ROWS
): { rows: VisibleRow[]; truncated: number } {
  const rows: VisibleRow[] = []
  let skipped = 0

  const walk = (nodes: readonly TreeNode[], depth: number) => {
    for (const node of nodes) {
      const id = resourceKey(node)
      const children = node.subRows ?? []
      const isCollapsed = collapsed.has(id)
      if (rows.length >= limit) {
        skipped += 1 + (isCollapsed ? 0 : countDescendants(children))
        continue
      }
      rows.push({ id, node, depth, childCount: children.length, collapsed: isCollapsed })
      if (!isCollapsed && children.length > 0) walk(children, depth + 1)
    }
  }

  walk(roots, 0)
  return { rows, truncated: skipped }
}

function countDescendants(nodes: readonly TreeNode[]): number {
  let total = 0
  for (const node of nodes) total += 1 + countDescendants(node.subRows ?? [])
  return total
}

/** Every node that has children and is not a root — what "Collapse all" closes. */
export function collapsibleIds(flat: readonly FlatTreeNode[]): Set<string> {
  const roots = buildTree(flat as FlatTreeNode[])
  const ids = new Set<string>()
  const walk = (nodes: readonly TreeNode[], depth: number) => {
    for (const node of nodes) {
      const children = node.subRows ?? []
      if (children.length > 0 && depth > 0) ids.add(resourceKey(node))
      walk(children, depth + 1)
    }
  }
  walk(roots, 0)
  return ids
}

export const MAX_TREE_ROWS = 500

const NO_COLLAPSED: ReadonlySet<string> = new Set()

interface ResourceTreeProps {
  nodes: FlatTreeNode[]
  /** Ids of nodes whose children are hidden. Controlled by the board header. */
  collapsed: ReadonlySet<string>
  onCollapsedChange: (next: Set<string>) => void
  /** Restrict rows to resources needing attention, keeping their ancestors. */
  attentionOnly?: boolean
  onSelect: (n: MergedResource) => void
  selectedId?: string | null
  emptyLabel?: string
}

/**
 * The resource tree: one row per managed object, indented by depth, with the
 * health and sync tone carried by a glyph as well as a colour.
 *
 * It is a `treegrid` rather than a table because the rows nest and the
 * expanders are part of the row, not decoration: arrow keys move and
 * open/close, Enter opens the inspector.
 */
export function ResourceTree({
  nodes,
  collapsed,
  onCollapsedChange,
  attentionOnly = false,
  onSelect,
  selectedId,
  emptyLabel = "No objects are reported for this application.",
}: ResourceTreeProps) {
  const roots = useMemo(() => buildTree(nodes), [nodes])
  const visibleRoots = useMemo(
    () => (attentionOnly ? filterAttention(roots) : roots),
    [roots, attentionOnly]
  )
  // Under the filter every kept node is force-expanded — a collapsed subtree
  // would hide exactly the failures the operator is looking for.
  const effectiveCollapsed = attentionOnly ? NO_COLLAPSED : collapsed
  const { rows, truncated } = useMemo(
    () => flattenTree(visibleRoots, effectiveCollapsed),
    [visibleRoots, effectiveCollapsed]
  )
  const [activeIndex, setActiveIndex] = useState(0)
  const rowRefs = useRef<(HTMLDivElement | null)[]>([])

  const toggle = useCallback(
    (id: string) => {
      const next = new Set(collapsed)
      if (next.has(id)) next.delete(id)
      else next.add(id)
      onCollapsedChange(next)
    },
    [collapsed, onCollapsedChange]
  )

  const focusRow = useCallback((index: number) => {
    setActiveIndex(index)
    rowRefs.current[index]?.focus()
  }, [])

  const onRowKeyDown = useCallback(
    (event: React.KeyboardEvent, row: VisibleRow, index: number) => {
      const hasChildren = row.childCount > 0
      switch (event.key) {
        case "ArrowDown":
          event.preventDefault()
          focusRow(Math.min(rows.length - 1, index + 1))
          break
        case "ArrowUp":
          event.preventDefault()
          focusRow(Math.max(0, index - 1))
          break
        case "Home":
          event.preventDefault()
          focusRow(0)
          break
        case "End":
          event.preventDefault()
          focusRow(rows.length - 1)
          break
        case "ArrowRight":
          if (hasChildren && row.collapsed) {
            event.preventDefault()
            toggle(row.id)
          }
          break
        case "ArrowLeft":
          if (hasChildren && !row.collapsed) {
            event.preventDefault()
            toggle(row.id)
          }
          break
        case "Enter":
        case " ":
          event.preventDefault()
          onSelect(toMergedResource(row.node))
          break
        default:
          break
      }
    },
    [focusRow, onSelect, rows.length, toggle]
  )

  if (rows.length === 0) {
    return (
      <p className="py-4 text-(--text-secondary)">
        {attentionOnly ? "Nothing needs a look. Everything reported is healthy and matches Git." : emptyLabel}
      </p>
    )
  }

  return (
    <div className="@container">
      <div
        role="treegrid"
        aria-label="Resource tree"
        aria-rowcount={rows.length + 1}
        data-testid="resource-tree"
      >
        <div role="row" className="sr-only">
          <span role="columnheader">Object</span>
          <span role="columnheader">What it says</span>
          <span role="columnheader">Health</span>
          <span role="columnheader">Against Git</span>
        </div>
        {rows.map((row, index) => (
          <ResourceRow
            key={row.id}
            ref={(el) => {
              rowRefs.current[index] = el
            }}
            row={row}
            index={index}
            rowCount={rows.length}
            tabIndex={index === activeIndex ? 0 : -1}
            selected={selectedId === row.id}
            onToggle={() => toggle(row.id)}
            onOpen={() => onSelect(toMergedResource(row.node))}
            onKeyDown={(event) => onRowKeyDown(event, row, index)}
            onFocus={() => setActiveIndex(index)}
          />
        ))}
      </div>
      {truncated > 0 ? (
        <p role="status" className="py-3 text-note text-muted-foreground">
          {truncated} more are not listed. The tree stops at {MAX_TREE_ROWS} rows.
        </p>
      ) : null}
    </div>
  )
}

function toMergedResource(n: FlatTreeNode): MergedResource {
  return {
    kind: n.kind,
    name: n.name,
    namespace: n.namespace,
    syncStatus: n.syncStatus ?? "",
    health: n.health ?? "",
    healthMessage: n.healthMessage ?? "",
  }
}

function ResourceRow({
  ref,
  row,
  index,
  rowCount,
  tabIndex,
  selected,
  onToggle,
  onOpen,
  onKeyDown,
  onFocus,
}: {
  ref: (el: HTMLDivElement | null) => void
  row: VisibleRow
  index: number
  rowCount: number
  tabIndex: number
  selected: boolean
  onToggle: () => void
  onOpen: () => void
  onKeyDown: (event: React.KeyboardEvent) => void
  onFocus: () => void
}) {
  const n = row.node
  const healthTone = resourceHealthTone(n.health)
  const syncTone = resourceSyncTone(n.syncStatus)
  const hasChildren = row.childCount > 0
  const summary = resourceSummary(n)

  return (
    <div
      ref={ref}
      role="row"
      aria-level={row.depth + 1}
      aria-rowindex={index + 2}
      aria-setsize={rowCount}
      aria-expanded={hasChildren ? !row.collapsed : undefined}
      aria-selected={selected}
      tabIndex={tabIndex}
      onClick={onOpen}
      onKeyDown={onKeyDown}
      onFocus={onFocus}
      data-testid={`row-${n.kind}-${n.name}`}
      style={{ "--indent": `${row.depth * 28}px` } as CSSProperties}
      className={cn(
        "relative grid min-h-10 cursor-pointer grid-cols-[minmax(0,1fr)_auto] items-center gap-x-4 gap-y-0.5 border-b border-rule py-1.5 text-left last:border-b-0",
        // What an object says has a column of its own only where that leaves its name whole. Else it goes below the name.
        "md:grid-cols-[minmax(0,1fr)_6.5rem_8.5rem_1.75rem]",
        "@4xl:grid-cols-[minmax(0,1fr)_minmax(0,14rem)_6.5rem_8.5rem_1.75rem] @4xl:py-0",
        "focus-visible:outline-2 focus-visible:-outline-offset-2 focus-visible:outline-ring",
        selected ? "bg-selected" : "hover:bg-inset"
      )}
    >
      <span role="gridcell" className="flex min-w-0 items-baseline gap-3 pl-(--indent)">
        {row.depth > 0 ? (
          <i
            aria-hidden="true"
            className="absolute top-0 h-5 w-[13px] rounded-bl-[8px] border-b-2 border-l-2 border-ahead @4xl:-top-2.5 @4xl:h-[30px]"
            style={{ left: row.depth * 28 - 20 }}
          />
        ) : null}
        <ResourceName
          name={n.name}
          className={row.depth === 0 ? "font-cond text-count leading-6 font-semibold" : "font-medium"}
        />
        <span className="flex-none text-note text-muted-foreground">{n.kind}</span>
      </span>
      <span
        role="gridcell"
        title={summary || undefined}
        className={cn(
          "min-w-0 truncate text-note text-(--text-secondary) max-md:order-last max-md:col-span-2 md:col-start-1 md:row-start-2 md:pl-(--indent) @4xl:col-start-2 @4xl:row-start-1 @4xl:pl-0",
          !summary && "@max-4xl:hidden",
        )}
      >
        {summary}
      </span>
      <span role="gridcell">
        <StatusPill tone={healthTone} />
      </span>
      <span role="gridcell" className="max-md:order-last max-md:col-span-2">
        <StatusPill tone={syncTone} label={SYNC_WORDS[syncTone] ?? "Git unknown"} />
      </span>
      <span role="gridcell" className="max-md:absolute max-md:top-1.5 max-md:right-0 max-md:hidden">
        {hasChildren ? (
          <button
            type="button"
            onClick={(event) => {
              event.stopPropagation()
              onToggle()
            }}
            aria-label={`${row.collapsed ? "Expand" : "Collapse"} ${n.kind} ${n.name}`}
            tabIndex={-1}
            className="inline-flex size-7 cursor-pointer items-center justify-center rounded-[4px] text-muted-foreground hover:bg-card hover:text-foreground"
          >
            <ChevronDown
              aria-hidden
              strokeWidth={1.75}
              className={cn("size-4 transition-transform motion-reduce:transition-none", !row.collapsed && "rotate-180")}
            />
          </button>
        ) : null}
      </span>
    </div>
  )
}

/** How a row stands against what Git asks for. */
const SYNC_WORDS: Partial<Record<StatusTone, string>> = {
  healthy: "Matches Git",
  degraded: "Differs from Git",
  missing: "Not there",
  pending: "Removed",
}

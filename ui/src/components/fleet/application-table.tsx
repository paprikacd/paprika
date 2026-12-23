"use client"

import { useVirtualizer } from "@tanstack/react-virtual"
import { ChevronDown } from "lucide-react"
import { useCallback, useMemo, useRef, useState } from "react"

import {
  applicationKey,
  identityKey,
  observeMeasuredElementRect,
  useApplicationFocusAdapter,
  type ApplicationCollectionProps,
} from "@/components/fleet/application-collection"
import {
  ApplicationRow,
  ON_A_PHONE,
  ROW_GRID,
  TABLE_FLOOR,
} from "@/components/fleet/application-row"
import { dataSurface, type DataSurface } from "@/components/fleet/data-sources"
import {
  formatMonthlyCost,
  isCostEstimate,
  useApplicationCosts,
} from "@/components/fleet/fleet-cost"
import { applicationLifecycle } from "@/components/fleet/fleet-lifecycle"
import {
  groupApplications,
  groupMetaOf,
  type ApplicationGroup,
  type GroupDimension,
} from "@/components/fleet/fleet-rows"
import { StatusGlyph } from "@/components/ui/status-chip"
import type { FleetApplicationSummary } from "@/lib/fleet-client"
import { cn } from "@/lib/utils"

const ROW_HEIGHT = 44
const GROUP_HEIGHT = 48

interface ColumnSpec {
  key: string
  header: string
  /** Grid track from a tablet up; a phone shows the name and the state. */
  track: string
  align?: "right"
}

const COLUMN_SPECS = {
  application: {
    key: "application",
    header: "Application",
    track: "minmax(180px,2.2fr)",
  },
  stage: { key: "stage", header: "Stage", track: "minmax(80px,1fr)" },
  cluster: { key: "cluster", header: "Cluster", track: "minmax(80px,1fr)" },
  lifecycle: {
    key: "lifecycle",
    header: "Source to verified",
    track: "minmax(120px,1.3fr)",
  },
  state: { key: "state", header: "State", track: "minmax(170px,1.8fr)" },
  commit: { key: "commit", header: "Commit", track: "84px" },
  changed: { key: "changed", header: "Changed", track: "64px", align: "right" },
  cost: { key: "cost", header: "A month", track: "72px", align: "right" },
  more: { key: "more", header: "Details", track: "32px", align: "right" },
} satisfies Record<string, ColumnSpec>

type TableItem =
  | { kind: "group"; group: ApplicationGroup; open: boolean }
  | {
      kind: "row"
      application: FleetApplicationSummary
      /** Ordinal across every loaded application, for `aria-rowindex`. */
      ordinal: number
    }

export interface ApplicationTableProps extends ApplicationCollectionProps {
  /** Which dimension the rows are grouped under, or `none`. */
  group: GroupDimension
}

export function ApplicationTable(props: ApplicationTableProps) {
  const scrollRef = useRef<HTMLDivElement>(null)
  const rowTargets = useRef(new Map<string, HTMLElement>())
  const [openRow, setOpenRow] = useState<string>()
  const [closedGroups, setClosedGroups] = useState<ReadonlySet<string>>(
    () => new Set(),
  )

  const lifecycleSurface = dataSurface(props.sources, "lifecycle")
  const costSurface = dataSurface(props.sources, "cost")

  const identities = useMemo(
    () =>
      props.applications
        .map((application) => application.identity)
        .filter((identity) => identity !== undefined),
    [props.applications],
  )
  const costs = useApplicationCosts({
    identities,
    enabled: costSurface.present,
  })

  // A column exists only when the control plane can fill it. `NOT_CONFIGURED`
  // removes the column outright rather than filling it with blanks.
  // A surface the server keeps but cannot fill stays visible and greyed; a
  // surface it can fill but has no vector for has nothing to draw.
  const hasLifecycle =
    lifecycleSurface.present &&
    (!lifecycleSurface.numeric ||
      props.applications.some((application) => applicationLifecycle(application)))
  const hasCost = costSurface.present
  const columns = useMemo<ColumnSpec[]>(
    () =>
      [
        COLUMN_SPECS.application,
        COLUMN_SPECS.stage,
        COLUMN_SPECS.cluster,
        hasLifecycle ? COLUMN_SPECS.lifecycle : undefined,
        COLUMN_SPECS.state,
        COLUMN_SPECS.commit,
        COLUMN_SPECS.changed,
        hasCost ? COLUMN_SPECS.cost : undefined,
        COLUMN_SPECS.more,
      ].filter((column) => column !== undefined),
    [hasCost, hasLifecycle],
  )
  const tracks = {
    "--columns": columns.map((column) => column.track).join(" "),
  } as React.CSSProperties

  const groups = useMemo(
    () => groupApplications(props.applications, props.group),
    [props.applications, props.group],
  )
  const items = useMemo(
    () => tableItems(groups, closedGroups, props.group !== "none"),
    [closedGroups, groups, props.group],
  )
  const rowItemIndex = useMemo(() => {
    const index = new Map<number, number>()
    items.forEach((item, position) => {
      if (item.kind === "row") index.set(item.ordinal, position)
    })
    return index
  }, [items])

  // eslint-disable-next-line react-hooks/incompatible-library -- TanStack Virtual's hook API is intentionally used unmemoized.
  const virtualizer = useVirtualizer({
    count: items.length,
    getScrollElement: () => scrollRef.current,
    estimateSize: (index) =>
      items[index]?.kind === "group" ? GROUP_HEIGHT : ROW_HEIGHT,
    overscan: 8,
    getItemKey: (index) => itemKey(items[index], index),
    initialRect: { width: 1120, height: 560 },
    observeElementRect: observeMeasuredElementRect,
    measureElement: (element) => element.getBoundingClientRect().height || ROW_HEIGHT,
  })

  const getTarget = useCallback(
    (key: string) => rowTargets.current.get(key) ?? null,
    [],
  )
  const scrollToIndex = useCallback(
    (ordinal: number) => {
      const position = rowItemIndex.get(ordinal)
      if (position === undefined) return
      virtualizer.scrollToIndex(position, { align: "center" })
    },
    [rowItemIndex, virtualizer],
  )

  useApplicationFocusAdapter({
    presentation: "table",
    applications: props.applications,
    coordinator: props.focusCoordinator,
    getResultsHeadingTarget: props.getResultsHeadingTarget,
    getTarget,
    scrollToIndex,
  })

  const toggleGroup = useCallback((key: string) => {
    setClosedGroups((current) => {
      const next = new Set(current)
      if (next.has(key)) next.delete(key)
      else next.add(key)
      return next
    })
  }, [])

  return (
    <section aria-label="Application inventory" className="min-w-0" style={tracks}>
      <SurfaceNotices lifecycle={lifecycleSurface} cost={costSurface} />

      <div
        ref={scrollRef}
        role="table"
        aria-label="Applications"
        aria-rowcount={Number(props.total) + 1}
        aria-colcount={columns.length}
        className="max-h-[max(24rem,calc(100dvh-19rem))] overflow-auto"
      >
        <div
          role="rowgroup"
          className={cn(
            "sticky top-0 z-10 border-b border-rule-strong bg-background",
            TABLE_FLOOR,
          )}
        >
          <div role="row" aria-rowindex={1} className={cn(ROW_GRID, "h-9")}>
            {columns.map((column, index) => (
              <span
                key={column.key}
                role="columnheader"
                aria-colindex={index + 1}
                className={cn(
                  "text-note font-medium text-muted-foreground",
                  column.align === "right" && "text-right",
                  !ON_A_PHONE.has(column.key) && "max-md:hidden",
                )}
              >
                {column.key === "cost" && isCostEstimate(costs.basis)
                  ? "A month, about"
                  : column.key === "more"
                    ? <span className="sr-only">{column.header}</span>
                    : column.header}
              </span>
            ))}
          </div>
        </div>

        <div
          role="rowgroup"
          className={cn("relative", TABLE_FLOOR)}
          style={{ height: `${virtualizer.getTotalSize()}px` }}
        >
          {virtualizer.getVirtualItems().map((virtualItem) => {
            const item = items[virtualItem.index]
            if (!item) return null
            const key = itemKey(item, virtualItem.index)

            if (item.kind === "group") {
              return (
                <GroupHeaderRow
                  key={key}
                  group={item.group}
                  open={item.open}
                  columnCount={columns.length}
                  onToggle={() => toggleGroup(item.group.key)}
                  start={virtualItem.start}
                  measure={virtualizer.measureElement}
                  index={virtualItem.index}
                />
              )
            }

            const identity = item.application.identity
            return (
              <div
                key={key}
                ref={virtualizer.measureElement}
                data-index={virtualItem.index}
                role="presentation"
                className="absolute top-0 left-0 w-full border-b border-rule"
                style={{ transform: `translateY(${virtualItem.start}px)` }}
              >
                <ApplicationRow
                  rowKey={key}
                  application={item.application}
                  ordinal={item.ordinal}
                  columns={columns}
                  lifecycleSurface={lifecycleSurface}
                  cost={
                    <CostCell
                      cost={identity ? costs.costs.get(identityKey(identity)) : undefined}
                      surface={costSurface}
                    />
                  }
                  now={props.now}
                  open={openRow === key}
                  onToggle={(open) => setOpenRow(open ? key : undefined)}
                  registerTarget={(node) => {
                    if (node) rowTargets.current.set(key, node)
                    else rowTargets.current.delete(key)
                  }}
                  onSelect={props.onSelectApplication}
                  onFocused={props.onFocusedApplication}
                />
              </div>
            )
          })}
        </div>
      </div>
    </section>
  )
}

function GroupHeaderRow({
  group,
  open,
  columnCount,
  onToggle,
  start,
  index,
  measure,
}: {
  group: ApplicationGroup
  open: boolean
  columnCount: number
  onToggle: () => void
  start: number
  index: number
  measure: (node: Element | null) => void
}) {
  return (
    <div
      role="row"
      ref={measure}
      data-index={index}
      className="absolute top-0 left-0 flex h-12 w-full items-end border-b border-rule-strong pb-1.5"
      style={{ transform: `translateY(${start}px)` }}
    >
      <span
        role="columnheader"
        aria-colindex={1}
        aria-colspan={columnCount}
        className="flex w-full min-w-0 items-center gap-2"
      >
        <button
          type="button"
          aria-expanded={open}
          aria-label={`${open ? "Collapse" : "Expand"} ${group.label}`}
          onClick={onToggle}
          className="-ml-1.5 inline-flex size-7 flex-none cursor-pointer items-center justify-center rounded-[4px] text-muted-foreground hover:bg-inset hover:text-foreground pointer-coarse:size-11"
        >
          <ChevronDown
            aria-hidden="true"
            strokeWidth={1.75}
            className={cn("size-4 transition-transform", !open && "-rotate-90")}
          />
        </button>
        <span className="truncate font-cond text-board leading-7 font-semibold">
          {group.label}
        </span>
        <StatusGlyph tone={group.worst} />
        <span className="min-w-0 truncate text-note text-muted-foreground">
          {groupMetaOf(group)}
        </span>
      </span>
    </div>
  )
}

function CostCell({
  cost,
  surface,
}: {
  cost: { state: string; monthlyAmount: number; currency: string; unavailableReason: string } | undefined
  surface: DataSurface
}) {
  if (!surface.numeric || !cost || (cost.state !== "ok" && cost.state !== "stale")) {
    const reason = cost?.unavailableReason || surface.reason || "No figure for this application"
    return (
      <span aria-label={`Cost unavailable: ${reason}`} title={reason} className="text-muted-foreground">
        —
      </span>
    )
  }
  return (
    <span>
      {formatMonthlyCost(cost.monthlyAmount, cost.currency)}
      {cost.state === "stale" ? (
        <span className="ml-1 text-meta text-muted-foreground">stale</span>
      ) : null}
    </span>
  )
}

/**
 * A surface the server keeps but cannot fill says so once, above the table,
 * rather than repeating itself in every row.
 */
function SurfaceNotices({
  lifecycle,
  cost,
}: {
  lifecycle: DataSurface
  cost: DataSurface
}) {
  const notices = [
    lifecycle.present && !lifecycle.numeric
      ? `Source to verified is not available: ${lifecycle.reason || "the delivery projection is not reporting"}`
      : undefined,
    cost.present && !cost.numeric
      ? `Cost is not available: ${cost.reason || "the cost source is not reporting"}`
      : undefined,
  ].filter((notice) => notice !== undefined)

  if (notices.length === 0) return null

  return (
    <p
      role="status"
      aria-live="polite"
      className="border-b border-rule py-2 text-note text-muted-foreground"
    >
      {notices.join(". ")}
    </p>
  )
}

function tableItems(
  groups: readonly ApplicationGroup[],
  closed: ReadonlySet<string>,
  showHeaders: boolean,
): TableItem[] {
  const items: TableItem[] = []
  let ordinal = 0
  for (const group of groups) {
    const open = !closed.has(group.key)
    if (showHeaders) items.push({ kind: "group", group, open })
    group.applications.forEach((application) => {
      if (open || !showHeaders) {
        items.push({
          kind: "row",
          application,
          ordinal,
        })
      }
      ordinal += 1
    })
  }
  return items
}

function itemKey(item: TableItem | undefined, index: number): string {
  if (!item) return `item:${index}`
  return item.kind === "group"
    ? `group:${item.group.key}`
    : applicationKey(item.application, item.ordinal)
}

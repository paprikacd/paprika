"use client"

import { useMemo } from "react"

import { StatusGlyph } from "@/components/ui/status-chip"
import { cn } from "@/lib/utils"

import {
  defaultDriftItemLabel,
  DRIFT_FILTERS,
  DRIFT_QUEUE_LIMIT,
  driftFilterCounts,
  matchesDriftFilter,
  sortDriftQueue,
  type DriftFilter,
  type DriftQueueItem,
} from "./model"

/**
 * Every object of an application, worst first, with a filter over it. It holds
 * no data of its own.
 */
export function DriftQueue({
  items,
  filter,
  onFilterChange,
  selectedKey,
  onSelect,
  selection,
  onToggleSelection,
  className,
}: {
  items: readonly DriftQueueItem[]
  filter: DriftFilter
  onFilterChange: (filter: DriftFilter) => void
  selectedKey?: string
  onSelect: (item: DriftQueueItem) => void
  /** Omit to hide the tick boxes entirely. */
  selection?: ReadonlySet<string>
  onToggleSelection?: (item: DriftQueueItem) => void
  className?: string
}) {
  const counts = useMemo(() => driftFilterCounts(items), [items])
  const ordered = useMemo(() => sortDriftQueue(items), [items])
  const visible = useMemo(
    () => ordered.filter((item) => matchesDriftFilter(item, filter)).slice(0, DRIFT_QUEUE_LIMIT),
    [filter, ordered],
  )
  const matching = counts[filter] ?? 0

  return (
    <div className={cn("min-w-0", className)}>
      <div
        role="group"
        aria-label="Filter the objects"
        className="flex flex-wrap gap-x-4 border-b border-rule-strong pb-1"
      >
        {DRIFT_FILTERS.map((option) => {
          const active = option.id === filter
          return (
            <button
              key={option.id}
              type="button"
              aria-pressed={active}
              onClick={() => onFilterChange(option.id)}
              className={cn(
                "inline-flex min-h-8 cursor-pointer items-center gap-1.5 border-0 bg-transparent p-0 text-note font-medium pointer-coarse:min-h-11",
                "focus-visible:outline-2 focus-visible:outline-ring",
                active
                  ? "text-foreground underline decoration-2 underline-offset-[6px]"
                  : "text-(--text-secondary) hover:text-foreground",
              )}
            >
              {option.label}
              <span className="font-normal tabular-nums">{counts[option.id] ?? 0}</span>
            </button>
          )
        })}
      </div>

      {items.length === 0 ? (
        <p className="py-3 text-label text-(--text-secondary)">
          This application has not published resource sync status yet.
        </p>
      ) : visible.length === 0 ? (
        <p className="py-3 text-label text-(--text-secondary)">
          No objects match this filter.
        </p>
      ) : (
        <ul className="max-h-[60vh] min-w-0 overflow-y-auto [scrollbar-width:thin]">
          {visible.map((item) => (
            <DriftQueueRow
              key={item.key}
              item={item}
              selected={item.key === selectedKey}
              checked={selection?.has(item.key)}
              onToggleSelection={onToggleSelection}
              onSelect={onSelect}
            />
          ))}
        </ul>
      )}

      {matching > visible.length ? (
        <p className="pt-2 text-note text-muted-foreground">
          The first {visible.length} of {matching}. Filter to see the rest.
        </p>
      ) : null}
    </div>
  )
}

function DriftQueueRow({
  item,
  selected,
  checked,
  onToggleSelection,
  onSelect,
}: {
  item: DriftQueueItem
  selected: boolean
  checked?: boolean
  onToggleSelection?: (item: DriftQueueItem) => void
  onSelect: (item: DriftQueueItem) => void
}) {
  return (
    <li
      className={cn(
        "flex min-w-0 items-start gap-1 border-b border-rule last:border-b-0",
        selected && "bg-selected",
      )}
    >
      {onToggleSelection ? (
        <label className="flex h-9 w-6 flex-none cursor-pointer items-center pointer-coarse:size-11 pointer-coarse:justify-center">
          <span className="sr-only">
            Select {item.kind} {item.name} for sync
          </span>
          <input
            type="checkbox"
            checked={checked ?? false}
            onChange={() => onToggleSelection(item)}
            className="size-4 accent-line"
          />
        </label>
      ) : null}
      <button
        type="button"
        onClick={() => onSelect(item)}
        aria-label={defaultDriftItemLabel(item)}
        aria-current={selected ? "true" : undefined}
        className="min-w-0 flex-1 cursor-pointer border-0 bg-transparent py-1.5 text-left hover:bg-inset focus-visible:outline-2 focus-visible:-outline-offset-2 focus-visible:outline-ring"
      >
        <span className="flex min-w-0 items-baseline gap-2">
          <StatusGlyph tone={item.tone} label={item.toneLabel} className="self-center" />
          <span className="min-w-0 truncate font-cond text-[17px] leading-6 font-semibold">
            {item.name}
          </span>
          <span className="flex-none text-note text-muted-foreground">{item.kind}</span>
          {item.fieldCount === undefined ? null : (
            <span
              aria-hidden
              className="ml-auto flex-none pr-1 text-note text-muted-foreground tabular-nums"
            >
              {item.fieldCount}
              {item.fieldsTruncated ? "+" : ""}
            </span>
          )}
        </span>
        <span className="block truncate pl-6 text-note text-muted-foreground">
          {item.reason}
        </span>
      </button>
    </li>
  )
}

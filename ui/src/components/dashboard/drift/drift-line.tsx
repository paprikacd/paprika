"use client"

import { useRef } from "react"

import { useLineEntry } from "@/components/line/line-link"
import { cn } from "@/lib/utils"

import {
  defaultDriftItemLabel,
  differsFromGit,
  sortDriftQueue,
  type DriftQueueItem,
} from "./model"

/** How many objects leave the line on screen; the rest are in the list. */
const ON_THE_LINE = 6

/**
 * Git is the line. Each object that differs leaves it and joins it again, worst
 * first; the ones that match stay on it. One that Git has and the cluster does
 * not is broken into dashes.
 */
export function DriftLine({
  items,
  selectedKey,
  onSelect,
  selection,
  onToggleSelection,
  onShowAll,
}: {
  items: readonly DriftQueueItem[]
  selectedKey?: string
  onSelect: (item: DriftQueueItem) => void
  selection: ReadonlySet<string>
  onToggleSelection: (item: DriftQueueItem) => void
  onShowAll: () => void
}) {
  const entryRef = useRef<HTMLDivElement>(null)
  useLineEntry(entryRef)
  const differing = sortDriftQueue(items.filter(differsFromGit))
  const shown = differing.slice(0, ON_THE_LINE)
  const hidden = differing.length - shown.length
  const rest = items.length - differing.length

  return (
    <section aria-label="Objects that differ from Git" className="relative mt-8 lg:-ml-2">
      <div
        ref={entryRef}
        aria-hidden="true"
        data-line-entry
        className="absolute top-[57.5px] left-0 h-[5px] w-2 bg-line"
      />
      <ul className="grid grid-cols-2 gap-y-3 sm:grid-cols-[repeat(auto-fit,minmax(140px,1fr))]">
        {shown.map((item) => (
          <Siding
            key={item.key}
            item={item}
            selected={item.key === selectedKey}
            checked={selection.has(item.key)}
            onSelect={onSelect}
            onToggleSelection={onToggleSelection}
          />
        ))}
        <li className="relative min-w-0 pt-[84px]">
          <i
            aria-hidden="true"
            className="absolute inset-x-0 top-[57.5px] h-[5px] bg-line"
          />
          <p className="font-cond text-[18px] leading-[22px] font-semibold lg:pl-2">
            {hidden > 0
              ? `${hidden} more ${hidden === 1 ? "differs" : "differ"}`
              : rest > 0
                ? `${rest} ${differing.length > 0 ? "more " : ""}${rest === 1 ? "stays" : "stay"} on it`
                : "None stays on it"}
          </p>
          <p className="text-note leading-[18px] text-muted-foreground lg:pl-2">
            {hidden > 0 && rest > 0 ? `${rest} stay on it, ` : ""}
            of {items.length} {items.length === 1 ? "object" : "objects"}
          </p>
          <button
            type="button"
            onClick={onShowAll}
            className="cursor-pointer border-0 bg-transparent p-0 text-note font-medium text-(--text-link) hover:underline focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring lg:ml-2 pointer-coarse:min-h-11"
          >
            See all of them
          </button>
        </li>
      </ul>
    </section>
  )
}

function Siding({
  item,
  selected,
  checked,
  onSelect,
  onToggleSelection,
}: {
  item: DriftQueueItem
  selected: boolean
  checked: boolean
  onSelect: (item: DriftQueueItem) => void
  onToggleSelection: (item: DriftQueueItem) => void
}) {
  return (
    <li className="min-w-0">
      <button
        type="button"
        aria-label={defaultDriftItemLabel(item)}
        aria-pressed={selected}
        onClick={() => onSelect(item)}
        className="group block w-full min-w-0 cursor-pointer border-0 bg-transparent p-0 text-left focus-visible:outline-2 focus-visible:-outline-offset-2 focus-visible:outline-ring"
      >
        <svg
          viewBox="0 0 160 80"
          preserveAspectRatio="none"
          fill="none"
          aria-hidden="true"
          data-siding={item.syncStatus}
          className="block h-20 w-full overflow-visible"
        >
          <path
            d="M0 60H160"
            strokeWidth="5"
            vectorEffect="non-scaling-stroke"
            className="stroke-line"
          />
          <path
            d="M6 60C34 60 26 22 54 22H106C134 22 126 60 154 60"
            strokeWidth={selected ? 7 : 4}
            strokeDasharray={item.syncStatus === "Missing" ? "8 7" : undefined}
            vectorEffect="non-scaling-stroke"
            className={item.syncStatus === "Pruned" ? "stroke-ahead" : "stroke-live"}
          />
        </svg>
        <span
          title={item.name}
          className={cn(
            "mt-1 block truncate pr-2 font-cond text-[18px] leading-[22px] font-semibold lg:pl-2",
            "group-hover:underline group-hover:decoration-2 group-hover:underline-offset-[3px]",
            selected && "underline decoration-2 underline-offset-[3px]",
          )}
        >
          {item.name}
        </span>
        <span className="block truncate pr-2 text-note leading-[18px] text-muted-foreground lg:pl-2">
          {item.kind}
          {item.syncStatus === "OutOfSync" ? "" : `, ${item.syncStatus.toLowerCase()}`}
        </span>
      </button>
      <label className="mt-0.5 inline-flex cursor-pointer items-center gap-1.5 text-note text-(--text-secondary) lg:pl-2 pointer-coarse:min-h-11">
        <input
          type="checkbox"
          aria-label={`Select ${item.kind} ${item.name} for sync`}
          checked={checked}
          onChange={() => onToggleSelection(item)}
          className="size-3.5 accent-line"
        />
        Put back
      </label>
    </li>
  )
}

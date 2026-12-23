"use client"

import { useEffect, useId, useRef, useState, type KeyboardEvent } from "react"

import { cn } from "@/lib/utils"

/** The `?tab=` value. */
export type ApplicationTab =
  | "overview"
  | "resources"
  | "health"
  | "manifest"
  | "releases"
  | "promotion"
  | "preflight"
  | "pipelines"
  | "journal"
  | "runbook"
  | "casebook"
  | "replay"
  | "artifact"
  | "policy"

interface Group {
  label: string
  tabs: readonly { id: ApplicationTab; label: string }[]
}

/** The page's sections, in the order the arrow keys walk them. */
const GROUPS: readonly Group[] = [
  { label: "", tabs: [{ id: "overview", label: "Overview" }] },
  {
    label: "Runtime",
    tabs: [
      { id: "resources", label: "Resources" },
      { id: "health", label: "Health" },
      { id: "manifest", label: "Manifest" },
    ],
  },
  {
    label: "Delivery",
    tabs: [
      { id: "releases", label: "Releases" },
      { id: "promotion", label: "Promotion" },
      { id: "preflight", label: "Preflight" },
      { id: "pipelines", label: "Pipelines" },
    ],
  },
  {
    label: "Operations",
    tabs: [
      { id: "journal", label: "Journal" },
      { id: "runbook", label: "Runbook" },
      { id: "casebook", label: "Casebook" },
      { id: "replay", label: "Replay" },
    ],
  },
  {
    label: "Supply chain",
    tabs: [
      { id: "artifact", label: "Artifact" },
      { id: "policy", label: "Policy" },
    ],
  },
]

export const APPLICATION_TABS = GROUPS.flatMap((group) => group.tabs)

export function isApplicationTab(value: string | null): value is ApplicationTab {
  return APPLICATION_TABS.some((tab) => tab.id === value)
}

export const APPLICATION_PANEL_ID = "app-tabpanel"
export const applicationTabId = (tab: ApplicationTab) => `app-tab-${tab}`

const TAB =
  "h-10 cursor-pointer text-[15px] leading-5 whitespace-nowrap pointer-coarse:h-11 focus-visible:outline-2 focus-visible:-outline-offset-2 focus-visible:outline-ring"

/**
 * Fourteen sections under five words. The section you are in stands beside its
 * group; the others open from the group's name. The arrow keys walk all of
 * them in order, whether their group is open or not.
 */
export function ApplicationTabs({
  value,
  onValueChange,
  className,
}: {
  value: ApplicationTab
  onValueChange: (value: ApplicationTab) => void
  className?: string
}) {
  const [open, setOpen] = useState<string | null>(null)
  const barRef = useRef<HTMLDivElement>(null)
  const selectedRef = useRef<HTMLButtonElement>(null)
  // The tab that was pressed may leave the page when its group closes, so
  // focus follows the selection to where it now stands.
  const followFocus = useRef(false)

  useEffect(() => {
    if (!followFocus.current) return
    followFocus.current = false
    selectedRef.current?.focus()
  }, [value, open])

  useEffect(() => {
    if (!open) return
    const close = (event: Event) => {
      if (!barRef.current?.contains(event.target as Node)) setOpen(null)
    }
    document.addEventListener("pointerdown", close)
    return () => document.removeEventListener("pointerdown", close)
  }, [open])

  const select = (next: ApplicationTab) => {
    followFocus.current = true
    setOpen(null)
    onValueChange(next)
  }

  const walk = (event: KeyboardEvent) => {
    const last = APPLICATION_TABS.length - 1
    const index = APPLICATION_TABS.findIndex((tab) => tab.id === value)
    const next = {
      ArrowRight: index === last ? 0 : index + 1,
      ArrowLeft: index === 0 ? last : index - 1,
      Home: 0,
      End: last,
    }[event.key]
    if (next === undefined) return
    event.preventDefault()
    select(APPLICATION_TABS[next].id)
  }

  return (
    <div ref={barRef} className={cn("relative flex flex-wrap items-stretch gap-x-[26px]", className)}>
      {GROUPS.map((group) => {
        const current = group.tabs.find((tab) => tab.id === value)
        const inline = current ? (
          <div role="tablist" aria-label={group.label || "Application"}>
            <button
              ref={selectedRef}
              type="button"
              role="tab"
              id={applicationTabId(current.id)}
              aria-selected
              aria-controls={APPLICATION_PANEL_ID}
              onKeyDown={walk}
              className={cn(TAB, group.label ? "font-medium text-(--text-secondary)" : "font-semibold")}
            >
              {current.label}
            </button>
          </div>
        ) : null

        if (!group.label) {
          const only = group.tabs[0]
          return (
            <div key={only.id} className={cn("relative", current && UNDERLINE)}>
              {inline ?? (
                <div role="tablist" aria-label="Application">
                  <button
                    type="button"
                    role="tab"
                    id={applicationTabId(only.id)}
                    aria-selected={false}
                    aria-controls={APPLICATION_PANEL_ID}
                    onClick={() => select(only.id)}
                    className={cn(TAB, "font-medium text-(--text-secondary) hover:text-foreground")}
                  >
                    {only.label}
                  </button>
                </div>
              )}
            </div>
          )
        }
        return (
          <TabGroup
            key={group.label}
            group={group}
            value={value}
            inline={inline}
            open={open === group.label}
            onOpenChange={(next) => setOpen(next ? group.label : null)}
            onSelect={select}
          />
        )
      })}
    </div>
  )
}

const UNDERLINE = "after:absolute after:inset-x-0 after:bottom-1 after:h-[3px] after:bg-line"

function TabGroup({
  group,
  value,
  inline,
  open,
  onOpenChange,
  onSelect,
}: {
  group: Group
  value: ApplicationTab
  /** The selected tab, when it is one of this group's. */
  inline: React.ReactNode
  open: boolean
  onOpenChange: (open: boolean) => void
  onSelect: (tab: ApplicationTab) => void
}) {
  const listId = useId()
  const openerRef = useRef<HTMLButtonElement>(null)
  const listRef = useRef<HTMLDivElement>(null)
  const current = group.tabs.find((tab) => tab.id === value)

  useEffect(() => {
    if (!open) return
    const tabs = listRef.current?.querySelectorAll<HTMLElement>('[role="tab"]')
    const selected = listRef.current?.querySelector<HTMLElement>('[aria-selected="true"]')
    ;(selected ?? tabs?.[0])?.focus()
  }, [open])

  const step = (event: KeyboardEvent<HTMLDivElement>) => {
    if (event.key === "Escape") {
      event.preventDefault()
      onOpenChange(false)
      openerRef.current?.focus()
      return
    }
    const tabs = Array.from(listRef.current?.querySelectorAll<HTMLElement>('[role="tab"]') ?? [])
    const index = tabs.indexOf(document.activeElement as HTMLElement)
    const next = {
      ArrowDown: (index + 1) % tabs.length,
      ArrowUp: (index - 1 + tabs.length) % tabs.length,
      Home: 0,
      End: tabs.length - 1,
    }[event.key]
    if (next === undefined) return
    event.preventDefault()
    tabs[next]?.focus()
  }

  return (
    <div
      className="sm:relative"
      onBlur={(event) => {
        if (open && !event.currentTarget.contains(event.relatedTarget)) onOpenChange(false)
      }}
    >
      <div className={cn("relative flex items-center", current && UNDERLINE)}>
        <button
          ref={openerRef}
          type="button"
          aria-expanded={open}
          aria-controls={open ? listId : undefined}
          aria-label={`${group.label}, ${group.tabs.length} sections`}
          onClick={() => onOpenChange(!open)}
          onKeyDown={(event) => {
            if (event.key !== "ArrowDown") return
            event.preventDefault()
            onOpenChange(true)
          }}
          className={cn(
            TAB,
            current ? "font-semibold" : "font-medium text-(--text-secondary) hover:text-foreground",
          )}
        >
          {group.label}
          {current ? (
            <span className="ml-1.5 font-medium text-muted-foreground">/</span>
          ) : (
            <span className="ml-1.5 font-medium text-muted-foreground tabular-nums">{group.tabs.length}</span>
          )}
        </button>
        {current && open ? (
          <span aria-hidden="true" className="ml-1 text-[15px] font-medium text-(--text-secondary)">
            {current.label}
          </span>
        ) : null}
        {inline && !open ? <div className="ml-1">{inline}</div> : null}
      </div>
      {open ? (
        <div
          ref={listRef}
          id={listId}
          role="tablist"
          aria-label={group.label}
          aria-orientation="vertical"
          onKeyDown={step}
          className="absolute top-full left-0 z-40 min-w-[220px] rounded-[6px] border border-rule bg-popover p-2 shadow-popover max-sm:right-0 sm:-left-2.5"
        >
          {group.tabs.map((tab) => (
            <button
              key={tab.id}
              type="button"
              role="tab"
              id={applicationTabId(tab.id)}
              aria-selected={tab.id === value}
              aria-controls={APPLICATION_PANEL_ID}
              tabIndex={-1}
              onClick={() => onSelect(tab.id)}
              className={cn(
                "flex min-h-[34px] w-full cursor-pointer items-center rounded-[4px] px-2.5 py-1.5 text-left hover:bg-inset pointer-coarse:min-h-11",
                "focus-visible:bg-inset focus-visible:outline-none",
                tab.id === value && "font-semibold",
              )}
            >
              {tab.label}
            </button>
          ))}
        </div>
      ) : null}
    </div>
  )
}

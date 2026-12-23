"use client"

import {
  useEffect,
  useRef,
  useState,
  type KeyboardEvent,
  type ReactNode,
} from "react"

import { cn } from "@/lib/utils"

export interface MorphTab<T extends string> {
  id: T
  label: string
}

export type MorphTabDirection = "left" | "right"

/**
 * The console's tabs.
 *
 * The tab bar is a real tablist: roving tabindex, selection follows focus for
 * arrow/Home/End, and the panel relationship is wired by the caller's IDs. The
 * moving underline is the authored moment — a measured transform, not a
 * per-tab border that snaps. Panels opt into the directional reveal with
 * `MorphTabPanel`.
 */
export function MorphTabList<T extends string>({
  tabs,
  value,
  onValueChange,
  label,
  idPrefix,
  panelId,
  className,
}: {
  tabs: readonly MorphTab<T>[]
  value: T
  onValueChange: (value: T) => void
  label: string
  idPrefix: string
  panelId: string
  className?: string
}) {
  const listRef = useRef<HTMLDivElement>(null)
  const tabRefs = useRef<Array<HTMLButtonElement | null>>([])
  const activeIndex = Math.max(
    0,
    tabs.findIndex((tab) => tab.id === value)
  )
  const [indicator, setIndicator] = useState({
    left: 0,
    width: 0,
    ready: false,
  })

  const tabKey = tabs.map((t) => `${t.id}:${t.label}`).join("|")
  const activeIndexRef = useRef(activeIndex)

  useEffect(() => {
    activeIndexRef.current = activeIndex
    const active = tabRefs.current[activeIndex]
    if (!active) return
    const nextLeft = active.offsetLeft
    const nextWidth = active.offsetWidth
    setIndicator((prev) =>
      prev.ready && prev.left === nextLeft && prev.width === nextWidth
        ? prev
        : { left: nextLeft, width: nextWidth, ready: true },
    )
  }, [activeIndex, tabKey])

  useEffect(() => {
    const measure = () => {
      const active = tabRefs.current[activeIndexRef.current]
      if (!active) return
      const nextLeft = active.offsetLeft
      const nextWidth = active.offsetWidth
      setIndicator((prev) =>
        prev.ready && prev.left === nextLeft && prev.width === nextWidth
          ? prev
          : { left: nextLeft, width: nextWidth, ready: true },
      )
    }
    const list = listRef.current
    if (!list || typeof ResizeObserver === "undefined") {
      window.addEventListener("resize", measure)
      return () => window.removeEventListener("resize", measure)
    }
    const observer = new ResizeObserver(measure)
    observer.observe(list)
    return () => observer.disconnect()
  }, [])

  const activate = (index: number) => {
    const next = tabs[index]
    if (!next) return
    onValueChange(next.id)
    tabRefs.current[index]?.focus()
  }

  const handleKeyDown = (
    event: KeyboardEvent<HTMLButtonElement>,
    index: number
  ) => {
    let nextIndex: number | null = null
    switch (event.key) {
      case "ArrowRight":
        nextIndex = (index + 1) % tabs.length
        break
      case "ArrowLeft":
        nextIndex = (index - 1 + tabs.length) % tabs.length
        break
      case "Home":
        nextIndex = 0
        break
      case "End":
        nextIndex = tabs.length - 1
        break
      default:
        return
    }
    event.preventDefault()
    activate(nextIndex)
  }

  return (
    <div
      ref={listRef}
      role="tablist"
      aria-label={label}
      aria-orientation="horizontal"
      data-slot="morph-tablist"
      className={cn(
        "relative flex min-w-0 items-stretch gap-[26px] overflow-x-auto [scrollbar-width:none]",
        className
      )}
    >
      {tabs.map((tab, index) => {
        const selected = index === activeIndex
        return (
          <button
            key={tab.id}
            ref={(element) => {
              tabRefs.current[index] = element
            }}
            type="button"
            role="tab"
            id={`${idPrefix}-${tab.id}`}
            aria-selected={selected}
            aria-controls={panelId}
            tabIndex={selected ? 0 : -1}
            onClick={() => onValueChange(tab.id)}
            onKeyDown={(event) => handleKeyDown(event, index)}
            className={cn(
              "relative z-10 h-10 shrink-0 cursor-pointer border-0 bg-transparent px-0 text-[15px] leading-5 whitespace-nowrap pointer-coarse:h-11",
              "focus-visible:outline-2 focus-visible:-outline-offset-2 focus-visible:outline-ring",
              selected
                ? "font-semibold text-foreground"
                : "font-medium text-(--text-secondary) hover:text-foreground"
            )}
          >
            {tab.label}
          </button>
        )
      })}
      <span
        aria-hidden="true"
        className="pointer-events-none absolute bottom-1 left-0 h-[3px] bg-line transition-[transform,width] duration-200 ease-out motion-reduce:transition-none"
        style={{
          transform: `translateX(${indicator.left}px)`,
          width: indicator.width,
          opacity: indicator.ready ? 1 : 0,
        }}
      />
    </div>
  )
}

/**
 * The tabpanel half of MorphTabs. The caller keys this by the active tab so a
 * direction change restarts the 180ms reveal. `prefers-reduced-motion` is
 * handled in `globals.css`; the state is never hidden by the transition.
 */
export function MorphTabPanel({
  id,
  labelledBy,
  direction,
  className,
  children,
}: {
  id: string
  labelledBy: string
  direction: MorphTabDirection
  className?: string
  children: ReactNode
}) {
  return (
    <div
      id={id}
      role="tabpanel"
      aria-labelledby={labelledBy}
      tabIndex={0}
      data-direction={direction}
      data-slot="morph-tabpanel"
      className={cn("morph-tab-panel outline-none", className)}
    >
      {children}
    </div>
  )
}

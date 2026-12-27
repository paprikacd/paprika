"use client"

import {
  createContext,
  useCallback,
  useContext,
  useEffect,
  useMemo,
  useRef,
  type ReactNode,
  type RefObject,
} from "react"

import { cn } from "@/lib/utils"

/** Where the link's drawing starts, from the left edge of the window. */
const LEFT = 192
const WIDTH = 72
/** The track's x inside the drawing, and the radius of its bends. */
const TRACK_X = 40
/** Clear of the stop's halo. */
const START_X = 22
const BEND = 14

type Register = (element: HTMLElement) => () => void

const LineContext = createContext<Register>(() => () => {})

/**
 * The menu is a line. It leaves the stop you are at, bends into the page and
 * becomes the page's main drawing. This draws the piece in between: from the
 * active stop to the first line the page puts on screen.
 *
 * Both ends move (the menu opens, the page scrolls), so the path is measured
 * and written straight to the DOM instead of going through a render.
 */
export function LineProvider({ children }: { children: ReactNode }) {
  const pathRef = useRef<SVGPathElement>(null)
  const entries = useRef<Set<HTMLElement>>(new Set())
  const frame = useRef<number | undefined>(undefined)
  const observer = useRef<ResizeObserver | null>(null)

  const draw = useCallback(() => {
    frame.current = undefined
    const path = pathRef.current
    if (!path) return
    const stop = document.querySelector<HTMLElement>("[data-line-stop]")
    const entry = Array.from(entries.current).sort((a, b) =>
      a.compareDocumentPosition(b) & Node.DOCUMENT_POSITION_FOLLOWING ? -1 : 1,
    )[0]
    path.setAttribute("d", stop && entry ? linkPath(middle(stop), middle(entry)) : "")
  }, [])

  const schedule = useCallback(() => {
    if (frame.current !== undefined) return
    frame.current = window.requestAnimationFrame(draw)
  }, [draw])

  useEffect(() => {
    window.addEventListener("resize", schedule)
    // Captured, because the menu scrolls on its own when it is taller than the window.
    window.addEventListener("scroll", schedule, { capture: true, passive: true })
    if (typeof ResizeObserver !== "undefined") {
      observer.current = new ResizeObserver(schedule)
      const main = document.getElementById("dashboard-main")
      if (main) observer.current.observe(main)
      for (const entry of entries.current) observer.current.observe(entry)
    }
    // What is above the entry can grow without the entry or the page changing size: a sentence that arrives with the
    // data, a row of filters. The entry then only moves, which no size observer reports.
    const content = new MutationObserver(schedule)
    const page = document.getElementById("dashboard-main")
    if (page) content.observe(page, { childList: true, characterData: true, subtree: true })
    schedule()
    return () => {
      window.removeEventListener("resize", schedule)
      window.removeEventListener("scroll", schedule, { capture: true })
      observer.current?.disconnect()
      content.disconnect()
      if (frame.current !== undefined) window.cancelAnimationFrame(frame.current)
      frame.current = undefined
    }
  }, [schedule])

  const register = useCallback<Register>(
    (element) => {
      entries.current.add(element)
      observer.current?.observe(element)
      schedule()
      return () => {
        entries.current.delete(element)
        observer.current?.unobserve(element)
        schedule()
      }
    },
    [schedule],
  )

  // The menu opens and closes its smaller stops when the page changes, and
  // every page brings its own entry, so registering is enough to redraw.
  const value = useMemo(() => register, [register])

  return (
    <LineContext.Provider value={value}>
      <svg
        data-line-link
        aria-hidden="true"
        className="pointer-events-none fixed top-0 z-20 hidden h-dvh overflow-visible lg:block"
        style={{ left: LEFT, width: WIDTH }}
      >
        <path ref={pathRef} fill="none" className="stroke-line" strokeWidth={5} />
      </svg>
      {children}
    </LineContext.Provider>
  )
}

function middle(element: HTMLElement): number {
  const box = element.getBoundingClientRect()
  return box.top + box.height / 2
}

/** From the menu's stop to the page, with one bend each way. */
export function linkPath(from: number, to: number): string {
  if (Math.abs(from - to) < 2) return `M${START_X} ${from}H${WIDTH}`
  const direction = to > from ? 1 : -1
  const bend = Math.min(BEND, Math.abs(to - from) / 2)
  return [
    `M${START_X} ${from}H${TRACK_X - bend}`,
    `Q${TRACK_X} ${from} ${TRACK_X} ${from + direction * bend}`,
    `V${to - direction * bend}`,
    `Q${TRACK_X} ${to} ${TRACK_X + bend} ${to}`,
    `H${WIDTH}`,
  ].join("")
}

/** Registers an element the line arrives at, for a page drawn by a package that takes the call from its host. */
export function useLineRegistration(): Register {
  return useContext(LineContext)
}

/**
 * Marks the element the line arrives at. Put it on a piece of track whose
 * vertical middle is the line and whose left edge starts the page's drawing.
 */
export function useLineEntry(ref: RefObject<HTMLElement | null>) {
  const register = useContext(LineContext)
  useEffect(() => {
    if (!ref.current) return
    return register(ref.current)
  }, [ref, register])
}

/**
 * The track as a rule across the page: the line arrives and a list, or the
 * rest of the page, hangs from it. It reaches 8px into the margin so that it
 * meets the link from the menu.
 */
export function LineRule({ className }: { className?: string }) {
  const ref = useRef<HTMLDivElement>(null)
  useLineEntry(ref)
  return (
    <div
      ref={ref}
      aria-hidden="true"
      data-line-entry
      className={cn("h-[5px] flex-none bg-line lg:-ml-2", className)}
    />
  )
}

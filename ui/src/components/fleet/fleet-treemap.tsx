"use client"

import {
  useCallback,
  useEffect,
  useMemo,
  useRef,
  useState,
  type FocusEvent,
  type KeyboardEvent,
  type PointerEvent,
} from "react"

import {
  hitTestTreemap,
  layoutTreemap,
  resolveTreemapMotion,
  type TreemapRectangle,
} from "@/components/fleet/treemap-layout"
import {
  navigateTreemapSelection,
  retainTreemapSelection,
  type TreemapNavigationKey,
} from "@/components/fleet/treemap-navigation"
import type {
  FleetHealthStatus,
  FleetMapResult,
} from "@/lib/fleet-client"
import type { FleetSize, NamespacedKey } from "@/lib/fleet-query"
import { readCanvasPalette, useThemeName, type CanvasPalette } from "@/lib/canvas-palette"
import type { StatusTone } from "@/lib/status-tone"

const DEFAULT_VIEWPORT = { width: 960, height: 520 }
const NAVIGATION_KEYS = new Set<TreemapNavigationKey>([
  "ArrowLeft",
  "ArrowRight",
  "ArrowUp",
  "ArrowDown",
  "Home",
  "End",
])

const HEALTH_MARK: Record<FleetHealthStatus, { tone: StatusTone; glyph: string; label: string }> = {
  healthy: { tone: "healthy", glyph: "✓", label: "Healthy" },
  progressing: { tone: "progressing", glyph: "↻", label: "Progressing" },
  degraded: { tone: "degraded", glyph: "!", label: "Degraded" },
  failed: { tone: "failed", glyph: "×", label: "Failed" },
  unknown: { tone: "unknown", glyph: "?", label: "Unknown" },
  missing: { tone: "missing", glyph: "∅", label: "Missing" },
  unspecified: { tone: "unknown", glyph: "·", label: "Not reported" },
}

export interface FleetTreemapProps {
  result: FleetMapResult
  zoom: string
  /** What a tile's area stands for. */
  size?: FleetSize
  selected?: NamespacedKey | null
  onZoomChange: (zoom: string) => void
  onSelectApplication: (identity: NamespacedKey) => void
  onFocusedApplication: (identity: NamespacedKey | null) => void
  registerTarget?: (identity: NamespacedKey, target: HTMLElement | null) => void
}

export function FleetTreemap({
  result,
  zoom,
  size = "resource_count",
  selected,
  onZoomChange,
  onSelectApplication,
  onFocusedApplication,
  registerTarget,
}: FleetTreemapProps) {
  const controllerRef = useRef<HTMLDivElement>(null)
  const canvasRef = useRef<HTMLCanvasElement>(null)
  const [viewport, setViewport] = useState(DEFAULT_VIEWPORT)
  const [activeStableId, setActiveStableId] = useState<string | null>(null)
  const [tooltip, setTooltip] = useState<{
    rectangle: TreemapRectangle
    x: number
    y: number
  } | null>(null)
  const reducedMotion = usePrefersReducedMotion()
  const motion = resolveTreemapMotion(reducedMotion)
  const theme = useThemeName()
  const layout = useMemo(
    () =>
      layoutTreemap(
        result.roots,
        {
          ...viewport,
          devicePixelRatio:
            typeof window === "undefined" ? 1 : window.devicePixelRatio,
        },
        { zoom },
      ),
    [result.roots, viewport, zoom],
  )
  const selectedStableId = useMemo(
    () => findApplicationStableId(layout.rectangles, selected),
    [layout.rectangles, selected],
  )
  const retainedActive = retainTreemapSelection(activeStableId, layout.rectangles)
  const effectiveActiveId =
    retainedActive ??
    selectedStableId ??
    layout.rectangles.find((rectangle) => rectangle.selectable)?.stableId ??
    null
  const activeRectangle =
    layout.rectangles.find(
      (rectangle) => rectangle.stableId === effectiveActiveId,
    ) ?? null

  useEffect(() => {
    const controller = controllerRef.current
    if (!controller) return

    let frame = 0
    const measure = () => {
      const bounds = controller.getBoundingClientRect()
      if (bounds.width <= 0 || bounds.height <= 0) return
      setViewport((current) =>
        current.width === bounds.width && current.height === bounds.height
          ? current
          : { width: bounds.width, height: bounds.height },
      )
    }
    const observer =
      typeof ResizeObserver === "undefined"
        ? null
        : new ResizeObserver(measure)
    observer?.observe(controller)
    frame = window.requestAnimationFrame(measure)
    window.addEventListener("resize", measure)
    return () => {
      observer?.disconnect()
      window.cancelAnimationFrame(frame)
      window.removeEventListener("resize", measure)
    }
  }, [])

  useEffect(() => {
    const canvas = canvasRef.current
    const context = canvas?.getContext("2d")
    if (!canvas || !context) return

    canvas.width = layout.canvas.pixelWidth
    canvas.height = layout.canvas.pixelHeight
    canvas.style.width = `${layout.canvas.cssWidth}px`
    canvas.style.height = `${layout.canvas.cssHeight}px`
    context.setTransform(layout.canvas.scaleX, 0, 0, layout.canvas.scaleY, 0, 0)
    drawTreemap(
      context,
      layout.rectangles,
      effectiveActiveId,
      layout.canvas.cssWidth,
      layout.canvas.cssHeight,
      readCanvasPalette(canvas),
    )
    // `theme` is not read here: it says when the tokens the palette reads changed.
  }, [effectiveActiveId, layout, theme])

  useEffect(() => {
    if (!registerTarget) return
    const target = controllerRef.current
    const identities = layout.rectangles
      .map((rectangle) => rectangle.node.application)
      .filter((identity): identity is NamespacedKey => Boolean(identity))
    identities.forEach((identity) => registerTarget(identity, target))
    return () => identities.forEach((identity) => registerTarget(identity, null))
  }, [layout.rectangles, registerTarget])

  const selectRectangle = useCallback(
    (rectangle: TreemapRectangle | null) => {
      const identity = rectangle?.node.application
      if (!rectangle || !identity) return
      setActiveStableId(rectangle.stableId)
      onSelectApplication(identity)
      onFocusedApplication(identity)
    },
    [onFocusedApplication, onSelectApplication],
  )

  const hitFromPointer = useCallback(
    (event: { clientX: number; clientY: number }): TreemapRectangle | null => {
      const bounds = controllerRef.current?.getBoundingClientRect()
      if (!bounds) return null
      return hitTestTreemap(
        layout.rectangles,
        event.clientX - bounds.left,
        event.clientY - bounds.top,
      )
    },
    [layout.rectangles],
  )

  const handlePointerMove = useCallback(
    (event: PointerEvent<HTMLDivElement>) => {
      const rectangle = hitFromPointer(event)
      if (!rectangle) {
        setTooltip(null)
        return
      }
      const bounds = controllerRef.current?.getBoundingClientRect()
      setTooltip({
        rectangle,
        x: event.clientX - (bounds?.left ?? 0),
        y: event.clientY - (bounds?.top ?? 0),
      })
    },
    [hitFromPointer],
  )

  const handleKeyDown = useCallback(
    (event: KeyboardEvent<HTMLDivElement>) => {
      if (NAVIGATION_KEYS.has(event.key as TreemapNavigationKey)) {
        event.preventDefault()
        const nextStableId = navigateTreemapSelection(
          layout.rectangles,
          effectiveActiveId,
          event.key as TreemapNavigationKey,
        )
        const next =
          layout.rectangles.find(
            (rectangle) => rectangle.stableId === nextStableId,
          ) ?? null
        // Arrows move focus; only click/Enter/Space activates navigation.
        if (next) setActiveStableId(next.stableId)
        onFocusedApplication(next?.node.application ?? null)
        return
      }
      if (event.key === "Enter" || event.key === " ") {
        event.preventDefault()
        selectRectangle(activeRectangle)
        return
      }
      if (event.key === "Escape" && zoom) {
        event.preventDefault()
        onZoomChange("")
      }
    },
    [activeRectangle, effectiveActiveId, layout.rectangles, onFocusedApplication, onZoomChange, selectRectangle, zoom],
  )

  const handleFocus = useCallback(() => {
    onFocusedApplication(activeRectangle?.node.application ?? null)
  }, [activeRectangle, onFocusedApplication])

  const handleBlur = useCallback(
    (event: FocusEvent<HTMLDivElement>) => {
      if (!event.currentTarget.contains(event.relatedTarget)) {
        onFocusedApplication(null)
      }
    },
    [onFocusedApplication],
  )

  const activeDetail = activeRectangle
    ? describeRectangle(activeRectangle)
    : "No application is selected."

  return (
    <section
      role="region"
      aria-label="Fleet map"
      className="pt-3"
    >
      <p className="flex flex-wrap justify-between gap-x-4 text-note text-muted-foreground">
        <span>
          {size === "request_rate"
            ? "The bigger a tile, the more requests it takes."
            : "The bigger a tile, the more resources it has."}
        </span>
        <span className="tabular-nums">
          {result.total.toLocaleString()} applications, index{" "}
          {result.indexGeneration.toString()}
        </span>
      </p>

      {layout.scope.breadcrumbs.length > 0 ? (
        <p className="mt-2 text-(--text-secondary)">
          Inside {layout.scope.breadcrumbs.map((node) => node.label).join(", ")}.{" "}
          <button
            type="button"
            tabIndex={-1}
            onClick={() => onZoomChange("")}
            className="cursor-pointer font-medium text-(--text-link) hover:underline"
          >
            Show the whole fleet
          </button>{" "}
          (Escape)
        </p>
      ) : null}

      <div
        ref={controllerRef}
        role="application"
        aria-label="Fleet treemap"
        aria-describedby="fleet-treemap-instructions fleet-treemap-selection"
        tabIndex={0}
        data-motion={motion.animate ? "enabled" : "reduced"}
        onKeyDown={handleKeyDown}
        onFocus={handleFocus}
        onBlur={handleBlur}
        onPointerMove={handlePointerMove}
        onPointerLeave={() => setTooltip(null)}
        onClick={(event) => selectRectangle(hitFromPointer(event))}
        onDoubleClick={(event) => {
          const rectangle = hitFromPointer(event)
          if (rectangle?.node.kind === "group") {
            onZoomChange(rectangle.stableId)
          }
        }}
        className="relative mt-2.5 h-[clamp(28rem,60vh,44rem)] min-h-[28rem] w-full cursor-pointer overflow-hidden outline-none focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring"
      >
        <canvas ref={canvasRef} aria-hidden="true" className="block" />
        {tooltip ? (
          <div
            role="tooltip"
            className="pointer-events-none absolute z-10 max-w-64 rounded-[4px] border border-rule bg-popover px-3 py-2 text-note text-popover-foreground shadow-popover"
            style={{
              left: Math.min(tooltip.x + 12, Math.max(8, viewport.width - 240)),
              top: Math.min(tooltip.y + 12, Math.max(8, viewport.height - 72)),
            }}
          >
            {describeRectangle(tooltip.rectangle)}
          </div>
        ) : null}
      </div>

      <div className="mt-3 mb-3 flex flex-col gap-x-6 gap-y-1 sm:flex-row sm:justify-between">
        <p
          id="fleet-treemap-selection"
          role="status"
          aria-label="Treemap selection"
          aria-live="polite"
          aria-atomic="true"
          className="text-foreground"
        >
          {activeDetail}
        </p>
        <p
          id="fleet-treemap-instructions"
          className="text-note text-muted-foreground"
        >
          Arrows, Home and End move between tiles. Click or press Enter to open the application; double click a group to look inside it.
        </p>
      </div>
    </section>
  )
}

function drawTreemap(
  context: CanvasRenderingContext2D,
  rectangles: readonly TreemapRectangle[],
  activeStableId: string | null,
  width: number,
  height: number,
  palette: CanvasPalette,
) {
  context.clearRect(0, 0, width, height)
  for (const rectangle of rectangles) {
    if (rectangle.width <= 0 || rectangle.height <= 0) continue
    const health = dominantHealth(rectangle)
    const mark = HEALTH_MARK[health]
    const colours = palette.tones[mark.tone]
    const isGroup = rectangle.node.kind === "group"
    const inset = isGroup ? 0.5 : 1
    context.fillStyle = isGroup ? palette.inset : colours.fill
    context.strokeStyle = activeStableId === rectangle.stableId ? palette.selected : isGroup ? palette.rule : colours.line
    context.lineWidth = activeStableId === rectangle.stableId ? 2.5 : 1
    context.fillRect(
      rectangle.x + inset,
      rectangle.y + inset,
      Math.max(0, rectangle.width - inset * 2),
      Math.max(0, rectangle.height - inset * 2),
    )
    context.strokeRect(
      rectangle.x + inset,
      rectangle.y + inset,
      Math.max(0, rectangle.width - inset * 2),
      Math.max(0, rectangle.height - inset * 2),
    )

    const labelY = rectangle.y + (isGroup ? 14 : 18)
    const showLabel = isGroup ? rectangle.width >= 52 : rectangle.width >= 76
    if (showLabel && rectangle.height >= 18) {
      context.save()
      context.beginPath()
      context.rect(rectangle.x + 2, rectangle.y + 2, Math.max(0, rectangle.width - 4), Math.max(0, rectangle.height - 4))
      context.clip()
      context.fillStyle = palette.ink
      context.font = isGroup
        ? `600 12px ${palette.sans}`
        : `600 13px ${palette.sans}`
      context.textBaseline = "alphabetic"
      const labelWidth = Math.max(0, rectangle.width - 16)
      const label = isGroup
        ? rectangle.node.label
        : `${mark.glyph} ${rectangle.node.label}`
      context.fillText(
        fitCanvasText(context, label, labelWidth),
        rectangle.x + 8,
        labelY,
      )
      if (!isGroup && rectangle.width >= 110 && rectangle.height >= 38) {
        context.fillStyle = palette.muted
        context.font = `12px ${palette.sans}`
        const targetLabel = `${mark.label}, ${rectangle.node.targetCount.toString()} target${rectangle.node.targetCount === BigInt(1) ? "" : "s"}`
        context.fillText(
          fitCanvasText(context, targetLabel, labelWidth),
          rectangle.x + 8,
          labelY + 16,
        )
      }
      context.restore()
    }
  }
}

/**
 * Canvas has no `text-overflow`. Measure, then trim at the last whole
 * character that still fits with an ellipsis so a long application name ends
 * visibly instead of being sliced by the tile border.
 */
export function fitCanvasText(
  context: Pick<CanvasRenderingContext2D, "measureText">,
  text: string,
  maxWidth: number,
): string {
  if (maxWidth <= 0) return ""
  if (context.measureText(text).width <= maxWidth) return text
  const ellipsis = "…"
  let left = 0
  let right = text.length
  while (left < right) {
    const middle = Math.ceil((left + right) / 2)
    const candidate = `${text.slice(0, middle)}${ellipsis}`
    if (context.measureText(candidate).width <= maxWidth) left = middle
    else right = middle - 1
  }
  return left > 0 ? `${text.slice(0, left)}${ellipsis}` : ellipsis
}

function dominantHealth(rectangle: TreemapRectangle): FleetHealthStatus {
  const priority: readonly FleetHealthStatus[] = [
    "failed",
    "degraded",
    "missing",
    "progressing",
    "unknown",
    "healthy",
    "unspecified",
  ]
  return (
    priority.find((health) =>
      rectangle.node.health.some(
        (bucket) => bucket.health === health && bucket.count > BigInt(0),
      ),
    ) ?? "unspecified"
  )
}

function describeRectangle(rectangle: TreemapRectangle): string {
  const health = HEALTH_MARK[dominantHealth(rectangle)].label
  const applications = rectangle.node.applicationCount
  const targets = rectangle.node.targetCount
  return `${rectangle.node.label}. ${health}. ${applications.toString()} application${applications === BigInt(1) ? "" : "s"}, ${targets.toString()} target${targets === BigInt(1) ? "" : "s"}.`
}

function findApplicationStableId(
  rectangles: readonly TreemapRectangle[],
  selected: NamespacedKey | null | undefined,
): string | null {
  if (!selected) return null
  return (
    rectangles.find(
      (rectangle) =>
        rectangle.node.application?.namespace === selected.namespace &&
        rectangle.node.application.name === selected.name,
    )?.stableId ?? null
  )
}

function usePrefersReducedMotion(): boolean {
  const [reduced, setReduced] = useState(() =>
    typeof window === "undefined"
      ? true
      : window.matchMedia("(prefers-reduced-motion: reduce)").matches,
  )

  useEffect(() => {
    const query = window.matchMedia("(prefers-reduced-motion: reduce)")
    const update = () => setReduced(query.matches)
    query.addEventListener("change", update)
    return () => query.removeEventListener("change", update)
  }, [])

  return reduced
}

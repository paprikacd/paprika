"use client"

import { useVirtualizer } from "@tanstack/react-virtual"
import Link from "next/link"
import { useCallback, useRef } from "react"

import {
  applicationKey,
  identityKey,
  observeMeasuredElementRect,
  releaseFocusOwnership,
  useApplicationFocusAdapter,
  type ApplicationCollectionProps,
} from "@/components/fleet/application-collection"
import {
  attentionDetailOf,
  attentionReasonOf,
  healthLabelOf,
  healthToneOf,
  projectLabelOf,
  targetLabelOf,
} from "@/components/fleet/fleet-rows"
import { applicationHref } from "@/components/overview/overview-links"
import { StatusGlyph } from "@/components/ui/status-chip"
import { cn } from "@/lib/utils"

const ROW_HEIGHT = 52
/** A phone shows what it is and why; the rest is on the application's page. */
const GRID =
  "grid items-center gap-x-4 grid-cols-[24px_16px_minmax(0,1fr)] md:grid-cols-[24px_16px_minmax(0,1.2fr)_minmax(0,1.6fr)_minmax(0,1fr)_minmax(0,0.8fr)]"

/**
 * The queue is the flat, worst-first reading of the same rows. The order is
 * the server's — `sort=impact` — so paging never re-ranks under the operator,
 * and the rank number is the position in that authoritative order.
 */
export function AttentionQueue(props: ApplicationCollectionProps) {
  const scrollRef = useRef<HTMLDivElement>(null)
  const rowTargets = useRef(new Map<string, HTMLElement>())
  // eslint-disable-next-line react-hooks/incompatible-library -- TanStack Virtual's hook API is intentionally used unmemoized.
  const virtualizer = useVirtualizer({
    count: props.applications.length,
    getScrollElement: () => scrollRef.current,
    estimateSize: () => ROW_HEIGHT,
    overscan: 8,
    getItemKey: (index) => applicationKey(props.applications[index], index),
    initialRect: { width: 1120, height: 560 },
    observeElementRect: observeMeasuredElementRect,
    measureElement: (element) => element.getBoundingClientRect().height || ROW_HEIGHT,
  })

  const getTarget = useCallback(
    (key: string) => rowTargets.current.get(key) ?? null,
    [],
  )
  const scrollToIndex = useCallback(
    (index: number) => virtualizer.scrollToIndex(index, { align: "center" }),
    [virtualizer],
  )

  useApplicationFocusAdapter({
    presentation: "queue",
    applications: props.applications,
    coordinator: props.focusCoordinator,
    getResultsHeadingTarget: props.getResultsHeadingTarget,
    getTarget,
    scrollToIndex,
  })

  return (
    <section aria-label="Attention queue" className="min-w-0">
      <div
        ref={scrollRef}
        role="table"
        aria-label="Attention queue"
        aria-rowcount={Number(props.total) + 1}
        aria-colcount={6}
        className="max-h-[max(24rem,calc(100dvh-19rem))] overflow-auto"
      >
        <div
          role="rowgroup"
          className="sticky top-0 z-10 border-b border-rule-strong bg-background"
        >
          <div
            role="row"
            aria-rowindex={1}
            className={cn(GRID, "h-9 text-note font-medium text-muted-foreground")}
          >
            <span role="columnheader" aria-colindex={1}>
              <span className="sr-only">Place</span>
            </span>
            <span role="columnheader" aria-colindex={2}>
              <span className="sr-only">Health</span>
            </span>
            <span role="columnheader" aria-colindex={3}>Application</span>
            <span role="columnheader" aria-colindex={4} className="max-md:hidden">Why</span>
            <span role="columnheader" aria-colindex={5} className="max-md:hidden">Where</span>
            <span role="columnheader" aria-colindex={6} className="max-md:hidden">Project</span>
          </div>
        </div>

        <div
          role="rowgroup"
          className="relative"
          style={{ height: `${virtualizer.getTotalSize()}px` }}
        >
          {virtualizer.getVirtualItems().map((virtualItem) => {
            const application = props.applications[virtualItem.index]
            if (!application) return null
            const identity = application.identity
            const key = applicationKey(application, virtualItem.index)
            const tone = healthToneOf(application.health)
            const reason = (
              <>
                {attentionReasonOf(application)}
                {application.attentionDetail ? `. ${application.attentionDetail}` : ""}
              </>
            )

            return (
              <div
                key={key}
                ref={(node) => {
                  if (node) {
                    rowTargets.current.set(key, node)
                    virtualizer.measureElement(node)
                  } else {
                    rowTargets.current.delete(key)
                  }
                }}
                data-index={virtualItem.index}
                data-row-key={key}
                role="row"
                aria-rowindex={virtualItem.index + 2}
                aria-label={
                  identity ? identityKey(identity) : `Queue row ${virtualItem.index + 1}`
                }
                tabIndex={identity ? 0 : -1}
                onFocus={() => identity && props.onFocusedApplication(identity)}
                onBlur={(event) =>
                  releaseFocusOwnership(
                    event.currentTarget,
                    event.relatedTarget,
                    props.onFocusedApplication,
                  )
                }
                onClick={() => identity && props.onSelectApplication(identity)}
                onKeyDown={(event) => {
                  if (!identity || (event.key !== "Enter" && event.key !== " ")) return
                  event.preventDefault()
                  props.onSelectApplication(identity)
                }}
                className={cn(
                  GRID,
                  "absolute top-0 left-0 h-13 w-full cursor-pointer border-b border-rule hover:bg-inset focus-visible:outline-2 focus-visible:-outline-offset-2 focus-visible:outline-ring",
                )}
                style={{ transform: `translateY(${virtualItem.start}px)` }}
              >
                <span
                  role="cell"
                  aria-colindex={1}
                  className="text-note text-muted-foreground tabular-nums"
                >
                  {virtualItem.index + 1}
                </span>
                <span role="cell" aria-colindex={2}>
                  <StatusGlyph tone={tone} label={healthLabelOf(application.health)} />
                </span>
                <span role="cell" aria-colindex={3} className="min-w-0">
                  <span className="flex min-w-0 items-baseline gap-2">
                    {identity ? (
                      <Link
                        href={applicationHref(
                          identity,
                          application.attentionResource || undefined,
                        )}
                        onClick={(event) => event.stopPropagation()}
                        className="truncate font-cond text-count leading-6 font-semibold text-foreground"
                      >
                        {identity.name}
                      </Link>
                    ) : (
                      <span>Name not reported</span>
                    )}
                    <span className="truncate text-note text-muted-foreground">
                      {identity?.namespace}
                    </span>
                  </span>
                  <span className="block truncate text-note text-muted-foreground md:hidden">
                    {reason}
                  </span>
                </span>
                <span
                  role="cell"
                  aria-colindex={4}
                  title={attentionDetailOf(application) || undefined}
                  className="truncate text-(--text-secondary) first-letter:uppercase max-md:hidden"
                >
                  {reason}
                </span>
                <span
                  role="cell"
                  aria-colindex={5}
                  className="truncate text-(--text-secondary) max-md:hidden"
                >
                  {targetLabelOf(application) || "Not reported"}
                </span>
                <span
                  role="cell"
                  aria-colindex={6}
                  className="truncate text-muted-foreground max-md:hidden"
                >
                  {projectLabelOf(application) || "None"}
                </span>
              </div>
            )
          })}
        </div>
      </div>
    </section>
  )
}

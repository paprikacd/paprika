"use client"

import { ChevronDown } from "lucide-react"
import Link from "next/link"
import type { ReactNode } from "react"

import {
  identityKey,
  releaseFocusOwnership,
} from "@/components/fleet/application-collection"
import { ApplicationDetails } from "@/components/fleet/application-details"
import type { DataSurface } from "@/components/fleet/data-sources"
import {
  LIFECYCLE_PHASES,
  applicationLifecycle,
  lifecycleCellLabel,
  type FleetLifecycleVector,
  type LifecyclePhaseStateName,
} from "@/components/fleet/fleet-lifecycle"
import { healthLabelOf, healthToneOf } from "@/components/fleet/fleet-rows"
import { StatusPill } from "@/components/ui/status-chip"
import { applicationURL } from "@/lib/application-url"
import { formatAge } from "@/lib/data-state"
import type { FleetApplicationSummary } from "@/lib/fleet-client"
import type { NamespacedKey } from "@/lib/fleet-query"
import { prefetchApplicationDetail } from "@/lib/prefetch"
import { getBrowserQueryClient } from "@/lib/query-provider"
import { cn } from "@/lib/utils"

/** One grid for the heading and every row, so the columns line up. */
export const ROW_GRID =
  "grid items-center gap-x-4 grid-cols-[minmax(0,1fr)_auto_32px] md:grid-cols-(--columns)"
/** Below this the columns scroll inside the table, never the page. */
export const TABLE_FLOOR = "md:min-w-[860px]"
export const ON_A_PHONE: ReadonlySet<string> = new Set(["application", "state", "more"])

export function ApplicationRow({
  rowKey,
  application,
  ordinal,
  columns,
  lifecycleSurface,
  cost,
  now,
  open,
  onToggle,
  registerTarget,
  onSelect,
  onFocused,
}: {
  rowKey: string
  application: FleetApplicationSummary
  ordinal: number
  columns: readonly { key: string }[]
  lifecycleSurface: DataSurface
  cost: ReactNode
  now: number | undefined
  /** Whether the row shows its details in place. */
  open: boolean
  onToggle: (open: boolean) => void
  registerTarget: (node: HTMLElement | null) => void
  onSelect: (identity: NamespacedKey) => void
  onFocused: (identity: NamespacedKey | null) => void
}) {
  const identity = application.identity
  const colIndex = new Map(columns.map((column, position) => [column.key, position + 1]))
  const cell = (key: string) => ({ role: "cell", "aria-colindex": colIndex.get(key) })
  const detailsId = `details-${rowKey}`

  return (
    <>
      <div
        ref={registerTarget}
        data-row-key={rowKey}
        role="row"
        aria-rowindex={ordinal + 2}
        aria-label={identity ? identityKey(identity) : `Application row ${ordinal + 1}`}
        aria-keyshortcuts="ArrowRight ArrowLeft"
        tabIndex={identity ? 0 : -1}
        onMouseEnter={() => {
          if (identity) {
            prefetchApplicationDetail(
              getBrowserQueryClient(),
              identity.namespace,
              identity.name,
              { seedSummary: application },
            )
          }
        }}
        onFocus={() => identity && onFocused(identity)}
        onBlur={(event) =>
          releaseFocusOwnership(event.currentTarget, event.relatedTarget, onFocused)
        }
        onClick={() => identity && onSelect(identity)}
        onKeyDown={(event) => {
          if (event.target !== event.currentTarget || !identity) return
          if (event.key === "ArrowRight" || event.key === "ArrowLeft") {
            event.preventDefault()
            onToggle(event.key === "ArrowRight")
          } else if (event.key === "Enter" || event.key === " ") {
            event.preventDefault()
            onSelect(identity)
          }
        }}
        className={cn(
          ROW_GRID,
          "h-11 cursor-pointer text-left hover:bg-inset focus-visible:outline-2 focus-visible:-outline-offset-2 focus-visible:outline-ring pointer-coarse:h-13",
        )}
      >
        <span {...cell("application")} className="flex min-w-0 items-baseline gap-2">
          {identity ? (
            <>
              <Link
                href={applicationURL(identity, application.attentionResource || undefined)}
                tabIndex={-1}
                onClick={(event) => event.stopPropagation()}
                className="truncate font-cond text-xl leading-6 font-semibold text-foreground"
              >
                {identity.name}
              </Link>
              <span className="min-w-0 flex-[0_1_auto] truncate text-note text-muted-foreground max-sm:hidden">
                {identity.namespace}
              </span>
            </>
          ) : (
            <span>Name not reported</span>
          )}
        </span>

        <span {...cell("stage")} className="truncate text-(--text-secondary) max-md:hidden">
          {application.currentStage || <NotReported />}
        </span>
        <span
          {...cell("cluster")}
          title={application.currentClusterLabel || undefined}
          className="truncate text-(--text-secondary) max-md:hidden"
        >
          {application.currentClusterLabel || <NotReported />}
        </span>

        {colIndex.has("lifecycle") ? (
          <span {...cell("lifecycle")} className="max-md:hidden">
            <RowLine
              vector={applicationLifecycle(application)}
              numeric={lifecycleSurface.numeric}
            />
          </span>
        ) : null}

        <span
          {...cell("state")}
          title={
            [application.attentionLabel, application.attentionDetail]
              .filter(Boolean)
              .join(": ") || undefined
          }
          className="flex min-w-0 items-center gap-3 overflow-hidden"
        >
          <StatusPill
            tone={healthToneOf(application.health)}
            label={healthLabelOf(application.health)}
          />
          {application.sync === "out_of_sync" ? (
            <span className="truncate text-note font-medium text-status-degraded-text max-sm:hidden">
              Differs from Git
            </span>
          ) : null}
        </span>

        <span
          {...cell("commit")}
          title={application.sourceRevision || undefined}
          className="truncate font-mono text-note text-(--text-secondary) max-md:hidden"
        >
          {shortRevision(application.sourceRevision)}
        </span>
        <span
          {...cell("changed")}
          className="text-right text-muted-foreground tabular-nums max-md:hidden"
        >
          {now && application.lastTransitionUnixMs > BigInt(0)
            ? formatAge(application.lastTransitionUnixMs, now).split(" ")[0]
            : null}
        </span>
        {colIndex.has("cost") ? (
          <span
            {...cell("cost")}
            className="text-right text-muted-foreground tabular-nums max-md:hidden"
          >
            {cost}
          </span>
        ) : null}

        <span {...cell("more")} className="flex justify-end">
          {identity ? (
            // Not a tab stop of its own: the arrow keys do this from the row,
            // and a second stop on each of a hundred rows would double the way
            // to whatever comes after the table.
            <button
              type="button"
              tabIndex={-1}
              aria-expanded={open}
              aria-controls={open ? detailsId : undefined}
              aria-label={`Details of ${identityKey(identity)}`}
              onClick={(event) => {
                event.stopPropagation()
                onToggle(!open)
              }}
              className="inline-flex size-[30px] cursor-pointer items-center justify-center rounded-[4px] text-muted-foreground hover:bg-background hover:text-foreground pointer-coarse:size-11"
            >
              <ChevronDown
                aria-hidden="true"
                strokeWidth={1.75}
                className={cn("size-4 transition-transform", open && "rotate-180")}
              />
            </button>
          ) : null}
        </span>
      </div>

      {open && identity ? (
        <div role="row" id={detailsId} aria-label={`Details of ${identityKey(identity)}`}>
          <div role="cell" aria-colspan={columns.length}>
            <ApplicationDetails application={application} identity={identity} />
          </div>
        </div>
      ) : null}
    </>
  )
}

function NotReported() {
  return <span className="text-muted-foreground">Not reported</span>
}

/** A Git SHA by its first seven; any other revision as it is. */
function shortRevision(revision: string): string {
  return /^[0-9a-f]{40}$/.test(revision) ? revision.slice(0, 7) : revision
}

/** Quiet when a phase is done; colour goes to the one that is not. */
const STOP: Record<LifecyclePhaseStateName, string> = {
  succeeded: "size-[7px] rounded-full bg-ahead",
  running: "size-3 rounded-full bg-live",
  blocked:
    "h-2.5 w-3 bg-status-degraded-text [clip-path:polygon(50%_0,100%_100%,0_100%)]",
  failed: "size-2.5 rotate-45 bg-status-failed-text",
  pending: "size-[9px] rounded-full border-2 border-ahead",
  not_applicable: "size-[7px] rounded-full border-[1.5px] border-ahead opacity-60",
  unknown: "size-[9px] rounded-full border-2 border-dotted border-ahead",
  unspecified: "size-[9px] rounded-full border-2 border-dotted border-ahead",
}

/**
 * The way from source to verified as a small line of six stops. A row without
 * a vector draws nothing: six empty stops would assert six pending phases.
 */
function RowLine({
  vector,
  numeric,
}: {
  vector: FleetLifecycleVector | undefined
  numeric: boolean
}) {
  if (!vector || !numeric) return <NotReported />
  const words = LIFECYCLE_PHASES.map((phase, index) =>
    lifecycleCellLabel(phase, vector.states[index]),
  )
  return (
    <span
      role="img"
      aria-label={`Source to verified: ${words.join(", ")}`}
      title={words.join(", ")}
      className="flex h-4 w-full max-w-[190px] items-center"
    >
      {vector.states.map((state, index) => (
        <span key={LIFECYCLE_PHASES[index]} className={cn("flex items-center", index > 0 && "flex-1")}>
          {index > 0 ? <span className="h-0.5 flex-1 bg-ahead" /> : null}
          <i aria-hidden="true" className={cn("block flex-none", STOP[state])} />
        </span>
      ))}
    </span>
  )
}

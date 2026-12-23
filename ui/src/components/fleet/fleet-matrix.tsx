import Link from "next/link"
import { useRef, type ReactNode } from "react"

import { useLineEntry } from "@/components/line/line-link"
import { Station } from "@/components/line/station"
import { StatusGlyph } from "@/components/ui/status-chip"
import type {
  FleetHealthStatus,
  FleetMatrixCell,
  FleetMatrixHeader,
  FleetMatrixResult,
} from "@/lib/fleet-client"
import { STATUS_TONES, toneRank, type StatusTone } from "@/lib/status-tone"
import { cn } from "@/lib/utils"

/**
 * The matrix is the fleet seen as a grid: one axis of rows, one of columns,
 * and an aggregate at every populated intersection. `QueryFleetMatrix`
 * returns exactly that shape, so nothing here is derived or estimated —
 * every number on screen is a field the server sent.
 *
 * Two rules shape the rendering.
 *
 * **Bounded DOM.** A fleet is allowed to be enormous; the page is not. Rows
 * and columns are capped, and a cell only draws one square per unit while
 * the whole mix fits inside `maxSquares`. Past that it draws one glyph per
 * health state carrying the exact count, which is both smaller and more
 * precise than a wall of squares. The node count is therefore a constant,
 * whether the index holds fifty applications or fifty thousand.
 *
 * **No invented figures.** Application counts are only summed inside a cell,
 * where the server deduplicates them. They are never added up across cells:
 * one application with targets in two stages is two targets but one
 * application, and the wire cannot tell us which. Targets do add up, so the
 * axis totals are stated in targets.
 */
export interface FleetMatrixProps {
  result: FleetMatrixResult
  /** Names the grid for assistive technology. */
  label?: string
  /** A fact about the whole grid, above it. Defaults to the index totals. */
  meta?: ReactNode
  /** Draws the columns as stops on the page's line, with `mark` standing on each. */
  line?: {
    mark?: (column: FleetMatrixHeader) => ReactNode
    /** How tall a mark is, so that the line knows where it runs. */
    markHeight?: number
  }
  /** Destination for one populated cell, e.g. the filtered application list. */
  cellHref?: (row: FleetMatrixHeader, column: FleetMatrixHeader) => string
  maxRows?: number
  maxColumns?: number
  maxSquares?: number
}

const MAX_ROWS = 20
const MAX_COLUMNS = 10
const MAX_SQUARES = 16

const HEALTH_TONE: Record<FleetHealthStatus, StatusTone> = {
  healthy: "healthy",
  progressing: "progressing",
  degraded: "degraded",
  failed: "failed",
  missing: "missing",
  unknown: "unknown",
  unspecified: "unknown",
}

/** The states an operator is on the hook for. */
const UNHEALTHY_TONES: readonly StatusTone[] = ["failed", "missing", "degraded"]

interface ToneCount {
  tone: StatusTone
  count: number
}

const counter = new Intl.NumberFormat("en-US")

function fmt(value: number | bigint): string {
  return counter.format(value)
}

export function FleetMatrix({
  result,
  label = "Fleet matrix",
  meta,
  line,
  cellHref,
  maxRows = MAX_ROWS,
  maxColumns = MAX_COLUMNS,
  maxSquares = MAX_SQUARES,
}: FleetMatrixProps) {
  if (result.cells.length === 0) {
    return (
      <div role="status" aria-live="polite" className="py-9">
        <h2 className="font-cond text-board leading-7 font-semibold">
          Nothing meets here
        </h2>
        <p className="mt-2 max-w-[60ch] text-name leading-[22px] text-(--text-secondary)">
          No application has both of these. Take off a filter, or pick other rows.
        </p>
      </div>
    )
  }

  const noun = unitNoun(result.cells)
  const byIntersection = new Map<string, FleetMatrixCell>()
  const populatedRows = new Set<string>()
  const populatedColumns = new Set<string>()
  const columnTargets = new Map<string, number>()
  const rowTargets = new Map<string, number>()

  for (const cell of result.cells) {
    byIntersection.set(intersection(cell.rowId, cell.columnId), cell)
    populatedRows.add(cell.rowId)
    populatedColumns.add(cell.columnId)
    const targets = Number(cell.targetCount)
    columnTargets.set(cell.columnId, (columnTargets.get(cell.columnId) ?? 0) + targets)
    rowTargets.set(cell.rowId, (rowTargets.get(cell.rowId) ?? 0) + targets)
  }

  const rows = result.rows.filter((row) => populatedRows.has(row.stableId))
  const columns = result.columns.filter((column) =>
    populatedColumns.has(column.stableId)
  )
  const shownRows = rows.slice(0, maxRows)
  const shownColumns = columns.slice(0, maxColumns)
  const truncated =
    shownRows.length < rows.length || shownColumns.length < columns.length

  return (
    <div className="relative min-w-0">
      {line ? null : (
        <p className="pt-3 text-right text-note text-muted-foreground tabular-nums">
          {meta ?? indexMeta(result)}
        </p>
      )}
      {line ? <LineStart top={line.markHeight ?? 0} /> : null}
      <div className="relative overflow-x-auto">
        <table aria-label={label} className="w-full border-collapse text-left">
          <thead>
            <tr className="border-b border-rule-strong align-bottom">
              <th scope="col" className="w-40 min-w-28 p-0">
                {line ? (
                  <span aria-hidden="true" className="relative block h-[18px]">
                    <span className="absolute top-[6.5px] block h-[5px] w-full bg-line" />
                  </span>
                ) : null}
                <span
                  className={cn(
                    "block pr-3 pb-2 text-note font-medium text-muted-foreground",
                    // Level with the last line of the headings beside it.
                    line && "h-16 content-end"
                  )}
                >
                  <span className="sr-only">Rows</span>
                </span>
              </th>
              {shownColumns.map((column, index) => (
                <th key={column.stableId} scope="col" className="min-w-36 p-0 font-normal">
                  {line?.mark ? line.mark(column) : null}
                  {line ? (
                    <span aria-hidden="true" className="relative block h-[18px]">
                      <span
                        className={cn(
                          "absolute top-[6.5px] block h-[5px] bg-line",
                          index === shownColumns.length - 1 ? "w-2" : "w-full"
                        )}
                      />
                      <Station className="absolute top-0 left-0" />
                    </span>
                  ) : null}
                  <span className={cn("block pr-3 pb-2", line ? "h-16 pt-2" : "pt-2")}>
                    <span
                      title={column.label}
                      className="block truncate font-cond text-count leading-6 font-semibold"
                    >
                      {column.label}
                    </span>
                    <span className="block text-note text-muted-foreground">
                      {counted(columnTargets.get(column.stableId) ?? 0, "target")}
                    </span>
                  </span>
                </th>
              ))}
            </tr>
          </thead>
          <tbody>
            {shownRows.map((row) => (
              <tr key={row.stableId} className="border-b border-rule last:border-b-0">
                <th scope="row" className="py-2.5 pr-3 align-top font-normal">
                  <span
                    title={row.label}
                    className="block max-w-48 truncate font-cond text-count leading-6 font-semibold"
                  >
                    {row.label}
                  </span>
                  <span className="block text-note text-muted-foreground">
                    {counted(rowTargets.get(row.stableId) ?? 0, "target")}
                  </span>
                </th>
                {shownColumns.map((column) => (
                  <td key={column.stableId} className="p-0 align-top">
                    <MatrixCell
                      cell={byIntersection.get(
                        intersection(row.stableId, column.stableId)
                      )}
                      row={row}
                      column={column}
                      noun={noun}
                      maxSquares={maxSquares}
                      href={cellHref}
                    />
                  </td>
                ))}
              </tr>
            ))}
          </tbody>
        </table>
      </div>
      {truncated ? (
        <p className="pt-2.5 text-note text-muted-foreground">
          {fmt(shownRows.length)} of {counted(rows.length, "row")} and{" "}
          {fmt(shownColumns.length)} of {counted(columns.length, "column")}. Pick a
          project or a cluster in the top bar to see the others.
        </p>
      ) : null}
    </div>
  )
}

/**
 * Where the menu's line arrives. It sits outside the part that scrolls, so the
 * line stays whole when a wide map is moved sideways.
 */
function LineStart({ top }: { top: number }) {
  const ref = useRef<HTMLSpanElement>(null)
  useLineEntry(ref)
  return (
    <span
      ref={ref}
      aria-hidden="true"
      data-line-entry
      style={{ top: top + 6.5 }}
      className="absolute left-0 h-[5px] w-2 bg-line lg:-left-2"
    />
  )
}

/**
 * One intersection. An absent cell is a real answer — the matrix is sparse
 * because the index found nothing there — so it says so in words rather than
 * drawing a zero.
 */
function MatrixCell({
  cell,
  row,
  column,
  noun,
  maxSquares,
  href,
}: {
  cell: FleetMatrixCell | undefined
  row: FleetMatrixHeader
  column: FleetMatrixHeader
  noun: string
  maxSquares: number
  href?: (row: FleetMatrixHeader, column: FleetMatrixHeader) => string
}) {
  if (!cell) {
    return (
      <div className="py-2.5 pr-3 text-note text-muted-foreground">None</div>
    )
  }

  const units = cellUnits(cell)
  const total = units.reduce((sum, unit) => sum + unit.count, 0)
  const unhealthy = units
    .filter((unit) => UNHEALTHY_TONES.includes(unit.tone))
    .reduce((sum, unit) => sum + unit.count, 0)
  const applications = Number(cell.applicationCount)
  const summary = [
    applications === total ? null : counted(applications, "app"),
    counted(total, noun),
    unhealthy > 0
      ? `${fmt(unhealthy)} unhealthy`
      : units.every((unit) => unit.tone === "healthy")
        ? "all healthy"
        : "none unhealthy",
  ]
    .filter(Boolean)
    .join(", ")
  const mix = units
    .map((unit) => `${STATUS_TONES[unit.tone].label} ${fmt(unit.count)}`)
    .join(", ")
  const description = `${row.label} on ${column.label}: ${summary}. ${mix}`
  const body = (
    <>
      {total <= maxSquares ? (
        <span className="flex flex-wrap gap-0.5">
          {expandUnits(units).map((tone, index) => (
            <ToneSquare key={index} tone={tone} />
          ))}
        </span>
      ) : (
        <span className="flex flex-wrap items-center gap-x-2.5 gap-y-1">
          {units.map((unit) => (
            <span key={unit.tone} className="inline-flex items-center gap-1">
              <ToneSquare tone={unit.tone} />
              <span className="text-note tabular-nums">
                {fmt(unit.count)}
              </span>
            </span>
          ))}
        </span>
      )}
      <span className="mt-1.5 block text-note text-muted-foreground">
        {summary}
      </span>
      {cell.usedResourceFallback ? (
        <span className="block text-note text-muted-foreground">
          sized by resources
        </span>
      ) : null}
    </>
  )

  if (!href) {
    // The squares are decorative, so without a link to carry an accessible
    // name the health mix has to be readable as text.
    return (
      <div className="py-2.5 pr-3">
        {body}
        <span className="sr-only">{mix}</span>
      </div>
    )
  }

  return (
    <Link
      href={href(row, column)}
      aria-label={description}
      className={cn(
        "block min-h-11 py-2.5 pr-3 text-foreground no-underline hover:no-underline",
        "hover:bg-inset focus-visible:outline-2 focus-visible:-outline-offset-2 focus-visible:outline-ring"
      )}
    >
      {body}
    </Link>
  )
}

/**
 * The unit mark. Its shape carries the state as well as its colour, so the mix
 * survives greyscale; the link or the summary around it names it in words.
 */
function ToneSquare({ tone }: { tone: StatusTone }) {
  return <StatusGlyph tone={tone} aria-hidden data-slot="matrix-square" />
}

function counted(count: number, noun: string): string {
  return `${fmt(count)} ${noun}${count === 1 ? "" : "s"}`
}

function indexMeta(result: FleetMatrixResult): string {
  return `${counted(Number(result.total), "application")}, index ${result.indexGeneration.toString()}`
}

function intersection(rowId: string, columnId: string): string {
  return `${rowId}::${columnId}`
}

function cellUnits(cell: FleetMatrixCell): ToneCount[] {
  const totals = new Map<StatusTone, number>()
  for (const bucket of cell.health) {
    const count = Number(bucket.count)
    if (count <= 0) continue
    const tone = HEALTH_TONE[bucket.health] ?? "unknown"
    totals.set(tone, (totals.get(tone) ?? 0) + count)
  }
  return [...totals]
    .map(([tone, count]) => ({ tone, count }))
    .sort((left, right) => toneRank(left.tone) - toneRank(right.tone))
}

function expandUnits(units: readonly ToneCount[]): StatusTone[] {
  const squares: StatusTone[] = []
  for (const unit of units) {
    for (let index = 0; index < unit.count; index += 1) squares.push(unit.tone)
  }
  return squares
}

/**
 * Health buckets count targets when either axis is a target dimension and
 * applications otherwise, so the noun is read back off the response rather
 * than assumed. Getting this wrong would mislabel every summary on screen.
 */
function unitNoun(cells: readonly FleetMatrixCell[]): string {
  let units = 0
  let targets = 0
  let applications = 0
  for (const cell of cells) {
    for (const bucket of cell.health) units += Number(bucket.count)
    targets += Number(cell.targetCount)
    applications += Number(cell.applicationCount)
  }
  if (units === targets) return "target"
  if (units === applications) return "application"
  return "record"
}

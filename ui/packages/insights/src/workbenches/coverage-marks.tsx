import { useRef, type KeyboardEvent } from "react"
import type { EvidenceCoverageCell, EvidenceCoverageMatrix, EvidenceCoverageState, EvidenceCoverageTrack } from "../evidence-coverage"
import { LineStart } from "./bench"
import { clockUTC, COVERAGE_WORDS, spanUTC } from "./coverage-words"
import "../lazy-style-boundary.css?coverage-marks"
import styles from "./coverage-marks.module.css"

export interface CoverageChoice {
  trackId: string
  startMs: number
  endMs: number
  cellBinIndex: number | null
  conclusionId: string | null
}

export function CoverageMark({ state }: { state: EvidenceCoverageState }) {
  return <i aria-hidden="true" className={styles.mark} data-state={state} />
}

/** Every source over time, one mark a step. The first source is the page's own line. */
export function CoverageMarks({
  matrix,
  choice,
  onChoose,
  onClear,
}: {
  matrix: EvidenceCoverageMatrix
  choice: CoverageChoice | null
  onChoose: (track: EvidenceCoverageTrack, cell: EvidenceCoverageCell) => void
  onClear: () => void
}) {
  const grid = useRef<HTMLTableElement>(null)
  const steps = matrix.bins.length

  const move = (event: KeyboardEvent<HTMLButtonElement>, row: number, column: number) => {
    const last = matrix.tracks.length - 1
    const target: Partial<Record<string, [number, number]>> = {
      ArrowRight: [row, Math.min(steps - 1, column + 1)],
      ArrowLeft: [row, Math.max(0, column - 1)],
      ArrowDown: [Math.min(last, row + 1), column],
      ArrowUp: [Math.max(0, row - 1), column],
      Home: [row, 0],
      End: [row, steps - 1],
    }
    if (event.key === "Escape") {
      event.preventDefault()
      onClear()
      return
    }
    const next = target[event.key]
    if (!next) return
    event.preventDefault()
    const id = `${matrix.tracks[next[0]]!.id}:${next[1]}`
    ;[...(grid.current?.querySelectorAll<HTMLButtonElement>("[data-coverage-cell]") ?? [])].find((cell) => cell.dataset.coverageCell === id)?.focus()
  }

  return (
    <div className={styles.scroll}>
      <table ref={grid} className={styles.marks} role="grid" aria-label="What came, step by step">
        <thead>
          <tr>
            <th scope="col">
              <span className={styles.away}>Source</span>
            </th>
            {matrix.bins.map((bin, index) => (
              <th key={bin.index} scope="col">
                {index % 2 === 0 || steps <= 8 ? clockUTC(bin.startMs) : <span className={styles.away}>{clockUTC(bin.startMs)}</span>}
              </th>
            ))}
          </tr>
        </thead>
        <tbody>
          {matrix.tracks.map((track, row) => (
            <tr key={track.id} data-track-id={track.id} data-main={row === 0 || undefined} data-row-highlighted={choice?.trackId === track.id ? "true" : "false"}>
              <th scope="row">
                {row === 0 ? <LineStart top="50%" /> : null}
                <span className={styles.name}>
                  <b>{track.service}</b> {track.signal}
                </span>
              </th>
              {track.cells.map((cell, column) => {
                const mine = choice?.trackId === track.id
                const chosen = mine && choice.cellBinIndex === cell.binIndex
                const inside = mine && cell.startMs >= choice.startMs && cell.startMs < choice.endMs
                return (
                  <td key={cell.binIndex} data-state={cell.state}>
                    <button
                      type="button"
                      data-coverage-cell={`${track.id}:${column}`}
                      data-cell-state={cell.state}
                      data-selected={chosen ? "true" : "false"}
                      data-interval-highlighted={inside ? "true" : "false"}
                      aria-pressed={chosen || inside}
                      aria-label={`${track.service} ${track.signal}, ${spanUTC(cell.startMs, cell.endMs)} UTC: ${COVERAGE_WORDS[cell.state]}`}
                      onClick={() => onChoose(track, cell)}
                      onKeyDown={(event) => move(event, row, column)}
                    >
                      <CoverageMark state={cell.state} />
                    </button>
                  </td>
                )
              })}
            </tr>
          ))}
        </tbody>
      </table>
    </div>
  )
}

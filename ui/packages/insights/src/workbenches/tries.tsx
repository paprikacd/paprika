import type { CSSProperties } from "react"
import type { JourneyLocationRow, RecordedJourneyRun } from "../synthetic-journey"
import { LineStart } from "./bench"
import "../lazy-style-boundary.css?tries"
import styles from "./tries.module.css"

/** The hour and minute of a start time. The source may give a full date or only a clock. */
export function startedAt(run: Pick<RecordedJourneyRun, "startTimeUTC">): string {
  const at = new Date(run.startTimeUTC)
  if (Number.isNaN(at.getTime())) return run.startTimeUTC.replace(/^(\d\d:\d\d):\d\d/, "$1")
  return at.toLocaleTimeString("en-GB", { hour: "2-digit", minute: "2-digit" })
}

export const tookWords = (ms: number) => `${ms.toLocaleString("en-US")} ms`

/** How many tries a place shows at most: the newest. The list beside the drawing has them all. */
const MOST = 30

/** Every try standing on the line, as tall as it took, by the place it was made from. A tick closes each step. */
export function Tries({
  runs,
  places,
  chosen,
  onChoose,
}: {
  runs: readonly RecordedJourneyRun[]
  places: readonly JourneyLocationRow[]
  chosen: string | null
  onChoose: (run: RecordedJourneyRun) => void
}) {
  const tallest = Math.max(1, ...runs.map((run) => run.elapsedMs))
  const usual = [...runs.filter((run) => run.outcome === "passed").map((run) => run.elapsedMs)].sort((a, b) => a - b)
  const middle = usual[Math.floor(usual.length / 2)]
  return (
    <div className={styles.scroll}>
      <div className={styles.tries}>
        <LineStart top="100%" />
        {places.map((place) => {
          const here = runs.filter((run) => run.location === place.location && run.outcome !== "missing").slice(-MOST)
          return (
            <div key={place.location} className={styles.place} role="group" aria-label={`Tries from ${place.location}`} style={{ flexGrow: Math.max(6, here.length) }}>
              <h2>{place.location}</h2>
              <p>
                {place.passed} through{place.failed > 0 ? `, ${place.failed} failed` : ""}
                {place.missing ? `, ${place.missing} did not run` : ""}
              </p>
              <div className={styles.stand}>
                {middle === undefined ? null : (
                  <span className={styles.usual} style={{ bottom: `${(middle / tallest) * 100}%` }}>
                    usually {tookWords(middle)}
                  </span>
                )}
                {here.map((run) => (
                  <button
                    key={run.runId}
                    type="button"
                    data-outcome={run.outcome}
                    aria-pressed={run.runId === chosen}
                    aria-label={`${place.location}, ${startedAt(run)}, ${run.outcome === "passed" ? "through" : "failed"} in ${tookWords(run.elapsedMs)}`}
                    onClick={() => onChoose(run)}
                  >
                    <i style={{ "--tall": `${(run.elapsedMs / tallest) * 100}%` } as CSSProperties}>
                      {run.steps.length > 1
                        ? run.steps.map((step) =>
                            step.offsetMs === null || step.durationMs === null || step.status !== "passed" ? null : (
                              <em key={step.order} style={{ bottom: `${((step.offsetMs + step.durationMs) / Math.max(1, run.elapsedMs)) * 100}%` }} />
                            ),
                          )
                        : null}
                    </i>
                  </button>
                ))}
              {here.length > 0 ? (
                <p className={styles.times} aria-hidden="true">
                  <span>{startedAt(here[0]!)}</span>
                  {here.length > 1 ? <span>{startedAt(here.at(-1)!)}</span> : null}
                </p>
              ) : null}
              </div>
            </div>
          )
        })}
      </div>
    </div>
  )
}

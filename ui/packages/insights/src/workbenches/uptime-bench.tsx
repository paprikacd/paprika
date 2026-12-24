import { clock } from "../alerts/alert-words"
import { GammaButton } from "../gamma/button"
import { PageBody, Section } from "../page/page"
import { PlainTable, StateMark, type MarkKind } from "../page/parts"
import { BenchHead, LineStart, Note, type BenchFrame } from "./bench"
import type { CheckState, UptimeCheck } from "./bench-data"
import { tookWords } from "./tries"
import "../lazy-style-boundary.css?uptime-bench"
import styles from "./uptime-bench.module.css"

const STATE: Record<CheckState, { kind: MarkKind; words: string }> = {
  down: { kind: "fail", words: "Failed" },
  unknown: { kind: "wait", words: "No result" },
  up: { kind: "ok", words: "Through" },
  off: { kind: "gone", words: "Off" },
}
const ORDER: CheckState[] = ["down", "unknown", "up", "off"]

function sentence(checks: readonly UptimeCheck[]): string {
  const on = checks.filter((check) => check.state !== "off")
  const down = on.filter((check) => check.state === "down")
  const unknown = on.filter((check) => check.state === "unknown").length
  const rest = unknown ? ` ${unknown} ${unknown === 1 ? "has" : "have"} no result yet.` : ""
  if (on.length === 0) return "Every check is off."
  if (down.length === 0) return unknown === on.length ? "No check has a result yet." : `Every check with a result got through the last time it ran.${rest}`
  return `${down.length === 1 ? `${down[0]!.name} did not get through` : `${down.length} of ${on.length} checks did not get through`} the last time ${down.length === 1 ? "it" : "they"} ran.${rest}`
}

/** The last result of every uptime check, standing on the line as tall as it took. One request each: not a journey of steps. */
export function UptimeBench({ checks, source, frame, onReload, busy, onExample }: { checks: readonly UptimeCheck[]; source: string; frame: BenchFrame; onReload: () => void; busy: boolean; onExample: () => void }) {
  const rows = [...checks].sort((a, b) => ORDER.indexOf(a.state) - ORDER.indexOf(b.state) || (b.tookMs ?? 0) - (a.tookMs ?? 0))
  const drawn = rows.filter((check) => check.tookMs !== undefined && check.state !== "off")
  const tallest = Math.max(1, ...drawn.map((check) => check.tookMs!))
  return (
    <section aria-label="Uptime checks">
      <BenchHead
        frame={frame}
        line={drawn.length === 0}
        title="Can a person get through?"
        say={sentence(checks)}
        actions={
          <GammaButton loading={busy} onClick={onReload}>
            Read them again
          </GammaButton>
        }
      />
      {drawn.length > 0 ? (
        <div className={styles.stand} aria-hidden="true">
          <LineStart top="100%" />
          {drawn.map((check) => (
            <span key={check.id} data-state={check.state} style={{ height: `${Math.max(3, (check.tookMs! / tallest) * 100)}%` }} />
          ))}
          <b>{tookWords(Math.round(tallest))}</b>
        </div>
      ) : null}
      <PageBody>
        <Section title="Every check" meta={`from ${source}`}>
          <PlainTable label="The last result of every check">
            <thead>
              <tr>
                <th scope="col">Check</th>
                <th scope="col">Service</th>
                <th scope="col">Last time</th>
                <th scope="col">Ran</th>
                <th scope="col" data-num>
                  Took
                </th>
              </tr>
            </thead>
            <tbody>
              {rows.map((check) => (
                <tr key={check.id}>
                  <th scope="row">{check.name}</th>
                  <td>{check.service ?? "Not given"}</td>
                  <td>
                    <StateMark kind={STATE[check.state].kind}>{check.said ? `It said ${check.said}` : STATE[check.state].words}</StateMark>
                  </td>
                  <td>{check.atMs === undefined ? "Not given" : clock(check.atMs)}</td>
                  <td data-num>{check.tookMs === undefined ? "Not given" : tookWords(Math.round(check.tookMs))}</td>
                </tr>
              ))}
            </tbody>
          </PlainTable>
          <Note>Each check asks once and has no steps. Paprika does not read scripted journeys from any source yet.</Note>
          <div className={styles.more}>
            <GammaButton variant="quiet" onClick={onExample}>
              Show an example of a journey
            </GammaButton>
          </div>
        </Section>
      </PageBody>
    </section>
  )
}

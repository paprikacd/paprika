import { useCallback, useEffect, useRef, useState } from "react"
import { clock } from "../alerts/alert-words"
import type { InsightsClient } from "../client"
import { GammaButton } from "../gamma/button"
import { LineState, Section } from "../page/page"
import { Columns } from "../page/parts"
import type { Provider } from "../schema"
import { useWorkspaceOperations } from "../workspace-events-context"
import { Caution, Note } from "./bench"
import { messageOf, now, readService, type Clue, type Query, type ServiceReading } from "./bench-data"
import { PlainLine } from "./plain-line"
import "../lazy-style-boundary.css?benches"
import styles from "./benches.module.css"

/** What every connected source says about one service in the last hour, in the order it happened. */
export function InvestigateBench({
  providers,
  query,
  queryLogs,
  initialService,
}: {
  providers: readonly Provider[]
  query: Query
  queryLogs?: InsightsClient["queryLogs"]
  initialService: string
}) {
  const { events, alertRules, saveEvent } = useWorkspaceOperations()
  const [service, setService] = useState(initialService)
  const [reading, setReading] = useState<ServiceReading | null>(null)
  const [busy, setBusy] = useState(true)
  const [said, setSaid] = useState<{ text: string; failed?: boolean } | null>(null)
  const running = useRef<AbortController | null>(null)

  const look = useCallback(
    async (name: string) => {
      running.current?.abort()
      const controller = new AbortController()
      running.current = controller
      setBusy(true)
      setSaid(null)
      const next = await readService({ service: name, providers, query, queryLogs, events, alertRules, signal: controller.signal })
      if (controller.signal.aborted) return
      setReading(next)
      setBusy(false)
    },
    [providers, query, queryLogs, events, alertRules],
  )

  // The first look happens by itself, and again when events or alerts arrive after it.
  const latest = useRef({ look, service })
  useEffect(() => {
    latest.current = { look, service }
  })
  useEffect(() => {
    void Promise.resolve().then(() => latest.current.look(latest.current.service))
  }, [events, alertRules, providers])
  useEffect(() => () => running.current?.abort(), [])

  const pin = async (clue: Clue) => {
    const about = clue.service || service.trim() || "fleet"
    try {
      await saveEvent({
        title: clue.text.slice(0, 95),
        description: [clue.detail, `Read from ${clue.source}.`].filter(Boolean).join(" "),
        category: clue.severity === "critical" ? "incident" : "annotation",
        severity: clue.severity,
        timestamp: new Date(clue.atMs ?? now() * 1000).toISOString(),
        service: about,
        tags: ["investigation", about],
        source: "manual",
      })
      setSaid({ text: `Pinned to the charts: ${clue.text}.` })
    } catch (error) {
      setSaid({ text: `It was not pinned. ${messageOf(error, "The server gave no reason.")}`, failed: true })
    }
  }

  const name = reading?.service ?? "every service"
  return (
    <Columns widths="minmax(0, 1.4fr) minmax(0, 1fr)" data-bench="investigate">
      <Section
        title={name === "every service" ? "Every service" : name}
        actions={
          <form
            className={styles.ask}
            onSubmit={(event) => {
              event.preventDefault()
              void look(service)
            }}
          >
            <input aria-label="Service to look into" placeholder="Every service" value={service} onChange={(event) => setService(event.target.value)} />
            <GammaButton type="submit" loading={busy}>
              Look
            </GammaButton>
          </form>
        }
      >
        {reading && reading.latency.length > 1 ? (
          <>
            <Note>How long the slowest 5% of requests took, over the last hour.</Note>
            <PlainLine
              readings={reading.latency}
              zero
              unit=" ms"
              height={260}
              label={`Slowest 5% of requests to ${name} over the last hour`}
              marks={reading.clues.flatMap((clue) => (clue.atMs === undefined || clue.id === "latency" ? [] : [clue.atMs]))}
            />
          </>
        ) : busy && !reading ? (
          <LineState kind="loading" title="Asking every source" />
        ) : (
          <Note>
            {providers.some((provider) => provider.type === "prometheus")
              ? `No request times came for ${name} in the last hour, so there is no line to draw.`
              : "No metrics source is connected, so there is no line to draw."}
          </Note>
        )}
      </Section>
      <Section title="What happened when" meta="the last hour">
        {reading && reading.clues.length > 0 ? (
          <ol className={styles.clues}>
            {reading.clues.map((clue) => (
              <li key={clue.id} data-severity={clue.severity}>
                <time>{clue.atMs === undefined ? "" : clock(clue.atMs)}</time>
                <span>
                  {clue.text}
                  <small>
                    {clue.detail ? `${clue.detail} ` : ""}
                    From {clue.source}.
                  </small>
                </span>
                {clue.pinned ? null : (
                  <GammaButton size="sm" variant="quiet" aria-label={`Pin to the charts: ${clue.text}`} onClick={() => void pin(clue)}>
                    Pin
                  </GammaButton>
                )}
              </li>
            ))}
          </ol>
        ) : reading ? (
          <Note>Nothing stood out for {name} in the last hour, in the sources that answered.</Note>
        ) : null}
        {reading && reading.unread.length > 0 ? <Caution>{reading.unread.join(" and ")} could not be read, so something may be missing here.</Caution> : null}
        {said ? (
          <p role={said.failed ? "alert" : "status"} className={styles.said} data-failed={said.failed || undefined}>
            {said.text}
          </p>
        ) : null}
      </Section>
    </Columns>
  )
}

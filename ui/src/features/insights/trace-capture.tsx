"use client"

import { useCallback } from "react"
import { TraceFetcherProvider, TraceWaterfall } from "./trace-waterfall"
import type { Dashboard, QueryResult } from "./schema"
import styles from "./trace-waterfall.module.css"

export function CapturedTrace({ capture }: { capture: NonNullable<Dashboard["traceCapture"]> }) {
  const fetchTrace = useCallback(async (): Promise<QueryResult> => ({
    spans: capture.spans.map(({ httpStatus, processId, ...span }) => ({
      ...span,
      attributes: [
        ...(httpStatus === undefined ? [] : [{ key: "http.response.status_code", value: String(httpStatus) }]),
        ...(processId === undefined ? [] : [{ key: "process.pid", value: String(processId) }]),
      ],
    })),
  }), [capture])
  const started = new Date(Math.min(...capture.spans.map(span => span.startTime)))
  return <section aria-label={capture.title} className={styles.capture}>
    <h2>{capture.title}</h2>
    <p>Captured on <time dateTime={started.toISOString()}>{started.toLocaleString()}</time> · {capture.source}</p>
    <p>{capture.description}</p>
    <TraceFetcherProvider fetchTrace={fetchTrace}><TraceWaterfall traceId={capture.traceId} /></TraceFetcherProvider>
  </section>
}

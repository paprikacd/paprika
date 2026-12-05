"use client"

import { useCallback, useMemo } from "react"
import { TraceFetcherProvider } from "./trace-waterfall"
import { TraceList } from "./renderers/trace-list"
import type { Dashboard, QueryResult } from "./schema"
import styles from "./trace-waterfall.module.css"

export function CapturedTrace({ capture }: { capture: NonNullable<Dashboard["traceCapture"]> }) {
  const captures = useMemo(() => Array.isArray(capture) ? capture : [capture], [capture])
  const traces = useMemo(() => captures.map(item => {
    const startTime = Math.min(...item.spans.map(span => span.startTime))
    const end = Math.max(...item.spans.map(span => span.startTime + span.durationMs))
    return { traceId: item.traceId, service: item.source, operation: item.title, durationMs: end - startTime, startTime, status: "" }
  }).sort((a, b) => b.startTime - a.startTime), [captures])
  const fetchTrace = useCallback(async (id: string): Promise<QueryResult> => {
    const item = captures.find(candidate => candidate.traceId === id)
    if (!item) throw new Error("This recorded trace is unavailable.")
    return { spans: item.spans.map(({ httpStatus, processId, probeOutcome, exitCode, statusWrite, readiness, desiredPods, reconcileWake, ...span }) => ({
      ...span,
      attributes: Object.entries({
        "http.response.status_code": httpStatus,
        "process.pid": processId,
        "paprika.probe.outcome": probeOutcome,
        "process.exit.code": exitCode,
        "paprika.pod.status_write": statusWrite,
        "paprika.pod.readiness": readiness,
        "paprika.pods.desired": desiredPods,
        "paprika.reconcile.wake": reconcileWake,
      }).flatMap(([key, value]) => value === undefined ? [] : [{ key, value: String(value) }]),
    })) }
  }, [captures])
  return <section aria-label="Recorded traces" className={styles.capture}>
    <h2>Recorded traces</h2>
    <TraceFetcherProvider fetchTrace={fetchTrace}>
      <TraceList widget={{ title: "Recorded sandbox runs" }} traces={traces} />
    </TraceFetcherProvider>
  </section>
}

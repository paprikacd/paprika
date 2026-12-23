import { AnomalyStatus, type AnomalyEvent } from "@/gen/paprika/stream/v1/stream_pb"
import type { StreamStatus } from "@/lib/resilient-stream"
import { connectionLabel } from "./stream-model"

/** Still open: found odd, and nobody has closed it. */
export const isOpen = (anomaly: AnomalyEvent) => anomaly.status !== AnomalyStatus.RESOLVED

/** How the stream stands, in one or two sentences. */
export function streamSay({ status, known, paused, queued, perSecond, unusual }: {
  status: StreamStatus
  /** The server has said something since the page opened. */
  known: boolean
  paused: boolean
  /** What arrived while it was paused. */
  queued: number
  /** Undefined until the server has measured it. */
  perSecond?: number
  unusual: number
}): string {
  const odd = unusual === 0 ? "Nothing is unusual." : unusual === 1 ? "One thing is unusual." : `${unusual} things are unusual.`
  if (!known) return `${connectionLabel(status, false)}.`
  if (paused) return `The stream is paused${queued > 0 ? `, and ${queued.toLocaleString()} new ${queued === 1 ? "signal waits" : "signals wait"}` : ""}. ${odd}`
  if (status !== "live") return `${connectionLabel(status, false)}. What is here may be old.`
  if (perSecond === undefined) return `Everything the fleet reports, as it happens. ${odd}`
  const perMinute = Math.round(perSecond * 60)
  const rate = perMinute > 0 ? `About ${perMinute.toLocaleString()} ${perMinute === 1 ? "signal" : "signals"} a minute. ` : "It is quiet now. "
  return `Everything the fleet reports, as it happens. ${rate}${odd}`
}

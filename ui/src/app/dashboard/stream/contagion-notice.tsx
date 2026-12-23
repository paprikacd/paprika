"use client"

import { memo, useState } from "react"

import { StatusPill } from "@/components/ui/status-chip"
import type { ContagionAlert } from "@/gen/paprika/stream/v1/stream_pb"
import { plural, TextButton } from "./parts"
import { severityLabel, severityTone } from "./stream-model"

/** The same trouble turning up in one cluster after another. */
export const ContagionNotice = memo(function ContagionNotice({
  contagions,
  onInspectCapsule,
}: {
  contagions: readonly ContagionAlert[]
  onInspectCapsule: (capsuleId: string) => void
}) {
  const [expanded, setExpanded] = useState(false)
  if (contagions.length === 0) return null
  const rest = contagions.length - 1
  return (
    <section aria-label="Spreading between clusters" className="mt-4 border-y border-rule-strong">
      <ul>
        {(expanded ? contagions : contagions.slice(0, 1)).map((alert) => (
          <li key={alert.id} className="flex flex-wrap items-baseline gap-x-4 gap-y-1 border-b border-rule py-2.5 last:border-b-0">
            <StatusPill tone={severityTone(alert.severity)} label={severityLabel(alert.severity)} />
            <span className="font-cond text-[20px] leading-6 font-semibold [overflow-wrap:anywhere]">{alert.title}</span>
            <span className="text-label text-(--text-secondary) tabular-nums">
              {alert.affectedClusters.map((hit) => `${hit.cluster} ${plural(hit.occurrences, "time")}`).join(", then ")}. It reaches {alert.spreadVelocityPerMin.toFixed(1)} clusters a minute.
            </span>
            <span className="ml-auto flex flex-wrap gap-x-4">
              {alert.capsuleIds.slice(0, 2).map((id) => <TextButton key={id} onClick={() => onInspectCapsule(id)}>Open recording {id.slice(-8)}</TextButton>)}
            </span>
          </li>
        ))}
      </ul>
      {rest > 0 ? <TextButton aria-expanded={expanded} onClick={() => setExpanded((value) => !value)} className="pb-2.5">{expanded ? "Show the first only" : `${rest} more spreading`}</TextButton> : null}
    </section>
  )
})

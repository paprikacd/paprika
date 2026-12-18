"use client"

import {
  AlertTriangle,
  ArrowRight,
  ChevronDown,
  ChevronRight,
} from "lucide-react"
import { memo, useState } from "react"

import { StatusPill } from "@/components/ui/status-chip"
import type { ContagionAlert } from "@/gen/paprika/stream/v1/stream_pb"
import { severityLabel, severityTone } from "./stream-model"

export const ContagionRadarStrip = memo(function ContagionRadarStrip({
  contagions,
  onInspectCapsule,
}: {
  contagions: readonly ContagionAlert[]
  onInspectCapsule: (capsuleId: string) => void
}) {
  const [expanded, setExpanded] = useState(false)
  if (contagions.length === 0) return null

  const primary = contagions[0]
  const remaining = contagions.length - 1

  return (
    <div
      role="region"
      aria-label="Fleet contagion radar"
      className="border border-status-failed-line/80 bg-status-failed-fill/45"
    >
      <div className="flex flex-col gap-2 px-3.5 py-2 sm:flex-row sm:flex-wrap sm:items-center sm:justify-between sm:gap-x-3">
        <div className="flex min-w-0 flex-1 flex-wrap items-center gap-x-2 gap-y-1">
          <AlertTriangle className="size-3.5 flex-none text-status-failed-text" />
          <span className="font-cond text-meta font-semibold text-status-failed-text">
            Fleet contagion
          </span>
          <span className="min-w-0 break-words font-mono text-meta font-medium text-foreground sm:truncate">
            {primary.title}
          </span>
          <span className="flex flex-wrap items-center gap-1 font-mono text-[11px] text-neutral-600 tabular-nums">
            {primary.affectedClusters.map((hit, idx) => (
              <span key={hit.cluster} className="inline-flex items-center gap-1">
                {idx > 0 ? <ArrowRight className="size-2.5 text-status-failed-text" /> : null}
                <span>
                  {hit.cluster} ({hit.occurrences})
                </span>
              </span>
            ))}
            <span aria-hidden>·</span>
            <span>{primary.spreadVelocityPerMin.toFixed(1)} clusters/min</span>
          </span>
        </div>

        <div className="flex flex-none items-center gap-2">
          {primary.capsuleIds[0] ? (
            <button
              type="button"
              onClick={() => onInspectCapsule(primary.capsuleIds[0])}
              className="h-6 cursor-pointer border border-rule bg-card px-2 font-mono text-[11px] font-medium text-steel-800 hover:border-steel-700"
            >
              Capsule {primary.capsuleIds[0].slice(-8)}
            </button>
          ) : null}
          {remaining > 0 ? (
            <button
              type="button"
              aria-expanded={expanded}
              onClick={() => setExpanded((v) => !v)}
              className="inline-flex h-6 cursor-pointer items-center gap-1 font-mono text-[11px] font-medium text-status-failed-text hover:underline"
            >
              {expanded ? <ChevronDown className="size-3" /> : <ChevronRight className="size-3" />}
              {expanded ? "Hide" : `+${remaining} more`}
            </button>
          ) : null}
        </div>
      </div>

      {expanded && remaining > 0 ? (
        <div className="divide-y divide-status-failed-line/40 border-t border-status-failed-line/40 bg-card/85">
          {contagions.slice(1).map((alert) => (
            <div
              key={alert.id}
              className="flex flex-wrap items-center justify-between gap-2 px-3.5 py-2"
            >
              <div className="min-w-0 space-y-0.5">
                <div className="flex flex-wrap items-center gap-2">
                  <StatusPill tone={severityTone(alert.severity)} label={severityLabel(alert.severity)} />
                  <span className="font-mono text-meta font-semibold text-foreground">
                    {alert.title}
                  </span>
                </div>
                <div className="flex flex-wrap items-center gap-1.5 font-mono text-[11px] text-neutral-600 tabular-nums">
                  {alert.affectedClusters.map((hit, idx) => (
                    <span key={hit.cluster} className="inline-flex items-center gap-1">
                      {idx > 0 ? <ArrowRight className="size-2.5 text-status-failed-text" /> : null}
                      <span>
                        {hit.cluster} ({hit.occurrences})
                      </span>
                    </span>
                  ))}
                  <span aria-hidden>·</span>
                  <span>{alert.spreadVelocityPerMin.toFixed(1)} clusters/min</span>
                  <span aria-hidden>·</span>
                  <span>{alert.totalOccurrences} hits</span>
                </div>
              </div>
              {alert.capsuleIds.length > 0 ? (
                <div className="flex flex-wrap items-center gap-1">
                  {alert.capsuleIds.slice(0, 2).map((capId) => (
                    <button
                      key={capId}
                      type="button"
                      onClick={() => onInspectCapsule(capId)}
                      className="h-6 cursor-pointer border border-rule bg-card px-2 font-mono text-[11px] font-medium text-steel-800 hover:border-steel-700"
                    >
                      Capsule {capId.slice(-8)}
                    </button>
                  ))}
                </div>
              ) : null}
            </div>
          ))}
        </div>
      ) : null}
    </div>
  )
})

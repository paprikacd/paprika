"use client"

import { FleetHealth, type GetSystemStatusResponse } from "@/gen/paprika/v1/api_pb"
import { cn } from "@/lib/utils"

type Signal = {
  id: "index" | "healthy" | "progressing" | "attention"
  label: string
  meaning: string
  value: bigint | null
}

function countFor(status: GetSystemStatusResponse | undefined, health: FleetHealth): bigint | null {
  if (!status) return null
  return status.health.find(bucket => bucket.health === health)?.count ?? BigInt(0)
}

/**
 * These counters come from GetSystemStatus's whole-fleet index, which does
 * not take the current inventory URL filters. Do not label them scoped,
 * turn missing responses into zero, or invent a synthetic trend.
 */
export function FleetSignalStrip({ status }: { status: GetSystemStatusResponse | undefined }) {
  const signals: readonly Signal[] = [
    { id: "index", label: "Indexed applications", meaning: "Whole fleet, not narrowed by filters", value: status?.total ?? null },
    { id: "healthy", label: "Healthy", meaning: "Reported healthy", value: countFor(status, FleetHealth.HEALTHY) },
    { id: "progressing", label: "Progressing", meaning: "Still converging", value: countFor(status, FleetHealth.PROGRESSING) },
    { id: "attention", label: "Needs attention", meaning: "Ranked by blast radius", value: status?.attentionTotal ?? null },
  ]

  return (
    <section aria-label="Fleet signals" data-fleet-signal-strip aria-busy={!status}>
      <h2 className="sr-only">Fleet signals</h2>
      <dl className="grid grid-cols-2 gap-x-10 gap-y-6 lg:grid-cols-4">
        {signals.map(({ id, label, meaning, value }) => (
          <div key={id} data-fleet-signal={id} className="min-w-0">
            <dt className="text-chip text-muted-foreground">{label}</dt>
            <dd
              aria-label={value === null ? label + ": unavailable" : label + ": " + value.toLocaleString("en-AU")}
              className={cn(
                "mt-1 font-cond text-figure leading-[42px] font-semibold tracking-[-0.6px] tabular-nums",
                id === "attention" && value ? "text-status-failed-text" : value ? "text-foreground" : "text-muted-foreground",
              )}
            >
              {value === null ? "—" : value.toLocaleString("en-AU")}
            </dd>
            <dd className="mt-1 text-note text-muted-foreground">{value === null ? "Awaiting fleet index" : meaning}</dd>
          </div>
        ))}
      </dl>
    </section>
  )
}

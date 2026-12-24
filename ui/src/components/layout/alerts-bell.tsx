"use client"

import { useQuery } from "@tanstack/react-query"
import { Bell } from "lucide-react"
import Link from "next/link"

import { StatusGlyph } from "@/components/ui/status-chip"
import { fetchFiringAlerts, type FiringAlerts } from "@/lib/insights-coverage"

const ALERTS_HREF = "/dashboard/insights/?panel=alerts"
/** The rules are evaluated once a minute, so asking more often shows nothing new. */
const REFRESH_MS = 60_000

function words({ firing, critical }: FiringAlerts): string {
  if (firing === 0) return "Alerts, none firing"
  return `Alerts, ${firing} firing${critical ? `, ${critical} critical` : ""}`
}

/**
 * The way to the alerts from every page, marked while one fires. It shows only
 * once Insights has answered: with no Insights there are no alerts to go to.
 * When a later read fails it stays, without a mark and without a count.
 */
export function AlertsBell() {
  const { data, isError } = useQuery({
    queryKey: ["insights", "firing-alerts"],
    queryFn: ({ signal }) => fetchFiringAlerts(signal),
    retry: false,
    staleTime: REFRESH_MS,
    refetchInterval: REFRESH_MS,
  })
  if (!data) return null
  const label = isError ? "Alerts, not read just now" : words(data)
  return (
    <Link
      href={ALERTS_HREF}
      aria-label={label}
      title={label}
      className="relative inline-flex size-9 flex-none items-center justify-center rounded-[4px] text-foreground hover:bg-inset pointer-coarse:size-11"
    >
      <Bell aria-hidden="true" className="size-[18px]" strokeWidth={1.75} />
      {!isError && data.firing > 0 ? (
        <span aria-hidden="true" className="absolute top-1 right-0.5 scale-90 pointer-coarse:top-2 pointer-coarse:right-1.5">
          <StatusGlyph tone={data.critical ? "failed" : "degraded"} />
        </span>
      ) : null}
    </Link>
  )
}

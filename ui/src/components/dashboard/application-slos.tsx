"use client"

import { useState } from "react"

import { TextTabs } from "@/components/dashboard/application-parts"
import { Facts } from "@/components/line/section"
import { StatusPill } from "@/components/ui/status-chip"
import type { Application, AvailabilitySLO, HealthCheck, HealthCheckResult, SLOSummary } from "@/gen/paprika/v1/api_pb"
import type { StatusTone } from "@/lib/status-tone"

import { durationSeconds, UptimeHistory } from "./uptime-history"
import { useHealthClock } from "./use-health-clock"

export function percentage(value: number): string {
  if (value > 0 && value < 0.1) return "<0.1%"
  return `${Number(value.toFixed(3))}%`
}

function tone(state: string): StatusTone {
  if (state === "Met") return "healthy"
  if (state === "Breached" || state === "Invalid") return "failed"
  if (state === "Stale") return "degraded"
  if (state === "Collecting") return "pending"
  return "unknown"
}

function explanation(state: string, window: string): string {
  if (state === "Collecting") return `Still collecting the full ${window}. This counts only the probes that were seen.`
  if (state === "InsufficientData") return "Too much time was missed or invalid to say if the goal is met."
  if (state === "Stale") return "The monitor stopped reporting. Check that the controller is running."
  if (state === "Breached") return "More probes failed than the goal allows."
  if (state === "Met") return "The goal is met, even counting unwatched time as down."
  return "The monitor's settings or clock need a look before this goal can be judged."
}

export interface Objective {
  definition: HealthCheck
  configured: AvailabilitySLO
  check: HealthCheckResult | undefined
  result: SLOSummary | undefined
  state: string
  tone: StatusTone
  stateLabel: string
  explanation: string
  /** Probes that got an answer, good or bad. Zero means there is no figure to show. */
  observed: number
}

/** Every check with an uptime goal, and how it stands at `now` (in seconds). */
export function objectivesOf(application: Application, now: number): Objective[] {
  return (application.healthCheckDefinitions ?? []).flatMap((definition) => {
    const configured = definition.slo
    if (!configured) return []
    const check = application.healthChecks.find((item) => item.name === definition.name)
    const result = check?.slo
    const interval = Number(result?.intervalSeconds) || durationSeconds(definition.interval || "30s") || 30
    const stale = result?.lastObservedAt && now - Number(result.lastObservedAt) > interval * 2
    const state = stale && result?.state !== "Invalid" ? "Stale" : result?.state || "Collecting"
    return {
      definition,
      configured,
      check,
      result,
      state,
      tone: tone(state),
      stateLabel: state === "InsufficientData" ? "Not enough data" : state,
      explanation: explanation(state, configured.window),
      observed: Number(result?.healthy ?? 0) + Number(result?.unhealthy ?? 0),
    }
  })
}

/** The uptime goal as the page's drawing: the figure, what it means, and the line opened into a band. */
export function ApplicationSLOs({ application }: { application: Application }) {
  const now = useHealthClock()
  const objectives = objectivesOf(application, now)
  const [picked, setPicked] = useState("")
  const objective = objectives.find((item) => item.definition.name === picked) ?? objectives[0]
  if (!objective) return null
  const { definition, configured, result, observed } = objective
  const name = definition.name

  return (
    <section aria-label={`${name} availability objective`}>
      <div className="flex flex-wrap items-end gap-x-9 gap-y-3 pt-4 pb-[18px]">
        {observed ? (
          <p className="font-cond text-[84px] leading-[76px] font-semibold tracking-[-3px] tabular-nums sm:text-[124px] sm:leading-[96px] sm:tracking-[-4px]">
            {percentage(result!.availabilityPercentage).slice(0, -1)}
            <span className="ml-1.5 text-[44px] tracking-normal text-muted-foreground sm:text-[60px]">%</span>
          </p>
        ) : (
          <p className="font-cond text-figure leading-[42px] font-semibold text-muted-foreground">No observations yet</p>
        )}
        <div className="min-w-0 flex-[1_1_24rem] text-name leading-6">
          {objectives.length > 1 ? (
            <TextTabs
              label="Uptime goal"
              value={name}
              onValueChange={setPicked}
              options={objectives.map((item) => ({ value: item.definition.name, label: item.definition.name }))}
              className="-mt-2 mb-1"
            />
          ) : null}
          <p>
            {observed ? "of the probes seen in the last " : "Watching the last "}
            {configured.window} {observed ? "found " : "of "}
            <span className="font-medium wrap-anywhere">{name}</span>
            {observed ? " answering" : ""}. The goal is <strong className="font-medium">{percentage(configured.targetPercentage)}</strong>.
          </p>
          <p className="text-(--text-secondary)">
            {observed
              ? `${roomForFailure(result!.errorBudgetRemainingPercentage)} ${Number(result!.unhealthy).toLocaleString()} of ${observed.toLocaleString()} probes failed. `
              : ""}
            {objective.explanation}
          </p>
          <p className="mt-1 flex flex-wrap items-center gap-x-4">
            <StatusPill tone={objective.tone} label={objective.stateLabel} />
          </p>
        </div>
      </div>
      <UptimeHistory key={name} result={result} window={configured.window} now={now} />
      <HowWeCount objective={objective} />
    </section>
  )
}

/** What is left of the failures the goal allows. Past the goal, a percentage below zero says nothing, so count how far past. */
function roomForFailure(left: number): string {
  if (left >= 0) return `${percentage(left)} of the room for failure is left.`
  return `The room for failure is used up, ${((100 - left) / 100).toLocaleString(undefined, { maximumFractionDigits: 1 })} times over.`
}

/** Everything behind the figure, for whoever wants to check it. */
function HowWeCount({ objective: { definition, check, configured, result, observed } }: { objective: Objective }) {
  const first = Number(result?.firstObservedAt ?? 0)
  return (
    <details className="group mt-2 lg:pl-11">
      <summary className="inline-block cursor-pointer list-none text-note font-medium text-(--text-link) hover:underline pointer-coarse:py-3 [&::-webkit-details-marker]:hidden">
        How we count
      </summary>
      <div className="grid gap-x-10 gap-y-5 pt-3 lg:grid-cols-2">
        <div>
          <Facts
            items={[
              { label: "Probes", value: `every ${definition.interval || "30s"}, over ${configured.window}` },
              ...(result
                ? [
                    {
                      label: "Seen",
                      value: `${result.healthy} good, ${result.unhealthy} failed, ${result.unknown} missed or invalid`,
                    },
                    { label: "Watched", value: `${percentage(result.windowCoveragePercentage)} of the window, ${percentage(result.coveragePercentage)} since it began` },
                  ]
                : []),
              ...(observed ? [{ label: "Burn", value: `${Number(result!.burnRate.toFixed(2))} times the rate the goal allows` }] : []),
              ...(first ? [{ label: "Watching since", value: new Date(first * 1000).toLocaleString() }] : []),
              ...(check?.checkedAt
                ? [
                    {
                      label: "Last answer",
                      value: `${check.durationMillis} ms${check.httpStatusCode ? `, HTTP ${check.httpStatusCode}` : ""}, at ${new Date(Number(check.checkedAt) * 1000).toLocaleTimeString()}`,
                    },
                  ]
                : []),
            ]}
          />
          <p className="mt-3 max-w-[60ch] text-note text-muted-foreground">
            Time nobody watched is unknown, never counted as up. The room for failure uses the whole window, so a new monitor&apos;s figure
            can still move. Past uptime does not replace the current check and never causes a rollback.
          </p>
        </div>
        {result?.timeline.length ? (
          <div className="max-h-64 overflow-auto">
            <table className="w-full text-left text-note tabular-nums">
              <caption className="sr-only">Availability observations grouped by time</caption>
              <thead className="sticky top-0 bg-background text-muted-foreground">
                <tr>
                  {["Period starting", "Good", "Failed", "Unknown"].map((label) => (
                    <th key={label} scope="col" className="h-9 border-b border-rule-strong pr-4 font-medium last:pr-0">
                      {label}
                    </th>
                  ))}
                </tr>
              </thead>
              <tbody>
                {[...result.timeline].reverse().map((bucket) => (
                  <tr key={bucket.startedAt.toString()} className="border-b border-rule last:border-b-0">
                    <td className="py-2 pr-4">{new Date(Number(bucket.startedAt) * 1000).toLocaleString()}</td>
                    <td className="py-2 pr-4">{bucket.healthy.toString()}</td>
                    <td className="py-2 pr-4">{bucket.unhealthy.toString()}</td>
                    <td className="py-2">{bucket.unknown.toString()}</td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        ) : null}
      </div>
    </details>
  )
}

"use client"

import Link from "next/link"

import { Section } from "@/components/line/section"
import { ConsoleButton } from "@/components/ui/console-button"
import { StatusPill } from "@/components/ui/status-chip"
import {
  RolloutVerdict,
  WaveBreakerState,
  type RolloutGuardStatus,
  type RolloutSignalDelta,
  type WaveBreaker,
} from "@/gen/paprika/stream/v1/stream_pb"
import { insightsAlertsHref } from "@/lib/insights-link"
import type { StatusTone } from "@/lib/status-tone"
import { cn } from "@/lib/utils"
import { applicationHealthHref, Nothing, plural, TextButton, textLinkClass } from "./parts"
import { RelativeAge } from "./relative-age"

export function verdict(value: RolloutVerdict): { tone: StatusTone; label: string } {
  if (value === RolloutVerdict.ROLLBACK) return { tone: "failed", label: "Sending it back" }
  if (value === RolloutVerdict.HOLD) return { tone: "degraded", label: "Holding" }
  if (value === RolloutVerdict.HEALTHY) return { tone: "healthy", label: "Fine so far" }
  return { tone: "unknown", label: "Still comparing" }
}

interface GuardActions {
  busyAction: string | null
  onInspectCapsule: (capsuleId: string) => void
}

/** New versions compared with the ones they replace, and the stops that keep trouble from spreading. */
export function RolloutGuardView({ guards, breakers, onResetBreaker, ...actions }: {
  guards: readonly RolloutGuardStatus[]
  breakers: readonly WaveBreaker[]
  onResetBreaker: (breakerId: string) => void
} & GuardActions) {
  return (
    <div className="flex flex-col gap-8 pt-5">
      {breakers.length > 0 ? (
        <section aria-label="Stopped rollouts">
          <h2 className="font-cond text-board leading-7 font-semibold">Stopped</h2>
          <ul>{breakers.map((breaker) => <BreakerRow key={breaker.id} breaker={breaker} onReset={onResetBreaker} {...actions} />)}</ul>
        </section>
      ) : null}
      {guards.length === 0 ? (
        <Section title={breakers.length > 0 ? "New against old" : undefined} className={cn(breakers.length === 0 && "border-t-0 pt-0")}>
          <Nothing>No canary is running. When one starts, its logs, failures, traces and metrics are compared with the version it replaces.</Nothing>
        </Section>
      ) : guards.map((guard) => <Guard key={guard.id} guard={guard} {...actions} />)}
    </div>
  )
}

function BreakerRow({ breaker, busyAction, onInspectCapsule, onReset }: { breaker: WaveBreaker; onReset: (breakerId: string) => void } & GuardActions) {
  const stopped = breaker.state === WaveBreakerState.TRIPPED
  const busy = busyAction === `wave-reset:${breaker.id}`
  return (
    <li className="flex flex-wrap items-start gap-x-6 gap-y-2 border-b border-rule py-3 last:border-b-0">
      <div className="min-w-0 flex-[1_1_24rem]">
        <p className="flex flex-wrap items-baseline gap-x-3">
          <span className="font-cond text-[20px] leading-6 font-semibold [overflow-wrap:anywhere]">{breaker.scopeKey}</span>
          <StatusPill tone={stopped ? "failed" : "pending"} label={stopped ? "Stopped" : "Let go on"} />
          <span className="text-note text-muted-foreground">{breaker.triggerSource}<RelativeAge ms={breaker.updatedAtMs} prefix=", " /></span>
        </p>
        <p className="mt-1">{breaker.reason}</p>
        <p className="mt-0.5 text-note text-(--text-secondary)">
          {[
            breaker.affectedClusters.length > 0 && `Trouble on ${breaker.affectedClusters.join(", ")}.`,
            breaker.protectedClusters.length > 0 && `Kept away from ${breaker.protectedClusters.join(", ")}.`,
            !stopped && breaker.resetBy && `Let go on by ${breaker.resetBy}: ${breaker.resetReason}`,
          ].filter(Boolean).join(" ")}
        </p>
      </div>
      <div className="flex flex-wrap items-center gap-x-5 gap-y-1">
        {breaker.namespace && breaker.application ? <ApplicationLinks namespace={breaker.namespace} name={breaker.application} /> : null}
        {breaker.capsuleId ? <TextButton onClick={() => onInspectCapsule(breaker.capsuleId)}>Open recording</TextButton> : null}
        {stopped ? <ConsoleButton disabled={busy} onClick={() => onReset(breaker.id)}>{busy ? "Letting it go on" : "Let it go on"}</ConsoleButton> : null}
      </div>
    </li>
  )
}

function ApplicationLinks({ namespace, name }: { namespace: string; name: string }) {
  return (
    <>
      <Link href={applicationHealthHref(namespace, name)} prefetch={false} className={textLinkClass}>Application</Link>
      <Link href={insightsAlertsHref({ namespace, name })} prefetch={false} className={textLinkClass}>Alerts</Link>
    </>
  )
}

function Guard({ guard, onInspectCapsule }: { guard: RolloutGuardStatus } & GuardActions) {
  const { tone, label } = verdict(guard.verdict)
  return (
    <Section aria-label={`${guard.application} in ${guard.namespace}`} title={guard.application} meta={<StatusPill tone={tone} label={label} />}>
      <p className="text-(--text-secondary)">
        {[
          guard.namespace,
          guard.cluster,
          guard.canaryRevision && `new version ${guard.canaryRevision}`,
          guard.canaryWeight > 0 && `${guard.canaryWeight}% of requests`,
        ].filter(Boolean).join(", ")}.{" "}
        <b className={cn("font-semibold", guard.score < 50 ? "text-status-failed-text" : guard.score < 80 ? "text-status-degraded-text" : "text-foreground")}>{guard.score.toFixed(0)} of 100</b> against the old one.
      </p>
      {guard.reasons.length > 0 ? <p className={cn("mt-1 font-medium", tone === "failed" ? "text-status-failed-text" : "text-status-degraded-text")}>{guard.reasons.join(". ")}</p> : null}
      {guard.delta ? <Comparison delta={guard.delta} /> : null}
      <div className="mt-2 flex flex-wrap gap-x-5 gap-y-1">
        <ApplicationLinks namespace={guard.namespace} name={guard.application} />
        <Link href={`/dashboard/rollouts/detail/?namespace=${encodeURIComponent(guard.namespace)}&name=${encodeURIComponent(guard.rolloutName || `${guard.application}-rollout`)}`} prefetch={false} className={textLinkClass}>Rollout</Link>
        {guard.capsuleId ? <TextButton onClick={() => onInspectCapsule(guard.capsuleId)}>Open recording</TextButton> : null}
      </div>
    </Section>
  )
}

/** The two versions side by side. A reading that did not come says so. */
function Comparison({ delta }: { delta: RolloutSignalDelta }) {
  const took = (ms: number) => (ms > 0 ? `${Math.round(ms)} ms` : "No reading")
  const novel = delta.novelCanaryLogTemplates.length
  const rows = [
    { name: "Errors in the logs", fresh: delta.canaryLogErrors, old: delta.stableLogErrors, worse: delta.canaryLogErrors > delta.stableLogErrors },
    { name: "New kinds of log line", fresh: novel, old: "", worse: novel > 0 },
    { name: "Failures in Kubernetes", fresh: delta.canaryK8sFailures, old: delta.stableK8sFailures, worse: delta.canaryK8sFailures > delta.stableK8sFailures },
    { name: "Time to answer", fresh: took(delta.canaryTraceLatencyMs), old: took(delta.stableTraceLatencyMs), worse: false },
    { name: "Failed traces", fresh: delta.canaryTraceErrors, old: delta.stableTraceErrors, worse: delta.canaryTraceErrors > delta.stableTraceErrors },
    { name: "Furthest metric from usual", fresh: `${delta.canaryMetricMaxZ.toFixed(1)}σ`, old: `${delta.stableMetricMaxZ.toFixed(1)}σ`, worse: delta.canaryMetricMaxZ >= 3 },
  ]
  return (
    <>
      <table className="mt-3 w-full max-w-[640px] text-left tabular-nums">
        <thead className="text-note text-muted-foreground"><tr className="border-b border-rule-strong"><th scope="col" className="py-1.5 font-medium">Compared</th><th scope="col" className="py-1.5 text-right font-medium">New</th><th scope="col" className="py-1.5 text-right font-medium">Old</th></tr></thead>
        <tbody>
          {rows.map((row) => (
            <tr key={row.name} className="border-b border-rule last:border-b-0">
              <th scope="row" className="py-2 font-normal">{row.name}</th>
              <td className={cn("py-2 text-right", row.worse && "font-semibold text-status-failed-text")}>{row.fresh}</td>
              <td className="py-2 text-right text-(--text-secondary)">{row.old}</td>
            </tr>
          ))}
        </tbody>
      </table>
      {novel > 0 ? (
        <ul aria-label="New kinds of log line" className="mt-1 text-note text-(--text-secondary)">
          {delta.novelCanaryLogTemplates.slice(0, 3).map((line) => (
            <li key={line.hash} className="[overflow-wrap:anywhere]">{plural(line.count, "time")}: <span className="font-mono text-meta">{line.sample}</span></li>
          ))}
        </ul>
      ) : null}
    </>
  )
}

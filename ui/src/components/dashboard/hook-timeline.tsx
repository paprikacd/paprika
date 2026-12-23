"use client"

import { useMemo } from "react"
import { Track } from "@/components/dashboard/application-parts"
import { Station, type StationState } from "@/components/line/station"
import { StatusPill } from "@/components/ui/status-chip"
import type { HookStatus } from "@/gen/paprika/v1/api_pb"
import type { StatusTone } from "@/lib/status-tone"

const PHASE_ORDER = ["PreSync", "Sync", "PostSync", "SyncFail"] as const

export interface HookWaveGroup {
  wave: number
  hooks: HookStatus[]
}

export interface HookPhaseGroup {
  phase: string
  tone: StatusTone
  waves: HookWaveGroup[]
  totalCount: number
  succeededCount: number
  failedCount: number
  runningCount: number
}

function hookTone(status: string): StatusTone {
  switch (status) {
    case "Succeeded":
      return "healthy"
    case "Failed":
    case "Terminated":
      return "failed"
    case "Running":
      return "progressing"
    default:
      return "unknown"
  }
}

function phaseAggregateTone(hooks: readonly HookStatus[]): StatusTone {
  if (hooks.length === 0) return "unknown"
  if (hooks.some((h) => h.status === "Failed" || h.status === "Terminated")) return "failed"
  if (hooks.some((h) => h.status === "Running")) return "progressing"
  if (hooks.every((h) => h.status === "Succeeded")) return "healthy"
  return "unknown"
}

function phaseRank(phase: string): number {
  const index = PHASE_ORDER.indexOf(phase as (typeof PHASE_ORDER)[number])
  return index === -1 ? PHASE_ORDER.length : index
}

function formatUnixSeconds(value: bigint | undefined): string {
  if (!value || value === BigInt(0)) return "Not recorded"
  const date = new Date(Number(value) * 1000)
  return Number.isNaN(date.getTime()) ? "Not recorded" : date.toLocaleString()
}

export function formatHookDuration(startedAt?: bigint, completedAt?: bigint, status?: string): string {
  if (!startedAt || startedAt === BigInt(0)) return ""
  if (!completedAt || completedAt === BigInt(0)) {
    return status === "Running" ? "running" : ""
  }
  const diffSec = Math.max(0, Number(completedAt - startedAt))
  if (diffSec < 60) return `${diffSec}s`
  const mins = Math.floor(diffSec / 60)
  const secs = diffSec % 60
  if (mins < 60) return secs > 0 ? `${mins}m ${secs}s` : `${mins}m`
  const hours = Math.floor(mins / 60)
  const remMins = mins % 60
  return remMins > 0 ? `${hours}h ${remMins}m` : `${hours}h`
}

/**
 * Group hook executions into ordered lifecycle phases (PreSync -> Sync -> PostSync -> SyncFail)
 * and ascending sync waves within each phase.
 */
export function groupHooksByPhaseAndWave(hooks: readonly HookStatus[]): HookPhaseGroup[] {
  if (hooks.length === 0) return []

  const byPhase = new Map<string, HookStatus[]>()
  for (const hook of hooks) {
    const phase = hook.phase || "Sync"
    const bucket = byPhase.get(phase)
    if (bucket) bucket.push(hook)
    else byPhase.set(phase, [hook])
  }

  const phases = [...byPhase.keys()].sort((a, b) => {
    const diff = phaseRank(a) - phaseRank(b)
    return diff !== 0 ? diff : a.localeCompare(b)
  })

  return phases.map((phase) => {
    const items = [...(byPhase.get(phase) ?? [])].sort((a, b) => {
      const waveDiff = (a.syncWave ?? 0) - (b.syncWave ?? 0)
      if (waveDiff !== 0) return waveDiff
      const startDiff = Number((a.startedAt ?? BigInt(0)) - (b.startedAt ?? BigInt(0)))
      if (startDiff !== 0) return startDiff
      return `${a.kind}/${a.name}`.localeCompare(`${b.kind}/${b.name}`)
    })

    const byWave = new Map<number, HookStatus[]>()
    for (const item of items) {
      const wave = item.syncWave ?? 0
      const bucket = byWave.get(wave)
      if (bucket) bucket.push(item)
      else byWave.set(wave, [item])
    }

    const waves: HookWaveGroup[] = [...byWave.entries()]
      .sort(([a], [b]) => a - b)
      .map(([wave, waveHooks]) => ({ wave, hooks: waveHooks }))

    return {
      phase,
      tone: phaseAggregateTone(items),
      waves,
      totalCount: items.length,
      succeededCount: items.filter((h) => h.status === "Succeeded").length,
      failedCount: items.filter((h) => h.status === "Failed" || h.status === "Terminated").length,
      runningCount: items.filter((h) => h.status === "Running").length,
    }
  })
}

const PHASE_NAMES: Record<string, string> = {
  PreSync: "Before",
  Sync: "Sync",
  PostSync: "After",
  SyncFail: "If it fails",
}

const PHASE_STATION: Partial<Record<StatusTone, StationState>> = {
  healthy: "done",
  progressing: "live",
  failed: "fail",
}

/** The jobs around a release, as a short line of their own, then one by one. */
export function HookTimeline({ hooks }: { hooks: readonly HookStatus[] }) {
  const groups = useMemo(() => groupHooksByPhaseAndWave(hooks), [hooks])
  if (groups.length === 0) return null

  return (
    <section aria-label="Hook and sync-wave timeline" className="pt-2">
      <ol aria-label="Hook phase progression" className="flex list-none">
        {groups.map((group, index) => (
          <li key={group.phase} className="min-w-0 flex-1 last:flex-none">
            <div className="flex items-center">
              <Station state={PHASE_STATION[group.tone] ?? "next"} />
              {index < groups.length - 1 ? (
                <Track kind={group.tone === "healthy" ? "done" : "ahead"} className="flex-1" />
              ) : null}
            </div>
            <span className="block pt-2 font-cond text-[17px] leading-[22px] font-semibold" title={group.phase}>
              {PHASE_NAMES[group.phase] ?? group.phase}
            </span>
            <span className="block text-note text-(--text-secondary)">
              {group.succeededCount} of {group.totalCount}
            </span>
          </li>
        ))}
      </ol>

      <ol className="mt-3 list-none">
        {groups.map((group) => {
          const showWaves = group.waves.length > 1 || group.waves.some((w) => w.wave !== 0)
          return (
            <li key={group.phase} className="border-t border-rule pt-2.5 pb-1" data-testid={`hook-phase-${group.phase}`}>
              <p className="text-note text-muted-foreground">
                {group.phase}: {group.succeededCount} of {group.totalCount} succeeded
                {group.failedCount > 0 ? `, ${group.failedCount} failed` : ""}
                {group.runningCount > 0 ? `, ${group.runningCount} running` : ""}
              </p>
              {group.waves.map((waveGroup) => (
                <div key={waveGroup.wave}>
                  {showWaves ? <p className="pt-2 text-note font-medium">Wave {waveGroup.wave}</p> : null}
                  <ul className="list-none">
                    {waveGroup.hooks.map((hook) => {
                      const duration = formatHookDuration(hook.startedAt, hook.completedAt, hook.status)
                      return (
                        <li key={`${hook.kind}/${hook.namespace}/${hook.name}`} className="py-2">
                          <div className="flex flex-wrap items-center gap-x-3 gap-y-0.5">
                            <span className="mr-auto min-w-0 font-cond text-[17px] leading-[22px] font-semibold break-words">
                              {hook.name}
                            </span>
                            <StatusPill
                              tone={hookTone(hook.status)}
                              label={[hook.status || "Unknown", duration === "running" ? "" : duration].filter(Boolean).join(", ")}
                            />
                          </div>
                          <p className="text-note text-(--text-secondary)">
                            {hook.kind}
                            {hook.namespace ? ` in ${hook.namespace}` : ""}. {hook.message || "It left no message."}
                          </p>
                          <p className="text-note text-muted-foreground tabular-nums">
                            Started {formatUnixSeconds(hook.startedAt)}, finished {formatUnixSeconds(hook.completedAt)}
                          </p>
                        </li>
                      )
                    })}
                  </ul>
                </div>
              ))}
            </li>
          )
        })}
      </ol>
    </section>
  )
}

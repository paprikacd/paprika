"use client"

import { useMemo } from "react"
import { StatusGlyph, StatusPill } from "@/components/ui/status-chip"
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

export function HookTimeline({ hooks }: { hooks: readonly HookStatus[] }) {
  const groups = useMemo(() => groupHooksByPhaseAndWave(hooks), [hooks])

  if (groups.length === 0) return null

  return (
    <section aria-label="Hook and sync-wave timeline" className="space-y-3 pt-1">
      <div className="flex flex-wrap items-center justify-between gap-2">
        <h4 className="font-cond text-label font-semibold tracking-[0.06em] uppercase">
          Hook &amp; sync-wave timeline
        </h4>
        <ol
          aria-label="Hook phase progression"
          className="flex flex-wrap items-center gap-1.5 list-none"
        >
          {groups.map((group, index) => (
            <li key={group.phase} className="inline-flex items-center gap-1.5">
              {index > 0 ? (
                <span aria-hidden className="font-mono text-meta text-neutral-500">
                  →
                </span>
              ) : null}
              <span className="inline-flex items-center gap-1 rounded-[2px] border border-rule bg-inset px-1.5 py-0.5 font-mono text-meta">
                <StatusGlyph tone={group.tone} label={`${group.phase} ${group.tone}`} className="size-3" />
                <span>{group.phase}</span>
                <span className="text-neutral-600">
                  {group.succeededCount}/{group.totalCount}
                </span>
              </span>
            </li>
          ))}
        </ol>
      </div>

      <ol className="space-y-3 list-none">
        {groups.map((group) => {
          const showWaveHeaders =
            group.waves.length > 1 || group.waves.some((w) => w.wave !== 0)

          return (
            <li
              key={group.phase}
              className="border border-rule bg-card"
              data-testid={`hook-phase-${group.phase}`}
            >
              <div className="flex flex-wrap items-center justify-between gap-2 border-b border-rule-soft bg-inset px-3 py-1.5">
                <div className="flex items-center gap-2">
                  <StatusGlyph
                    tone={group.tone}
                    label={`${group.phase} status`}
                    className="size-3.5"
                  />
                  <span className="font-cond text-label font-semibold">{group.phase}</span>
                </div>
                <span className="font-mono text-meta text-muted-foreground">
                  {group.succeededCount}/{group.totalCount} succeeded
                  {group.failedCount > 0 ? ` · ${group.failedCount} failed` : ""}
                  {group.runningCount > 0 ? ` · ${group.runningCount} running` : ""}
                </span>
              </div>

              <div className="divide-y divide-rule-soft">
                {group.waves.map((waveGroup) => (
                  <div key={`${group.phase}-wave-${waveGroup.wave}`} className="px-3 py-2.5">
                    {showWaveHeaders ? (
                      <p className="mb-2 inline-flex items-center rounded-[2px] border border-rule bg-inset px-1.5 py-0.5 font-mono text-meta text-neutral-700">
                        Wave {waveGroup.wave}
                      </p>
                    ) : null}
                    <ul className="space-y-2 list-none">
                      {waveGroup.hooks.map((hook) => {
                        const duration = formatHookDuration(
                          hook.startedAt,
                          hook.completedAt,
                          hook.status,
                        )
                        return (
                          <li
                            key={`${hook.phase}/${hook.syncWave ?? 0}/${hook.kind}/${hook.namespace}/${hook.name}`}
                            className="border-l-2 border-rule-strong pl-3"
                          >
                            <div className="flex flex-wrap items-center gap-2">
                              <span className="font-mono text-meta text-foreground">
                                {hook.kind}/{hook.name}
                              </span>
                              {hook.namespace ? (
                                <span className="font-mono text-meta text-muted-foreground">
                                  ns/{hook.namespace}
                                </span>
                              ) : null}
                              {!showWaveHeaders && (hook.syncWave ?? 0) !== 0 ? (
                                <span className="rounded-[2px] border border-rule bg-inset px-1 py-px font-mono text-meta text-neutral-700">
                                  Wave {hook.syncWave}
                                </span>
                              ) : null}
                              <StatusPill
                                tone={hookTone(hook.status)}
                                label={hook.status || "Unknown"}
                              />
                              {duration ? (
                                <span className="ml-auto font-mono text-meta text-muted-foreground tabular-nums">
                                  {duration}
                                </span>
                              ) : null}
                            </div>
                            <p className="mt-1 text-note text-muted-foreground">
                              {hook.message || "No hook message reported."}
                            </p>
                            <p className="mt-1 font-mono text-meta text-muted-foreground">
                              Started {formatUnixSeconds(hook.startedAt)} · Finished{" "}
                              {formatUnixSeconds(hook.completedAt)}
                            </p>
                          </li>
                        )
                      })}
                    </ul>
                  </div>
                ))}
              </div>
            </li>
          )
        })}
      </ol>
    </section>
  )
}

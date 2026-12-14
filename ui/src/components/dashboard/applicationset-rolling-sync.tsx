"use client"

import Link from "next/link"
import { Layers, Clock3 } from "lucide-react"

import { Card, CardContent, CardHeader, CardTitle } from "@/components/ui/card"
import { StatusPill } from "@/components/ui/status-chip"
import type { ApplicationSet, RollingSyncProgress } from "@/gen/paprika/v1/api_pb"

export interface ParsedAppRef {
  namespace: string
  name: string
  display: string
}

export function isRollingSyncActive(progress?: RollingSyncProgress): boolean {
  if (!progress) return false
  return (
    progress.step > 0 ||
    progress.pending.length > 0 ||
    progress.waitingFor.trim() !== ""
  )
}

export function parseAppRef(raw: string, fallbackNamespace: string): ParsedAppRef {
  const trimmed = raw.trim()
  const slash = trimmed.indexOf("/")
  if (slash > 0 && slash < trimmed.length - 1) {
    return {
      namespace: trimmed.slice(0, slash),
      name: trimmed.slice(slash + 1),
      display: trimmed,
    }
  }
  return {
    namespace: fallbackNamespace,
    name: trimmed,
    display: trimmed,
  }
}

function appDetailHref(ref: ParsedAppRef): string {
  return `/dashboard/application/?namespace=${encodeURIComponent(ref.namespace)}&name=${encodeURIComponent(ref.name)}`
}

export function ApplicationSetRollingSync({
  applicationSet,
}: {
  applicationSet: ApplicationSet
}) {
  const progress = applicationSet.rollingSync
  const active = isRollingSyncActive(progress)

  return (
    <Card data-testid="applicationset-rolling-sync">
      <CardHeader className="pb-2">
        <div className="flex flex-wrap items-center justify-between gap-2">
          <CardTitle className="flex items-center gap-2 text-lg">
            <Layers className="h-5 w-5" aria-hidden="true" />
            Progressive Sync (RollingSync)
          </CardTitle>
          {active && progress ? (
            <StatusPill
              tone={progress.waitingFor ? "degraded" : "progressing"}
              label={
                progress.waitingFor
                  ? `Step ${progress.step} · Health-gated`
                  : `Step ${progress.step} · In progress`
              }
            />
          ) : (
            <StatusPill tone="healthy" label="Idle" />
          )}
        </div>
      </CardHeader>
      <CardContent className="space-y-4">
        {!active || !progress ? (
          <p className="text-sm text-muted-foreground">
            No RollingSync wave is currently active. When progressive sync steps are configured and
            triggered, the active wave, health gate, and pending applications appear here.
          </p>
        ) : (
          <>
            <div className="grid gap-3 sm:grid-cols-3">
              <div className="rounded-[2px] border border-rule bg-inset px-3 py-2">
                <p className="font-mono text-meta tracking-[0.08em] text-muted-foreground uppercase">
                  Active step
                </p>
                <p className="mt-1 font-mono text-lg font-semibold tabular-nums">
                  Step {progress.step}
                </p>
              </div>
              <div className="rounded-[2px] border border-rule bg-inset px-3 py-2">
                <p className="font-mono text-meta tracking-[0.08em] text-muted-foreground uppercase">
                  Pending apps
                </p>
                <p className="mt-1 font-mono text-lg font-semibold tabular-nums">
                  {progress.pending.length}
                </p>
              </div>
              <div className="rounded-[2px] border border-rule bg-inset px-3 py-2">
                <p className="font-mono text-meta tracking-[0.08em] text-muted-foreground uppercase">
                  Health gate
                </p>
                <p className="mt-1 truncate font-mono text-sm font-semibold">
                  {progress.waitingFor || "Clear"}
                </p>
              </div>
            </div>

            {progress.waitingFor ? (
              <div className="flex flex-wrap items-center justify-between gap-2 rounded-[2px] border border-status-degraded-line bg-status-degraded-fill px-3 py-2.5 text-sm">
                <div className="flex items-center gap-2 text-status-degraded-text">
                  <Clock3 className="h-4 w-4 shrink-0" aria-hidden="true" />
                  <span>
                    Waiting for{" "}
                    <strong className="font-mono">{progress.waitingFor}</strong> to report
                    Healthy before advancing past step {progress.step}.
                  </span>
                </div>
                {(() => {
                  const ref = parseAppRef(progress.waitingFor, applicationSet.namespace)
                  return (
                    <Link
                      href={appDetailHref(ref)}
                      className="font-mono text-xs font-semibold text-primary underline-offset-2 hover:underline"
                    >
                      Inspect {ref.display}
                    </Link>
                  )
                })()}
              </div>
            ) : null}

            <div>
              <h3 className="font-cond text-label font-semibold tracking-[0.06em] uppercase text-muted-foreground">
                Pending applications ({progress.pending.length})
              </h3>
              {progress.pending.length === 0 ? (
                <p className="mt-1.5 text-sm text-muted-foreground">
                  All applications in step {progress.step} have been dispatched.
                </p>
              ) : (
                <ul className="mt-2 divide-y divide-rule-soft border border-rule bg-card list-none">
                  {progress.pending.map((entry) => {
                    const ref = parseAppRef(entry, applicationSet.namespace)
                    const isGate = progress.waitingFor === entry
                    return (
                      <li
                        key={entry}
                        className="flex flex-wrap items-center justify-between gap-2 px-3 py-2 text-sm"
                      >
                        <Link
                          href={appDetailHref(ref)}
                          className="font-mono text-xs font-medium text-foreground hover:text-primary hover:underline"
                        >
                          {ref.display}
                        </Link>
                        <StatusPill
                          tone={isGate ? "degraded" : "progressing"}
                          label={isGate ? "Gating step" : "Queued"}
                        />
                      </li>
                    )
                  })}
                </ul>
              )}
            </div>
          </>
        )}
      </CardContent>
    </Card>
  )
}

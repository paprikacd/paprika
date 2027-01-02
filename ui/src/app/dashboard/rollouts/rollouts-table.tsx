"use client"

import Link from "next/link"

import { ActionMenu } from "@/components/ui/action-menu"
import { StatusPill } from "@/components/ui/status-chip"
import type { Rollout } from "@/gen/paprika/v1/api_pb"
import { prefetchRolloutDetail } from "@/lib/prefetch"
import { getBrowserQueryClient } from "@/lib/query-provider"
import { cn } from "@/lib/utils"

import { SETTLED_PHASES } from "./bluegreen-model"
import { canPromote, nextStepWeight } from "./rollout-model"
import type { RolloutConsoleClient } from "./rollout-queries"
import { rolloutStanding, strategyWord } from "./rollout-story"
import { StepBand } from "./step-band"

/** The rollouts the control plane keeps, one line each. */
export function RolloutsTable({
  rollouts,
  client,
  now,
  pending,
  run,
  statusId,
}: {
  rollouts: readonly Rollout[]
  client: RolloutConsoleClient
  now: number
  pending: string | null
  run: (key: string, label: string, call: () => Promise<unknown>) => Promise<void>
  statusId: string
}) {
  return (
    <table className="w-full table-fixed border-collapse text-label text-(--text-secondary)">
      <caption className="sr-only">Rollouts the control plane keeps.</caption>
      <thead>
        <tr className="border-b border-rule-strong">
          <RowHead>Rollout</RowHead>
          <RowHead className="hidden w-[21%] lg:table-cell">Moves</RowHead>
          <RowHead className="hidden w-[9%] md:table-cell">Kind</RowHead>
          <RowHead className="hidden w-[17%] md:table-cell">Traffic by step</RowHead>
          <RowHead className="w-[42%] sm:w-[24%] md:w-[18%]">How it stands</RowHead>
          <RowHead className="w-11 text-right">
            <span className="sr-only">Actions</span>
          </RowHead>
        </tr>
      </thead>
      <tbody>
        {rollouts.map((rollout) => (
          <Row
            key={`${rollout.namespace}/${rollout.name}`}
            rollout={rollout}
            client={client}
            now={now}
            pending={pending}
            run={run}
            statusId={statusId}
          />
        ))}
      </tbody>
    </table>
  )
}

function Row({
  rollout,
  client,
  now,
  pending,
  run,
  statusId,
}: {
  rollout: Rollout
  client: RolloutConsoleClient
  now: number
  pending: string | null
  run: (key: string, label: string, call: () => Promise<unknown>) => Promise<void>
  statusId: string
}) {
  const key = `${rollout.namespace}/${rollout.name}`
  const target = { namespace: rollout.namespace, name: rollout.name }
  const standing = rolloutStanding(rollout, now)
  const nextWeight = nextStepWeight(rollout)
  const moves = rollout.targetName
    ? `${rollout.targetKind ? `${rollout.targetKind}/` : ""}${rollout.targetName}`
    : ""
  return (
    <tr className="h-11 border-b border-rule last:border-b-0 hover:bg-inset">
      <th scope="row" className="py-1.5 pr-4 text-left font-normal">
        <span className="flex min-w-0 flex-wrap items-baseline gap-x-3">
          <Link
            href={`/dashboard/rollouts/detail/?namespace=${encodeURIComponent(rollout.namespace)}&name=${encodeURIComponent(rollout.name)}`}
            title={rollout.name}
            onMouseEnter={() =>
              prefetchRolloutDetail(getBrowserQueryClient(), rollout.namespace, rollout.name, {
                seedRollout: rollout,
              })
            }
            onFocus={() =>
              prefetchRolloutDetail(getBrowserQueryClient(), rollout.namespace, rollout.name, {
                seedRollout: rollout,
              })
            }
            className="min-w-0 truncate max-sm:wrap-anywhere max-sm:whitespace-normal font-cond text-[20px] leading-6 font-semibold text-foreground"
          >
            {rollout.name}
          </Link>
          <span className="text-note text-muted-foreground">{rollout.namespace}</span>
        </span>
        {/* What its own columns say on a wider screen. */}
        <span className="block truncate text-note text-muted-foreground md:hidden">
          {[strategyWord(rollout.strategyType), moves].filter(Boolean).join(", ")}
        </span>
      </th>
      <td className="hidden truncate py-1.5 pr-4 lg:table-cell" title={moves || undefined}>
        {moves || <span className="sr-only">Not reported</span>}
      </td>
      <td className="hidden py-1.5 pr-4 md:table-cell">
        {strategyWord(rollout.strategyType) || (
          <span className="sr-only">Not reported</span>
        )}
      </td>
      <td className="hidden py-1.5 pr-6 md:table-cell">
        <StepBand rollout={rollout} />
      </td>
      <td className="py-1.5 pr-2">
        <StatusPill
          tone={standing.tone}
          label={standing.label}
          className="max-w-full whitespace-normal"
        />
      </td>
      <td className="py-0.5 text-right">
        {SETTLED_PHASES.has(rollout.phase) ? null : (
          <ActionMenu
            label={`Actions for ${rollout.name}`}
            align="end"
            className="align-middle [&>button]:border-transparent [&>button]:bg-transparent [&>button:hover]:bg-inset"
            describedBy={statusId}
            disabled={pending !== null}
            onSelect={(item) => {
              if (item.id === "promote") {
                void run(`${key}:promote`, `Promote ${rollout.name}`, () =>
                  client.promoteRollout(target),
                )
              }
              if (item.id === "abort") {
                void run(`${key}:abort`, `Roll back ${rollout.name}`, () =>
                  client.abortRollout(target),
                )
              }
            }}
            groups={[
              ...(canPromote(rollout)
                ? [
                    {
                      id: "delivery",
                      items: [
                        {
                          id: "promote",
                          label:
                            nextWeight === undefined
                              ? "Promote"
                              : `Promote to ${nextWeight}%`,
                          description: "Moves it on to what comes next.",
                          shortcut: "P",
                        },
                      ],
                    },
                  ]
                : []),
              {
                id: "danger",
                items: [
                  {
                    id: "abort",
                    label: "Stop it and roll back",
                    description: "All traffic goes back to the version from before.",
                    shortcut: "A",
                    danger: true,
                  },
                ],
              },
            ]}
          />
        )}
      </td>
    </tr>
  )
}

export function RowHead({
  children,
  className,
}: {
  children: React.ReactNode
  className?: string
}) {
  return (
    <th
      scope="col"
      className={cn(
        "h-9 pr-4 text-left text-note font-medium whitespace-nowrap text-muted-foreground",
        className,
      )}
    >
      {children}
    </th>
  )
}

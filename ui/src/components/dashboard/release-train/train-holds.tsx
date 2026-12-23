"use client"

import Link from "next/link"

import { Section } from "@/components/line/section"
import { ConsoleButton, consoleButtonClass } from "@/components/ui/console-button"
import { StatusGlyph } from "@/components/ui/status-chip"
import type { ReleaseTrainPlanDetail } from "@/gen/paprika/v1/api_pb"
import { cn } from "@/lib/utils"

import { formatRevision, memberKey, trainHolds, type Hold } from "./model"

const SMALL = "h-[30px] px-[11px] text-note"

/** What keeps the train from being ready, worst thing about the plan first. */
export function TrainHolds({
  plan,
  refreshDisabled,
  onRefresh,
  onSelect,
}: {
  plan: ReleaseTrainPlanDetail
  refreshDisabled: boolean
  onRefresh: () => void
  onSelect: (key: string) => void
}) {
  const holds = trainHolds(plan)
  const stale = plan.planStale && plan.revision > 0
  return (
    <Section title="What holds it">
      {holds.length === 0 && !stale ? (
        <p className="py-2 text-label text-(--text-secondary)">
          {plan.members.length === 0
            ? "Nothing is on it yet."
            : "Nothing. Every release on it is ready and still what was pinned."}
        </p>
      ) : (
        <ul>
          {stale ? (
            <HoldRow
              hold={{
                key: "stale",
                tone: "degraded",
                title: "The pins are out of date",
                details: [
                  "What runs now is not what this revision pinned. Refreshing saves a new revision with the releases of today.",
                ],
              }}
              action={
                <ConsoleButton
                  disabled={refreshDisabled}
                  onClick={onRefresh}
                  className={SMALL}
                >
                  Refresh pins (rev {formatRevision(plan.revision + 1)})
                </ConsoleButton>
              }
            />
          ) : null}
          {holds.map((hold) => (
            <HoldRow
              key={hold.key}
              hold={hold}
              action={
                hold.workflowUrl ? (
                  <Link
                    href={hold.workflowUrl}
                    className={cn(consoleButtonClass(), SMALL)}
                  >
                    Open
                  </Link>
                ) : hold.member ? (
                  <ConsoleButton
                    aria-label={`Look at ${hold.member.pinned?.name}`}
                    onClick={() => hold.member && onSelect(memberKey(hold.member))}
                    className={SMALL}
                  >
                    Look
                  </ConsoleButton>
                ) : null
              }
            />
          ))}
        </ul>
      )}
    </Section>
  )
}

function HoldRow({ hold, action }: { hold: Hold; action: React.ReactNode }) {
  return (
    <li className="flex items-start gap-2.5 border-b border-rule py-2 last:border-b-0">
      <StatusGlyph tone={hold.tone} className="mt-1" />
      <div className="min-w-0 flex-1">
        <h3 className="font-cond text-count leading-6 font-semibold break-words">
          {hold.title}
        </h3>
        {hold.details.map((detail, index) => (
          <p
            key={index}
            className="text-note leading-[18px] break-words text-(--text-secondary)"
          >
            {detail}
          </p>
        ))}
        {hold.code ? (
          <p className="font-mono text-meta text-muted-foreground">{hold.code}</p>
        ) : null}
      </div>
      {action}
    </li>
  )
}

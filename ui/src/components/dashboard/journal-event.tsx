"use client"

import Link from "next/link"
import { useState } from "react"

import { Nothing, TEXT_LINK, TextTabs, counted } from "@/components/dashboard/application-parts"
import { categoryLabel, causesOf, clockShort, moment, retentionWords, statusLabel } from "@/components/dashboard/journal-words"
import { Facts } from "@/components/line/section"
import { consoleButtonClass } from "@/components/ui/console-button"
import { CopyField } from "@/components/ui/copy-field"
import { StatusPill } from "@/components/ui/status-chip"
import { ExecutionJournalEventCategory, type ExecutionJournalEvent } from "@/gen/paprika/v1/api_pb"
import { cn } from "@/lib/utils"

/** One event read closely: what it was, what it touched, how it was written down, and what led to it. */
export function JournalEvent({
  event,
  events,
  namespace,
  name,
  configId,
  targetLabel,
  onSelect,
}: {
  event: ExecutionJournalEvent
  events: readonly ExecutionJournalEvent[]
  namespace: string
  name: string
  configId: string
  targetLabel: string
  onSelect: (eventId: string) => void
}) {
  const [part, setPart] = useState<"event" | "touched" | "record">("event")
  const target = [event.clusterLabel, event.targetNamespace].filter(Boolean).join(", ") || targetLabel
  const { resourceRef: object, linkedReceipt: receipt } = event
  const kept = object ? retentionWords(object.retentionState) : null
  const causes = causesOf(event, events)

  return (
    <section aria-label={event.title} data-testid="journal-event-inspector">
      <h2 className="font-cond text-[34px] leading-9 font-semibold tracking-[-0.4px] text-balance break-words">{event.title}</h2>
      <p className="pt-1.5 text-name leading-6 break-words text-(--text-secondary)">
        {event.resultSummary || statusLabel(event.status)}
        {event.detail ? `. ${event.detail}` : ""}
      </p>
      {event.category === ExecutionJournalEventCategory.APPROVAL ? (
        <Link
          href={`/dashboard/application/?${new URLSearchParams({ namespace, name, tab: "promotion" })}`}
          className={cn(consoleButtonClass(), "mt-3 h-[30px] px-[11px] text-note")}
        >
          Open promotion
        </Link>
      ) : null}
      {receipt ? (
        <Link
          href={`/dashboard/rollouts/detail/?namespace=${encodeURIComponent(receipt.rolloutNamespace)}&name=${encodeURIComponent(receipt.rolloutName)}`}
          title={receipt.receiptId}
          className={cn(consoleButtonClass(), "mt-3 h-[30px] px-[11px] text-note")}
        >
          Open rollout {receipt.rolloutName}
        </Link>
      ) : null}

      <TextTabs
        className="mt-5"
        label="What to see of this event"
        value={part}
        onValueChange={setPart}
        options={[
          { value: "event", label: "Event" },
          { value: "touched", label: "What it touched" },
          { value: "record", label: "The record" },
        ]}
      />
      <div className="pt-3">
        {part === "event" ? (
          <Facts
            items={[
              { label: "Happened", value: moment(event.occurredAtUnixMs) },
              { label: "Written down", value: `${moment(event.recordedAtUnixMs)}, number ${Number(event.ingestionSeq)}` },
              { label: "Kind", value: `${categoryLabel(event.category)}, ${statusLabel(event.status).toLowerCase()}` },
              ...(event.releaseName ? [{ label: "Release", value: event.releaseName }] : []),
              { label: "About", value: target ? `${name}, on ${target}` : name },
              ...(event.actor ? [{ label: "By", value: event.actor }] : []),
              ...(event.operation ? [{ label: "Action", value: <Mono>{event.operation}</Mono> }] : []),
            ]}
          />
        ) : part === "touched" ? (
          !object && event.components.length === 0 && !event.manifestRef ? (
            <Nothing className="py-0">The record names nothing it touched.</Nothing>
          ) : (
            <>
              {object && kept ? (
                <div className="border-b border-rule pb-2.5">
                  <div className="flex flex-wrap items-baseline justify-between gap-x-3">
                    <span className="font-cond text-count leading-6 font-semibold break-all">{object.name}</span>
                    <StatusPill tone={kept.tone} label={kept.label} />
                  </div>
                  <p className="text-note text-(--text-secondary)">
                    {object.kind}
                    {object.namespace ? ` in ${object.namespace}` : ""}. {object.retentionDetail}
                  </p>
                </div>
              ) : null}
              {event.components.length ? (
                <ul>
                  {event.components.map((component) => (
                    <li key={component.name} className="border-b border-rule py-2">
                      <span className="font-medium">{component.name}</span>
                      {component.digest ? (
                        <CopyField value={component.digest} label={`${component.name} digest`} className="flex max-w-full justify-between" />
                      ) : (
                        <span className="block text-note text-muted-foreground">no digest reported</span>
                      )}
                    </li>
                  ))}
                </ul>
              ) : null}
              {event.manifestRef ? <Facts className="pt-2.5" items={[{ label: "Manifest", value: <Mono>{event.manifestRef}</Mono> }]} /> : null}
            </>
          )
        ) : (
          <>
            <dl>
              {(
                [
                  ["Event", event.eventId],
                  ["Attempt", event.attemptId],
                  ["Release", event.releaseUid],
                  ["Commit", event.revision],
                  ["Setup", event.configHash || event.configId || configId],
                  ["Receipt", receipt?.receiptId],
                ] as const
              ).map(([label, value]) =>
                value ? (
                  <div key={label} className="flex items-center gap-4 border-b border-rule py-1.5">
                    <dt className="w-16 flex-none text-muted-foreground">{label}</dt>
                    <dd className="min-w-0 flex-1">
                      <CopyField value={value} label={`${label.toLowerCase()} id`} className="flex w-full justify-between" />
                    </dd>
                  </div>
                ) : null,
              )}
            </dl>
            {event.configId || configId ? (
              <p className="pt-2.5 text-note text-(--text-secondary)">
                Setup <Mono>{event.configId || configId}</Mono>
              </p>
            ) : null}
          </>
        )}
      </div>
      {event.scopeNote ? <p className="pt-3 text-note text-muted-foreground">{event.scopeNote}</p> : null}

      {event.causalParentId ? (
        <>
          <h3 className="pt-6 font-cond text-count leading-6 font-semibold">What led to it</h3>
          {causes.length ? (
            <ol className="list-none pt-1">
              {[...causes].reverse().map((cause, index) => (
                <li key={cause.eventId} className="relative flex items-baseline gap-3 py-1 pl-6">
                  {index < causes.length - 1 ? <i aria-hidden="true" className="absolute top-3.5 -bottom-3.5 left-[5px] w-[3px] bg-line" /> : null}
                  <i aria-hidden="true" className="absolute top-2 left-0 size-[13px] rounded-full bg-line" />
                  <button type="button" onClick={() => onSelect(cause.eventId)} title={cause.eventId} className={cn(TEXT_LINK, "min-w-0 flex-1 text-foreground")}>
                    {cause.title}
                  </button>
                  <span className="text-note text-muted-foreground tabular-nums">{clockShort(cause.occurredAtUnixMs)}</span>
                </li>
              ))}
            </ol>
          ) : (
            <p className="pt-1 text-(--text-secondary)">
              Event <Mono>{event.causalParentId}</Mono>, which is not on this page.
            </p>
          )}
          {causes.length > 1 ? (
            <p className="pt-1 text-note text-muted-foreground">{counted(causes.length, "step")} from “{causes[0].title}”</p>
          ) : null}
        </>
      ) : null}
    </section>
  )
}

function Mono(props: React.ComponentProps<"span">) {
  return <span className="font-mono text-note break-all" {...props} />
}

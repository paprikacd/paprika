"use client"

import Link from "next/link"

import {
  SourceEventKind,
  SourceEventOutcome,
  type SourceEvent,
} from "@/gen/paprika/v1/api_pb"
import { cn } from "@/lib/utils"

import { formatAge, plural } from "./data-state"
import { BoardEmpty, More } from "./overview-board"
import { repositoryHref } from "./overview-links"

const KIND_WORDS: Record<SourceEventKind, string> = {
  [SourceEventKind.UNSPECIFIED]: "Source event",
  [SourceEventKind.GIT_PUSH]: "Git push",
  [SourceEventKind.GIT_TAG]: "Git tag",
  [SourceEventKind.OCI_PUSH]: "Image push",
  [SourceEventKind.S3_OBJECT]: "S3 object",
  [SourceEventKind.POLL_DETECTED]: "Found by polling",
  [SourceEventKind.MANUAL_SYNC]: "Sync by hand",
}

const OUTCOME_LABELS: Record<SourceEventOutcome, string> = {
  [SourceEventOutcome.UNSPECIFIED]: "recorded",
  [SourceEventOutcome.ACCEPTED]: "accepted",
  [SourceEventOutcome.NO_MATCH]: "matched nothing",
  [SourceEventOutcome.REJECTED]: "rejected",
  [SourceEventOutcome.FAILED]: "failed",
}

function isBadOutcome(outcome: SourceEventOutcome): boolean {
  return (
    outcome === SourceEventOutcome.REJECTED ||
    outcome === SourceEventOutcome.FAILED
  )
}

/** `fixture/source-primary`: the part of an address a person knows it by. */
export function sourceName(event: SourceEvent): string {
  const address = event.repositoryUrl.replace(/\.git$/, "").replace(/\/+$/, "")
  const parts = address.split(/[/:]/).filter(Boolean)
  return parts.slice(-2).join("/") || event.repository?.name || "unknown source"
}

/** `acme/checkout-api@9f3a1c2 → main`, with whichever parts the record has. */
export function eventReference(event: SourceEvent): string {
  const revision = event.commit?.shortRevision || ""
  const base = event.repositoryUrl || event.repository?.name || "unknown source"
  const head = revision ? `${base}@${revision}` : base
  return event.reference ? `${head} → ${event.reference}` : head
}

/**
 * What the event did downstream. The message is the recorder's own; the
 * fallback counts only the applications the record says it triggered, and says
 * "at least" when the record itself admits the list was truncated.
 */
export function eventEffect(event: SourceEvent): string {
  if (event.message) return event.message
  const count = event.triggeredApplicationCount
  if (count === 0) return OUTCOME_LABELS[event.outcome]
  const prefix = event.triggeredApplicationsTruncated ? "at least " : ""
  return `${OUTCOME_LABELS[event.outcome]}, started ${prefix}${count} ${plural(count, "application")}`
}

/** Names on the drawing; the rest are one click away. */
const SHOWN = 5

/**
 * What arrived from a source, at the head of the line, and what it set off.
 *
 * These are recorded events, not inferred ones: the list exists only when
 * `DATA_CLASS_SOURCE_EVENTS` reports a recorder, and it never guesses a push
 * from a revision that happens to have changed between polls.
 */
export function TriggersBoard({
  events,
  now,
}: {
  events: readonly SourceEvent[]
  now: number
}) {
  if (events.length === 0) {
    return <BoardEmpty>Nothing arrived in the last day.</BoardEmpty>
  }

  return (
    <>
      <ol aria-label="Latest source events" className="list-none">
        {events.slice(0, SHOWN).map((event, position) => (
          <li
            key={eventKey(event, position)}
            className="grid grid-cols-[3.25rem_minmax(0,1fr)] items-center text-note leading-[26px] pointer-coarse:leading-[44px]"
          >
            <span className="text-muted-foreground tabular-nums">
              {briefAge(event.receivedAtUnixMs, now)}
            </span>
            <span className="truncate">
              <Link
                href={repositoryHref(event.repository)}
                title={`${KIND_WORDS[event.kind]}. ${eventReference(event)}. ${eventEffect(event)}`}
                className="font-medium text-foreground"
              >
                {sourceName(event)}
              </Link>{" "}
              {isBadOutcome(event.outcome) ? (
                <span className="font-medium text-status-failed-text">
                  {OUTCOME_LABELS[event.outcome]}
                </span>
              ) : (
                <span className="text-note text-muted-foreground">
                  {event.commit?.shortRevision || shortReference(event.reference)}
                </span>
              )}
            </span>
          </li>
        ))}
      </ol>
      <More label="What each one set off">
        <ol className="list-none pt-1">
          {events.map((event, position) => (
            <li
              key={eventKey(event, position)}
              className="border-b border-rule py-2 text-note last:border-b-0"
            >
              <p className="flex justify-between gap-2">
                <span className="font-medium">{KIND_WORDS[event.kind]}</span>
                <span className="text-muted-foreground">
                  {formatAge(event.receivedAtUnixMs, now)} ago
                </span>
              </p>
              <p className="break-all text-(--text-secondary)">
                {eventReference(event)}
              </p>
              <p
                className={cn(
                  isBadOutcome(event.outcome)
                    ? "text-status-failed-text"
                    : "text-muted-foreground"
                )}
              >
                {eventEffect(event)}
              </p>
            </li>
          ))}
        </ol>
      </More>
    </>
  )
}

function eventKey(event: SourceEvent, position: number): string {
  return event.identity
    ? `${event.identity.namespace}/${event.identity.name}`
    : `${event.deliveryId}-${position}`
}

function shortReference(reference: string): string {
  return reference.replace(/^refs\/(heads|tags)\//, "")
}

/** The narrow column takes one unit: `2h`, not `2h 14m`. */
function briefAge(at: bigint, now: number): string {
  return formatAge(at, now).split(" ")[0]
}

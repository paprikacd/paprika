"use client"

import Link from "next/link"

import { consoleButtonClass } from "@/components/ui/console-button"
import { StatusGlyph } from "@/components/ui/status-chip"
import {
  FleetCapability,
  FleetConnectionState,
  FleetHealth,
  FleetRolloutState,
  FleetSyncState,
  type ApplicationSummary,
} from "@/gen/paprika/v1/api_pb"
import { fromApplicationSummary } from "@/lib/fleet-client"
import type { FleetQueryState } from "@/lib/fleet-query"
import { prefetchApplicationDetail } from "@/lib/prefetch"
import { getBrowserQueryClient } from "@/lib/query-provider"
import { healthTone } from "@/lib/status-tone"
import { cn } from "@/lib/utils"

import { BoardEmpty, BoardFootnote, More } from "./overview-board"
import { formatAge, plural } from "./data-state"
import {
  applicationHref,
  diffHref,
  inventoryHref,
  keyOf,
  repositoryHref,
} from "./overview-links"

/**
 * Why an application is on the list, said only in terms the fleet row can
 * substantiate.
 *
 * The fleet index derives a specific label from the application's conditions
 * and resource health, with the controller's own message as detail — that is
 * the most actionable thing to say. When the index has nothing to explain the
 * reason is composed from the states that are actually on the row. A shorter
 * true sentence beats a longer invented one.
 */
export function attentionReason(application: ApplicationSummary): string {
  if (application.attentionLabel) {
    return application.attentionDetail
      ? `${sentence(application.attentionLabel)} ${application.attentionDetail}`
      : application.attentionLabel
  }

  const parts: string[] = []

  if (application.repositoryConnection === FleetConnectionState.UNHEALTHY) {
    parts.push("Its source cannot be reached, so the last good sync stays")
  }

  switch (application.health) {
    case FleetHealth.FAILED:
      parts.push("Its workload is failing")
      break
    case FleetHealth.MISSING:
      parts.push(
        application.missingResourceCount > 0
          ? `${application.missingResourceCount} ${plural(application.missingResourceCount, "resource")} missing from the cluster`
          : "Resources missing from the cluster"
      )
      break
    case FleetHealth.DEGRADED:
      parts.push("Its health checks are failing")
      break
    case FleetHealth.PROGRESSING:
      parts.push("Still settling")
      break
    default:
      break
  }

  if (application.blockedGateCount > 0) {
    parts.push(
      application.blockedGateCount === 1
        ? "One approval is waiting"
        : `${application.blockedGateCount} approvals are waiting`
    )
  }

  if (
    application.rolloutState === FleetRolloutState.PAUSED &&
    application.blockedGateCount === 0
  ) {
    parts.push("Its rollout is paused")
  }

  if (application.sync === FleetSyncState.OUT_OF_SYNC) {
    parts.push(
      application.driftCount > 0
        ? `${application.driftCount} ${plural(application.driftCount, "resource")} ${application.driftCount === 1 ? "differs" : "differ"} from Git`
        : "It differs from Git"
    )
  }

  if (parts.length === 0) {
    return `Listed for its reach: ${application.resourceCount} ${plural(application.resourceCount, "resource")}`
  }
  return parts.slice(0, 2).join(". ")
}

/** A label from the index has no full stop of its own when more follows. */
function sentence(label: string): string {
  return /[.!?]$/.test(label) ? label : `${label}.`
}

export interface AttentionAction {
  label: string
  href: string
}

/**
 * The action a row offers is a navigation, named for where it goes. Nothing
 * here mutates, so nothing here can be labelled with a verb it will not
 * perform — "Approve" appears only when the caller actually holds
 * `GATE_APPROVE` on that project, because the fleet row's capability list is
 * authorization-derived.
 */
export function attentionAction(
  application: ApplicationSummary,
  state: FleetQueryState
): AttentionAction {
  const identity = application.identity
  if (application.repositoryConnection === FleetConnectionState.UNHEALTHY) {
    return { label: "Fix source", href: repositoryHref(application.repository) }
  }
  if (
    application.blockedGateCount > 0 &&
    application.capabilities.includes(FleetCapability.GATE_APPROVE)
  ) {
    return { label: "Approve", href: applicationHref(identity) }
  }
  if (application.sync === FleetSyncState.OUT_OF_SYNC) {
    return { label: "Diff", href: diffHref(identity) }
  }
  if (
    application.rolloutState === FleetRolloutState.PROGRESSING ||
    application.rolloutState === FleetRolloutState.PAUSED
  ) {
    return { label: "Review", href: applicationHref(identity) }
  }
  void state
  // When the fleet index names the failing resource, "View" lands on its
  // inspector rather than the application's front door.
  return {
    label: "View",
    href: applicationHref(identity, application.attentionResource || undefined),
  }
}

/** Rows the column opens with; the rest of the window unfolds under them. */
const FIRST = 5

/**
 * What needs a person, the most far-reaching first.
 *
 * The ranking is `sort=impact` inside `GetSystemStatus`, so the order here is
 * the fleet service's order, not a client re-sort of one page. The column
 * never claims to show everything: `attentionTotal` and the queue link say how
 * much is behind it.
 */
export function AttentionBoard({
  applications,
  attentionTotal,
  hasMore,
  now,
  state,
}: {
  applications: readonly ApplicationSummary[]
  attentionTotal: bigint
  hasMore: boolean
  now: number
  state: FleetQueryState
}) {
  if (applications.length === 0) {
    return <BoardEmpty>Nothing needs you.</BoardEmpty>
  }

  // One red action to a page: the first thing that waits for an approval.
  const primary = applications.find(
    (application) => attentionAction(application, state).label === "Approve"
  )
  const rows = (some: readonly ApplicationSummary[]) => (
    <ol className="list-none">
      {some.map((application) => (
        <AttentionRow
          key={keyOf(application.identity)}
          application={application}
          action={attentionAction(application, state)}
          primary={application === primary}
          now={now}
        />
      ))}
    </ol>
  )

  return (
    <>
      {rows(applications.slice(0, FIRST))}
      {applications.length > FIRST ? (
        <More label={`Show ${applications.length - FIRST} more here`}>
          {rows(applications.slice(FIRST))}
        </More>
      ) : null}
      <BoardFootnote>
        {applications.length} of {attentionTotal.toString()}, sorted by how much
        each one affects.{" "}
        {hasMore ? (
          <Link
            href={inventoryHref(state, {
              view: "queue",
              sort: "impact",
              direction: "desc",
            })}
          >
            Open the queue
          </Link>
        ) : null}
      </BoardFootnote>
    </>
  )
}

function AttentionRow({
  application,
  action,
  primary,
  now,
}: {
  application: ApplicationSummary
  action: AttentionAction
  primary: boolean
  now: number
}) {
  const identity = application.identity
  const name = identity?.name ?? "name not reported"
  const reason = attentionReason(application)
  const warmApplication = () => {
    if (!identity?.namespace || !identity.name) return
    prefetchApplicationDetail(
      getBrowserQueryClient(),
      identity.namespace,
      identity.name,
      { seedSummary: fromApplicationSummary(application) },
    )
  }
  return (
    <li className="flex items-center gap-3 border-b border-rule py-2.5">
      <StatusGlyph tone={healthTone(application.health)} />
      <span className="min-w-0 flex-1">
        <span className="flex min-w-0 items-baseline gap-2">
          <Link
            href={applicationHref(identity)}
            onMouseEnter={warmApplication}
            onFocus={warmApplication}
            className="truncate font-cond text-count leading-6 font-semibold text-foreground"
          >
            {name}
          </Link>
          <span className="flex-none text-note text-muted-foreground">
            {identity?.namespace}
          </span>
        </span>
        <span title={reason} className="block truncate text-note text-(--text-secondary) first-letter:uppercase">
          {reason}
        </span>
      </span>
      <span className="flex-none text-note text-muted-foreground tabular-nums">
        {formatAge(application.lastTransitionUnixMs, now)}
      </span>
      <Link
        href={action.href}
        aria-label={`${action.label} ${name}`}
        className={cn(
          consoleButtonClass(primary ? "primary" : "secondary"),
          "h-[30px] flex-none px-3 text-note"
        )}
      >
        {action.label}
      </Link>
    </li>
  )
}

import Link from "next/link"

import { LineEntry, Track, type TrackKind } from "@/components/dashboard/application-parts"
import { LineRule } from "@/components/line/line-link"
import { Station, type StationState } from "@/components/line/station"
import {
  LifecyclePhase,
  LifecyclePhaseState,
  type CommitInfo,
  type LifecyclePhaseStatus,
} from "@/gen/paprika/v1/api_pb"
import { cn } from "@/lib/utils"

import { LIFECYCLE_LABELS, formatAge, formatDuration, lifecycleStateLabel } from "./application-words"
import { commitIsUsable, type SurfaceGate } from "./data-gates"

const STATION: Partial<Record<LifecyclePhaseState, StationState>> = {
  [LifecyclePhaseState.SUCCEEDED]: "done",
  [LifecyclePhaseState.RUNNING]: "live",
  [LifecyclePhaseState.BLOCKED]: "warn",
  [LifecyclePhaseState.FAILED]: "fail",
}

const REFERENCE_PAGE: Record<string, string> = {
  Pipeline: "/dashboard/pipelines/detail/",
  Rollout: "/dashboard/rollouts/detail/",
}

/** The stretch after a stop: run, still to come, or cut off by a failure. */
function trackAfter(state: LifecyclePhaseState): TrackKind {
  if (state === LifecyclePhaseState.SUCCEEDED || state === LifecyclePhaseState.NOT_APPLICABLE) return "done"
  return state === LifecyclePhaseState.FAILED ? "cut" : "ahead"
}

/**
 * The application's own way from its source to a checked release. The line from
 * the menu becomes it; the step that is moving is the red one. Without a source
 * for the steps there is only the rule the rest of the page hangs from.
 */
export function Journey({
  gate,
  phases,
  commit,
  release,
}: {
  gate: SurfaceGate
  phases: readonly LifecyclePhaseStatus[] | undefined
  commit: CommitInfo | undefined
  release: string
}) {
  if (!gate.visible) return <LineRule className="mt-4" />
  const heading = <h2 className="sr-only">{release ? `The way to ${release}` : "The way to a release"}</h2>

  if (gate.degraded || !phases?.length) {
    return (
      <section>
        {heading}
        <LineEntry className="mt-7 flex h-[18px] items-center lg:-ml-2">
          <Track className="w-24 flex-none sm:w-[220px]" />
          <Track kind="cut" className="ml-2 flex-1" />
        </LineEntry>
        <p role="status" className="mt-2 text-(--text-secondary)">
          {gate.degraded
            ? `The steps to this release cannot be read: ${gate.reason}`
            : "No steps are reported for this application yet."}
        </p>
      </section>
    )
  }

  const last = phases.length - 1
  return (
    <section>
      {heading}
      {gate.stale ? (
        <p className="pt-3 text-note text-status-degraded-text">
          These steps were last read {formatAge(gate.observedAtMs) || "a while ago"}
          {gate.reason ? `: ${gate.reason}` : ""}
        </p>
      ) : null}
      <ol
        className="mt-4 list-none lg:-ml-2 lg:grid"
        style={{
          gridTemplateColumns: phases
            .map((phase, index) => (index === last ? "minmax(0,0.9fr)" : isActive(phase) ? "minmax(0,1.7fr)" : "minmax(0,1fr)"))
            .join(" "),
        }}
      >
        {phases.map((phase, index) => (
          <Step
            key={phase.phase}
            phase={phase}
            commit={phase.phase === LifecyclePhase.SOURCE && commitIsUsable(commit) ? commit : undefined}
            first={index === 0}
            last={index === last}
          />
        ))}
      </ol>
    </section>
  )
}

/** The steps that a person looks for: moving, held, or broken. */
function isActive(phase: LifecyclePhaseStatus): boolean {
  return (
    phase.state === LifecyclePhaseState.RUNNING ||
    phase.state === LifecyclePhaseState.BLOCKED ||
    phase.state === LifecyclePhaseState.FAILED
  )
}

function Step({
  phase,
  commit,
  first,
  last,
}: {
  phase: LifecyclePhaseStatus
  commit: CommitInfo | undefined
  first: boolean
  last: boolean
}) {
  const active = isActive(phase)
  const reached = active || phase.state === LifecyclePhaseState.SUCCEEDED
  const name = LIFECYCLE_LABELS[phase.phase] ?? "Step"
  const state = lifecycleStateLabel(phase.state)
  const duration = reached ? formatDuration(Number(phase.durationMs)) : ""
  const page = phase.reference?.name ? REFERENCE_PAGE[phase.referenceKind] : undefined
  const reference = phase.reference?.name && phase.referenceKind ? phase.reference : undefined
  const track = trackAfter(phase.state)

  const rail = (
    <>
      {last ? (
        <Track kind={reached ? "done" : "ahead"} className="absolute left-0 w-2.5 max-lg:hidden" />
      ) : (
        <Track kind={track} className="absolute inset-x-0 max-lg:hidden" />
      )}
      <Station state={STATION[phase.state] ?? "next"} className={cn(phase.state === LifecyclePhaseState.RUNNING && "lg:size-6")} />
    </>
  )
  const railClass = "relative flex h-9 items-center max-lg:absolute max-lg:left-0 max-lg:top-0.5 lg:pl-2"

  return (
    <li
      className={cn(
        "relative min-w-0 max-lg:pb-5 max-lg:pl-10",
        // On a narrow page the line runs down the side.
        !last && "max-lg:before:absolute max-lg:before:top-5 max-lg:before:-bottom-4 max-lg:before:left-[6.5px] max-lg:before:w-[5px]",
        !last && (track === "done" ? "max-lg:before:bg-line" : "max-lg:before:border-x-[1.5px] max-lg:before:border-line"),
      )}
    >
      <h3
        className={cn(
          "flex min-h-9 items-end font-cond font-semibold lg:pl-2",
          active ? "text-[32px] leading-[34px] tracking-[-0.3px]" : "text-[22px] leading-[26px]",
          !reached && "text-muted-foreground",
        )}
      >
        {name}
      </h3>
      {first ? <LineEntry className={railClass}>{rail}</LineEntry> : <div className={railClass}>{rail}</div>}
      <div className="min-w-0 lg:pr-5 lg:pl-2">
        <p className="font-medium">
          {commit ? (
            <span className="font-mono text-note">{commit.shortRevision}</span>
          ) : (
            [active || !duration ? state : "", duration].filter(Boolean).join(", ")
          )}
        </p>
        <p className="text-note leading-[19px] break-words text-(--text-secondary)">
          {commit
            ? [commit.message, commit.authorName ? `by ${commit.authorName}` : "", formatAge(Number(commit.committedAtUnixMs))]
                .filter(Boolean)
                .join(", ")
            : phase.detail}
        </p>
        {reference ? (
          <p className="text-note leading-[19px] break-words text-(--text-secondary)">
            {phase.referenceKind}{" "}
            {page ? (
              <Link href={`${page}?${new URLSearchParams({ namespace: reference.namespace, name: reference.name })}`}>
                {reference.name}
              </Link>
            ) : (
              reference.name
            )}
          </p>
        ) : null}
      </div>
    </li>
  )
}

"use client"

import Link from "next/link"
import { useMemo, useState, type ReactNode } from "react"

import { usePublishConsoleScope } from "@/components/layout/console-header"
import { LineState } from "@/components/line/line-state"
import { PageHead } from "@/components/line/page-head"
import { Section } from "@/components/line/section"
import { ConsoleButton, consoleButtonClass } from "@/components/ui/console-button"
import { Seg } from "@/components/ui/seg"
import { DataClass } from "@/gen/paprika/v1/api_pb"
import { fromQueryApplicationsResponse } from "@/lib/fleet-client"
import { useConnection } from "@/lib/connection-context"
import { FLEET_REFRESH_INTERVAL_MS, useFleetRefresh } from "@/lib/fleet-refresh"
import type { FleetQueryState } from "@/lib/fleet-query"
import { cn } from "@/lib/utils"

import { AttentionBoard } from "./attention-board"
import { ClustersBoard } from "./clusters-board"
import { StaleBadge, UnavailableNote } from "./data-notice"
import {
  dataSourceFor,
  formatAge,
  isStale,
  numbersAreReal,
  plural,
  surfaceExists,
} from "./data-state"
import { FleetDrawing } from "./fleet-drawing"
import { FleetSignalStrip } from "./fleet-signal-strip"
import { layoutTracks } from "./fleet-tracks"
import { LifecycleBoard, summarizeLifecycle } from "./lifecycle-board"
import { BoardEmpty } from "./overview-board"
import {
  BOARD_DEFINITIONS,
  useOverviewLayout,
  type OverviewLayoutController,
} from "./overview-layout"
import { inventoryHref, keyOf } from "./overview-links"
import { headline, isNarrowed, standing } from "./overview-words"
import { PostureBoard } from "./posture-board"
import { InFlightRollouts, RecentRollouts, isInFlight } from "./rollouts-board"
import { TriggersBoard } from "./triggers-board"
import {
  useOverviewData,
  type OverviewClient,
  type OverviewData,
} from "./use-overview-data"

const POSTURE_FORMATS = [
  { value: "bars" as const, label: "Counts" },
  { value: "heatmap" as const, label: "One by one" },
]

/**
 * The fleet at a glance: the line draws every stage and what runs in it, and
 * three columns under it say what needs a person, what is moving and how much
 * room is left.
 *
 * The counts and the list of what needs a person are exact: `GetSystemStatus`
 * buckets the whole index server-side and ranks the attention window there.
 * Everything else is gated on `GetDataSources`, so a part whose data class is
 * not configured is absent from the page rather than present and empty.
 */
export function OverviewView({
  state,
  client,
}: {
  state: FleetQueryState
  client?: OverviewClient
}) {
  const data = useOverviewData(state, client)
  const layout = useOverviewLayout()
  const [arranging, setArranging] = useState(false)
  const { reportRequestOutcome } = useConnection()

  // React Query already fetches on mount; this only adds the bounded poll.
  useFleetRefresh(data.refresh, {
    onRequestOutcome: reportRequestOutcome,
    refreshOnMount: false,
  })

  const page = useMemo(
    () =>
      data.applications
        ? fromQueryApplicationsResponse(data.applications)
        : undefined,
    [data.applications]
  )

  usePublishConsoleScope({
    facets: page?.facets,
    indexGeneration: data.indexGeneration,
    refreshedAt: data.refreshedAt,
    isRefreshing: data.isRefreshing,
    intervalMs: FLEET_REFRESH_INTERVAL_MS,
  })

  const status = data.systemStatus
  const inScope = data.applications?.total

  return (
    <div>
      <PageHead
        title={status ? headline(status.attentionTotal) : "Overview"}
        say={
          status
            ? standing(status, isNarrowed(state) ? inScope : undefined)
            : undefined
        }
        line={false}
        actions={
          <>
            <ConsoleButton
              tone="quiet"
              aria-pressed={arranging}
              onClick={() => setArranging((current) => !current)}
            >
              {arranging ? "Done" : "Arrange"}
            </ConsoleButton>
            <Link href={inventoryHref(state)} className={consoleButtonClass()}>
              {inScope === undefined
                ? "Open all applications"
                : `Open all ${inScope.toLocaleString()} ${plural(Number(inScope), "application")}`}
            </Link>
          </>
        }
      />
      {arranging ? <Arrange layout={layout} /> : null}

      <div className="mt-6 flex flex-col gap-8">
        {/* On a phone the tracks are long, so what needs a person goes first. */}
        <div className="order-1 min-w-0 md:order-none">
          <Drawing data={data} layout={layout} state={state} />
        </div>
        <Columns data={data} layout={layout} state={state} />
        <WholeFleet data={data} layout={layout} state={state} />
      </div>
    </div>
  )
}

function Arrange({ layout }: { layout: OverviewLayoutController }) {
  return (
    <div className="mt-4 flex flex-wrap items-center gap-x-4 gap-y-2.5">
      <div role="group" aria-label="What this page shows" className="flex flex-wrap gap-1.5">
        {BOARD_DEFINITIONS.map((board) => (
          <ConsoleButton
            key={board.id}
            aria-pressed={!layout.isHidden(board.id)}
            onClick={() => layout.toggleHidden(board.id)}
            className="h-[30px] px-3 text-note"
          >
            {board.title}
          </ConsoleButton>
        ))}
      </div>
      <button
        type="button"
        onClick={layout.reset}
        className="cursor-pointer text-note font-medium text-(--text-link) hover:underline pointer-coarse:min-h-11"
      >
        Show all
      </button>
      <p className="text-note text-muted-foreground">
        Pick what shows. This browser remembers it.
      </p>
    </div>
  )
}

interface PartProps {
  data: OverviewData
  layout: OverviewLayoutController
  state: FleetQueryState
}

function Drawing({ data, layout, state }: PartProps) {
  const { applications, rollouts, systemStatus, sources } = data
  const tracks = useMemo(
    () =>
      applications
        ? layoutTracks({
            applications: applications.applications,
            facets: applications.facets,
            rollouts,
            stages: state.stages,
          })
        : undefined,
    [applications, rollouts, state.stages]
  )

  if (!tracks || !applications) {
    const failed = data.applicationsFailed || (!data.isLoading && !systemStatus)
    return failed ? (
      <LineState
        kind="error"
        title="The fleet index is not answering"
        action={
          <ConsoleButton tone="primary" onClick={() => void data.refresh()}>
            Try again
          </ConsoleButton>
        }
      >
        Your applications keep running, but this page cannot show how they are.
        It keeps trying by itself.
      </LineState>
    ) : (
      <LineState kind="loading" title="Reading the fleet" />
    )
  }

  if (applications.applications.length === 0) {
    return isNarrowed(state) ? (
      <LineState
        kind="empty"
        title="No application matches what you picked"
        action={
          <Link href="/dashboard/" className={consoleButtonClass()}>
            Show the whole fleet
          </Link>
        }
      />
    ) : (
      <LineState
        kind="empty"
        title="Nothing is running yet"
        action={
          <>
            <Link
              href="/dashboard/repositories/"
              className={consoleButtonClass("primary")}
            >
              Connect a repository
            </Link>
            <Link href="/dashboard/templates/" className={consoleButtonClass("quiet")}>
              Start from a template
            </Link>
          </>
        }
      >
        Connect a repository and your first application takes its place on the
        line.
      </LineState>
    )
  }

  const events = dataSourceFor(sources, DataClass.SOURCE_EVENTS)
  const now = data.refreshedAt ?? 0
  let arriving: ReactNode
  if (!layout.isHidden("triggers") && surfaceExists(events?.state)) {
    if (data.sourceEvents && numbersAreReal(data.sourceEvents.state)) {
      arriving = <TriggersBoard events={data.sourceEvents.events} now={now} />
    } else if (data.sourceEvents || !numbersAreReal(events?.state)) {
      arriving = <UnavailableNote reason={events?.unavailableReason ?? ""} />
    } else {
      arriving = <BoardEmpty>Reading what arrived.</BoardEmpty>
    }
  }

  const drawn = new Set(
    [...tracks.tracks, ...(tracks.singles ? [tracks.singles] : [])].flatMap(
      (track) => track.stops.map((stop) => keyOf(stop.identity))
    )
  )
  return (
    <FleetDrawing
      layout={tracks}
      shown={drawn.size}
      total={Number(applications.total)}
      arriving={arriving}
      state={state}
    />
  )
}

function Columns({ data, layout, state }: PartProps) {
  const { sources, systemStatus } = data
  const now = data.refreshedAt ?? 0
  const inventory = dataSourceFor(sources, DataClass.CLUSTER_INVENTORY)
  const capacity = dataSourceFor(sources, DataClass.CLUSTER_CAPACITY)

  const showNeeds = !layout.isHidden("attention")
  const showRollouts = !layout.isHidden("inflight")
  const showPhases =
    !layout.isHidden("lifecycle") &&
    surfaceExists(dataSourceFor(sources, DataClass.LIFECYCLE)?.state)
  const showRoom =
    !layout.isHidden("clusters") &&
    (surfaceExists(inventory?.state) || surfaceExists(capacity?.state))
  const count = [showNeeds, showRollouts || showPhases, showRoom].filter(Boolean).length
  if (count === 0) return null

  return (
    <div
      className={cn(
        "grid gap-x-10 gap-y-8",
        count === 2 && "lg:grid-cols-2",
        count === 3 && "lg:grid-cols-2 xl:grid-cols-[5fr_4fr_4fr]"
      )}
    >
      {showNeeds ? (
        <Section title="Needs you" aria-label="Needs you">
          {systemStatus ? (
            <AttentionBoard
              applications={systemStatus.attention}
              attentionTotal={systemStatus.attentionTotal}
              hasMore={systemStatus.hasMoreAttention}
              now={now}
              state={state}
            />
          ) : (
            <BoardEmpty>
              {data.isLoading ? "Reading what needs you." : "Not known until the index answers."}
            </BoardEmpty>
          )}
        </Section>
      ) : null}

      {showRollouts || showPhases ? (
        <Moving
          data={data}
          layout={layout}
          showRollouts={showRollouts}
          showPhases={showPhases}
        />
      ) : null}

      {showRoom ? (
        <Section
          title="Room left"
          aria-label="Room left"
          meta={
            isStale(capacity?.state) ? (
              <StaleBadge observedAtUnixMs={capacity?.observedAtUnixMs} now={now} />
            ) : capacity?.observedAtUnixMs ? (
              <span title={capacity.provider ? `From ${capacity.provider}` : undefined}>
                read {formatAge(capacity.observedAtUnixMs, now)} ago
              </span>
            ) : undefined
          }
        >
          <ClustersBoard clusters={data.clusters} total={data.clusterTotal} />
        </Section>
      ) : null}
    </div>
  )
}

function Moving({
  data,
  layout,
  showRollouts,
  showPhases,
}: Omit<PartProps, "state"> & { showRollouts: boolean; showPhases: boolean }) {
  const now = data.refreshedAt ?? 0
  const history = dataSourceFor(data.sources, DataClass.ROLLOUT_HISTORY)
  const hasHistory = surfaceExists(history?.state)
  const recent = hasHistory && layout.layout.rolloutTab === "recent"
  const inFlight = data.rollouts.filter(isInFlight)

  return (
    <Section
      title={showRollouts ? "Moving" : "Phases"}
      aria-label={showRollouts ? "Moving" : "Phases"}
      actions={
        showRollouts && hasHistory ? (
          <Seg
            label="Rollouts to show"
            options={[
              {
                value: "inflight" as const,
                label: "Now",
                hint: String(inFlight.length),
              },
              { value: "recent" as const, label: "This week" },
            ]}
            value={recent ? "recent" : "inflight"}
            onValueChange={(rolloutTab) => layout.set({ rolloutTab })}
          />
        ) : undefined
      }
    >
      {!showRollouts ? null : !recent ? (
        <InFlightRollouts rollouts={inFlight} />
      ) : data.rolloutHistory && numbersAreReal(data.rolloutHistory.state) ? (
        <RecentRollouts history={data.rolloutHistory} now={now} />
      ) : data.rolloutHistory ? (
        <UnavailableNote reason={history?.unavailableReason ?? ""} />
      ) : (
        <BoardEmpty>Reading what finished.</BoardEmpty>
      )}
      {showPhases && (!recent || !showRollouts) ? <Phases data={data} /> : null}
    </Section>
  )
}

function Phases({ data }: { data: OverviewData }) {
  const source = dataSourceFor(data.sources, DataClass.LIFECYCLE)
  const vectors = useMemo(
    () =>
      (data.applications?.applications ?? []).flatMap((application) =>
        application.lifecycle ? [application.lifecycle.states] : []
      ),
    [data.applications]
  )

  return (
    <div role="group" aria-label="By phase" className="pt-1">
      {isStale(source?.state) ? (
        <StaleBadge
          observedAtUnixMs={source?.observedAtUnixMs}
          now={data.refreshedAt ?? 0}
        />
      ) : null}
      {!numbersAreReal(source?.state) ? (
        <UnavailableNote reason={source?.unavailableReason ?? ""} />
      ) : vectors.length === 0 ? (
        <p className="text-note text-muted-foreground">
          No application here reports which phase it is in.
        </p>
      ) : (
        <LifecycleBoard
          phases={summarizeLifecycle(vectors)}
          sampleSize={vectors.length}
          total={data.applications?.total ?? BigInt(vectors.length)}
        />
      )}
    </div>
  )
}

function WholeFleet({ data, layout, state }: PartProps) {
  const { systemStatus, applications } = data
  const showPosture = !layout.isHidden("posture")
  const { postureFormat, heatGroup, heatDetail } = layout.layout

  return (
    <Section
      title="Health"
      aria-label="Health"
      className="gap-4"
      actions={
        showPosture ? (
          <Seg
            label="Show health as"
            options={POSTURE_FORMATS}
            value={postureFormat}
            onValueChange={(next) => layout.set({ postureFormat: next })}
          />
        ) : undefined
      }
    >
      <FleetSignalStrip status={systemStatus} />
      {showPosture && systemStatus ? (
        <PostureBoard
          health={systemStatus.health}
          total={
            postureFormat === "heatmap"
              ? (applications?.total ?? BigInt(0))
              : systemStatus.total
          }
          applications={applications?.applications ?? []}
          format={postureFormat}
          heatGroup={heatGroup}
          heatDetail={heatDetail}
          onHeatGroupChange={(next) => layout.set({ heatGroup: next })}
          onHeatDetailChange={(next) => layout.set({ heatDetail: next })}
          state={state}
        />
      ) : null}
    </Section>
  )
}

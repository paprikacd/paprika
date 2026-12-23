"use client"

import { useSearchParams } from "next/navigation"
import { useId, useMemo, useState } from "react"

import { usePublishConsoleScope } from "@/components/layout/console-header"
import { LineRule } from "@/components/line/line-link"
import { LineState } from "@/components/line/line-state"
import { PageHead } from "@/components/line/page-head"
import { ConsoleButton } from "@/components/ui/console-button"
import {
  MorphTabList,
  MorphTabPanel,
  type MorphTab,
} from "@/components/ui/morph-tabs"
import { SearchField } from "@/components/ui/search-field"
import { DataClass, type Rollout } from "@/gen/paprika/v1/api_pb"
import { FLEET_REFRESH_INTERVAL_MS } from "@/lib/fleet-refresh"

import { ActionStatus, useRolloutAction } from "./rollout-actions"
import { useNow } from "./rollout-chrome"
import { RolloutHistoryBoard } from "./rollout-history-board"
import { gateFor } from "./rollout-model"
import {
  RECENT_WINDOW_MS,
  defaultRolloutClient,
  useDataSources,
  useRolloutHistory,
  useRolloutList,
  type RolloutConsoleClient,
} from "./rollout-queries"
import { rolloutGroup, rolloutsSay, type RolloutGroup } from "./rollout-story"
import { RolloutsTable } from "./rollouts-table"

type Tab = "all" | "moving" | "stopped" | "finished" | "canaries" | "recent"

/**
 * How many rows the table draws. `ListRollouts` has no pages, so the ceiling is
 * the console's, and the page says so: a list cut short in silence is a lie
 * about the size of the fleet.
 */
const MAX_ROWS = 250

const PANEL_ID = "rollouts-panel"
const TAB_PREFIX = "rollouts-tab"

/** What is moving comes first, then what stopped. */
const GROUP_ORDER: Record<RolloutGroup, number> = {
  moving: 0,
  stopped: 1,
  other: 2,
  finished: 3,
}

export function RolloutsView({
  client = defaultRolloutClient(),
}: {
  client?: RolloutConsoleClient
} = {}) {
  const searchParams = useSearchParams()
  const namespace = searchParams.get("namespace") ?? ""
  const [tab, setTab] = useState<Tab>(
    searchParams.get("tab") === "recent" ? "recent" : "all",
  )
  const [search, setSearch] = useState("")
  const now = useNow()
  const statusId = useId()

  const sources = useDataSources(client)
  const list = useRolloutList(client, namespace)
  const rollouts = useMemo(
    () =>
      [...(list.data?.rollouts ?? [])].sort(
        (a, b) => GROUP_ORDER[rolloutGroup(a)] - GROUP_ORDER[rolloutGroup(b)],
      ),
    [list.data],
  )

  /**
   * The `ROLLOUT_HISTORY` probe decides whether the tab exists at all. When it
   * is NOT_CONFIGURED the feed is never asked for and the tab is never offered:
   * an empty "Last 7 days" would read as "no rollouts have finished", which is
   * a different and much worse claim than "nothing is recording them".
   */
  const historyProbe = sources.reading(DataClass.ROLLOUT_HISTORY)
  const probeSettled = sources.isSettled
  const history = useRolloutHistory(
    client,
    namespace,
    RECENT_WINDOW_MS,
    probeSettled && gateFor(historyProbe).disposition !== "absent",
  )
  const historyGate = gateFor(historyProbe, history.data?.state)
  const historyOffered = probeSettled && historyGate.disposition !== "absent"
  const activeTab: Tab = tab === "recent" && !historyOffered ? "all" : tab

  usePublishConsoleScope({
    indexGeneration: sources.indexGeneration,
    refreshedAt: list.dataUpdatedAt || undefined,
    isRefreshing: list.isFetching || history.isFetching,
    intervalMs: FLEET_REFRESH_INTERVAL_MS,
  })

  const { pending, report, run } = useRolloutAction(() => list.refetch())

  const say = list.data
    ? rolloutsSay({ rollouts, namespace, stats: history.data?.stats, now })
    : undefined
  const showRecent = historyOffered ? (
    <ConsoleButton onClick={() => setTab("recent")}>Show recent rollouts</ConsoleButton>
  ) : undefined

  if (activeTab !== "recent" && (list.isPending || list.isError || rollouts.length === 0)) {
    return (
      <>
        <PageHead
          title="Rollouts"
          line={false}
          say={say}
        />
        {list.isPending ? (
          <LineState kind="loading" title="Loading rollouts" className="mt-6" />
        ) : list.isError ? (
          <LineState
            kind="error"
            title="Rollouts could not be loaded."
            action={showRecent}
            className="mt-6"
          />
        ) : (
          <LineState
            kind="empty"
            title="No rollouts in flight"
            action={showRecent}
            className="mt-6"
          >
            {namespace
              ? `Nothing is moving in ${namespace} right now.`
              : "Nothing is moving anywhere right now."}
          </LineState>
        )}
      </>
    )
  }

  const canaries = rollouts.filter(isCanary).length
  const tabs: MorphTab<Tab>[] = [
    ...(list.isSuccess
      ? [
          { id: "all" as const, label: `All ${rollouts.length}` },
          { id: "moving" as const, label: `Moving or held ${countIn(rollouts, "moving")}` },
          { id: "stopped" as const, label: `Needs a look ${countIn(rollouts, "stopped")}` },
          { id: "finished" as const, label: `Finished ${countIn(rollouts, "finished")}` },
          ...(canaries > 0
            ? [{ id: "canaries" as const, label: `Canaries ${canaries}` }]
            : []),
        ]
      : [{ id: "all" as const, label: "All" }]),
    ...(historyOffered ? [{ id: "recent" as const, label: "Last 7 days" }] : []),
  ]
  const shown = rollouts.filter(
    (rollout) => inTab(rollout, activeTab) && matches(rollout, search),
  )

  return (
    <>
      <PageHead
        title="Rollouts"
        line={false}
        say={say}
      />
      <div className="mt-3 flex flex-wrap items-center gap-x-6 gap-y-2 pb-2.5">
        <MorphTabList
          tabs={tabs}
          value={activeTab}
          onValueChange={setTab}
          label="Rollout view"
          idPrefix={TAB_PREFIX}
          panelId={PANEL_ID}
          className="mr-auto max-w-full"
        />
        {activeTab === "recent" ? null : (
          <SearchField
            label="Find a rollout"
            hideLabel
            placeholder="Name, namespace or target"
            value={search}
            onChange={setSearch}
            className="w-full sm:w-[220px]"
          />
        )}
      </div>
      <LineRule />
      <MorphTabPanel
        key={activeTab}
        id={PANEL_ID}
        labelledBy={`${TAB_PREFIX}-${activeTab}`}
        direction="right"
      >
        {activeTab === "recent" ? (
          <RolloutHistoryBoard
            gate={historyGate}
            response={history.data}
            isPending={history.isPending}
            now={now}
          />
        ) : shown.length === 0 ? (
          <p className="py-4 text-label text-(--text-secondary)">
            {search ? `Nothing here matches "${search}".` : "None right now."}
          </p>
        ) : (
          <RolloutsTable
            rollouts={shown.slice(0, MAX_ROWS)}
            client={client}
            now={now}
            pending={pending}
            run={run}
            statusId={statusId}
          />
        )}
        {activeTab !== "recent" && shown.length > MAX_ROWS ? (
          <p className="pt-3 text-note text-muted-foreground">
            {`The first ${MAX_ROWS} of ${shown.length}. Search to see the rest.`}
          </p>
        ) : null}
      </MorphTabPanel>
      <ActionStatus id={statusId} report={report} className="pt-3" />
    </>
  )
}

function isCanary(rollout: Rollout): boolean {
  return rollout.canarySteps.length > 0
}

function countIn(rollouts: readonly Rollout[], group: RolloutGroup): number {
  return rollouts.filter((rollout) => rolloutGroup(rollout) === group).length
}

function inTab(rollout: Rollout, tab: Tab): boolean {
  if (tab === "all" || tab === "recent") return true
  if (tab === "canaries") return isCanary(rollout)
  return rolloutGroup(rollout) === tab
}

function matches(rollout: Rollout, search: string): boolean {
  const query = search.trim().toLowerCase()
  if (!query) return true
  return [rollout.name, rollout.namespace, rollout.targetName].some((text) =>
    text.toLowerCase().includes(query),
  )
}

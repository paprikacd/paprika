"use client"

import { useQuery, useQueryClient, type UseQueryResult } from "@tanstack/react-query"
import Link from "next/link"
import { useMemo, useState, type ReactNode } from "react"

import { LineRule } from "@/components/line/line-link"
import { LineState } from "@/components/line/line-state"
import { PageHead } from "@/components/line/page-head"
import { Section } from "@/components/line/section"
import { consoleButtonClass } from "@/components/ui/console-button"
import { GuardedButton } from "@/components/ui/guarded-button"
import {
  MorphTabList,
  MorphTabPanel,
  type MorphTab,
} from "@/components/ui/morph-tabs"
import type { IgnoredFieldRule } from "@/gen/paprika/v1/api_pb"
import type { FleetApplicationsPage } from "@/lib/fleet-client"
import { cn } from "@/lib/utils"

import { ApplicationPicker, DriftedApplications } from "./application-picker"
import type { SyncDiffWorkbenchClient } from "./client"
import { DriftLine } from "./drift-line"
import { DriftQueue } from "./drift-queue"
import {
  differsFromGit,
  driftSay,
  refusal,
  sortDriftQueue,
  type DriftFilter,
  type DriftQueueItem,
} from "./model"
import { ObjectDiff } from "./object-diff"
import { useApplicationDrift } from "./use-application-drift"
import { canSayWhy, WhyItDiffers } from "./why"

const EMPTY_SELECTION: ReadonlySet<string> = new Set()

type SideTab = "why" | "objects"

const PANEL_ID = "drift-side-panel"
const TAB_PREFIX = "drift-side"

const TITLE = "What differs from Git"

/**
 * One application against Git: the line is Git, and each object that differs
 * leaves it. Under it, the object that is open, and why it differs.
 */
export function ApplicationDiff({
  client,
  namespace,
  name,
  applications,
  scopeSwitch,
  onPick,
}: {
  client: SyncDiffWorkbenchClient
  namespace: string
  name: string
  applications: UseQueryResult<FleetApplicationsPage>
  /** Switches between one application and all of them. */
  scopeSwitch: ReactNode
  /** `namespace/name`, or empty for none. */
  onPick: (application: string) => void
}) {
  const queryClient = useQueryClient()
  const applicationKey = namespace && name ? `${namespace}/${name}` : ""
  const [filter, setFilter] = useState<DriftFilter>("all")
  const [selectedKey, setSelectedKey] = useState("")
  const [sideTab, setSideTab] = useState<SideTab>("why")
  const [checked, setChecked] = useState<ReadonlySet<string>>(EMPTY_SELECTION)
  const [outcome, setOutcome] = useState<{ tone: "note" | "refused"; message: string } | null>(null)

  const { application, driftDetails, driftDetailSource, driftDetailState, detailByKey, items } =
    useApplicationDrift(client, namespace, name)

  // Until someone picks an object, the worst one that differs is open.
  const selected = useMemo(
    () =>
      items.find((item) => item.key === selectedKey) ??
      sortDriftQueue(items.filter(differsFromGit))[0],
    [items, selectedKey],
  )
  const selectedDetail = selected ? detailByKey.get(selected.key) : undefined

  // A new application means a new queue, so the previous selection is
  // meaningless. Reset during render rather than in an effect: an effect would
  // let one frame paint the old selection against the new application.
  const [queueKey, setQueueKey] = useState(applicationKey)
  if (queueKey !== applicationKey) {
    setQueueKey(applicationKey)
    setSelectedKey("")
    setChecked(EMPTY_SELECTION)
    setOutcome(null)
  }

  const resource = useQuery({
    queryKey: [
      "diff",
      "resource",
      namespace,
      name,
      selected?.kind ?? "",
      selected?.namespace ?? "",
      selected?.name ?? "",
    ],
    queryFn: () =>
      client.getResource({
        applicationNamespace: namespace,
        applicationName: name,
        resourceKind: selected?.kind ?? "",
        resourceName: selected?.name ?? "",
        resourceNamespace: selected?.namespace ?? "",
      }),
    enabled: applicationKey !== "" && selected !== undefined,
  })

  const diff = resource.data?.diff ?? ""
  const ticked = items.filter((item) => checked.has(item.key))
  const toPutBack =
    ticked.length > 0 ? ticked : selected && differsFromGit(selected) ? [selected] : []

  const keepChange = async (pointer: string, customReason: string) => {
    if (!selected || !selectedDetail) return
    setOutcome(null)
    const reason = customReason.trim() || "Ignored from the sync and diff workbench"
    try {
      await client.ignoreDriftedField({
        namespace,
        name,
        group: selectedDetail.group,
        kind: selected.kind,
        resourceName: selected.name,
        resourceNamespace: selected.namespace,
        jsonPointers: [pointer],
        reason,
      })
      setOutcome({
        tone: "note",
        message: `Kept the change to ${pointer}. It no longer counts as a difference.`,
      })
      await queryClient.invalidateQueries({ queryKey: ["diff", "drift-details", namespace, name] })
    } catch (error) {
      setOutcome(refusal("Keeping a change", error))
    }
  }

  const forgetChange = async (rule: IgnoredFieldRule) => {
    setOutcome(null)
    try {
      await client.ignoreDriftedField({
        namespace,
        name,
        group: rule.group,
        kind: rule.kind,
        resourceName: rule.name,
        resourceNamespace: rule.namespace,
        jsonPointers: [...rule.jsonPointers],
        reason: "Removed from the sync and diff workbench",
        remove: true,
      })
      setOutcome({
        tone: "note",
        message: `The change to ${rule.jsonPointers.join(", ")} counts as a difference again.`,
      })
      await queryClient.invalidateQueries({ queryKey: ["diff", "drift-details", namespace, name] })
    } catch (error) {
      setOutcome(refusal("Forgetting a kept change", error))
    }
  }

  const putBack = async () => {
    const selectors = toPutBack.map((item) => ({
      group: detailByKey.get(item.key)?.group ?? "",
      version: detailByKey.get(item.key)?.version ?? "",
      kind: item.kind,
      name: item.name,
      namespace: item.namespace,
    }))
    if (selectors.length === 0) return
    setOutcome(null)
    try {
      const response = await client.syncResources({
        namespace,
        name,
        resources: selectors,
        confirm: true,
        reason: "Selective sync from the sync and diff workbench",
      })
      setOutcome({
        tone: response.accepted ? "note" : "refused",
        message: response.accepted
          ? `Sync accepted for ${response.selectedCount} of ${selectors.length} ${selectors.length === 1 ? "object" : "objects"}.`
          : "The control plane did not accept the sync; no change was made.",
      })
    } catch (error) {
      setOutcome(refusal("Selective sync", error))
    }
  }

  const toggle = (item: DriftQueueItem) =>
    setChecked((previous) => {
      const next = new Set(previous)
      if (next.has(item.key)) next.delete(item.key)
      else next.add(item.key)
      return next
    })

  const picker = (
    <div className="mt-3">
      <ApplicationPicker
        applications={applications.data}
        current={applicationKey}
        isLoading={applications.isLoading}
        onChange={onPick}
      />
    </div>
  )

  if (applicationKey === "") {
    const total = applications.data ? Number(applications.data.total) : undefined
    return (
      <>
        <PageHead
          title={TITLE}
          line={false}
          actions={scopeSwitch}
          say={
            total === undefined
              ? undefined
              : total === 0
                ? "No application is known to differ from Git."
                : `${total} ${total === 1 ? "application differs" : "applications differ"} from Git. Pick one to see what changed.`
          }
        />
        {picker}
        <LineRule className="mt-3" />
        <DriftedApplications query={applications} onPick={onPick} />
      </>
    )
  }

  if (application.isLoading || application.isError || !application.data) {
    return (
      <>
        <PageHead title={TITLE} line={false} actions={scopeSwitch} />
        {picker}
        <LineState
          kind={application.isError ? "error" : "loading"}
          title={
            application.isError
              ? `${applicationKey} could not be read`
              : `Reading the objects of ${applicationKey}`
          }
          className="mt-4"
        />
      </>
    )
  }

  const tabs: MorphTab<SideTab>[] = [
    ...(canSayWhy(driftDetailState) && selected
      ? [{ id: "why" as const, label: "Why" }]
      : []),
    { id: "objects", label: `All objects ${items.length}` },
  ]
  const activeTab = tabs.some((tab) => tab.id === sideTab) ? sideTab : "objects"
  const differing = items.filter(differsFromGit)

  return (
    <>
      <PageHead
        title={TITLE}
        line={false}
        say={driftSay(applicationKey, items)}
        actions={
          <>
            {scopeSwitch}
            <GuardedButton
              needs="applications.sync"
              tone="primary"
              disabled={toPutBack.length === 0}
              onClick={putBack}
              className="max-w-full"
            >
              <span className="truncate">
                {ticked.length > 0
                  ? `Put ${ticked.length} back`
                  : toPutBack[0]
                    ? `Put ${toPutBack[0].name} back`
                    : "Put back"}
              </span>
            </GuardedButton>
          </>
        }
      />
      {picker}

      {/* Always present, so a screen reader is already watching it when a
          mutation answers. A region that appears with its own message is
          announced unreliably. */}
      <div role="status">
        {outcome ? (
          <p
            className={cn(
              "pt-3 text-label",
              outcome.tone === "refused" && "text-status-failed-text",
            )}
          >
            {outcome.message}
          </p>
        ) : null}
      </div>

      <DriftLine
        items={items}
        selectedKey={selected?.key}
        onSelect={(item) => setSelectedKey(item.key)}
        selection={checked}
        onToggleSelection={toggle}
        onShowAll={() => setSideTab("objects")}
      />

      <div className="grid min-w-0 gap-x-10 gap-y-8 pt-7 lg:grid-cols-[minmax(0,9fr)_minmax(0,4fr)]">
        {selected ? (
          <ObjectDiff
            item={selected}
            diff={diff}
            apiVersion={resource.data?.apiVersion ?? ""}
            detail={selectedDetail}
            isLoading={resource.isLoading}
            isError={resource.isError}
          />
        ) : (
          <Section title={items.length > 0 ? "Everything matches" : "No objects yet"}>
            <p className="py-1 text-label text-(--text-secondary)">
              {items.length > 0
                ? "Pick an object in the list to read its manifest anyway."
                : "They show here once the application reports them."}
            </p>
            <Link
              href={`/dashboard/application/?namespace=${encodeURIComponent(namespace)}&name=${encodeURIComponent(name)}`}
              className={cn(consoleButtonClass(), "mt-3 self-start")}
            >
              Open the application
            </Link>
          </Section>
        )}
        <Section aria-label="About these objects">
          <MorphTabList
            tabs={tabs}
            value={activeTab}
            onValueChange={setSideTab}
            label="About these objects"
            idPrefix={TAB_PREFIX}
            panelId={PANEL_ID}
          />
          <MorphTabPanel
            key={activeTab}
            id={PANEL_ID}
            labelledBy={`${TAB_PREFIX}-${activeTab}`}
            direction="right"
            className="pt-1.5"
          >
            {activeTab === "why" && selected ? (
              <WhyItDiffers
                key={selected.key}
                item={selected}
                drift={{
                  state: driftDetailState,
                  responseState: driftDetails.data?.state,
                  reason: driftDetailSource?.unavailableReason ?? "",
                  detail: selectedDetail,
                  ignoreRules: driftDetails.data?.ignoreRules ?? [],
                  evaluatedAtUnixMs: driftDetails.data?.evaluatedAtUnixMs,
                }}
                onKeep={keepChange}
                onForget={forgetChange}
              />
            ) : (
              <>
                {differing.length > 0 ? (
                  <button
                    type="button"
                    onClick={() =>
                      setChecked(
                        ticked.length > 0
                          ? EMPTY_SELECTION
                          : new Set(differing.map((item) => item.key)),
                      )
                    }
                    className="min-h-8 cursor-pointer border-0 bg-transparent p-0 text-note font-medium text-(--text-link) hover:underline focus-visible:outline-2 focus-visible:outline-ring pointer-coarse:min-h-11"
                  >
                    {ticked.length > 0
                      ? `Untick ${ticked.length}`
                      : `Tick all ${differing.length} that differ`}
                  </button>
                ) : null}
                <DriftQueue
                  items={items}
                  filter={filter}
                  onFilterChange={setFilter}
                  selectedKey={selected?.key}
                  onSelect={(item) => setSelectedKey(item.key)}
                  selection={checked}
                  onToggleSelection={toggle}
                />
              </>
            )}
          </MorphTabPanel>
        </Section>
      </div>
    </>
  )
}

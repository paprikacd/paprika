"use client"

import { useSearchParams } from "next/navigation"
import { useMemo, useState } from "react"

import { RolloutDebugPanel } from "@/components/dashboard/rollout-debug-panel"
import { usePublishConsoleScope } from "@/components/layout/console-header"
import { LineState } from "@/components/line/line-state"
import { PageHead } from "@/components/line/page-head"
import { Section } from "@/components/line/section"
import {
  MorphTabList,
  MorphTabPanel,
  type MorphTab,
} from "@/components/ui/morph-tabs"
import type { Rollout } from "@/gen/paprika/v1/api_pb"
import { FOCUSED_REFRESH_INTERVAL_MS } from "@/lib/fleet-refresh"

import { AnalysisBoard } from "../analysis-board"
import { SETTLED_PHASES } from "../bluegreen-model"
import { BlueGreenPreviewBoard } from "../bluegreen-preview-board"
import { DecisionRecord, hasDecision } from "../decision-record"
import { RollingLine } from "../rolling-line"
import { RolloutActions } from "../rollout-actions"
import { useNow } from "../rollout-chrome"
import { RolloutDecisionEvidenceBoard } from "../rollout-decision-evidence"
import { RolloutLog } from "../rollout-log"
import {
  analysisResultsFromConditions,
  buildAnalysisRows,
  selectAnalysisRun,
  type AnalysisRow,
} from "../rollout-model"
import {
  defaultRolloutClient,
  useAnalysisRuns,
  useDataSources,
  useRollout,
  useRolloutDecisionEvidence,
  type RolloutConsoleClient,
} from "../rollout-queries"
import { isHeld, rolloutSay } from "../rollout-story"
import { SplitBoard } from "../split-board"
import { TrafficBand } from "../traffic-band"

type SideTab = "log" | "setup" | "decision"

const PANEL_ID = "rollout-side-panel"
const TAB_PREFIX = "rollout-side"

/**
 * One rollout. The line is the release itself: a canary widens into its steps,
 * blue-green runs a second track beside it, and a release without steps says
 * only what the API does. Under it: whether it may go on, its own checks, and
 * what happened so far. Every part draws only what the API returned.
 */
export function RolloutDetailView({
  client = defaultRolloutClient(),
}: {
  client?: RolloutConsoleClient
} = {}) {
  const searchParams = useSearchParams()
  const namespace = searchParams.get("namespace") ?? ""
  const name = searchParams.get("name") ?? ""
  const now = useNow()

  const [selectedReceiptId, setSelectedReceiptId] = useState("")
  const [isAdvancing, setIsAdvancing] = useState(false)
  const [tab, setTab] = useState<SideTab>("log")

  const sources = useDataSources(client)
  const detail = useRollout(client, namespace, name)
  const rollout = detail.data?.rollout
  const decisionEvidence = useRolloutDecisionEvidence(
    client,
    namespace,
    name,
    selectedReceiptId,
  )

  const analysisRuns = useAnalysisRuns(
    client,
    namespace,
    Boolean(rollout && rollout.analysisChecks.length > 0),
  )

  usePublishConsoleScope({
    indexGeneration: sources.indexGeneration,
    refreshedAt: detail.dataUpdatedAt || undefined,
    isRefreshing: detail.isFetching,
    intervalMs: FOCUSED_REFRESH_INTERVAL_MS,
  })

  const analysisRows = useMemo(() => {
    if (!rollout) return []
    const run = selectAnalysisRun(
      analysisRuns.data?.analysisRuns ?? [],
      rollout,
    )
    const results = run?.results.length
      ? run.results
      : analysisResultsFromConditions(rollout.conditions)
    return buildAnalysisRows(rollout.analysisChecks, results)
  }, [rollout, analysisRuns.data])

  const crumbs = [
    ...(namespace
      ? [
          {
            label: namespace,
            href: `/dashboard/rollouts/?namespace=${encodeURIComponent(namespace)}`,
          },
        ]
      : []),
    ...(name ? [{ label: name }] : []),
  ]

  if (detail.isPending) {
    return (
      <>
        <PageHead title={name || "Rollout"} crumbs={crumbs} line={false} />
        <LineState kind="loading" title="Loading rollout" className="mt-6" />
      </>
    )
  }

  if (detail.isError || !rollout) {
    return (
      <>
        <PageHead title={name || "Rollout"} crumbs={crumbs} line={false} />
        <LineState
          kind={detail.isError ? "error" : "empty"}
          title={
            detail.isError
              ? "This rollout could not be loaded."
              : "No rollout matches that namespace and name."
          }
          className="mt-6"
        />
      </>
    )
  }

  const refresh = () => {
    void detail.refetch()
    void decisionEvidence.refetch()
  }
  const evidence = decisionEvidence.data
  const recorded = hasDecision(evidence)
  const tabs: MorphTab<SideTab>[] = [
    { id: "log", label: "So far" },
    { id: "setup", label: "Setup" },
    ...(recorded ? [{ id: "decision" as const, label: "Decision" }] : []),
  ]
  const activeTab = tab === "decision" && !recorded ? "log" : tab

  return (
    <>
      <PageHead
        title={rollout.name}
        crumbs={crumbs}
        line={false}
        say={rolloutSay(rollout, analysisRows, now)}
        actions={
          <RolloutActions client={client} rollout={rollout} onCompleted={refresh} />
        }
      />
      <RolloutDrawing rollout={rollout} analysisRows={analysisRows} now={now} />
      <div className="grid min-w-0 gap-x-10 gap-y-8 pt-7 lg:grid-cols-[repeat(auto-fit,minmax(20rem,1fr))]">
        <RolloutDecisionEvidenceBoard
          evidence={evidence}
          isLoading={
            decisionEvidence.isPending && Boolean(client.getRolloutDecisionEvidence)
          }
          settled={SETTLED_PHASES.has(rollout.phase)}
          onShowRecord={() => setTab("decision")}
          isAdvancing={isAdvancing}
          onAdvance={async () => {
            setIsAdvancing(true)
            try {
              await client.promoteRollout({
                namespace: rollout.namespace,
                name: rollout.name,
              })
              setSelectedReceiptId("")
              await Promise.all([detail.refetch(), decisionEvidence.refetch()])
            } finally {
              setIsAdvancing(false)
            }
          }}
        />
        {analysisRows.length > 0 ? (
          <AnalysisBoard rows={analysisRows} paused={isHeld(rollout)} />
        ) : null}
        <Section aria-label="About this rollout">
          <MorphTabList
            tabs={tabs}
            value={activeTab}
            onValueChange={setTab}
            label="About this rollout"
            idPrefix={TAB_PREFIX}
            panelId={PANEL_ID}
          />
          <MorphTabPanel
            key={activeTab}
            id={PANEL_ID}
            labelledBy={`${TAB_PREFIX}-${activeTab}`}
            direction="right"
          >
            {activeTab === "log" ? <RolloutLog conditions={rollout.conditions} /> : null}
            {activeTab === "setup" ? <RolloutDebugPanel rollout={rollout} /> : null}
            {activeTab === "decision" && recorded ? (
              <div className="pt-2">
                <DecisionRecord
                  evidence={evidence}
                  selectedReceiptId={selectedReceiptId}
                  onSelectReceipt={setSelectedReceiptId}
                />
              </div>
            ) : null}
          </MorphTabPanel>
        </Section>
      </div>
    </>
  )
}

function RolloutDrawing({
  rollout,
  analysisRows,
  now,
}: {
  rollout: Rollout
  analysisRows: readonly AnalysisRow[]
  now: number
}) {
  if (rollout.strategyType === "BlueGreen") {
    return (
      <BlueGreenPreviewBoard
        rollout={rollout}
        analysisRows={analysisRows}
        nowMs={now}
      />
    )
  }
  if (rollout.canarySteps.length > 0) return <TrafficBand rollout={rollout} now={now} />
  if (rollout.strategyType === "ABTest" || rollout.strategyType === "Mirror") {
    return <SplitBoard rollout={rollout} />
  }
  return <RollingLine rollout={rollout} />
}

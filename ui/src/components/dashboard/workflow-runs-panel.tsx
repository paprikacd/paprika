"use client"

import Link from "next/link"
import { useCallback, useEffect, useMemo, useState } from "react"
import { createPromiseClient } from "@connectrpc/connect"

import { PaprikaService } from "@/gen/paprika/v1/api_connect"
import type {
  WorkflowRunDetail,
  WorkflowRunSummary,
  WorkflowWaitRecordProto,
} from "@/gen/paprika/v1/api_pb"
import { LineRule } from "@/components/line/line-link"
import { LineState } from "@/components/line/line-state"
import { PageHead } from "@/components/line/page-head"
import { ConsoleButton, consoleButtonClass } from "@/components/ui/console-button"
import { SearchField } from "@/components/ui/search-field"
import { createTransport } from "@/lib/transport"

import { plainWords, type Notice } from "./page-bits"
import { RunInspectorDrawer } from "./run-inspector-drawer"
import { ViewTabs } from "./view-tabs"
import { WorkflowRunDetailView } from "./workflow-run-detail"
import { runTitle, WorkflowRunList } from "./workflow-run-list"

type Banner = { tone: React.ComponentProps<typeof Notice>["tone"]; text: string }

export interface WorkflowRunClient {
  listWorkflowRuns: (req: {
    namespace?: string
    project?: string
    phase?: string
  }) => Promise<{
    runs: WorkflowRunSummary[]
    versionPinNotice: string
    replayBoundaryNotice: string
    cancellationBoundaryNotice: string
  }>
  getWorkflowRun: (req: {
    namespace?: string
    project?: string
    runId: string
  }) => Promise<{
    run?: WorkflowRunDetail
    versionPinNotice: string
    replayBoundaryNotice: string
    cancellationBoundaryNotice: string
  }>
  holdWorkflowRun: (req: {
    namespace?: string
    project?: string
    runId: string
    reason?: string
  }) => Promise<{ run?: WorkflowRunDetail }>
  resumeWorkflowRun: (req: {
    namespace?: string
    project?: string
    runId: string
  }) => Promise<{ run?: WorkflowRunDetail }>
  resumeWorkflowWait: (req: {
    namespace?: string
    project?: string
    runId: string
    waitId?: string
    resumeToken?: string
    correlationKey?: string
    resolutionJson?: string
    decisionReceiptRef?: string
    expectedFenceEpoch?: bigint
  }) => Promise<{ run?: WorkflowRunDetail }>
  cancelWorkflowRun: (req: {
    namespace?: string
    project?: string
    runId: string
    reason?: string
  }) => Promise<{ run?: WorkflowRunDetail }>
}

function defaultClient(): WorkflowRunClient {
  return createPromiseClient(PaprikaService, createTransport()) as unknown as WorkflowRunClient
}

export function WorkflowRunsPanel({
  namespace = "paprika-system",
  project = "default",
  client: injectedClient,
}: {
  namespace?: string
  project?: string
  client?: WorkflowRunClient
}) {
  const api = useMemo(() => injectedClient ?? defaultClient(), [injectedClient])

  const [runs, setRuns] = useState<WorkflowRunSummary[]>([])
  const [selectedRunId, setSelectedRunId] = useState<string>("")
  const [detail, setDetail] = useState<WorkflowRunDetail | null>(null)
  const [selectedStep, setSelectedStep] = useState<string>("")
  const [phase, setPhase] = useState("all")
  const [search, setSearch] = useState("")
  const [pinNotice, setPinNotice] = useState(
    "A run keeps the versions it began with. A newer draft does not change it."
  )
  const [replayNotice, setReplayNotice] = useState(
    "Going on from here uses what is recorded. No finished call is made again."
  )
  const [cancelNotice, setCancelNotice] = useState(
    "Cancelling stops new steps. It does not undo what was done."
  )
  const [banner, setBanner] = useState<Banner | null>(null)
  const [busy, setBusy] = useState(false)
  const [loading, setLoading] = useState(true)
  const [error, setError] = useState<string | null>(null)

  const loadList = useCallback(async () => {
    const resp = await api.listWorkflowRuns({ namespace, project })
    setRuns(resp.runs)
    if (resp.versionPinNotice) setPinNotice(resp.versionPinNotice)
    if (resp.replayBoundaryNotice) setReplayNotice(resp.replayBoundaryNotice)
    if (resp.cancellationBoundaryNotice) setCancelNotice(resp.cancellationBoundaryNotice)
    return resp.runs
  }, [api, namespace, project])

  const loadRunDetail = useCallback(
    async (runId: string) => {
      if (!runId) return
      const resp = await api.getWorkflowRun({ namespace, project, runId })
      if (resp.run) {
        setDetail(resp.run)
        if (resp.run.invocations.length > 0) {
          const waiting = resp.run.invocations.find((i) => i.status === "waiting")
          setSelectedStep(waiting?.stepName ?? resp.run.invocations[0].stepName)
        }
      }
    },
    [api, namespace, project]
  )

  const init = useCallback(
    async (stillWanted: () => boolean = () => true) => {
      try {
        const list = await loadList()
        if (!stillWanted()) return
        setLoading(false)
        setError(null)
        if (list.length > 0) {
          setSelectedRunId(list[0].runId)
          await loadRunDetail(list[0].runId)
        }
      } catch (err) {
        if (!stillWanted()) return
        setLoading(false)
        setError(err instanceof Error ? err.message : "Failed to load workflow runs")
      }
    },
    [loadList, loadRunDetail]
  )

  useEffect(() => {
    let wanted = true
    void (async () => init(() => wanted))()
    return () => {
      wanted = false
    }
  }, [init])

  const handleSelectRun = async (runId: string) => {
    setSelectedRunId(runId)
    setBanner(null)
    try {
      await loadRunDetail(runId)
    } catch (err) {
      setError(err instanceof Error ? err.message : "Failed to load workflow run")
    }
  }

  const handleTogglePause = async () => {
    if (!detail) return
    setBusy(true)
    setBanner(null)
    try {
      const resp = detail.paused
        ? await api.resumeWorkflowRun({ namespace: detail.namespace || namespace, project: detail.project || project, runId: detail.runId })
        : await api.holdWorkflowRun({
            namespace: detail.namespace || namespace,
            project: detail.project || project,
            runId: detail.runId,
            reason: "Paused by operator in console",
          })
      if (resp.run) {
        setDetail(resp.run)
        setBanner({
          tone: "good",
          text: resp.run.paused
            ? "Paused. What is running finishes, and no new step starts."
            : "Going again from where it stopped. Finished steps are not done twice.",
        })
        await loadList()
      }
    } catch (err) {
      setBanner({ tone: "fail", text: err instanceof Error ? err.message : "Failed to update scheduling state" })
    } finally {
      setBusy(false)
    }
  }

  const handleResumeWait = async (wait: WorkflowWaitRecordProto) => {
    if (!detail) return
    setBusy(true)
    setBanner(null)
    try {
      const resp = await api.resumeWorkflowWait({
        namespace: detail.namespace || namespace,
        project: detail.project || project,
        runId: detail.runId,
        waitId: wait.waitId,
        resumeToken: wait.resumeToken,
        resolutionJson: JSON.stringify({ approved: true, resumedVia: "console" }),
        expectedFenceEpoch: detail.lease?.fenceEpoch ?? BigInt(1),
      })
      if (resp.run) {
        setDetail(resp.run)
        setBanner({
          tone: "good",
          text: `${wait.stepName} may go on. That answer cannot be used twice.`,
        })
        await loadList()
      }
    } catch (err) {
      setBanner({ tone: "fail", text: err instanceof Error ? err.message : "Failed to resume wait" })
    } finally {
      setBusy(false)
    }
  }

  const handleCancelRun = async () => {
    if (!detail) return
    setBusy(true)
    setBanner(null)
    try {
      const resp = await api.cancelWorkflowRun({
        namespace: detail.namespace || namespace,
        project: detail.project || project,
        runId: detail.runId,
        reason: "Cancelled by operator in console",
      })
      if (resp.run) {
        setDetail(resp.run)
        setBanner({
          tone: "good",
          text: "Cancelled. Undoing what it did is a separate step.",
        })
        await loadList()
      }
    } catch (err) {
      setBanner({ tone: "fail", text: err instanceof Error ? err.message : "Failed to cancel run" })
    } finally {
      setBusy(false)
    }
  }

  const actions = (
    <>
      <Link href="/dashboard/pipelines/effects/" className={consoleButtonClass("quiet")}>
        Effects
      </Link>
      <Link href="/dashboard/pipelines/studio/" className={consoleButtonClass()}>
        Open Studio
      </Link>
    </>
  )

  if (loading || runs.length === 0) {
    return (
      <>
        <PageHead title="Runs" actions={actions} line={false} />
        {loading ? (
          <LineState kind="loading" title="Reading the runs" className="mt-6" />
        ) : error ? (
          <LineState
            kind="error"
            title="The runs did not load."
            className="mt-6"
            action={<ConsoleButton onClick={() => void init()}>Try again</ConsoleButton>}
          >
            {error}
          </LineState>
        ) : (
          <LineState kind="empty" title="No workflow has run here yet" className="mt-6">
            A run shows up once a trigger starts a workflow, or somebody starts one with{" "}
            <code className="font-mono text-note">paprika runs</code>. It can wait for hours and
            picks up where it stopped.
          </LineState>
        )}
      </>
    )
  }

  const phases = [...new Set(runs.map((run) => run.phase))]
  const needle = search.trim().toLowerCase()
  const shown = runs.filter(
    (run) =>
      (phase === "all" || run.phase === phase) &&
      (!needle ||
        [runTitle(run), run.runId, run.incidentId, run.application].some((text) =>
          text.toLowerCase().includes(needle),
        )),
  )

  return (
    <div>
      <PageHead title="Runs" say={runsSentence(runs)} actions={actions} line={false} />
      <div className="mt-3.5 mb-2 flex flex-wrap items-center justify-between gap-x-6 gap-y-2">
        <ViewTabs
          label="Filter runs by state"
          tabs={[
            { value: "all", label: "All", count: runs.length },
            ...phases.map((value) => ({
              value,
              label: value === "succeeded" ? "Finished" : plainWords(value),
              count: runs.filter((run) => run.phase === value).length,
            })),
          ]}
          value={phase}
          onValueChange={setPhase}
        />
        <SearchField
          label="Find a run"
          hideLabel
          placeholder="Name, id or incident"
          value={search}
          onChange={setSearch}
          className="w-[220px] max-w-full"
        />
      </div>
      <LineRule />
      {shown.length > 0 ? (
        <WorkflowRunList
          runs={shown}
          selectedId={selectedRunId}
          onSelect={(runId) => void handleSelectRun(runId)}
        />
      ) : (
        <p className="py-4 text-(--text-secondary)">No run fits that.</p>
      )}
      {error ? (
        <p role="alert" className="pt-3 text-status-failed-text">
          {error}
        </p>
      ) : null}

      {detail ? (
        <>
          <WorkflowRunDetailView
            detail={detail}
            selectedStep={selectedStep}
            onSelectStep={setSelectedStep}
            banner={banner}
            busy={busy}
            notices={{ pin: pinNotice, replay: replayNotice, cancel: cancelNotice }}
            onTogglePause={() => void handleTogglePause()}
            onCancel={() => void handleCancelRun()}
            onResumeWait={(wait) => void handleResumeWait(wait)}
          />
          {!injectedClient ? (
            <RunInspectorDrawer
              namespace={detail.namespace || namespace}
              project={detail.project || project}
              runId={detail.runId}
              onForkCreated={(forkedId) => {
                void loadList().then(() => loadRunDetail(forkedId))
              }}
            />
          ) : null}
        </>
      ) : null}
    </div>
  )
}

/** "3 runs. One is waiting, 2 finished." */
export function runsSentence(runs: readonly WorkflowRunSummary[]): string {
  const count = (test: (run: WorkflowRunSummary) => boolean) => runs.filter(test).length
  const parts = [
    { n: count((run) => run.phase === "waiting"), one: "is waiting", many: "are waiting" },
    { n: count((run) => run.phase === "running"), one: "is running", many: "are running" },
    { n: count((run) => run.phase === "failed"), one: "failed", many: "failed" },
    { n: count((run) => run.phase === "succeeded"), one: "finished", many: "finished" },
  ]
    .filter((part) => part.n > 0)
    .map((part) => (part.n === 1 ? `one ${part.one}` : `${part.n} ${part.many}`))
  const total = runs.length === 1 ? "One run" : `${runs.length} runs`
  if (parts.length === 0) return `${total}.`
  const rest = parts.join(", ")
  return `${total}. ${rest.charAt(0).toUpperCase()}${rest.slice(1)}.`
}

"use client"

import Link from "next/link"
import { useCallback, useEffect, useMemo, useState } from "react"
import { createPromiseClient } from "@connectrpc/connect"

import { WorkflowPlatformService } from "@/gen/paprika/workflows/v1/workflows_connect"
import type {
  GetRunInspectorResponse,
  RunInspectorNodeProto,
  TestRunRecordedInputsResponse,
  ForkWorkflowRunResponse,
  PromoteRunToTemplateDraftResponse,
} from "@/gen/paprika/workflows/v1/workflows_pb"
import { Facts, Section } from "@/components/line/section"
import { ConsoleButton, consoleButtonClass } from "@/components/ui/console-button"
import { StatusPill } from "@/components/ui/status-chip"
import { createTransport } from "@/lib/transport"
import { cn } from "@/lib/utils"

import {
  Code,
  Id,
  More,
  Notice,
  TABLE_CELL,
  TABLE_HEAD,
  plainWords,
  whenAt,
  workflowMark,
} from "./page-bits"
import { ViewTabs } from "./view-tabs"

type DetailTab = "inputs" | "outputs" | "attempts" | "receipts" | "waits"

interface RunInspectorDrawerProps {
  namespace: string
  project: string
  runId: string
  onForkCreated?: (forkedRunId: string) => void
}

/** What the run recorded, step by step, and what can be made from it. */
export function RunInspectorDrawer({
  namespace,
  project,
  runId,
  onForkCreated,
}: RunInspectorDrawerProps) {
  const client = useMemo(() => createPromiseClient(WorkflowPlatformService, createTransport()), [])

  const [inspector, setInspector] = useState<GetRunInspectorResponse | null>(null)
  const [selectedStep, setSelectedStep] = useState<string>("")
  const [detailTab, setDetailTab] = useState<DetailTab>("inputs")
  const [pageToken, setPageToken] = useState<string>("")
  const [loading, setLoading] = useState(false)
  const [busyAction, setBusyAction] = useState<string | null>(null)
  const [errorNote, setErrorNote] = useState<string | null>(null)

  const [testResult, setTestResult] = useState<TestRunRecordedInputsResponse | null>(null)
  const [forkResult, setForkResult] = useState<ForkWorkflowRunResponse | null>(null)
  const [templateResult, setTemplateResult] = useState<PromoteRunToTemplateDraftResponse | null>(null)

  const fetchInspector = useCallback(
    async (token: string) => {
      if (!runId) return
      setLoading(true)
      try {
        const res = await client.getRunInspector({
          namespace,
          project,
          runId,
          pageSize: 20,
          pageToken: token,
        })
        setInspector(res)
        setSelectedStep((prev) =>
          prev && res.nodes.some((n) => n.stepName === prev) ? prev : (res.nodes[0]?.stepName ?? "")
        )
        setErrorNote(null)
      } catch (err) {
        setErrorNote(err instanceof Error ? err.message : "What this run recorded could not be read")
      } finally {
        setLoading(false)
      }
    },
    [client, namespace, project, runId]
  )

  useEffect(() => {
    let cancelled = false
    async function load() {
      if (!runId) return
      try {
        const res = await client.getRunInspector({
          namespace,
          project,
          runId,
          pageSize: 20,
          pageToken: "",
        })
        if (cancelled) return
        setInspector(res)
        setPageToken("")
        setSelectedStep((prev) =>
          prev && res.nodes.some((n) => n.stepName === prev) ? prev : (res.nodes[0]?.stepName ?? "")
        )
        setErrorNote(null)
      } catch (err) {
        if (!cancelled) {
          setErrorNote(err instanceof Error ? err.message : "What this run recorded could not be read")
        }
      }
    }
    void load()
    return () => {
      cancelled = true
    }
  }, [client, namespace, project, runId])

  const handleTestRecordedInputs = async () => {
    setBusyAction("test")
    setErrorNote(null)
    try {
      const res = await client.testRunRecordedInputs({ namespace, project, runId })
      setTestResult(res)
    } catch (err) {
      setErrorNote(err instanceof Error ? err.message : "Failed to test recorded inputs")
    } finally {
      setBusyAction(null)
    }
  }

  const handleForkRun = async () => {
    setBusyAction("fork")
    setErrorNote(null)
    try {
      const res = await client.forkWorkflowRun({
        namespace,
        project,
        sourceRunId: runId,
      })
      setForkResult(res)
      if (res.forkedRunId && onForkCreated) {
        onForkCreated(res.forkedRunId)
      }
    } catch (err) {
      setErrorNote(err instanceof Error ? err.message : "Failed to start a copy")
    } finally {
      setBusyAction(null)
    }
  }

  const handleCreateTemplateDraft = async () => {
    if (!inspector) return
    setBusyAction("template")
    setErrorNote(null)
    try {
      const res = await client.promoteRunToTemplateDraft({
        namespace,
        project,
        sourceRunId: runId,
        draftWorkflowId: `${inspector.pinnedWorkflowId || "workflow"}-template-draft`,
      })
      setTemplateResult(res)
    } catch (err) {
      setErrorNote(err instanceof Error ? err.message : "Failed to make a draft")
    } finally {
      setBusyAction(null)
    }
  }

  if (!inspector) {
    return errorNote ? (
      <Section title="What it recorded" className="mt-8">
        <Notice tone="warn" role="alert" className="pt-1">
          {errorNote}
        </Notice>
      </Section>
    ) : null
  }

  const activeNode: RunInspectorNodeProto | null =
    inspector.nodes.find((n) => n.stepName === selectedStep) ?? inspector.nodes[0] ?? null
  const actions = inspector.availableActions
  const journal = inspector.journalPage

  return (
    <Section
      title="What it recorded"
      meta={`${inspector.pinnedWorkflowTitle || inspector.pinnedWorkflowId}, version ${inspector.pinnedWorkflowVersion}`}
      className="mt-8"
    >
      <div data-testid="run-inspector-panel">
        <p className="text-(--text-secondary)">
          Looking never repeats a step: {inspector.dispatchedLiveCalls} live calls from here.
          {inspector.newerDraftRevision > 0
            ? ` Draft ${inspector.newerDraftRevision} does not change this run.`
            : ""}
        </p>
        <div className="flex flex-wrap gap-2.5 pt-3">
          <ConsoleButton
            disabled={busyAction !== null || !actions?.canTestRecordedInputs}
            onClick={() => void handleTestRecordedInputs()}
          >
            {busyAction === "test" ? "Rehearsing" : "Rehearse it"}
          </ConsoleButton>
          <ConsoleButton
            disabled={busyAction !== null || !actions?.canForkRun}
            onClick={() => void handleForkRun()}
          >
            {busyAction === "fork" ? "Starting" : "Start a copy"}
          </ConsoleButton>
          <ConsoleButton
            disabled={busyAction !== null || !actions?.canCreateTemplate}
            onClick={() => void handleCreateTemplateDraft()}
          >
            {busyAction === "template" ? "Making" : "Make a draft"}
          </ConsoleButton>
          <ConsoleButton
            tone="quiet"
            disabled={loading || busyAction !== null}
            onClick={() => void fetchInspector(pageToken)}
          >
            Read it again
          </ConsoleButton>
        </div>

        {errorNote ? (
          <Notice tone="warn" role="alert" className="pt-3">
            {errorNote}
          </Notice>
        ) : null}

        {testResult ? (
          <div data-testid="run-inspector-test-result" role="status" className="pt-4">
            <p className="font-medium">
              {testResult.productionBlocked
                ? "Rehearsed. Nothing outside was touched."
                : "Rehearsed, but outside calls were not blocked."}{" "}
              {testResult.dispatchedLive} live calls.
            </p>
            <p className="text-(--text-secondary)">{testResult.safetyNotice}</p>
            <ul className="pt-1">
              {testResult.steps.map((step) => (
                <li key={step.nodeId} className="border-b border-rule py-2 last:border-b-0">
                  <b className="font-medium">{plainWords(step.nodeId)}</b>{" "}
                  <span className="text-(--text-secondary)">
                    {step.kind}: {step.summary}
                  </span>
                </li>
              ))}
            </ul>
            <ConsoleButton tone="quiet" onClick={() => setTestResult(null)}>
              Put it away
            </ConsoleButton>
          </div>
        ) : null}

        {forkResult ? (
          <div data-testid="run-inspector-fork-result" role="status" className="pt-4">
            <p className="font-medium">
              A copy is running: <Id>{forkResult.forkedRunId}</Id>, from{" "}
              <Id>{forkResult.sourceRunId}</Id>, with {forkResult.freshInvocationCount} fresh
              steps.
            </p>
            <p className="text-(--text-secondary)">{forkResult.forkBoundaryNotice}</p>
          </div>
        ) : null}

        {templateResult ? (
          <div data-testid="run-inspector-template-result" role="status" className="pt-4">
            <p className="font-medium">
              Draft {templateResult.draftRevision} of <Id>{templateResult.draftWorkflowId}</Id> is
              ready. It is {templateResult.published ? "published" : "not published"} and{" "}
              {templateResult.autoEnabled ? "switched on" : "switched off"}.
            </p>
            <p className="text-(--text-secondary)">{templateResult.boundaryNotice}</p>
            <Link
              href="/dashboard/pipelines/studio/"
              className={cn(consoleButtonClass(), "mt-2.5")}
            >
              Open it in Studio
            </Link>
          </div>
        ) : null}

        <div className="grid items-start gap-x-10 gap-y-6 pt-4 xl:grid-cols-[minmax(0,5fr)_minmax(0,4fr)]">
          <table data-testid="run-inspector-ordered" className="w-full border-collapse">
            <caption className="sr-only">Steps in order</caption>
            <thead>
              <tr className="border-b border-rule-strong">
                <th scope="col" className={TABLE_HEAD}>
                  Step
                </th>
                <th scope="col" className={TABLE_HEAD}>
                  State
                </th>
                <th scope="col" className={TABLE_HEAD}>
                  Proof
                </th>
                <th scope="col" className={cn(TABLE_HEAD, "hidden sm:table-cell")}>
                  Checked
                </th>
                <th scope="col" className={cn(TABLE_HEAD, "hidden pr-0 sm:table-cell")}>
                  Helped
                </th>
              </tr>
            </thead>
            <tbody>
              {inspector.nodes.map((node) => {
                const on = activeNode?.stepName === node.stepName
                return (
                  <tr
                    key={node.stepName}
                    className={cn("border-b border-rule last:border-b-0", on && "bg-selected")}
                  >
                    <th scope="row" className="py-1.5 pr-4 text-left font-normal">
                      <button
                        type="button"
                        aria-pressed={on}
                        onClick={() => setSelectedStep(node.stepName)}
                        className="cursor-pointer text-left font-cond text-count leading-6 font-semibold hover:underline pointer-coarse:min-h-11"
                      >
                        {node.title || node.stepName}
                      </button>
                      <span className="block text-note text-muted-foreground">{node.kind}</span>
                    </th>
                    <td className={TABLE_CELL}>
                      <StatusPill tone={workflowMark(node.status)} label={plainWords(node.status)} />
                    </td>
                    <td className={TABLE_CELL}>
                      <StatusPill
                        tone={workflowMark(node.evidenceState)}
                        label={plainWords(node.evidenceState)}
                      />
                    </td>
                    <td className={cn(TABLE_CELL, "hidden text-note sm:table-cell")}>
                      {plainWords(node.verificationState)}
                    </td>
                    <td className={cn(TABLE_CELL, "hidden pr-0 text-note sm:table-cell")}>
                      {plainWords(node.recoveryState)}
                    </td>
                  </tr>
                )
              })}
            </tbody>
          </table>

          {activeNode ? (
            <div data-testid="run-inspector-step-detail" className="min-w-0">
              <h3 className="font-cond text-count leading-6 font-semibold">
                {activeNode.title || activeNode.stepName}
              </h3>
              <p className="text-note text-(--text-secondary)">{activeNode.evidenceNote}</p>
              <ViewTabs
                label={`What ${activeNode.title || activeNode.stepName} recorded`}
                tabs={[
                  { value: "inputs", label: "Given" },
                  { value: "outputs", label: "Gave" },
                  { value: "attempts", label: "Tries", count: activeNode.attempts.length },
                  { value: "receipts", label: "Receipts", count: activeNode.effectReceipts.length },
                  { value: "waits", label: "Waits", count: activeNode.waits.length },
                ]}
                value={detailTab}
                onValueChange={setDetailTab}
                className="mb-2 gap-5"
              />
              <NodeRecord node={activeNode} tab={detailTab} />
              <Id className="block pt-2 text-muted-foreground">{activeNode.invocationId}</Id>
            </div>
          ) : null}
        </div>

        {inspector.linkedArtifacts.length > 0 ? (
          <>
            <h3 className="pt-5 font-cond text-count leading-6 font-semibold">Goes with it</h3>
            <ul>
              {inspector.linkedArtifacts.map((art) => (
                <li
                  key={art.id}
                  className="flex flex-wrap items-baseline gap-x-5 gap-y-1 border-b border-rule py-2.5 last:border-b-0"
                >
                  <span className="mr-auto min-w-0">
                    <b className="font-medium">{art.title}</b>{" "}
                    <span className="text-note text-muted-foreground">{plainWords(art.kind)}</span>
                  </span>
                  <span className="text-note text-(--text-secondary)">
                    Signed: {plainWords(art.attestationState).toLowerCase()}
                  </span>
                  <span className="text-note text-(--text-secondary)">
                    Run: {plainWords(art.executionState).toLowerCase()}
                  </span>
                  <span className="text-note text-(--text-secondary)">
                    Recovery: {plainWords(art.recoveryState).toLowerCase()}
                  </span>
                </li>
              ))}
            </ul>
          </>
        ) : null}

        {journal ? (
          <>
            <div className="flex flex-wrap items-center gap-x-4 gap-y-2 pt-4 text-note">
              <StatusPill
                tone={workflowMark(journal.completeness)}
                label={`Journal ${plainWords(journal.completeness).toLowerCase()}`}
              />
              <span className="text-(--text-secondary)">{journal.historyStatusNotice}</span>
              {journal.nextPageToken ? (
                <ConsoleButton
                  onClick={() => {
                    setPageToken(journal.nextPageToken)
                    void fetchInspector(journal.nextPageToken)
                  }}
                >
                  Next page
                </ConsoleButton>
              ) : null}
            </div>
            {journal.entries.length > 0 ? (
              <More label={`Entries on this page, ${journal.entries.length}`}>
                <ol>
                  {journal.entries.map((entry) => (
                    <li key={entry.eventId} className="flex gap-4 border-b border-rule py-1.5 text-note">
                      <span className="w-[104px] flex-none text-muted-foreground tabular-nums">
                        {whenAt(entry.occurredAtUnixMs)}
                      </span>
                      <span className="min-w-0">
                        {entry.title}, {plainWords(entry.status).toLowerCase()}
                      </span>
                    </li>
                  ))}
                </ol>
              </More>
            ) : null}
          </>
        ) : null}

        <More label="What this page keeps apart" className="pt-2">
          <p className="max-w-[80ch] text-note text-(--text-secondary)">
            {inspector.draftIsolationNotice} {actions?.derivationNotice}
          </p>
        </More>
      </div>
    </Section>
  )
}

function NodeRecord({ node, tab }: { node: RunInspectorNodeProto; tab: DetailTab }) {
  const nothing = (words: string) => <p className="text-(--text-secondary)">{words}</p>
  switch (tab) {
    case "inputs":
      return node.inputsJson ? <Code>{node.inputsJson}</Code> : nothing("It was given nothing.")
    case "outputs":
      return node.outputsJson ? (
        <Code>{node.outputsJson}</Code>
      ) : (
        nothing(`${plainWords(node.evidenceState)}. ${node.evidenceNote}`)
      )
    case "attempts":
      return node.attempts.length === 0 ? (
        nothing("It has not been tried.")
      ) : (
        <ul>
          {node.attempts.map((attempt) => (
            <li key={attempt.attemptId} className="border-b border-rule py-2 text-note last:border-b-0">
              Try {attempt.attemptNumber}, {plainWords(attempt.status).toLowerCase()}, on{" "}
              {attempt.workerId}, turn {String(attempt.fenceEpoch)}{" "}
              <Id className="text-muted-foreground">{attempt.attemptId}</Id>
            </li>
          ))}
        </ul>
      )
    case "receipts":
      return node.effectReceipts.length === 0 ? (
        nothing("No receipt for a change outside.")
      ) : (
        <ul>
          {node.effectReceipts.map((receipt) => (
            <li key={receipt.invocationId} className="border-b border-rule py-2 last:border-b-0">
              <Facts
                className="text-note"
                items={[
                  { label: "Did it", value: plainWords(receipt.attribution) },
                  { label: "Checked", value: plainWords(receipt.postChangeVerification) },
                  { label: "Helped", value: plainWords(receipt.recoveryOutcome) },
                  { label: "Key", value: <Id>{receipt.operationKey}</Id> },
                  { label: "Id", value: <Id>{receipt.invocationId}</Id> },
                ]}
              />
            </li>
          ))}
        </ul>
      )
    case "waits":
      return node.waits.length === 0 ? (
        nothing("It did not wait.")
      ) : (
        <ul>
          {node.waits.map((wait) => (
            <li key={wait.waitId} className="border-b border-rule py-2 text-note last:border-b-0">
              {plainWords(wait.kind)}, {plainWords(wait.status).toLowerCase()}
              {wait.correlationKey ? (
                <>
                  , about <Id>{wait.correlationKey}</Id>
                </>
              ) : null}{" "}
              <Id className="text-muted-foreground">{wait.waitId}</Id>
            </li>
          ))}
        </ul>
      )
  }
}

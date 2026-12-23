"use client"

import Link from "next/link"
import { useCallback, useEffect, useMemo, useState } from "react"
import { createPromiseClient } from "@connectrpc/connect"
import type { JsonValue } from "@bufbuild/protobuf"
import { WorkflowPlatformService } from "@/gen/paprika/workflows/v1/workflows_connect"
import {
  WorkflowGraphSpecProto,
  WorkflowNodeSpecProto,
  NodePositionProto,
  ConditionNodeConfigProto,
  FanInNodeConfigProto,
  AgentNodeConfigProto,
  PinnedActionAllowlistEntry,
  type WorkflowDefinitionDetail,
  type WorkflowDefinitionSummary,
  type ProposeWorkflowDiffResponse,
  type TestWorkflowDraftResponse,
} from "@/gen/paprika/workflows/v1/workflows_pb"
import { createTransport } from "@/lib/transport"
import { LineState } from "@/components/line/line-state"
import { PageHead } from "@/components/line/page-head"
import { ConsoleButton, consoleButtonClass } from "@/components/ui/console-button"
import { Seg } from "@/components/ui/seg"
import { cn } from "@/lib/utils"

import { FIELD, Labelled, Notice } from "./page-bits"
import { pieceLabel, WorkflowStudioCanvas, type PieceKind } from "./workflow-studio-canvas"
import { WorkflowPieceInspector } from "./workflow-studio-inspector"
import {
  ChangeByWords,
  ChecksTestVersions,
  PieceList,
  PiecePalette,
  type Answer,
  type LowerView,
} from "./workflow-studio-panels"

type StudioViewMode = "canvas" | "outline" | "source"

interface WorkflowStudioProps {
  namespace: string
  project: string
}

function serializeDraft(draft: WorkflowGraphSpecProto): string {
  return JSON.stringify(draft.toJson(), null, 2)
}

function cloneDraft(draft: WorkflowGraphSpecProto): WorkflowGraphSpecProto {
  return WorkflowGraphSpecProto.fromJson(draft.toJson(), { ignoreUnknownFields: true })
}

function starterDraft(title: string): WorkflowGraphSpecProto {
  return new WorkflowGraphSpecProto({
    schemaVersion: 1,
    title: title || "New recovery workflow",
    description: "A workflow drawn in Studio.",
    nodes: [
      new WorkflowNodeSpecProto({
        id: "incident-trigger",
        title: "Incident trigger",
        kind: "trigger",
        order: 1,
        position: new NodePositionProto({ x: 240, y: 32, manual: true }),
      }),
      new WorkflowNodeSpecProto({
        id: "collect-evidence",
        title: "Collect evidence",
        kind: "action",
        order: 2,
        dependsOn: ["incident-trigger"],
        position: new NodePositionProto({ x: 240, y: 148, manual: true }),
        actionRef: new PinnedActionAllowlistEntry({
          actionId: "inspect-release-diff",
          version: 1,
          effectType: "read",
        }),
      }),
    ],
  })
}

function countOf(n: number, thing: string): string {
  return `${n} ${thing}${n === 1 ? "" : "s"}`
}

/** Draw a workflow, check it, and publish it. */
export function WorkflowStudio({ namespace, project }: WorkflowStudioProps) {
  const client = useMemo(() => createPromiseClient(WorkflowPlatformService, createTransport()), [])

  const [summaries, setSummaries] = useState<WorkflowDefinitionSummary[]>([])
  const [selectedWorkflowId, setSelectedWorkflowId] = useState<string>("")
  const [detail, setDetail] = useState<WorkflowDefinitionDetail | null>(null)
  const [draft, setDraft] = useState<WorkflowGraphSpecProto | null>(null)
  const [sourceText, setSourceText] = useState<string>("")
  const [sourceParseError, setSourceParseError] = useState<string | null>(null)
  const [selectedNodeId, setSelectedNodeId] = useState<string | null>(null)
  const [viewMode, setViewMode] = useState<StudioViewMode>(() =>
    typeof window !== "undefined" && window.innerWidth < 768 ? "outline" : "canvas"
  )
  const [showLastValidPreview, setShowLastValidPreview] = useState(false)

  const [loading, setLoading] = useState(true)
  const [busyAction, setBusyAction] = useState<string | null>(null)
  const [errorBanner, setErrorBanner] = useState<string | null>(null)
  const [statusNote, setStatusNote] = useState<string | null>(null)
  const [conflictState, setConflictState] = useState<{
    serverRevision: number
    message: string
    serverDetail: WorkflowDefinitionDetail
  } | null>(null)

  const [draftBoundaryNote, setDraftBoundaryNote] = useState(
    "A draft does not touch a run. A run keeps the version it began with."
  )
  const [authoredEdgeNote, setAuthoredEdgeNote] = useState(
    "The lines here are the order you chose, not traffic between services."
  )

  const [newWorkflowId, setNewWorkflowId] = useState("")
  const [newWorkflowTitle, setNewWorkflowTitle] = useState("")
  const [aiPrompt, setAiPrompt] = useState("")
  const [proposal, setProposal] = useState<ProposeWorkflowDiffResponse | null>(null)
  const [testPreview, setTestPreview] = useState<TestWorkflowDraftResponse | null>(null)
  const [testBranch, setTestBranch] = useState<Answer>("true")
  const [lowerView, setLowerView] = useState<LowerView>("checks")
  const [creating, setCreating] = useState(false)

  const hydrateDetail = useCallback((wf: WorkflowDefinitionDetail) => {
    setDetail(wf)
    setSelectedWorkflowId(wf.workflowId)
    if (wf.draft) {
      const cloned = cloneDraft(wf.draft)
      setDraft(cloned)
      setSourceText(serializeDraft(cloned))
      setSourceParseError(null)
      setSelectedNodeId((prev) =>
        prev && cloned.nodes.some((n) => n.id === prev) ? prev : (cloned.nodes[0]?.id ?? null)
      )
    }
    setConflictState(null)
  }, [])

  const loadWorkflow = useCallback(
    async (workflowId: string, stillWanted: () => boolean = () => true) => {
      try {
        const res = await client.getWorkflowDefinition({ namespace, project, workflowId })
        if (!stillWanted()) return
        if (res.draftBoundaryNote) setDraftBoundaryNote(res.draftBoundaryNote)
        if (res.authoredEdgeNote) setAuthoredEdgeNote(res.authoredEdgeNote)
        if (res.workflow) {
          hydrateDetail(res.workflow)
        }
        setErrorBanner(null)
      } catch (err) {
        if (stillWanted()) {
          setErrorBanner(err instanceof Error ? err.message : "Failed to load workflow definition")
        }
      }
    },
    [client, hydrateDetail, namespace, project]
  )

  const loadInitial = useCallback(
    async (stillWanted: () => boolean = () => true) => {
      try {
        const res = await client.listWorkflowDefinitions({ namespace, project })
        if (!stillWanted()) return
        setSummaries(res.workflows)
        if (res.draftBoundaryNote) setDraftBoundaryNote(res.draftBoundaryNote)
        if (res.authoredEdgeNote) setAuthoredEdgeNote(res.authoredEdgeNote)
        setErrorBanner(null)
        if (res.workflows.length > 0) {
          await loadWorkflow(res.workflows[0].workflowId, stillWanted)
        } else {
          setDetail(null)
          setDraft(null)
        }
      } catch (err) {
        if (stillWanted()) {
          setErrorBanner(err instanceof Error ? err.message : "Failed to list workflow definitions")
        }
      } finally {
        if (stillWanted()) setLoading(false)
      }
    },
    [client, loadWorkflow, namespace, project]
  )

  useEffect(() => {
    let wanted = true
    void (async () => loadInitial(() => wanted))()
    return () => {
      wanted = false
    }
  }, [loadInitial])

  const updateCanonicalDraft = useCallback((updater: (current: WorkflowGraphSpecProto) => void) => {
    setDraft((prev) => {
      if (!prev) return prev
      const next = cloneDraft(prev)
      updater(next)
      setSourceText(serializeDraft(next))
      setSourceParseError(null)
      return next
    })
    setStatusNote(null)
  }, [])

  const handleSourceChange = (raw: string) => {
    setSourceText(raw)
    try {
      const parsedObj = JSON.parse(raw) as JsonValue
      const parsed = WorkflowGraphSpecProto.fromJson(parsedObj, { ignoreUnknownFields: true })
      setDraft(parsed)
      setSourceParseError(null)
    } catch (err) {
      // Retain invalid source edits in the editor without destroying the last valid preview.
      setSourceParseError(err instanceof Error ? err.message : "Invalid JSON source")
    }
  }

  const handleCreateNewDraft = async () => {
    const id = newWorkflowId.trim().toLowerCase().replace(/[^a-z0-9-]+/g, "-")
    if (!id) {
      setErrorBanner("Give the workflow an ID first, such as canary-recovery.")
      return
    }
    setBusyAction("create")
    try {
      const initial = starterDraft(newWorkflowTitle.trim() || id)
      const res = await client.saveWorkflowDraft({
        namespace,
        project,
        workflowId: id,
        expectedRevision: 0,
        draft: initial,
      })
      if (res.workflow) {
        hydrateDetail(res.workflow)
        setNewWorkflowId("")
        setNewWorkflowTitle("")
        setStatusNote(`Draft ${res.workflow.draftRevision} of ${id} is ready.`)
        setCreating(false)
        const listRes = await client.listWorkflowDefinitions({ namespace, project })
        setSummaries(listRes.workflows)
      }
    } catch (err) {
      setErrorBanner(err instanceof Error ? err.message : "Failed to create workflow draft")
    } finally {
      setBusyAction(null)
    }
  }

  const handleSaveDraft = async (expectedRevOverride?: number) => {
    if (!detail || !draft) return
    setBusyAction("save")
    setErrorBanner(null)
    try {
      const res = await client.saveWorkflowDraft({
        namespace,
        project,
        workflowId: detail.workflowId,
        expectedRevision: expectedRevOverride ?? detail.draftRevision,
        draft,
      })
      if (res.conflict && res.workflow) {
        setConflictState({
          serverRevision: res.serverRevision,
          message: res.conflictMessage || `The saved draft is already at ${res.serverRevision}.`,
          serverDetail: res.workflow,
        })
        return
      }
      if (res.workflow) {
        hydrateDetail(res.workflow)
        setStatusNote(
          res.workflow.draftValidation?.valid
            ? `Saved as draft ${res.workflow.draftRevision}. It can be published.`
            : `Saved as draft ${res.workflow.draftRevision}, with ${countOf(res.workflow.draftValidation?.diagnostics.length ?? 0, "thing")} to fix. Draft ${res.workflow.lastValidRevision} is the last that worked.`
        )
        const listRes = await client.listWorkflowDefinitions({ namespace, project })
        setSummaries(listRes.workflows)
      }
    } catch (err) {
      setErrorBanner(err instanceof Error ? err.message : "Failed to save workflow draft")
    } finally {
      setBusyAction(null)
    }
  }

  const handlePublishVersion = async () => {
    if (!detail) return
    setBusyAction("publish")
    setErrorBanner(null)
    try {
      const res = await client.publishWorkflowVersion({
        namespace,
        project,
        workflowId: detail.workflowId,
        expectedRevision: detail.draftRevision,
        releaseNote: `Published from Studio, draft ${detail.draftRevision}`,
      })
      if (res.workflow) {
        hydrateDetail(res.workflow)
        setStatusNote(
          `Version ${res.published?.version ?? "not reported"} is published. Runs that already began keep the version they began with.`
        )
        const listRes = await client.listWorkflowDefinitions({ namespace, project })
        setSummaries(listRes.workflows)
      }
    } catch (err) {
      setErrorBanner(err instanceof Error ? err.message : "Failed to publish workflow version")
    } finally {
      setBusyAction(null)
    }
  }

  const handleProposeDiff = async () => {
    if (!detail || !draft || !aiPrompt.trim()) return
    setBusyAction("propose")
    setErrorBanner(null)
    try {
      const res = await client.proposeWorkflowDiff({
        namespace,
        project,
        workflowId: detail.workflowId,
        prompt: aiPrompt.trim(),
        draftOverride: draft,
      })
      setProposal(res)
      setStatusNote(null)
    } catch (err) {
      setErrorBanner(err instanceof Error ? err.message : "The change could not be drafted")
    } finally {
      setBusyAction(null)
    }
  }

  const handleApplyProposalToDraft = () => {
    if (!proposal?.proposedDraft) return
    const next = cloneDraft(proposal.proposedDraft)
    setDraft(next)
    setSourceText(serializeDraft(next))
    setSourceParseError(null)
    setProposal(null)
    setStatusNote("It is in the draft now, and nowhere else. Save it, test it and publish it yourself.")
  }

  const handleTestWorkflow = async (branchOverride?: Answer) => {
    if (!detail || !draft) return
    const branch = branchOverride ?? testBranch
    setTestBranch(branch)
    setLowerView("test")
    setBusyAction("test")
    setErrorBanner(null)
    try {
      const res = await client.testWorkflowDraft({
        namespace,
        project,
        workflowId: detail.workflowId,
        branchScenario: branch,
        draftOverride: draft,
      })
      setTestPreview(res)
    } catch (err) {
      setErrorBanner(err instanceof Error ? err.message : "Failed to run workflow preview")
    } finally {
      setBusyAction(null)
    }
  }

  const addNodeByKind = (kind: PieceKind) => {
    updateCanonicalDraft((d) => {
      const idx = d.nodes.length + 1
      const id = `${kind.replace("_", "-")}-${idx}`
      const prevId = d.nodes[d.nodes.length - 1]?.id
      const node = new WorkflowNodeSpecProto({
        id,
        title: `${pieceLabel(kind)} ${idx}`,
        kind,
        order: idx,
        dependsOn: prevId && kind !== "trigger" ? [prevId] : [],
        position: new NodePositionProto({ x: 240, y: idx * 110, manual: true }),
      })
      if (kind === "action" || kind === "verify") {
        node.actionRef = new PinnedActionAllowlistEntry({
          actionId: kind === "verify" ? "verify-slo-recovery" : "inspect-release-diff",
          version: 1,
          effectType: "read",
        })
      }
      if (kind === "condition") {
        node.condition = new ConditionNodeConfigProto({
          expression: "evidence.ready == true",
          trueTarget: "",
          falseTarget: "",
          unknownTarget: "",
          unknownLabel: "Needs evidence",
        })
      }
      if (kind === "fan_in") {
        node.fanIn = new FanInNodeConfigProto({
          requiredUpstream: prevId ? [prevId] : [],
          optionalUpstream: [],
          minRequiredEvidence: 1,
        })
      }
      if (kind === "agent") {
        node.agentConfig = new AgentNodeConfigProto({
          goal: "Explain regression and propose safe next step.",
          maxToolCalls: 12,
          maxIterations: 3,
          maxDurationSec: 90,
        })
      }
      d.nodes.push(node)
      setSelectedNodeId(id)
    })
  }

  const reorderNode = (nodeId: string, direction: -1 | 1) => {
    updateCanonicalDraft((d) => {
      const idx = d.nodes.findIndex((n) => n.id === nodeId)
      const target = idx + direction
      if (idx < 0 || target < 0 || target >= d.nodes.length) return
      const [moved] = d.nodes.splice(idx, 1)
      d.nodes.splice(target, 0, moved)
      d.nodes.forEach((n, i) => {
        n.order = i + 1
      })
    })
  }

  const removeNode = (nodeId: string) => {
    updateCanonicalDraft((d) => {
      d.nodes = d.nodes.filter((n) => n.id !== nodeId)
      d.nodes.forEach((n, i) => {
        n.order = i + 1
        n.dependsOn = n.dependsOn.filter((dep) => dep !== nodeId)
        n.optionalDepends = n.optionalDepends.filter((dep) => dep !== nodeId)
      })
      if (selectedNodeId === nodeId) {
        setSelectedNodeId(d.nodes[0]?.id ?? null)
      }
    })
  }

  const nudgeNode = (nodeId: string, dx: number, dy: number) => {
    updateCanonicalDraft((d) => {
      const node = d.nodes.find((n) => n.id === nodeId)
      if (!node) return
      const curX = node.position?.x ?? 220
      const curY = node.position?.y ?? 40
      node.position = new NodePositionProto({
        x: Math.max(16, curX + dx),
        y: Math.max(16, curY + dy),
        manual: true,
      })
    })
  }

  const toggleUpstreamDep = (nodeId: string, upstreamId: string) => {
    updateCanonicalDraft((d) => {
      const node = d.nodes.find((n) => n.id === nodeId)
      if (!node || nodeId === upstreamId) return
      if (node.dependsOn.includes(upstreamId)) {
        node.dependsOn = node.dependsOn.filter((id) => id !== upstreamId)
      } else {
        node.dependsOn = [...node.dependsOn, upstreamId]
      }
    })
  }

  const activeDraft = showLastValidPreview && detail?.lastValidSnapshot ? detail.lastValidSnapshot : draft
  const selectedNode: WorkflowNodeSpecProto | null = useMemo(
    () => activeDraft?.nodes.find((n) => n.id === selectedNodeId) ?? activeDraft?.nodes[0] ?? null,
    [activeDraft, selectedNodeId]
  )

  const diagnostics = useMemo(() => detail?.draftValidation?.diagnostics ?? [], [detail])
  const diagnosticNodeIds = useMemo(
    () => new Set(diagnostics.map((d) => d.nodeId).filter(Boolean)),
    [diagnostics]
  )
  const latestPublished = detail?.publishedVersions[detail.publishedVersions.length - 1] ?? null

  const newWorkflow = (
    <form
      aria-label="New workflow"
      onSubmit={(event) => {
        event.preventDefault()
        void handleCreateNewDraft()
      }}
      className="flex flex-wrap items-end gap-3"
    >
      <Labelled label="ID" className="w-48">
        <input
          type="text"
          value={newWorkflowId}
          onChange={(e) => setNewWorkflowId(e.target.value)}
          placeholder="canary-recovery"
          className={FIELD}
        />
      </Labelled>
      <Labelled label="Name" className="w-56">
        <input
          type="text"
          value={newWorkflowTitle}
          onChange={(e) => setNewWorkflowTitle(e.target.value)}
          placeholder="Canary recovery"
          className={FIELD}
        />
      </Labelled>
      <ConsoleButton type="submit" disabled={busyAction !== null}>
        {busyAction === "create" ? "Starting" : "Start a draft"}
      </ConsoleButton>
    </form>
  )

  if (!detail || !draft) {
    const failedToRead = Boolean(errorBanner) && summaries.length === 0 && busyAction === null
    return (
      <>
        <PageHead title="Studio" line={false} />
        {loading ? (
          <LineState kind="loading" title="Reading the workflows" className="mt-6" />
        ) : (
          <LineState
            kind={failedToRead ? "error" : "empty"}
            title={failedToRead ? "The workflows did not load." : "No workflow here yet"}
            className="mt-6"
            action={
              <>
                {failedToRead ? (
                  <ConsoleButton onClick={() => void loadInitial()}>Try again</ConsoleButton>
                ) : null}
                {newWorkflow}
              </>
            }
          >
            {failedToRead ? (
              errorBanner
            ) : (
              <>
                Nothing is drawn in{" "}
                <span className="font-mono text-note">
                  {namespace}/{project}
                </span>
                . A new draft begins with a start and one action.
                {errorBanner ? ` ${errorBanner}` : ""}
              </>
            )}
          </LineState>
        )}
      </>
    )
  }

  const valid = Boolean(detail.draftValidation?.valid) && !sourceParseError
  const say = [
    `${countOf(draft.nodes.length, "piece")}, draft ${detail.draftRevision}`,
    detail.basedOnVersion > 0 ? ` on top of version ${detail.basedOnVersion}. ` : ", never published. ",
    sourceParseError
      ? "The source does not read as a workflow."
      : valid
        ? "It can be published."
        : `${countOf(diagnostics.length, "thing")} to fix before you publish.`,
  ].join("")

  return (
    <div>
      <PageHead
        title={draft.title || detail.workflowId}
        say={say}
        line={false}
        actions={
          <>
            {latestPublished ? (
              <Link
                href={`/dashboard/pipelines/runs/?workflow=${encodeURIComponent(detail.workflowId)}&version=${latestPublished.version}`}
                className={consoleButtonClass("quiet")}
              >
                Run version {latestPublished.version}
              </Link>
            ) : null}
            <ConsoleButton
              disabled={busyAction !== null || Boolean(sourceParseError)}
              onClick={() => void handleTestWorkflow()}
            >
              {busyAction === "test" ? "Testing" : "Test it"}
            </ConsoleButton>
            <ConsoleButton
              disabled={busyAction !== null || Boolean(sourceParseError)}
              onClick={() => void handleSaveDraft()}
            >
              {busyAction === "save" ? "Saving" : "Save draft"}
            </ConsoleButton>
            <ConsoleButton
              tone="primary"
              disabled={busyAction !== null || !valid}
              onClick={() => void handlePublishVersion()}
            >
              {busyAction === "publish" ? "Publishing" : "Publish"}
            </ConsoleButton>
          </>
        }
      />

      {errorBanner ? (
        <Notice tone="fail" className="pt-3">
          {errorBanner}
        </Notice>
      ) : null}
      {statusNote ? (
        <Notice tone="good" className="pt-3 font-medium">
          {statusNote}
        </Notice>
      ) : null}
      {conflictState ? (
        <Notice tone="warn" role="alert" className="pt-3">
          <p className="font-semibold">
            Somebody saved draft {conflictState.serverRevision} while you were working.
          </p>
          <p>{conflictState.message}</p>
          <div className="flex flex-wrap gap-2.5 pt-2.5">
            <ConsoleButton
              onClick={() => {
                hydrateDetail(conflictState.serverDetail)
                setStatusNote(`This is draft ${conflictState.serverRevision}, as it was saved.`)
              }}
            >
              Take theirs
            </ConsoleButton>
            <ConsoleButton onClick={() => void handleSaveDraft(conflictState.serverRevision)}>
              Save mine on top of {conflictState.serverRevision}
            </ConsoleButton>
          </div>
        </Notice>
      ) : null}

      <div className="mt-4 grid items-start gap-x-8 gap-y-8 xl:grid-cols-[minmax(0,1fr)_288px]">
        <div className="min-w-0">
          <div className="flex flex-wrap items-center gap-2.5 pb-3">
            <select
              aria-label="Workflow"
              value={selectedWorkflowId}
              onChange={(e) => void loadWorkflow(e.target.value)}
              className={cn(FIELD, "w-auto max-w-full")}
            >
              {summaries.map((wf) => (
                <option key={wf.workflowId} value={wf.workflowId}>
                  {wf.title || wf.workflowId}, draft {wf.draftRevision}
                  {wf.latestPublishedVersion > 0 ? `, version ${wf.latestPublishedVersion}` : ""}
                </option>
              ))}
            </select>
            <ConsoleButton
              tone="quiet"
              aria-expanded={creating}
              onClick={() => setCreating((open) => !open)}
            >
              New workflow
            </ConsoleButton>
            <Seg
              label="Show the workflow as"
              options={[
                { value: "canvas", label: "Board" },
                { value: "outline", label: "List" },
                { value: "source", label: "Source" },
              ]}
              value={viewMode}
              onValueChange={setViewMode}
              className="ml-auto"
            />
          </div>
          {creating ? <div className="pb-4">{newWorkflow}</div> : null}

          {!valid && detail.lastValidSnapshot ? (
            <Notice tone="warn" className="flex flex-wrap items-center gap-x-4 gap-y-2 pb-3">
              <span>
                Your edits are kept as they are. Draft {detail.lastValidRevision} is the last that
                worked.
              </span>
              <ConsoleButton onClick={() => setShowLastValidPreview((v) => !v)}>
                {showLastValidPreview ? "Back to mine" : `Look at draft ${detail.lastValidRevision}`}
              </ConsoleButton>
            </Notice>
          ) : null}

          {viewMode === "canvas" && activeDraft ? (
            <WorkflowStudioCanvas
              draft={activeDraft}
              selectedNodeId={selectedNode?.id ?? null}
              diagnosticNodeIds={diagnosticNodeIds}
              onSelectNode={setSelectedNodeId}
              onNudgeNode={nudgeNode}
            />
          ) : null}
          {viewMode === "outline" && activeDraft ? (
            <PieceList
              draft={activeDraft}
              selectedId={selectedNode?.id ?? null}
              wrongIds={diagnosticNodeIds}
              readOnly={showLastValidPreview}
              onSelect={setSelectedNodeId}
              onReorder={reorderNode}
              onRemove={removeNode}
            />
          ) : null}
          {viewMode === "source" ? (
            <Labelled label="The draft as JSON">
              <textarea
                data-testid="workflow-studio-source"
                rows={22}
                spellCheck={false}
                readOnly={showLastValidPreview}
                value={showLastValidPreview && activeDraft ? serializeDraft(activeDraft) : sourceText}
                onChange={(e) => handleSourceChange(e.target.value)}
                className="w-full rounded-[4px] border border-input bg-inset p-3.5 font-mono text-note leading-5 font-normal text-foreground"
              />
              {sourceParseError ? (
                <span role="alert" className="text-status-failed-text">
                  This does not read as a workflow yet, and it stays as you typed it:{" "}
                  {sourceParseError}
                </span>
              ) : null}
            </Labelled>
          ) : null}
          {!showLastValidPreview && viewMode !== "source" ? <PiecePalette onAdd={addNodeByKind} /> : null}

          <div className="mt-6 grid items-start gap-x-9 gap-y-8 lg:grid-cols-2">
            <ChangeByWords
              prompt={aiPrompt}
              onPrompt={setAiPrompt}
              busy={busyAction === "propose"}
              disabled={busyAction !== null || Boolean(sourceParseError)}
              proposal={proposal}
              onPropose={() => void handleProposeDiff()}
              onApply={handleApplyProposalToDraft}
              onDiscard={() => setProposal(null)}
            />
            <ChecksTestVersions
              view={lowerView}
              onView={setLowerView}
              detail={detail}
              testPreview={testPreview}
              testBranch={testBranch}
              onTest={(branch) => void handleTestWorkflow(branch)}
              onSelect={setSelectedNodeId}
            />
          </div>
        </div>

        <aside
          aria-label="The piece you picked"
          data-testid="workflow-node-inspector"
          className="min-w-0 border-t-2 border-line pt-3"
        >
          {selectedNode ? (
            <WorkflowPieceInspector
              node={selectedNode}
              draft={draft}
              readOnly={showLastValidPreview}
              onEdit={(change) =>
                updateCanonicalDraft((d) => {
                  const node = d.nodes.find((item) => item.id === selectedNode.id)
                  if (node) change(node)
                })
              }
              onToggleUpstream={(upstreamId) => toggleUpstreamDep(selectedNode.id, upstreamId)}
              onNudge={(dx, dy) => nudgeNode(selectedNode.id, dx, dy)}
              onRemove={() => removeNode(selectedNode.id)}
            />
          ) : (
            <p className="text-(--text-secondary)">Pick a piece to see what it does.</p>
          )}
          <p className="mt-5 border-t border-rule pt-3 text-note text-muted-foreground">
            {draftBoundaryNote} {authoredEdgeNote}
          </p>
        </aside>
      </div>
    </div>
  )
}

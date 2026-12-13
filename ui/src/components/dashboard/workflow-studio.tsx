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
  NodeInputBindingProto,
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
import { Blueprint, BoardHeader } from "@/components/ui/blueprint"
import { ConsoleButton } from "@/components/ui/console-button"
import { StatusPill } from "@/components/ui/status-chip"
import { WorkflowStudioCanvas } from "./workflow-studio-canvas"

type StudioViewMode = "canvas" | "outline" | "source"

const NODE_KINDS = ["trigger", "action", "agent", "condition", "wait", "fan_in", "verify"] as const
const FIELD_TYPES = ["string", "integer", "number", "boolean", "resource_ref", "object", "array", "duration"] as const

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
    description: "Canonical workflow draft edited across Canvas, Outline, and Source views.",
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
    "Draft changes do not affect running executions. Published workflow versions are immutable and pinned when a run starts."
  )
  const [authoredEdgeNote, setAuthoredEdgeNote] = useState(
    "Authored workflow execution dependencies are distinct from observed service-dependency telemetry."
  )

  const [newWorkflowId, setNewWorkflowId] = useState("")
  const [newWorkflowTitle, setNewWorkflowTitle] = useState("")
  const [aiPrompt, setAiPrompt] = useState("")
  const [proposal, setProposal] = useState<ProposeWorkflowDiffResponse | null>(null)
  const [testPreview, setTestPreview] = useState<TestWorkflowDraftResponse | null>(null)
  const [testBranch, setTestBranch] = useState<"true" | "false" | "unknown">("true")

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
    async (workflowId: string) => {
      try {
        const res = await client.getWorkflowDefinition({ namespace, project, workflowId })
        if (res.draftBoundaryNote) setDraftBoundaryNote(res.draftBoundaryNote)
        if (res.authoredEdgeNote) setAuthoredEdgeNote(res.authoredEdgeNote)
        if (res.workflow) {
          hydrateDetail(res.workflow)
        }
        setErrorBanner(null)
      } catch (err) {
        setErrorBanner(err instanceof Error ? err.message : "Failed to load workflow definition")
      }
    },
    [client, hydrateDetail, namespace, project]
  )

  useEffect(() => {
    let cancelled = false
    async function loadInitial() {
      try {
        const res = await client.listWorkflowDefinitions({ namespace, project })
        if (cancelled) return
        setSummaries(res.workflows)
        if (res.draftBoundaryNote) setDraftBoundaryNote(res.draftBoundaryNote)
        if (res.authoredEdgeNote) setAuthoredEdgeNote(res.authoredEdgeNote)
        setErrorBanner(null)
        if (res.workflows.length > 0) {
          const targetId = res.workflows[0].workflowId
          const detailRes = await client.getWorkflowDefinition({ namespace, project, workflowId: targetId })
          if (cancelled) return
          if (detailRes.draftBoundaryNote) setDraftBoundaryNote(detailRes.draftBoundaryNote)
          if (detailRes.authoredEdgeNote) setAuthoredEdgeNote(detailRes.authoredEdgeNote)
          if (detailRes.workflow) {
            hydrateDetail(detailRes.workflow)
          }
        } else {
          setDetail(null)
          setDraft(null)
        }
      } catch (err) {
        if (!cancelled) {
          setErrorBanner(err instanceof Error ? err.message : "Failed to list workflow definitions")
        }
      } finally {
        if (!cancelled) setLoading(false)
      }
    }
    void loadInitial()
    return () => {
      cancelled = true
    }
  }, [client, hydrateDetail, namespace, project])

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
      setErrorBanner("Provide a workflow ID (e.g. canary-recovery) before creating a draft.")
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
        setStatusNote(`Created draft r${res.workflow.draftRevision} for ${id}.`)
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
          message: res.conflictMessage || `Draft conflict: server is at revision ${res.serverRevision}.`,
          serverDetail: res.workflow,
        })
        return
      }
      if (res.workflow) {
        hydrateDetail(res.workflow)
        setStatusNote(
          res.workflow.draftValidation?.valid
            ? `Saved draft r${res.workflow.draftRevision} (valid for publication).`
            : `Saved draft r${res.workflow.draftRevision} with ${res.workflow.draftValidation?.diagnostics.length ?? 0} diagnostic(s); last valid preview retained at r${res.workflow.lastValidRevision}.`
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
        releaseNote: `Published from Workflow Studio draft r${detail.draftRevision}`,
      })
      if (res.workflow) {
        hydrateDetail(res.workflow)
        setStatusNote(
          `Published immutable v${res.published?.version ?? 0} (${res.published?.digest.slice(0, 18) ?? ""}) — running executions remain pinned to their starting version.`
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
      setErrorBanner(err instanceof Error ? err.message : "Failed to generate AI graph proposal")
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
    setStatusNote("Applied AI diff to working draft only. Save draft, Test, Publish, and Run remain separate actions.")
  }

  const handleTestWorkflow = async (branchOverride?: "true" | "false" | "unknown") => {
    if (!detail || !draft) return
    const branch = branchOverride ?? testBranch
    setTestBranch(branch)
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

  const addNodeByKind = (kind: (typeof NODE_KINDS)[number]) => {
    updateCanonicalDraft((d) => {
      const idx = d.nodes.length + 1
      const id = `${kind.replace("_", "-")}-${idx}`
      const prevId = d.nodes[d.nodes.length - 1]?.id
      const node = new WorkflowNodeSpecProto({
        id,
        title: `${kind.replace("_", " ")} ${idx}`,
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

  if (loading && !detail) {
    return (
      <Blueprint>
        <div className="p-6 font-mono text-meta text-neutral-600">Loading workflow definitions…</div>
      </Blueprint>
    )
  }

  return (
    <div className="space-y-4">
      {errorBanner ? (
        <div role="alert" className="border border-rose-300 bg-rose-50 px-4 py-2.5 text-sm text-rose-900">
          {errorBanner}
        </div>
      ) : null}

      {statusNote ? (
        <div role="status" className="border border-emerald-300 bg-emerald-50 px-4 py-2.5 text-sm text-emerald-900">
          {statusNote}
        </div>
      ) : null}

      {conflictState ? (
        <div role="alert" className="border border-amber-400 bg-amber-50 px-4 py-3 text-sm text-amber-950">
          <p className="font-semibold">Draft revision conflict (server is at r{conflictState.serverRevision})</p>
          <p className="mt-1 text-xs">{conflictState.message}</p>
          <div className="mt-2.5 flex flex-wrap gap-2">
            <ConsoleButton
              tone="secondary"
              onClick={() => {
                hydrateDetail(conflictState.serverDetail)
                setStatusNote(`Reloaded server draft r${conflictState.serverRevision}.`)
              }}
            >
              Reload server draft
            </ConsoleButton>
            <ConsoleButton
              tone="primary"
              onClick={() => void handleSaveDraft(conflictState.serverRevision)}
            >
              Rebase &amp; retry save on r{conflictState.serverRevision}
            </ConsoleButton>
          </div>
        </div>
      ) : null}

      {/* Top workflow selector + create bar */}
      <Blueprint>
        <BoardHeader
          index="STUDIO"
          title={detail ? detail.draft?.title || detail.workflowId : "Create or select a workflow definition"}
          meta={
            detail ? (
              <div className="flex flex-wrap items-center gap-2">
                <span className="font-mono text-meta text-neutral-700">
                  Draft r{detail.draftRevision}
                  {detail.basedOnVersion > 0 ? ` · based on v${detail.basedOnVersion}` : " · unpublished"}
                </span>
                <StatusPill
                  tone={detail.draftValidation?.valid && !sourceParseError ? "healthy" : "degraded"}
                  label={
                    sourceParseError
                      ? "Source parse error"
                      : detail.draftValidation?.valid
                        ? "Valid for publish"
                        : `${diagnostics.length} validation issue(s)`
                  }
                />
              </div>
            ) : undefined
          }
          actions={
            detail ? (
              <div className="flex flex-wrap items-center gap-2">
                <ConsoleButton
                  tone="secondary"
                  disabled={busyAction !== null || Boolean(sourceParseError)}
                  onClick={() => void handleSaveDraft()}
                >
                  {busyAction === "save" ? "Saving…" : "Save draft"}
                </ConsoleButton>
                <ConsoleButton
                  tone="secondary"
                  disabled={busyAction !== null || Boolean(sourceParseError)}
                  onClick={() => void handleTestWorkflow()}
                >
                  {busyAction === "test" ? "Testing…" : "Test workflow"}
                </ConsoleButton>
                <ConsoleButton
                  tone="primary"
                  disabled={busyAction !== null || !detail.draftValidation?.valid || Boolean(sourceParseError)}
                  onClick={() => void handlePublishVersion()}
                >
                  {busyAction === "publish" ? "Publishing…" : "Publish version"}
                </ConsoleButton>
                {latestPublished ? (
                  <Link
                    href={`/dashboard/pipelines/runs/?workflow=${encodeURIComponent(detail.workflowId)}&version=${latestPublished.version}`}
                    className="inline-flex items-center border border-rule-strong bg-card px-3 py-1.5 font-mono text-meta font-semibold text-foreground hover:bg-inset"
                  >
                    Run v{latestPublished.version}
                  </Link>
                ) : null}
              </div>
            ) : undefined
          }
        />

        <div className="border-t border-rule bg-inset/40 px-4 py-3">
          <div className="flex flex-wrap items-end justify-between gap-3">
            {summaries.length > 0 ? (
              <label className="flex min-w-[200px] flex-col gap-1">
                <span className="font-mono text-kicker tracking-[0.08em] text-neutral-600 uppercase">Workflow definition</span>
                <select
                  aria-label="Select workflow definition"
                  value={selectedWorkflowId}
                  onChange={(e) => void loadWorkflow(e.target.value)}
                  className="border border-rule-strong bg-card px-2.5 py-1.5 font-mono text-meta text-foreground"
                >
                  {summaries.map((wf) => (
                    <option key={wf.workflowId} value={wf.workflowId}>
                      {wf.title || wf.workflowId} (r{wf.draftRevision} · v{wf.latestPublishedVersion})
                    </option>
                  ))}
                </select>
              </label>
            ) : (
              <p className="text-sm text-neutral-700">
                No persisted workflow definitions in <span className="font-mono">{namespace}/{project}</span> yet.
              </p>
            )}

            <div className="flex flex-wrap items-end gap-2">
              <label className="flex flex-col gap-1">
                <span className="font-mono text-kicker tracking-[0.08em] text-neutral-600 uppercase">New workflow ID</span>
                <input
                  type="text"
                  value={newWorkflowId}
                  onChange={(e) => setNewWorkflowId(e.target.value)}
                  placeholder="canary-recovery"
                  className="w-40 border border-rule-strong bg-card px-2.5 py-1.5 font-mono text-meta text-foreground"
                />
              </label>
              <label className="flex flex-col gap-1">
                <span className="font-mono text-kicker tracking-[0.08em] text-neutral-600 uppercase">Title</span>
                <input
                  type="text"
                  value={newWorkflowTitle}
                  onChange={(e) => setNewWorkflowTitle(e.target.value)}
                  placeholder="Canary recovery"
                  className="w-44 border border-rule-strong bg-card px-2.5 py-1.5 text-sm text-foreground"
                />
              </label>
              <ConsoleButton tone="secondary" disabled={busyAction !== null} onClick={() => void handleCreateNewDraft()}>
                New draft
              </ConsoleButton>
            </div>
          </div>
        </div>
      </Blueprint>

      {detail && draft ? (
        <>
          {/* AI Authoring Diff Proposal Bar */}
          <Blueprint>
            <div className="px-4 py-3">
              <div className="flex flex-wrap items-center gap-2">
                <label htmlFor="wf-ai-prompt" className="sr-only">
                  Describe a workflow or propose a change
                </label>
                <input
                  id="wf-ai-prompt"
                  type="text"
                  value={aiPrompt}
                  onChange={(e) => setAiPrompt(e.target.value)}
                  placeholder="Describe a workflow or propose a change (e.g. Add missing evidence branch and approval gate)"
                  className="min-w-[220px] flex-1 border border-rule-strong bg-card px-3 py-1.5 text-sm text-foreground"
                />
                <ConsoleButton
                  tone="secondary"
                  disabled={busyAction !== null || !aiPrompt.trim() || Boolean(sourceParseError)}
                  onClick={() => void handleProposeDiff()}
                >
                  {busyAction === "propose" ? "Proposing…" : "Draft with AI"}
                </ConsoleButton>
              </div>
              <p className="mt-1.5 font-mono text-[11px] text-neutral-600">
                AI proposals inspect nodes, typed bindings, effect scope, and branches before Apply. Apply edits the draft only; Test, Publish, and Run are separate actions.
              </p>

              {proposal ? (
                <div data-testid="workflow-ai-proposal" className="mt-3 border border-indigo-200 bg-indigo-50/50 p-3">
                  <div className="flex flex-wrap items-center justify-between gap-2">
                    <div>
                      <p className="font-mono text-kicker font-semibold tracking-[0.08em] text-indigo-900 uppercase">
                        AI Graph Diff · {proposal.proposalId} (base r{proposal.baseDraftRevision})
                      </p>
                      <p className="text-sm text-foreground">{proposal.summary}</p>
                    </div>
                    <div className="flex flex-wrap gap-2">
                      <ConsoleButton tone="primary" onClick={handleApplyProposalToDraft}>
                        Apply to draft
                      </ConsoleButton>
                      <ConsoleButton tone="secondary" onClick={() => setProposal(null)}>
                        Discard
                      </ConsoleButton>
                    </div>
                  </div>
                  <p className="mt-1.5 text-xs text-indigo-900">{proposal.boundaryNotice}</p>
                  <ul className="mt-2.5 divide-y divide-indigo-200/70 border border-indigo-200 bg-card">
                    {proposal.changes.map((ch, idx) => (
                      <li key={`${ch.targetId}-${idx}`} className="flex flex-wrap items-start justify-between gap-2 px-3 py-2 text-xs">
                        <div className="min-w-0 flex-1">
                          <span className="mr-2 inline-block border border-rule bg-inset px-1.5 py-0.5 font-mono text-[10px] uppercase">
                            {ch.category}/{ch.operation}
                          </span>
                          <span className="font-mono font-semibold">{ch.targetId}</span>
                          <p className="mt-0.5 text-neutral-700">{ch.summary}</p>
                          {ch.detail ? <p className="text-neutral-500">{ch.detail}</p> : null}
                        </div>
                        {ch.riskLevel ? (
                          <span className="font-mono text-[10px] tracking-[0.06em] text-neutral-600 uppercase">
                            risk:{ch.riskLevel}
                          </span>
                        ) : null}
                      </li>
                    ))}
                  </ul>
                </div>
              ) : null}
            </div>
          </Blueprint>

          {/* Stubbed Test Preview Drawer */}
          {testPreview ? (
            <Blueprint>
              <div data-testid="workflow-test-preview" className="px-4 py-3">
                <div className="flex flex-wrap items-center justify-between gap-2">
                  <div>
                    <p className="font-mono text-kicker font-semibold tracking-[0.08em] text-amber-800 uppercase">
                      {testPreview.safetyNotice}
                    </p>
                    <p className="mt-0.5 text-sm text-foreground">
                      Simulated draft r{testPreview.draftRevision} under branch{" "}
                      <span className="font-mono font-semibold">{testPreview.branchScenario}</span> · production calls blocked:{" "}
                      <span className="font-mono font-semibold">{String(testPreview.productionBlocked)}</span>
                    </p>
                  </div>
                  <div className="flex flex-wrap items-center gap-1.5">
                    {(["true", "false", "unknown"] as const).map((b) => (
                      <ConsoleButton
                        key={b}
                        tone={testBranch === b ? "primary" : "secondary"}
                        onClick={() => void handleTestWorkflow(b)}
                      >
                        Branch: {b}
                      </ConsoleButton>
                    ))}
                    <ConsoleButton tone="secondary" onClick={() => setTestPreview(null)}>
                      Close
                    </ConsoleButton>
                  </div>
                </div>
                <ul className="mt-2.5 divide-y divide-rule border border-rule">
                  {testPreview.steps.map((s) => (
                    <li key={s.nodeId} className="flex flex-wrap items-center justify-between gap-2 px-3 py-1.5 text-xs">
                      <span className="font-mono font-semibold">
                        {s.nodeId} <span className="font-normal text-neutral-500">[{s.kind}]</span>
                      </span>
                      <span className="text-neutral-700">{s.summary}</span>
                      <StatusPill
                        tone={s.status === "stubbed_ok" ? "healthy" : s.status === "skipped_branch" ? "pending" : "degraded"}
                        label={s.effectStubbed ? `${s.status} (effect stubbed)` : s.status}
                      />
                    </li>
                  ))}
                </ul>
              </div>
            </Blueprint>
          ) : null}

          {/* Last Valid Preview Banner whenever draft has validation issues */}
          {(!detail.draftValidation?.valid || sourceParseError) && detail.lastValidSnapshot ? (
            <div className="flex flex-wrap items-center justify-between gap-2 border border-amber-300 bg-amber-50 px-4 py-2 text-xs text-amber-950">
              <span>
                Working draft retains invalid edits ({sourceParseError ? "JSON parse error" : `${diagnostics.length} diagnostic(s)`}). Last valid preview preserved at{" "}
                <span className="font-mono font-semibold">r{detail.lastValidRevision}</span>.
              </span>
              <ConsoleButton tone="secondary" onClick={() => setShowLastValidPreview((v) => !v)}>
                {showLastValidPreview ? "Return to working draft" : `Inspect last valid preview (r${detail.lastValidRevision})`}
              </ConsoleButton>
            </div>
          ) : null}

          {/* Main 2-column Studio workspace (stacks cleanly at 390px) */}
          <div className="grid grid-cols-1 gap-4 lg:grid-cols-12">
            {/* Left: Canvas / Outline / Source synchronized over ONE canonical draft */}
            <div className="min-w-0 space-y-3 lg:col-span-8">
              <Blueprint>
                <div className="flex flex-wrap items-center justify-between gap-2 border-b border-rule px-4 py-2.5">
                  <div role="tablist" aria-label="Workflow editor views" className="flex flex-wrap gap-1">
                    {(["canvas", "outline", "source"] as const).map((mode) => (
                      <button
                        key={mode}
                        type="button"
                        role="tab"
                        aria-selected={viewMode === mode}
                        onClick={() => setViewMode(mode)}
                        className={`border px-3 py-1 font-mono text-meta uppercase ${
                          viewMode === mode
                            ? "border-primary bg-primary/10 font-semibold text-foreground"
                            : "border-rule bg-card text-neutral-600 hover:text-foreground"
                        }`}
                      >
                        {mode}
                      </button>
                    ))}
                  </div>

                  {/* Non-drag keyboard-accessible add node palette */}
                  {!showLastValidPreview ? (
                    <div className="flex flex-wrap items-center gap-1">
                      <span className="mr-1 font-mono text-[11px] text-neutral-600 uppercase">Add:</span>
                      {NODE_KINDS.map((k) => (
                        <button
                          key={k}
                          type="button"
                          onClick={() => addNodeByKind(k)}
                          className="border border-rule bg-card px-2 py-0.5 font-mono text-[11px] text-neutral-700 hover:border-rule-strong hover:text-foreground"
                        >
                          +{k.replace("_", "-")}
                        </button>
                      ))}
                    </div>
                  ) : null}
                </div>

                <div className="p-4">
                  {viewMode === "canvas" && activeDraft ? (
                    <div className="space-y-2">
                      <WorkflowStudioCanvas
                        draft={activeDraft}
                        selectedNodeId={selectedNode?.id ?? null}
                        diagnosticNodeIds={diagnosticNodeIds}
                        onSelectNode={(id) => setSelectedNodeId(id)}
                        onNudgeNode={nudgeNode}
                      />
                      <div className="flex flex-wrap items-center justify-between gap-2 font-mono text-[11px] text-neutral-600">
                        <span>Persisted coordinates locked · elapsed-time refresh never reruns graph layout.</span>
                        <span>Select a node and press Arrow keys to reposition.</span>
                      </div>
                    </div>
                  ) : null}

                  {viewMode === "outline" && activeDraft ? (
                    <ol data-testid="workflow-studio-outline" className="divide-y divide-rule border border-rule">
                      {activeDraft.nodes.map((node, index) => {
                        const isSelected = selectedNode?.id === node.id
                        const hasErr = diagnosticNodeIds.has(node.id)
                        return (
                          <li
                            key={node.id}
                            className={`flex flex-col gap-2 px-3 py-2.5 sm:flex-row sm:items-center sm:justify-between ${
                              isSelected ? "bg-primary/5" : "bg-card"
                            }`}
                          >
                            <div className="min-w-0 flex-1">
                              <div className="flex flex-wrap items-center gap-2">
                                <span className="font-mono text-xs text-neutral-500">#{index + 1}</span>
                                <span className="border border-rule bg-inset px-1.5 py-0.5 font-mono text-[10px] uppercase">
                                  {node.kind}
                                </span>
                                <button
                                  type="button"
                                  onClick={() => setSelectedNodeId(node.id)}
                                  className="text-left text-sm font-semibold text-foreground underline-offset-2 hover:underline"
                                >
                                  {node.title || node.id}
                                </button>
                                {hasErr ? <StatusPill tone="degraded" label="Diagnostic" /> : null}
                              </div>
                              <p className="mt-1 break-words font-mono text-[11px] text-neutral-600">
                                id={node.id}
                                {node.actionRef ? ` · ${node.actionRef.actionId}@v${node.actionRef.version}` : ""}
                                {node.dependsOn.length > 0 ? ` · after: ${node.dependsOn.join(", ")}` : ""}
                                {node.condition
                                  ? ` · true→${node.condition.trueTarget || "?"} | false→${node.condition.falseTarget || "?"} | unknown→${node.condition.unknownTarget || "?"}`
                                  : ""}
                              </p>
                            </div>
                            {!showLastValidPreview ? (
                              <div className="flex flex-wrap items-center gap-1">
                                <button
                                  type="button"
                                  aria-label={`Move ${node.id} up`}
                                  disabled={index === 0}
                                  onClick={() => reorderNode(node.id, -1)}
                                  className="border border-rule px-2 py-1 font-mono text-[11px] disabled:opacity-40"
                                >
                                  Up
                                </button>
                                <button
                                  type="button"
                                  aria-label={`Move ${node.id} down`}
                                  disabled={index === activeDraft.nodes.length - 1}
                                  onClick={() => reorderNode(node.id, 1)}
                                  className="border border-rule px-2 py-1 font-mono text-[11px] disabled:opacity-40"
                                >
                                  Down
                                </button>
                                <button
                                  type="button"
                                  onClick={() => setSelectedNodeId(node.id)}
                                  className="border border-rule px-2 py-1 font-mono text-[11px]"
                                >
                                  Inspect
                                </button>
                                <button
                                  type="button"
                                  aria-label={`Remove ${node.id}`}
                                  onClick={() => removeNode(node.id)}
                                  className="border border-rose-200 px-2 py-1 font-mono text-[11px] text-rose-700"
                                >
                                  Remove
                                </button>
                              </div>
                            ) : null}
                          </li>
                        )
                      })}
                    </ol>
                  ) : null}

                  {viewMode === "source" ? (
                    <div className="space-y-2">
                      <label htmlFor="workflow-source-editor" className="block font-mono text-kicker text-neutral-600 uppercase">
                        Canonical workflow JSON source (edits same draft as Canvas and Outline)
                      </label>
                      <textarea
                        id="workflow-source-editor"
                        data-testid="workflow-studio-source"
                        rows={18}
                        readOnly={showLastValidPreview}
                        value={showLastValidPreview && activeDraft ? serializeDraft(activeDraft) : sourceText}
                        onChange={(e) => handleSourceChange(e.target.value)}
                        className="w-full border border-rule-strong bg-card p-3 font-mono text-xs text-foreground"
                      />
                      {sourceParseError ? (
                        <p role="alert" className="font-mono text-xs text-rose-700">
                          Parse error (retained in editor): {sourceParseError}
                        </p>
                      ) : null}
                    </div>
                  ) : null}
                </div>
              </Blueprint>

              {/* Validation diagnostics + immutable published versions */}
              <Blueprint>
                <div className="grid grid-cols-1 divide-y divide-rule md:grid-cols-2 md:divide-x md:divide-y-0">
                  <div className="p-4">
                    <h2 className="font-mono text-kicker font-semibold tracking-[0.08em] text-neutral-600 uppercase">
                      Validation diagnostics ({diagnostics.length})
                    </h2>
                    {diagnostics.length === 0 ? (
                      <p className="mt-2 text-xs text-emerald-800">
                        All checks passed: node identity, pinned action versions, dependencies, cycles, typed bindings, three-valued branch coverage, and required fan-in evidence.
                      </p>
                    ) : (
                      <ul className="mt-2 space-y-1.5">
                        {diagnostics.map((d, idx) => (
                          <li key={`${d.code}-${idx}`} className="border border-amber-200 bg-amber-50/60 px-2.5 py-1.5 text-xs">
                            <span className="font-mono font-semibold text-amber-900">[{d.code}]</span>{" "}
                            {d.nodeId ? (
                              <button
                                type="button"
                                onClick={() => setSelectedNodeId(d.nodeId)}
                                className="font-mono underline"
                              >
                                {d.nodeId}
                              </button>
                            ) : null}
                            <p className="mt-0.5 text-neutral-800">{d.message}</p>
                          </li>
                        ))}
                      </ul>
                    )}
                  </div>

                  <div className="p-4">
                    <h2 className="font-mono text-kicker font-semibold tracking-[0.08em] text-neutral-600 uppercase">
                      Immutable published versions ({detail.publishedVersions.length})
                    </h2>
                    {detail.publishedVersions.length === 0 ? (
                      <p className="mt-2 text-xs text-neutral-600">
                        No immutable version published yet. Fix diagnostics and click Publish version.
                      </p>
                    ) : (
                      <ul className="mt-2 space-y-1.5">
                        {detail.publishedVersions.map((v) => (
                          <li key={v.version} className="border border-rule bg-inset/40 px-2.5 py-1.5 font-mono text-xs">
                            <div className="flex items-center justify-between gap-2">
                              <span className="font-semibold text-foreground">v{v.version}</span>
                              <span className="truncate text-[11px] text-neutral-600">{v.digest.slice(0, 22)}</span>
                            </div>
                            {v.releaseNote ? <p className="mt-0.5 font-sans text-neutral-700">{v.releaseNote}</p> : null}
                          </li>
                        ))}
                      </ul>
                    )}
                  </div>
                </div>
              </Blueprint>
            </div>

            {/* Right (or reachable inline below on 390px): Node Inspector */}
            <div className="min-w-0 lg:col-span-4">
              <Blueprint>
                <div data-testid="workflow-node-inspector" className="p-4">
                  <h2 className="font-mono text-kicker font-semibold tracking-[0.08em] text-neutral-600 uppercase">
                    Node inspector
                  </h2>
                  {selectedNode ? (
                    <div className="mt-3 space-y-3 text-xs">
                      <div>
                        <p className="font-mono text-sm font-semibold text-foreground">{selectedNode.title || selectedNode.id}</p>
                        <p className="font-mono text-[11px] text-neutral-600">
                          id={selectedNode.id} · kind={selectedNode.kind} · order #{selectedNode.order}
                        </p>
                      </div>

                      <label className="block space-y-1">
                        <span className="font-mono text-[11px] text-neutral-600 uppercase">Title</span>
                        <input
                          type="text"
                          disabled={showLastValidPreview}
                          value={selectedNode.title}
                          onChange={(e) =>
                            updateCanonicalDraft((d) => {
                              const n = d.nodes.find((item) => item.id === selectedNode.id)
                              if (n) n.title = e.target.value
                            })
                          }
                          className="w-full border border-rule-strong bg-card px-2 py-1 text-xs"
                        />
                      </label>

                      {selectedNode.kind === "action" || selectedNode.kind === "verify" ? (
                        <div className="space-y-2 border border-rule bg-inset/40 p-2.5">
                          <p className="font-mono text-[10px] font-semibold text-neutral-600 uppercase">Pinned action (#263)</p>
                          <div className="grid grid-cols-3 gap-1.5">
                            <input
                              aria-label="Pinned action ID"
                              type="text"
                              disabled={showLastValidPreview}
                              value={selectedNode.actionRef?.actionId ?? ""}
                              onChange={(e) =>
                                updateCanonicalDraft((d) => {
                                  const n = d.nodes.find((item) => item.id === selectedNode.id)
                                  if (!n) return
                                  n.actionRef = new PinnedActionAllowlistEntry({
                                    ...n.actionRef,
                                    actionId: e.target.value,
                                  })
                                })
                              }
                              className="col-span-2 border border-rule-strong bg-card px-2 py-1 font-mono text-[11px]"
                              placeholder="action-id"
                            />
                            <input
                              aria-label="Pinned action version"
                              type="number"
                              min={1}
                              disabled={showLastValidPreview}
                              value={selectedNode.actionRef?.version ?? 1}
                              onChange={(e) =>
                                updateCanonicalDraft((d) => {
                                  const n = d.nodes.find((item) => item.id === selectedNode.id)
                                  if (!n) return
                                  n.actionRef = new PinnedActionAllowlistEntry({
                                    ...n.actionRef,
                                    version: Number(e.target.value) || 0,
                                  })
                                })
                              }
                              className="border border-rule-strong bg-card px-2 py-1 font-mono text-[11px]"
                            />
                          </div>
                        </div>
                      ) : null}

                      {selectedNode.kind === "condition" ? (
                        <div className="space-y-2 border border-amber-300 bg-amber-50/40 p-2.5">
                          <p className="font-mono text-[10px] font-semibold text-amber-900 uppercase">
                            Three-valued condition (unknown separate from false)
                          </p>
                          <input
                            aria-label="Condition expression"
                            type="text"
                            disabled={showLastValidPreview}
                            value={selectedNode.condition?.expression ?? ""}
                            onChange={(e) =>
                              updateCanonicalDraft((d) => {
                                const n = d.nodes.find((item) => item.id === selectedNode.id)
                                if (!n) return
                                n.condition = new ConditionNodeConfigProto({
                                  ...n.condition,
                                  expression: e.target.value,
                                })
                              })
                            }
                            className="w-full border border-rule-strong bg-card px-2 py-1 font-mono text-[11px]"
                            placeholder="investigate.planReady == true"
                          />
                          {(["trueTarget", "falseTarget", "unknownTarget"] as const).map((field) => (
                            <label key={field} className="block space-y-0.5">
                              <span className="font-mono text-[10px] text-neutral-700 uppercase">
                                {field === "trueTarget"
                                  ? "True branch target"
                                  : field === "falseTarget"
                                    ? "False branch target"
                                    : "Unknown / missing evidence target"}
                              </span>
                              <select
                                aria-label={field}
                                disabled={showLastValidPreview}
                                value={selectedNode.condition?.[field] ?? ""}
                                onChange={(e) =>
                                  updateCanonicalDraft((d) => {
                                    const n = d.nodes.find((item) => item.id === selectedNode.id)
                                    if (!n) return
                                    n.condition = new ConditionNodeConfigProto({
                                      ...n.condition,
                                      [field]: e.target.value,
                                    })
                                  })
                                }
                                className="w-full border border-rule-strong bg-card px-2 py-1 font-mono text-[11px]"
                              >
                                <option value="">-- select target node --</option>
                                {draft.nodes
                                  .filter((cand) => cand.id !== selectedNode.id)
                                  .map((cand) => (
                                    <option key={cand.id} value={cand.id}>
                                      {cand.title || cand.id} ({cand.id})
                                    </option>
                                  ))}
                              </select>
                            </label>
                          ))}
                        </div>
                      ) : null}

                      {/* Non-drag upstream connection editor */}
                      <div className="space-y-1.5 border border-rule p-2.5">
                        <p className="font-mono text-[10px] font-semibold text-neutral-600 uppercase">
                          Authored upstream dependencies
                        </p>
                        <div className="flex flex-wrap gap-1.5">
                          {draft.nodes
                            .filter((cand) => cand.id !== selectedNode.id && cand.kind !== "group")
                            .map((cand) => {
                              const active = selectedNode.dependsOn.includes(cand.id)
                              return (
                                <button
                                  key={cand.id}
                                  type="button"
                                  disabled={showLastValidPreview}
                                  aria-pressed={active}
                                  onClick={() => toggleUpstreamDep(selectedNode.id, cand.id)}
                                  className={`border px-2 py-0.5 font-mono text-[11px] ${
                                    active
                                      ? "border-primary bg-primary/10 font-semibold text-foreground"
                                      : "border-rule bg-card text-neutral-600"
                                  }`}
                                >
                                  {active ? "✓ " : "+ "}
                                  {cand.id}
                                </button>
                              )
                            })}
                        </div>
                      </div>

                      {/* Typed input bindings */}
                      <div className="space-y-1.5 border border-rule p-2.5">
                        <div className="flex items-center justify-between">
                          <p className="font-mono text-[10px] font-semibold text-neutral-600 uppercase">
                            Typed input bindings ({selectedNode.bindings.length})
                          </p>
                          {!showLastValidPreview ? (
                            <button
                              type="button"
                              onClick={() =>
                                updateCanonicalDraft((d) => {
                                  const n = d.nodes.find((item) => item.id === selectedNode.id)
                                  if (!n) return
                                  n.bindings.push(
                                    new NodeInputBindingProto({
                                      inputName: `input_${n.bindings.length + 1}`,
                                      expectedType: "string",
                                      required: true,
                                      sourceNodeId: n.dependsOn[0] ?? "",
                                      sourceOutputName: "output",
                                      sourceOutputType: "string",
                                    })
                                  )
                                })
                              }
                              className="font-mono text-[10px] text-primary underline"
                            >
                              + Add binding
                            </button>
                          ) : null}
                        </div>
                        {selectedNode.bindings.length === 0 ? (
                          <p className="text-[11px] text-neutral-500">No typed input bindings configured.</p>
                        ) : (
                          <ul className="space-y-1.5">
                            {selectedNode.bindings.map((b, idx) => (
                              <li key={`${b.inputName}-${idx}`} className="border border-rule bg-inset/40 p-2 font-mono text-[11px]">
                                <div className="flex items-center justify-between gap-1">
                                  <span className="font-semibold">{b.inputName}</span>
                                  <select
                                    aria-label={`Type for binding ${b.inputName}`}
                                    disabled={showLastValidPreview}
                                    value={b.expectedType || "string"}
                                    onChange={(e) =>
                                      updateCanonicalDraft((d) => {
                                        const n = d.nodes.find((item) => item.id === selectedNode.id)
                                        if (n?.bindings[idx]) n.bindings[idx].expectedType = e.target.value
                                      })
                                    }
                                    className="border border-rule bg-card px-1 py-0.5 text-[10px]"
                                  >
                                    {FIELD_TYPES.map((ft) => (
                                      <option key={ft} value={ft}>
                                        {ft}
                                      </option>
                                    ))}
                                  </select>
                                </div>
                                <p className="mt-0.5 break-all text-neutral-600">
                                  {b.sourceNodeId ? `← ${b.sourceNodeId}.${b.sourceOutputName}` : `= ${b.literalJson || "(unbound)"}`}
                                </p>
                              </li>
                            ))}
                          </ul>
                        )}
                      </div>

                      {/* Deliberate position controls (non-drag accessible) */}
                      <div className="space-y-1.5 border border-rule p-2.5">
                        <p className="font-mono text-[10px] font-semibold text-neutral-600 uppercase">
                          Persisted canvas coordinates
                        </p>
                        <div className="flex flex-wrap items-center justify-between gap-2">
                          <span className="font-mono text-[11px] text-neutral-700">
                            x={selectedNode.position?.x ?? 0}, y={selectedNode.position?.y ?? 0}
                          </span>
                          {!showLastValidPreview ? (
                            <div className="flex gap-1">
                              <button type="button" onClick={() => nudgeNode(selectedNode.id, -20, 0)} className="border border-rule px-1.5 py-0.5 font-mono text-[11px]">←</button>
                              <button type="button" onClick={() => nudgeNode(selectedNode.id, 0, -20)} className="border border-rule px-1.5 py-0.5 font-mono text-[11px]">↑</button>
                              <button type="button" onClick={() => nudgeNode(selectedNode.id, 0, 20)} className="border border-rule px-1.5 py-0.5 font-mono text-[11px]">↓</button>
                              <button type="button" onClick={() => nudgeNode(selectedNode.id, 20, 0)} className="border border-rule px-1.5 py-0.5 font-mono text-[11px]">→</button>
                            </div>
                          ) : null}
                        </div>
                      </div>
                    </div>
                  ) : (
                    <p className="mt-2 text-xs text-neutral-600">Select a node in Canvas or Outline to inspect.</p>
                  )}

                  <div className="mt-4 space-y-1 border-t border-rule pt-3 font-mono text-[11px] text-neutral-600">
                    <p>{draftBoundaryNote}</p>
                    <p>{authoredEdgeNote}</p>
                  </div>
                </div>
              </Blueprint>
            </div>
          </div>
        </>
      ) : null}
    </div>
  )
}

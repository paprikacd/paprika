"use client"

import Link from "next/link"
import { useCallback, useEffect, useMemo, useRef, useState } from "react"
import { createPromiseClient } from "@connectrpc/connect"

import { WorkflowPlatformService } from "@/gen/paprika/workflows/v1/workflows_connect"
import type {
  GetRunInspectorResponse,
  RunInspectorNodeProto,
  TestRunRecordedInputsResponse,
  ForkWorkflowRunResponse,
  PromoteRunToTemplateDraftResponse,
} from "@/gen/paprika/workflows/v1/workflows_pb"
import { Blueprint, BoardHeader } from "@/components/ui/blueprint"
import { ConsoleButton } from "@/components/ui/console-button"
import { StatusPill } from "@/components/ui/status-chip"
import { createTransport } from "@/lib/transport"
import type { StatusTone } from "@/lib/status-tone"

type InspectorViewMode = "graph" | "ordered"
type DetailTab = "inputs" | "outputs" | "attempts" | "receipts" | "waits"

interface RunInspectorDrawerProps {
  namespace: string
  project: string
  runId: string
  onForkCreated?: (forkedRunId: string) => void
}

function statusTone(status: string): StatusTone {
  switch (status) {
    case "completed":
    case "succeeded":
    case "passed":
    case "recovered":
    case "present":
    case "complete":
    case "stubbed_ok":
      return "healthy"
    case "waiting":
    case "paused":
    case "partial":
    case "expired":
    case "inconclusive":
    case "outcome_unknown":
    case "uncertain":
      return "degraded"
    case "failed":
    case "cancelled":
    case "not_recovered":
    case "missing":
      return "failed"
    case "running":
      return "progressing"
    default:
      return "pending"
  }
}

export function RunInspectorDrawer({
  namespace,
  project,
  runId,
  onForkCreated,
}: RunInspectorDrawerProps) {
  const client = useMemo(() => createPromiseClient(WorkflowPlatformService, createTransport()), [])
  const focusReturnRef = useRef<HTMLButtonElement | null>(null)

  const [inspector, setInspector] = useState<GetRunInspectorResponse | null>(null)
  const [selectedStep, setSelectedStep] = useState<string>("")
  const [viewMode, setViewMode] = useState<InspectorViewMode>(() =>
    typeof window !== "undefined" && window.innerWidth < 768 ? "ordered" : "graph"
  )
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
        setErrorNote(err instanceof Error ? err.message : "Run inspector unavailable")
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
          setErrorNote(err instanceof Error ? err.message : "Run inspector unavailable")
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
      setErrorNote(err instanceof Error ? err.message : "Failed to fork durable run")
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
      setErrorNote(err instanceof Error ? err.message : "Failed to promote template draft")
    } finally {
      setBusyAction(null)
    }
  }

  if (!inspector && !errorNote) {
    return null
  }

  const activeNode: RunInspectorNodeProto | null =
    inspector?.nodes.find((n) => n.stepName === selectedStep) ?? inspector?.nodes[0] ?? null

  const maxX = Math.max(
    680,
    ...(inspector?.nodes.map((n) => (n.position?.x ?? 40) + 236) ?? [680])
  )
  const maxY = Math.max(
    240,
    ...(inspector?.nodes.map((n) => (n.position?.y ?? 32) + 96) ?? [240])
  )

  return (
    <Blueprint>
      <BoardHeader
        title={
          inspector
            ? `Run Inspector · ${inspector.pinnedWorkflowTitle || inspector.pinnedWorkflowId} v${inspector.pinnedWorkflowVersion}`
            : `Run Inspector · ${runId}`
        }
        meta={
          inspector ? (
            <StatusPill tone={statusTone(inspector.phase)} label={inspector.phase} />
          ) : undefined
        }
      />

      <div data-testid="run-inspector-panel" className="space-y-4 border-t border-rule p-4">
        {inspector ? (
          <div className="flex flex-col gap-2.5 border-b border-rule pb-3 sm:flex-row sm:items-center sm:justify-between">
            <p className="font-mono text-meta text-neutral-700">
              Pinned v{inspector.pinnedWorkflowVersion}
              {inspector.newerDraftRevision > 0
                ? ` · Draft r${inspector.newerDraftRevision} does not change this run`
                : ""}
            </p>
            <div className="flex flex-wrap gap-1.5">
              <ConsoleButton
                tone="secondary"
                disabled={loading || busyAction !== null}
                onClick={() => void fetchInspector(pageToken)}
              >
                Inspect history
              </ConsoleButton>
              <ConsoleButton
                tone="secondary"
                disabled={busyAction !== null || !inspector.availableActions?.canTestRecordedInputs}
                onClick={() => void handleTestRecordedInputs()}
              >
                {busyAction === "test" ? "Testing…" : "Test recorded inputs"}
              </ConsoleButton>
              <ConsoleButton
                tone="secondary"
                disabled={busyAction !== null || !inspector.availableActions?.canForkRun}
                onClick={() => void handleForkRun()}
              >
                {busyAction === "fork" ? "Forking…" : "Fork new run"}
              </ConsoleButton>
              <ConsoleButton
                tone="primary"
                disabled={busyAction !== null || !inspector.availableActions?.canCreateTemplate}
                onClick={() => void handleCreateTemplateDraft()}
              >
                {busyAction === "template" ? "Creating…" : "Create template draft"}
              </ConsoleButton>
            </div>
          </div>
        ) : null}
        {errorNote ? (
          <p role="alert" className="border border-status-degraded-line bg-status-degraded-fill px-3 py-2 font-mono text-note text-status-degraded-text">
            {errorNote}
          </p>
        ) : null}

        {inspector ? (
          <>
            {/* Explicit separation & runtime derivation notice */}
            <div className="grid grid-cols-1 gap-2 md:grid-cols-2">
              <p className="border border-rule bg-inset/40 px-3 py-2 font-mono text-meta text-neutral-700">
                {inspector.draftIsolationNotice}
              </p>
              <p className="border border-rule bg-inset/40 px-3 py-2 font-mono text-meta text-neutral-700">
                {inspector.availableActions?.derivationNotice}
              </p>
            </div>

            {/* Distinct action outcome banners (Test / Fork / Template Draft) */}
            {testResult ? (
              <div data-testid="run-inspector-test-result" className="border border-status-degraded-line bg-status-degraded-fill p-3 text-note">
                <div className="flex flex-wrap items-center justify-between gap-2">
                  <p className="font-mono font-semibold text-status-degraded-text">
                    Test recorded inputs · production_blocked={String(testResult.productionBlocked)} · dispatched_live={testResult.dispatchedLive}
                  </p>
                  <button
                    type="button"
                    onClick={() => {
                      setTestResult(null)
                      focusReturnRef.current?.focus()
                    }}
                    className="border border-rule px-2 py-0.5 font-mono text-meta"
                  >
                    Dismiss
                  </button>
                </div>
                <p className="mt-1 text-neutral-700">{testResult.safetyNotice}</p>
                <ul className="mt-2 space-y-1 font-mono text-meta">
                  {testResult.steps.map((s) => (
                    <li key={s.nodeId}>
                      {s.nodeId} [{s.kind}]: {s.summary}
                    </li>
                  ))}
                </ul>
              </div>
            ) : null}

            {forkResult ? (
              <div data-testid="run-inspector-fork-result" className="border border-status-healthy-line bg-status-healthy-fill p-3 text-note">
                <p className="font-mono font-semibold text-status-healthy-text">
                  Forked new run: {forkResult.forkedRunId} (from {forkResult.sourceRunId} · {forkResult.freshInvocationCount} fresh invocations)
                </p>
                <p className="mt-0.5 text-status-healthy-text">{forkResult.forkBoundaryNotice}</p>
              </div>
            ) : null}

            {templateResult ? (
              <div data-testid="run-inspector-template-result" className="border border-status-progressing-line bg-status-progressing-fill p-3 text-note">
                <div className="flex flex-wrap items-center justify-between gap-2">
                  <p className="font-mono font-semibold text-status-progressing-text">
                    Template draft created: {templateResult.draftWorkflowId} r{templateResult.draftRevision} (published={String(templateResult.published)} · auto_enabled={String(templateResult.autoEnabled)})
                  </p>
                  <Link
                    href="/dashboard/pipelines/studio/"
                    className="border border-status-progressing-line bg-card px-2.5 py-1 font-mono text-meta font-semibold text-status-progressing-text"
                  >
                    Open in Workflow Studio
                  </Link>
                </div>
                <p className="mt-1 text-status-progressing-text">{templateResult.boundaryNotice}</p>
              </div>
            ) : null}

            {/* View mode toggle: Authored-position SVG Execution Graph vs Equivalent Ordered Accessible View */}
            <div className="flex flex-wrap items-center justify-between gap-2">
              <div role="tablist" aria-label="Run inspector graph view" className="flex gap-1">
                {(["graph", "ordered"] as const).map((m) => (
                  <button
                    key={m}
                    ref={m === viewMode ? focusReturnRef : undefined}
                    type="button"
                    role="tab"
                    aria-selected={viewMode === m}
                    onClick={() => setViewMode(m)}
                    className={`border px-3 py-1 font-mono text-meta motion-reduce:transition-none ${
                      viewMode === m
                        ? "border-primary bg-primary/10 font-semibold text-foreground"
                        : "border-rule bg-card text-neutral-600"
                    }`}
                  >
                    {m === "graph" ? "Execution graph" : "Ordered steps"}
                  </button>
                ))}
              </div>
              <span className="font-mono text-meta text-neutral-600">
                Dispatched live calls by inspector: {inspector.dispatchedLiveCalls} · selection preserved across refresh
              </span>
            </div>

            {viewMode === "graph" ? (
              <div
                data-testid="run-inspector-graph"
                className="overflow-auto border border-rule bg-card"
                style={{
                  backgroundImage:
                    "linear-gradient(var(--color-rule-faint) 1px, transparent 1px), linear-gradient(90deg, var(--color-rule-faint) 1px, transparent 1px)",
                  backgroundSize: "22px 22px",
                }}
              >
                <svg
                  role="img"
                  aria-label={`Pinned execution graph for run ${inspector.runId}`}
                  width={maxX}
                  height={maxY}
                  viewBox={`0 0 ${maxX} ${maxY}`}
                  className="block min-w-full"
                >
                  {inspector.nodes.map((node, idx) => {
                    const x = node.position?.x || (idx % 3) * 230 + 30
                    const y = node.position?.y || Math.floor(idx / 3) * 104 + 28
                    const selected = activeNode?.stepName === node.stepName
                    return (
                      <g
                        key={node.stepName}
                        transform={`translate(${x}, ${y})`}
                        role="button"
                        tabIndex={0}
                        aria-pressed={selected}
                        aria-label={`Inspect step ${node.title} (${node.status})`}
                        onClick={() => setSelectedStep(node.stepName)}
                        onKeyDown={(e) => {
                          if (e.key === "Enter" || e.key === " ") {
                            e.preventDefault()
                            setSelectedStep(node.stepName)
                          }
                        }}
                        className="cursor-pointer outline-none"
                      >
                        <rect
                          width={208}
                          height={64}
                          rx={4}
                          fill="var(--card)"
                          stroke={selected ? "var(--status-progressing-text)" : "var(--muted-foreground)"}
                          strokeWidth={selected ? 2.2 : 1.1}
                        />
                        <text x={10} y={20} fontSize={9} fill="var(--foreground)" fontFamily="var(--font-mono)" fontWeight={700}>
                          {node.kind.toUpperCase()} · {node.status.toUpperCase()}
                        </text>
                        <text x={10} y={38} fontSize={12} fill="var(--foreground)" fontWeight={600}>
                          {(node.title || node.stepName).slice(0, 24)}
                        </text>
                        <text x={10} y={53} fontSize={9} fill="var(--muted-foreground)" fontFamily="var(--font-mono)">
                          ev:{node.evidenceState} · ver:{node.verificationState}
                        </text>
                      </g>
                    )
                  })}
                </svg>
              </div>
            ) : (
              <ol data-testid="run-inspector-ordered" className="divide-y divide-rule border border-rule">
                {inspector.nodes.map((node) => {
                  const selected = activeNode?.stepName === node.stepName
                  return (
                    <li
                      key={node.stepName}
                      className={`flex flex-col gap-2 px-3 py-2.5 sm:flex-row sm:items-center sm:justify-between ${
                        selected ? "bg-primary/5" : "bg-card"
                      }`}
                    >
                      <div className="min-w-0">
                        <button
                          type="button"
                          aria-pressed={selected}
                          onClick={() => setSelectedStep(node.stepName)}
                          className="text-left font-mono text-note font-semibold text-foreground underline-offset-2 hover:underline"
                        >
                          #{node.order} {node.title || node.stepName} [{node.kind}]
                        </button>
                        <p className="mt-0.5 break-all font-mono text-meta text-neutral-600">
                          inv={node.invocationId} · evidence={node.evidenceState} · verify={node.verificationState} · recovery={node.recoveryState}
                        </p>
                      </div>
                      <div className="flex flex-wrap gap-1.5">
                        <StatusPill tone={statusTone(node.status)} label={node.status} />
                        <StatusPill tone={statusTone(node.evidenceState)} label={`ev:${node.evidenceState}`} />
                      </div>
                    </li>
                  )
                })}
              </ol>
            )}

            {/* Selected step inspection tabs: Inputs | Outputs | Attempts | Receipts | Waits */}
            {activeNode ? (
              <div data-testid="run-inspector-step-detail" className="border border-rule p-3 text-note">
                <div className="flex flex-col gap-2 sm:flex-row sm:items-center sm:justify-between">
                  <div>
                    <p className="font-mono text-sm font-semibold text-foreground">
                      {activeNode.title || activeNode.stepName} ({activeNode.stepName})
                    </p>
                    <p className="font-mono text-meta text-neutral-600">
                      {activeNode.evidenceNote}
                    </p>
                  </div>
                  <div role="tablist" aria-label="Step inspection details" className="flex flex-wrap gap-1">
                    {(["inputs", "outputs", "attempts", "receipts", "waits"] as const).map((tab) => (
                      <button
                        key={tab}
                        type="button"
                        role="tab"
                        aria-selected={detailTab === tab}
                        onClick={() => setDetailTab(tab)}
                        className={`border px-2 py-0.5 font-mono text-[11px] ${
                          detailTab === tab ? "border-primary bg-primary/10 font-semibold" : "border-rule bg-card text-neutral-600"
                        }`}
                      >
                        {tab}
                      </button>
                    ))}
                  </div>
                </div>

                <div className="mt-2.5 border-t border-rule pt-2.5 font-mono text-meta">
                  {detailTab === "inputs" ? (
                    <pre className="overflow-x-auto bg-inset/50 p-2 text-foreground">{activeNode.inputsJson || "{}"}</pre>
                  ) : null}
                  {detailTab === "outputs" ? (
                    <pre className="overflow-x-auto bg-inset/50 p-2 text-foreground">
                      {activeNode.outputsJson || `(${activeNode.evidenceState}: ${activeNode.evidenceNote})`}
                    </pre>
                  ) : null}
                  {detailTab === "attempts" ? (
                    activeNode.attempts.length === 0 ? (
                      <p className="text-neutral-600">No concrete execution attempts recorded for this step.</p>
                    ) : (
                      <ul className="space-y-1">
                        {activeNode.attempts.map((a) => (
                          <li key={a.attemptId} className="border border-rule bg-inset/40 p-2">
                            #{a.attemptNumber} {a.attemptId} · {a.status} · worker={a.workerId} · epoch={String(a.fenceEpoch)}
                          </li>
                        ))}
                      </ul>
                    )
                  ) : null}
                  {detailTab === "receipts" ? (
                    activeNode.effectReceipts.length === 0 ? (
                      <p className="text-neutral-600">
                        Verification={activeNode.verificationState} · Recovery={activeNode.recoveryState} (no target-bound mutation receipt attached).
                      </p>
                    ) : (
                      <ul className="space-y-1">
                        {activeNode.effectReceipts.map((r) => (
                          <li key={r.invocationId} className="border border-rule bg-inset/40 p-2">
                            {r.invocationId} · opKey={r.operationKey} · attr={r.attribution} · verify={r.postChangeVerification} · recovery={r.recoveryOutcome}
                          </li>
                        ))}
                      </ul>
                    )
                  ) : null}
                  {detailTab === "waits" ? (
                    activeNode.waits.length === 0 ? (
                      <p className="text-neutral-600">No resumable waits recorded on this step.</p>
                    ) : (
                      <ul className="space-y-1">
                        {activeNode.waits.map((w) => (
                          <li key={w.waitId} className="border border-rule bg-inset/40 p-2">
                            {w.waitId} [{w.kind}] · status={w.status} · correlation={w.correlationKey || "—"}
                          </li>
                        ))}
                      </ul>
                    )
                  ) : null}
                </div>
              </div>
            ) : null}

            {/* Linked #221 Casebook captures & #234 Checklists (separate attestation / execution / recovery) */}
            {inspector.linkedArtifacts.length > 0 ? (
              <div className="border border-rule p-3 text-note">
                <p className="text-meta font-semibold text-neutral-600">
                  Linked captures (#221) &amp; evidence checklists (#234) — attestation, execution &amp; recovery kept separate
                </p>
                <ul className="mt-2 divide-y divide-rule border border-rule">
                  {inspector.linkedArtifacts.map((art) => (
                    <li key={art.id} className="flex flex-col gap-1.5 px-3 py-2 sm:flex-row sm:items-center sm:justify-between">
                      <div>
                        <span className="text-meta text-neutral-500">{art.kind}</span>{" "}
                        <span className="font-semibold text-foreground">{art.title}</span>
                      </div>
                      <div className="flex flex-wrap gap-1.5 font-mono text-meta">
                        <StatusPill tone="pending" label={`attestation:${art.attestationState}`} />
                        <StatusPill tone={statusTone(art.executionState)} label={`exec:${art.executionState}`} />
                        <StatusPill tone="pending" label={`recovery:${art.recoveryState}`} />
                      </div>
                    </li>
                  ))}
                </ul>
              </div>
            ) : null}

            {/* Paged #246 Journal Completeness Footer */}
            {inspector.journalPage ? (
              <div className="flex flex-wrap items-center justify-between gap-2 border border-rule bg-inset/30 px-3 py-2 font-mono text-meta">
                <div className="flex flex-wrap items-center gap-2">
                  <StatusPill
                    tone={statusTone(inspector.journalPage.completeness)}
                    label={`journal:${inspector.journalPage.completeness}`}
                  />
                  <span className="text-neutral-700">{inspector.journalPage.historyStatusNotice}</span>
                </div>
                {inspector.journalPage.nextPageToken ? (
                  <ConsoleButton
                    tone="secondary"
                    onClick={() => {
                      const next = inspector.journalPage?.nextPageToken ?? ""
                      setPageToken(next)
                      void fetchInspector(next)
                    }}
                  >
                    Next journal page
                  </ConsoleButton>
                ) : null}
              </div>
            ) : null}
          </>
        ) : null}
      </div>
    </Blueprint>
  )
}

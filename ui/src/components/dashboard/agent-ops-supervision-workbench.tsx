"use client"

import { useCallback, useEffect, useMemo, useState } from "react"
import { createPromiseClient } from "@connectrpc/connect"

import { IntelligenceService } from "@/gen/paprika/intelligence/v1/intelligence_connect"
import type {
  AgentEvidenceConflict,
  AgentOpsSupervisionBoard,
  SpecialistWorkStream,
} from "@/gen/paprika/intelligence/v1/intelligence_pb"
import { Blueprint, BoardHeader } from "@/components/ui/blueprint"
import { ConsoleButton } from "@/components/ui/console-button"
import { StatusPill } from "@/components/ui/status-chip"
import { createTransport } from "@/lib/transport"
import type { StatusTone } from "@/lib/status-tone"

interface AgentOpsSupervisionWorkbenchProps {
  namespace: string
  project: string
}

function streamTone(state: string): StatusTone {
  switch (state) {
    case "completed":
      return "healthy"
    case "running":
    case "comparing":
      return "progressing"
    case "blocked":
    case "paused":
    case "open":
      return "degraded"
    case "cancelled":
      return "failed"
    default:
      return "pending"
  }
}

export function AgentOpsSupervisionWorkbench({ namespace, project }: AgentOpsSupervisionWorkbenchProps) {
  const client = useMemo(() => createPromiseClient(IntelligenceService, createTransport()), [])
  const [board, setBoard] = useState<AgentOpsSupervisionBoard | null>(null)
  const [selectedId, setSelectedId] = useState<string>("")
  const [busyAction, setBusyAction] = useState<string | null>(null)
  const [statusNote, setStatusNote] = useState<string | null>(null)
  const [errorBanner, setErrorBanner] = useState<string | null>(null)

  useEffect(() => {
    let cancelled = false
    async function load() {
      try {
        const res = await client.getAgentOpsBoard({ namespace, project, incidentCaseId: "" })
        if (!cancelled && res.board) {
          setBoard(res.board)
          setSelectedId(res.board.selectedWorkItemId || res.board.conflicts[0]?.conflictId || res.board.streams[0]?.streamId || "")
        }
      } catch (err) {
        if (!cancelled) setErrorBanner(err instanceof Error ? err.message : "Failed to load agent operations board")
      }
    }
    void load()
    return () => {
      cancelled = true
    }
  }, [client, namespace, project])

  const handleCreateSamplingComparison = useCallback(
    async (conflict: AgentEvidenceConflict) => {
      setBusyAction(`compare-${conflict.conflictId}`)
      try {
        const res = await client.createSamplingWindowComparison({
          namespace,
          project,
          incidentCaseId: board?.incidentCaseId ?? "",
          conflictId: conflict.conflictId,
        })
        if (res.board) {
          setBoard(res.board)
          setSelectedId(res.createdStream?.streamId || res.board.selectedWorkItemId)
        }
        setStatusNote(
          `Created bounded sampling-window comparison task ${res.createdStream?.linkedAgentTaskId ?? ""} (${conflict.leftLabel} vs ${conflict.rightLabel}); cumulative budget ${res.board?.queryBudgetUsed ?? 0}/${res.board?.queryBudgetLimit ?? 0}.`
        )
        setErrorBanner(null)
      } catch (err) {
        setErrorBanner(err instanceof Error ? err.message : "Failed to create sampling comparison task")
      } finally {
        setBusyAction(null)
      }
    },
    [client, namespace, project, board]
  )

  const handleSteer = useCallback(
    async (action: "pause_run" | "redirect_scope" | "cancel_branch", streamId = "", extraBudget = 0, note = "") => {
      setBusyAction(`${action}-${streamId}`)
      try {
        const res = await client.steerAgentOps({
          namespace,
          project,
          incidentCaseId: board?.incidentCaseId ?? "",
          action,
          streamId,
          extraBudget,
          note,
        })
        if (res.board) setBoard(res.board)
        setStatusNote(
          `Applied ${action.replace("_", " ")} — cumulative budget ${res.board?.queryBudgetUsed ?? 0}/${res.board?.queryBudgetLimit ?? 0} (in-flight work & uncertain effects preserved).`
        )
        setErrorBanner(null)
      } catch (err) {
        setErrorBanner(err instanceof Error ? err.message : "Failed to steer agent investigation")
      } finally {
        setBusyAction(null)
      }
    },
    [client, namespace, project, board]
  )

  const selectedStream: SpecialistWorkStream | null = useMemo(
    () => board?.streams.find((s) => s.streamId === selectedId) ?? null,
    [board, selectedId]
  )
  const selectedConflict: AgentEvidenceConflict | null = useMemo(
    () => board?.conflicts.find((c) => c.conflictId === selectedId) ?? board?.conflicts[0] ?? null,
    [board, selectedId]
  )

  if (!board) {
    return <div className="h-48 animate-pulse border border-rule bg-inset" />
  }

  return (
    <div className="space-y-4">
      <Blueprint>
        <BoardHeader
          index="STUDY 12 · AGENT OPERATIONS"
          title="Agents at work — incident supervision"
          meta={`${board.incidentCaseId || "Live fleet"} · Query budget ${board.queryBudgetUsed}/${board.queryBudgetLimit}`}
        />
        <div className="space-y-3 p-4">
          <div className="flex flex-wrap items-center justify-between gap-2">
            <div className="space-y-0.5">
              <p className="text-sm font-semibold text-foreground">{board.objective}</p>
              <p className="font-mono text-xs text-neutral-600">
                Scope: {board.scope?.application} · {board.scope?.environment}/{board.scope?.cluster} · Snapshot {board.snapshotLabel} · Continuations: {board.continuationCount}
              </p>
            </div>
            <div className="flex flex-wrap items-center gap-1.5">
              <StatusPill tone={streamTone(board.runState)} label={board.runState} />
              <ConsoleButton
                tone="secondary"
                disabled={busyAction !== null}
                onClick={() => void handleSteer("pause_run")}
              >
                Pause run
              </ConsoleButton>
              <ConsoleButton
                tone="secondary"
                disabled={busyAction !== null}
                onClick={() => void handleSteer("redirect_scope", "", 4, "Compare canary vs stable connection pool waits")}
              >
                Change scope (+4 budget)
              </ConsoleButton>
            </div>
          </div>

          <div className="grid gap-2 border border-rule bg-inset/50 p-3 text-xs text-neutral-700 md:grid-cols-2">
            <p>{board.budgetNotice}</p>
            <p>{board.conflictNotice}</p>
          </div>

          {errorBanner ? (
            <div role="alert" className="border border-red-300 bg-red-50 px-3 py-2 text-xs text-red-900">
              {errorBanner}
            </div>
          ) : null}

          {statusNote ? (
            <p role="status" aria-live="polite" className="border border-rule bg-card px-3 py-2 font-mono text-xs text-neutral-700">
              {statusNote}
            </p>
          ) : null}
        </div>
      </Blueprint>

      <div className="grid gap-4 lg:grid-cols-[minmax(0,1fr)_340px]">
        {/* Specialist Work Ledger (stable ordering & coordinates) */}
        <Blueprint>
          <BoardHeader
            index="ORDERED WORK LEDGER"
            title="Specialist investigation streams"
            meta={`Graph positions locked · ${board.streams.length} streams`}
          />
          <div className="divide-y divide-rule p-3">
            {board.streams.length === 0 ? (
              <p className="p-4 text-xs text-neutral-600">
                No active specialist agent streams or workflow runs in this scope.
              </p>
            ) : null}
            {board.streams.map((st) => {
              const isSelected = selectedId === st.streamId
              return (
                <div
                  key={st.streamId}
                  className={`flex flex-col gap-2 p-3 sm:flex-row sm:items-center sm:justify-between ${
                    isSelected ? "bg-primary/5" : ""
                  }`}
                >
                  <button
                    type="button"
                    aria-pressed={isSelected}
                    onClick={() => setSelectedId(st.streamId)}
                    className="min-w-0 flex-1 text-left focus:outline-2 focus:outline-primary"
                  >
                    <div className="flex flex-wrap items-center gap-2">
                      <span className="font-mono text-label font-semibold text-steel-700 uppercase">{st.role}</span>
                      <StatusPill tone={streamTone(st.state)} label={st.state} />
                      {st.outputEvidenceId ? (
                        <span className="border border-rule bg-inset px-1.5 py-0.5 font-mono text-[10px] font-semibold text-foreground">
                          {st.outputEvidenceId}
                        </span>
                      ) : null}
                    </div>
                    <p className="mt-1 text-xs font-semibold text-foreground">{st.taskTitle}</p>
                    <p className="text-xs text-neutral-700">{st.outputSummary}</p>
                    <p className="mt-0.5 font-mono text-[10px] text-neutral-500">
                      Task: {st.linkedAgentTaskId} · Source: {st.sourceIdentity} · Queries: {st.queriesUsed}/{st.queryBudgetLimit}
                      {st.inFlightPreserved ? " · in-flight preserved" : ""}
                    </p>
                  </button>
                  <div className="flex shrink-0 flex-wrap gap-1.5">
                    {st.state === "running" || st.state === "paused" ? (
                      <ConsoleButton
                        tone="destructive"
                        disabled={busyAction !== null}
                        onClick={() => void handleSteer("cancel_branch", st.streamId)}
                      >
                        Cancel branch
                      </ConsoleButton>
                    ) : null}
                  </div>
                </div>
              )
            })}
          </div>
        </Blueprint>

        {/* Right: Findings & Explicit Disagreement / Sampling Comparison */}
        <div className="min-w-0 space-y-4">
          <Blueprint>
            <BoardHeader index="SHARED CASE FINDINGS" title={board.leadingHypothesisSummary} meta={board.incidentCaseId || namespace || "fleet"} />
            <div className="space-y-2 p-3 text-xs">
              <div className="grid grid-cols-2 gap-2 font-mono text-[11px]">
                <div className="border border-rule bg-inset/40 p-2">
                  <span className="block text-[10px] text-neutral-600 uppercase">Correction burden</span>
                  <span className="font-semibold text-foreground">{board.evaluation?.operatorCorrectionBurdenScore.toFixed(2)}</span>
                </div>
                <div className="border border-rule bg-inset/40 p-2">
                  <span className="block text-[10px] text-neutral-600 uppercase">Retrieval clicks</span>
                  <span className="font-semibold text-foreground">{board.evaluation?.evidenceRetrievalClicks}</span>
                </div>
              </div>
              {selectedStream ? (
                <div className="space-y-1 border border-rule bg-card p-2.5">
                  <p className="font-mono text-[10px] font-semibold text-steel-700 uppercase">Selected stream</p>
                  <p className="font-semibold text-foreground">{selectedStream.role} · {selectedStream.taskTitle}</p>
                  <p className="font-mono text-[11px] text-neutral-600">Run: {selectedStream.linkedRunId} · Task: {selectedStream.linkedAgentTaskId}</p>
                  {selectedStream.uncertainEffectIds.length > 0 ? (
                    <p className="font-mono text-[11px] text-amber-800">
                      Preserved uncertain effects: {selectedStream.uncertainEffectIds.join(", ")}
                    </p>
                  ) : null}
                </div>
              ) : null}
            </div>
          </Blueprint>

          {selectedConflict ? (
            <Blueprint>
              <BoardHeader
                index="SURFACED DISAGREEMENT"
                title={selectedConflict.title}
                meta={`Receipt: ${selectedConflict.sourceReceiptStatus}`}
              />
              <div className="space-y-3 p-3 text-xs">
                <div className="flex flex-wrap items-center gap-2 font-mono text-xs">
                  <span className="border border-amber-300 bg-amber-50 px-2 py-1 font-semibold text-amber-950">
                    {selectedConflict.leftLabel}
                  </span>
                  <span className="text-neutral-500">vs</span>
                  <span className="border border-amber-300 bg-amber-50 px-2 py-1 font-semibold text-amber-950">
                    {selectedConflict.rightLabel}
                  </span>
                  <StatusPill tone={streamTone(selectedConflict.status)} label={selectedConflict.status} />
                </div>
                <p className="text-neutral-700">{selectedConflict.description}</p>
                <ul className="space-y-1 border border-rule bg-inset/40 p-2 font-mono text-[11px]">
                  {selectedConflict.affectedMetricRows.map((row) => (
                    <li key={row}>{row}</li>
                  ))}
                </ul>
                <div className="flex flex-wrap gap-1.5">
                  <ConsoleButton
                    tone="primary"
                    disabled={busyAction !== null || selectedConflict.status === "comparing"}
                    onClick={() => void handleCreateSamplingComparison(selectedConflict)}
                  >
                    {selectedConflict.status === "comparing"
                      ? `Comparing (${selectedConflict.comparisonTaskId})`
                      : "Compare sampling windows"}
                  </ConsoleButton>
                </div>
              </div>
            </Blueprint>
          ) : null}
        </div>
      </div>
    </div>
  )
}

"use client"

import Link from "next/link"
import { useCallback, useEffect, useMemo, useRef, useState } from "react"
import { createPromiseClient } from "@connectrpc/connect"

import { IntelligenceService } from "@/gen/paprika/intelligence/v1/intelligence_connect"
import type {
  AgentEvidenceConflict,
  AgentOpsSteeringOutcome,
  AgentOpsSupervisionBoard,
  SpecialistWorkStream,
} from "@/gen/paprika/intelligence/v1/intelligence_pb"
import { LineState } from "@/components/line/line-state"
import { PageHead } from "@/components/line/page-head"
import { Facts, Section } from "@/components/line/section"
import { ConsoleButton, consoleButtonClass } from "@/components/ui/console-button"
import { StatusPill, type MarkTone } from "@/components/ui/status-chip"
import type { StationState } from "@/components/line/station"
import { createTransport } from "@/lib/transport"
import { cn } from "@/lib/utils"

import { FlowTrack, type FlowStop } from "./flow-track"
import { Id, Notice, plainWords } from "./page-bits"
import { ReadState, useRead } from "./use-read"

interface AgentOpsSupervisionWorkbenchProps {
  namespace: string
  project: string
}

const WORK: Record<string, { mark: MarkTone; station: StationState; label: string; said: string }> = {
  completed: { mark: "healthy", station: "done", label: "Done", said: "done" },
  running: { mark: "live", station: "live", label: "Working", said: "working" },
  comparing: { mark: "live", station: "live", label: "Comparing", said: "comparing" },
  blocked: { mark: "degraded", station: "warn", label: "Waiting", said: "waiting" },
  paused: { mark: "degraded", station: "warn", label: "Paused", said: "paused" },
  open: { mark: "degraded", station: "warn", label: "Open", said: "open" },
  cancelled: { mark: "unknown", station: "fail", label: "Stopped", said: "stopped" },
}

const workWords = (state: string) =>
  WORK[state] ?? {
    mark: "pending" as const,
    station: "next" as const,
    label: plainWords(state || "not known"),
    said: plainWords(state || "not known").toLowerCase(),
  }

const READING = "\u0000reading"
const MORE = 4

type SteerAction = "pause_run" | "redirect_scope" | "cancel_branch"

const DONE: Record<SteerAction, string> = {
  pause_run: "paused",
  redirect_scope: `given ${MORE} more questions`,
  cancel_branch: "stopped",
}

/** What the server says became of each, never what the button hoped for. */
export function steeringNotes(action: SteerAction, outcomes: AgentOpsSteeringOutcome[]) {
  const say = (outcome: AgentOpsSteeringOutcome) => `${outcome.title}: ${outcome.message}`
  const changed = outcomes.filter((outcome) => outcome.changed)
  return {
    done: changed.length > 1 ? `${changed.length} of ${outcomes.length} ${DONE[action]}.` : changed.map(say).join(""),
    left: outcomes.filter((outcome) => !outcome.changed).map(say).join(" "),
  }
}

/** "3 at work on it. 2 done, 1 working. 8 of 12 questions spent." */
export function supervisionSentence(board: AgentOpsSupervisionBoard): string {
  const counts = new Map<string, number>()
  for (const stream of board.streams) {
    const said = workWords(stream.state).said
    counts.set(said, (counts.get(said) ?? 0) + 1)
  }
  const parts = [...counts].map(([said, count]) => `${count} ${said}`).join(", ")
  const spent =
    board.queryBudgetLimit > 0
      ? ` ${board.queryBudgetUsed} of ${board.queryBudgetLimit} questions spent.`
      : ""
  return `${parts.charAt(0).toUpperCase()}${parts.slice(1)}.${spent}`
}

function streamStops(board: AgentOpsSupervisionBoard): FlowStop[] {
  const streams = board.streams.map((stream): FlowStop => {
    const words = workWords(stream.state)
    return {
      id: stream.streamId,
      label: stream.role === "Bounded Agent" || stream.role === "Workflow Run" ? stream.taskTitle : stream.role,
      after: [],
      state: words.station,
      stateLabel: words.label,
      note: words.label,
    }
  })
  // Without an incident there is no one finding that all of it leads to.
  if (!board.incidentCaseId) return streams
  return [
    ...streams,
    {
      id: READING,
      label: "Our best reading",
      after: streams.map((stream) => stream.id),
      state: "next",
      stateLabel: "still open",
      note: "Still open",
    },
  ]
}

/** Several agents on one question: what each found, and where they disagree. */
export function AgentOpsSupervisionWorkbench({ namespace, project }: AgentOpsSupervisionWorkbenchProps) {
  const client = useMemo(() => createPromiseClient(IntelligenceService, createTransport()), [])
  const read = useCallback(
    async () => (await client.getAgentOpsBoard({ namespace, project, incidentCaseId: "" })).board,
    [client, namespace, project]
  )
  const { value: board, setValue: setBoard, loading, error, reload } = useRead(
    read,
    "Failed to load agent operations board"
  )
  const [chosenId, setSelectedId] = useState<string>("")
  const [busyAction, setBusyAction] = useState<string | null>(null)
  const [asking, setAsking] = useState<{ action: "pause_run" | "cancel_branch"; streams: SpecialistWorkStream[] } | null>(null)
  const [statusNote, setStatusNote] = useState<string | null>(null)
  const [errorBanner, setErrorBanner] = useState<string | null>(null)
  const selectedId =
    chosenId || board?.selectedWorkItemId || board?.conflicts[0]?.conflictId || board?.streams[0]?.streamId || ""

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
          `An agent compares the two now, task ${res.createdStream?.linkedAgentTaskId ?? ""}. ${res.board?.queryBudgetUsed ?? 0} of ${res.board?.queryBudgetLimit ?? 0} questions spent.`
        )
        setErrorBanner(null)
      } catch (err) {
        setErrorBanner(err instanceof Error ? err.message : "Failed to create sampling comparison task")
      } finally {
        setBusyAction(null)
      }
    },
    [client, namespace, project, board, setBoard]
  )

  const handleSteer = useCallback(
    async (action: SteerAction, streams: SpecialistWorkStream[], extraBudget = 0) => {
      setBusyAction(action)
      setStatusNote(null)
      setErrorBanner(null)
      try {
        const res = await client.steerAgentOps({
          namespace,
          project,
          incidentCaseId: board?.incidentCaseId ?? "",
          action,
          // By name, so that nothing the page didn't show is changed.
          streamIds: streams.map((stream) => stream.streamId),
          extraBudget,
        })
        if (res.board) setBoard(res.board)
        const { done, left } = steeringNotes(action, res.outcomes)
        setStatusNote(done || null)
        setErrorBanner(left ? `Not changed. ${left}` : null)
      } catch (err) {
        setErrorBanner(err instanceof Error ? err.message : "Failed to steer agent investigation")
      } finally {
        setAsking(null)
        setBusyAction(null)
      }
    },
    [client, namespace, project, board, setBoard]
  )

  const selectedStream: SpecialistWorkStream | null = useMemo(
    () => board?.streams.find((s) => s.streamId === selectedId) ?? board?.streams[0] ?? null,
    [board, selectedId]
  )
  const selectedConflict: AgentEvidenceConflict | null = useMemo(
    () => board?.conflicts.find((c) => c.conflictId === selectedId) ?? board?.conflicts[0] ?? null,
    [board, selectedId]
  )

  if (!board) {
    return (
      <>
        <PageHead title="Agents" line={false} />
        <ReadState
          what="the agents"
          loading={loading}
          error={error}
          onRetry={() => void reload()}
        />
      </>
    )
  }

  if (board.streams.length === 0) {
    return (
      <>
        <PageHead title="Agents" say="No agent is working on an incident." line={false} />
        <LineState kind="empty" title="Nobody is looking into anything" className="mt-6">
          When an incident is looked into, each agent on it gets a line of its own here, with what it
          found and what it spent. Agents that work inside a pipeline are under Pipelines.
        </LineState>
        {errorBanner ? (
          <Notice tone="fail" className="pt-6">
            {errorBanner}
          </Notice>
        ) : null}
      </>
    )
  }

  // The server says what each one can take. A button for something that it can't do is not drawn.
  const takes = (action: SteerAction) => board.streams.filter((stream) => stream.availableActions.includes(action))
  const pausable = takes("pause_run")
  const extendable = takes("redirect_scope")

  const words = selectedStream ? workWords(selectedStream.state) : null
  const run = workWords(board.runState === "active" ? "running" : board.runState)
  const share = board.queryBudgetLimit > 0 ? board.queryBudgetUsed / board.queryBudgetLimit : null
  const done = board.streams.filter((stream) => stream.state === "completed").length
  const scores = board.evaluation
  // The live board sends zeros here until somebody has scored a run.
  const scored = scores
    ? scores.operatorCorrectionBurdenScore > 0 || scores.evidenceRetrievalClicks > 0
    : false

  return (
    <div>
      <PageHead
        title={
          board.incidentCaseId
            ? `${board.streams.length} ${board.streams.length === 1 ? "agent" : "agents"}, one question`
            : "Agents"
        }
        say={supervisionSentence(board)}
        line={false}
        actions={
          <>
            {extendable.length > 0 ? (
              <ConsoleButton
                disabled={busyAction !== null}
                onClick={() => void handleSteer("redirect_scope", extendable, MORE)}
              >
                {extendable.length === 1 ? `Give one agent ${MORE} more questions` : `Give ${extendable.length} agents ${MORE} more questions each`}
              </ConsoleButton>
            ) : null}
            {pausable.length > 0 ? (
              <ConsoleButton
                disabled={busyAction !== null}
                onClick={() =>
                  pausable.length === 1
                    ? void handleSteer("pause_run", pausable)
                    : setAsking({ action: "pause_run", streams: pausable })
                }
              >
                {pausable.length === 1 ? "Pause one run" : `Pause ${pausable.length} runs`}
              </ConsoleButton>
            ) : null}
          </>
        }
      />

      {asking?.action === "pause_run" ? (
        <AskFirst
          title={`Pause ${asking.streams.length} runs?`}
          yes="Pause them"
          no="Not now"
          tone="primary"
          busy={busyAction !== null}
          onYes={() => void handleSteer("pause_run", asking.streams)}
          onNo={() => setAsking(null)}
          className="mt-6 max-w-[720px]"
        >
          <ul className="grid gap-1">
            {byProject(asking.streams).map(([place, names]) => (
              <li key={place}>
                <b className="font-medium">{place}:</b> {names.length} {names.length === 1 ? "run" : "runs"}, {nameSome(names)}
              </li>
            ))}
          </ul>
          <p>A step that is running finishes, and no new one starts. In Runs, each one can go on again.</p>
        </AskFirst>
      ) : null}

      <FlowTrack
        stops={streamStops(board)}
        selected={selectedStream?.streamId ?? null}
        onSelect={(id) => {
          if (id === READING) return
          setSelectedId(id)
          setAsking(null)
        }}
        label="Agents at work"
        className="mt-6"
      />

      {statusNote ? (
        <Notice tone="good" className="pt-3 font-medium">
          {statusNote}
        </Notice>
      ) : null}
      {errorBanner ? (
        <Notice tone="fail" className="pt-3">
          {errorBanner}
        </Notice>
      ) : null}

      <div className="mt-6 grid items-start gap-x-10 gap-y-9 lg:grid-cols-2 xl:grid-cols-3">
        {selectedStream && words ? (
          <Section
            title={selectedStream.role}
            actions={<StatusPill tone={words.mark} label={words.label} />}
          >
            <p className="text-[17px] leading-[25px] text-pretty">{selectedStream.taskTitle}</p>
            <p className="pt-1 text-(--text-secondary)">{selectedStream.outputSummary}</p>
            <Facts
              className="mt-3 border-t border-rule pt-3 text-note"
              items={[
                { label: "Evidence", value: selectedStream.outputEvidenceId ? <Id>{selectedStream.outputEvidenceId}</Id> : "" },
                { label: "Reads from", value: selectedStream.sourceIdentity ? <Id>{selectedStream.sourceIdentity}</Id> : "" },
                {
                  label: selectedStream.role === "Workflow Run" ? "Steps" : "Questions",
                  value:
                    selectedStream.role === "Workflow Run"
                      ? String(selectedStream.queriesUsed)
                      : `${selectedStream.queriesUsed} of ${selectedStream.queryBudgetLimit} spent`,
                },
                { label: "May still land", value: selectedStream.inFlightPreserved ? "What it asked last" : "" },
                {
                  label: "Not settled",
                  value:
                    selectedStream.uncertainEffectIds.length > 0 ? (
                      <Id>{selectedStream.uncertainEffectIds.join(", ")}</Id>
                    ) : (
                      ""
                    ),
                },
                { label: "Task", value: selectedStream.linkedAgentTaskId ? <Id>{selectedStream.linkedAgentTaskId}</Id> : "" },
                { label: "Run", value: selectedStream.linkedRunId ? <Id>{selectedStream.linkedRunId}</Id> : "" },
              ].filter((item) => item.value)}
            />
            {asking?.action === "cancel_branch" ? (
              <AskFirst
                title={`Stop ${selectedStream.taskTitle}?`}
                yes="Stop it for good"
                no="Keep it"
                tone="destructive"
                busy={busyAction !== null}
                onYes={() => void handleSteer("cancel_branch", asking.streams)}
                onNo={() => setAsking(null)}
                className="mt-4"
              >
                <p>
                  <Id>{selectedStream.linkedAgentTaskId}</Id> in {placeOf(selectedStream)} ends and can&apos;t be started
                  again. What it found so far is kept, and what it already changed stays changed.
                </p>
              </AskFirst>
            ) : selectedStream.availableActions.includes("cancel_branch") ? (
              <div className="flex flex-wrap items-center gap-3 pt-4">
                <ConsoleButton
                  tone="destructive"
                  disabled={busyAction !== null}
                  onClick={() => setAsking({ action: "cancel_branch", streams: [selectedStream] })}
                >
                  Stop this one
                </ConsoleButton>
              </div>
            ) : null}
            {selectedStream.role === "Workflow Run" && selectedStream.state === "paused" ? (
              <Link href="/dashboard/pipelines/runs/" className={cn(consoleButtonClass("quiet"), "mt-3")}>
                Let it go on again in Runs
              </Link>
            ) : null}
          </Section>
        ) : null}

        {selectedConflict ? (
          <Section
            title={selectedConflict.title}
            actions={
              <StatusPill
                tone={workWords(selectedConflict.status).mark}
                label={workWords(selectedConflict.status).label}
              />
            }
          >
            <div className="flex items-center gap-3 pt-1 pb-3">
              <b className="font-cond text-count leading-6 font-semibold">{selectedConflict.leftLabel}</b>
              <i aria-hidden="true" className="h-[3px] min-w-6 flex-1 bg-status-degraded-line" />
              <b className="font-cond text-count leading-6 font-semibold">{selectedConflict.rightLabel}</b>
            </div>
            <p className="text-(--text-secondary)">{selectedConflict.description}</p>
            <ul className="pt-2 text-note">
              {selectedConflict.affectedMetricRows.map((row) => (
                <li key={row} className="border-b border-rule py-2 last:border-b-0">
                  {row}
                </li>
              ))}
            </ul>
            {selectedConflict.resolutionSummary ? <p>{selectedConflict.resolutionSummary}</p> : null}
            <div className="flex flex-wrap items-center gap-3 pt-3">
              <ConsoleButton
                disabled={busyAction !== null || selectedConflict.status === "comparing"}
                onClick={() => void handleCreateSamplingComparison(selectedConflict)}
              >
                {selectedConflict.status === "comparing" ? "An agent is on it" : "Put an agent on it"}
              </ConsoleButton>
              <span className="text-note text-muted-foreground">
                {selectedConflict.comparisonTaskId ? (
                  <Id>{selectedConflict.comparisonTaskId}</Id>
                ) : (
                  "Both answers stay until someone compares them."
                )}
              </span>
            </div>
          </Section>
        ) : (
          <Section title="Do they agree?">
            <p className="text-(--text-secondary)">
              Nobody has found anything that another one contradicts. If they do, both answers stay
              here until someone compares them.
            </p>
          </Section>
        )}

        <Section title="This run" actions={<StatusPill tone={run.mark} label={run.label} />}>
          <p className="text-[17px] leading-[25px] text-pretty">{board.objective}</p>
          {share === null ? null : (
            <Bar
              label="Questions"
              value={`${board.queryBudgetUsed} of ${board.queryBudgetLimit}`}
              share={share}
            />
          )}
          <Bar
            label="Finished"
            value={`${done} of ${board.streams.length}`}
            share={done / board.streams.length}
          />
          <Facts
            className="pt-4 text-note"
            items={[
              { label: "Best reading", value: board.incidentCaseId ? board.leadingHypothesisSummary : "" },
              { label: "Incident", value: board.incidentCaseId },
              { label: "Looks at", value: board.scope?.application },
              { label: "Taken at", value: board.snapshotLabel },
              {
                label: "Given more",
                value: board.continuationCount === 0 ? "Never" : board.continuationCount === 1 ? "Once" : `${board.continuationCount} times`,
              },
              { label: "Corrections", value: scored ? `${scores?.operatorCorrectionBurdenScore.toFixed(2)} a finding` : "Not scored" },
              { label: "Clicks to proof", value: scored ? String(scores?.evidenceRetrievalClicks) : "" },
            ].filter((item) => item.value)}
          />
          <p className="pt-4 text-note text-muted-foreground">{board.budgetNotice}</p>
        </Section>
      </div>
    </div>
  )
}

const placeOf = ({ namespace, project }: SpecialistWorkStream) =>
  project && project !== namespace ? `${project} (${namespace})` : namespace

function byProject(streams: SpecialistWorkStream[]): [place: string, names: string[]][] {
  const places = new Map<string, string[]>()
  for (const stream of streams) places.set(placeOf(stream), [...(places.get(placeOf(stream)) ?? []), stream.taskTitle])
  return [...places].sort(([a], [b]) => a.localeCompare(b))
}

const nameSome = (names: string[], most = 5) =>
  names.length > most ? `${names.slice(0, most).join(", ")} and ${names.length - most} more` : names.join(", ")

/** The second look before something reaches several runs, or can't be taken back. */
function AskFirst({
  title,
  yes,
  no,
  tone,
  busy,
  onYes,
  onNo,
  className,
  children,
}: {
  title: string
  yes: string
  no: string
  tone: "primary" | "destructive"
  busy: boolean
  onYes: () => void
  onNo: () => void
  className?: string
  children: React.ReactNode
}) {
  const panel = useRef<HTMLDivElement>(null)
  useEffect(() => panel.current?.focus(), [])
  return (
    <div
      ref={panel}
      role="group"
      aria-label={title}
      tabIndex={-1}
      className={cn("grid gap-2 border-t border-rule pt-3.5 outline-none", className)}
    >
      <p className="font-cond text-count leading-6 font-semibold wrap-anywhere">{title}</p>
      {children}
      <div className="mt-1.5 flex flex-wrap gap-2.5">
        <ConsoleButton tone={tone} disabled={busy} onClick={onYes}>
          {yes}
        </ConsoleButton>
        <ConsoleButton tone="quiet" disabled={busy} onClick={onNo}>
          {no}
        </ConsoleButton>
      </div>
    </div>
  )
}

function Bar({ label, value, share }: { label: string; value: string; share: number }) {
  return (
    <div className="pt-3">
      <p className="flex justify-between text-note">
        {label}
        <b className="font-medium tabular-nums">{value}</b>
      </p>
      <div aria-hidden="true" className="mt-1.5 h-1.5 bg-inset">
        <div className="h-full bg-line" style={{ width: `${Math.min(1, share) * 100}%` }} />
      </div>
    </div>
  )
}

"use client"

import { useCallback, useEffect, useMemo, useState } from "react"
import { createPromiseClient } from "@connectrpc/connect"
import { WorkflowPlatformService } from "@/gen/paprika/workflows/v1/workflows_connect"
import type {
  AgentTaskDetail,
  AgentTaskSummary,
  EvaluateAgentFixtureResponse,
} from "@/gen/paprika/workflows/v1/workflows_pb"
import { LineState } from "@/components/line/line-state"
import { PageHead } from "@/components/line/page-head"
import { Section } from "@/components/line/section"
import { ConsoleButton } from "@/components/ui/console-button"
import { StatusPill } from "@/components/ui/status-chip"
import { createTransport } from "@/lib/transport"
import { cn } from "@/lib/utils"

import { AgentBudget, BudgetMark } from "./agent-budget"
import {
  AGENT_TESTS,
  AgentCalls,
  AgentIdeas,
  AgentSources,
  AgentTerms,
  AgentTests,
} from "./agent-facts"
import { agentsSentence, taskWords } from "./agent-model"
import { Notice } from "./page-bits"
import { ViewTabs } from "./view-tabs"

export interface BoundedAgentClient {
  listAgentTasks: (req: {
    namespace?: string
    project?: string
    status?: string
  }) => Promise<{
    tasks: AgentTaskSummary[]
    allowlistBoundaryNote: string
    evidenceHonestyNote: string
  }>
  getAgentTask: (req: {
    namespace?: string
    project?: string
    taskId: string
  }) => Promise<{
    task?: AgentTaskDetail
    allowlistBoundaryNote: string
    evidenceHonestyNote: string
  }>
  continueAgentTask: (req: {
    namespace?: string
    project?: string
    taskId: string
    reason?: string
    additionalBudgets?: {
      maxDurationSeconds?: number
      maxToolQueries?: number
      maxModelCalls?: number
      maxIterations?: number
    }
    newObjective?: string
  }) => Promise<{ task?: AgentTaskDetail }>
  cancelAgentTask: (req: {
    namespace?: string
    project?: string
    taskId: string
    reason?: string
  }) => Promise<{ task?: AgentTaskDetail }>
  evaluateAgentFixture: (req: {
    namespace?: string
    project?: string
    scenario: string
  }) => Promise<EvaluateAgentFixtureResponse>
}

function defaultClient(): BoundedAgentClient {
  return createPromiseClient(WorkflowPlatformService, createTransport()) as unknown as BoundedAgentClient
}

type Tab = "ideas" | "sources" | "calls" | "tests"

const MORE = { maxToolQueries: 2, maxModelCalls: 2, maxIterations: 3, maxDurationSeconds: 60 }

/** Agents at work: what each was asked, what it has left, and what it says. */
export function AgentTaskWorkbench({
  namespace = "paprika-system",
  project = "default",
  client: injectedClient,
}: {
  namespace?: string
  project?: string
  client?: BoundedAgentClient
}) {
  const api = useMemo(() => injectedClient ?? defaultClient(), [injectedClient])

  const [tasks, setTasks] = useState<AgentTaskSummary[]>([])
  const [selectedTaskId, setSelectedTaskId] = useState<string>("")
  const [taskDetail, setTaskDetail] = useState<AgentTaskDetail | null>(null)
  const [example, setExample] = useState<string>("")
  const [results, setResults] = useState<Record<string, EvaluateAgentFixtureResponse>>({})
  const [tab, setTab] = useState<Tab>("ideas")
  const [allowlistNote, setAllowlistNote] = useState(
    "Whatever a tool or a page says, an agent can't use more than its list and its limits."
  )
  const [honestyNote, setHonestyNote] = useState(
    "A source that is gone or old is always named. Finding nothing is never read as all clear."
  )
  const [banner, setBanner] = useState<{ tone: "good" | "warn" | "fail"; text: string } | null>(null)
  const [busy, setBusy] = useState(false)
  const [loading, setLoading] = useState(true)
  const [error, setError] = useState<string | null>(null)
  const [loadFailed, setLoadFailed] = useState(false)

  const runFixtureScenario = useCallback(
    async (scenario: string) => {
      setBusy(true)
      setBanner(null)
      setError(null)
      try {
        const res = await api.evaluateAgentFixture({ namespace, project, scenario })
        setResults((previous) => ({ ...previous, [scenario]: res }))
        setExample(scenario)
        setTaskDetail(res.task ?? null)
        setSelectedTaskId("")
      } catch (err) {
        setError(err instanceof Error ? err.message : "The test did not run")
      } finally {
        setBusy(false)
      }
    },
    [api, namespace, project]
  )

  const init = useCallback(
    async (stillWanted: () => boolean = () => true) => {
      let firstId = ""
      try {
        const listRes = await api.listAgentTasks({ namespace, project })
        if (!stillWanted()) return
        setTasks(listRes.tasks)
        if (listRes.allowlistBoundaryNote) setAllowlistNote(listRes.allowlistBoundaryNote)
        if (listRes.evidenceHonestyNote) setHonestyNote(listRes.evidenceHonestyNote)
        setLoading(false)
        setLoadFailed(false)
        setError(null)
        firstId = listRes.tasks[0]?.taskId ?? ""
      } catch (err) {
        if (!stillWanted()) return
        setLoading(false)
        setLoadFailed(true)
        setError(err instanceof Error ? err.message : "Failed to load bounded agent tasks")
        return
      }
      if (!firstId) return
      setSelectedTaskId(firstId)
      try {
        const det = await api.getAgentTask({ namespace, project, taskId: firstId })
        if (stillWanted() && det.task) setTaskDetail(det.task)
      } catch (err) {
        if (stillWanted()) setError(err instanceof Error ? err.message : "Failed to load agent task")
      }
    },
    [api, namespace, project]
  )

  useEffect(() => {
    let wanted = true
    void (async () => init(() => wanted))()
    return () => {
      wanted = false
    }
  }, [init])

  const handleSelectPersistedTask = async (taskId: string) => {
    setSelectedTaskId(taskId)
    setExample("")
    setBanner(null)
    setError(null)
    try {
      const res = await api.getAgentTask({ namespace, project, taskId })
      if (res.task) setTaskDetail(res.task)
    } catch (err) {
      setError(err instanceof Error ? err.message : "Failed to load agent task")
    }
  }

  const handleContinueTask = async () => {
    if (!taskDetail || !selectedTaskId) return
    setBusy(true)
    setBanner(null)
    try {
      const res = await api.continueAgentTask({
        namespace,
        project,
        taskId: selectedTaskId,
        reason: "Grant additional bounded budget from console",
        additionalBudgets: MORE,
      })
      if (res.task) {
        setTaskDetail(res.task)
        setBanner({
          tone: "good",
          text: `It has ${MORE.maxToolQueries} more questions. It has used ${res.task.accounting?.spentToolQueries ?? 0} of ${res.task.accounting?.totalToolQueries ?? 0}.`,
        })
      }
    } catch (err) {
      setBanner({ tone: "fail", text: err instanceof Error ? err.message : "Failed to continue agent task" })
    } finally {
      setBusy(false)
    }
  }

  const handleCancelTask = async () => {
    if (!taskDetail || !selectedTaskId) return
    setBusy(true)
    setBanner(null)
    try {
      const res = await api.cancelAgentTask({
        namespace,
        project,
        taskId: selectedTaskId,
        reason: "Cancelled by operator in console",
      })
      if (res.task) {
        setTaskDetail(res.task)
        setBanner({ tone: "warn", text: "It is stopped. What it found is kept." })
      }
    } catch (err) {
      setBanner({ tone: "fail", text: err instanceof Error ? err.message : "Failed to cancel agent task" })
    } finally {
      setBusy(false)
    }
  }

  const test = AGENT_TESTS.find((item) => item.id === example)
  const words = taskDetail ? taskWords(taskDetail.status) : null
  const over = taskDetail ? ["completed", "cancelled", "failed"].includes(taskDetail.status) : true
  const tests = (
    <AgentTests
      results={results}
      open={example}
      busy={busy}
      onRun={(scenario) => void runFixtureScenario(scenario)}
    />
  )

  return (
    <div>
      <PageHead
        title="Agents"
        say={
          loading || loadFailed
            ? undefined
            : tasks.length > 0
              ? agentsSentence(tasks)
              : "No agent is working here."
        }
        line={false}
        actions={
          taskDetail && selectedTaskId ? (
            <>
              {over ? null : (
                <ConsoleButton disabled={busy} onClick={() => void handleCancelTask()}>
                  Stop, keep what it has
                </ConsoleButton>
              )}
              <ConsoleButton
                tone={taskDetail.status === "budget_exhausted" ? "primary" : "secondary"}
                disabled={busy}
                onClick={() => void handleContinueTask()}
              >
                Give it {MORE.maxToolQueries} more questions
              </ConsoleButton>
            </>
          ) : null
        }
      />

      {loading ? (
        <LineState kind="loading" title="Reading the agents" className="mt-6" />
      ) : loadFailed ? (
        <LineState
          kind="error"
          title="The agents did not load."
          className="mt-6"
          action={<ConsoleButton onClick={() => void init()}>Try again</ConsoleButton>}
        >
          {error}
        </LineState>
      ) : (
        <>
          {test ? (
            <Notice className="flex flex-wrap items-center gap-x-4 gap-y-2 pt-4">
              <span>
                <b className="font-semibold text-foreground">This is an example: {test.label.toLowerCase()}.</b>{" "}
                It is made up and played with recorded answers.
              </span>
              <ConsoleButton
                onClick={() => {
                  setExample("")
                  setTaskDetail(null)
                  if (tasks.length > 0) void handleSelectPersistedTask(tasks[0].taskId)
                }}
              >
                Close the example
              </ConsoleButton>
            </Notice>
          ) : null}
          {taskDetail ? (
            <AgentBudget task={taskDetail} />
          ) : tasks.length === 0 ? (
            <LineState kind="empty" title="No task yet" className="mt-6">
              A workflow gives an agent a task when one of its steps asks for it. What it may use,
              what it found and what it has left show up here.
            </LineState>
          ) : error ? null : (
            <LineState kind="loading" title="Reading the task" className="mt-6" />
          )}

          {banner ? (
            <Notice tone={banner.tone} className="pt-3 font-medium">
              {banner.text}
            </Notice>
          ) : null}
          {error ? (
            <Notice tone="fail" className="pt-3">
              {error}
            </Notice>
          ) : null}

          <div
            className={cn(
              "mt-8 grid items-start gap-x-10 gap-y-9",
              taskDetail
                ? "lg:grid-cols-2 xl:grid-cols-[minmax(0,23fr)_minmax(0,23fr)_minmax(0,18fr)]"
                : "max-w-2xl",
            )}
          >
            {tasks.length > 0 ? (
              <Section title={tasks.length === 1 ? "One task" : `${tasks.length} tasks`}>
                <ul aria-label="Tasks">
                  {tasks.map((item) => {
                    const state = taskWords(item.status)
                    const on = selectedTaskId === item.taskId
                    return (
                      <li key={item.taskId} className="border-b border-rule last:border-b-0">
                        <button
                          type="button"
                          aria-pressed={on}
                          title={item.taskId}
                          onClick={() => void handleSelectPersistedTask(item.taskId)}
                          className="group flex min-h-[62px] w-full cursor-pointer flex-wrap items-center gap-x-3.5 gap-y-1 py-2 text-left"
                        >
                          <span className="min-w-0 flex-1 basis-40">
                            <b
                              className={cn(
                                "font-cond text-count leading-6 font-semibold underline-offset-4 group-hover:underline",
                                on && "underline decoration-[3px]",
                              )}
                            >
                              {item.objective || item.taskId}
                            </b>
                            <span className="block text-note text-muted-foreground">
                              {item.spentToolQueries} of {item.totalToolQueries} questions,{" "}
                              {item.hypothesisCount} {item.hypothesisCount === 1 ? "idea" : "ideas"}
                            </span>
                          </span>
                          <BudgetMark spent={item.spentToolQueries} total={item.totalToolQueries} />
                          <span className="w-24 flex-none">
                            <StatusPill tone={state.mark} label={state.label} />
                          </span>
                        </button>
                      </li>
                    )
                  })}
                </ul>
              </Section>
            ) : (
              <Section title="Safety tests">{tests}</Section>
            )}

            {taskDetail ? (
              <section
                aria-label="What the agent found"
                className="min-w-0 border-t-2 border-line pt-1"
              >
                <ViewTabs
                  label="What the agent found"
                  tabs={[
                    { value: "ideas" as const, label: "Ideas", count: taskDetail.hypotheses.length },
                    { value: "sources" as const, label: "Sources", count: taskDetail.sources.length },
                    { value: "calls" as const, label: "Calls", count: taskDetail.toolCalls.length },
                    ...(tasks.length > 0
                      ? [{ value: "tests" as const, label: "Safety tests", count: AGENT_TESTS.length }]
                      : []),
                  ]}
                  value={tab}
                  onValueChange={setTab}
                  className="mb-1 gap-5"
                />
                {tab === "ideas" ? <AgentIdeas task={taskDetail} /> : null}
                {tab === "sources" ? <AgentSources task={taskDetail} notice={honestyNote} /> : null}
                {tab === "calls" ? <AgentCalls task={taskDetail} notice={allowlistNote} /> : null}
                {tab === "tests" ? tests : null}
              </section>
            ) : null}

            {taskDetail && words ? (
              <Section
                title="What it says"
                actions={<StatusPill tone={words.mark} label={words.label} />}
                className="lg:max-xl:col-span-2"
              >
                <p className="text-[17px] leading-[25px] text-pretty">
                  {taskDetail.conclusion || "Nothing yet."}
                </p>
                <AgentTerms task={taskDetail} />
              </Section>
            ) : null}
          </div>
        </>
      )}
    </div>
  )
}

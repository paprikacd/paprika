"use client"

import { useRef } from "react"

import type { AgentTaskDetail } from "@/gen/paprika/workflows/v1/workflows_pb"
import { useLineEntry } from "@/components/line/line-link"
import { Station } from "@/components/line/station"
import { cn } from "@/lib/utils"

import { callWords, callsToName, placeCalls, reachedAt, shareUsed, taskWords } from "./agent-model"

const HEIGHT = 270
const MIDDLE = 144
const DEPTH = 86

/**
 * What the agent has left: questions above the line, model calls below it. The
 * ground narrows as it spends, and the wall at the end is its last round.
 */
export function AgentBudget({ task }: { task: AgentTaskDetail }) {
  const ref = useRef<HTMLDivElement>(null)
  useLineEntry(ref)
  const spent = task.accounting
  const placed = placeCalls(task.toolCalls, spent)
  const named = callsToName(placed)
  const reached = reachedAt(spent, placed)
  const words = taskWords(task.status)
  const x = reached * 1000
  const questions = DEPTH * (1 - shareUsed(spent?.spentToolQueries ?? 0, spent?.totalToolQueries ?? 0))
  const models = DEPTH * (1 - shareUsed(spent?.spentModelCalls ?? 0, spent?.totalModelCalls ?? 0))
  const top = `M0 ${MIDDLE - DEPTH}L${x} ${MIDDLE - questions}`
  const bottom = `M0 ${MIDDLE + DEPTH}L${x} ${MIDDLE + models}`
  const percent = (at: number) => `${at * 100}%`

  return (
    <div
      role="group"
      aria-label={`What ${task.taskId} has used`}
      className="flex flex-col pt-3 lg:-ml-2 lg:flex-row"
    >
      <div className="relative flex gap-8 pb-3 lg:w-[120px] lg:flex-none lg:pb-0 lg:pl-2">
        <div
          ref={ref}
          aria-hidden="true"
          data-line-entry
          className="absolute inset-x-0 hidden h-[5px] bg-line lg:block"
          style={{ top: MIDDLE - 2.5 }}
        />
        <Used
          spent={spent?.spentToolQueries}
          total={spent?.totalToolQueries}
          unit="questions"
          className="lg:absolute lg:top-[52px]"
        />
        <Used
          spent={spent?.spentModelCalls}
          total={spent?.totalModelCalls}
          unit="model calls"
          className="lg:absolute lg:top-[200px]"
        />
        <Limits task={task} className="lg:hidden" />
      </div>

      <div className="relative w-full min-w-0 flex-none lg:w-auto lg:flex-1" style={{ height: HEIGHT }}>
        <svg
          aria-hidden="true"
          viewBox={`0 0 1000 ${HEIGHT}`}
          preserveAspectRatio="none"
          fill="none"
          className="absolute inset-0 size-full"
        >
          <path
            className="fill-inset"
            d={`${top}H1000V${MIDDLE + models}H${x}L0 ${MIDDLE + DEPTH}Z`}
          />
          {[top, bottom].map((d) => (
            <path key={d} d={d} className="stroke-line" strokeWidth={2} vectorEffect="non-scaling-stroke" />
          ))}
          <path
            d={`M${x} ${MIDDLE - questions}H1000M${x} ${MIDDLE + models}H1000`}
            className="stroke-ahead"
            strokeWidth={2}
            strokeDasharray="2 5"
            vectorEffect="non-scaling-stroke"
          />
          {named.map(({ call, at }) => (
            <path
              key={call.callId}
              d={`M${at * 1000} 42V${MIDDLE}`}
              className="stroke-rule-strong max-sm:hidden"
              strokeWidth={1}
              vectorEffect="non-scaling-stroke"
            />
          ))}
        </svg>
        <span
          aria-hidden="true"
          className="absolute inset-x-0 border-t-[5px] border-dotted border-ahead"
          style={{ top: MIDDLE - 2.5 }}
        />
        <span
          aria-hidden="true"
          className="absolute left-0 h-[5px] bg-line"
          style={{ top: MIDDLE - 2.5, width: percent(reached) }}
        />
        <span
          aria-hidden="true"
          className="absolute right-0 w-0.5 bg-line"
          style={{ top: MIDDLE - DEPTH, height: DEPTH * 2 }}
        />
        {placed.map(({ call, at }) => (
          <span
            key={call.callId}
            className="absolute -translate-1/2"
            style={{ left: percent(at), top: MIDDLE }}
          >
            <Station
              state={callWords(call.status).mark === "healthy" ? "done" : "warn"}
              className="size-3 border-[3px]"
            />
          </span>
        ))}
        <span
          className="absolute -translate-1/2"
          style={{ left: percent(Math.min(reached, 0.985)), top: MIDDLE }}
        >
          <Station state={words.station} className="size-[22px]" />
        </span>
        {named.map(({ call, at }) => {
          const said = callWords(call.status)
          return (
            <p
              key={call.callId}
              title={call.blockedReason || call.targetRef || undefined}
              className={cn(
                "absolute top-0 hidden w-[20%] text-note leading-4 text-muted-foreground sm:block",
                at > 0.8 && "text-right",
              )}
              style={at > 0.8 ? { right: percent(1 - at) } : { left: percent(at) }}
            >
              <b
                className={cn(
                  "block truncate font-cond text-name leading-[18px] font-semibold",
                  said.mark === "healthy" ? "text-foreground" : "text-status-degraded-text",
                )}
              >
                {call.actionId}
              </b>
              {said.label}
            </p>
          )
        })}
      </div>

      <Limits task={task} className="hidden w-[112px] flex-none pt-[118px] pl-4 lg:block" />
    </div>
  )
}

function Used({
  spent,
  total,
  unit,
  className,
}: {
  spent: number | undefined
  total: number | undefined
  unit: string
  className?: string
}) {
  return (
    <p className={cn("text-note leading-5 text-(--text-secondary)", className)}>
      <b className="block font-cond text-[18px] leading-5 font-semibold text-foreground">
        {total ? `${spent ?? 0} of ${total}` : "No limit given"}
      </b>
      {unit}
    </p>
  )
}

function Limits({ task, className }: { task: AgentTaskDetail; className?: string }) {
  const spent = task.accounting
  if (!spent) return null
  return (
    <p className={cn("text-note leading-5 text-(--text-secondary)", className)}>
      <b className="block font-cond text-[18px] leading-5 font-semibold text-foreground">
        Round {spent.spentIterations} of {spent.totalIterations}
      </b>
      {spent.spentDurationSeconds} of {spent.totalDurationSeconds} s
    </p>
  )
}

/** The same drawing, small, for a list: how far in, and how much is left. */
export function BudgetMark({ spent, total }: { spent: number; total: number }) {
  const used = shareUsed(spent, total)
  const x = used * 90
  const left = 12 * (1 - used)
  return (
    <svg aria-hidden="true" viewBox="0 0 90 28" className="h-7 w-[90px] flex-none">
      <path
        className="fill-ahead"
        d={`M0 2L${x} ${14 - left}H90V${14 + left}H${x}L0 26Z`}
      />
      <path className="stroke-line" strokeWidth={3} d={`M0 14H${Math.max(x, 3)}`} />
    </svg>
  )
}

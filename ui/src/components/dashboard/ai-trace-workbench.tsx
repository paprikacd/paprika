"use client"

import { useCallback, useMemo, useRef, useState } from "react"
import { createPromiseClient } from "@connectrpc/connect"

import { IntelligenceService } from "@/gen/paprika/intelligence/v1/intelligence_connect"
import type { AIWorkloadSpan, AIWorkloadTraceWorkspace } from "@/gen/paprika/intelligence/v1/intelligence_pb"
import { useLineEntry } from "@/components/line/line-link"
import { LineState } from "@/components/line/line-state"
import { PageHead } from "@/components/line/page-head"
import { Facts, Section } from "@/components/line/section"
import { StatusPill } from "@/components/ui/status-chip"
import { createTransport } from "@/lib/transport"
import { cn } from "@/lib/utils"

import { Id, plainWords, TABLE_CELL, TABLE_HEAD } from "./page-bits"
import { ReadState, useRead } from "./use-read"
import { ViewTabs } from "./view-tabs"

const STAGES: Record<string, string> = {
  retrieval: "Looks it up",
  model_call: "Asks the model",
  tool_exec: "Uses a tool",
}

const stage = (kind: string) => STAGES[kind] ?? plainWords(kind)
const dollars = (amount: number) => `$${amount.toFixed(4)}`

/**
 * Where each step falls when they are laid end to end. The trace says how long
 * each took and not when it began, so this is their order, not a clock.
 */
export function stairs(spans: readonly AIWorkloadSpan[]): { span: AIWorkloadSpan; from: number; share: number }[] {
  const total = spans.reduce((sum, span) => sum + Math.max(0, span.latencyMs), 0)
  let at = 0
  return spans.map((span) => {
    const share = total > 0 ? Math.max(0, span.latencyMs) / total : 0
    const from = at
    at += share
    return { span, from, share }
  })
}

/** One answer of an AI application, step by step: time, cost and how good it was. */
export function AIWorkloadTraceWorkbench({ namespace, project }: { namespace: string; project: string }) {
  const client = useMemo(() => createPromiseClient(IntelligenceService, createTransport()), [])
  const read = useCallback(
    async () => (await client.getAIWorkloadTraceFixture({ namespace, project })).workspace,
    [client, namespace, project]
  )
  const { value: workspace, loading, error, reload } = useRead(read, "Failed to load AI workload trace")
  const [picked, setPicked] = useState("")
  const [tab, setTab] = useState<"step" | "kept">("step")

  if (!workspace) {
    return (
      <>
        <PageHead title="AI traces" line={false} />
        <ReadState what="the AI traces" loading={loading} error={error} onRetry={() => void reload()} />
      </>
    )
  }

  if (workspace.spans.length === 0) {
    return (
      <>
        <PageHead title="AI traces" say="No AI application sends its traces here yet." line={false} />
        <LineState kind="empty" title="No trace yet" className="mt-6">
          When an application that calls a model sends its OpenTelemetry traces, each answer is
          drawn here step by step: how long it took, what it cost and how good it was. What was
          asked is not kept.
        </LineState>
        <div className="grid gap-x-10 gap-y-9 pt-10 lg:grid-cols-2">
          <Section title="What is missing">
            <Gaps workspace={workspace} />
          </Section>
          <Section title="What we keep">
            <Kept workspace={workspace} />
          </Section>
        </div>
      </>
    )
  }

  const span = workspace.spans.find((item) => item.spanId === picked) ?? workspace.spans[0]
  const seconds = workspace.totalLatencyMs / 1000

  return (
    <div>
      <PageHead
        title={workspace.totalLatencyMs > 0 ? `${seconds.toFixed(2)} seconds to answer` : "One answer"}
        say={
          <>
            {workspace.application || "An application"}, in {workspace.spans.length}{" "}
            {workspace.spans.length === 1 ? "step" : "steps"}. It cost{" "}
            {workspace.costAvailable ? dollars(workspace.billedCostUsd) : "an amount nobody reported"}, and{" "}
            {workspace.evalAvailable
              ? `sticks to the facts at ${workspace.evalScore.toFixed(2)} of 1.`
              : "it has not been scored."}
          </>
        }
        line={false}
      />

      <Steps workspace={workspace} selected={span.spanId} onSelect={setPicked} />
      <p className="pt-3 text-note text-muted-foreground">
        Each step is as long as it took. The trace does not say when each began, so they are drawn
        one after another.
      </p>

      <div className="mt-7 grid items-start gap-x-10 gap-y-9 xl:grid-cols-[minmax(0,3fr)_minmax(0,2fr)]">
        <Section title="One version beside another">
          <CohortTable workspace={workspace} />
        </Section>
        <section aria-label="About this answer" className="min-w-0 border-t-2 border-line pt-1">
          <ViewTabs
            label="About this answer"
            tabs={[
              { value: "step", label: "This step" },
              { value: "kept", label: "What we keep" },
            ]}
            value={tab}
            onValueChange={setTab}
            className="mb-1"
          />
          {tab === "step" ? (
            <Facts
              className="pt-2"
              items={[
                { label: "Step", value: <Id>{span.name}</Id> },
                { label: "Does", value: stage(span.stageKind) },
                { label: "Took", value: `${span.latencyMs} ${span.latencyUnit}` },
                { label: "Called by", value: workspace.spans.find((item) => item.spanId === span.parentSpanId)?.name || "The request itself" },
                { label: "Model", value: span.modelRevision },
                { label: "Prompt", value: span.promptRevision },
                { label: "Runs on", value: span.servingRevision },
                { label: "Tokens", value: span.usageAvailable ? `${span.inputTokens} in, ${span.outputTokens} out` : "Not reported" },
                { label: "Cost", value: span.costAvailable ? dollars(span.billedCostUsd) : "Not billed" },
                { label: "Score", value: span.evalAvailable ? span.evalLabel || span.evalScore.toFixed(2) : "Not scored" },
                { label: "Trace", value: <Id>{workspace.traceId}</Id> },
              ].filter((item) => item.value)}
            />
          ) : (
            <>
              <Kept workspace={workspace} />
              <h3 className="pt-5 pb-1 font-cond text-count leading-6 font-semibold">What is missing</h3>
              <Gaps workspace={workspace} />
            </>
          )}
        </section>
      </div>
    </div>
  )
}

function Steps({
  workspace,
  selected,
  onSelect,
}: {
  workspace: AIWorkloadTraceWorkspace
  selected: string
  onSelect: (id: string) => void
}) {
  const ref = useRef<HTMLDivElement>(null)
  useLineEntry(ref)
  const steps = stairs(workspace.spans)
  const figure = cn(TABLE_CELL, "text-right whitespace-nowrap tabular-nums max-md:hidden")
  return (
    <div className="relative mt-4 lg:-ml-2">
      <div
        ref={ref}
        aria-hidden="true"
        data-line-entry
        className="absolute top-[72px] left-0 h-[5px] w-2 bg-line max-lg:hidden"
      />
      <table className="w-full table-fixed border-collapse">
        <thead>
          <tr>
            <th scope="col" className={cn(TABLE_HEAD, "lg:pl-2")}>
              Step
            </th>
            <th scope="col" className={cn(TABLE_HEAD, "w-[116px] text-right max-md:hidden")}>
              Tokens in, out
            </th>
            <th scope="col" className={cn(TABLE_HEAD, "w-[92px] text-right max-md:hidden")}>
              Cost
            </th>
            <th scope="col" className={cn(TABLE_HEAD, "w-[116px] pr-0 text-right max-md:hidden")}>
              Sticks to facts
            </th>
          </tr>
        </thead>
        <tbody>
          {steps.map(({ span, from, share }, index) => {
            const on = span.spanId === selected
            const end = from + share
            // The last ones have no room to the right: their name goes under the bar.
            const late = from > 0.75
            return (
              <tr key={span.spanId}>
                <th scope="row" className={cn(
                    "relative h-[66px] p-0 text-left font-normal",
                    late && index === steps.length - 1 && "h-[88px]",
                  )}>
                  <div aria-hidden="true" className="absolute inset-x-0 top-[36px] h-[5px]">
                    <span
                      className={cn(
                        "absolute h-[5px]",
                        index === steps.length - 1 ? "bg-live" : "bg-line",
                      )}
                      style={{ left: `${from * 92}%`, width: `${share * 92}%`, minWidth: 5 }}
                    />
                    {index < steps.length - 1 ? (
                      <span
                        className="absolute top-0 h-[71px] w-[5px] bg-line"
                        style={{ left: `calc(${end * 92}% - 5px)` }}
                      />
                    ) : null}
                  </div>
                  <button
                    type="button"
                    aria-pressed={on}
                    onClick={() => onSelect(span.spanId)}
                    className={cn(
                      "group absolute min-h-[34px] max-w-full cursor-pointer whitespace-nowrap pointer-coarse:min-h-11",
                      late ? "top-[40px] min-h-6 text-right" : "top-0",
                    )}
                    style={late ? { right: `${(1 - end) * 92 + 8}%` } : { left: `calc(${from * 92}% + 8px)` }}
                  >
                    <b
                      className={cn(
                        "font-cond text-count leading-6 font-semibold underline-offset-4 group-hover:underline",
                        on && "underline decoration-[3px]",
                      )}
                    >
                      {stage(span.stageKind)}
                    </b>{" "}
                    <span className="text-note text-(--text-secondary)">
                      {span.latencyMs} {span.latencyUnit}
                    </span>
                  </button>
                </th>
                <td className={figure}>
                  {span.usageAvailable ? `${span.inputTokens}, ${span.outputTokens}` : "Not reported"}
                </td>
                <td className={figure}>{span.costAvailable ? dollars(span.billedCostUsd) : "Not billed"}</td>
                <td className={cn(figure, "pr-0")}>
                  {span.evalAvailable ? span.evalScore.toFixed(2) : "Not scored"}
                </td>
              </tr>
            )
          })}
        </tbody>
        <tfoot>
          <tr className="border-t border-rule-strong">
            <th scope="row" className={cn(TABLE_CELL, "text-left font-normal lg:pl-2")}>
              All together
            </th>
            <td className={figure} />
            <td className={cn(figure, "font-cond text-count font-semibold text-foreground")}>
              {workspace.costAvailable ? dollars(workspace.billedCostUsd) : "Not billed"}
            </td>
            <td className={cn(figure, "pr-0 font-cond text-count font-semibold text-foreground")}>
              {workspace.evalAvailable ? workspace.evalScore.toFixed(2) : "Not scored"}
            </td>
          </tr>
        </tfoot>
      </table>
    </div>
  )
}

function CohortTable({ workspace }: { workspace: AIWorkloadTraceWorkspace }) {
  if (workspace.cohortComparisons.length === 0) {
    return <p className="text-(--text-secondary)">There is no second version to hold it against.</p>
  }
  const cell = cn(TABLE_CELL, "text-right whitespace-nowrap tabular-nums")
  return (
    <div className="overflow-x-auto">
      <table className="w-full">
        <thead>
          <tr className="border-b border-rule-strong">
            <th scope="col" className={TABLE_HEAD}>Version</th>
            <th scope="col" className={cn(TABLE_HEAD, "text-right")}>Slowest 5%</th>
            <th scope="col" className={cn(TABLE_HEAD, "text-right")}>Cost of one</th>
            <th scope="col" className={cn(TABLE_HEAD, "text-right")}>Sticks to facts</th>
          </tr>
        </thead>
        <tbody>
          {workspace.cohortComparisons.map((row) => (
            <tr key={row.cohortLabel} className="border-b border-rule last:border-b-0">
              <th scope="row" className={cn(TABLE_CELL, "text-left font-normal")}>
                <b className="block font-medium text-foreground">{row.cohortLabel}</b>
                <span className="text-note text-muted-foreground">{row.requestCount} requests</span>
              </th>
              <td className={cell}>{row.latencyP95Ms} ms</td>
              <td className={cell}>
                {row.costCoveragePct > 0 ? (
                  <>
                    {dollars(row.avgCostUsd)}
                    <span className="block text-note text-muted-foreground">{row.costCoveragePct}% billed</span>
                  </>
                ) : (
                  "Not billed"
                )}
              </td>
              <td className={cell}>
                {row.evalCoveragePct > 0 ? (
                  <>
                    {row.evalScoreAvg.toFixed(2)}
                    <span className="block text-note text-muted-foreground">{row.evalCoveragePct}% scored</span>
                  </>
                ) : (
                  "Not scored"
                )}
              </td>
            </tr>
          ))}
        </tbody>
      </table>
    </div>
  )
}

function Kept({ workspace }: { workspace: AIWorkloadTraceWorkspace }) {
  const policy = workspace.privacyPolicy
  return (
    <div className="pt-1">
      <p className="flex items-baseline gap-4 border-b border-rule pb-2">
        <span className="mr-auto">What was asked and answered</span>
        <StatusPill
          tone={policy?.rawPromptsCaptured ? "degraded" : "healthy"}
          label={policy ? (policy.rawPromptsCaptured ? "Kept" : "Not kept") : "Not known"}
        />
      </p>
      <p className="flex gap-4 border-b border-rule py-2">
        <span className="mr-auto">Everything else is kept for</span>
        <b className="font-medium">{policy ? `${policy.retentionDays} days` : "Not known"}</b>
      </p>
      {policy?.piiRedactionPolicy ? (
        <p className="pt-3 text-(--text-secondary)">{policy.piiRedactionPolicy}</p>
      ) : null}
      <p className="pt-2 text-note text-muted-foreground">
        {workspace.privacyNotice} {workspace.missingMetricNote}
      </p>
    </div>
  )
}

function Gaps({ workspace }: { workspace: AIWorkloadTraceWorkspace }) {
  if (workspace.adapterGaps.length === 0) return <p className="text-(--text-secondary)">Nothing known.</p>
  return (
    <ul>
      {workspace.adapterGaps.map((gap) => (
        <li key={gap} className="border-b border-rule py-2 last:border-b-0">
          {gap}
        </li>
      ))}
    </ul>
  )
}

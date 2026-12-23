"use client"

import { useQuery } from "@tanstack/react-query"
import Link from "next/link"
import { useState } from "react"

import {
  LineEntry,
  Nothing,
  TEXT_LINK,
  Track,
  counted,
  useApplicationSay,
} from "@/components/dashboard/application-parts"
import { LineRule } from "@/components/line/line-link"
import { Facts, Section } from "@/components/line/section"
import { consoleButtonClass } from "@/components/ui/console-button"
import { StatusPill, type MarkTone } from "@/components/ui/status-chip"
import { DataState, PipelineRunOutcome, type Application, type PipelineRunSummary } from "@/gen/paprika/v1/api_pb"
import { applicationClient, applicationQueryKey } from "@/lib/use-application-data"
import { cn } from "@/lib/utils"

import { formatDuration } from "./application-words"
import { commitIsUsable } from "./data-gates"

const PAGE = 6

interface Stretch {
  key: string
  name: string
  ms: number
  kind: "ran" | "failed" | "stopped" | "waited" | "running"
}

/** A run as stretches of time: its steps in the order they started, and the waits between them. */
export function stretchesOf(run: PipelineRunSummary): Stretch[] {
  const steps = [...run.steps]
    .filter((step) => Number(step.startedAtUnixMs) > 0)
    .sort((a, b) => Number(a.startedAtUnixMs - b.startedAtUnixMs))
  const stretches: Stretch[] = []
  let at = Number(run.startedAtUnixMs) || Number(steps[0]?.startedAtUnixMs ?? 0)
  for (const step of steps) {
    const start = Number(step.startedAtUnixMs)
    const ms = Number(step.durationMs)
    if (start - at > 1000) stretches.push({ key: `wait-${step.name}`, name: "Waiting", ms: start - at, kind: "waited" })
    stretches.push({
      key: step.name,
      name: step.name,
      ms,
      kind:
        step.phase === "Failed"
          ? "failed"
          : step.phase === "Running"
            ? "running"
            : step.phase === "Cancelled" || step.phase === "Skipped"
              ? "stopped"
              : "ran",
    })
    at = Math.max(at, start + ms)
  }
  return stretches
}

const isMoving = (run: PipelineRunSummary) =>
  run.outcome === PipelineRunOutcome.UNSPECIFIED && Number(run.finishedAtUnixMs) === 0

function outcome(run: PipelineRunSummary): { tone: MarkTone; label: string } {
  switch (run.outcome) {
    case PipelineRunOutcome.SUCCEEDED:
      return { tone: "healthy", label: "Done" }
    case PipelineRunOutcome.FAILED: {
      const step = run.steps.find((item) => item.phase === "Failed")
      return { tone: "failed", label: step ? `Failed at ${step.name}` : "Failed" }
    }
    case PipelineRunOutcome.CANCELLED:
      return { tone: "pending", label: "Cancelled" }
    default:
      return isMoving(run) ? { tone: "live", label: "Running" } : { tone: "unknown", label: "Unknown" }
  }
}

/** The newest run, against how long the good ones took. */
export function runsSay(runs: readonly PipelineRunSummary[]): string {
  const [newest] = runs
  if (!newest) return "No pipeline run has carried this application yet."
  const good = runs.filter((run) => run.outcome === PipelineRunOutcome.SUCCEEDED && Number(run.durationMs) > 0)
  const usual = good.map((run) => Number(run.durationMs)).sort((a, b) => a - b)[Math.floor(good.length / 2)]
  const took = formatDuration(Number(newest.durationMs))
  const { label } = outcome(newest)
  const first = isMoving(newest)
    ? `Run ${newest.runNumber} is running.`
    : `Run ${newest.runNumber}: ${label.charAt(0).toLowerCase()}${label.slice(1)}${took ? ` after ${took}` : ""}.`
  return usual && good.length > 1 ? `${first} Good runs usually take ${formatDuration(usual)}.` : first
}

/** The pipeline runs that carried this application, each as long as it took. */
export function PipelinesTab({ application }: { application: Application }) {
  const { namespace, name, pipelineRef } = application
  const query = useQuery({
    queryKey: [...applicationQueryKey(namespace, name), "pipeline-runs"],
    staleTime: 30_000,
    queryFn: ({ signal }) =>
      applicationClient.listPipelineRuns({ namespace, application: { namespace, name }, pageSize: PAGE }, { signal }),
  })
  const [picked, setPicked] = useState("")
  const usable = query.data?.state === DataState.OK || query.data?.state === DataState.STALE
  const runs = usable ? (query.data?.runs ?? []) : []
  const selected = runs.find((run) => run.identity?.name === picked) ?? runs[0]
  const longest = Math.max(1, ...runs.map((run) => Number(run.durationMs)))
  useApplicationSay(usable && runs.length ? runsSay(runs) : null)

  if (!selected) {
    return (
      <div>
        <LineRule className="mt-1" />
        <div className="grid gap-x-10 gap-y-8 pt-3 lg:grid-cols-[minmax(0,2.4fr)_minmax(0,1fr)]">
          <Nothing>
            {query.isPending
              ? "Reading its pipeline runs."
              : query.isError || !usable
                ? "The history of its pipeline runs is not available here."
                : "No pipeline run has carried this application yet."}
          </Nothing>
          <PipelineFacts namespace={namespace} pipeline={pipelineRef} />
        </div>
      </div>
    )
  }

  return (
    <div className="grid gap-x-12 gap-y-8 pt-2 lg:grid-cols-[minmax(0,2.4fr)_minmax(0,1fr)]">
      <section aria-label="Runs, newest first" className="min-w-0">
        <ol className="list-none lg:-ml-2">
          {runs.map((run, index) => (
            <Run
              key={run.identity?.name || String(run.runNumber)}
              run={run}
              longest={longest}
              first={index === 0}
              last={index === runs.length - 1}
              selected={run === selected}
              onSelect={() => setPicked(run.identity?.name ?? "")}
            />
          ))}
        </ol>
        <p className="flex flex-wrap items-center justify-between gap-x-5 pt-2 text-note text-muted-foreground lg:pl-7">
          <span>The last {counted(runs.length, "run")} that carried {name}. The longest took {formatDuration(longest)}.</span>
          <Link href="/dashboard/pipelines/runs/" className={TEXT_LINK}>
            All runs
          </Link>
        </p>
      </section>
      <div className="flex min-w-0 flex-col gap-8">
        <RunFacts run={selected} />
        <PipelineFacts namespace={selected.pipeline?.namespace || namespace} pipeline={selected.pipeline?.name || pipelineRef} />
      </div>
    </div>
  )
}

const BAR: Record<Stretch["kind"], string> = {
  ran: "bg-line text-background",
  failed: "bg-status-failed-text text-background",
  stopped: "bg-ahead text-foreground",
  waited: "border-2 border-line text-foreground",
  running: "bg-live text-on-action",
}

function Run({
  run,
  longest,
  first,
  last,
  selected,
  onSelect,
}: {
  run: PipelineRunSummary
  longest: number
  first: boolean
  last: boolean
  selected: boolean
  onSelect: () => void
}) {
  const state = outcome(run)
  const took = formatDuration(Number(run.durationMs))
  const bar = (
    <span
      className={cn("flex min-w-0 gap-0.5", first ? "h-12" : "h-4")}
      style={{ width: `${Math.max(6, (Number(run.durationMs) / longest) * 86)}%` }}
    >
      {stretchesOf(run).map((stretch) => (
        <span
          key={stretch.key}
          title={`${stretch.name}, ${formatDuration(stretch.ms) || "under a second"}`}
          style={{ flexGrow: Math.max(1, stretch.ms / 1000) }}
          className={cn("flex min-w-[3px] basis-0 items-center overflow-hidden", BAR[stretch.kind])}
        >
          {first ? <span className="truncate px-2 font-cond text-[17px] font-semibold">{stretch.name}</span> : null}
        </span>
      ))}
    </span>
  )

  return (
    <li className={cn("relative", !first && "pl-9", !last && "pb-7")}>
      {/* The trunk every run hangs from. */}
      {!last ? (
        <i aria-hidden="true" className={cn("absolute bottom-0 left-3.5 w-[5px] bg-line", first ? "top-[74px]" : "top-0")} />
      ) : null}
      {!first ? (
        <i
          aria-hidden="true"
          className="absolute top-0 left-3.5 h-[41px] w-[22px] rounded-bl-[14px] border-b-[5px] border-l-[5px] border-line"
        />
      ) : null}
      <button
        type="button"
        aria-pressed={selected}
        onClick={onSelect}
        className="block w-full cursor-pointer text-left focus-visible:outline-2 focus-visible:outline-offset-4 focus-visible:outline-ring"
      >
        <span className={cn("flex flex-wrap items-baseline gap-x-3.5", first ? "min-h-[52px] pl-9" : "min-h-[30px]")}>
          <span
            className={cn(
              "font-cond font-semibold tabular-nums",
              first ? "text-[56px] leading-[50px] tracking-[-0.9px]" : "text-board leading-[30px]",
              selected && "underline decoration-[3px] underline-offset-4",
            )}
          >
            {Number(run.runNumber) > 0 ? String(run.runNumber) : run.identity?.name}
          </span>
          <StatusPill tone={state.tone} label={state.label} />
          <span className="text-note text-muted-foreground">
            {Number(run.startedAtUnixMs) > 0
              ? new Date(Number(run.startedAtUnixMs)).toLocaleDateString(undefined, { day: "numeric", month: "short" })
              : ""}
            {commitIsUsable(run.commit) ? `, ${run.commit.message}` : ""}
          </span>
        </span>
        <span className="flex items-center gap-3">
          {first ? (
            <LineEntry className="-mr-3 flex h-12 w-9 flex-none items-center">
              <Track className="w-full" />
            </LineEntry>
          ) : null}
          {bar}
          <span className="flex-none text-note text-(--text-secondary) tabular-nums">{took}</span>
        </span>
      </button>
    </li>
  )
}

function RunFacts({ run }: { run: PipelineRunSummary }) {
  const query = new URLSearchParams({ namespace: run.pipeline?.namespace ?? "", name: run.pipeline?.name ?? "" })
  const tests = run.tests?.state === DataState.OK ? run.tests : undefined
  return (
    <Section
      title={Number(run.runNumber) > 0 ? `Run ${run.runNumber}` : run.identity?.name}
      meta={<span className="font-cond text-[28px] leading-8 font-semibold text-foreground tabular-nums">{formatDuration(Number(run.durationMs))}</span>}
    >
      <ul className="list-none pt-1">
        {stretchesOf(run).map((stretch) => (
          <li key={stretch.key} className="flex justify-between gap-3 border-b border-rule py-1.5">
            <span className="min-w-0 break-words">{stretch.name}</span>
            <span className={cn("flex-none tabular-nums", stretch.kind === "failed" ? "text-status-failed-text" : "text-(--text-secondary)")}>
              {[formatDuration(stretch.ms) || "under a second", stretch.kind === "failed" ? "failed" : stretch.kind === "stopped" ? "stopped" : ""]
                .filter(Boolean)
                .join(", ")}
            </span>
          </li>
        ))}
      </ul>
      <Facts
        className="pt-3"
        items={[
          ...(Number(run.startedAtUnixMs) > 0 ? [{ label: "Began", value: new Date(Number(run.startedAtUnixMs)).toLocaleString() }] : []),
          ...(commitIsUsable(run.commit)
            ? [
                {
                  label: "Commit",
                  value: (
                    <>
                      <span className="font-mono text-note">{run.commit.shortRevision}</span>
                      {run.commit.authorName ? `, by ${run.commit.authorName}` : ""}
                    </>
                  ),
                },
              ]
            : []),
          ...(run.triggeredBy ? [{ label: "Started by", value: run.triggeredBy }] : []),
          ...(tests
            ? [{ label: "Tests", value: `${tests.passed} of ${tests.total} passed${tests.failed ? `, ${tests.failed} failed` : ""}` }]
            : []),
        ]}
      />
      {run.pipeline?.name ? (
        <div className="pt-4">
          <Link href={`/dashboard/pipelines/detail/?${query}`} className={consoleButtonClass("secondary")}>
            Open its pipeline
          </Link>
        </div>
      ) : null}
    </Section>
  )
}

function PipelineFacts({ namespace, pipeline }: { namespace: string; pipeline: string }) {
  if (!pipeline) return <Nothing>No pipeline is bound to this application.</Nothing>
  const query = new URLSearchParams({ namespace, name: pipeline })
  return (
    <Section title={pipeline}>
      <Facts className="pt-1" items={[{ label: "Lives in", value: namespace }]} />
      <p className="flex flex-wrap gap-x-5 pt-3">
        <Link href={`/dashboard/pipelines/detail/?${query}`} className={TEXT_LINK}>
          Open pipeline {pipeline}
        </Link>
        <Link href="/dashboard/pipelines/" className={TEXT_LINK}>
          All pipelines
        </Link>
      </p>
    </Section>
  )
}

"use client"

import { Pause, Play, StepBack, StepForward } from "lucide-react"
import Link from "next/link"

import { Nothing, TEXT_LINK, TextTabs, useApplicationSay } from "@/components/dashboard/application-parts"
import { covers } from "@/components/dashboard/casebook-words"
import { ReplayLine } from "@/components/dashboard/replay-line"
import { clockSeconds, lateWords, replaySay } from "@/components/dashboard/replay-words"
import { useReplay, type IncidentReplayProps, type ReplayState } from "@/components/dashboard/use-replay"
import { LineState } from "@/components/line/line-state"
import { Facts, Section } from "@/components/line/section"
import { ConsoleButton, consoleButtonClass } from "@/components/ui/console-button"
import { CopyField } from "@/components/ui/copy-field"
import { Seg } from "@/components/ui/seg"
import { StatusPill } from "@/components/ui/status-chip"
import { DataState, ReplayMode, type EvaluatedReplayRecord, type GetIncidentReplayResponse } from "@/gen/paprika/v1/api_pb"
import { cn } from "@/lib/utils"

export type { IncidentReplayClient, IncidentReplayProps } from "@/components/dashboard/use-replay"

/** Plays a saved case back, with what was known at each moment kept apart from what is known now. */
export function IncidentReplay(props: IncidentReplayProps) {
  const replay = useReplay(props)
  const { data } = replay
  useApplicationSay(data ? replaySay(data) : null)
  const casebook = `/dashboard/application/?namespace=${encodeURIComponent(props.namespace)}&name=${encodeURIComponent(props.application)}&tab=casebook`

  if (replay.loading) return <LineState kind="loading" title="Reading what was saved" className="mt-6" />

  if (replay.error) {
    return (
      <LineState kind="error" title="The replay could not be read" className="mt-6">
        {replay.error}
      </LineState>
    )
  }

  if (!data || data.state !== DataState.OK) {
    return (
      <LineState
        kind="empty"
        title="There is nothing to play back yet"
        className="mt-6"
        action={
          <Link href={casebook} className={consoleButtonClass()}>
            Open the casebook
          </Link>
        }
      >
        {data?.unavailableReason || "A replay plays a saved case. Capture one in the casebook first."}
      </LineState>
    )
  }

  return (
    <div className="pt-3">
      <Transport replay={replay} data={data} />
      <ReplayLine
        data={data}
        playhead={replay.activePlayhead}
        seekPoints={replay.seekPoints}
        selected={replay.selectedRec?.recordId ?? ""}
        onSelect={replay.setSelectedRecordId}
      />
      <div className="mt-6 grid gap-x-10 gap-y-8 lg:grid-cols-2 xl:grid-cols-[minmax(0,1.3fr)_minmax(0,1.25fr)_minmax(0,1fr)]">
        <SelectedEvent record={replay.selectedEv} />
        <Known replay={replay} data={data} />
        <Section title="What is replayed" className="lg:max-xl:col-span-2">
          <Facts
            className="py-1"
            items={[
              {
                label: "Case",
                value: (
                  <Link href={casebook} className={TEXT_LINK}>
                    {data.caseId || "The saved case"}
                  </Link>
                ),
              },
              { label: "Covers", value: covers(data.windowStartUnixMs, data.windowEndExclusiveUnixMs) },
              { label: "About", value: data.scopeLabel || props.application },
              ...(data.schematicNodes.length > 1 ? [{ label: "Path", value: `${data.schematicNodes.join(" to ")}, as a sketch` }] : []),
              ...(data.captureId ? [{ label: "Capture", value: <CopyField value={data.captureId} label="capture id" /> }] : []),
            ]}
          />
          {data.retrospectiveNotes.map((note) => (
            <p key={note} className="pt-2 text-note text-status-degraded-text">
              {note}
            </p>
          ))}
          <p className="pt-2 text-note text-muted-foreground">{data.scopeNotice}</p>
          <p className="pt-1.5 text-note text-muted-foreground">{data.noSmoothingNotice}</p>
        </Section>
      </div>
    </div>
  )
}

function Transport({ replay, data }: { replay: ReplayState; data: GetIncidentReplayResponse }) {
  const { seekPoints, currentSeekIdx, isPlaying } = replay
  const noThen = !data.knownThenAvailable
  return (
    <div className="flex flex-wrap items-center gap-x-7 gap-y-4">
      <p className="font-cond text-[64px] leading-[60px] font-semibold tracking-[-1.6px] tabular-nums sm:text-[96px] sm:leading-[80px] sm:tracking-[-2.4px]">
        <span className="sr-only">Now at </span>
        {clockSeconds(replay.activePlayhead)}
      </p>
      <div className="flex items-center gap-1.5">
        <ConsoleButton
          aria-label="Previous event"
          title="Previous event"
          disabled={currentSeekIdx <= 0}
          onClick={replay.stepPrev}
          className="w-9 px-0 pointer-coarse:w-11 pointer-coarse:px-0"
        >
          <StepBack aria-hidden="true" strokeWidth={1.75} className="size-4" />
        </ConsoleButton>
        <button
          type="button"
          aria-label={isPlaying ? "Pause" : "Play"}
          onClick={() => replay.setIsPlaying((playing) => !playing)}
          className="inline-flex size-14 cursor-pointer items-center justify-center rounded-full bg-action text-on-action hover:bg-action-hover focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring"
        >
          {isPlaying ? (
            <Pause aria-hidden="true" fill="currentColor" strokeWidth={0} className="size-6" />
          ) : (
            <Play aria-hidden="true" fill="currentColor" strokeWidth={0} className="ml-0.5 size-6" />
          )}
        </button>
        <ConsoleButton
          aria-label="Next event"
          title="Next event"
          disabled={currentSeekIdx >= seekPoints.length - 1}
          onClick={replay.stepNext}
          className="w-9 px-0 pointer-coarse:w-11 pointer-coarse:px-0"
        >
          <StepForward aria-hidden="true" strokeWidth={1.75} className="size-4" />
        </ConsoleButton>
      </div>
      <TextTabs
        label="How fast it steps"
        value={replay.pace}
        onValueChange={replay.setPace}
        options={[
          { value: "1", label: "1x" },
          { value: "2", label: "2x" },
          { value: "4", label: "4x" },
        ]}
      />
      {seekPoints.length > 1 ? (
        <label className="flex items-center gap-2.5 text-note text-(--text-secondary)">
          <span className="tabular-nums">
            Step {currentSeekIdx + 1} of {seekPoints.length}
          </span>
          <input
            type="range"
            min={0}
            max={seekPoints.length - 1}
            step={1}
            value={currentSeekIdx}
            aria-label="Where in the replay"
            aria-valuetext={clockSeconds(replay.activePlayhead)}
            onChange={(e) => replay.seek(Number(e.target.value))}
            className="w-36 accent-line pointer-coarse:h-11"
          />
        </label>
      ) : null}
      <div className="max-w-[340px] lg:ml-auto lg:text-right">
        <Seg
          label="Known then or known now"
          options={[
            { value: "then", label: "Known then", disabled: noThen },
            { value: "now", label: "Known now" },
          ]}
          value={(noThen ? data.effectiveMode : replay.mode) === ReplayMode.EVENT_HISTORY ? "now" : "then"}
          onValueChange={(next) => replay.chooseMode(next === "now" ? ReplayMode.EVENT_HISTORY : ReplayMode.KNOWN_THEN)}
        />
        <p className="pt-1.5 text-note text-(--text-secondary)">
          {noThen && data.knownThenDisabledReason
            ? data.knownThenDisabledReason
            : replay.mode === ReplayMode.EVENT_HISTORY
              ? "Shows everything where it happened, as it is known today."
              : "Hides what had not reached Paprika yet."}
        </p>
      </div>
    </div>
  )
}

/** One event by its three clocks. They are never merged into one. */
function SelectedEvent({ record }: { record: EvaluatedReplayRecord | undefined }) {
  const own = record?.record
  if (!record || !own) {
    return (
      <Section title="No event yet">
        <Nothing>Step on until something reached Paprika.</Nothing>
      </Section>
    )
  }
  const late = lateWords(record)
  return (
    <Section title={<span className="break-words">{own.title}</span>} data-testid="replay-event">
      <dl className="grid grid-cols-3 gap-x-4 pt-1">
        {(
          [
            ["It happened", own.occurredAtUnixMs],
            ["The collector saw it", own.collectorObservedAtUnixMs],
            ["Paprika heard", own.paprikaReceivedAtUnixMs],
          ] as const
        ).map(([label, at]) => (
          <div key={label} className="flex min-w-0 flex-col-reverse justify-end">
            <dt className="text-note text-(--text-secondary)">{label}</dt>
            <dd className={cn("font-cond font-semibold tabular-nums", at ? "text-[30px] leading-9" : "text-name leading-9 text-muted-foreground")}>
              {clockSeconds(at)}
            </dd>
          </div>
        ))}
      </dl>
      {late ? <StatusPill tone="degraded" label={late} className="pt-3" /> : null}
      {own.summary ? <p className="pt-3">{own.summary}</p> : null}
      <Facts
        className="pt-3"
        items={[
          ...(own.hasValue ? [{ label: "Value", value: `${own.value.toLocaleString()}${own.units ? ` ${own.units}` : ""}` }] : []),
          ...(own.revision ? [{ label: "Commit", value: <span className="font-mono text-note break-all">{own.revision}</span> }] : []),
        ]}
      />
    </Section>
  )
}

function Known({ replay, data }: { replay: ReplayState; data: GetIncidentReplayResponse }) {
  const { visibleRecords, selectedRec } = replay
  const total = visibleRecords.length + data.hiddenFutureCount
  return (
    <Section
      title={data.effectiveMode === ReplayMode.EVENT_HISTORY ? "Known now" : "Known at this moment"}
      meta={data.hiddenFutureCount > 0 ? `${visibleRecords.length} of ${total}, ${data.hiddenFutureCount} still to come` : `${total} in all`}
    >
      {visibleRecords.length === 0 ? (
        <Nothing>Nothing had reached Paprika by {clockSeconds(replay.activePlayhead)}. Step on, or look at what is known now.</Nothing>
      ) : (
        <ol className="max-h-[420px] list-none overflow-y-auto">
          {[...visibleRecords].reverse().map((record) => {
            const own = record.record
            if (!own) return null
            const on = own.recordId === selectedRec?.recordId
            const late = lateWords(record)
            return (
              <li key={own.recordId}>
                <button
                  type="button"
                  aria-pressed={on}
                  onClick={() => replay.setSelectedRecordId(own.recordId)}
                  className="flex w-full cursor-pointer items-baseline gap-4 py-1.5 text-left hover:bg-inset focus-visible:outline-2 focus-visible:-outline-offset-2 focus-visible:outline-ring pointer-coarse:min-h-11"
                >
                  <span className="flex-none text-(--text-secondary) tabular-nums">{clockSeconds(record.placedAtUnixMs || own.occurredAtUnixMs)}</span>
                  <span className={cn("min-w-0 flex-1 break-words", on && "font-semibold")}>
                    {own.title}
                    {own.hasValue ? `, ${own.value.toLocaleString(undefined, { maximumFractionDigits: 2 })}${own.units ? ` ${own.units}` : ""}` : ""}
                    {late ? <span className="block text-note font-normal text-status-degraded-text">{late}</span> : null}
                  </span>
                </button>
              </li>
            )
          })}
        </ol>
      )}
    </Section>
  )
}

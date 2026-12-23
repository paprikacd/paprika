"use client"

import { useEffect, useRef, useState } from "react"

import type {
  FlightRecorderStats,
  IncidentCapsule,
  IncidentCapsuleSummary,
  RecordingTriggerRule,
  TestRecordingTriggerResponse,
} from "@/gen/paprika/stream/v1/stream_pb"
import { Nothing } from "./parts"
import { RecordingList, RecordingRoom } from "./recording-list"
import { RecordingReader } from "./recording-reader"
import { draftFromRule, RuleList } from "./rule-list"
import { EMPTY_RECORDING_TRIGGER_DRAFT, type RecordingTriggerDraft } from "./stream-model"
import { loadRuleBuilder, TriggerForm, type TriggerFormSource } from "./trigger-form"

/** A rule form to open, from here or from a signal, a kind or a saved search. */
export interface RuleToWrite {
  draft: RecordingTriggerDraft
  visual: boolean
}

export const newRule = (): RuleToWrite => ({
  draft: { ...EMPTY_RECORDING_TRIGGER_DRAFT, expression: "severity_level >= 3" },
  visual: true,
})

/** What was recorded around trouble, and the rules that start a recording. */
export function RecordingsView({
  stats,
  recordings,
  openRecording,
  loadingId,
  rules,
  writing,
  onWrite,
  onOpenRecording,
  onCloseRecording,
  onToggleKeep,
  onDeleteRule,
  ...source
}: {
  stats: FlightRecorderStats | null
  recordings: readonly IncidentCapsuleSummary[]
  openRecording: IncidentCapsule | null
  loadingId: string | null
  rules: readonly RecordingTriggerRule[]
  /** The rule on the form, or null while there is none. */
  writing: RuleToWrite | null
  onWrite: (rule: RuleToWrite | null) => void
  onOpenRecording: (id: string) => void
  onCloseRecording: () => void
  onToggleKeep: (id: string, keep: boolean) => void
  onDeleteRule: (ruleId: string) => Promise<boolean>
} & TriggerFormSource) {
  const { schema, onRefreshSchema, onSaveTrigger, onTestExpression, busyAction } = source
  const [firstTest, setFirstTest] = useState<{ rule: RuleToWrite; result: TestRecordingTriggerResponse } | null>(null)
  const form = useRef<HTMLElement>(null)

  useEffect(() => {
    if (writing) form.current?.focus()
  }, [writing])

  function write(rule: RuleToWrite) {
    if (!schema) onRefreshSchema()
    onWrite(rule)
  }

  function tryRule(rule: RecordingTriggerRule) {
    const opened = { draft: draftFromRule(rule), visual: false }
    write(opened)
    const { expression, cluster, namespace, application } = rule
    void onTestExpression({ expression, cluster, namespace, application }).then((result) => {
      if (result) setFirstTest({ rule: opened, result })
    })
  }

  return (
    <div className="flex flex-col gap-8">
      {writing ? (
        <section ref={form} tabIndex={-1} aria-label={writing.draft.id ? "Change a rule" : "A new rule"} className="outline-none">
          <h2 className="pt-4 font-cond text-board leading-7 font-semibold">{writing.draft.id ? `Change ${writing.draft.name}` : "Record when"}</h2>
          <TriggerForm
            key={`${writing.draft.id ?? "new"} ${writing.draft.expression}`}
            initial={writing.draft}
            visual={writing.visual}
            firstTest={firstTest?.rule === writing ? firstTest.result : null}
            source={source}
            onClose={() => onWrite(null)}
          />
        </section>
      ) : null}

      <div className="grid grid-cols-1 items-start gap-x-10 gap-y-8 xl:grid-cols-[minmax(0,1fr)_380px]">
        <section aria-label="Recordings" className="flex min-w-0 flex-col gap-4">
          {recordings.length === 0 ? (
            <div className="pt-5"><Nothing>Nothing is recorded yet. Paprika records by itself when something critical goes wrong, when a rule matches, or when you press Record now.</Nothing></div>
          ) : (
            <RecordingList recordings={recordings} openId={openRecording?.summary?.id} loadingId={loadingId} busyAction={busyAction} onOpen={onOpenRecording} onClose={onCloseRecording} onTogglePin={onToggleKeep} />
          )}
          <RecordingRoom stats={stats} />
          {openRecording?.summary ? <RecordingReader key={openRecording.summary.id} recording={openRecording} summary={openRecording.summary} onClose={onCloseRecording} /> : null}
        </section>
        <RuleList
          rules={rules}
          busyAction={busyAction}
          onNew={() => write(newRule())}
          onNearNew={() => void loadRuleBuilder()}
          onEdit={(rule) => write({ draft: draftFromRule(rule), visual: false })}
          onTry={tryRule}
          onToggle={(rule) => void onSaveTrigger({ ...draftFromRule(rule), enabled: !rule.enabled }).catch(() => {})}
          onDelete={(id) => void onDeleteRule(id)}
          onInspectCapsule={onOpenRecording}
        />
      </div>
    </div>
  )
}

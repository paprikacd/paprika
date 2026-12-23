"use client"

import { lazy, Suspense, useCallback, useState, type FormEvent } from "react"

import { ConsoleButton } from "@/components/ui/console-button"
import type {
  GetRecordingTriggerSchemaResponse,
  RecordingTriggerRule,
  TestRecordingTriggerResponse,
} from "@/gen/paprika/stream/v1/stream_pb"
import { Field, inputClass, plural, selectClass } from "./parts"
import { entityDisplayLabel, formatClockMs, signalShortLabel, type RecordingTriggerDraft } from "./stream-model"
import { TRIGGER_PRESETS, type TriggerPreset } from "./trigger-presets"

export const loadRuleBuilder = () => import("./cel-rule-builder").then((module) => ({ default: module.CELRuleBuilder }))
const RuleBuilder = lazy(loadRuleBuilder)

export interface TriggerTest {
  expression: string
  cluster?: string
  namespace?: string
  application?: string
}

/** What the form needs from the server. */
export interface TriggerFormSource {
  schema: GetRecordingTriggerSchemaResponse | null
  loadingSchema: boolean
  loadingKindSchema?: string | null
  clusterOptions: readonly string[]
  namespaceOptions: readonly string[]
  busyAction: string | null
  onRefreshSchema: () => void
  onSelectKindSchema?: (kind: string, typeId?: string) => void
  onSaveTrigger: (draft: RecordingTriggerDraft) => Promise<RecordingTriggerRule | null>
  onTestExpression: (request: TriggerTest) => Promise<TestRecordingTriggerResponse | null>
}

/** A rule that starts a recording. Give it a key: it starts from `initial` once. */
export function TriggerForm({ initial, visual, firstTest = null, source, onClose }: {
  initial: RecordingTriggerDraft
  /** Start with the picker instead of the code. */
  visual: boolean
  /** A test that was asked for as the form opened. */
  firstTest?: TestRecordingTriggerResponse | null
  source: TriggerFormSource
  onClose: () => void
}) {
  const { busyAction, onSaveTrigger, onTestExpression } = source
  const [draft, setDraft] = useState(initial)
  const [builder, setBuilder] = useState<{ key: number; mode: "visual" | "code" }>({ key: 0, mode: visual ? "visual" : "code" })
  const [error, setError] = useState("")
  const [ownTest, setOwnTest] = useState<{ result: TestRecordingTriggerResponse; expression: string } | null>(null)
  const result = ownTest ? (ownTest.expression === draft.expression ? ownTest.result : null) : draft.expression === initial.expression ? firstTest : null
  const saving = busyAction?.startsWith("trigger:save:") ?? false
  const testing = busyAction === "trigger:test"
  const change = (changes: Partial<RecordingTriggerDraft>) => setDraft((prev) => ({ ...prev, ...changes }))

  const changeExpression = useCallback((expression: string) => {
    setDraft((prev) => (prev.expression === expression ? prev : { ...prev, expression }))
  }, [])

  function startFrom({ name, description, expression, severity }: TriggerPreset) {
    setDraft((prev) => ({ ...prev, ...(prev.id ? {} : { name, description }), expression, severity }))
    setBuilder(({ key }) => ({ key: key + 1, mode: "code" }))
    setError("")
  }

  async function test() {
    setError("")
    const { expression, cluster, namespace, application } = draft
    const answer = await onTestExpression({ expression, cluster, namespace, application })
    if (answer) setOwnTest({ result: answer, expression })
  }

  async function submit(event: FormEvent) {
    event.preventDefault()
    if (!draft.name.trim() || !draft.expression.trim()) {
      setError(draft.name.trim() ? "Say what to look for." : "Give the rule a name.")
      return
    }
    setError("")
    try {
      if (await onSaveTrigger(draft)) onClose()
    } catch (failure) {
      setError(failure instanceof Error ? failure.message : "The rule could not be saved.")
    }
  }

  return (
    <form onSubmit={(event) => void submit(event)} aria-label="Recording rule" className="flex flex-col gap-6 pt-5">
      <div role="group" aria-label="Start from" className="flex flex-wrap items-center gap-2">
        <span className="mr-1 text-note text-muted-foreground">Start from</span>
        {TRIGGER_PRESETS.map((preset) => <ConsoleButton key={preset.label} onClick={() => startFrom(preset)} className="h-[30px] px-2.5 text-note">{preset.label}</ConsoleButton>)}
      </div>

      <div className="grid grid-cols-1 gap-4 md:grid-cols-2">
        <Field label="Name"><input required className={inputClass} placeholder="Checkout fails" value={draft.name} onChange={(event) => change({ name: event.target.value })} /></Field>
        <Field label="What it is for"><input className={inputClass} placeholder="Not required" value={draft.description} onChange={(event) => change({ description: event.target.value })} /></Field>
      </div>

      <Suspense fallback={<p role="status" className="py-4 text-muted-foreground">Opening the rule</p>}>
        <RuleBuilder
          key={builder.key}
          expression={draft.expression}
          onChangeExpression={changeExpression}
          schema={source.schema}
          loadingSchema={source.loadingSchema}
          loadingKindSchema={source.loadingKindSchema}
          onRefreshSchema={source.onRefreshSchema}
          onSelectKindSchema={source.onSelectKindSchema}
          initialMode={builder.mode}
        />
      </Suspense>

      <fieldset className="border-t border-rule pt-4">
        <legend className="float-left w-full pb-3 font-cond text-count leading-6 font-semibold">Where, and how much</legend>
        <div className="clear-both grid grid-cols-1 gap-4 sm:grid-cols-3">
          <Field label="Cluster">
            <select className={selectClass} value={draft.cluster} onChange={(event) => change({ cluster: event.target.value })}>
              <option value="">Any cluster</option>
              {source.clusterOptions.map((cluster) => <option key={cluster} value={cluster}>{cluster}</option>)}
            </select>
          </Field>
          <Field label="Namespace">
            <select className={selectClass} value={draft.namespace} onChange={(event) => change({ namespace: event.target.value })}>
              <option value="">Any namespace</option>
              {source.namespaceOptions.map((namespace) => <option key={namespace} value={namespace}>{namespace}</option>)}
            </select>
          </Field>
          <Field label="Application"><input className={inputClass} placeholder="Any application" value={draft.application} onChange={(event) => change({ application: event.target.value })} /></Field>
          <Seconds label="Seconds kept from before" min={0} max={600} value={draft.preWindowSeconds} onChange={(value) => change({ preWindowSeconds: value })} />
          <Seconds label="Seconds kept from after" min={0} max={600} value={draft.postWindowSeconds} onChange={(value) => change({ postWindowSeconds: value })} />
          <Seconds label="Seconds before it records again" min={5} max={86400} empty={60} value={draft.cooldownSeconds} onChange={(value) => change({ cooldownSeconds: value })} />
        </div>
        <div className="mt-4 flex flex-wrap gap-x-8 gap-y-2 text-label">
          <label className="flex cursor-pointer items-center gap-2 pointer-coarse:min-h-11"><input type="checkbox" checked={draft.enabled} onChange={(event) => change({ enabled: event.target.checked })} />On</label>
          <label className="flex cursor-pointer items-center gap-2 pointer-coarse:min-h-11"><input type="checkbox" checked={draft.sealImmediately} onChange={(event) => change({ sealImmediately: event.target.checked })} />Close the recording at once, with nothing from after</label>
        </div>
      </fieldset>

      {error ? <p role="alert" className="[overflow-wrap:anywhere] text-status-failed-text">{error}</p> : null}
      {result ? <TestResult result={result} /> : null}

      <div className="flex flex-wrap gap-2.5">
        <ConsoleButton type="submit" tone="primary" disabled={saving}>{saving ? "Saving" : "Save rule"}</ConsoleButton>
        <ConsoleButton disabled={testing || !draft.expression.trim()} onClick={() => void test()}>{testing ? "Trying it" : "Try it on what is here"}</ConsoleButton>
        <ConsoleButton tone="quiet" onClick={onClose}>Cancel</ConsoleButton>
      </div>
    </form>
  )
}

function Seconds({ label, value, empty = 0, onChange, ...limits }: { label: string; value: number; empty?: number; min: number; max: number; onChange: (value: number) => void }) {
  return (
    <Field label={label}>
      <input type="number" className={inputClass} value={value} onChange={(event) => onChange(Number(event.target.value) || empty)} {...limits} />
    </Field>
  )
}

function TestResult({ result }: { result: TestRecordingTriggerResponse }) {
  if (!result.valid) return <p role="status" aria-label="What the rule finds" className="[overflow-wrap:anywhere] text-status-failed-text">This rule does not work: {result.error}</p>
  return (
    <div role="status" aria-label="What the rule finds">
      <p className="font-medium">
        It matches {result.matchedCount} of the {plural(result.evaluatedCount, "signal")} kept now.
        <span className="font-normal text-muted-foreground"> Checked in {(Number(result.evalDurationMicros) / 1000).toFixed(2)} ms.</span>
      </p>
      <ul>
        {result.matchedRecords.slice(0, 5).map((record) => (
          <li key={record.id || record.sequence.toString()} className="grid grid-cols-[66px_64px_minmax(0,1fr)] gap-x-3 border-b border-rule py-1.5 text-note last:border-b-0">
            <span className="text-muted-foreground tabular-nums">{formatClockMs(record.timestampMs).slice(0, 8)}</span>
            <span className="text-muted-foreground">{signalShortLabel(record.signal)}</span>
            <span className="min-w-0 [overflow-wrap:anywhere]"><b className="font-semibold">{entityDisplayLabel(record.entity)}</b> {record.summary}</span>
          </li>
        ))}
      </ul>
    </div>
  )
}

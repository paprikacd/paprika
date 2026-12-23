"use client"

import { Section } from "@/components/line/section"
import { ConsoleButton } from "@/components/ui/console-button"
import { StatusPill } from "@/components/ui/status-chip"
import type { RecordingTriggerRule } from "@/gen/paprika/stream/v1/stream_pb"
import { Nothing, plural, TextButton } from "./parts"
import { RelativeAge } from "./relative-age"
import { extractTriggerWatchedKinds, formatWindowSeconds, type RecordingTriggerDraft } from "./stream-model"

export function draftFromRule(rule: RecordingTriggerRule): RecordingTriggerDraft {
  return {
    id: rule.id,
    name: rule.name,
    description: rule.description,
    expression: rule.expression,
    enabled: rule.enabled,
    cluster: rule.cluster,
    namespace: rule.namespace,
    application: rule.application,
    severity: rule.severity,
    preWindowSeconds: rule.preWindowSeconds || 120,
    postWindowSeconds: rule.postWindowSeconds || 60,
    cooldownSeconds: rule.cooldownSeconds || 60,
    sealImmediately: rule.sealImmediately,
  }
}

interface RuleActions {
  onEdit: (rule: RecordingTriggerRule) => void
  /** Opens the rule with what it matches now. */
  onTry: (rule: RecordingTriggerRule) => void
  onToggle: (rule: RecordingTriggerRule) => void
  onDelete: (ruleId: string) => void
  onInspectCapsule: (capsuleId: string) => void
}

/** What starts a recording by itself. */
export function RuleList({ rules, busyAction, onNew, onNearNew, ...actions }: {
  rules: readonly RecordingTriggerRule[]
  busyAction: string | null
  onNew: () => void
  /** The reader is about to open the form. */
  onNearNew: () => void
} & RuleActions) {
  const on = rules.filter((rule) => rule.enabled).length
  return (
    <Section
      title="Recorded when"
      className="xl:border-t-0"
      aria-label="Recorded when"
      meta={rules.length > 0 ? `${on} of ${rules.length} on` : undefined}
      actions={<ConsoleButton onClick={onNew} onMouseEnter={onNearNew} onFocus={onNearNew}>New rule</ConsoleButton>}
    >
      {rules.length === 0 ? (
        <Nothing>No rules yet. A rule starts a recording when a log, trace, metric or event matches it.</Nothing>
      ) : (
        <ul>{rules.map((rule) => <RuleRow key={rule.id} rule={rule} busyAction={busyAction} {...actions} />)}</ul>
      )}
    </Section>
  )
}

function RuleRow({ rule, busyAction, onEdit, onTry, onToggle, onDelete, onInspectCapsule }: { rule: RecordingTriggerRule; busyAction: string | null } & RuleActions) {
  const where = [rule.application, rule.namespace, rule.cluster].filter(Boolean).join(", ")
  const kinds = extractTriggerWatchedKinds(rule.expression)
  return (
    <li className="flex flex-col gap-1.5 border-b border-rule py-3.5 last:border-b-0">
      <div className="flex items-start gap-3">
        <h3 className="min-w-0 flex-1 font-cond text-[20px] leading-6 font-semibold [overflow-wrap:anywhere]">{rule.name}</h3>
        <button
          type="button"
          role="switch"
          aria-checked={rule.enabled}
          aria-label={`Record when ${rule.name}`}
          disabled={busyAction === `trigger:save:${rule.id}`}
          onClick={() => onToggle(rule)}
          className="flex min-h-6 cursor-pointer items-center disabled:opacity-45 pointer-coarse:min-h-11"
        >
          <StatusPill tone={rule.enabled ? "healthy" : "pending"} label={rule.enabled ? "On" : "Off"} />
        </button>
      </div>
      {rule.description ? <p className="text-label leading-5 text-(--text-secondary)">{rule.description}</p> : null}
      <code className="font-mono text-meta leading-[18px] [overflow-wrap:anywhere]">{rule.expression}</code>
      <p className="text-note text-muted-foreground">
        {[
          where ? `In ${where}` : "Anywhere",
          ...kinds.map(({ kind, apiVersion }) => `watches ${kind}${apiVersion ? ` (${apiVersion})` : ""}`),
          `again after ${formatWindowSeconds(rule.cooldownSeconds || 60)}`,
        ].join(", ")}
      </p>
      <p className="text-note text-muted-foreground">
        {rule.hitCount > 0n ? <>Recorded {plural(rule.hitCount, "time")}<RelativeAge ms={rule.lastTriggeredAtMs} prefix=", last " /></> : "Has not recorded yet"}
      </p>
      {rule.lastError ? <p className="text-note [overflow-wrap:anywhere] text-status-failed-text">It fails: {rule.lastError}</p> : null}
      <div className="flex flex-wrap gap-x-5">
        {rule.lastCapsuleId ? <TextButton onClick={() => onInspectCapsule(rule.lastCapsuleId)}>Open the last recording</TextButton> : null}
        <TextButton aria-label={`Try ${rule.name}`} onClick={() => onTry(rule)}>Try it</TextButton>
        <TextButton aria-label={`Change ${rule.name}`} onClick={() => onEdit(rule)}>Change</TextButton>
        <TextButton aria-label={`Delete ${rule.name}`} disabled={busyAction === `trigger:delete:${rule.id}`} onClick={() => onDelete(rule.id)} className="text-status-failed-text">Delete</TextButton>
      </div>
    </li>
  )
}

"use client"

import { memo, type ReactNode } from "react"

import { Section } from "@/components/line/section"
import { StatusPill } from "@/components/ui/status-chip"
import type { RecordingTriggerRule } from "@/gen/paprika/stream/v1/stream_pb"
import { Nothing, NotKnown, TextButton } from "./parts"
import { formatWindowSeconds } from "./stream-model"

const SHOWN = 5

/** The rules that start a recording by themselves. */
export const RecordedWhen = memo(function RecordedWhen({
  known,
  rules,
  onOpen,
  onNew,
}: {
  known: boolean
  rules: readonly RecordingTriggerRule[]
  onOpen: () => void
  onNew: () => void
}) {
  const before = new Set(rules.map((rule) => rule.preWindowSeconds).filter((seconds) => seconds > 0))
  const [only] = before
  return (
    <Section title="Recorded when" aria-label="Recorded when">
      {!known ? <NotKnown /> : rules.length === 0 ? (
        <Nothing>Nothing is recorded by a rule yet.</Nothing>
      ) : (
        <ul>
          {rules.slice(0, SHOWN).map((rule) => (
            <li key={rule.id} className="flex min-h-10 items-center gap-3 border-b border-rule py-2 last:border-b-0">
              <span className="min-w-0 flex-1 [overflow-wrap:anywhere]">{rule.name}</span>
              <StatusPill tone={rule.lastError ? "failed" : rule.enabled ? "healthy" : "pending"} label={rule.lastError ? "Fails" : rule.enabled ? "On" : "Off"} />
            </li>
          ))}
        </ul>
      )}
      {before.size === 1 ? <p className="text-note text-muted-foreground">A recording keeps {formatWindowSeconds(only)} from before it starts.</p> : null}
      <div className="flex flex-wrap gap-x-5 pt-1">
        <TextButton disabled={!known} onClick={onNew}>Record when something else happens</TextButton>
        {rules.length > SHOWN ? <TextButton onClick={onOpen}>All {rules.length} rules</TextButton> : null}
      </div>
    </Section>
  )
})

export interface StreamPlace {
  name: string
  state: ReactNode
  onOpen: () => void
}

/** The other views of the stream, with how each one stands. */
export function AlsoHere({ places }: { places: readonly StreamPlace[] }) {
  return (
    <Section title="More of the stream" aria-label="More of the stream">
      <ul>
        {places.map(({ name, state, onOpen }) => (
          <li key={name} className="flex min-h-10 items-center gap-3 border-b border-rule last:border-b-0">
            <button type="button" onClick={onOpen} className="min-h-10 flex-1 cursor-pointer text-left font-medium text-(--text-link) hover:underline pointer-coarse:min-h-11">{name}</button>
            <span className="text-right text-note text-(--text-secondary)">{state}</span>
          </li>
        ))}
      </ul>
    </Section>
  )
}

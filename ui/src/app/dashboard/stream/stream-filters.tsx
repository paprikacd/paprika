"use client"

import { SlidersHorizontal, X } from "lucide-react"
import { useState } from "react"

import { PickTabs, RosterTools } from "@/components/line/roster"
import { ConsoleButton } from "@/components/ui/console-button"
import { SearchField } from "@/components/ui/search-field"
import { Seg } from "@/components/ui/seg"
import { StreamSeverity } from "@/gen/paprika/stream/v1/stream_pb"
import type { KindOptions } from "./kind-options"
import { Field, selectClass, TextButton } from "./parts"
import {
  HORIZON_WINDOW_PRESETS,
  queryContainsToken,
  QUICK_QUERY_CHIPS,
  SIGNAL_FILTER_OPTIONS,
  toggleQueryToken,
  type SignalFilterKey,
} from "./stream-model"
import { hiddenFilterCount, type StreamFilters } from "./use-stream-filters"

const severities: readonly { value: StreamSeverity; label: string }[] = [
  { value: StreamSeverity.UNSPECIFIED, label: "Any severity" },
  { value: StreamSeverity.WARNING, label: "Warnings and worse" },
  { value: StreamSeverity.ERROR, label: "Errors and worse" },
  { value: StreamSeverity.CRITICAL, label: "Critical only" },
]

export interface StreamFilterChoices {
  clusters: readonly string[]
  namespaces: readonly string[]
  kinds: KindOptions
}

/** What to show of the stream: the kinds of signal, words, and the rest behind Filters. */
export function StreamFilterBar({
  filters,
  choices,
  unusualCount,
  hotWindowSeconds,
  busyAction,
  onChange,
  onHotWindow,
  onNeedKinds,
  onWatchKind,
}: {
  filters: StreamFilters
  choices: StreamFilterChoices
  unusualCount: number
  /** Undefined until the server has said it. */
  hotWindowSeconds?: number
  busyAction: string | null
  onChange: (changes: Partial<StreamFilters>) => void
  onHotWindow: (seconds: number) => void
  /** The full list of kinds is long, so it is read when someone reaches for it. */
  onNeedKinds: () => void
  onWatchKind: () => void
}) {
  const used = hiddenFilterCount(filters)
  const [open, setOpen] = useState(used > 0)
  const preset = HORIZON_WINDOW_PRESETS.find(({ seconds }) => hotWindowSeconds !== undefined && Math.abs(hotWindowSeconds - seconds) < 60)

  return (
    <>
      <RosterTools>
        <PickTabs<SignalFilterKey>
          label="Kind of signal"
          className="mr-auto"
          options={SIGNAL_FILTER_OPTIONS.map(({ key, label }) => ({
            value: key,
            label,
            count: key === "anomaly" && unusualCount > 0 ? unusualCount : undefined,
          }))}
          value={filters.signal}
          onValueChange={(signal) => onChange({ signal })}
        />
        <ConsoleButton tone="quiet" aria-expanded={open} onClick={() => setOpen((value) => !value)}>
          <SlidersHorizontal aria-hidden="true" className="size-4" strokeWidth={1.75} />
          Filters{used > 0 ? ` ${used}` : ""}
        </ConsoleButton>
        <SearchField
          label="Search the stream"
          hideLabel
          placeholder="Words, or ns:web severity>=error"
          value={filters.search}
          onChange={(search) => onChange({ search })}
          className="min-w-0 flex-1 sm:w-[280px] sm:flex-none"
        />
      </RosterTools>

      {filters.entityKey ? (
        <p className="flex flex-wrap items-center gap-x-3 pb-2 text-label">
          <span>Only <b className="font-semibold">{filters.entityKey}</b></span>
          <TextButton onClick={() => onChange({ entityKey: "" })}><X aria-hidden="true" className="mr-1 size-3.5" />Show the rest</TextButton>
        </p>
      ) : null}

      {open ? (
        <div className="flex flex-col gap-4 border-t border-rule py-4">
          <div className="grid grid-cols-1 gap-x-4 gap-y-3 sm:grid-cols-2 xl:grid-cols-4">
            <Field label="Cluster">
              <select className={selectClass} value={filters.cluster} onChange={(event) => onChange({ cluster: event.target.value })}>
                <option value="">All {choices.clusters.length} clusters</option>
                {choices.clusters.map((cluster) => <option key={cluster} value={cluster}>{cluster}</option>)}
              </select>
            </Field>
            <Field label="Namespace">
              <select className={selectClass} value={filters.namespace} onChange={(event) => onChange({ namespace: event.target.value })}>
                <option value="">All {choices.namespaces.length} namespaces</option>
                {choices.namespaces.map((namespace) => <option key={namespace} value={namespace}>{namespace}</option>)}
              </select>
            </Field>
            <Field label="Kind of resource">
              <select className={selectClass} value={filters.kind} onFocus={onNeedKinds} onMouseEnter={onNeedKinds} onChange={(event) => onChange({ kind: event.target.value })}>
                <option value="">All {choices.kinds.custom.length + choices.kinds.builtIn.length} kinds</option>
                <KindGroup label="Custom kinds" options={choices.kinds.custom} />
                <KindGroup label="Kubernetes' own" options={choices.kinds.builtIn} />
              </select>
            </Field>
            <Field label="Severity">
              <select className={selectClass} value={filters.minSeverity} onChange={(event) => onChange({ minSeverity: Number(event.target.value) as StreamSeverity })}>
                {severities.map(({ value, label }) => <option key={value} value={value}>{label}</option>)}
              </select>
            </Field>
          </div>
          <div className="flex flex-wrap items-center gap-x-5 gap-y-2.5">
            <div role="group" aria-label="Quick filters" className="flex flex-wrap items-center gap-2">
              {QUICK_QUERY_CHIPS.map(({ token, label, title }) => (
                <ConsoleButton key={token} title={title} aria-pressed={queryContainsToken(filters.search, token)} onClick={() => onChange({ search: toggleQueryToken(filters.search, token) })} className="h-[30px] px-2.5 text-note">{label}</ConsoleButton>
              ))}
            </div>
            <div className="flex items-center gap-2.5 text-note text-(--text-secondary)">
              Keep the last
              <Seg
                label="How much of the stream to keep"
                options={HORIZON_WINDOW_PRESETS.map(({ seconds, label }) => ({ value: String(seconds), label, disabled: busyAction === `window:${seconds}` }))}
                value={preset ? String(preset.seconds) : ""}
                onValueChange={(seconds) => onHotWindow(Number(seconds))}
              />
            </div>
            {filters.kind ? <TextButton onClick={onWatchKind}>Record when this kind has trouble</TextButton> : null}
            {used > 0 ? (
              <TextButton onClick={() => onChange({ cluster: "", namespace: "", kind: "", minSeverity: StreamSeverity.UNSPECIFIED })}>
                {used === 1 ? "Clear this filter" : "Clear these filters"}
              </TextButton>
            ) : null}
          </div>
        </div>
      ) : null}
    </>
  )
}

function KindGroup({ label, options }: { label: string; options: KindOptions["custom"] }) {
  if (options.length === 0) return null
  return (
    <optgroup label={`${label} (${options.length})`}>
      {options.map(({ value, label: text }) => <option key={value} value={value}>{text}</option>)}
    </optgroup>
  )
}

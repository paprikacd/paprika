"use client"

import Link from "next/link"
import { useState } from "react"

import { Facts } from "@/components/line/section"
import type { StreamRecord } from "@/gen/paprika/stream/v1/stream_pb"
import { StreamSignalKind } from "@/gen/paprika/stream/v1/stream_pb"
import { copyToClipboard } from "@/lib/clipboard"
import { cn } from "@/lib/utils"
import { applicationHealthHref, TextButton, textLinkClass } from "./parts"
import type { MetadataTone, StructuredMetaField } from "./stream-metadata"
import { extractRecordMetadata } from "./stream-metadata"
import { getRecordDisplayMeta, severityLabel, wireEncodingTag } from "./stream-model"

export interface RecordActions {
  onFilterEntity: (entityKey: string) => void
  onFilterToken?: (token: string) => void
  onPinEntity: (record: StreamRecord) => void
  onInspectAnomaly: (anomalyId: string) => void
  onCreateTrigger?: (record: StreamRecord) => void
}

/** Colour is for a value that needs a look. The rest is ink. */
export function toneText(tone: MetadataTone): string {
  if (tone === "error") return "text-status-failed-text"
  if (tone === "warning") return "text-status-degraded-text"
  return "text-foreground"
}

/** Everything one signal carries, opened under its row. */
export function RecordDetails({ record, onFilterEntity, onFilterToken, onPinEntity, onInspectAnomaly, onCreateTrigger }: { record: StreamRecord } & RecordActions) {
  const { clock, entityKey } = getRecordDisplayMeta(record)
  const meta = extractRecordMetadata(record)
  const { entity, metric } = record

  return (
    <div className="flex flex-col gap-4 pt-1 pr-3 pb-5 pl-[46px]">
      <div className="flex flex-wrap items-center gap-x-5 gap-y-1">
        {record.anomalyId ? <TextButton onClick={() => onInspectAnomaly(record.anomalyId)}>See what is unusual</TextButton> : null}
        {entity?.namespace && entity.application ? <Link className={textLinkClass} href={applicationHealthHref(entity.namespace, entity.application)} prefetch={false}>Open application</Link> : null}
        {meta.dashboardId ? <Link className={textLinkClass} href={`/dashboard/insights/?dashboard=${encodeURIComponent(meta.dashboardId)}`} prefetch={false}>Dashboard</Link> : null}
        {record.traceId ? <Link className={textLinkClass} href={`/dashboard/observability/?trace=${encodeURIComponent(record.traceId)}`} prefetch={false}>Trace</Link> : null}
        {entityKey ? <TextButton onClick={() => onFilterEntity(entityKey)}>Only this one</TextButton> : null}
        {entity?.application || entity?.namespace ? <TextButton onClick={() => onPinEntity(record)}>Keep watching it</TextButton> : null}
        {onCreateTrigger ? <TextButton onClick={() => onCreateTrigger(record)}>Record when this happens</TextButton> : null}
      </div>

      <Facts
        className="text-note"
        items={[
          { label: "Time", value: clock },
          { label: "Severity", value: severityLabel(record.severity) },
          ...(entity?.cluster ? [{ label: "Cluster", value: entity.cluster }] : []),
          ...(entity?.kind ? [{ label: "Kind", value: [entity.kind, entity.name].filter(Boolean).join(" ") }] : []),
          { label: "Came from", value: [record.source || "the stream", signalOrigin(record.signal), `read as ${wireEncodingTag(record.wireEncoding).short}`].filter(Boolean).join(", ") },
          { label: "Number", value: `${record.sequence}${record.resourceVersion ? `, resource version ${record.resourceVersion}` : ""}` },
          ...(metric ? [
            { label: "Metric", value: metric.metricName },
            { label: "Value", value: `${metric.value.toFixed(2)}${metric.unit}` },
            { label: "Usually", value: `${metric.baselineMean.toFixed(2)}${metric.unit}` },
            { label: "Away from usual", value: <span className={cn(Math.abs(metric.zScore) >= 3 && "font-semibold text-status-failed-text")}>{metric.zScore.toFixed(2)}σ</span> },
          ] : []),
        ]}
      />

      {meta.groups.length > 0 ? (
        <div aria-label="What it says" role="group" className="grid grid-cols-1 gap-x-8 gap-y-4 md:grid-cols-2">
          {meta.groups.map((group) => (
            <div key={group.id} className="min-w-0">
              <p className="text-note font-semibold">{group.title}</p>
              <dl className="mt-1">
                {group.fields.map((field) => (
                  <div key={field.key} className="flex items-baseline justify-between gap-3 border-b border-rule py-1 text-note last:border-b-0">
                    <dt className="flex-none text-muted-foreground">{field.label}</dt>
                    <dd className="min-w-0 truncate"><FieldValue field={field} onFilter={onFilterToken} /></dd>
                  </div>
                ))}
              </dl>
            </div>
          ))}
        </div>
      ) : null}

      {record.body ? <Payload body={record.body} entries={meta.parsedJSONEntries} pretty={meta.prettyJSON} /> : null}
    </div>
  )
}

function signalOrigin(signal: StreamSignalKind): string {
  if (signal === StreamSignalKind.K8S_EVENT) return "a Kubernetes event"
  if (signal === StreamSignalKind.K8S_RESOURCE) return "a changed resource"
  return ""
}

function FieldValue({ field, onFilter }: { field: StructuredMetaField; onFilter?: (token: string) => void }) {
  const { filterToken } = field
  if (!onFilter || !filterToken) return <span title={field.value} className={toneText(field.tone)}>{field.value}</span>
  return (
    <button
      type="button"
      onClick={() => onFilter(filterToken)}
      title={`Only signals with ${filterToken}`}
      className={cn("max-w-full cursor-pointer truncate underline decoration-rule-strong underline-offset-3 hover:decoration-current pointer-coarse:min-h-11", toneText(field.tone))}
    >
      {field.value}
    </button>
  )
}

function Payload({ body, entries, pretty }: { body: string; entries: ReturnType<typeof extractRecordMetadata>["parsedJSONEntries"]; pretty: string | null }) {
  const [raw, setRaw] = useState(false)
  const [copied, setCopied] = useState(false)
  function copy() {
    void copyToClipboard(pretty ?? body).then(() => {
      setCopied(true)
      window.setTimeout(() => setCopied(false), 1600)
    }).catch(() => {})
  }
  return (
    <div>
      <div className="flex items-center gap-x-5">
        <p className="mr-auto text-note font-semibold">As it was sent</p>
        {entries ? <TextButton onClick={() => setRaw((value) => !value)}>{raw ? "Show as a list" : "Show the JSON"}</TextButton> : null}
        <TextButton onClick={copy} aria-live="polite">{copied ? "Copied" : "Copy"}</TextButton>
      </div>
      {entries && !raw ? (
        <dl className="mt-1 grid max-h-52 grid-cols-1 gap-x-8 gap-y-1 overflow-auto text-note sm:grid-cols-2">
          {entries.map((entry) => (
            <div key={entry.key} className="flex min-w-0 items-baseline gap-2">
              <dt className="flex-none text-muted-foreground">{entry.key}</dt>
              <dd className={cn("min-w-0 break-all", toneText(entry.tone))}>{entry.value}</dd>
            </div>
          ))}
        </dl>
      ) : (
        <pre className="mt-1 max-h-48 overflow-auto font-mono text-meta leading-[18px] break-all whitespace-pre-wrap text-foreground">{pretty ?? body}</pre>
      )}
    </div>
  )
}

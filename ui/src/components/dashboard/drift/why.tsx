"use client"

import { useId, useState } from "react"

import { GuardedButton } from "@/components/ui/guarded-button"
import { StatusPill } from "@/components/ui/status-chip"
import {
  DataState,
  type IgnoredFieldRule,
  type ResourceDriftDetail,
} from "@/gen/paprika/v1/api_pb"

import {
  driftReasonSentence,
  formatAgo,
  ruleMatchesResource,
  type DriftQueueItem,
} from "./model"

const SMALL = "h-[30px] px-[11px] text-note"

export interface DriftReading {
  state: DataState
  responseState?: DataState
  /** The server's own words for why there is no detail. */
  reason: string
  detail?: ResourceDriftDetail
  ignoreRules: readonly IgnoredFieldRule[]
  evaluatedAtUnixMs?: bigint
}

/**
 * Whether there is anything to say about why. NOT_CONFIGURED and FORBIDDEN are
 * absences the console must not narrate: one has nothing to say, the other must
 * not hint that there is something.
 */
export function canSayWhy(state: DataState): boolean {
  return (
    state === DataState.OK ||
    state === DataState.STALE ||
    state === DataState.NOT_AVAILABLE ||
    state === DataState.ERROR
  )
}

/**
 * Who changed the object, which fields, and the changes people chose to keep.
 * The writer comes from `managedFields`, which records who last wrote it.
 */
export function WhyItDiffers({
  item,
  drift,
  onKeep,
  onForget,
}: {
  item: DriftQueueItem
  drift: DriftReading
  onKeep: (pointer: string, reason: string) => void
  onForget: (rule: IgnoredFieldRule) => void
}) {
  const { state, detail } = drift
  if (!canSayWhy(state)) return null

  if (state === DataState.NOT_AVAILABLE || state === DataState.ERROR) {
    return (
      <>
        <h3 className="sr-only">Why it differs</h3>
        <p className="py-1 text-label text-(--text-secondary)">
          {drift.reason ||
            "Who changed it can't be read on this control plane right now."}
        </p>
      </>
    )
  }

  const rules = drift.ignoreRules.filter((rule) =>
    ruleMatchesResource(rule, {
      group: detail?.group,
      kind: item.kind,
      name: item.name,
      namespace: item.namespace,
    }),
  )
  const stale =
    state === DataState.STALE ||
    drift.responseState === DataState.STALE ||
    detail?.detailState === DataState.STALE
  const evaluatedAt = Number(drift.evaluatedAtUnixMs ?? BigInt(0))

  return (
    <div className="flex flex-col gap-5">
      <div>
        <h3 className="sr-only">Why it differs</h3>
        {stale ? (
          <StatusPill
            tone="unknown"
            label={`Stale${evaluatedAt > 0 ? `, looked at ${formatAgo(evaluatedAt)}` : ""}`}
          />
        ) : null}
        <p className="text-name leading-6 text-pretty">
          {detail ? <Story detail={detail} /> : "Nothing is recorded about how it changed."}
        </p>
      </div>
      {detail && detail.fields.length > 0 ? (
        <Fields detail={detail} onKeep={onKeep} />
      ) : null}
      <KeptChanges rules={rules} onForget={onForget} />
    </div>
  )
}

function Story({ detail }: { detail: ResourceDriftDetail }) {
  const when = Number(detail.lastAppliedAtUnixMs)
  return (
    <>
      {detail.lastAppliedBy ? (
        <>
          <span className="font-mono text-label">{detail.lastAppliedBy}</span> wrote it
          last{when > 0 ? `, ${formatAgo(when)}` : ""}.{" "}
        </>
      ) : (
        "Kubernetes did not record who wrote it last. "
      )}
      {driftReasonSentence(detail.reason)}
      {detail.changedFieldCount > 0
        ? ` ${detail.changedFieldCount} ${
            detail.changedFieldCount === 1 ? "field differs" : "fields differ"
          } from Git.`
        : ""}
    </>
  )
}

function Fields({
  detail,
  onKeep,
}: {
  detail: ResourceDriftDetail
  onKeep: (pointer: string, reason: string) => void
}) {
  const reasonId = useId()
  const [reason, setReason] = useState("")
  const canKeep = detail.fields.some((field) => !field.ignored)
  return (
    <div>
      <h3 className="font-cond text-count leading-6 font-semibold">Fields that differ</h3>
      <ul>
        {detail.fields.map((field) => (
          <li
            key={field.path}
            className="flex items-start gap-3 border-b border-rule py-2 last:border-b-0"
          >
            <div className="min-w-0 flex-1 text-note">
              <p className="font-mono wrap-anywhere">{field.path}</p>
              <p className="wrap-anywhere text-muted-foreground">
                Git says <span className="font-mono">{field.desired || "nothing"}</span>, the
                cluster has{" "}
                <span className="font-mono text-foreground">{field.live || "nothing"}</span>
              </p>
            </div>
            {field.ignored ? (
              <span className="text-note text-muted-foreground">Kept</span>
            ) : (
              <GuardedButton
                needs="applications.edit"
                tone="quiet"
                aria-label={`Keep the change to ${field.path}`}
                onClick={() => onKeep(field.path, reason)}
                className={SMALL}
              >
                Keep it
              </GuardedButton>
            )}
          </li>
        ))}
      </ul>
      {detail.fieldsTruncated ? (
        <p className="pt-1.5 text-note text-muted-foreground">
          The first {detail.fields.length} of {detail.changedFieldCount}. The server sends no
          more than that.
        </p>
      ) : null}
      {canKeep ? (
        <div className="pt-2">
          <label htmlFor={reasonId} className="text-note font-medium">
            Why keep it
          </label>
          <input
            id={reasonId}
            type="text"
            value={reason}
            onChange={(event) => setReason(event.target.value)}
            placeholder="Optional, such as: the autoscaler sets it"
            className="mt-1 h-9 w-full rounded-[4px] border border-input bg-card px-[11px] text-console placeholder:text-muted-foreground focus-visible:outline-2 focus-visible:outline-offset-1 focus-visible:outline-ring pointer-coarse:h-11"
          />
          <p className="pt-1 text-note text-muted-foreground">
            A change you keep no longer counts as a difference. Anyone can read the reason.
          </p>
        </div>
      ) : null}
    </div>
  )
}

function KeptChanges({
  rules,
  onForget,
}: {
  rules: readonly IgnoredFieldRule[]
  onForget: (rule: IgnoredFieldRule) => void
}) {
  if (rules.length === 0) return null
  return (
    <div className="border-t border-rule pt-3.5" data-testid="active-ignore-rules">
      <h3 className="font-cond text-count leading-6 font-semibold">
        Changes someone chose to keep
      </h3>
      <ul>
        {rules.map((rule, index) => {
          const pointers = rule.jsonPointers.join(", ")
          const scope = [
            rule.kind || "Any kind",
            rule.name ? ` ${rule.name}` : "",
            rule.namespace ? ` in ${rule.namespace}` : "",
          ].join("")
          const who = [
            rule.createdBy ? `By ${rule.createdBy}` : "",
            Number(rule.createdAtUnixMs) > 0 ? formatAgo(Number(rule.createdAtUnixMs)) : "",
          ]
            .filter(Boolean)
            .join(", ")
          return (
            <li
              key={`${rule.group}-${rule.kind}-${rule.namespace}-${rule.name}-${pointers}-${index}`}
              className="flex items-start gap-3 border-b border-rule py-2 last:border-b-0"
            >
              <div className="min-w-0 flex-1 text-note text-(--text-secondary)">
                <p className="font-mono break-all text-foreground">{pointers}</p>
                <p>{rule.reason || "No reason was written down."}</p>
                <p className="text-muted-foreground">
                  {scope}
                  {who ? `. ${who}` : ""}
                </p>
              </div>
              <GuardedButton
                needs="applications.edit"
                tone="quiet"
                onClick={() => onForget(rule)}
                aria-label={`Forget the kept change to ${pointers}`}
                className={SMALL}
              >
                Forget
              </GuardedButton>
            </li>
          )
        })}
      </ul>
    </div>
  )
}

"use client"

import { useId, useMemo, useState } from "react"

import {
  buildJsonPatch,
  JsonPatchPane,
  SplitDiffPane,
  summarizeUnifiedDiff,
  UnifiedDiffPane,
} from "@/components/dashboard/sync-diff-view"
import { Section } from "@/components/line/section"
import {
  MorphTabList,
  MorphTabPanel,
  type MorphTab,
} from "@/components/ui/morph-tabs"
import { StatusPill } from "@/components/ui/status-chip"
import type { DriftedField, ResourceDriftDetail } from "@/gen/paprika/v1/api_pb"
import { cn } from "@/lib/utils"

import { countLabel, differsFromGit, type DriftQueueItem } from "./model"

type DiffMode = "unified" | "split" | "patch"

const PANEL_ID = "object-diff-panel"
const TAB_PREFIX = "object-diff"

/** A value longer than this is code, not a figure, and is set small. */
const BIG_VALUE = 22

/** One object: the first field that changed, large, then the whole manifest. */
export function ObjectDiff({
  item,
  diff,
  apiVersion,
  detail,
  isLoading,
  isError,
}: {
  item: DriftQueueItem
  diff: string
  apiVersion: string
  /** Absent when per-field detail is not readable. */
  detail?: ResourceDriftDetail
  isLoading: boolean
  isError: boolean
}) {
  const headingId = useId()
  const [mode, setMode] = useState<DiffMode>("unified")
  const summary = useMemo(() => summarizeUnifiedDiff(diff), [diff])
  const patch = useMemo(() => (detail ? buildJsonPatch(detail.fields) : []), [detail])
  const tabs: MorphTab<DiffMode>[] = [
    { id: "unified", label: "Lines" },
    { id: "split", label: "Side by side" },
    // Without field detail there are no JSON pointers, so there is no patch.
    ...(patch.length > 0 ? [{ id: "patch" as const, label: "JSON patch" }] : []),
  ]
  const activeMode = mode === "patch" && patch.length === 0 ? "unified" : mode
  const field = detail?.fields.find((entry) => !entry.ignored) ?? detail?.fields[0]
  const unexplained = diff.trim() === "" && differsFromGit(item)
  const scope = item.namespace ? `${item.namespace}/${item.name}` : item.name
  const caption = `${apiVersion ? `${apiVersion} ` : ""}${item.kind}, ${scope}`

  return (
    <Section aria-label="Resource diff">
      <div className="flex min-h-9 flex-wrap items-center gap-x-6 gap-y-1">
        <div className="mr-auto flex min-w-0 flex-wrap items-baseline gap-x-2.5">
          <h2
            id={headingId}
            className="min-w-0 font-cond text-board leading-7 font-semibold break-words"
          >
            {item.name}
          </h2>
          <span className="text-label text-muted-foreground">
            {item.kind}
            {item.namespace ? "" : ", cluster-scoped"}
          </span>
        </div>
        <MorphTabList
          tabs={tabs}
          value={activeMode}
          onValueChange={setMode}
          label="Diff format"
          idPrefix={TAB_PREFIX}
          panelId={PANEL_ID}
          className="gap-5"
        />
      </div>

      {field ? <Change field={field} /> : null}

      <div className="flex flex-wrap items-center gap-x-4 gap-y-1 pb-3 text-note text-muted-foreground">
        <StatusPill tone={item.tone} label={item.toneLabel} />
        <span>
          {[
            item.fieldCount === undefined
              ? ""
              : `${item.fieldCount}${item.fieldsTruncated ? "+" : ""} changed ${
                  item.fieldCount === 1 ? "field" : "fields"
                }`,
            // No manifest came, so there is nothing to count.
            ...(unexplained
              ? []
              : [
                  countLabel(summary.additions, "addition"),
                  countLabel(summary.deletions, "removal"),
                ]),
          ]
            .filter(Boolean)
            .join(", ")}
        </span>
      </div>

      <MorphTabPanel
        key={activeMode}
        id={PANEL_ID}
        labelledBy={`${TAB_PREFIX}-${activeMode}`}
        direction="right"
        className="min-w-0"
      >
        {isLoading ? (
          <p role="status" className="py-3 text-label text-(--text-secondary)">
            Reading both manifests…
          </p>
        ) : isError ? (
          <p role="status" className="py-3 text-label text-status-failed-text">
            The diff could not be loaded for this object.
          </p>
        ) : activeMode === "patch" ? (
          <JsonPatchPane
            operations={patch}
            labelledBy={headingId}
            caption={`${countLabel(patch.length, "replace operation")} from the fields that changed`}
          />
        ) : unexplained ? (
          <p className="py-3 text-label text-(--text-secondary)">
            The control plane sent no lines to compare for this object.
          </p>
        ) : activeMode === "split" ? (
          <SplitDiffPane diff={diff} labelledBy={headingId} caption={caption} />
        ) : (
          <UnifiedDiffPane diff={diff} labelledBy={headingId} caption={caption} />
        )}
      </MorphTabPanel>
    </Section>
  )
}

function Change({ field }: { field: DriftedField }) {
  return (
    <div className="pt-2 pb-3">
      <p className="font-mono text-note break-all text-muted-foreground">{field.path}</p>
      <div className="flex flex-wrap items-end gap-x-7 gap-y-2 pt-1.5">
        <Value label="Git says" value={field.desired} />
        <svg
          width="60"
          height="24"
          viewBox="0 0 60 24"
          fill="none"
          strokeWidth="4"
          aria-hidden="true"
          className="mb-3.5 flex-none stroke-live max-sm:hidden"
        >
          <path d="M0 12H54M46 5l8 7-8 7" />
        </svg>
        <Value label="The cluster has" value={field.live} live />
      </div>
    </div>
  )
}

function Value({
  label,
  value,
  live = false,
}: {
  label: string
  value: string
  live?: boolean
}) {
  return (
    <div className="min-w-0">
      <p className="text-note text-muted-foreground">{label}</p>
      <p
        className={cn(
          "break-all",
          value.length > BIG_VALUE
            ? "py-2 font-mono text-label"
            : "font-cond text-[30px] leading-[34px] font-semibold tracking-[-0.5px] sm:text-figure sm:leading-[50px]",
          live && "text-live-text",
        )}
      >
        {value || "Not set"}
      </p>
    </div>
  )
}

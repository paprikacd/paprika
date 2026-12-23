"use client"

import { Section } from "@/components/line/section"
import { ConsoleButton } from "@/components/ui/console-button"
import { cn } from "@/lib/utils"

import { FIELD, Labelled } from "./page-bits"

export interface ActionDraftFields {
  title: string
  description: string
  timeoutSeconds: number
  maxAttempts: number
  onTargetConflict: string
  reconciliation: string
  pinnedImage: string
}

/** What can be changed in a draft. A published version is never touched. */
export function ActionDraftForm({
  fields,
  onChange,
  publishSummary,
  onPublishSummary,
  usesJob,
  saving,
  onSave,
  onClose,
}: {
  fields: ActionDraftFields
  onChange: (fields: ActionDraftFields) => void
  publishSummary: string
  onPublishSummary: (value: string) => void
  usesJob: boolean
  saving: boolean
  onSave: () => void
  onClose: () => void
}) {
  const set = (change: Partial<ActionDraftFields>) => onChange({ ...fields, ...change })
  return (
    <Section title="Edit the draft" className="mt-7">
      <p className="text-(--text-secondary)">What is published stays as it is.</p>
      <div className="grid gap-x-5 gap-y-4 pt-3 sm:grid-cols-2">
        <Labelled label="Name">
          <input
            type="text"
            value={fields.title}
            onChange={(e) => set({ title: e.target.value })}
            className={FIELD}
          />
        </Labelled>
        <div className="grid grid-cols-2 gap-5">
          <Labelled label="Stops after, seconds">
            <input
              type="number"
              min={1}
              value={fields.timeoutSeconds}
              onChange={(e) => set({ timeoutSeconds: Number(e.target.value) || 0 })}
              className={FIELD}
            />
          </Labelled>
          <Labelled label="Tries at most">
            <input
              type="number"
              min={1}
              value={fields.maxAttempts}
              onChange={(e) => set({ maxAttempts: Number(e.target.value) || 0 })}
              className={FIELD}
            />
          </Labelled>
        </div>
        <Labelled label="If the target moved">
          <select
            value={fields.onTargetConflict}
            onChange={(e) => set({ onTargetConflict: e.target.value })}
            className={FIELD}
          >
            <option value="refresh_and_replan">Look again and make a new plan</option>
            <option value="fail">Stop, change nothing</option>
            <option value="require_approval">Ask a person</option>
          </select>
        </Labelled>
        <Labelled label="If the answer gets lost">
          <select
            value={fields.reconciliation}
            onChange={(e) => set({ reconciliation: e.target.value })}
            className={FIELD}
          >
            <option value="reconcile_target_before_retry">Look at the target before trying again</option>
            <option value="inspect_operation_receipt">Look for the receipt</option>
            <option value="none">Nothing, it only reads</option>
          </select>
        </Labelled>
        {usesJob ? (
          <Labelled label="Image of the job, pinned by digest" className="sm:col-span-2">
            <input
              type="text"
              value={fields.pinnedImage}
              onChange={(e) => set({ pinnedImage: e.target.value })}
              className={cn(FIELD, "font-mono text-note")}
            />
          </Labelled>
        ) : null}
        <Labelled label="What it does" className="sm:col-span-2">
          <textarea
            rows={2}
            value={fields.description}
            onChange={(e) => set({ description: e.target.value })}
            className={cn(FIELD, "h-auto py-2 pointer-coarse:h-auto")}
          />
        </Labelled>
        <Labelled label="What changed, for when you publish it" className="sm:col-span-2">
          <input
            type="text"
            value={publishSummary}
            onChange={(e) => onPublishSummary(e.target.value)}
            className={FIELD}
          />
        </Labelled>
      </div>
      <div className="flex flex-wrap gap-2.5 pt-4">
        <ConsoleButton disabled={saving} onClick={onSave}>
          {saving ? "Saving" : "Save draft"}
        </ConsoleButton>
        <ConsoleButton tone="quiet" onClick={onClose}>
          Close
        </ConsoleButton>
      </div>
    </Section>
  )
}

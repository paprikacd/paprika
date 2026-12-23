"use client"

import { memo, useState } from "react"

import { Facts, Section } from "@/components/line/section"
import { SearchField } from "@/components/ui/search-field"
import type { SavedStreamQuery } from "@/gen/paprika/stream/v1/stream_pb"
import { copyToClipboard } from "@/lib/clipboard"
import { cn } from "@/lib/utils"
import { Nothing, NotKnown, plural, TextButton } from "./parts"
import { RelativeAge } from "./relative-age"
import { SaveSearchForm } from "./save-search-form"
import {
  buildCLITailCommand,
  buildMCPTailSnippet,
  filterSavedSearches,
  savedSearchInput,
  summarizeSavedFilter,
  type ActiveStreamFilterDraft,
  type SaveStreamQueryInput,
} from "./saved-search-model"

const SEARCH_FROM = 7

interface SavedSearchActions {
  onApply: (query: SavedStreamQuery) => void
  onClear: () => void
  onSave: (input: SaveStreamQueryInput) => Promise<SavedStreamQuery | null>
  onDelete: (queryId: string) => Promise<boolean>
  onRecord: (query: SavedStreamQuery) => void
}

/** Filters kept under a name. The pinned ones show; the rest are one press away. */
export const SavedSearches = memo(function SavedSearches({
  known,
  queries,
  activeId,
  current,
  busyAction,
  ...actions
}: {
  known: boolean
  queries: readonly SavedStreamQuery[]
  activeId: string | null
  /** What the page is filtered by now. */
  current: ActiveStreamFilterDraft
  busyAction: string | null
} & SavedSearchActions) {
  const [showAll, setShowAll] = useState(false)
  const [saving, setSaving] = useState(false)
  const [needle, setNeedle] = useState("")
  const pinned = queries.filter((query) => query.pinned || query.id === activeId)
  const all = showAll || pinned.length === 0
  const shown = all ? filterSavedSearches(queries, needle) : pinned
  const active = queries.find((query) => query.id === activeId)

  return (
    <Section title="Saved searches" aria-label="Saved searches">
      {all && queries.length >= SEARCH_FROM ? <SearchField label="Find a saved search" hideLabel placeholder="Name, tag or kind" value={needle} onChange={setNeedle} className="py-2" /> : null}
      {!known ? <NotKnown /> : queries.length === 0 ? (
        <Nothing>None yet. Save what you filter for to use it again here, from an agent or from the command line.</Nothing>
      ) : shown.length === 0 ? (
        <Nothing>None match &ldquo;{needle}&rdquo;.</Nothing>
      ) : (
        <ul>
          {shown.map((query) => (
            <SavedSearchRow
              key={query.id}
              query={query}
              active={query.id === activeId}
              deleting={busyAction === `saved-query:delete:${query.id}`}
              {...actions}
            />
          ))}
        </ul>
      )}
      <div className="flex flex-wrap items-center gap-x-5 pt-1">
        <TextButton disabled={!known} aria-expanded={saving} onClick={() => setSaving((value) => !value)}>
          {active ? "Save changes to this search" : "Save this search"}
        </TextButton>
        {queries.length > pinned.length && pinned.length > 0 ? (
          <TextButton aria-expanded={showAll} onClick={() => setShowAll((value) => !value)}>
            {showAll ? "Show pinned only" : `All ${queries.length}`}
          </TextButton>
        ) : null}
      </div>
      {saving ? (
        <SaveSearchForm
          key={active?.id ?? "new"}
          existing={active}
          current={current}
          saving={busyAction?.startsWith("saved-query:save:") ?? false}
          onSave={actions.onSave}
          onSaved={(query) => {
            actions.onApply(query)
            setSaving(false)
          }}
          onClose={() => setSaving(false)}
        />
      ) : null}
    </Section>
  )
})

function SavedSearchRow({ query, active, deleting, onApply, onClear, onSave, onDelete, onRecord }: {
  query: SavedStreamQuery
  active: boolean
  deleting: boolean
} & SavedSearchActions) {
  const [open, setOpen] = useState(false)
  const [copied, setCopied] = useState("")
  function copy(what: string, text: string) {
    void copyToClipboard(text).then(() => {
      setCopied(what)
      window.setTimeout(() => setCopied((value) => (value === what ? "" : value)), 1800)
    }).catch(() => {})
  }

  return (
    <li className={cn("border-b border-rule last:border-b-0", active && "bg-selected")}>
      <div className="flex items-center gap-x-3">
        <button
          type="button"
          aria-pressed={active}
          onClick={() => (active ? onClear() : onApply(query))}
          title={query.description || summarizeSavedFilter(query)}
          className="min-h-[39px] min-w-0 flex-1 cursor-pointer py-2 text-left text-[15px] leading-5 font-medium text-(--text-secondary) [overflow-wrap:anywhere] hover:text-(--text-link) aria-pressed:font-semibold aria-pressed:text-foreground pointer-coarse:min-h-11"
        >
          {query.name}
        </button>
        {active ? <TextButton onClick={onClear}>Clear</TextButton> : null}
        <TextButton aria-expanded={open} aria-label={`About ${query.name}`} onClick={() => setOpen((value) => !value)}>{open ? "Less" : "More"}</TextButton>
      </div>
      {open ? (
        <div className="flex flex-col gap-2 pb-3">
          {query.description ? <p className="text-label text-(--text-secondary)">{query.description}</p> : null}
          <Facts
            className="text-note"
            items={[
              { label: "Looks for", value: summarizeSavedFilter(query) },
              { label: "Id", value: <span className="font-mono text-meta">{query.id}</span> },
              ...(query.tags.length > 0 ? [{ label: "Tags", value: query.tags.join(", ") }] : []),
              ...(query.watchBackground ? [{ label: "Kept ready", value: "Its custom kinds are watched all the time" }] : []),
              { label: "Used", value: query.useCount > 0n ? <>{plural(query.useCount, "time")}<RelativeAge ms={query.lastUsedAtMs} prefix=", last " /></> : "Not yet" },
            ]}
          />
          <div className="flex flex-wrap gap-x-4 gap-y-1">
            <TextButton onClick={() => void onSave(savedSearchInput(query, { pinned: !query.pinned }))} aria-label={query.pinned ? `Unpin ${query.name}` : `Pin ${query.name}`}>{query.pinned ? "Unpin" : "Pin"}</TextButton>
            <TextButton onClick={() => onRecord(query)}>Record when it matches</TextButton>
            <TextButton onClick={() => copy("agent", buildMCPTailSnippet(query))} title="The tail_stream call for this saved search" aria-live="polite">{copied === "agent" ? "Copied" : "Copy for an agent"}</TextButton>
            <TextButton onClick={() => copy("command", buildCLITailCommand(query))} title={buildCLITailCommand(query)} aria-live="polite">{copied === "command" ? "Copied" : "Copy the command"}</TextButton>
            <TextButton disabled={deleting} onClick={() => void onDelete(query.id)} aria-label={`Delete ${query.name}`} className="text-status-failed-text">Delete</TextButton>
          </div>
        </div>
      ) : null}
    </li>
  )
}

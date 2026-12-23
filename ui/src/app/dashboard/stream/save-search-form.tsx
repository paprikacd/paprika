"use client"

import { useState, type FormEvent } from "react"

import { ConsoleButton } from "@/components/ui/console-button"
import type { SavedStreamQuery } from "@/gen/paprika/stream/v1/stream_pb"
import { Field, inputClass } from "./parts"
import type { ActiveStreamFilterDraft, SaveStreamQueryInput } from "./saved-search-model"
import { parseKindFilterValue } from "./stream-model"

function suggestedName({ kind, apiVersion }: { kind: string; apiVersion: string }, namespace: string): string {
  if (kind) return `${kind}${apiVersion ? ` (${apiVersion})` : ""} stream`
  return namespace ? `${namespace} stream` : ""
}

/** Keeps what the page is filtered by now, under a name. */
export function SaveSearchForm({
  existing,
  current,
  saving,
  onSave,
  onSaved,
  onClose,
}: {
  existing?: SavedStreamQuery
  current: ActiveStreamFilterDraft
  saving: boolean
  onSave: (input: SaveStreamQueryInput) => Promise<SavedStreamQuery | null>
  onSaved: (query: SavedStreamQuery) => void
  onClose: () => void
}) {
  const kind = parseKindFilterValue(current.kind)
  const [name, setName] = useState(existing?.name ?? suggestedName(kind, current.namespace))
  const [description, setDescription] = useState(existing?.description ?? "")
  const [tags, setTags] = useState(existing ? existing.tags.join(", ") : kind.kind ? "crd" : "")
  const [pinned, setPinned] = useState(existing?.pinned ?? true)
  const [watchBackground, setWatchBackground] = useState(existing?.watchBackground ?? Boolean(kind.apiVersion))
  const [error, setError] = useState("")

  async function submit(event: FormEvent) {
    event.preventDefault()
    if (!name.trim()) {
      setError("Give it a name.")
      return
    }
    setError("")
    try {
      const saved = await onSave({
        id: existing?.id,
        name: name.trim(),
        description: description.trim(),
        tags: tags.split(",").map((tag) => tag.trim().toLowerCase()).filter(Boolean),
        pinned,
        watchBackground,
        hotWindowSeconds: current.hotWindowSeconds,
        cluster: current.cluster,
        namespace: current.namespace,
        kind: kind.kind,
        apiVersion: kind.apiVersion,
        signal: current.signal,
        minSeverity: current.minSeverity,
        search: current.search,
      })
      if (saved) onSaved(saved)
    } catch (failure) {
      setError(failure instanceof Error ? failure.message : "It could not be saved.")
    }
  }

  return (
    <form onSubmit={(event) => void submit(event)} aria-label="Save this search" className="flex flex-col gap-3 pt-2 pb-1">
      <Field label="Name"><input className={inputClass} required value={name} onChange={(event) => setName(event.target.value)} /></Field>
      <Field label="What it is for"><input className={inputClass} placeholder="Not required" value={description} onChange={(event) => setDescription(event.target.value)} /></Field>
      <Field label="Tags, with commas between"><input className={inputClass} placeholder="crd, canary" value={tags} onChange={(event) => setTags(event.target.value)} /></Field>
      <label className="flex cursor-pointer items-center gap-2 text-label pointer-coarse:min-h-11"><input type="checkbox" checked={pinned} onChange={(event) => setPinned(event.target.checked)} />Pin it to this page</label>
      <label className="flex cursor-pointer items-start gap-2 text-label pointer-coarse:min-h-11"><input type="checkbox" className="mt-1" checked={watchBackground} onChange={(event) => setWatchBackground(event.target.checked)} />Watch its custom kinds all the time, so it answers at once</label>
      {error ? <p role="alert" className="text-status-failed-text">{error}</p> : null}
      <div className="flex gap-2.5">
        <ConsoleButton type="submit" disabled={saving}>{saving ? "Saving" : "Save"}</ConsoleButton>
        <ConsoleButton tone="quiet" onClick={onClose}>Cancel</ConsoleButton>
      </div>
    </form>
  )
}

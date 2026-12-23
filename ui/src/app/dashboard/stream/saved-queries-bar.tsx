"use client"

import { memo, useMemo, useState } from "react"
import {
  Bookmark,
  BookmarkPlus,
  Check,
  Copy,
  Pin,
  Radio,
  Sparkles,
  Terminal,
  Trash2,
  X,
} from "lucide-react"

import {
  StreamSeverity,
  StreamSignalKind,
  type SavedStreamQuery,
} from "@/gen/paprika/stream/v1/stream_pb"
import { ConsoleButton } from "@/components/ui/console-button"
import { cn } from "@/lib/utils"
import { parseKindFilterValue, type SignalFilterKey } from "./stream-model"

export interface ActiveStreamFilterDraft {
  cluster: string
  namespace: string
  kind: string
  signal: SignalFilterKey
  minSeverity: StreamSeverity
  search: string
  hotWindowSeconds: number
}

export interface SaveStreamQueryInput {
  id?: string
  name: string
  description?: string
  tags?: string[]
  pinned?: boolean
  watchBackground?: boolean
  hotWindowSeconds?: number
  cluster?: string
  namespace?: string
  kind?: string
  apiVersion?: string
  signal?: SignalFilterKey
  minSeverity?: StreamSeverity
  search?: string
}

const PROTO_SIGNAL_TO_UI: Partial<Record<StreamSignalKind, SignalFilterKey>> = {
  [StreamSignalKind.ANOMALY]: "anomaly",
  [StreamSignalKind.K8S_EVENT]: "k8s",
  [StreamSignalKind.K8S_RESOURCE]: "k8s",
  [StreamSignalKind.LOG]: "log",
  [StreamSignalKind.METRIC]: "metric",
  [StreamSignalKind.TRACE]: "trace",
  [StreamSignalKind.ALERT]: "alert",
  [StreamSignalKind.ROLLOUT]: "rollout",
}

export function savedQueryToKindValue(q: SavedStreamQuery): string {
  const kind = q.filter?.kinds[0] ?? ""
  const apiVersion = q.filter?.apiVersions[0] ?? ""
  if (!kind) return ""
  return apiVersion ? `${kind}@${apiVersion}` : kind
}

export function savedQueryToSignalFilter(q: SavedStreamQuery): SignalFilterKey {
  const sigs = q.filter?.signals ?? []
  if (sigs.length === 0) return "all"
  if (sigs.length === 1) {
    return PROTO_SIGNAL_TO_UI[sigs[0]] ?? "all"
  }
  const allK8s = sigs.every(
    (s) => s === StreamSignalKind.K8S_EVENT || s === StreamSignalKind.K8S_RESOURCE,
  )
  return allK8s ? "k8s" : "all"
}

export function buildMCPTailSnippet(q: SavedStreamQuery): string {
  return JSON.stringify(
    {
      tool: "tail_stream",
      arguments: {
        saved_query_id: q.id,
        wait_seconds: 10,
        max_records: 50,
        include_snapshot: true,
      },
    },
    null,
    2,
  )
}

export function buildCLITailCommand(q: SavedStreamQuery): string {
  return `paprika stream tail --saved ${q.id} --follow`
}

function summarizeSavedFilter(q: SavedStreamQuery): string {
  const f = q.filter
  if (!f) return "all stream signals"
  const parts: string[] = []
  if (f.clusters.length > 0) parts.push(`cluster:${f.clusters.join(",")}`)
  if (f.namespaces.length > 0) parts.push(`ns:${f.namespaces.join(",")}`)
  if (f.kinds.length > 0) {
    const av = f.apiVersions[0]
    parts.push(av ? `${f.kinds.join(",")}@${av}` : `kind:${f.kinds.join(",")}`)
  } else if (f.apiVersions.length > 0) {
    parts.push(`api_version:${f.apiVersions.join(",")}`)
  } else if (f.apiGroups.length > 0) {
    parts.push(`group:${f.apiGroups.join(",")}`)
  }
  if (f.minSeverity === StreamSeverity.WARNING) parts.push("sev>=warn")
  else if (f.minSeverity === StreamSeverity.ERROR) parts.push("sev>=error")
  else if (f.minSeverity === StreamSeverity.CRITICAL) parts.push("sev>=critical")
  if (f.search) parts.push(f.search)
  return parts.length > 0 ? parts.join(" · ") : "all stream signals"
}

export const SavedQueriesBar = memo(function SavedQueriesBar({
  queries,
  activeQueryId,
  currentFilter,
  busyAction,
  onApplyQuery,
  onClearActiveQuery,
  onSaveQuery,
  onDeleteQuery,
  onPromoteToTrigger,
}: {
  queries: readonly SavedStreamQuery[]
  activeQueryId: string | null
  currentFilter: ActiveStreamFilterDraft
  busyAction: string | null
  onApplyQuery: (query: SavedStreamQuery) => void
  onClearActiveQuery: () => void
  onSaveQuery: (input: SaveStreamQueryInput) => Promise<SavedStreamQuery | null>
  onDeleteQuery: (queryId: string) => Promise<boolean>
  onPromoteToTrigger: (query: SavedStreamQuery) => void
}) {
  const [libraryOpen, setLibraryOpen] = useState(false)
  const [editorOpen, setEditorOpen] = useState(false)
  const [editingId, setEditingId] = useState<string | undefined>(undefined)
  const [name, setName] = useState("")
  const [description, setDescription] = useState("")
  const [tagsRaw, setTagsRaw] = useState("")
  const [pinned, setPinned] = useState(true)
  const [watchBackground, setWatchBackground] = useState(false)
  const [saveError, setSaveError] = useState<string | null>(null)
  const [librarySearch, setLibrarySearch] = useState("")
  const [copiedKey, setCopiedKey] = useState<string | null>(null)

  const pinnedQueries = useMemo(() => queries.filter((q) => q.pinned), [queries])
  const filteredLibrary = useMemo(() => {
    const needle = librarySearch.trim().toLowerCase()
    if (!needle) return queries
    return queries.filter(
      (q) =>
        q.id.toLowerCase().includes(needle) ||
        q.name.toLowerCase().includes(needle) ||
        q.description.toLowerCase().includes(needle) ||
        q.tags.some((t) => t.toLowerCase().includes(needle)) ||
        (q.filter?.search ?? "").toLowerCase().includes(needle) ||
        (q.filter?.kinds ?? []).some((k) => k.toLowerCase().includes(needle)),
    )
  }, [librarySearch, queries])

  const openSaveCurrent = () => {
    const existing = activeQueryId ? queries.find((q) => q.id === activeQueryId) : undefined
    const parsedKind = parseKindFilterValue(currentFilter.kind)
    setEditingId(existing?.id)
    setName(
      existing?.name ??
        (parsedKind.kind
          ? `${parsedKind.kind}${parsedKind.apiVersion ? ` (${parsedKind.apiVersion})` : ""} stream`
          : currentFilter.namespace
            ? `${currentFilter.namespace} stream view`
            : ""),
    )
    setDescription(existing?.description ?? "")
    setTagsRaw(existing ? existing.tags.join(", ") : parsedKind.kind ? "crd" : "")
    setPinned(existing ? existing.pinned : true)
    setWatchBackground(existing ? existing.watchBackground : Boolean(parsedKind.apiVersion))
    setSaveError(null)
    setEditorOpen(true)
  }

  const handleCopySnippet = (key: string, text: string) => {
    if (typeof navigator !== "undefined" && navigator.clipboard?.writeText) {
      void navigator.clipboard.writeText(text).catch(() => {})
    }
    setCopiedKey(key)
    if (typeof window !== "undefined") {
      window.setTimeout(() => {
        setCopiedKey((cur) => (cur === key ? null : cur))
      }, 1800)
    }
  }

  const handleTogglePin = async (q: SavedStreamQuery) => {
    const kindVal = savedQueryToKindValue(q)
    const parsed = parseKindFilterValue(kindVal)
    await onSaveQuery({
      id: q.id,
      name: q.name,
      description: q.description,
      tags: [...q.tags],
      pinned: !q.pinned,
      watchBackground: q.watchBackground,
      hotWindowSeconds: q.hotWindowSeconds,
      cluster: q.filter?.clusters[0] ?? "",
      namespace: q.filter?.namespaces[0] ?? "",
      kind: parsed.kind,
      apiVersion: parsed.apiVersion,
      signal: savedQueryToSignalFilter(q),
      minSeverity: q.filter?.minSeverity ?? StreamSeverity.UNSPECIFIED,
      search: q.filter?.search ?? "",
    })
  }

  const handleSubmit = async (e: React.FormEvent) => {
    e.preventDefault()
    const cleanName = name.trim()
    if (!cleanName) {
      setSaveError("Name is required.")
      return
    }
    setSaveError(null)
    const parsedKind = parseKindFilterValue(currentFilter.kind)
    const tags = tagsRaw
      .split(",")
      .map((t) => t.trim().toLowerCase())
      .filter(Boolean)
    try {
      const saved = await onSaveQuery({
        id: editingId,
        name: cleanName,
        description: description.trim(),
        tags,
        pinned,
        watchBackground,
        hotWindowSeconds: currentFilter.hotWindowSeconds,
        cluster: currentFilter.cluster,
        namespace: currentFilter.namespace,
        kind: parsedKind.kind,
        apiVersion: parsedKind.apiVersion,
        signal: currentFilter.signal,
        minSeverity: currentFilter.minSeverity,
        search: currentFilter.search,
      })
      if (saved) {
        onApplyQuery(saved)
        setEditorOpen(false)
      }
    } catch (err) {
      setSaveError(err instanceof Error ? err.message : "Failed to save stream view")
    }
  }

  const saving = busyAction?.startsWith("saved-query:save:") ?? false

  return (
    <div className="space-y-2 border-b border-rule/80 bg-inset/25 px-3.5 py-2">
      <div className="flex flex-wrap items-center justify-between gap-2">
        <div className="flex min-w-0 flex-wrap items-center gap-1.5" role="group" aria-label="Saved stream views">
          <span className="inline-flex items-center gap-1 font-mono text-[11px] uppercase tracking-wide text-muted-foreground">
            <Bookmark className="size-3 text-steel-700" />
            Views:
          </span>

          {pinnedQueries.length === 0 && queries.length === 0 ? (
            <span className="font-mono text-[11px] text-muted-foreground">
              No saved views yet — save current filters to reuse in console &amp; MCP
            </span>
          ) : (
            (pinnedQueries.length > 0 ? pinnedQueries : queries.slice(0, 4)).map((q) => {
              const active = activeQueryId === q.id
              return (
                <button
                  key={q.id}
                  type="button"
                  aria-pressed={active}
                  onClick={() => (active ? onClearActiveQuery() : onApplyQuery(q))}
                  title={`${q.description || summarizeSavedFilter(q)} (ID: ${q.id})`}
                  className={cn(
                    "inline-flex cursor-pointer items-center gap-1.5 border px-2 py-0.5 font-mono text-[11px] transition-colors",
                    active
                      ? "border-primary bg-primary font-semibold text-primary-foreground"
                      : "border-rule bg-card text-foreground hover:border-steel-700",
                  )}
                >
                  <span className="max-w-[14rem] truncate">{q.name}</span>
                  {q.watchBackground ? (
                    <span
                      className={cn(
                        "inline-flex items-center gap-0.5 px-1 py-px text-[9px] uppercase tracking-wider",
                        active ? "bg-background/20 text-primary-foreground" : "bg-inset text-steel-800",
                      )}
                    >
                      <Radio className="size-2.5" />
                      CRD
                    </span>
                  ) : null}
                </button>
              )
            })
          )}
        </div>

        <div className="flex flex-none items-center gap-1.5">
          {queries.length > 0 ? (
            <button
              type="button"
              aria-expanded={libraryOpen}
              onClick={() => setLibraryOpen((v) => !v)}
              className={cn(
                "inline-flex h-7 cursor-pointer items-center gap-1 border px-2 font-cond text-meta font-medium",
                libraryOpen
                  ? "border-primary bg-primary text-primary-foreground"
                  : "border-rule bg-card text-neutral-700 hover:border-steel-700 hover:text-foreground",
              )}
            >
              Saved views ({queries.length})
            </button>
          ) : null}

          <button
            type="button"
            onClick={() => (editorOpen ? setEditorOpen(false) : openSaveCurrent())}
            aria-label="Save current stream filter"
            className="inline-flex h-7 cursor-pointer items-center gap-1 border border-rule bg-card px-2 font-cond text-meta font-medium text-steel-800 hover:border-steel-700 hover:bg-inset"
          >
            <BookmarkPlus className="size-3.5" />
            {activeQueryId ? "Update view" : "Save filter"}
          </button>
        </div>
      </div>

      {/* Inline Save / Edit Form */}
      {editorOpen ? (
        <form
          onSubmit={(e) => void handleSubmit(e)}
          aria-label="Save stream filter form"
          className="space-y-2.5 border border-steel-700/70 bg-card p-3"
        >
          <div className="flex items-center justify-between gap-2">
            <span className="font-cond text-meta font-semibold text-foreground">
              {editingId ? `Update saved view (${editingId})` : "Save reusable stream view (Console + MCP)"}
            </span>
            <button
              type="button"
              onClick={() => setEditorOpen(false)}
              aria-label="Close save filter form"
              className="cursor-pointer p-0.5 text-muted-foreground hover:text-foreground"
            >
              <X className="size-3.5" />
            </button>
          </div>

          <div className="grid grid-cols-1 gap-2 sm:grid-cols-3">
            <input
              type="text"
              aria-label="Saved view name"
              required
              placeholder="View name (e.g. Cert-Manager CRDs)"
              value={name}
              onChange={(e) => setName(e.target.value)}
              className="h-8 border border-rule bg-inset/35 px-2 font-mono text-meta text-foreground focus:border-steel-700 focus:bg-card focus:outline-none"
            />
            <input
              type="text"
              aria-label="Saved view description"
              placeholder="Optional description"
              value={description}
              onChange={(e) => setDescription(e.target.value)}
              className="h-8 border border-rule bg-inset/35 px-2 font-mono text-meta text-foreground focus:border-steel-700 focus:bg-card focus:outline-none"
            />
            <input
              type="text"
              aria-label="Saved view tags"
              placeholder="Tags (comma-separated, e.g. crd, canary)"
              value={tagsRaw}
              onChange={(e) => setTagsRaw(e.target.value)}
              className="h-8 border border-rule bg-inset/35 px-2 font-mono text-meta text-foreground focus:border-steel-700 focus:bg-card focus:outline-none"
            />
          </div>

          <div className="flex flex-wrap items-center justify-between gap-2">
            <div className="flex flex-wrap items-center gap-4 font-mono text-[11px] text-neutral-700">
              <label className="inline-flex cursor-pointer items-center gap-1.5">
                <input
                  type="checkbox"
                  checked={pinned}
                  onChange={(e) => setPinned(e.target.checked)}
                />
                Pin to toolbar
              </label>
              <label
                className="inline-flex cursor-pointer items-center gap-1.5"
                title="Keep lightweight PartialObjectMetadata CRD informers warm in the background on matching clusters so MCP tail_stream and console views respond immediately"
              >
                <input
                  type="checkbox"
                  checked={watchBackground}
                  onChange={(e) => setWatchBackground(e.target.checked)}
                />
                Keep CRD watched in background
              </label>
            </div>

            <div className="flex items-center gap-2">
              {saveError ? (
                <span className="font-mono text-[11px] text-destructive">{saveError}</span>
              ) : null}
              <ConsoleButton tone="secondary" type="button" onClick={() => setEditorOpen(false)}>
                Cancel
              </ConsoleButton>
              <ConsoleButton tone="primary" type="submit" disabled={saving}>
                {saving ? "Saving…" : editingId ? "Update view" : "Save view"}
              </ConsoleButton>
            </div>
          </div>
        </form>
      ) : null}

      {/* Expandable Saved Views Library (search, pin, copy MCP tail_stream, promote to CEL trigger, delete) */}
      {libraryOpen ? (
        <div
          aria-label="Saved stream views library"
          className="space-y-2 border border-rule bg-card p-3"
        >
          <div className="flex flex-wrap items-center justify-between gap-2">
            <input
              type="search"
              aria-label="Search saved views"
              placeholder="Filter saved views by name, ID, tag, CRD, or DSL…"
              value={librarySearch}
              onChange={(e) => setLibrarySearch(e.target.value)}
              className="h-7 min-w-[14rem] flex-1 border border-rule bg-inset/40 px-2 font-mono text-[11px] text-foreground focus:border-steel-700 focus:bg-card focus:outline-none"
            />
            <span className="font-mono text-[11px] text-muted-foreground">
              Reusable in <code className="text-foreground">tail_stream</code> &amp;{" "}
              <code className="text-foreground">query_stream</code> via <code className="text-foreground">saved_query_id</code>
            </span>
          </div>

          <div className="divide-y divide-rule/70 border border-rule/80">
            {filteredLibrary.length === 0 ? (
              <div className="px-3 py-3 font-mono text-[11px] text-muted-foreground">
                No saved views match &ldquo;{librarySearch}&rdquo;.
              </div>
            ) : (
              filteredLibrary.map((q) => {
                const active = activeQueryId === q.id
                const deleting = busyAction === `saved-query:delete:${q.id}`
                return (
                  <div
                    key={q.id}
                    className={cn(
                      "flex flex-col gap-2 px-3 py-2 sm:flex-row sm:items-center sm:justify-between",
                      active && "bg-inset/50",
                    )}
                  >
                    <div className="min-w-0 space-y-0.5">
                      <div className="flex flex-wrap items-center gap-1.5">
                        <button
                          type="button"
                          onClick={() => {
                            onApplyQuery(q)
                            setLibraryOpen(false)
                          }}
                          className="cursor-pointer font-cond text-note font-semibold text-foreground hover:text-steel-800 hover:underline"
                        >
                          {q.name}
                        </button>
                        <code className="bg-inset px-1 py-px font-mono text-[10px] text-muted-foreground">
                          {q.id}
                        </code>
                        {q.watchBackground ? (
                          <span className="inline-flex items-center gap-0.5 border border-steel-700/40 bg-inset px-1.5 py-px font-mono text-[10px] text-steel-800">
                            <Radio className="size-2.5" />
                            background CRD watch
                          </span>
                        ) : null}
                        {q.tags.map((t) => (
                          <span
                            key={t}
                            className="bg-inset/80 px-1.5 py-px font-mono text-[10px] text-neutral-700"
                          >
                            #{t}
                          </span>
                        ))}
                        {q.useCount > 0n ? (
                          <span className="font-mono text-[10px] text-muted-foreground tabular-nums">
                            · {q.useCount.toString()} runs
                          </span>
                        ) : null}
                      </div>
                      <p className="truncate font-mono text-[11px] text-muted-foreground">
                        {summarizeSavedFilter(q)}
                      </p>
                    </div>

                    <div className="flex flex-none flex-wrap items-center gap-1">
                      <button
                        type="button"
                        onClick={() => handleCopySnippet(`mcp:${q.id}`, buildMCPTailSnippet(q))}
                        title="Copy MCP tail_stream JSON call for this saved_query_id"
                        className="inline-flex h-7 cursor-pointer items-center gap-1 border border-rule bg-card px-2 font-mono text-[11px] text-neutral-700 hover:border-steel-700 hover:text-foreground"
                      >
                        {copiedKey === `mcp:${q.id}` ? (
                          <>
                            <Check className="size-3 text-emerald-700" />
                            Copied MCP
                          </>
                        ) : (
                          <>
                            <Copy className="size-3" />
                            MCP tail
                          </>
                        )}
                      </button>

                      <button
                        type="button"
                        onClick={() => handleCopySnippet(`cli:${q.id}`, buildCLITailCommand(q))}
                        title={`Copy CLI command: ${buildCLITailCommand(q)}`}
                        className="inline-flex h-7 cursor-pointer items-center gap-1 border border-rule bg-card px-2 font-mono text-[11px] text-neutral-700 hover:border-steel-700 hover:text-foreground"
                      >
                        {copiedKey === `cli:${q.id}` ? (
                          <>
                            <Check className="size-3 text-emerald-700" />
                            Copied CLI
                          </>
                        ) : (
                          <>
                            <Terminal className="size-3" />
                            CLI tail
                          </>
                        )}
                      </button>

                      <button
                        type="button"
                        onClick={() => {
                          onPromoteToTrigger(q)
                          setLibraryOpen(false)
                        }}
                        title="Promote this saved filter into an automated CEL Flight Recorder trigger"
                        className="inline-flex h-7 cursor-pointer items-center gap-1 border border-rule bg-card px-2 font-mono text-[11px] text-steel-800 hover:border-steel-700"
                      >
                        <Sparkles className="size-3" />
                        CEL trigger
                      </button>

                      <button
                        type="button"
                        onClick={() => void handleTogglePin(q)}
                        aria-label={q.pinned ? `Unpin ${q.name}` : `Pin ${q.name}`}
                        title={q.pinned ? "Unpin from quick bar" : "Pin to quick bar"}
                        className={cn(
                          "inline-flex h-7 cursor-pointer items-center border px-1.5",
                          q.pinned
                            ? "border-steel-700 bg-inset text-steel-800"
                            : "border-rule bg-card text-muted-foreground hover:text-foreground",
                        )}
                      >
                        <Pin className="size-3" />
                      </button>

                      <button
                        type="button"
                        disabled={deleting}
                        onClick={() => void onDeleteQuery(q.id)}
                        aria-label={`Delete saved view ${q.name}`}
                        title="Delete saved view"
                        className="inline-flex h-7 cursor-pointer items-center border border-rule bg-card px-1.5 text-muted-foreground hover:border-destructive/60 hover:text-destructive disabled:opacity-40"
                      >
                        <Trash2 className="size-3" />
                      </button>
                    </div>
                  </div>
                )
              })
            )}
          </div>
        </div>
      ) : null}
    </div>
  )
})

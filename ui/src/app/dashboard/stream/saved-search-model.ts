import {
  StreamSeverity,
  StreamSignalKind,
  type SavedStreamQuery,
} from "@/gen/paprika/stream/v1/stream_pb"
import {
  buildCRDTriggerDraft,
  EMPTY_RECORDING_TRIGGER_DRAFT,
  parseKindFilterValue,
  SIGNAL_FILTER_OPTIONS,
  type RecordingTriggerDraft,
  type SignalFilterKey,
} from "./stream-model"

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

/** What a saved search looks for, in one line. */
export function summarizeSavedFilter(q: SavedStreamQuery): string {
  const f = q.filter
  if (!f) return "Everything"
  const parts: string[] = []
  const signal = savedQueryToSignalFilter(q)
  if (signal !== "all") parts.push(SIGNAL_FILTER_OPTIONS.find((option) => option.key === signal)?.label ?? signal)
  if (f.kinds.length > 0) parts.push(f.apiVersions[0] ? `${f.kinds.join(", ")} (${f.apiVersions[0]})` : f.kinds.join(", "))
  else if (f.apiVersions.length > 0) parts.push(f.apiVersions.join(", "))
  else if (f.apiGroups.length > 0) parts.push(f.apiGroups.join(", "))
  if (f.namespaces.length > 0) parts.push(`in ${f.namespaces.join(", ")}`)
  if (f.clusters.length > 0) parts.push(`on ${f.clusters.join(", ")}`)
  if (f.minSeverity === StreamSeverity.WARNING) parts.push("warnings and worse")
  else if (f.minSeverity === StreamSeverity.ERROR) parts.push("errors and worse")
  else if (f.minSeverity === StreamSeverity.CRITICAL) parts.push("critical only")
  if (f.search) parts.push(`"${f.search}"`)
  return parts.length > 0 ? parts.join(", ") : "Everything"
}

export function filterSavedSearches(queries: readonly SavedStreamQuery[], needle: string): readonly SavedStreamQuery[] {
  const clean = needle.trim().toLowerCase()
  if (!clean) return queries
  return queries.filter((q) =>
    [q.id, q.name, q.description, ...q.tags, q.filter?.search ?? "", ...(q.filter?.kinds ?? [])]
      .some((text) => text.toLowerCase().includes(clean)))
}

/** The same search again, as the server wants it, with some of it changed. */
export function savedSearchInput(q: SavedStreamQuery, changes: Partial<SaveStreamQueryInput>): SaveStreamQueryInput {
  const { kind, apiVersion } = parseKindFilterValue(savedQueryToKindValue(q))
  return {
    id: q.id,
    name: q.name,
    description: q.description,
    tags: [...q.tags],
    pinned: q.pinned,
    watchBackground: q.watchBackground,
    hotWindowSeconds: q.hotWindowSeconds,
    cluster: q.filter?.clusters[0] ?? "",
    namespace: q.filter?.namespaces[0] ?? "",
    kind,
    apiVersion,
    signal: savedQueryToSignalFilter(q),
    minSeverity: q.filter?.minSeverity ?? StreamSeverity.UNSPECIFIED,
    search: q.filter?.search ?? "",
    ...changes,
  }
}

/** A recording rule that looks for what the search looks for. */
export function triggerDraftFromSavedSearch(q: SavedStreamQuery): RecordingTriggerDraft {
  const f = q.filter
  const kind = f?.kinds[0] ?? ""
  if (kind) {
    return buildCRDTriggerDraft(kind, f?.apiVersions[0] || undefined, {
      cluster: f?.clusters[0] ?? "",
      namespace: f?.namespaces[0] ?? "",
    })
  }
  const level = f?.minSeverity === StreamSeverity.CRITICAL ? 4 : f?.minSeverity === StreamSeverity.ERROR ? 3 : 2
  const clauses = [`severity_level >= ${level}`]
  if (f?.search) {
    const clean = f.search.replace(/\\/g, "\\\\").replace(/"/g, '\\"')
    clauses.push(`summary.contains("${clean}")`)
  }
  return {
    ...EMPTY_RECORDING_TRIGGER_DRAFT,
    name: `Record: ${q.name}`,
    description: q.description || `Records what the saved search ${q.id} looks for.`,
    expression: clauses.join(" && "),
    cluster: f?.clusters[0] ?? "",
    namespace: f?.namespaces[0] ?? "",
    application: f?.applications[0] ?? "",
    severity: f?.minSeverity || StreamSeverity.WARNING,
  }
}

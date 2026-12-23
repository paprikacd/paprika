import type { TriggerSchemaType } from "@/gen/paprika/stream/v1/stream_pb"
import { parseKindFilterValue } from "./stream-model"

export interface KindOption {
  value: string
  label: string
}

export interface KindOptions {
  custom: KindOption[]
  builtIn: KindOption[]
}

const builtInKinds = new Set([
  "pod", "event", "deployment", "node", "service", "statefulset",
  "daemonset", "job", "cronjob", "replicaset", "ingress", "configmap",
  "secret", "namespace", "persistentvolumeclaim",
])

/**
 * The kinds to filter by: those the stream has seen, and those the clusters
 * define once that list was read. Two APIs can share a kind (Cluster is one),
 * so such a kind is told apart by its API version.
 */
export function kindOptions(observed: readonly string[], types: readonly TriggerSchemaType[], chosen: string): KindOptions {
  const custom: KindOption[] = []
  const builtIn: KindOption[] = []
  const values = new Set<string>()
  const kinds = new Set<string>()
  const resources = types.filter((type) => type.category !== "stream_signal" && type.kind)

  const shared = new Map<string, number>()
  for (const { kind } of resources) {
    const key = kind.toLowerCase()
    shared.set(key, (shared.get(key) ?? 0) + 1)
  }

  for (const { kind, apiVersion, category } of resources) {
    const isCustom = category === "cluster_crd"
    const byVersion = apiVersion && (isCustom || (shared.get(kind.toLowerCase()) ?? 0) > 1)
    const value = byVersion ? `${kind}@${apiVersion}` : kind
    if (values.has(value.toLowerCase())) continue
    values.add(value.toLowerCase())
    kinds.add(kind.toLowerCase())
    ;(isCustom ? custom : builtIn).push({ value, label: apiVersion ? `${kind} (${apiVersion})` : kind })
  }

  for (const kind of observed) {
    const key = kind.toLowerCase()
    if (!key || values.has(key) || kinds.has(key)) continue
    values.add(key)
    ;(builtInKinds.has(key) ? builtIn : custom).push({ value: kind, label: kind })
  }

  if (chosen && !values.has(chosen.toLowerCase())) {
    const { kind, apiVersion } = parseKindFilterValue(chosen)
    custom.push({ value: chosen, label: apiVersion ? `${kind} (${apiVersion})` : kind })
  }

  const byLabel = (a: KindOption, b: KindOption) => a.label.localeCompare(b.label)
  return { custom: custom.sort(byLabel), builtIn: builtIn.sort(byLabel) }
}

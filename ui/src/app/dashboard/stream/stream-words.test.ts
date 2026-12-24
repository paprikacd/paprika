import { describe, expect, it } from "vitest"

import { SavedStreamQuery, StreamFilter, StreamSeverity, StreamSignalKind, TriggerSchemaType } from "@/gen/paprika/stream/v1/stream_pb"
import { kindOptions } from "./kind-options"
import { filterSavedSearches, savedSearchInput, summarizeSavedFilter, triggerDraftFromSavedSearch } from "./saved-search-model"
import { streamSay } from "./stream-say"

describe("streamSay", () => {
  const live = { status: "live" as const, known: true, paused: false, queued: 0, perSecond: 5.6, unusual: 3 }

  it("says the rate and what is unusual", () => {
    expect(streamSay(live)).toBe("Everything the fleet reports, as it happens. About 336 signals a minute. 3 things are unusual.")
  })

  it("does not make up a rate that was not measured", () => {
    expect(streamSay({ ...live, perSecond: undefined, unusual: 0 })).toBe("Everything the fleet reports, as it happens. Nothing is unusual.")
  })

  it("puts a stopped stream before everything else", () => {
    expect(streamSay({ ...live, paused: true, queued: 1 })).toBe("The stream is paused, and 1 new signal waits. 3 things are unusual.")
    expect(streamSay({ ...live, status: "failed" })).toBe("Not connected. What is here may be old.")
  })

  it("does not call a stream it has not heard from quiet", () => {
    expect(streamSay({ ...live, status: "connecting", known: false, unusual: 0 })).toBe("Connecting.")
  })
})

describe("kindOptions", () => {
  const type = (kind: string, apiVersion: string, category: string) => new TriggerSchemaType({ kind, apiVersion, category })

  it("tells two kinds with one name apart by their API version", () => {
    const { custom, builtIn } = kindOptions([], [
      type("Cluster", "clusters.paprika.io/v1", "cluster_crd"),
      type("Cluster", "postgresql.cnpg.io/v1", "cluster_crd"),
      type("Pod", "v1", "k8s_builtin"),
      type("log", "", "stream_signal"),
    ], "")
    expect(custom.map((option) => option.value)).toEqual(["Cluster@clusters.paprika.io/v1", "Cluster@postgresql.cnpg.io/v1"])
    expect(builtIn).toEqual([{ value: "Pod", label: "Pod (v1)" }])
  })

  it("adds what the stream has seen once, and keeps the chosen kind", () => {
    const { custom, builtIn } = kindOptions(["Pod", "pod", "Rollout"], [], "Certificate@cert-manager.io/v1")
    expect(builtIn).toEqual([{ value: "Pod", label: "Pod" }])
    expect(custom).toEqual([
      { value: "Certificate@cert-manager.io/v1", label: "Certificate (cert-manager.io/v1)" },
      { value: "Rollout", label: "Rollout" },
    ])
  })
})

describe("saved searches", () => {
  const query = new SavedStreamQuery({
    id: "web-errors",
    name: "Errors on web",
    tags: ["web"],
    pinned: true,
    filter: new StreamFilter({
      namespaces: ["web"],
      signals: [StreamSignalKind.LOG],
      minSeverity: StreamSeverity.ERROR,
      search: 'said "no"',
    }),
  })

  it("says what one looks for", () => {
    expect(summarizeSavedFilter(query)).toBe('Logs, in web, errors and worse, "said "no""')
    expect(summarizeSavedFilter(new SavedStreamQuery({ filter: new StreamFilter() }))).toBe("Everything")
  })

  it("finds one by its tag", () => {
    expect(filterSavedSearches([query], "WEB")).toEqual([query])
    expect(filterSavedSearches([query], "payments")).toEqual([])
  })

  it("keeps the rest of the search when one thing changes", () => {
    expect(savedSearchInput(query, { pinned: false })).toMatchObject({
      id: "web-errors", pinned: false, namespace: "web", signal: "log", minSeverity: StreamSeverity.ERROR, search: 'said "no"',
    })
  })

  it("becomes a recording rule with its words escaped", () => {
    expect(triggerDraftFromSavedSearch(query)).toMatchObject({
      name: "Record: Errors on web",
      expression: 'severity_level >= 3 && summary.contains("said \\"no\\"")',
      namespace: "web",
      enabled: true,
      preWindowSeconds: 120,
    })
  })
})

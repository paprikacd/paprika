import {
  exampleDashboard,
  exampleMetadata,
  exampleProviders,
  exampleQuery,
} from "./example"
import { EXAMPLE_STORAGE_KEY, readExampleWorkspace, writeExampleWorkspace } from "./example-storage"
import { addExampleSavedQueries } from "./saved-query-storage"
import { createExampleCatalogQuery } from "./example-catalog-query"
import {
  repositoryExamples,
  repositoryExampleFixtures,
  repositoryExampleProviders,
} from "./repository-examples"
import type { InsightsClient } from "./client"

export { repositoryExamples }

const catalog = createExampleCatalogQuery(repositoryExampleFixtures)
export const repositoryWorkspaceProviders = [
  ...new Map(
    [...repositoryExampleProviders, ...exampleProviders].map((provider) => [
      provider.id,
      provider,
    ]),
  ).values(),
]
export const repositoryWorkspaceQueries = [
  ...new Map(
    repositoryExamples
      .flatMap((entry) => entry.sample.savedQueries ?? [])
      .map((query) => [query.id, query]),
  ).values(),
]

/** How many groups of LIBRARY_ADDITIONS this browser's sample workspace has been offered. */
export const EXAMPLE_LIBRARY_KEY = "paprika-insights-example-library-v1"

/**
 * Sample dashboards the library gained after browsers had already stored a sample workspace, oldest group first.
 * A new example's sample dashboard ids go in a new group at the end; repository-workspace.test.ts fails until they do.
 */
export const LIBRARY_ADDITIONS: readonly (readonly string[])[] = [
  ["example-paprika-kubernetes-cluster", "example-paprika-kubernetes-namespace", "example-paprika-kubernetes-workload"],
  [
    "example-paprika-storefront-service", "example-paprika-storefront-reliability", "example-paprika-storefront-edge",
    "example-paprika-studies-grid", "example-paprika-studies-inference", "example-paprika-studies-market",
  ],
  ["example-paprika-atlas-command", "example-paprika-platform-command", "example-paprika-finops-mesh", "example-paprika-signal-lab"],
  ["example-paprika-postgres-analytics", "example-paprika-frontend-rum", "example-paprika-product-delivery", "example-paprika-component-detail"],
  [
    "example-paprika-postgres-disk",
    "example-paprika-postgres-queries",
    "example-paprika-postgres-sessions",
    "example-paprika-postgres-replication",
  ],
  ["example-paprika-control-plane"],
]

/**
 * Brings a stored sample workspace up to date with the library, before it is read. A browser stores the sample
 * workspace on its first visit, so without this a returning visitor would never get a dashboard the library gained
 * later, and a link to one would find nothing. Each group is offered once: a dashboard the visitor then removes stays
 * removed, and a workspace the visitor emptied stays empty. Storage that cannot be read or written is left alone.
 */
export function syncRepositoryExampleLibrary(storage: Pick<Storage, "getItem" | "setItem">) {
  try {
    const seen = Number.parseInt(storage.getItem(EXAMPLE_LIBRARY_KEY) ?? "0", 10)
    const offered = Number.isInteger(seen) && seen > 0 ? seen : 0
    if (offered >= LIBRARY_ADDITIONS.length) return
    const source = storage.getItem(EXAMPLE_STORAGE_KEY)
    // A workspace that was never stored is seeded with the whole library, so it has nothing to catch up on.
    if (source !== null && Array.isArray((JSON.parse(source) as { dashboards?: unknown }).dashboards)) {
      const stored = readExampleWorkspace(storage)
      const held = new Set(stored.dashboards.map((dashboard) => dashboard.id))
      const wanted = new Set(LIBRARY_ADDITIONS.slice(offered).flat())
      const added = repositoryExamples.flatMap((entry) =>
        entry.sample.dashboards.filter((dashboard) => wanted.has(dashboard.id) && !held.has(dashboard.id)).map((dashboard) => ({ entry, dashboard })))
      if (stored.dashboards.length > 0 && added.length > 0 && stored.dashboards.length + added.length <= 100) {
        writeExampleWorkspace(storage, [...stored.dashboards, ...added.map((item) => item.dashboard)], stored.activeId)
        addExampleSavedQueries(storage, [...new Set(added.map((item) => item.entry))].flatMap((entry) => entry.sample.savedQueries ?? []))
      }
    }
    storage.setItem(EXAMPLE_LIBRARY_KEY, String(LIBRARY_ADDITIONS.length))
  } catch {
    /* An unreadable or full store never prevents opening the workspace. */
  }
}

/** Seed only an untouched browser workspace. Edited or deliberately empty libraries remain intact. */
export function readRepositoryExampleWorkspace(
  storage: Pick<Storage, "getItem">,
) {
  if (storage.getItem(EXAMPLE_STORAGE_KEY) !== null)
    return readExampleWorkspace(storage)
  const dashboards = [
    ...new Map(
      [
        exampleDashboard,
        ...repositoryExamples.flatMap((entry) => entry.sample.dashboards),
      ].map((dashboard) => [dashboard.id, dashboard]),
    ).values(),
  ]
  return { dashboards, activeId: exampleDashboard.id }
}

export const repositoryWorkspaceQuery: InsightsClient["query"] = (
  request,
  signal,
) => {
  if (request.kind === "records" || request.query.includes("paprika_example_"))
    return catalog.query(request, signal)
  return exampleQuery(request, signal)
}
export const repositoryWorkspaceMetadata: InsightsClient["metadata"] = async (
  provider,
  options,
  signal,
) => {
  if (
    options.metric?.startsWith("paprika_example_") ||
    options.selector?.startsWith("paprika_example_") ||
    provider === "example-records"
  )
    return catalog.metadata(provider, options, signal)
  const previous = await exampleMetadata(provider, options, signal)
  if (options.kind !== "metrics") return previous
  const added = await catalog.metadata(provider, options, signal)
  return {
    ...previous,
    values: [...new Set([...previous.values, ...added.values])].sort(),
    truncated: previous.truncated || added.truncated,
  }
}

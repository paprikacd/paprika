import { describe, expect, it } from "vitest";
import { EXAMPLE_STORAGE_KEY } from "./example-storage";
import { EXAMPLE_SAVED_QUERIES_KEY } from "./saved-query-storage";
import {
  EXAMPLE_LIBRARY_KEY, LIBRARY_ADDITIONS, readRepositoryExampleWorkspace, repositoryExamples, repositoryWorkspaceMetadata,
  repositoryWorkspaceProviders, syncRepositoryExampleLibrary,
} from "./repository-workspace";

const metricsProvider = repositoryWorkspaceProviders.find((provider) => provider.capabilities.includes("metrics"))!;

describe("repository workspace metadata", () => {
  it("answers a label-values source for the Edge Watch cluster, so a sourced variable loads in a static export", async () => {
    const response = await repositoryWorkspaceMetadata(metricsProvider.id, { kind: "values", label: "cluster" }, undefined);
    expect(response.values).toEqual(["omega", "delta"]);
  });

  it("answers a label-values source that names a sample selector, so the Kubernetes explorer's variables load", async () => {
    const namespaces = await repositoryWorkspaceMetadata(metricsProvider.id, { kind: "values", label: "namespace", selector: "paprika_example_kubernetes_pod_ready" }, undefined);
    expect(namespaces.values).toEqual(["catalog", "checkout", "payments", "platform"]);
    const deployments = await repositoryWorkspaceMetadata(metricsProvider.id, { kind: "values", label: "deployment", selector: 'paprika_example_kubernetes_deployment_availability{namespace="payments"}' }, undefined);
    expect(deployments.values).toEqual(["fraud-worker", "ledger", "payments-api"]);
  });

  it("answers an unknown label with no values rather than failing", async () => {
    const response = await repositoryWorkspaceMetadata(metricsProvider.id, { kind: "values", label: "no_such_label" }, undefined);
    expect(response.values).toEqual([]);
  });
});

describe("a stored sample workspace and a library that has grown", () => {
  const store = (initial: Record<string, string> = {}) => {
    const values = new Map(Object.entries(initial))
    return { getItem: (key: string) => values.get(key) ?? null, setItem: (key: string, value: string) => { values.set(key, value) }, values }
  }
  const library = repositoryExamples.flatMap((entry) => entry.sample.dashboards)
  const added = LIBRARY_ADDITIONS.flat()
  const overview = { ...library.find((dashboard) => dashboard.id === "example-uptime-overview")!, title: "My preserved example" }
  const stored = (dashboards: unknown[], activeId: string) => JSON.stringify({ dashboards, activeId })
  const ids = (storage: ReturnType<typeof store>) => readRepositoryExampleWorkspace(storage).dashboards.map((dashboard) => dashboard.id)

  it("names every example dashboard added since browsers first stored the workspace", () => {
    // A new example's sample dashboards must join LIBRARY_ADDITIONS, or a returning visitor never gets them.
    expect(new Set(added).size).toBe(added.length)
    for (const id of added) expect(library.some((dashboard) => dashboard.id === id), id).toBe(true)
    expect(library.filter((dashboard) => !added.includes(dashboard.id))).toHaveLength(4)
  })

  it("seeds a first visit with the whole library and has nothing to catch up on", () => {
    const storage = store()
    syncRepositoryExampleLibrary(storage)
    expect(storage.values.has(EXAMPLE_STORAGE_KEY)).toBe(false)
    expect(storage.values.get(EXAMPLE_LIBRARY_KEY)).toBe(String(LIBRARY_ADDITIONS.length))
    expect(ids(storage)).toHaveLength(library.length + 1)
  })

  it("adds the dashboards a workspace stored on an earlier visit never had, with their saved queries, once", () => {
    const storage = store({ [EXAMPLE_STORAGE_KEY]: stored([overview], overview.id), [EXAMPLE_SAVED_QUERIES_KEY]: "[]" })
    syncRepositoryExampleLibrary(storage)
    expect(ids(storage)).toEqual([overview.id, ...added])
    const workspace = readRepositoryExampleWorkspace(storage)
    expect(workspace.activeId).toBe(overview.id)
    expect(workspace.dashboards[0].title).toBe("My preserved example")
    expect((JSON.parse(storage.values.get(EXAMPLE_SAVED_QUERIES_KEY)!) as { id: string }[]).map((query) => query.id)).toEqual(["ex-paprika-storefront-events", "ex-paprika-storefront-incidents", "ex-paprika-studies-inference-events", "ex-paprika-studies-market-sector-trend"])
    // A dashboard the visitor then removes stays removed.
    storage.setItem(EXAMPLE_STORAGE_KEY, stored(workspace.dashboards.filter((dashboard) => dashboard.id !== "example-paprika-storefront-edge"), overview.id))
    syncRepositoryExampleLibrary(storage)
    expect(ids(storage)).not.toContain("example-paprika-storefront-edge")
  })

  it("adds only the groups a workspace has not been offered", () => {
    const storage = store({ [EXAMPLE_STORAGE_KEY]: stored([overview], overview.id), [EXAMPLE_LIBRARY_KEY]: "1" })
    syncRepositoryExampleLibrary(storage)
    expect(ids(storage)).toEqual([overview.id, ...LIBRARY_ADDITIONS.slice(1).flat()])
  })

  it("leaves an emptied workspace empty and unreadable storage alone", () => {
    const emptied = store({ [EXAMPLE_STORAGE_KEY]: stored([], "") })
    syncRepositoryExampleLibrary(emptied)
    expect(ids(emptied)).toEqual([])
    expect(emptied.values.get(EXAMPLE_LIBRARY_KEY)).toBe(String(LIBRARY_ADDITIONS.length))
    const broken = store({ [EXAMPLE_STORAGE_KEY]: "{not json" })
    syncRepositoryExampleLibrary(broken)
    expect(broken.values.get(EXAMPLE_STORAGE_KEY)).toBe("{not json")
    const full = { getItem: () => stored([overview], overview.id), setItem: () => { throw new Error("quota") } }
    expect(() => syncRepositoryExampleLibrary(full)).not.toThrow()
  })
})

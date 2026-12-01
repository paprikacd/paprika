import { truncationOf } from "./truncation"
import { readFileSync } from "node:fs"
import { join } from "node:path"
import { afterEach, describe, expect, it, vi } from "vitest"
import { checksFromError, createInsightsClient, InsightsHTTPError, type InsightsSession } from "./client"
import { Severity } from "@/gen/paprika/insights/v1/checks_pb"
import { RevisionSource } from "@/gen/paprika/insights/v1/revisions_pb"
import type { Dashboard, SavedQuery } from "./schema"

const dashboard: Dashboard = {
  schemaVersion: 1,
  id: "production",
  title: "Production",
  timeRange: "1h",
  refreshInterval: 0,
  widgets: [],
}
function response(value: unknown, status = 200, headers: Record<string, string> = {}) {
  return new Response(JSON.stringify(value), {
    status,
    headers: { "Content-Type": "application/json", ...headers },
  })
}
function mockFetch(...responses: Response[]) {
  const fetcher = vi.fn()
  responses.forEach((item) => fetcher.mockResolvedValueOnce(item))
  vi.stubGlobal("fetch", fetcher)
  return fetcher
}
afterEach(() => vi.unstubAllGlobals())

describe("Insights renewable sessions", () => {
  function host() {
    let bearer: string | null = "initial"
    let principal = "account-a:1"
    const session: InsightsSession = {
      ensureToken: vi.fn(async () => bearer),
      identity: () => principal,
      recoverUnauthorized: vi.fn(async () => { bearer = "renewed"; return bearer }),
      clearRejectedSession: vi.fn((rejected) => { if (rejected === bearer) { bearer = null; principal = "anonymous:2" } }),
    }
    const onUnauthorized = vi.fn()
    return {
      session, onUnauthorized,
      rotate: () => { bearer = "rotated" },
      switchAccount: () => { bearer = "other"; principal = "account-b:2" },
      api: createInsightsClient("/api/insights", () => bearer, onUnauthorized, session),
    }
  }

  it("waits for bootstrap and replays a read once with its exact ETag after renewal", async () => {
    const { api, session } = host()
    const fetcher = mockFetch(response({ dashboards: [dashboard] }, 200, { ETag: '"v1"' }), response({}, 401), new Response(null, { status: 304 }))
    const first = await api.list()
    expect(await api.list()).toBe(first)
    expect(session.ensureToken).toHaveBeenCalledTimes(2)
    expect(session.recoverUnauthorized).toHaveBeenCalledWith("initial")
    expect(fetcher.mock.calls[2][1].headers.get("Authorization")).toBe("Bearer renewed")
    expect(fetcher.mock.calls[2][1].headers.get("If-None-Match")).toBe('"v1"')
  })

  it("keeps same-account snapshots across token rotation and discards them on account change", async () => {
    const { api, rotate, switchAccount } = host()
    const fetcher = mockFetch(response({ dashboards: [dashboard] }, 200, { ETag: '"private"' }), new Response(null, { status: 304 }), response({ dashboards: [] }))
    const first = await api.list()
    rotate()
    expect(await api.list()).toBe(first)
    switchAccount()
    expect(await api.list()).toEqual([])
    expect(fetcher.mock.calls[2][1].headers.has("If-None-Match")).toBe(false)
  })

  it("never replays a dashboard write even after successful renewal", async () => {
    const { api, session, onUnauthorized } = host()
    const fetcher = mockFetch(response({}, 401))
    await expect(api.save(dashboard, '"v1"')).rejects.toThrow(/renewed.*retry/)
    expect(session.recoverUnauthorized).toHaveBeenCalledOnce()
    expect(fetcher).toHaveBeenCalledOnce()
    expect(fetcher.mock.calls[0][1].headers.get("If-Match")).toBe('"v1"')
    expect(onUnauthorized).not.toHaveBeenCalled()
  })

  it("replays read-only provider queries with their cancellation signal", async () => {
    const { api } = host()
    const fetcher = mockFetch(response({}, 401), response({ series: [] }))
    const signal = new AbortController().signal
    await api.query({ providerId: "metrics", query: "up", kind: "metrics", start: 1, end: 2, step: 1 }, signal)
    expect(fetcher).toHaveBeenCalledTimes(2)
    expect(fetcher.mock.calls[1][1].signal).toBe(signal)
  })

  it("retains the session and avoids login redirects during temporary renewal failure", async () => {
    const { api, session, onUnauthorized } = host()
    vi.mocked(session.recoverUnauthorized).mockRejectedValue(new Error("Session service temporarily unavailable"))
    mockFetch(response({}, 401))
    await expect(api.list()).rejects.toThrow(/temporarily unavailable/)
    expect(session.clearRejectedSession).not.toHaveBeenCalled()
    expect(onUnauthorized).not.toHaveBeenCalled()
  })

  it("stops after a second unauthorized response instead of looping", async () => {
    const { api, session, onUnauthorized } = host()
    const fetcher = mockFetch(response({}, 401), response({}, 401))
    await expect(api.list()).rejects.toThrow(/Sign in/)
    expect(fetcher).toHaveBeenCalledTimes(2)
    expect(session.clearRejectedSession).toHaveBeenCalledWith("renewed")
    expect(onUnauthorized).toHaveBeenCalledOnce()
  })

  it("does not replay a request after the user changes accounts during renewal", async () => {
    const { api, session, switchAccount, onUnauthorized } = host()
    vi.mocked(session.recoverUnauthorized).mockImplementation(async () => { switchAccount(); return "other" })
    const fetcher = mockFetch(response({}, 401))
    await expect(api.list()).rejects.toThrow(/session changed/)
    expect(fetcher).toHaveBeenCalledOnce()
    expect(onUnauthorized).not.toHaveBeenCalled()
  })

  it("rejects provider data when an account changes while its response body loads", async () => {
    const { api, switchAccount } = host()
    let finish!: (value: unknown) => void
    const result = response({})
    const json = vi.spyOn(result, "json").mockReturnValue(new Promise(resolve => { finish = resolve }))
    mockFetch(result)
    const pending = api.providers()
    await vi.waitFor(() => expect(json).toHaveBeenCalled())
    switchAccount()
    finish({ providers: [{ id: "private-provider" }] })
    await expect(pending).rejects.toThrow(/session changed/)
  })
})

describe("Insights revision history client", () => {
  const revisionList = {
    dashboardId: "production",
    retentionLimit: 20,
    currentEtag: '"current"',
    revisions: [
      { number: 2, etag: '"current"', author: { subject: "human", name: "Ada" }, source: "REVISION_SOURCE_MCP", message: "Retitle", createdAtUnixMs: "1700000000000", widgetCount: 0, title: "Production", restoredFrom: 0, savedQueries: [], driftedSavedQueries: [], sizeBytes: 120, futureField: true },
      { number: 1, etag: '"first"', source: "REVISION_SOURCE_BASELINE", createdAtUnixMs: "1699999999000", widgetCount: 0, title: "Production", restoredFrom: 0, savedQueries: [], driftedSavedQueries: [], sizeBytes: 110 },
    ],
  }

  it("lists revisions with the generated decoder and ignores fields it does not know", async () => {
    const fetcher = mockFetch(response(revisionList))
    const list = await createInsightsClient().listRevisions!("production")
    expect(fetcher.mock.calls[0][0]).toBe("/api/insights/dashboards/production/revisions")
    expect(list.dashboardId).toBe("production")
    expect(list.revisions.map((revision) => revision.number)).toEqual([2, 1])
    expect(list.revisions[0].source).toBe(RevisionSource.MCP)
    expect(list.revisions[0].author?.name).toBe("Ada")
    expect(list.revisions[0].createdAtUnixMs).toBe(1700000000000n)
  })

  it("restores with the current ETag and the encoded message, and reports the revision it created", async () => {
    const restored = { ...dashboard, title: "Initial" }
    const fetcher = mockFetch(response(restored, 200, { ETag: '"restored"', "X-Paprika-Revision": "3", "X-Paprika-Restored-From": "1" }))
    const result = await createInsightsClient().restoreRevision!("production", 1, '"current"', "Restore note")
    expect(fetcher.mock.calls[0][0]).toBe("/api/insights/dashboards/production/revisions/1/restore")
    expect(fetcher.mock.calls[0][1].method).toBe("POST")
    expect(fetcher.mock.calls[0][1].headers.get("If-Match")).toBe('"current"')
    expect(fetcher.mock.calls[0][1].headers.get("X-Insights-Revision-Message")).toBe("Restore%20note")
    expect(result.dashboard.title).toBe("Initial")
    expect(result.etag).toBe('"restored"')
    expect(result.revision).toBe(3)
  })

  it("reads one revision's stored document with its content ETag", async () => {
    const fetcher = mockFetch(response({ ...dashboard, title: "Earlier" }, 200, { ETag: '"first"', "X-Paprika-Revision": "1" }))
    const result = await createInsightsClient().getRevision!("production", 1)
    expect(fetcher.mock.calls[0][0]).toBe("/api/insights/dashboards/production/revisions/1")
    expect(fetcher.mock.calls[0][1].method).toBeUndefined()
    expect(result.dashboard.title).toBe("Earlier")
    expect(result.etag).toBe('"first"')
  })

  it("sends no message header when none is given", async () => {
    const fetcher = mockFetch(response(dashboard, 200, { ETag: '"restored"', "X-Paprika-Revision": "3" }))
    await createInsightsClient().restoreRevision!("production", 1, '"current"')
    expect(fetcher.mock.calls[0][1].headers.has("X-Insights-Revision-Message")).toBe(false)
  })

  it("reports a stale restore with the reload message and writes nothing", async () => {
    const fetcher = mockFetch(response({ error: "stale" }, 412))
    const api = createInsightsClient()
    await expect(api.restoreRevision!("production", 1, '"old"')).rejects.toThrow("This dashboard changed on the server")
    expect(fetcher).toHaveBeenCalledOnce()
  })
})

describe("Insights HTTP client", () => {
  it("discovers the authenticated Observe MCP connection and keeps cancellation wired", async () => {
    const connection = { configured: true, connected: true, transport: "mcp", providerCount: 2, protocolVersion: "2025-06-18", tools: [{ name: "query_metrics", description: "Run a metrics query" }] }
    const fetcher = mockFetch(response(connection), response({ providers: [{ id: "observe-metrics", name: "Metrics", type: "prometheus", transport: "mcp", capabilities: ["metrics"] }] }))
    const api = createInsightsClient("/api/insights", () => "session-token")
    const signal = new AbortController().signal
    expect(await api.observeConnection!(signal)).toEqual(connection)
    expect(fetcher.mock.calls[0][0]).toBe("/api/insights/observe-connection")
    expect(fetcher.mock.calls[0][1].signal).toBe(signal)
    expect(fetcher.mock.calls[0][1].headers.get("Authorization")).toBe("Bearer session-token")
    expect((await api.providers())[0].transport).toBe("mcp")
  })

  it("distinguishes a disabled Observe connection from denied access", async () => {
    const disabled = { configured: false, connected: false, transport: "mcp", providerCount: 0, tools: [] }
    mockFetch(response(disabled), response({ error: "private upstream detail" }, 403))
    const api = createInsightsClient()
    expect(await api.observeConnection!()).toEqual(disabled)
    await expect(api.observeConnection!()).rejects.toThrow("Your account does not have access to Paprika Observe. Check your Observability permissions.")
  })

  it("conditionally refreshes each library and reuses its validated 304 snapshot", async () => {
    const saved: SavedQuery = { schemaVersion: 1, id: "signal", name: "Signal", providerId: "metrics", kind: "metrics", query: "up" }
    const fetcher = mockFetch(
      response({ dashboards: [dashboard] }, 200, { ETag: '\"d1\"' }),
      response({ queries: [{ ...saved, etag: '\"q1\"' }] }, 200, { ETag: '\"library1\"' }),
      new Response(null, { status: 304 }), new Response(null, { status: 304 }),
    )
    const api = createInsightsClient()
    const dashboards = await api.list(), queries = await api.listSavedQueries()
    expect(await api.list()).toBe(dashboards)
    expect(await api.listSavedQueries()).toBe(queries)
    expect(fetcher.mock.calls[2][1].headers.get("If-None-Match")).toBe('\"d1\"')
    expect(fetcher.mock.calls[3][1].headers.get("If-None-Match")).toBe('\"library1\"')
  })

  it("revalidates active dashboard ETags even when the canonical contents are unchanged", async () => {
    const fetcher = mockFetch(
      response(dashboard, 200, { ETag: '\"d1\"' }),
      response({ ...dashboard }, 200, { ETag: '\"d2\"' }),
      new Response(null, { status: 304 }),
    )
    const api = createInsightsClient()
    expect((await api.get(dashboard.id)).etag).toBe('\"d1\"')
    expect((await api.get(dashboard.id)).etag).toBe('\"d2\"')
    expect((await api.get(dashboard.id)).etag).toBe('\"d2\"')
    expect(fetcher.mock.calls[1][1].headers.get("If-None-Match")).toBe('\"d1\"')
    expect(fetcher.mock.calls[2][1].headers.get("If-None-Match")).toBe('\"d2\"')
  })

  it("keeps compressed HTTP validators separate from strong dashboard write revisions", async () => {
    const fetcher = mockFetch(
      response(dashboard, 200, { ETag: 'W/"d1"', "X-Paprika-Document-ETag": '"d1"' }),
      new Response(null, { status: 304, headers: { ETag: 'W/"d1"' } }),
      response({}, 200, { ETag: 'W/"d2"', "X-Paprika-Document-ETag": '"d2"' }),
      new Response(null, { status: 204 }),
    )
    const api = createInsightsClient()
    const loaded = await api.get(dashboard.id)
    expect(loaded.etag).toBe('"d1"')
    const revalidated = await api.get(dashboard.id)
    expect(revalidated).toBe(loaded)
    expect(revalidated.etag).toBe('"d1"')
    expect(fetcher.mock.calls[1][1].headers.get("If-None-Match")).toBe('W/"d1"')
    const nextTag = await api.save({ ...dashboard, title: "Edited from the UI" }, revalidated.etag)
    expect(fetcher.mock.calls[2][1].headers.get("If-Match")).toBe('"d1"')
    expect(nextTag).toBe('"d2"')
    await api.remove(dashboard.id, nextTag)
    expect(fetcher.mock.calls[3][1].headers.get("If-Match")).toBe('"d2"')
  })

  it("uses exact saved-query document revisions for updates and deletes through compression", async () => {
    const saved: SavedQuery = { schemaVersion: 1, id: "signal", name: "Signal", providerId: "metrics", kind: "metrics", query: "up" }
    const fetcher = mockFetch(
      response(saved, 200, { ETag: 'W/"q1"', "X-Paprika-Document-ETag": '"q1"' }),
      response({}, 200, { ETag: 'W/"q2"', "X-Paprika-Document-ETag": '"q2"' }),
      new Response(null, { status: 204 }),
    )
    const api = createInsightsClient()
    const loaded = await api.getSavedQuery(saved.id)
    expect(loaded.etag).toBe('"q1"')
    const nextTag = await api.saveSavedQuery({ ...saved, description: "Edited from the UI" }, loaded.etag)
    expect(fetcher.mock.calls[1][1].headers.get("If-Match")).toBe('"q1"')
    expect(nextTag).toBe('"q2"')
    await api.removeSavedQuery(saved.id, nextTag)
    expect(fetcher.mock.calls[2][1].headers.get("If-Match")).toBe('"q2"')
  })

  it("never reuses a previous account's cached library", async () => {
    let bearer: string | null = "first-account"
    const fetcher = mockFetch(
      response({ dashboards: [dashboard] }, 200, { ETag: '\"private\"' }),
      response({ dashboards: [] }, 200, { ETag: '\"empty\"' }),
      new Response(null, { status: 304 }),
    )
    const api = createInsightsClient("/api/insights", () => bearer)
    await api.list()
    bearer = null
    expect(await api.list()).toEqual([])
    expect(fetcher.mock.calls[1][1].headers.has("If-None-Match")).toBe(false)
    expect(fetcher.mock.calls[1][1].headers.has("Authorization")).toBe(false)
    expect(await api.list()).toEqual([])
    expect(fetcher.mock.calls[2][1].headers.get("If-None-Match")).toBe('\"empty\"')
  })

  it("does not let an earlier library response replace a newer conditional cache", async () => {
    const fetcher = vi.fn()
    let finish!: (response: Response) => void
    fetcher.mockReturnValueOnce(new Promise<Response>(resolve => { finish = resolve }))
    fetcher.mockResolvedValueOnce(response({ dashboards: [{ ...dashboard, title: "New version" }] }, 200, { ETag: '\"new\"' }))
    fetcher.mockResolvedValueOnce(new Response(null, { status: 304 }))
    vi.stubGlobal("fetch", fetcher)
    const api = createInsightsClient()
    const pending = api.list()
    await api.list()
    finish(response({ dashboards: [dashboard] }, 200, { ETag: '\"old\"' }))
    await pending
    expect((await api.list())[0].title).toBe("New version")
    expect(fetcher.mock.calls[2][1].headers.get("If-None-Match")).toBe('\"new\"')
  })

  it("rejects an old account's response when the session changes in flight", async () => {
    let bearer = "first-account"
    let finish!: (response: Response) => void
    vi.stubGlobal("fetch", vi.fn().mockReturnValue(new Promise<Response>(resolve => { finish = resolve })))
    const api = createInsightsClient("/api/insights", () => bearer)
    const pending = api.list()
    bearer = "second-account"
    finish(response({ dashboards: [dashboard] }, 200, { ETag: '\"private\"' }))
    await expect(pending).rejects.toThrow(/session changed/)
  })

  it("does not cache a response from an aborted library refresh", async () => {
    const controller = new AbortController()
    const fetcher = mockFetch(response({ dashboards: [dashboard] }, 200, { ETag: '\"old\"' }), response({ dashboards: [] }))
    const api = createInsightsClient()
    const pending = api.list(controller.signal)
    controller.abort()
    await pending
    expect(await api.list()).toEqual([])
    expect(fetcher.mock.calls[1][1].headers.has("If-None-Match")).toBe(false)
  })

  it("uses per-provider ETags without sending response metadata or resolved credentials", async () => {
    const fetcher = mockFetch(
      response({}),
      response({}),
      response({ values: ["http_requests_total"] }),
    )
    const client = createInsightsClient()
    await client.saveProvider({
      id: "metrics",
      name: "Metrics",
      type: "prometheus",
      url: "http://metrics:9090",
      managed: true,
      etag: '"p1"',
      bearerTokenEnv: "PAPRIKA_PROVIDER_TOKEN",
    })
    expect(fetcher.mock.calls[0][1].headers.get("If-Match")).toBe('"p1"')
    expect(JSON.parse(fetcher.mock.calls[0][1].body)).toEqual({
      id: "metrics",
      name: "Metrics",
      type: "prometheus",
      url: "http://metrics:9090",
      bearerTokenEnv: "PAPRIKA_PROVIDER_TOKEN",
    })
    await client.removeProvider("metrics", '"p2"')
    expect(fetcher.mock.calls[1][1].headers.get("If-Match")).toBe('"p2"')
    const controller = new AbortController()
    await client.metadata(
      "metrics",
      { kind: "values", label: "service", metric: "http_requests_total" },
      controller.signal,
    )
    expect(fetcher.mock.calls[2][0]).toBe(
      "/api/insights/providers/metrics/metadata?kind=values&label=service&metric=http_requests_total",
    )
    expect(fetcher.mock.calls[2][1].signal).toBe(controller.signal)
  })
  it("sends a label-values selector and its window only when both are given", async () => {
    const fetcher = mockFetch(response({ values: ["omega"] }), response({ values: [] }))
    const client = createInsightsClient()
    await client.metadata("metrics", { kind: "values", label: "cluster", selector: 'up{service="api"}', start: 1700000000.7, end: 1700003600 })
    expect(fetcher.mock.calls[0][0]).toBe(
      "/api/insights/providers/metrics/metadata?kind=values&label=cluster&selector=up%7Bservice%3D%22api%22%7D&start=1700000000&end=1700003600",
    )
    await client.metadata("metrics", { kind: "values", label: "cluster", start: 1700000000 })
    expect(fetcher.mock.calls[1][0]).toBe("/api/insights/providers/metrics/metadata?kind=values&label=cluster")
  })
  it("distinguishes provider administration from dashboard access and preserves provider conflicts", async () => {
    mockFetch(
      response({ error: "denied" }, 403),
      response({ error: "Provisioned providers are immutable" }, 409),
    )
    const client = createInsightsClient()
    await expect(client.providerConfigs()).rejects.toThrow(/administrator access/)
    await expect(client.removeProvider("metrics")).rejects.toThrow(
      "Provisioned providers are immutable",
    )
  })
  it("explains provider permissions without misreporting the whole workspace as inaccessible", async () => {
    mockFetch(response({ error: "forbidden" }, 403), response({ error: "forbidden" }, 403))
    const client = createInsightsClient()
    await expect(client.query({ providerId: "observe-shared", query: "up", kind: "metrics", start: 1000, end: 1100, step: 10 }, new AbortController().signal)).rejects.toThrow(/data source.*Observability permissions/)
    await expect(client.metadata("observe-shared", { kind: "metrics" })).rejects.toThrow(/data source.*Observability permissions/)
  })

  it("reads the current authentication token for each request", async () => {
    const fetcher = mockFetch(response({ providers: [] }), response({ providers: [] }))
    let token = "old-token"
    const client = createInsightsClient("/api/insights", () => token)
    await client.providers()
    expect(fetcher.mock.calls[0][1].headers.get("Authorization")).toBe("Bearer old-token")
    token = "new-token"
    await client.providers()
    expect(fetcher.mock.calls[1][1].headers.get("Authorization")).toBe("Bearer new-token")
  })

  it("does not send a bearer header when no user token exists", async () => {
    const fetcher = mockFetch(response({ providers: [] }))
    await createInsightsClient("/api/insights", () => null).providers()
    expect(fetcher.mock.calls[0][1].headers.has("Authorization")).toBe(false)
  })

  it("carries ETags from reads and uses conditional create/update/delete", async () => {
    const fetcher = mockFetch(
      response(dashboard, 200, { ETag: '"v1"' }),
      response({}, 200, { ETag: '"v2"' }),
      response({}, 201, { ETag: '"new"' }),
      response({}),
    )
    const client = createInsightsClient()
    const loaded = await client.get(dashboard.id)
    expect(loaded).toEqual({ dashboard, etag: '"v1"' })
    expect(await client.save(dashboard, loaded.etag)).toBe('"v2"')
    expect(fetcher.mock.calls[1][1].headers.get("If-Match")).toBe('"v1"')
    expect(fetcher.mock.calls[1][1].headers.has("If-None-Match")).toBe(false)
    await client.save(dashboard)
    expect(fetcher.mock.calls[2][1].headers.get("If-None-Match")).toBe("*")
    await client.remove(dashboard.id, '"v2"')
    expect(fetcher.mock.calls[3][1].headers.get("If-Match")).toBe('"v2"')
    expect(fetcher.mock.calls[3][1].method).toBe("DELETE")
  })

  it.each([409, 412])("surfaces HTTP %s as a concurrent editing conflict", async (status) => {
    mockFetch(response({ error: "conflict" }, status))
    await expect(createInsightsClient().save(dashboard, '"old"')).rejects.toThrow(
      /changed on the server/,
    )
  })

  it.each([
    [401, /Sign in/],
    [403, /does not have access/],
  ] as const)(
    "reports HTTP %s authentication and authorization failures",
    async (status, message) => {
      mockFetch(response({ error: "denied" }, status))
      await expect(createInsightsClient().list()).rejects.toThrow(message)
    },
  )

  it("asks the host to sign in once across concurrent unauthorized requests", async () => {
    mockFetch(response({}, 401), response({}, 401), response({}, 401))
    const onUnauthorized = vi.fn()
    const api = createInsightsClient("/api/insights", () => null, onUnauthorized)
    const outcomes = await Promise.allSettled([api.providers(), api.list(), api.listSavedQueries()])
    expect(outcomes.every(result => result.status === "rejected" && /Sign in/.test(result.reason.message))).toBe(true)
    expect(onUnauthorized).toHaveBeenCalledTimes(1)
  })

  it("keeps forbidden responses local instead of restarting login", async () => {
    mockFetch(response({}, 403))
    const onUnauthorized = vi.fn()
    await expect(createInsightsClient("/api/insights", () => "valid-token", onUnauthorized).list()).rejects.toThrow(/does not have access/)
    expect(onUnauthorized).not.toHaveBeenCalled()
  })

  it("does not sign out a new session when an older request returns unauthorized", async () => {
    let token = "old-token"
    let respond!: (value: Response) => void
    vi.stubGlobal("fetch", vi.fn(() => new Promise<Response>(resolve => { respond = resolve })))
    const onUnauthorized = vi.fn()
    const pending = createInsightsClient("/api/insights", () => token, onUnauthorized).list()
    token = "new-token"
    respond(response({}, 401))
    await expect(pending).rejects.toThrow(/Sign in/)
    expect(onUnauthorized).not.toHaveBeenCalled()
  })

  it("validates dashboard documents on both read and write", async () => {
    const fetcher = mockFetch(
      response({ ...dashboard, schemaVersion: 22 }),
      response({ dashboards: [{ ...dashboard, script: "x" }] }),
    )
    const client = createInsightsClient()
    await expect(client.get(dashboard.id)).rejects.toThrow()
    await expect(client.list()).rejects.toThrow()
    await expect(client.save({ ...dashboard, title: "" })).rejects.toThrow()
    expect(fetcher).toHaveBeenCalledTimes(2)
  })

  it("passes cancellation to provider queries and sends only the provider id", async () => {
    const fetcher = mockFetch(response({ series: [] }))
    const controller = new AbortController()
    const query = {
      providerId: "prometheus",
      query: "up",
      kind: "metrics" as const,
      start: 1000,
      end: 1100,
      step: 10,
    }
    await createInsightsClient().query(query, controller.signal)
    expect(fetcher.mock.calls[0][0]).toBe("/api/insights/query")
    expect(fetcher.mock.calls[0][1].signal).toBe(controller.signal)
    expect(JSON.parse(fetcher.mock.calls[0][1].body)).toEqual(query)
  })

  it("reads the server's time from the Date header of a query answer", async () => {
    const q = { providerId: "prometheus", query: "up", kind: "metrics" as const, start: 1000, end: 1100, step: 10 }
    mockFetch(response({ series: [] }, 200, { Date: "Mon, 30 Nov 2026 14:00:00 GMT" }))
    expect((await createInsightsClient().query(q, new AbortController().signal)).serverTime).toBe(Date.UTC(2026, 10, 30, 14) / 1000)
    mockFetch(response({ series: [] }))
    expect(await createInsightsClient().query(q, new AbortController().signal)).not.toHaveProperty("serverTime")
    mockFetch(response({ series: [] }, 200, { Date: "not a date" }))
    expect(await createInsightsClient().query(q, new AbortController().signal)).not.toHaveProperty("serverTime")
  })

  it("keeps a records result's truncation reason so a row cap stays a neutral fact", async () => {
    mockFetch(response({
      records: { columns: [{ key: "value", type: "number" }], rows: [[1]], truncated: true },
      truncated: true,
      truncation: { reason: "row_limit", unit: "rows" },
    }))
    const result = await createInsightsClient().query({ providerId: "records", query: "{}", kind: "records", start: 1000, end: 1100, step: 10 }, new AbortController().signal)
    expect(result.truncation).toEqual({ reason: "row_limit", unit: "rows" })
    expect(truncationOf(result)).toBe("limit")
  })

  it("returns a useful error for non-JSON gateway failures", async () => {
    mockFetch(new Response("Bad gateway", { status: 502 }))
    await expect(createInsightsClient().providers()).rejects.toThrow(/Insights is unavailable/)
  })
})


describe("saved query HTTP contracts", () => {
  const saved: SavedQuery = { schemaVersion: 1, id: "service-rate", name: "Service rate", providerId: "metrics", kind: "metrics", query: "up{service={{service}}}", parameters: [{ name: "service", type: "string" }] }
  it("reads documents and ETags and uses conditional creates, updates and deletes", async () => {
    const fetcher = mockFetch(response({ queries: [{ ...saved, etag: '\"v1\"' }] }), response(saved, 200, { ETag: '\"v1\"' }), response({}, 201, { ETag: '\"new\"' }), response({}, 200, { ETag: '\"v2\"' }), response({}))
    const api = createInsightsClient()
    const signal = new AbortController().signal
    expect(await api.listSavedQueries(signal)).toEqual([{ ...saved, etag: '\"v1\"' }])
    expect(fetcher.mock.calls[0][1].signal).toBe(signal)
    expect(await api.getSavedQuery(saved.id)).toEqual({ query: saved, etag: '\"v1\"' })
    expect(await api.saveSavedQuery(saved)).toBe('\"new\"')
    expect(fetcher.mock.calls[2][1].headers.get("If-None-Match")).toBe("*")
    expect(await api.saveSavedQuery(saved, '\"v1\"')).toBe('\"v2\"')
    expect(fetcher.mock.calls[3][1].headers.get("If-Match")).toBe('\"v1\"')
    expect(JSON.parse(fetcher.mock.calls[3][1].body)).toEqual(saved)
    await api.removeSavedQuery(saved.id, '\"v2\"')
    expect(fetcher.mock.calls[4][1].headers.get("If-Match")).toBe('\"v2\"')
  })
  it("rejects malformed templates and unresolved references before network execution", async () => {
    const fetcher = mockFetch()
    const api = createInsightsClient()
    await expect(api.saveSavedQuery({ ...saved, query: 'up{service="{{service}}"}' })).rejects.toThrow()
    await expect(api.removeSavedQuery(saved.id)).rejects.toThrow(/Reload/)
    await expect(api.query({ providerId: "metrics", query: "up", queryRef: { id: saved.id }, kind: "metrics", start: 1000, end: 1100, step: 10 }, new AbortController().signal)).rejects.toThrow(/Resolve/)
    expect(fetcher).not.toHaveBeenCalled()
  })
  it("preserves in-use errors and explains conflicting edits", async () => {
    mockFetch(response({ error: "used by dashboard production" }, 409), response({ error: "conflict" }, 412))
    const api = createInsightsClient()
    await expect(api.removeSavedQuery(saved.id, '\"old\"')).rejects.toThrow(/used by dashboard/)
    await expect(api.saveSavedQuery(saved, '\"old\"')).rejects.toThrow(/saved query changed on the server/)
  })
  it("validates every document returned by the library", async () => {
    mockFetch(response({ queries: [{ ...saved, code: "unexpected" }] }), response({ ...saved, parameters: [{ name: "factor", type: "number", defaultValue: "1" }] }))
    const api = createInsightsClient()
    await expect(api.listSavedQueries()).rejects.toThrow()
    await expect(api.getSavedQuery(saved.id)).rejects.toThrow()
  })
})

// The rejected-save and dry-run bodies the Go handlers write (internal/insights TestCheckWireGolden).
const checkGolden = JSON.parse(
  readFileSync(join(process.cwd(), "src/features/insights/testdata/checks-contract.golden.json"), "utf8"),
) as { save: Record<string, unknown>; dryRun: Record<string, unknown>; checkedSave: Record<string, unknown> & { checks: Record<string, unknown> } }

describe("dashboard checks over the wire", () => {
  it("posts the document as the save would send it to the dry run and returns its findings", async () => {
    const fetcher = mockFetch(response(checkGolden.dryRun))
    const report = await createInsightsClient().validate!(dashboard)
    expect(fetcher.mock.calls[0][0]).toBe("/api/insights/dashboards/validate")
    expect(fetcher.mock.calls[0][1].method).toBe("POST")
    expect(JSON.parse(fetcher.mock.calls[0][1].body).document).toMatchObject({ id: "production" })
    expect(report.issues).toHaveLength(2)
    expect(report.issues[0].severity).toBe(Severity.ERROR)
    expect(report.errorCount).toBe(2)
  })

  it("throws a failed dry run as any other failure, with no findings", async () => {
    mockFetch(response({ error: "validation service unavailable" }, 503))
    const failure = await createInsightsClient().validate!(dashboard).catch((error: unknown) => error)
    expect(failure).toBeInstanceOf(InsightsHTTPError)
    expect(checksFromError(failure)).toBeUndefined()
  })

  it("reports a dry run that does not answer in ten seconds as a failed check", async () => {
    vi.useFakeTimers()
    try {
      vi.stubGlobal("fetch", vi.fn((_: string, init: RequestInit) => new Promise((_resolve, reject) => {
        init.signal?.addEventListener("abort", () => reject(new DOMException("aborted", "AbortError")))
      })))
      const pending = createInsightsClient().validate!(dashboard).catch((error: unknown) => error)
      await vi.advanceTimersByTimeAsync(10_000)
      expect((await pending as Error).message).toBe("The check did not finish within 10 seconds.")
    } finally {
      vi.useRealTimers()
    }
  })

  it("leaves a caller's own cancellation as the abort, not a timeout", async () => {
    const caller = new AbortController()
    vi.stubGlobal("fetch", vi.fn((_: string, init: RequestInit) => new Promise((_resolve, reject) => {
      init.signal?.addEventListener("abort", () => reject(new DOMException("aborted", "AbortError")))
    })))
    const pending = createInsightsClient().validate!(dashboard, caller.signal).catch((error: unknown) => error)
    caller.abort()
    expect(((await pending) as Error).name).toBe("AbortError")
  })

  it("carries a rejected save's findings on the error for the caller to show", async () => {
    mockFetch(response(checkGolden.save, 400))
    const failure = await createInsightsClient().save(dashboard, '"v1"').catch((error: unknown) => error)
    expect(failure).toBeInstanceOf(InsightsHTTPError)
    expect((failure as Error).message).toBe(checkGolden.save.error)
    const checks = checksFromError(failure)
    expect(checks?.issues.map((issue) => issue.pointer)).toEqual([
      "/widgets/1/options/thresholds/1/color",
      "/widgets/0/layout/w",
    ])
    expect(checks?.errorCount).toBe(2)
  })

  it("reads the warnings from a checked save and asks the server for them", async () => {
    const fetcher = mockFetch(response(checkGolden.checkedSave, 200, { ETag: '"v2"' }))
    const result = await createInsightsClient().saveChecked!(dashboard, '"v1"')
    expect(fetcher.mock.calls[0][0]).toBe("/api/insights/dashboards/production?checks=true")
    expect(result.etag).toBe('"v2"')
    expect(result.checks?.issues.map((issue) => issue.ruleId)).toEqual(["stat.density"])
    expect(result.checks?.warningCount).toBe(1)
  })

  it("leaves checks absent when a checked save comes from a server without them", async () => {
    mockFetch(response({ id: "production", title: "Production" }))
    const result = await createInsightsClient().saveChecked!(dashboard)
    expect(result.checks).toBeUndefined()
  })

  it("treats a committed checked save with a body that is not JSON as saved, without findings", async () => {
    mockFetch(new Response("ok", { status: 200, headers: { ETag: '"v2"' } }))
    const result = await createInsightsClient().saveChecked!(dashboard, '"v1"')
    expect(result).toEqual({ etag: '"v2"' })
  })

  it("still replays a checked save that the capacity gate refused", async () => {
    const fetcher = mockFetch(response({}, 429, { "Retry-After": "0" }), response(checkGolden.checkedSave))
    const result = await createInsightsClient().saveChecked!(dashboard, '"v1"')
    expect(fetcher).toHaveBeenCalledTimes(2)
    expect(result.checks?.warningCount).toBe(1)
  })
})

describe("starter HTTP contracts", () => {
  const starter = {
    id: "service-overview",
    title: "Service overview",
    description: "The RED signals.",
    widgetCount: 1,
    variables: ["service"],
    providers: ["metrics"],
    tiles: [{ type: "timeseries", x: 0, y: 0, w: 12, h: 4 }],
  };
  const bundle = {
    kind: "PaprikaDashboardLibrary",
    schemaVersion: 1,
    dashboards: [{ ...dashboard, id: "service-overview", title: "Service overview", widgets: [{ id: "rate", title: "Rate", type: "timeseries", providerId: "metrics-provider-id", query: "up", unit: "", layout: { x: 0, y: 0, w: 12, h: 4 } }] }],
  };

  it("lists starters through the authenticated read path", async () => {
    const fetcher = mockFetch(response({ starters: [starter] }, 200, { ETag: '"s1"' }));
    const list = await createInsightsClient().listStarters!();
    expect(list).toEqual([starter]);
    expect(fetcher.mock.calls[0][0]).toBe("/api/insights/starters");
    expect(fetcher.mock.calls[0][1].method).toBeUndefined();
  });

  it("reads one starter as a portable bundle that the import review parses", async () => {
    const fetcher = mockFetch(response(bundle, 200, { ETag: '"b1"' }));
    const value = await createInsightsClient().getStarter!("service-overview");
    expect(fetcher.mock.calls[0][0]).toBe("/api/insights/starters/service-overview");
    expect(value.dashboards.map((document) => document.id)).toEqual(["service-overview"]);
    expect(value.savedQueries).toBeUndefined();
  });

  it("encodes the starter id in the path", async () => {
    const fetcher = mockFetch(response(bundle));
    await createInsightsClient().getStarter!("a/b");
    expect(fetcher.mock.calls[0][0]).toBe("/api/insights/starters/a%2Fb");
  });

  it("surfaces a missing starter with the server's message", async () => {
    mockFetch(response({ error: "starter not found" }, 404));
    await expect(createInsightsClient().getStarter!("missing")).rejects.toMatchObject({ status: 404, message: "starter not found" });
  });

  it("rejects a bundle that the dashboard schema does not accept", async () => {
    mockFetch(response({ kind: "PaprikaDashboardLibrary", schemaVersion: 1, dashboards: [{ ...dashboard, id: "BAD ID" }] }));
    await expect(createInsightsClient().getStarter!("service-overview")).rejects.toThrow();
  });
});

describe("Insights managed dashboards client", () => {
  const record = { manager: "terraform", source: "github.com/acme/dashboards", appliedAt: "2026-12-01T00:00:00Z" }

  it("reads the managed map from the summary listing and ignores a malformed record", async () => {
    const fetcher = mockFetch(response({ dashboards: [], managed: { production: record, broken: { manager: "pulumi", source: "x", appliedAt: "y" } } }))
    const managed = await createInsightsClient().managed!()
    expect(managed).toEqual({ production: record })
    expect(String(fetcher.mock.calls[0][0])).toMatch(/\/dashboards\?summary=true$/)
  })

  it("returns an empty map when the listing carries no managed field", async () => {
    mockFetch(response({ dashboards: [dashboard] }))
    expect(await createInsightsClient().managed!()).toEqual({})
  })

  it("releases a dashboard by deleting its ownership record", async () => {
    const fetcher = mockFetch(new Response(null, { status: 204 }))
    await createInsightsClient().release!("production")
    expect(String(fetcher.mock.calls[0][0])).toMatch(/\/dashboards\/production\/ownership$/)
    expect(fetcher.mock.calls[0][1].method).toBe("DELETE")
  })

  it("surfaces a managed 409 with the server's message and record", async () => {
    mockFetch(response({ error: "this dashboard is managed by terraform from github.com/acme/dashboards; change it there, or release it first", managed: record }, 409))
    const error = await createInsightsClient().save(dashboard, '"v1"').catch((reason: unknown) => reason)
    expect(error).toBeInstanceOf(InsightsHTTPError)
    expect((error as Error).message).toBe("this dashboard is managed by terraform from github.com/acme/dashboards; change it there, or release it first")
    expect((error as { managed?: unknown }).managed).toEqual(record)
  })
})

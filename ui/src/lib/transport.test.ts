import { Code, ConnectError } from "@connectrpc/connect"
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest"

import { AccessRefusal } from "@/gen/paprika/v1/api_pb"

const mockSession = vi.hoisted(() => ({
  identity: "user-a",
}))

vi.mock("./session-request", () => ({
  sessionFetch: vi.fn(),
  sessionIdentity: () => mockSession.identity,
}))

vi.mock("./browser-session", () => ({
  ensureValidSession: vi.fn(async () => {}),
}))

import {
  clearInFlightReads,
  createTransport,
  deduplicatedSessionFetch,
  isRenewableRead,
  plainRefusal,
} from "./transport"

describe("plainRefusal", () => {
  it("shows a refusal by roles without the code before it", () => {
    const sentence = "You're a Viewer on application prod/web. Syncing needs Deployer."
    const refusal = new ConnectError(sentence, Code.PermissionDenied, undefined, [new AccessRefusal({ role: "deployer" })])
    expect(plainRefusal(refusal)).toBe(refusal)
    expect(refusal.message).toBe(sentence)
  })

  it("leaves every other error alone", () => {
    const denied = new ConnectError("unauthorized", Code.PermissionDenied)
    expect((plainRefusal(denied) as Error).message).toBe("[permission_denied] unauthorized")
    const broken = new Error("boom")
    expect(plainRefusal(broken)).toBe(broken)
  })
})

describe("isRenewableRead", () => {
  it("recognizes read-only saved stream query RPCs", () => {
    expect(isRenewableRead("/paprika.stream.v1.StreamService/ListSavedQueries")).toBe(true)
    expect(isRenewableRead("/paprika.stream.v1.StreamService/GetSavedQuery")).toBe(true)
    expect(isRenewableRead("/paprika.stream.v1.StreamService/SaveSavedQuery")).toBe(false)
    expect(isRenewableRead("/paprika.stream.v1.StreamService/WatchStream")).toBe(false)
  })
})

describe("deduplicatedSessionFetch", () => {
  beforeEach(() => {
    mockSession.identity = "user-a"
    clearInFlightReads()
  })

  afterEach(() => {
    clearInFlightReads()
  })

  it("coalesces concurrent identical renewable reads and gives each caller an independent Response clone", async () => {
    let resolveFetch!: (res: Response) => void
    const fetcher = vi.fn(() => new Promise<Response>((resolve) => { resolveFetch = resolve }))

    const url = "/paprika.v1.PaprikaService/GetSystemStatus"
    const init: RequestInit = {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ attentionLimit: 12 }),
    }

    const p1 = deduplicatedSessionFetch(url, init, fetcher)
    const p2 = deduplicatedSessionFetch(url, init, fetcher)
    expect(fetcher).toHaveBeenCalledTimes(1)

    resolveFetch(new Response(JSON.stringify({ total: "42" }), {
      status: 200,
      headers: { "Content-Type": "application/json" },
    }))

    const [r1, r2] = await Promise.all([p1, p2])
    expect(await r1.json()).toEqual({ total: "42" })
    expect(await r2.json()).toEqual({ total: "42" })

    // After settlement, a subsequent call issues a fresh fetch (no stale caching here).
    const fetcher2 = vi.fn(async () => new Response(JSON.stringify({ total: "43" }), { status: 200 }))
    const r3 = await deduplicatedSessionFetch(url, init, fetcher2)
    expect(fetcher2).toHaveBeenCalledTimes(1)
    expect(await r3.json()).toEqual({ total: "43" })
  })

  it("never coalesces mutations or requests from different sessions", async () => {
    const mutationFetcher = vi.fn(async () => new Response("{}", { status: 200 }))
    await Promise.all([
      deduplicatedSessionFetch("/paprika.v1.PaprikaService/SyncApplication", { method: "POST", body: "{}" }, mutationFetcher),
      deduplicatedSessionFetch("/paprika.v1.PaprikaService/SyncApplication", { method: "POST", body: "{}" }, mutationFetcher),
    ])
    expect(mutationFetcher).toHaveBeenCalledTimes(2)

    const resolvers: Array<(res: Response) => void> = []
    const sessionFetcher = vi.fn(() => new Promise<Response>((resolve) => { resolvers.push(resolve) }))
    const url = "/paprika.v1.PaprikaService/GetSystemStatus"
    const init: RequestInit = { method: "POST", body: "{}" }

    mockSession.identity = "alice"
    const pAlice = deduplicatedSessionFetch(url, init, sessionFetcher)
    mockSession.identity = "bob"
    const pBob = deduplicatedSessionFetch(url, init, sessionFetcher)
    expect(sessionFetcher).toHaveBeenCalledTimes(2)

    resolvers[0](new Response(JSON.stringify({ who: "alice" }), { status: 200 }))
    resolvers[1](new Response(JSON.stringify({ who: "bob" }), { status: 200 }))
    expect(await (await pAlice).json()).toEqual({ who: "alice" })
    expect(await (await pBob).json()).toEqual({ who: "bob" })
  })

  it("keeps the shared fetch alive if only one waiter aborts, and cancels it when all waiters abort", async () => {
    let sharedSignal: AbortSignal | undefined
    let resolveFetch!: (res: Response) => void
    const fetcher = vi.fn((_input: RequestInfo | URL, init?: RequestInit) => {
      sharedSignal = init?.signal ?? undefined
      return new Promise<Response>((resolve) => { resolveFetch = resolve })
    })

    const c1 = new AbortController()
    const c2 = new AbortController()
    const url = "/paprika.v1.PaprikaService/GetDataSources"
    const p1 = deduplicatedSessionFetch(url, { method: "POST", body: "{}", signal: c1.signal }, fetcher)
    const p2 = deduplicatedSessionFetch(url, { method: "POST", body: "{}", signal: c2.signal }, fetcher)

    c1.abort(new Error("caller-1 cancelled"))
    await expect(p1).rejects.toThrow("caller-1 cancelled")
    expect(sharedSignal?.aborted).toBe(false)

    resolveFetch(new Response(JSON.stringify({ ok: true }), { status: 200 }))
    expect(await (await p2).json()).toEqual({ ok: true })

    // Now verify aborting the sole waiter aborts the underlying fetch signal.
    let soleSignal: AbortSignal | undefined
    const fetcher2 = vi.fn((_input: RequestInfo | URL, init?: RequestInit) => {
      soleSignal = init?.signal ?? undefined
      return new Promise<Response>(() => {})
    })
    const c3 = new AbortController()
    const p3 = deduplicatedSessionFetch(url, { method: "POST", body: "{}", signal: c3.signal }, fetcher2)
    c3.abort(new Error("sole-caller cancelled"))
    await expect(p3).rejects.toThrow("sole-caller cancelled")
    expect(soleSignal?.aborted).toBe(true)
  })
})

describe("createTransport", () => {
  it("reuses singleton transports per wire format", () => {
    const json1 = createTransport()
    const json2 = createTransport({ useBinaryFormat: false })
    const bin1 = createTransport({ useBinaryFormat: true })
    const bin2 = createTransport({ useBinaryFormat: true })
    expect(json1).toBe(json2)
    expect(bin1).toBe(bin2)
    expect(json1).not.toBe(bin1)
  })
})

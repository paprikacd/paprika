"use client"

import { ConnectError } from "@connectrpc/connect"
import { createConnectTransport } from "@connectrpc/connect-web"
import { AccessRefusal } from "@/gen/paprika/v1/api_pb"
import { sessionFetch, sessionIdentity } from "./session-request"
import { ensureValidSession } from "./browser-session"

// Explicit read-only RPCs, reviewed against PaprikaService. New methods default
// to no replay, including streaming calls and anything that can apply changes.
const renewableReads = new Set([
  "ListWorkloads", "GetWorkload", "ListCompute", "GetComputePod", "ListPipelines", "ListReleases", "ListStages", "ListApplications", "ListPolicies",
  "ListApplicationSets", "GetApplicationSet", "ListNotificationConfigs", "GetApplication",
  "ListGateStatus", "ListRollouts", "GetRollout", "ListAnalysisRuns", "GetAnalysisRun",
  "GetPipeline", "GetArtifact", "ListArtifacts", "GetStepLogs", "GetResource",
  "GetResourceTree", "GetResourceLogs", "GetResourceTreeDetailed", "ListInvestigatorPlugins",
  "QueryApplications", "QueryFleetMap", "QueryFleetMatrix", "GetSystemStatus", "GetDataSources",
  "ListClusters", "GetCluster", "QueryApplicationSignals", "QueryCost", "ListSourceEvents",
  "ListRolloutHistory", "ListPipelineRuns", "GetPipelineRun", "GetRevisionInfo",
  "GetApplicationOwnership", "ListDriftDetails", "GetFleetDriftReview", "GetApplicationLifecycle", "GetApplicationSyncWindows", "GetPipelineRetryPreview", "GetReleaseRollbackPlan", "GetApplicationPromotion", "GetRolloutHold", "GetRolloutDecisionEvidence", "GetDeploymentPreflight", "GetArtifactComposer", "ReviewArtifactPublication", "GetDeploymentExecutionJournal", "ListReleaseTrainPlans", "GetReleaseTrainPlan", "ReviewReleaseTrainPlan", "ListRunbookChecklists", "GetRunbookChecklist", "RunChecklistDiagnosticRead", "GetClusterCapacityScenarios", "ListInvestigationCasebooks", "GetInvestigationCasebook", "CompareCasebookWithCurrent", "GetIncidentReplay", "ListWorkflowActions", "GetWorkflowAction", "TestWorkflowActionFixture", "ListWorkflowRuns", "GetWorkflowRun",
  "ListObservabilityProviders", "GetObservabilityUsage", "ListObservabilityProviderTypes",
  "GetObservabilityProviderType", "GetMyAccess", "GetAccessReport", "GetSystemHealth", "ValidatePipelineYAML",
])

const renewableWorkflowReads = new Set([
  "ListAgentTasks", "GetAgentTask", "EvaluateAgentFixture",
  "ListWorkflowDefinitions", "GetWorkflowDefinition", "ValidateWorkflowDraft", "TestWorkflowDraft",
  "ListEffectInvocations", "GetEffectInvocation", "EvaluateEffectSafetyScenario",
  "GetRunInspector", "TestRunRecordedInputs",
])

const renewableIntelligenceReads = new Set([
  "ListIncidentCases", "GetIncidentCase", "EvaluateIncidentIntelligenceFixture",
  "GetTemporalSystemAtlas", "GetRecoveryRehearsal", "GetAgentOpsBoard", "GetIncidentMemory",
  "CompileMissionDashboard", "GetResilienceRiskWorkspace", "GetAIWorkloadTraceFixture",
])

const renewableStreamReads = new Set([
  "GetStreamSnapshot",
  "GetRecordingTriggerSchema",
  "ListRecordingTriggers",
  "ListIncidentCapsules",
  "GetIncidentCapsule",
  "GetRolloutGuardian",
  "ListSavedQueries",
  "GetSavedQuery",
])

export function isRenewableRead(input: RequestInfo | URL): boolean {
  const url = typeof input === "string" ? input : input instanceof URL ? input.href : input.url
  const path = new URL(url, "http://localhost").pathname
  const prefix = "/paprika.v1.PaprikaService/"
  if (path.startsWith(prefix)) return renewableReads.has(path.slice(prefix.length))
  const wfPrefix = "/paprika.workflows.v1.WorkflowPlatformService/"
  if (path.startsWith(wfPrefix)) return renewableWorkflowReads.has(path.slice(wfPrefix.length))
  const intelPrefix = "/paprika.intelligence.v1.IntelligenceService/"
  if (path.startsWith(intelPrefix)) return renewableIntelligenceReads.has(path.slice(intelPrefix.length))
  const streamPrefix = "/paprika.stream.v1.StreamService/"
  return path.startsWith(streamPrefix) && renewableStreamReads.has(path.slice(streamPrefix.length))
}

export interface TransportOptions {
  /** Use compact binary protobuf wire format instead of Connect JSON. */
  useBinaryFormat?: boolean
}

/**
 * A refusal by roles is written for people: what they are, what it needs and
 * who to ask. Views show an error's message, so leave out the code before it.
 */
export function plainRefusal(error: unknown): unknown {
  if (error instanceof ConnectError && error.findDetails(AccessRefusal).length > 0) error.message = error.rawMessage
  return error
}

interface InFlightRead {
  controller: AbortController
  waiters: number
  promise: Promise<Response>
}

const inFlightReads = new Map<string, InFlightRead>()

/** Drop any tracked in-flight read coalescers (e.g. when switching sessions or in tests). */
export function clearInFlightReads() {
  for (const entry of inFlightReads.values()) {
    entry.controller.abort()
  }
  inFlightReads.clear()
}

function headerValue(headers: HeadersInit | undefined, name: string): string {
  if (!headers) return ""
  const lower = name.toLowerCase()
  if (headers instanceof Headers) return headers.get(name) ?? ""
  if (Array.isArray(headers)) {
    for (const [k, v] of headers) {
      if (k.toLowerCase() === lower) return v
    }
    return ""
  }
  for (const [k, v] of Object.entries(headers)) {
    if (k.toLowerCase() === lower) return v
  }
  return ""
}

function serializeDedupeBody(body: BodyInit | null | undefined): string | null {
  if (body === undefined || body === null) return ""
  if (typeof body === "string") return `s:${body}`
  if (body instanceof Uint8Array) {
    let hex = "b:"
    for (let i = 0; i < body.byteLength; i += 1) {
      hex += body[i].toString(16).padStart(2, "0")
    }
    return hex
  }
  if (body instanceof ArrayBuffer) {
    return serializeDedupeBody(new Uint8Array(body))
  }
  return null
}

function buildInFlightReadKey(input: RequestInfo | URL, init?: RequestInit): string | null {
  if (!isRenewableRead(input)) return null
  const method = (init?.method ?? (input instanceof Request ? input.method : "GET")).toUpperCase()
  if (method !== "POST" && method !== "GET") return null
  const contentType = headerValue(init?.headers, "content-type")
  if (contentType.startsWith("application/connect+")) return null
  const bodyKey = serializeDedupeBody(init?.body)
  if (bodyKey === null) return null
  const rawUrl = typeof input === "string" ? input : input instanceof URL ? input.href : input.url
  const parsed = new URL(rawUrl, "http://localhost")
  const accept = headerValue(init?.headers, "accept")
  return `${sessionIdentity()}\0${method}\0${parsed.pathname}${parsed.search}\0${contentType}\0${accept}\0${bodyKey}`
}

function abortReason(signal: AbortSignal): unknown {
  if (signal.reason !== undefined) return signal.reason
  return new DOMException("The operation was aborted.", "AbortError")
}

/**
 * Coalesces simultaneous identical read-only unary ConnectRPC fetches within the
 * same authenticated session. Each caller receives an independent `Response`
 * clone and its own abort lifecycle: aborting one caller leaves other waiters
 * undisturbed, while aborting the last waiter cancels the underlying request.
 */
export function deduplicatedSessionFetch(
  input: RequestInfo | URL,
  init?: RequestInit,
  fetcher: typeof sessionFetch = sessionFetch,
): Promise<Response> {
  const key = buildInFlightReadKey(input, init)
  if (key === null) {
    return fetcher(input, init, isRenewableRead(input))
  }
  const callerSignal = init?.signal ?? undefined
  if (callerSignal?.aborted) {
    return Promise.reject(abortReason(callerSignal))
  }

  let entry = inFlightReads.get(key)
  if (!entry) {
    const controller = new AbortController()
    const sharedInit: RequestInit = { ...init, signal: controller.signal }
    const created: InFlightRead = {
      controller,
      waiters: 0,
      promise: fetcher(input, sharedInit, true).finally(() => {
        if (inFlightReads.get(key) === created) {
          inFlightReads.delete(key)
        }
      }),
    }
    inFlightReads.set(key, created)
    entry = created
  }

  const activeEntry = entry
  activeEntry.waiters += 1

  return new Promise<Response>((resolve, reject) => {
    let settled = false
    const onAbort = () => {
      if (settled) return
      settled = true
      activeEntry.waiters -= 1
      if (activeEntry.waiters <= 0) {
        if (inFlightReads.get(key) === activeEntry) {
          inFlightReads.delete(key)
        }
        activeEntry.controller.abort(callerSignal ? abortReason(callerSignal) : undefined)
      }
      reject(callerSignal ? abortReason(callerSignal) : new DOMException("The operation was aborted.", "AbortError"))
    }
    callerSignal?.addEventListener("abort", onAbort, { once: true })

    activeEntry.promise.then(
      (response) => {
        if (settled) return
        settled = true
        callerSignal?.removeEventListener("abort", onAbort)
        resolve(response.clone())
      },
      (error: unknown) => {
        if (settled) return
        settled = true
        callerSignal?.removeEventListener("abort", onAbort)
        reject(error)
      },
    )
  })
}

type ConnectTransport = ReturnType<typeof createConnectTransport>

let sharedJsonTransport: ConnectTransport | undefined
let sharedBinaryTransport: ConnectTransport | undefined

function buildConnectTransport(useBinaryFormat: boolean): ConnectTransport {
  return createConnectTransport({
    baseUrl: "",
    useBinaryFormat,
    interceptors: [(next) => async (request) => {
      await ensureValidSession()
      const principal = sessionIdentity()
      const response = await next(request).catch((error: unknown) => {
        throw plainRefusal(error)
      })
      // Unary decoding may finish after the fetch returned headers.
      if (sessionIdentity() !== principal) throw new Error("Your session changed. Refresh before continuing.")
      return response
    }],
    fetch: (input, init) => deduplicatedSessionFetch(input, init),
  })
}

export function createTransport(options?: TransportOptions): ConnectTransport {
  if (options?.useBinaryFormat) {
    sharedBinaryTransport ??= buildConnectTransport(true)
    return sharedBinaryTransport
  }
  sharedJsonTransport ??= buildConnectTransport(false)
  return sharedJsonTransport
}

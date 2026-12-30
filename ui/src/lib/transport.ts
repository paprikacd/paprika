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

export function createTransport(options?: TransportOptions) {
  return createConnectTransport({
    baseUrl: "",
    useBinaryFormat: options?.useBinaryFormat ?? false,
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
    fetch: (input, init) => sessionFetch(input, init, isRenewableRead(input)),
  })
}

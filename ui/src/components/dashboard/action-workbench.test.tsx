import { render, screen, waitFor } from "@testing-library/react"
import userEvent from "@testing-library/user-event"
import { describe, expect, it, vi } from "vitest"

import {
  WorkflowActionAdapter,
  WorkflowActionCapabilities,
  WorkflowActionCompensation,
  WorkflowActionContractSpec,
  WorkflowActionCredentialRef,
  WorkflowActionDetail,
  WorkflowActionDownstreamBinding,
  WorkflowActionDraft,
  WorkflowActionField,
  WorkflowActionFixtureResult,
  WorkflowActionFixtureStep,
  WorkflowActionOperationPreview,
  WorkflowActionSummary,
  WorkflowActionTargetBinding,
  WorkflowActionVerificationRule,
  WorkflowActionVersion,
} from "@/gen/paprika/v1/api_pb"
import { ActionWorkbench, type WorkflowActionClient } from "./action-workbench"

function makeFixtures() {
  const adapters = [
    new WorkflowActionAdapter({
      kind: "native",
      displayName: "Paprika native adapter",
      status: "supported",
      summary: "Maintained native operations.",
    }),
    new WorkflowActionAdapter({
      kind: "kubernetes_job",
      displayName: "Kubernetes Job adapter",
      status: "supported",
      summary: "Isolated Job with pinned digest.",
      requiresPinnedImage: true,
      requiresJobTransport: true,
    }),
    new WorkflowActionAdapter({
      kind: "http",
      displayName: "HTTP webhook adapter",
      status: "unavailable",
      unavailableReason: "HTTP adapter unavailable until verified.",
    }),
    new WorkflowActionAdapter({
      kind: "mcp",
      displayName: "MCP tool adapter",
      status: "unavailable",
      unavailableReason: "MCP adapter unavailable until verified.",
    }),
  ]

  const specV2 = new WorkflowActionContractSpec({
    actionId: "kubernetes.patch-env",
    title: "Restore connection pool",
    description: "Updates DB_POOL_MAX with optimistic revision precondition.",
    executor: "native",
    implementationIdentity: "native://paprika.io/actions/kubernetes.patch-env@1.2.0",
    effectType: "mutate_config",
    effectSummary: "Update environment variable",
    inputs: [
      new WorkflowActionField({ name: "resourceRef", type: "resource_ref", required: true, bindingHint: "{{ resourceRef }}" }),
      new WorkflowActionField({ name: "desiredPool", type: "integer", required: true, unit: "connections", bindingHint: "{{ desiredPool }}" }),
    ],
    outputs: [
      new WorkflowActionField({ name: "operationReceipt", type: "object", required: true }),
      new WorkflowActionField({ name: "observedResourceVersion", type: "string", required: true }),
    ],
    verificationRules: [
      new WorkflowActionVerificationRule({ name: "db_pool_max", observedKey: "DB_POOL_MAX", operator: "equals", expectedRef: "desiredPool" }),
    ],
    targetBinding: new WorkflowActionTargetBinding({
      permittedConnections: ["production/omega", "staging/omega"],
      permittedTargetKinds: ["Deployment"],
      preconditionFields: ["expectedRevision"],
      onTargetConflict: "refresh_and_replan",
      defaultConnection: "production/omega",
    }),
    credentials: [
      new WorkflowActionCredentialRef({
        refName: "cluster-patch-sa",
        secretRef: "paprika-system/omega-cluster-credentials",
        requiredPermission: "deployments.patch",
        redactedInReceipts: true,
      }),
    ],
    capabilities: new WorkflowActionCapabilities({
      timeoutSeconds: 60,
      maxAttempts: 2,
      operationKeyTemplate: "run + step + invocation",
      cancellation: "supported",
      asyncCompletion: "synchronous",
      retryClassification: "transient_only",
      reconciliation: "reconcile_target_before_retry",
      verification: "post_state_check",
      recoveryBoundaryNotice: "Incident recovery is checked by the workflow.",
      compensation: new WorkflowActionCompensation({ supported: true, compensationActionId: "kubernetes.patch-env" }),
    }),
    fixtureValuesJson: `{"resourceRef":"commerce/checkout-api-canary","expectedRevision":"v2.8.1","expectedPool":5,"desiredPool":50}`,
  })

  const detail = new WorkflowActionDetail({
    actionId: "kubernetes.patch-env",
    namespace: "commerce",
    project: "payments",
    revision: "builtin-v2",
    builtin: true,
    publishedVersions: [
      new WorkflowActionVersion({
        version: 2,
        digest: "sha256:abcdef0123456789abcdef0123456789",
        publishedAtUnixMs: BigInt(1_764_600_000_000),
        publishedBy: "paprika-catalog",
        summary: "Added lost-response reconciliation",
        immutable: true,
        spec: specV2,
      }),
    ],
    canonicalJson: `{"actionId":"kubernetes.patch-env"}`,
  })

  const validFixture = new WorkflowActionFixtureResult({
    scenario: "valid_change",
    outcome: "passed",
    valid: true,
    stubbed: true,
    productionCallBlocked: true,
    safetyNotice: "Preview fixture · no production call",
    summary: "Preview valid with zero production calls.",
    steps: [new WorkflowActionFixtureStep({ name: "Validate inputs", status: "passed", detail: "Passed." })],
    preview: new WorkflowActionOperationPreview({
      targetKind: "Deployment",
      targetRef: "commerce/checkout-api-canary",
      expectedRevision: "v2.8.1",
      observedRevision: "v2.8.1",
      diffLines: ["- DB_POOL_MAX = 5", "+ DB_POOL_MAX = 50"],
    }),
    syntheticResultJson: `{"observedResourceVersion":"fixture-rv-43"}`,
    downstreamBindings: [new WorkflowActionDownstreamBinding({ fieldName: "observedResourceVersion", bound: true, valueJson: `"fixture-rv-43"` })],
    credentialsRedacted: true,
  })

  return { adapters, detail, specV2, validFixture }
}

describe("ActionWorkbench", () => {
  it("reports honest adapter availability, renders contracts, edits drafts, publishes immutable versions, and runs stubbed fixtures", async () => {
    const { adapters, detail, specV2, validFixture } = makeFixtures()
    const draftedDetail = new WorkflowActionDetail({
      ...detail,
      revision: "rev-draft-3",
      draft: new WorkflowActionDraft({
        draftVersion: 3,
        basedOnVersion: 2,
        updatedBy: "alice",
        validForPublish: true,
        spec: new WorkflowActionContractSpec({ ...specV2, title: "Restore connection pool v3" }),
      }),
    })

    const mockClient: WorkflowActionClient = {
      listWorkflowActions: vi.fn().mockResolvedValue({
        actions: [
          new WorkflowActionSummary({
            actionId: "kubernetes.patch-env",
            namespace: "commerce",
            project: "payments",
            title: "Restore connection pool",
            executor: "native",
            effectType: "mutate_config",
            latestPublishedVersion: 2,
          }),
        ],
        adapters,
        productionSafetyNotice: "Preview fixture · no production call",
        jobTransportNotice: "Dependencies and artifact declarations do not imply data transport.",
        credentialIsolationNotice: "Credential references are retained separately.",
      }),
      getWorkflowAction: vi.fn().mockResolvedValue({
        action: detail,
        adapters,
        productionSafetyNotice: "Preview fixture · no production call",
        jobTransportNotice: "Dependencies and artifact declarations do not imply data transport.",
        credentialIsolationNotice: "Credential references are retained separately.",
      }),
      saveWorkflowActionDraft: vi.fn().mockResolvedValue({
        action: draftedDetail,
        validationIssues: [],
        validForPublish: true,
      }),
      publishWorkflowActionVersion: vi.fn().mockResolvedValue({
        action: new WorkflowActionDetail({
          ...detail,
          revision: "v3-published",
          publishedVersions: [
            ...detail.publishedVersions,
            new WorkflowActionVersion({
              version: 3,
              digest: "sha256:333333333333333333333333",
              immutable: true,
              spec: draftedDetail.draft?.spec,
            }),
          ],
        }),
        publishedVersion: { version: 3, digest: "sha256:333333333333333333333333" },
        validationIssues: [],
      }),
      testWorkflowActionFixture: vi.fn().mockResolvedValue({
        actionId: "kubernetes.patch-env",
        evaluatedTargetLabel: "Published v2",
        result: validFixture,
      }),
    }

    const user = userEvent.setup()
    render(<ActionWorkbench namespace="commerce" project="payments" client={mockClient} />)

    // Honest adapter discovery shows HTTP & MCP unavailable
    expect(await screen.findByText("HTTP adapter unavailable until verified.")).toBeInTheDocument()
    expect(screen.getByText("MCP adapter unavailable until verified.")).toBeInTheDocument()
    expect(screen.getByRole("group", { name: "What Restore connection pool takes and gives" })).toBeInTheDocument()
    expect(screen.getByText(/Preview fixture · no production call/)).toBeInTheDocument()

    // Secrets stay apart from the inputs
    await user.click(screen.getByRole("button", { name: "Setup" }))
    expect(screen.getByText("paprika-system/omega-cluster-credentials")).toBeInTheDocument()
    expect(screen.getByText(/Credential references are retained separately/)).toBeInTheDocument()

    // Create a draft without mutating v2
    await user.click(screen.getByRole("button", { name: "Make a draft" }))
    await user.click(screen.getByRole("button", { name: "Save draft" }))
    await waitFor(() => expect(mockClient.saveWorkflowActionDraft).toHaveBeenCalledTimes(1))
    expect(await screen.findByText(/Version 2 is in use, version 3 is a draft/)).toBeInTheDocument()

    // Publish immutable v3
    await user.click(screen.getByRole("button", { name: "Publish version 3" }))
    await waitFor(() => expect(mockClient.publishWorkflowActionVersion).toHaveBeenCalledTimes(1))
    expect(await screen.findByText(/Version 3 is published/)).toBeInTheDocument()

    // Switch to Tests and run all 5 fixture tests
    await user.click(screen.getByRole("button", { name: /^Tests\s*5$/ }))
    await user.click(screen.getByRole("button", { name: "Try all five" }))
    await waitFor(() => expect(mockClient.testWorkflowActionFixture).toHaveBeenCalledWith(expect.objectContaining({ scenario: "lost_response" })))

    // Switch to Versions and verify immutable v3 + v2 rows exist
    await user.click(screen.getByRole("button", { name: /^Versions\s*2$/ }))
    expect(screen.getByRole("button", { name: "Look at version 3" })).toBeInTheDocument()
    expect(screen.getByRole("button", { name: "Look at version 2" })).toBeInTheDocument()
  })
})

import { QueryClient, QueryClientProvider } from "@tanstack/react-query"
import { render, screen, waitFor } from "@testing-library/react"
import userEvent from "@testing-library/user-event"
import { beforeEach, describe, expect, it, vi } from "vitest"

const mockClient = vi.hoisted(() => ({
  getDeploymentPreflight: vi.fn(),
}))

vi.mock("@/lib/use-application-data", () => ({
  applicationClient: mockClient,
}))

import {
  DataState,
  PreflightCapabilityState,
  PreflightOperationAction,
  PreflightResourceStatus,
} from "@/gen/paprika/v1/api_pb"
import { DeploymentPreflightWorkbench } from "./deployment-preflight-workbench"

function renderWorkbench(props?: Partial<Parameters<typeof DeploymentPreflightWorkbench>[0]>) {
  const qc = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  })
  return render(
    <QueryClientProvider client={qc}>
      <DeploymentPreflightWorkbench
        namespace="production"
        name="checkout"
        stages={["staging", "production"]}
        {...props}
      />
    </QueryClientProvider>
  )
}

const SAMPLE_PREFLIGHT = {
  state: DataState.OK,
  unavailableReason: "",
  application: { namespace: "production", name: "checkout" },
  candidateVersion: "v2.8.1",
  releaseName: "checkout-v2-8-1",
  planId: "pln-042abc",
  contentHash: "abcdef1234567890abcdef1234567890",
  configHash: "1234567890abcdef1234567890abcdef",
  observedAtUnixMs: BigInt(Date.UTC(2026, 10, 14, 3, 25, 0)),
  expiresAtUnixMs: BigInt(Date.UTC(2026, 10, 14, 3, 40, 0)),
  target: {
    clusterNamespace: "fleet",
    clusterName: "mel-prod",
    clusterLabel: "mel-prod",
    stageName: "production",
    targetNamespace: "production",
    clusterMode: "direct",
    managementPolicies: ["Observe", "Apply", "Prune"],
  },
  applyCapability: {
    operation: "apply",
    state: PreflightCapabilityState.SUPPORTED,
    detail: "Supported via direct Kubernetes API apply.",
  },
  readCapability: {
    operation: "read",
    state: PreflightCapabilityState.SUPPORTED,
    detail: "Authorized live reads against resolved target cluster.",
  },
  verificationCapability: {
    operation: "verification",
    state: PreflightCapabilityState.SUPPORTED,
    detail: "Verification checks are configured for post-deploy execution.",
  },
  hooksCapability: {
    operation: "hooks",
    state: PreflightCapabilityState.UNSUPPORTED,
    detail: "Required hook(s) (PreSync Job/db-migrate) cannot run on this target.",
  },
  rolloutCapability: {
    operation: "rollout",
    state: PreflightCapabilityState.NOT_CHECKED,
    detail: "Rollout progression is not simulated during read-only preflight.",
  },
  admissionCapability: {
    operation: "admission",
    state: PreflightCapabilityState.SUPPORTED,
    detail: "2 check(s) passed via server-side dryRun=All.",
  },
  resources: [
    {
      group: "apps",
      version: "v1",
      kind: "Deployment",
      name: "checkout-api",
      namespace: "production",
      action: PreflightOperationAction.UPDATE,
      status: PreflightResourceStatus.ADMISSION_PASSED,
      statusDetail: "Server-side dryRun=All update passed (1 field change(s)).",
      admissionState: PreflightCapabilityState.SUPPORTED,
      admissionDetail: "dryRun=All Update accepted by target API server.",
      pruneProtected: false,
      pruneProtectionReason: "",
      changedFieldCount: 1,
      actionableFieldCount: 1,
      ignoredFieldCount: 0,
      fields: [
        {
          path: "/spec/replicas",
          live: "2",
          desired: "4",
          ignored: false,
          fieldManager: "paprika",
        },
      ],
      liveResourceVersion: "42",
      lastAppliedBy: "paprika",
      owner: "payments",
      onCall: "#payments-oncall",
    },
    {
      group: "",
      version: "v1",
      kind: "ConfigMap",
      name: "checkout-config",
      namespace: "production",
      action: PreflightOperationAction.CREATE,
      status: PreflightResourceStatus.ADMISSION_PASSED,
      statusDetail: "Server-side dryRun=All create passed on target cluster.",
      admissionState: PreflightCapabilityState.SUPPORTED,
      admissionDetail: "dryRun=All Create accepted by target API server.",
      pruneProtected: false,
      pruneProtectionReason: "",
      changedFieldCount: 0,
      actionableFieldCount: 0,
      ignoredFieldCount: 0,
      fields: [],
      liveResourceVersion: "",
      lastAppliedBy: "",
      owner: "payments",
      onCall: "#payments-oncall",
    },
    {
      group: "",
      version: "v1",
      kind: "Service",
      name: "checkout-legacy",
      namespace: "production",
      action: PreflightOperationAction.PROPOSED_PRUNE,
      status: PreflightResourceStatus.BLOCKED,
      statusDetail: "Proposed prune requires review.",
      admissionState: PreflightCapabilityState.SUPPORTED,
      admissionDetail: "dryRun=All Delete accepted by target API server.",
      pruneProtected: false,
      pruneProtectionReason: "",
      changedFieldCount: 0,
      actionableFieldCount: 0,
      ignoredFieldCount: 0,
      fields: [],
      liveResourceVersion: "11",
      lastAppliedBy: "paprika",
      owner: "payments",
      onCall: "#payments-oncall",
    },
  ],
  hooks: [
    {
      kind: "Job",
      name: "db-migrate",
      namespace: "production",
      phase: "PreSync",
      deletePolicy: "BeforeHookCreation",
      capabilityState: PreflightCapabilityState.UNSUPPORTED,
      capabilityDetail: "Required hook unsupported on target.",
    },
  ],
  localPolicyFindings: [
    {
      policyName: "require-team-label",
      severity: "warning",
      action: "warn",
      passed: false,
      message: "missing team label",
    },
  ],
  admissionPassedCount: 2,
  admissionFailedCount: 0,
  admissionUnknownCount: 0,
  localPolicyFailedCount: 0,
  blockers: ["Required hook(s) (PreSync Job/db-migrate) cannot run on this target."],
  pointInTimeNotice:
    "Preflight is point-in-time evidence only; no changes were applied. Passed checks do not make multi-resource apply atomic or guarantee eventual workload health.",
  revalidationNotice:
    "Plan results are bound to candidate content hash, configuration hash, target identity, and observation time. Later execution revalidates live state and rejects expired or drifted plans.",
  noChangesApplied: true,
}

describe("DeploymentPreflightWorkbench", () => {
  beforeEach(() => {
    mockClient.getDeploymentPreflight.mockReset()
    mockClient.getDeploymentPreflight.mockResolvedValue(SAMPLE_PREFLIGHT)
  })

  it("renders mixed evidence, selects proposed prune by default, and omits Deploy now", async () => {
    renderWorkbench()

    await waitFor(() => {
      expect(screen.getByText(/Deployment preflight: checkout v2\.8\.1/)).toBeInTheDocument()
    })

    // Strictly read-only: No changes applied badge present and NO Deploy now button.
    expect(screen.getByTestId("preflight-no-changes-badge")).toHaveTextContent("No changes applied")
    expect(screen.queryByRole("button", { name: /deploy now/i })).not.toBeInTheDocument()

    // Mixed evidence: 2 admission checks passed do NOT clear the unsupported required hook blocker.
    expect(screen.getByTestId("preflight-blockers")).toHaveTextContent("db-migrate")
    expect(screen.getByTestId("capability-admission")).toHaveTextContent("Supported")
    expect(screen.getByTestId("capability-hooks")).toHaveTextContent("Unsupported")
    expect(screen.getByTestId("capability-rollout")).toHaveTextContent("Not checked")

    // Default inspector highlights Proposed prune (checkout-legacy) and shows Evidence + Schematic.
    const inspector = screen.getByTestId("preflight-inspector")
    expect(inspector).toHaveTextContent("Service: checkout-legacy")
    expect(inspector).toHaveTextContent("2 checks passed")
    expect(inspector).toHaveTextContent("Unsupported")
    expect(inspector).toHaveTextContent("Not checked")

    // Local policy section stays separate from server admission.
    expect(screen.getByText("require-team-label")).toBeInTheDocument()

    // Clicking Deployment row switches inspector and displays changed fields, then Inspect prune returns to checkout-legacy.
    const user = userEvent.setup()
    await user.click(screen.getByTestId("preflight-row-checkout-api"))
    expect(inspector).toHaveTextContent("Deployment: checkout-api")
    expect(inspector).toHaveTextContent("/spec/replicas")

    await user.click(screen.getByRole("button", { name: /inspect prune/i }))
    expect(inspector).toHaveTextContent("Service: checkout-legacy")
  })

  it("re-queries when switching target stage or toggling dryRun=All admission", async () => {
    renderWorkbench()
    await waitFor(() => {
      expect(screen.getByText(/Deployment preflight: checkout v2\.8\.1/)).toBeInTheDocument()
    })

    const user = userEvent.setup()
    await user.click(screen.getByRole("button", { name: "staging" }))
    await waitFor(() => {
      expect(mockClient.getDeploymentPreflight).toHaveBeenCalledWith(
        expect.objectContaining({ stage: "staging", includeAdmission: true })
      )
    })

    await user.click(screen.getByRole("button", { name: /dryRun=All: On/i }))
    await waitFor(() => {
      expect(mockClient.getDeploymentPreflight).toHaveBeenCalledWith(
        expect.objectContaining({ stage: "staging", includeAdmission: false })
      )
    })
  })
})

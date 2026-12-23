import { QueryClient, QueryClientProvider } from "@tanstack/react-query"
import { render, screen, waitFor, within } from "@testing-library/react"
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
import { stopsOf } from "./preflight-line"
import { planCounts, preflightSay } from "./preflight-plan"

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
      expect(screen.getByRole("heading", { name: /^Dry run of checkout v2\.8\.1:\s*1 new\s*,\s*1 changed\s*,\s*1 removed$/ })).toBeInTheDocument()
    })

    // Strictly read-only: nothing here deploys.
    expect(screen.queryByRole("button", { name: /^(deploy|sync)( now)?$/i })).not.toBeInTheDocument()

    // Mixed evidence: 2 admission checks passed do NOT clear the unsupported required hook blocker.
    expect(screen.getByTestId("preflight-blockers")).toHaveTextContent("db-migrate")
    expect(screen.getByTestId("preflight-blockers")).toHaveTextContent("does not lift this")
    expect(screen.getByTestId("capability-admission")).toHaveTextContent("2 checks passed")
    expect(screen.getByTestId("capability-hooks")).toHaveTextContent("Unsupported")
    expect(screen.getByTestId("capability-rollout")).toHaveTextContent("Not checked")

    // What would be removed is the first thing to read.
    const inspector = screen.getByTestId("preflight-inspector")
    expect(within(inspector).getByRole("heading", { name: "checkout-legacy" })).toBeInTheDocument()
    expect(inspector).toHaveTextContent("Proposed prune requires review.")
    expect(inspector).toHaveTextContent("dryRun=All Delete accepted by target API server.")
    expect(inspector).toHaveTextContent("Blocked")

    // Our own rules stay apart from what the server said, and hooks from both.
    const user = userEvent.setup()
    expect(screen.getByText("require-team-label")).toBeInTheDocument()
    expect(screen.getByText("Warning")).toBeInTheDocument()
    await user.click(screen.getByRole("button", { name: "Hooks 1" }))
    expect(screen.getByText(/Required hook unsupported on target/)).toBeInTheDocument()

    await user.click(screen.getByRole("button", { name: "This plan" }))
    expect(screen.getByText("pln-042abc")).toBeInTheDocument()
    expect(screen.getByText(/no changes were applied/)).toBeInTheDocument()

    // Another stop shows its fields; the removed ones lead back.
    await user.click(screen.getByTestId("preflight-row-checkout-api"))
    await user.click(within(inspector).getByRole("button", { name: "Fields 1" }))
    expect(inspector).toHaveTextContent("checkout-api")
    expect(inspector).toHaveTextContent("/spec/replicas")

    await user.click(screen.getByRole("button", { name: "1 removed" }))
    expect(within(inspector).getByRole("heading", { name: "checkout-legacy" })).toBeInTheDocument()
  })

  it("re-queries when switching target stage or toggling dryRun=All admission", async () => {
    renderWorkbench()
    await waitFor(() => {
      expect(screen.getByRole("heading", { name: /^Dry run of checkout v2\.8\.1:\s*1 new\s*,\s*1 changed\s*,\s*1 removed$/ })).toBeInTheDocument()
    })

    const user = userEvent.setup()
    await user.click(screen.getByRole("button", { name: "staging" }))
    await waitFor(() => {
      expect(mockClient.getDeploymentPreflight).toHaveBeenCalledWith(
        expect.objectContaining({ stage: "staging", includeAdmission: true })
      )
    })

    await user.click(screen.getByRole("button", { name: "Server checks it too" }))
    await waitFor(() => {
      expect(mockClient.getDeploymentPreflight).toHaveBeenCalledWith(
        expect.objectContaining({ stage: "staging", includeAdmission: false })
      )
    })
  })

  it("puts hooks and objects in the order they would run", () => {
    const plan = SAMPLE_PREFLIGHT as unknown as Parameters<typeof preflightSay>[0]
    const after = { ...plan.hooks[0], name: "smoke", phase: "PostSync", capabilityState: PreflightCapabilityState.SUPPORTED } as (typeof plan.hooks)[number]
    expect(stopsOf(plan.resources, [after, plan.hooks[0]]).map((stop) => [stop.name, stop.words])).toEqual([
      ["db-migrate", "Cannot run here"],
      ["checkout-api", "Changes 1 field"],
      ["checkout-config", "New"],
      ["checkout-legacy", "Removal blocked"],
      ["smoke", "Runs last"],
    ])
    expect(planCounts(plan.resources)).toEqual({ created: 1, changed: 1, removed: 1, protected: 0 })
    expect(preflightSay(plan)).toBe("A dry run on production. Nothing has changed, and one thing blocks it.")
    expect(preflightSay({ ...plan, blockers: [] } as unknown as typeof plan)).toBe(
      "A dry run on production. Nothing has changed, and nothing stands in the way."
    )
  })
})

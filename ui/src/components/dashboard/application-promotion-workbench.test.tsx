import { QueryClient, QueryClientProvider } from "@tanstack/react-query"
import { render as rtlRender, screen, waitFor } from "@testing-library/react"
import userEvent from "@testing-library/user-event"
import { beforeEach, describe, expect, it, vi } from "vitest"

const mockClient = vi.hoisted(() => ({
  getApplicationPromotion: vi.fn(),
  approveApplicationPromotion: vi.fn(),
  retryApplicationPromotionVerification: vi.fn(),
  approveGate: vi.fn(),
}))

vi.mock("@/lib/use-application-data", () => ({
  applicationClient: mockClient,
}))

import { PromotionReviewState } from "@/gen/paprika/v1/api_pb"

import { ApplicationPromotionWorkbench } from "./application-promotion-workbench"

function renderWithQuery(ui: React.ReactElement) {
  const queryClient = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  })
  return rtlRender(
    <QueryClientProvider client={queryClient}>{ui}</QueryClientProvider>
  )
}

function f22AwaitingApprovalResponse(overrides: Record<string, unknown> = {}) {
  return {
    namespace: "payments",
    name: "checkout",
    applicationUid: "uid-app-checkout-prod",
    generation: BigInt(5),
    observedGeneration: BigInt(5),
    resourceVersion: "4201",
    syncPolicy: "Manual",
    configured: true,
    state: PromotionReviewState.APPROVAL_REQUIRED,
    stateLabel: "Approval required",
    blockedReason: "PromotionAwaitingApproval",
    blockedMessage: "Waiting for candidate-specific promotion approval.",
    evidenceObservedAtUnixMs: BigInt(1794367500000),
    routeLabel: "checkout-staging → production",
    targetStage: "production",
    targetCluster: "mel-prod",
    desiredTargetConfigHash: "a".repeat(64),
    acceptedMatchesDesiredConfig: true,
    acceptedDeployment: {
      releaseName: "rel-280",
      releaseUid: "uid-rel-280-full",
      revision: "v2.8.0",
      configHash: "a".repeat(64),
      targetStage: "production",
      targetCluster: "mel-prod",
      componentDigest: "sha256:accepteddigest280",
      observedAtUnixMs: BigInt(1794367500000),
      observedGeneration: BigInt(5),
      deployed: true,
    },
    candidate: {
      sourceApplicationNamespace: "payments",
      sourceApplicationName: "checkout-staging",
      sourceApplicationUid: "uid-app-checkout-staging",
      sourceReleaseName: "rel-281",
      sourceReleaseUid: "uid-rel-281-full-uuid",
      revision: "v2.8.1",
      phase: "AwaitingApproval",
      verificationPipelineRef: "checkout-verify-rel-281",
      verificationConfigHash: "a".repeat(64),
      desiredConfigHash: "a".repeat(64),
      configMatchesDesired: true,
      verificationAttempt: "",
      attemptsUsed: 0,
      attemptsLimit: 32,
      verificationStartedAtUnixMs: BigInt(1794367400000),
      componentDigest: "api=ghcr.io/example/checkout@sha256:" + "1".repeat(64),
      message: "Verification passed.",
      approvalRecorded: false,
      approvalStale: false,
    },
    checks: [
      {
        code: "PROMOTION_VERIFICATION",
        label: "Promotion verification",
        scope: "checkout-staging → production",
        status: "passed",
        detail: "Upstream verification tests and gates passed for this candidate.",
      },
      {
        code: "EVIDENCE_COMPLETENESS",
        label: "Evidence & health hold",
        scope: "candidate v2.8.1",
        status: "passed",
        detail: "Upstream release UID and source observation recorded.",
      },
      {
        code: "CONFIGURATION_BINDING",
        label: "Configuration binding",
        scope: "aaaaaaaaaaaa",
        status: "passed",
        detail: "Verified target specification hash matches desired Application spec.",
      },
      {
        code: "CANDIDATE_APPROVAL",
        label: "Candidate approval",
        scope: "Manual sync",
        status: "blocked",
        detail: "Explicit candidate-bound approval required before admission.",
      },
    ],
    canApprove: true,
    approveDisabledReason: "",
    canRetryVerification: false,
    retryDisabledReason: "Verification retry is only available when candidate verification has Failed.",
    productionStatusNotice:
      "production remains on v2.8.0 (rel-280). Verification or pending candidate review does not deploy changes until admitted.",
    governanceNotice:
      "Candidate promotion approval authorizes this exact source release UID and desired target configuration via paprika.io/promote. Generic stage ApproveGate is a separate operation; durable gate decision receipts are tracked in #235.",
    ...overrides,
  }
}

describe("ApplicationPromotionWorkbench", () => {
  beforeEach(() => {
    vi.clearAllMocks()
  })

  it("displays accepted vs candidate comparison, full UIDs, production notice, and executes candidate-bound approval", async () => {
    const user = userEvent.setup()
    const onMutated = vi.fn()
    mockClient.getApplicationPromotion.mockResolvedValue(f22AwaitingApprovalResponse())
    mockClient.approveApplicationPromotion.mockResolvedValue({
      applicationNamespace: "payments",
      applicationName: "checkout",
      sourceReleaseName: "rel-281",
      sourceReleaseUid: "uid-rel-281-full-uuid",
      targetConfigHash: "a".repeat(64),
      resourceVersion: "4202",
    })

    renderWithQuery(
      <ApplicationPromotionWorkbench
        namespace="payments"
        name="checkout"
        onMutated={onMutated}
      />
    )

    expect(await screen.findByText("Verification Passed")).toBeInTheDocument()
    expect(screen.getByText("Review promotion · checkout")).toBeInTheDocument()
    expect(screen.getByText("Approval required")).toBeInTheDocument()
    expect(screen.getByText(/production remains on v2\.8\.0 \(rel-280\)/i)).toBeInTheDocument()
    expect(screen.getByText("uid-rel-281-full-uuid")).toBeInTheDocument()
    expect(screen.getByText("uid-rel-280-full")).toBeInTheDocument()
    expect(screen.getByText(/Generic stage ApproveGate is a separate operation/i)).toBeInTheDocument()

    // Clicking a check row updates the right-hand Evidence inspector
    await user.click(screen.getByRole("button", { name: /Configuration binding/i }))
    expect(screen.getByText("Selected: Configuration binding")).toBeInTheDocument()

    // Review approval opens deliberate confirmation without mutating immediately
    await user.click(screen.getByRole("button", { name: /Review approval/i }))
    expect(mockClient.approveApplicationPromotion).not.toHaveBeenCalled()
    expect(screen.getByRole("region", { name: /Confirm candidate promotion approval/i })).toBeInTheDocument()

    await user.click(screen.getByRole("button", { name: /Approve rel-281/i }))
    await waitFor(() =>
      expect(mockClient.approveApplicationPromotion).toHaveBeenCalledWith({
        namespace: "payments",
        name: "checkout",
        expectedApplicationUid: "uid-app-checkout-prod",
        expectedGeneration: BigInt(5),
        expectedSourceReleaseUid: "uid-rel-281-full-uuid",
        expectedTargetConfigHash: "a".repeat(64),
      })
    )
    expect(mockClient.approveGate).not.toHaveBeenCalled()
    expect(await screen.findByText(/Candidate approval recorded for rel-281/i)).toBeInTheDocument()
    expect(onMutated).toHaveBeenCalledTimes(1)
  })

  it("shows stale candidate/config conflict error with refresh CTA", async () => {
    const user = userEvent.setup()
    mockClient.getApplicationPromotion.mockResolvedValue(f22AwaitingApprovalResponse())
    mockClient.approveApplicationPromotion.mockRejectedValue(
      new Error("desired target configuration changed since promotion review; refresh review before acting")
    )

    renderWithQuery(
      <ApplicationPromotionWorkbench namespace="payments" name="checkout" />
    )

    await screen.findByText("Verification Passed")
    await user.click(screen.getByRole("button", { name: /Review approval/i }))
    await user.click(screen.getByRole("button", { name: /Approve rel-281/i }))

    const alert = await screen.findByRole("alert")
    expect(alert).toHaveTextContent(/desired target configuration changed/i)
    await user.click(screen.getByRole("button", { name: /Refresh promotion plan/i }))
    await waitFor(() =>
      expect(mockClient.getApplicationPromotion).toHaveBeenCalledTimes(2)
    )
  })

  it("supports bounded verification retry when candidate verification fails", async () => {
    const user = userEvent.setup()
    const failedResponse = f22AwaitingApprovalResponse({
      state: PromotionReviewState.FAILED,
      stateLabel: "Verification failed",
      blockedReason: "PromotionVerificationFailed",
      blockedMessage: "Smoke check returned HTTP 503.",
      canApprove: false,
      approveDisabledReason: "Candidate must be in AwaitingApproval phase (currently Failed).",
      canRetryVerification: true,
      retryDisabledReason: "",
      candidate: {
        ...f22AwaitingApprovalResponse().candidate,
        phase: "Failed",
        attemptsUsed: 1,
        attemptsLimit: 32,
        verificationAttempt: "attempt-old",
      },
    })
    mockClient.getApplicationPromotion.mockResolvedValue(failedResponse)
    mockClient.retryApplicationPromotionVerification.mockResolvedValue({
      applicationNamespace: "payments",
      applicationName: "checkout",
      sourceReleaseName: "rel-281",
      sourceReleaseUid: "uid-rel-281-full-uuid",
      verificationAttemptToken: "attempt-fresh-99",
      attemptsUsed: 2,
      attemptsLimit: 32,
      targetConfigHash: "a".repeat(64),
      resourceVersion: "4203",
    })

    renderWithQuery(
      <ApplicationPromotionWorkbench namespace="payments" name="checkout" />
    )

    expect(await screen.findByText("Verification Failed")).toBeInTheDocument()
    expect(screen.getByRole("button", { name: /Review approval/i })).toBeDisabled()
    expect(screen.getByText(/production remains on v2\.8\.0/i)).toBeInTheDocument()

    await user.click(screen.getByRole("button", { name: /Retry verification/i }))
    expect(screen.getByText(/Request bounded verification retry \(2 of 32\)/i)).toBeInTheDocument()

    await user.click(screen.getByRole("button", { name: /Confirm verification retry/i }))
    await waitFor(() =>
      expect(mockClient.retryApplicationPromotionVerification).toHaveBeenCalledWith({
        namespace: "payments",
        name: "checkout",
        expectedApplicationUid: "uid-app-checkout-prod",
        expectedGeneration: BigInt(5),
        expectedSourceReleaseUid: "uid-rel-281-full-uuid",
        expectedTargetConfigHash: "a".repeat(64),
      })
    )
    expect(await screen.findByText(/Verification retry requested \(2\/32\)/i)).toBeInTheDocument()
    expect(screen.getByText(/Token attempt-fresh-99/i)).toBeInTheDocument()
  })

  it("disables approval on config re-verification and renders not-configured state honestly", async () => {
    mockClient.getApplicationPromotion.mockResolvedValue(
      f22AwaitingApprovalResponse({
        state: PromotionReviewState.CONFIG_REVERIFICATION,
        stateLabel: "Re-verification required",
        blockedReason: "TargetConfigurationChanged",
        blockedMessage: "Desired target specification changed since verification started.",
        canApprove: false,
        approveDisabledReason: "Desired target configuration changed; re-verification must finish before approval.",
        acceptedMatchesDesiredConfig: false,
        candidate: {
          ...f22AwaitingApprovalResponse().candidate,
          verificationConfigHash: "b".repeat(64),
          configMatchesDesired: false,
        },
      })
    )

    const { unmount } = renderWithQuery(
      <ApplicationPromotionWorkbench namespace="payments" name="checkout" />
    )

    expect(await screen.findByText("Re-verification required")).toBeInTheDocument()
    expect(screen.getByRole("button", { name: /Review approval/i })).toBeDisabled()
    expect(screen.getByText(/TargetConfigurationChanged/i)).toBeInTheDocument()

    unmount()

    mockClient.getApplicationPromotion.mockResolvedValue({
      namespace: "payments",
      name: "checkout",
      configured: false,
      state: PromotionReviewState.NOT_CONFIGURED,
      stateLabel: "Not configured",
      syncPolicy: "Auto",
      productionStatusNotice: "production remains on v2.8.0 (rel-280).",
      checks: [],
    })

    renderWithQuery(
      <ApplicationPromotionWorkbench namespace="payments" name="checkout" />
    )
    expect(await screen.findByText(/No Promotion trigger configured/i)).toBeInTheDocument()
  })
})

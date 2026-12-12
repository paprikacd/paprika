import { render, screen, within } from "@testing-library/react"
import userEvent from "@testing-library/user-event"
import { describe, expect, it, vi } from "vitest"

import {
  DataState,
  FleetObjectKey,
  GetRolloutDecisionEvidenceResponse,
  RolloutCheckEvidenceView,
  RolloutCheckOutcome,
  RolloutDecisionAuthority,
  RolloutDecisionOutcome,
  RolloutDecisionReceiptSummary,
  RolloutDecisionReceiptView,
} from "@/gen/paprika/v1/api_pb"

import { RolloutDecisionEvidenceBoard } from "./rollout-decision-evidence"

function buildBlockedEvidence(
  patch: Partial<GetRolloutDecisionEvidenceResponse> = {},
): GetRolloutDecisionEvidenceResponse {
  return new GetRolloutDecisionEvidenceResponse({
    state: DataState.OK,
    rollout: new FleetObjectKey({ namespace: "payments", name: "checkout-api" }),
    strategyType: "Canary",
    rolloutPhase: "Paused",
    canaryTrafficPercent: 5,
    liveReleaseName: "rls-1042",
    liveReleaseRevision: "7d4f8a12",
    livePolicyId: "rollout-policy-03",
    livePolicyHash: "abcdef0123456789",
    retentionLimit: 32,
    evictedCount: BigInt(0),
    oldestRetainedAtUnixMs: BigInt(Date.UTC(2026, 11, 12, 10, 50, 0)),
    selectedMatchesLive: true,
    advanceAvailable: false,
    advanceUnavailableReason: "Unavailable — decision is Blocked.",
    governanceNotice:
      "Recorded decision for this release, stage, and policy. This is a stable, read-only record, not an authorization for a new action.",
    currentReceipt: new RolloutDecisionReceiptView({
      id: "rcpt-0-blocked1",
      releaseName: "rls-1042",
      releaseRevision: "7d4f8a12",
      stage: "Canary — 5% of traffic",
      stepIndex: 0,
      trafficWeight: 5,
      policyId: "rollout-policy-03",
      policyHash: "abcdef0123456789",
      outcome: RolloutDecisionOutcome.BLOCKED,
      authority: RolloutDecisionAuthority.AUTOMATED_CHECK,
      actor: "rollout-controller",
      passedChecks: 2,
      failedChecks: 1,
      ineligibleChecks: 0,
      dryRunChecks: 0,
      decidedAtUnixMs: BigInt(Date.UTC(2026, 11, 12, 11, 0, 0)),
      persisted: true,
      checks: [
        new RolloutCheckEvidenceView({
          name: "Error ratio",
          checkType: "prometheus",
          metric: "error_ratio",
          unit: "%",
          thresholdOperator: "<=",
          thresholdValue: 1,
          observedValue: 0.8,
          samples: BigInt(10000),
          failures: BigInt(80),
          coveragePercent: 100,
          windowSeconds: 300,
          freshnessSeconds: BigInt(12),
          source: "svc-gateway",
          outcome: RolloutCheckOutcome.PASS,
          authority: RolloutDecisionAuthority.AUTOMATED_CHECK,
          eligible: true,
          summary:
            "Observed 80 failures across 10,000 requests (0.8%), within threshold ≤ 1%.",
        }),
        new RolloutCheckEvidenceView({
          name: "Latency p95",
          checkType: "prometheus",
          metric: "latency_p95",
          unit: "ms",
          thresholdOperator: "<=",
          thresholdValue: 300,
          observedValue: 340,
          samples: BigInt(10000),
          coveragePercent: 100,
          windowSeconds: 300,
          freshnessSeconds: BigInt(12),
          source: "svc-gateway",
          outcome: RolloutCheckOutcome.FAIL,
          authority: RolloutDecisionAuthority.AUTOMATED_CHECK,
          eligible: true,
          summary:
            "Observed latency p95 (340 ms) exceeds the threshold (≤ 300 ms).",
        }),
        new RolloutCheckEvidenceView({
          name: "Ready replicas",
          checkType: "readiness",
          metric: "ready_replicas",
          unit: "replicas",
          thresholdOperator: ">=",
          thresholdValue: 4,
          observedValue: 4,
          samples: BigInt(4),
          coveragePercent: 100,
          freshnessSeconds: BigInt(0),
          source: "checkout-api-canary-7d4f8a12",
          outcome: RolloutCheckOutcome.PASS,
          authority: RolloutDecisionAuthority.AUTOMATED_CHECK,
          eligible: true,
          summary: "Observed 4 of 4 ready replicas.",
        }),
      ],
    }),
    receipts: [
      new RolloutDecisionReceiptSummary({
        id: "rcpt-0-blocked1",
        releaseName: "rls-1042",
        stage: "Canary — 5% of traffic",
        policyId: "rollout-policy-03",
        outcome: RolloutDecisionOutcome.BLOCKED,
        authority: RolloutDecisionAuthority.AUTOMATED_CHECK,
        actor: "rollout-controller",
        passedChecks: 2,
        failedChecks: 1,
        decidedAtUnixMs: BigInt(Date.UTC(2026, 11, 12, 11, 0, 0)),
        matchesLive: true,
      }),
      new RolloutDecisionReceiptSummary({
        id: "rcpt-0-older001",
        releaseName: "rls-1042",
        stage: "Canary — 5% of traffic",
        policyId: "rollout-policy-03",
        outcome: RolloutDecisionOutcome.ALLOWED,
        authority: RolloutDecisionAuthority.HUMAN_APPROVAL,
        actor: "sre-alice@example.com",
        passedChecks: 3,
        failedChecks: 0,
        decidedAtUnixMs: BigInt(Date.UTC(2026, 11, 12, 10, 50, 0)),
        matchesLive: false,
      }),
    ],
    ...patch,
  })
}

describe("RolloutDecisionEvidenceBoard", () => {
  it("renders the F20 typed decision ledger, selects the failed check by default, and disables Advance without adding Hold/Resume", () => {
    render(<RolloutDecisionEvidenceBoard evidence={buildBlockedEvidence()} />)

    expect(screen.getByText("Rollout decision evidence")).toBeInTheDocument()
    expect(screen.getByText("Recorded decision")).toBeInTheDocument()
    expect(screen.getAllByText("rls-1042").length).toBeGreaterThanOrEqual(2)
    expect(screen.getAllByText("rollout-policy-03").length).toBeGreaterThanOrEqual(2)
    expect(
      screen.getByText(
        /Recorded decision for this release, stage, and policy\. This is a stable, read-only record, not an authorization for a new action\./i,
      ),
    ).toBeInTheDocument()

    const table = screen.getByRole("table", {
      name: /typed rollout decision ledger/i,
    })
    expect(within(table).getByText("Error ratio")).toBeInTheDocument()
    expect(
      within(table).getByText("80 failures / 10,000 requests = 0.8%"),
    ).toBeInTheDocument()
    expect(within(table).getByText("Latency p95")).toBeInTheDocument()
    expect(within(table).getByText("340 ms")).toBeInTheDocument()
    expect(within(table).getByText("Ready replicas")).toBeInTheDocument()

    // Right-hand inspector defaults to the failing Latency p95 check.
    expect(
      screen.getByRole("heading", { name: "Latency p95" }),
    ).toBeInTheDocument()
    expect(
      screen.getByText(
        "Observed latency p95 (340 ms) exceeds the threshold (≤ 300 ms).",
      ),
    ).toBeInTheDocument()

    // Advance is disabled with explicit reason; Hold/Resume are never introduced.
    const advanceBtn = screen.getByRole("button", { name: /advance rollout/i })
    expect(advanceBtn).toBeDisabled()
    expect(
      screen.getByText("Unavailable — decision is Blocked."),
    ).toBeInTheDocument()
    expect(screen.queryByRole("button", { name: /^hold$/i })).not.toBeInTheDocument()
    expect(screen.queryByRole("button", { name: /^resume$/i })).not.toBeInTheDocument()
  })

  it("switches the right-hand inspector when another check is selected and lets operators inspect durable receipts", async () => {
    const onSelectReceipt = vi.fn()
    render(
      <RolloutDecisionEvidenceBoard
        evidence={buildBlockedEvidence()}
        onSelectReceipt={onSelectReceipt}
      />,
    )

    const table = screen.getByRole("table", {
      name: /typed rollout decision ledger/i,
    })
    await userEvent.click(
      within(table).getByRole("button", { name: "Error ratio" }),
    )

    expect(
      screen.getByRole("heading", { name: "Error ratio" }),
    ).toBeInTheDocument()
    expect(
      screen.getByText(
        "Observed 80 failures across 10,000 requests (0.8%), within threshold ≤ 1%.",
      ),
    ).toBeInTheDocument()

    await userEvent.click(screen.getByRole("button", { name: /rcpt-0-older001/i }))
    expect(onSelectReceipt).toHaveBeenCalledWith("rcpt-0-older001")
  })

  it("surfaces Stale/Dry-run evidence distinctly without treating ineligible evidence as Pass", () => {
    const evidence = buildBlockedEvidence({
      advanceAvailable: false,
      advanceUnavailableReason: "Unavailable — evidence is Inconclusive.",
      currentReceipt: new RolloutDecisionReceiptView({
        id: "rcpt-0-stale",
        releaseName: "rls-1042",
        stage: "Canary — 5% of traffic",
        policyId: "rollout-policy-03",
        outcome: RolloutDecisionOutcome.INCONCLUSIVE,
        authority: RolloutDecisionAuthority.AUTOMATED_CHECK,
        actor: "rollout-controller",
        passedChecks: 0,
        failedChecks: 0,
        ineligibleChecks: 1,
        dryRunChecks: 1,
        persisted: true,
        checks: [
          new RolloutCheckEvidenceView({
            name: "Latency p95",
            unit: "ms",
            thresholdOperator: "<=",
            thresholdValue: 300,
            observedValue: 180,
            freshnessSeconds: BigInt(620),
            maxStalenessSeconds: 300,
            outcome: RolloutCheckOutcome.STALE,
            authority: RolloutDecisionAuthority.AUTOMATED_CHECK,
            eligible: false,
            ineligibleReason: "observation age 620s exceeds max staleness 300s",
          }),
          new RolloutCheckEvidenceView({
            name: "Shadow probe",
            unit: "%",
            outcome: RolloutCheckOutcome.FAIL,
            authority: RolloutDecisionAuthority.DRY_RUN,
            dryRun: true,
            eligible: true,
          }),
        ],
      }),
    })

    render(<RolloutDecisionEvidenceBoard evidence={evidence} />)
    expect(screen.getAllByText("Stale").length).toBeGreaterThanOrEqual(1)
    expect(screen.getAllByText("Dry-run").length).toBeGreaterThanOrEqual(1)
    expect(
      screen.getByText(/Ineligible — observation age 620s exceeds max staleness 300s/i),
    ).toBeInTheDocument()
  })
})

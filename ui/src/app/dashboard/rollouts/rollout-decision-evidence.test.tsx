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

import { DecisionRecord } from "./decision-record"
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
  it("answers no, opens the check that failed, and disables Advance without adding Hold or Resume", () => {
    render(<RolloutDecisionEvidenceBoard evidence={buildBlockedEvidence()} />)

    expect(screen.getByRole("heading", { name: "May it go on?" })).toBeInTheDocument()
    expect(screen.getByText("No, 2 of 3 pass")).toBeInTheDocument()
    expect(screen.getByText(/Kept as receipt/)).toHaveTextContent("rcpt-0-blocked1")

    const table = screen.getByRole("table", { name: /checks behind this decision/i })
    for (const name of ["Error ratio", "Latency p95", "Ready replicas"]) {
      expect(within(table).getByText(name)).toBeInTheDocument()
    }
    expect(within(table).getByText("0.8%")).toBeInTheDocument()
    expect(within(table).getAllByText("340 ms").length).toBeGreaterThan(0)

    // The failing check starts open, the ones that passed do not.
    expect(screen.getByRole("button", { name: /Latency p95/ })).toHaveAttribute(
      "aria-expanded",
      "true",
    )
    expect(screen.getByRole("button", { name: /Error ratio/ })).toHaveAttribute(
      "aria-expanded",
      "false",
    )
    expect(
      screen.getByText("Observed latency p95 (340 ms) exceeds the threshold (≤ 300 ms)."),
    ).toBeInTheDocument()

    // Advance is disabled with explicit reason; Hold/Resume are never introduced.
    expect(screen.getByRole("button", { name: /advance rollout/i })).toBeDisabled()
    expect(screen.getByText("Unavailable — decision is Blocked.")).toBeInTheDocument()
    expect(screen.queryByRole("button", { name: /^hold$/i })).not.toBeInTheDocument()
    expect(screen.queryByRole("button", { name: /^resume$/i })).not.toBeInTheDocument()
  })

  it("opens another check in its place, with the counts behind its figure", async () => {
    render(<RolloutDecisionEvidenceBoard evidence={buildBlockedEvidence()} />)

    await userEvent.click(screen.getByRole("button", { name: /Error ratio/ }))

    expect(
      screen.getByText("80 failures / 10,000 requests = 0.8%"),
    ).toBeInTheDocument()
    expect(
      screen.getByText(
        "Observed 80 failures across 10,000 requests (0.8%), within threshold ≤ 1%.",
      ),
    ).toBeInTheDocument()
    expect(screen.getByRole("button", { name: /Latency p95/ })).toHaveAttribute(
      "aria-expanded",
      "false",
    )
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
    expect(screen.getByText("Can't tell, 0 of 2 pass")).toBeInTheDocument()
    expect(screen.getByText("Stale")).toBeInTheDocument()
    expect(screen.getByText("Fail, dry run")).toBeInTheDocument()
    expect(
      screen.getByText("No, observation age 620s exceeds max staleness 300s"),
    ).toBeInTheDocument()
    // A check with no reading says so instead of showing a zero.
    expect(screen.getByText("No data")).toBeInTheDocument()
  })
})

describe("DecisionRecord", () => {
  it("names the release, the policy and who decided, and says it authorises nothing", () => {
    render(<DecisionRecord evidence={buildBlockedEvidence()} />)

    expect(screen.getByText("rls-1042")).toBeInTheDocument()
    expect(screen.getByText("rollout-policy-03")).toBeInTheDocument()
    expect(screen.getByText("rollout-controller")).toBeInTheDocument()
    expect(
      screen.getByText(
        /Recorded decision for this release, stage, and policy\. This is a stable, read-only record, not an authorization for a new action\./i,
      ),
    ).toBeInTheDocument()
  })

  it("lets people open an older receipt", async () => {
    const onSelectReceipt = vi.fn()
    render(
      <DecisionRecord
        evidence={buildBlockedEvidence()}
        onSelectReceipt={onSelectReceipt}
      />,
    )

    await userEvent.click(screen.getByRole("button", { name: /rcpt-0-older001/i }))
    expect(onSelectReceipt).toHaveBeenCalledWith("rcpt-0-older001")
  })
})

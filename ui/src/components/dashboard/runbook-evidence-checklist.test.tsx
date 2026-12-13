import { render, screen, waitFor } from "@testing-library/react"
import userEvent from "@testing-library/user-event"
import { describe, expect, it, vi } from "vitest"

import {
  RunbookEvidenceChecklist,
  type RunbookChecklistClient,
} from "@/components/dashboard/runbook-evidence-checklist"
import {
  RunbookChecklistCounts,
  RunbookChecklistDetail,
  RunbookChecklistStep,
  RunbookChecklistSummary,
  RunbookCohortMetric,
  RunbookStepActionState,
  RunbookStepAttestationState,
  RunbookStepEvidence,
  RunbookStepVerificationState,
} from "@/gen/paprika/v1/api_pb"

function buildCanonicalF19Checklist(stale = false): RunbookChecklistDetail {
  return new RunbookChecklistDetail({
    namespace: "production",
    application: "checkout",
    project: "payments",
    checklistId: "chk-f19u",
    title: "Runbook evidence checklist",
    definitionVersion: 1,
    revision: 2,
    liveRevision: stale ? "c91e20a" : "f7b4d6a",
    scopeNotice:
      "Evidence-linked runbook checklist only: checklist progress, observed proof, operator attestation, and executed operational actions remain distinct.",
    counts: new RunbookChecklistCounts({
      verified: 2,
      inProgress: 1,
      blocked: 1,
      pending: 1,
      attested: 0,
      staleEvidence: stale ? 1 : 0,
    }),
    steps: [
      new RunbookChecklistStep({
        stepId: "step-01",
        order: 1,
        title: "Confirm impact",
        verificationState: RunbookStepVerificationState.VERIFIED,
        verificationTimeUnixMs: BigInt(Date.UTC(2026, 10, 11, 9, 42, 0)),
        attestationState: RunbookStepAttestationState.NOT_ATTESTED,
        actionState: RunbookStepActionState.NONE,
      }),
      new RunbookChecklistStep({
        stepId: "step-02",
        order: 2,
        title: "Identify release",
        verificationState: RunbookStepVerificationState.VERIFIED,
        verificationTimeUnixMs: BigInt(Date.UTC(2026, 10, 11, 9, 43, 0)),
        attestationState: RunbookStepAttestationState.NOT_ATTESTED,
        actionState: RunbookStepActionState.NONE,
      }),
      new RunbookChecklistStep({
        stepId: "step-03",
        order: 3,
        title: "Compare cohorts",
        verificationState: RunbookStepVerificationState.IN_PROGRESS,
        attestationState: RunbookStepAttestationState.NOT_ATTESTED,
        actionState: RunbookStepActionState.NONE,
        hasStaleEvidence: stale,
        evidence: [
          new RunbookStepEvidence({
            evidenceId: "ev-cohort-1",
            source: "svc-checkout",
            window: "current",
            revision: "f7b4d6a",
            capturedAtUnixMs: BigInt(Date.UTC(2026, 10, 11, 9, 44, 0)),
            summary: "Candidate cohort error rate 6.2% vs baseline 0.4%",
            stale,
            staleReason: stale
              ? "Application revision changed from f7b4d6a to c91e20a; recorded proof is preserved verbatim."
              : "",
            cohortMetrics: [
              new RunbookCohortMetric({ label: "Baseline", failures: BigInt(400), requests: BigInt(100000), errorPercent: 0.4 }),
              new RunbookCohortMetric({ label: "Candidate", failures: BigInt(6200), requests: BigInt(100000), errorPercent: 6.2 }),
            ],
          }),
        ],
      }),
      new RunbookChecklistStep({
        stepId: "step-04",
        order: 4,
        title: "Evaluate rollback",
        requiresApproval: true,
        approvalResolved: false,
        verificationBlocked: true,
        verificationState: RunbookStepVerificationState.BLOCKED,
        blockedReason: "Owner approval required",
        attestationState: RunbookStepAttestationState.NOT_ATTESTED,
        actionState: RunbookStepActionState.LINKED_WORKFLOW,
        actionResourceUrl: "/dashboard/application/?namespace=production&name=checkout&tab=releases",
      }),
      new RunbookChecklistStep({
        stepId: "step-05",
        order: 5,
        title: "Verify recovery",
        verificationState: RunbookStepVerificationState.PENDING,
        attestationState: RunbookStepAttestationState.NOT_ATTESTED,
        actionState: RunbookStepActionState.NONE,
      }),
    ],
  })
}

describe("RunbookEvidenceChecklist", () => {
  it("renders F19 canonical 5-step fixture, cohort comparison, and blocks approval bypass", async () => {
    const chk = buildCanonicalF19Checklist(false)
    const client: RunbookChecklistClient = {
      listRunbookChecklists: vi.fn().mockResolvedValue({
        checklists: [
          new RunbookChecklistSummary({
            namespace: "production",
            application: "checkout",
            project: "payments",
            checklistId: "chk-f19u",
            title: "Runbook evidence checklist",
            definitionVersion: 1,
            revision: 2,
          }),
        ],
        scopeNotice: chk.scopeNotice,
      }),
      getRunbookChecklist: vi.fn().mockResolvedValue({ checklist: chk }),
      saveRunbookChecklist: vi.fn().mockResolvedValue({ checklist: chk, definitionVersionBumped: false }),
      runChecklistDiagnosticRead: vi.fn().mockResolvedValue({
        checklistId: "chk-f19u",
        stepId: "step-03",
        observedRevision: "f7b4d6a",
        capturedAtUnixMs: BigInt(Date.now()),
        summary: "1 finding captured",
        candidateEvidence: [
          new RunbookStepEvidence({
            evidenceId: "diag-1",
            source: "k8s-events",
            summary: "Readiness probe failed on checkout-api",
          }),
        ],
        scopeNotice: chk.scopeNotice,
      }),
    }

    render(
      <RunbookEvidenceChecklist
        namespace="production"
        application="checkout"
        project="payments"
        client={client}
      />
    )

    await screen.findByText("Runbook evidence checklist")
    expect(screen.getByText("2 verified")).toBeInTheDocument()
    expect(screen.getByText("1 in progress")).toBeInTheDocument()
    expect(screen.getByText("1 blocked")).toBeInTheDocument()
    expect(screen.getByText("1 pending")).toBeInTheDocument()
    expect(screen.getByText("0.4%")).toBeInTheDocument()
    expect(screen.getByText("6.2%")).toBeInTheDocument()
    expect(screen.getByText("svc-checkout")).toBeInTheDocument()

    // Select blocked step 4 -> approval bypass is unavailable!
    const user = userEvent.setup()
    await user.click(screen.getAllByText("Evaluate rollback")[0])
    expect(screen.getByText(/Approval cannot be bypassed from the checklist/i)).toBeInTheDocument()
    expect(screen.queryByRole("button", { name: /mark verified/i })).not.toBeInTheDocument()

    // Explicit bounded diagnostic read surfaces candidate evidence.
    await user.click(screen.getByRole("button", { name: /inspect evidence/i }))
    expect(await screen.findByText("Readiness probe failed on checkout-api")).toBeInTheDocument()
  })

  it("preserves stale recorded revision verbatim and records separate operator attestation", async () => {
    const staleChk = buildCanonicalF19Checklist(true)
    const saveMock = vi.fn().mockResolvedValue({ checklist: staleChk, definitionVersionBumped: false })
    const client: RunbookChecklistClient = {
      listRunbookChecklists: vi.fn().mockResolvedValue({
        checklists: [
          new RunbookChecklistSummary({
            namespace: "production",
            application: "checkout",
            project: "payments",
            checklistId: "chk-f19u",
            title: "Runbook evidence checklist",
            definitionVersion: 1,
            revision: 2,
          }),
        ],
        scopeNotice: staleChk.scopeNotice,
      }),
      getRunbookChecklist: vi.fn().mockResolvedValue({ checklist: staleChk }),
      saveRunbookChecklist: saveMock,
      runChecklistDiagnosticRead: vi.fn(),
    }

    render(
      <RunbookEvidenceChecklist
        namespace="production"
        application="checkout"
        project="payments"
        client={client}
      />
    )

    await screen.findByText("Recorded proof is stale")
    expect(screen.getByText("f7b4d6a")).toBeInTheDocument()

    const user = userEvent.setup()
    await user.type(screen.getByLabelText("Attestation note"), "Reviewed cohort ratio")
    await user.click(screen.getByRole("button", { name: /^attest$/i }))
    await waitFor(() => {
      expect(saveMock).toHaveBeenCalledWith(
        expect.objectContaining({ checklistId: "chk-f19u", expectedRevision: 2 })
      )
    })
  })
})

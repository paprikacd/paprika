import { QueryClient, QueryClientProvider } from "@tanstack/react-query"
import { render, screen, waitFor } from "@testing-library/react"
import userEvent from "@testing-library/user-event"
import { beforeEach, describe, expect, it, vi } from "vitest"

const mockClient = vi.hoisted(() => ({
  getDeploymentExecutionJournal: vi.fn(),
}))

vi.mock("@/lib/use-application-data", () => ({
  applicationClient: mockClient,
}))

import {
  DataState,
  ExecutionJournalEventCategory,
  ExecutionJournalEventStatus,
  ExecutionResourceRetentionState,
} from "@/gen/paprika/v1/api_pb"
import { DeploymentExecutionJournal } from "./deployment-execution-journal"

function renderJournal() {
  const qc = new QueryClient({ defaultOptions: { queries: { retry: false } } })
  return render(
    <QueryClientProvider client={qc}>
      <DeploymentExecutionJournal
        namespace="production"
        name="checkout"
        defaultReleaseName="rel-281"
      />
    </QueryClientProvider>
  )
}

const SAMPLE_JOURNAL = {
  state: DataState.OK,
  unavailableReason: "",
  application: { namespace: "production", name: "checkout" },
  releaseName: "rel-281",
  configId: "cfg-042",
  targetLabel: "mel-prod / production",
  events: [
    {
      eventId: "evt-verify-start",
      ingestionSeq: BigInt(1),
      occurredAtUnixMs: BigInt(Date.UTC(2026, 10, 11, 3, 2, 0)),
      recordedAtUnixMs: BigInt(Date.UTC(2026, 10, 11, 3, 2, 1)),
      outOfOrder: false,
      delayed: false,
      releaseName: "rel-281",
      releaseUid: "uid-rel-281",
      attemptId: "attempt-02",
      configId: "cfg-042",
      configHash: "424242",
      manifestRef: "mf-prod",
      revision: "f7b4d6a",
      clusterLabel: "mel-prod",
      targetNamespace: "production",
      category: ExecutionJournalEventCategory.VERIFICATION,
      operation: "Verification",
      title: "Verification started",
      status: ExecutionJournalEventStatus.STARTED,
      resultSummary: "Verification job created",
      detail: "",
      actor: "controller",
      causalParentId: "",
      components: [],
      resourceRef: {
        kind: "Job",
        namespace: "production",
        name: "checkout-verify-02",
        uid: "uid-job-02",
        logRef: "",
        retentionState: ExecutionResourceRetentionState.EXPIRED,
        retentionDetail: "Job production/checkout-verify-02 is no longer retained.",
      },
      linkedReceipt: undefined,
      scopeNote: "Recorded fact only; does not grant execution or approval authority.",
    },
    {
      eventId: "evt-apply-ok",
      ingestionSeq: BigInt(2),
      occurredAtUnixMs: BigInt(Date.UTC(2026, 10, 11, 4, 16, 0)),
      recordedAtUnixMs: BigInt(Date.UTC(2026, 10, 11, 4, 16, 1)),
      outOfOrder: false,
      delayed: false,
      releaseName: "rel-281",
      releaseUid: "uid-rel-281",
      attemptId: "",
      configId: "cfg-042",
      configHash: "424242",
      manifestRef: "mf-prod",
      revision: "f7b4d6a",
      clusterLabel: "mel-prod",
      targetNamespace: "production",
      category: ExecutionJournalEventCategory.APPLY,
      operation: "Apply",
      title: "Apply completed",
      status: ExecutionJournalEventStatus.PASSED,
      resultSummary: "Resources applied",
      detail: "",
      actor: "release-controller",
      causalParentId: "evt-verify-start",
      components: [
        { name: "checkout-api", digest: "sha256:8ac491bf" },
        { name: "checkout-worker", digest: "sha256:0ed2b462" },
      ],
      resourceRef: {
        kind: "Release",
        namespace: "production",
        name: "rel-281",
        uid: "uid-rel-281",
        logRef: "",
        retentionState: ExecutionResourceRetentionState.RETAINED,
        retentionDetail: "Release production/rel-281 is currently retained.",
      },
      linkedReceipt: {
        rolloutNamespace: "production",
        rolloutName: "checkout-api",
        receiptId: "rcpt-0-a1b2c3d4",
      },
      scopeNote: "Resource application completed. Workload health is recorded in a separate event.",
    },
    {
      eventId: "evt-health-fail",
      ingestionSeq: BigInt(3),
      occurredAtUnixMs: BigInt(Date.UTC(2026, 10, 11, 4, 18, 0)),
      recordedAtUnixMs: BigInt(Date.UTC(2026, 10, 11, 4, 18, 1)),
      outOfOrder: false,
      delayed: false,
      releaseName: "rel-281",
      releaseUid: "uid-rel-281",
      attemptId: "",
      configId: "cfg-042",
      configHash: "424242",
      manifestRef: "mf-prod",
      revision: "f7b4d6a",
      clusterLabel: "mel-prod",
      targetNamespace: "production",
      category: ExecutionJournalEventCategory.HEALTH,
      operation: "Health",
      title: "Health failed",
      status: ExecutionJournalEventStatus.FAILED,
      resultSummary: "Readiness probe failed",
      detail: "",
      actor: "health-controller",
      causalParentId: "evt-apply-ok",
      components: [],
      resourceRef: undefined,
      linkedReceipt: undefined,
      scopeNote: "Recorded fact only.",
    },
  ],
  gaps: [
    {
      gapId: "gap-1",
      startAtUnixMs: BigInt(Date.UTC(2026, 10, 11, 3, 20, 0)),
      endAtUnixMs: BigInt(Date.UTC(2026, 10, 11, 3, 22, 0)),
      reason: "recorder_restart",
      detail: "Control plane restarted during this interval.",
    },
  ],
  nextCursor: "",
  windowStartUnixMs: BigInt(Date.UTC(2026, 10, 11, 3, 2, 0)),
  windowEndUnixMs: BigInt(Date.UTC(2026, 10, 11, 4, 18, 0)),
  retentionHorizonUnixMs: BigInt(Date.UTC(2026, 10, 11, 3, 0, 0)),
  retentionLimit: 5000,
  evictedCount: BigInt(0),
  observedAtUnixMs: BigInt(Date.UTC(2026, 10, 11, 4, 25, 0)),
  chronologyNotice:
    "Recorded history is read-only and carries no action authority. Chronology and ingestion order do not prove causality unless a causal event link is explicitly recorded.",
}

describe("DeploymentExecutionJournal", () => {
  beforeEach(() => {
    mockClient.getDeploymentExecutionJournal.mockReset()
    mockClient.getDeploymentExecutionJournal.mockResolvedValue(SAMPLE_JOURNAL)
  })

  it("selects Apply completed while keeping later Health failed and recorder gaps visible", async () => {
    renderJournal()

    await waitFor(() => {
      expect(screen.getByText(/Execution journal: checkout \/ rel-281/)).toBeInTheDocument()
    })

    expect(screen.getByTestId("journal-recorded-history-badge")).toHaveTextContent(
      "Recorded history"
    )
    expect(screen.getByTestId("journal-recorder-gaps")).toHaveTextContent("recorder_restart")

    const inspector = screen.getByTestId("journal-event-inspector")
    expect(inspector).toHaveTextContent("Event: Apply completed")
    expect(inspector).toHaveTextContent("Workload health is recorded in a separate event")
    expect(inspector).toHaveTextContent("rcpt-0-a1b2c3d4")
    // Later Health failed remains explicitly visible in ledger.
    expect(screen.getByTestId("journal-row-evt-health-fail")).toHaveTextContent("Health failed")

    // Clicking causal parent jumps to Verification started and displays expired Job retention honestly.
    const user = userEvent.setup()
    await user.click(screen.getByRole("button", { name: "evt-verify-start" }))
    expect(inspector).toHaveTextContent("Event: Verification started")
    expect(inspector).toHaveTextContent("No longer retained")
  })

  it("renders NOT_CONFIGURED state honestly when no recorder is enabled", async () => {
    mockClient.getDeploymentExecutionJournal.mockResolvedValueOnce({
      ...SAMPLE_JOURNAL,
      state: DataState.NOT_CONFIGURED,
      unavailableReason: "durable deployment execution journal recorder is not configured",
      events: [],
      gaps: [],
    })

    renderJournal()
    await waitFor(() => {
      expect(screen.getByTestId("journal-not-configured")).toHaveTextContent(
        "Execution journal recorder is not configured"
      )
    })
  })
})

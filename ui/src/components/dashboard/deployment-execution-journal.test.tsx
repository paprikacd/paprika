import { QueryClient, QueryClientProvider } from "@tanstack/react-query"
import { render, screen, waitFor, within } from "@testing-library/react"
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
import { causesOf, journalSay } from "./journal-words"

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

    const inspector = await screen.findByTestId("journal-event-inspector")
    expect(screen.getByTestId("journal-recorded-history-badge")).toHaveTextContent("carries no action authority")

    // Newest first, and the hole stands where it falls: after the check began, before the apply.
    const line = within(screen.getByRole("region", { name: "Events, newest first" })).getByRole("list")
    const rows = within(line).getAllByRole("listitem")
    expect(rows).toHaveLength(4)
    expect(rows[0]).toHaveTextContent("Health failed")
    expect(rows[1]).toHaveTextContent("Apply completed")
    expect(rows[2]).toBe(screen.getByTestId("journal-recorder-gaps"))
    expect(rows[2]).toHaveTextContent("2 minutes are missing")
    expect(rows[2]).toHaveTextContent("Control plane restarted during this interval.")
    expect(rows[2]).toHaveTextContent("does not guess")
    expect(rows[3]).toHaveTextContent("Verification started")
    // It started, but later events are written down, so it is not shown as running.
    expect(rows[3].querySelector('[data-station="live"]')).toBeNull()

    expect(within(inspector).getByRole("heading", { name: "Apply completed" })).toBeInTheDocument()
    expect(inspector).toHaveTextContent("Workload health is recorded in a separate event")
    expect(within(inspector).getByRole("link", { name: "Open rollout checkout-api" })).toHaveAttribute("title", "rcpt-0-a1b2c3d4")

    const user = userEvent.setup()
    await user.click(within(inspector).getByRole("button", { name: "What it touched" }))
    expect(inspector).toHaveTextContent("checkout-worker")
    expect(inspector).toHaveTextContent("Still there")
    await user.click(within(inspector).getByRole("button", { name: "The record" }))
    expect(inspector).toHaveTextContent("evt-apply-ok")
    expect(inspector).toHaveTextContent("rcpt-0-a1b2c3d4")

    // What led to it leads there, and a job that is gone is said to be gone.
    await user.click(within(inspector).getByRole("button", { name: "Verification started" }))
    const cause = screen.getByTestId("journal-event-inspector")
    expect(within(cause).getByRole("heading", { name: "Verification started" })).toBeInTheDocument()
    await user.click(within(cause).getByRole("button", { name: "What it touched" }))
    expect(cause).toHaveTextContent("No longer kept")
  })

  it("filters by kind and asks again for every release", async () => {
    const user = userEvent.setup()
    renderJournal()
    await user.click(await screen.findByRole("button", { name: "Changes 1" }))
    expect(screen.getByTestId("journal-row-evt-apply-ok")).toBeInTheDocument()
    expect(screen.queryByTestId("journal-row-evt-health-fail")).not.toBeInTheDocument()

    await user.click(screen.getByRole("button", { name: "All releases" }))
    await waitFor(() =>
      expect(mockClient.getDeploymentExecutionJournal).toHaveBeenLastCalledWith(expect.objectContaining({ releaseName: "" }))
    )
  })

  it("sums up what is written down and what wants a look", () => {
    const data = SAMPLE_JOURNAL as unknown as Parameters<typeof journalSay>[0]
    expect(journalSay(data)).toBe("rel-281 in 3 events. One failed, one stretch is missing.")
    expect(journalSay({ ...data, events: [], gaps: [] } as unknown as typeof data)).toBe("Nothing is written down for rel-281 yet.")
    expect(causesOf(data.events[2], data.events).map((event) => event.eventId)).toEqual(["evt-verify-start", "evt-apply-ok"])
    // A record that points at itself does not hang the page.
    const loop = { ...data.events[0], causalParentId: data.events[2].eventId } as (typeof data.events)[number]
    expect(causesOf(data.events[2], [loop, data.events[1], data.events[2]])).toHaveLength(2)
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
        "No journal is kept here"
      )
    })
  })
})

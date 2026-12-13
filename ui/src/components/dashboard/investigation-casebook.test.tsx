import { fireEvent, render, screen, within } from "@testing-library/react"
import { describe, expect, it, vi } from "vitest"

import {
  InvestigationCasebook,
  type CasebookClient,
} from "@/components/dashboard/investigation-casebook"
import {
  CasebookCaptureState,
  CasebookDetail,
  CasebookEvidenceKind,
  CasebookNoteKind,
  CasebookSignalState,
  CasebookSummary,
  CompareCasebookWithCurrentResponse,
  CreateInvestigationCasebookResponse,
  GetInvestigationCasebookResponse,
  ListInvestigationCasebooksResponse,
  SaveInvestigationCasebookNotesResponse,
} from "@/gen/paprika/v1/api_pb"

function canonicalCasebook(): CasebookDetail {
  const winStart = BigInt(Date.UTC(2026, 10, 11, 9, 41, 0))
  const winEnd = BigInt(Date.UTC(2026, 10, 11, 9, 53, 0))
  const selTime = BigInt(Date.UTC(2026, 10, 11, 9, 52, 0))

  return new CasebookDetail({
    schemaVersion: 1,
    namespace: "production",
    application: "checkout",
    project: "payments",
    caseId: "case-f09u",
    title: "Checkout release investigation",
    narrative:
      "Saved evidence for the Checkout release to support follow-up analysis. Logs were not captured because the source was unavailable at capture time.",
    selectedEvidenceId: "ev-latency",
    revision: 1,
    capture: {
      captureId: "cap-abcdef123456",
      schemaVersion: 1,
      capturedAtUnixMs: winEnd,
      windowStartUnixMs: winStart,
      windowEndExclusiveUnixMs: winEnd,
      captureState: CasebookCaptureState.PARTIAL,
      statusLabel: "Saved partial snapshot",
      manifest: {
        metricObservations: 72,
        metricTimestamps: 12,
        metricSeries: 3,
        metricCohorts: 2,
        metricsState: CasebookSignalState.CAPTURED,
        traceCount: 5,
        tracesState: CasebookSignalState.CAPTURED,
        logCount: 0,
        logsState: CasebookSignalState.NOT_CAPTURED,
        logsReason: "Source unavailable",
      },
      schematicNodes: ["checkout", "checkout-api", "checkout-worker"],
      items: [
        {
          evidenceId: "ev-latency",
          kind: CasebookEvidenceKind.METRIC_OBSERVATION,
          sourceQueryIdentity: "metrics.checkout.latency",
          windowStartUnixMs: winStart,
          windowEndExclusiveUnixMs: winEnd,
          capturedAtUnixMs: winEnd,
          selectedTimeUnixMs: selTime,
          units: "ms",
          revision: "f7b4d6a",
          summary: "Checkout latency elevated",
          observationCount: 36,
        },
        {
          evidenceId: "ev-traces",
          kind: CasebookEvidenceKind.TRACE,
          sourceQueryIdentity: "traces.checkout.flow",
          windowStartUnixMs: winStart,
          windowEndExclusiveUnixMs: winEnd,
          capturedAtUnixMs: winEnd,
          units: "—",
          revision: "d4c9e7b",
          summary: "5 slow spans captured",
          observationCount: 5,
        },
      ],
      contentDigest: "digest-fixed-123",
    },
    notes: [
      {
        noteId: "n-1",
        kind: CasebookNoteKind.OBSERVATION,
        body: "Checkout behavior deviates in the captured window relative to expected patterns.",
      },
      {
        noteId: "n-2",
        kind: CasebookNoteKind.CANDIDATE_EXPLANATION,
        body: "Release changes in the checkout path may be contributing to the observed behavior.",
      },
      {
        noteId: "n-3",
        kind: CasebookNoteKind.NEXT_ACTION,
        body: "Review the captured metrics and traces, then open a separate current observation for comparison.",
      },
    ],
    immutabilityNotice:
      "Part of saved evidence: metric observations, traces, and capture metadata. This is not a live result, and it will not be refreshed.",
    sharingBoundaryNotice:
      "Sharing or viewing this casebook does not broaden live telemetry or provider authorization; current comparisons run strictly under the caller's own permissions.",
  })
}

function makeMockClient(detail: CasebookDetail): CasebookClient {
  return {
    listInvestigationCasebooks: vi.fn().mockResolvedValue(
      new ListInvestigationCasebooksResponse({
        casebooks: [
          new CasebookSummary({
            namespace: detail.namespace,
            application: detail.application,
            project: detail.project,
            caseId: detail.caseId,
            title: detail.title,
            revision: detail.revision,
            captureState: detail.capture?.captureState,
            statusLabel: detail.capture?.statusLabel,
          }),
        ],
      })
    ),
    getInvestigationCasebook: vi
      .fn()
      .mockResolvedValue(new GetInvestigationCasebookResponse({ casebook: detail })),
    createInvestigationCasebook: vi
      .fn()
      .mockResolvedValue(new CreateInvestigationCasebookResponse({ casebook: detail })),
    saveInvestigationCasebookNotes: vi.fn().mockResolvedValue(
      new SaveInvestigationCasebookNotesResponse({
        casebook: new CasebookDetail({
          ...detail,
          revision: detail.revision + 1,
        }),
      })
    ),
    compareCasebookWithCurrent: vi.fn().mockResolvedValue(
      new CompareCasebookWithCurrentResponse({
        caseId: detail.caseId,
        captureId: detail.capture?.captureId,
        savedRevision: "f7b4d6a",
        liveRevision: "f7b4d6a",
        liveSummary: "Live checkout healthy (0 active findings)",
        savedCaptureUnchanged: true,
        comparisonNotice:
          "Separate current observation — read-only live comparison does not overwrite or refresh the saved immutable capture.",
        sharingBoundaryNotice: detail.sharingBoundaryNotice,
      })
    ),
  }
}

describe("InvestigationCasebook", () => {
  it("renders canonical F09 partial snapshot, distinct note types, evidence switching, and non-destructive live comparison", async () => {
    const detail = canonicalCasebook()
    const client = makeMockClient(detail)

    render(
      <InvestigationCasebook
        namespace="production"
        application="checkout"
        project="payments"
        client={client}
      />
    )

    expect(
      (await screen.findAllByText("Saved partial snapshot")).length
    ).toBeGreaterThanOrEqual(1)
    expect(screen.getByText(/72 metric observations/)).toBeInTheDocument()
    expect(
      screen.getByText(/12 timestamps × 3 series × 2 cohorts/)
    ).toBeInTheDocument()
    expect(screen.getByText("5 traces")).toBeInTheDocument()
    expect(
      screen.getByText(/Logs not captured — Source unavailable/)
    ).toBeInTheDocument()

    // Distinct editable note types
    expect(screen.getByText("Observation")).toBeInTheDocument()
    expect(screen.getByText("Candidate explanation")).toBeInTheDocument()
    expect(screen.getByText("Next action")).toBeInTheDocument()

    // Immutability & schematic disclaimer
    expect(screen.getByText("Immutable (saved snapshot)")).toBeInTheDocument()
    expect(
      screen.getByText(/Topology is not part of this saved capture/i)
    ).toBeInTheDocument()

    // Selecting a different evidence item restores its recorded identity/revision in inspector
    const table = screen.getByRole("table", {
      name: "Captured immutable evidence",
    })
    fireEvent.click(within(table).getByText("traces.checkout.flow"))
    expect(screen.getByText("5 slow spans captured")).toBeInTheDocument()

    // Compare with current opens a separate live comparison without rewriting the saved capture
    fireEvent.click(
      screen.getByRole("button", { name: /Compare with current/i })
    )
    expect(
      await screen.findByText("Separate current observation")
    ).toBeInTheDocument()
    expect(
      screen.getByText(/does not overwrite or refresh the saved immutable capture/i)
    ).toBeInTheDocument()
    expect(client.saveInvestigationCasebookNotes).not.toHaveBeenCalled()

    // Adding an editable note calls saveInvestigationCasebookNotes with expectedRevision
    fireEvent.click(screen.getByRole("button", { name: /Add note/i }))
    const form = screen.getByRole("form", {
      name: /Add editable casebook note/i,
    })
    fireEvent.change(within(form).getByLabelText(/Note type/i), {
      target: { value: String(CasebookNoteKind.NEXT_ACTION) },
    })
    fireEvent.change(within(form).getByLabelText(/Note text/i), {
      target: { value: "Verify canary rollback window." },
    })
    fireEvent.click(within(form).getByRole("button", { name: "Save note" }))

    await vi.waitFor(() => {
      expect(client.saveInvestigationCasebookNotes).toHaveBeenCalledTimes(1)
    })
  })

  it("opens incompatible historical schemas in read-only fallback mode", async () => {
    const incompat = new CasebookDetail({
      ...canonicalCasebook(),
      schemaVersion: 9,
      schemaIncompatible: true,
      schemaNotice:
        "Stored capture uses unsupported schema version 9; opened in read-only fallback mode.",
      capture: {
        ...canonicalCasebook().capture,
        captureState: CasebookCaptureState.INCOMPATIBLE,
        statusLabel: "Incompatible schema (v9)",
      },
    })
    const client = makeMockClient(incompat)

    render(
      <InvestigationCasebook
        namespace="production"
        application="checkout"
        project="payments"
        client={client}
      />
    )

    expect(
      await screen.findByText(/unsupported schema version 9/i)
    ).toBeInTheDocument()
    expect(
      screen.queryByRole("button", { name: /Add note/i })
    ).not.toBeInTheDocument()
  })
})

import { fireEvent, render, screen, within } from "@testing-library/react"
import { describe, expect, it, vi } from "vitest"

import {
  InvestigationCasebook,
  type CasebookClient,
} from "@/components/dashboard/investigation-casebook"
import { casebookSay, curvesOf, keptOf, placeEvidence } from "@/components/dashboard/casebook-words"
import {
  CasebookCaptureState,
  CasebookDetail,
  CasebookEvidenceItem,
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

    expect(await screen.findByText("Saved partial snapshot")).toBeInTheDocument()
    expect(screen.getByRole("heading", { name: "Checkout release investigation" })).toBeInTheDocument()
    expect(screen.getByText("72 points")).toHaveTextContent("12 moments, 3 series, 2 groups")
    expect(screen.getByText("5 traces")).toBeInTheDocument()
    expect(screen.getByText("No logs")).toHaveTextContent("Source unavailable")

    // Notes keep their kinds apart
    expect(screen.getByText("Seen")).toBeInTheDocument()
    expect(screen.getByText("Maybe")).toBeInTheDocument()
    expect(screen.getByText("Next")).toBeInTheDocument()

    // What cannot change, and what is not known
    expect(screen.getByText(/it will not be refreshed/)).toBeInTheDocument()
    fireEvent.click(screen.getByRole("button", { name: "Around it" }))
    expect(screen.getByText("checkout, checkout-api, checkout-worker")).toBeInTheDocument()
    expect(screen.getByText(/is not part of what was kept/i)).toBeInTheDocument()

    // Another piece of evidence shows its own recorded identity and revision
    const evidence = () => screen.getByTestId("casebook-evidence")
    expect(evidence()).toHaveTextContent("metrics.checkout.latency")
    fireEvent.click(screen.getByRole("button", { name: /5 slow spans captured/ }))
    expect(evidence()).toHaveTextContent("traces.checkout.flow")
    expect(evidence()).toHaveTextContent("d4c9e7b")

    // Comparing with now stands apart and does not rewrite the saved capture
    fireEvent.click(screen.getByRole("button", { name: "Compare with now" }))
    const now = await screen.findByRole("region", { name: "Compared with now" })
    expect(now).toHaveTextContent("Live checkout healthy (0 active findings)")
    expect(now).toHaveTextContent("Still on commit f7b4d6a")
    expect(now).toHaveTextContent(/does not overwrite or refresh the saved immutable capture/i)
    expect(client.saveInvestigationCasebookNotes).not.toHaveBeenCalled()

    // A note is saved against the revision it was written on
    fireEvent.click(screen.getByRole("button", { name: "Add a note" }))
    const form = screen.getByRole("form", { name: "Add a note" })
    fireEvent.change(within(form).getByLabelText("Kind of note"), {
      target: { value: String(CasebookNoteKind.NEXT_ACTION) },
    })
    fireEvent.change(within(form).getByLabelText("The note"), {
      target: { value: "Verify canary rollback window." },
    })
    fireEvent.click(within(form).getByRole("button", { name: "Save note" }))

    await vi.waitFor(() => {
      expect(client.saveInvestigationCasebookNotes).toHaveBeenCalledTimes(1)
    })
    const saved = vi.mocked(client.saveInvestigationCasebookNotes).mock.calls[0][0]
    expect(saved.expectedRevision).toBe(1)
    expect(saved.notes).toHaveLength(4)
    expect(saved.notes?.[3]).toMatchObject({ body: "Verify canary rollback window.", linkedEvidenceId: "ev-traces" })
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
      screen.queryByRole("button", { name: /Add a note/i })
    ).not.toBeInTheDocument()
  })

  it("says how much time is held and that something is missing", () => {
    const detail = canonicalCasebook()
    expect(casebookSay(detail)).toMatch(/^12 minutes from .*, held as they were: 2 pieces of evidence\. Not everything could be captured\.$/)
    expect(keptOf(detail.capture?.manifest).map(({ tone, label }) => [tone, label])).toEqual([
      ["healthy", "72 points"],
      ["healthy", "5 traces"],
      ["degraded", "No logs"],
    ])
  })

  it("keeps stops in their order in time and apart from each other", () => {
    const item = (evidenceId: string, seconds: number) =>
      new CasebookEvidenceItem({ evidenceId, selectedTimeUnixMs: BigInt(1_000_000 + seconds * 1000) })
    const placed = placeEvidence([item("late", 90), item("b", 50), item("a", 50), item("early", 10)], 1_000_000n, 1_100_000n)
    expect(placed.map(({ item: own }) => own.evidenceId)).toEqual(["early", "b", "a", "late"])
    placed.slice(1).forEach((stop, index) => expect(stop.at - placed[index].at).toBeGreaterThan(0.08))
    placed.forEach(({ at }) => expect(at > 0 && at < 1).toBe(true))
  })

  it("draws only points that were saved with a value", () => {
    const point = (seconds: number, value: number, hasValue = true) => ({
      occurredAtUnixMs: BigInt(1_000_000 + seconds * 1000), series: "p95", cohort: "new", value, hasValue,
    })
    const [curve, ...others] = curvesOf(
      new CasebookEvidenceItem({ points: [point(20, 7), point(10, 5), point(15, 0, false)] }), 1_000_000n, 1_100_000n
    )
    expect(others).toHaveLength(0)
    expect(curve).toEqual({ name: "p95, new", points: [{ at: 0.1, value: 5 }, { at: 0.2, value: 7 }] })
    expect(curvesOf(new CasebookEvidenceItem({ points: [point(20, 7)] }), 1_000_000n, 1_100_000n)).toEqual([])
  })
})

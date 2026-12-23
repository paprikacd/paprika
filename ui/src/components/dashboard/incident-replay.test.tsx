import { act, fireEvent, render, screen, within } from "@testing-library/react"
import { describe, expect, it, vi } from "vitest"

import {
  IncidentReplay,
  type IncidentReplayClient,
} from "@/components/dashboard/incident-replay"
import { clock } from "@/components/dashboard/casebook-words"
import { clockSeconds, replaySay, ticksOf } from "@/components/dashboard/replay-words"
import {
  DataState,
  GetIncidentReplayResponse,
  ReplayEventStatus,
  ReplayMode,
  ReplayTrackKind,
  type GetIncidentReplayRequest,
} from "@/gen/paprika/v1/api_pb"

const WIN_START = BigInt(Date.UTC(2026, 10, 11, 9, 41, 0))
const WIN_END = BigInt(Date.UTC(2026, 10, 11, 9, 53, 0))
const OCCURRED = BigInt(Date.UTC(2026, 10, 11, 9, 44, 0))
const OBS = BigInt(Date.UTC(2026, 10, 11, 9, 44, 1))
const RECV = BigInt(Date.UTC(2026, 10, 11, 9, 46, 0))
const AT_0945 = BigInt(Date.UTC(2026, 10, 11, 9, 45, 0))
const GAP_START = BigInt(Date.UTC(2026, 10, 11, 9, 47, 0))
const GAP_END = BigInt(Date.UTC(2026, 10, 11, 9, 50, 0))

function makeReplayResponse(
  mode: ReplayMode,
  playhead: bigint
): GetIncidentReplayResponse {
  const showTimeout = mode === ReplayMode.EVENT_HISTORY || playhead >= RECV
  return new GetIncidentReplayResponse({
    state: DataState.OK,
    caseId: "case-f01u",
    captureId: "cap-f01u",
    scope: {
      service: "checkout-api",
      environment: "production",
      region: "eu-west-1",
      route: "/checkout",
    },
    scopeLabel: "checkout-api / production / eu-west-1 / /checkout",
    windowStartUnixMs: WIN_START,
    windowEndExclusiveUnixMs: WIN_END,
    requestedMode: mode,
    effectiveMode: mode,
    initiallyPaused: true,
    playheadUnixMs: playhead,
    knownThenAvailable: true,
    visibleRecords: showTimeout
      ? [
          {
            record: {
              recordId: "ev-timeout",
              track: ReplayTrackKind.EVIDENCE,
              trackLabel: "Evidence",
              title: "Timeout event",
              summary: "Checkout request timed out",
              status: ReplayEventStatus.FAILURE,
              occurredAtUnixMs: OCCURRED,
              collectorObservedAtUnixMs: OBS,
              paprikaReceivedAtUnixMs: RECV,
            },
            visible: true,
            lateArrival: true,
            arrivalLagSeconds: BigInt(120),
            lateArrivalLabel: "Arrived 2m0s later at 09:46:00 UTC",
            placedAtUnixMs: mode === ReplayMode.EVENT_HISTORY ? OCCURRED : RECV,
          },
        ]
      : [],
    hiddenFutureCount: showTimeout ? 0 : 1,
    gaps:
      mode === ReplayMode.EVENT_HISTORY
        ? [
            {
              gapId: "gap-hb",
              track: ReplayTrackKind.EVIDENCE,
              signalName: "payment-svc heartbeat",
              startUnixMs: GAP_START,
              endExclusiveUnixMs: GAP_END,
              reason: "heartbeat drop",
              retrospectiveOnly: true,
            },
          ]
        : [],
    retrospectiveNotes:
      mode === ReplayMode.KNOWN_THEN
        ? [
            "Retrospective capture note — excluded from Known then: expected payment-svc heartbeat gap [09:47, 09:50) UTC.",
          ]
        : [],
    seekTimestampsUnixMs: [WIN_START, AT_0945, RECV, WIN_END],
    selectedRecordId: showTimeout ? "ev-timeout" : "",
    schematicNodes: ["Client", "checkout-api", "Downstream"],
    scopeNotice:
      "Replay is paused initially and moves the playhead across captured evidence only; no live production state is modified.",
    noSmoothingNotice:
      "Missing intervals stay explicit per affected signal; replay never smooths across gaps or fabricates intermediate numeric readings.",
  })
}

describe("IncidentReplay", () => {
  it("renders paused-first Known then at 09:46 with three distinct clocks, steps back to 09:45 hiding future timeout, and switches to Event history with late-arrival label", async () => {
    const mockGet = vi.fn<IncidentReplayClient["getIncidentReplay"]>(
      async (req) => {
        const typed = req as GetIncidentReplayRequest
        const mode = typed.mode || ReplayMode.KNOWN_THEN
        const ph =
          typed.playheadUnixMs && typed.playheadUnixMs > BigInt(0)
            ? typed.playheadUnixMs
            : RECV
        return makeReplayResponse(mode, ph)
      }
    )

    render(
      <IncidentReplay
        namespace="production"
        application="checkout-api"
        project="payments"
        initialCaseId="case-f01u"
        client={{ getIncidentReplay: mockGet }}
      />
    )

    // Paused at first, with its three clocks kept apart
    const event = await screen.findByTestId("replay-event")
    expect(within(event).getByRole("heading", { name: "Timeout event" })).toBeInTheDocument()
    expect(screen.getByRole("button", { name: "Play" })).toBeInTheDocument()
    expect(within(event).getByText("It happened").nextSibling).toHaveTextContent(clockSeconds(OCCURRED))
    expect(within(event).getByText("The collector saw it").nextSibling).toHaveTextContent(clockSeconds(OBS))
    expect(within(event).getByText("Paprika heard").nextSibling).toHaveTextContent(clockSeconds(RECV))
    expect(screen.getByRole("region", { name: `From ${clock(WIN_START)} to ${clock(WIN_END)}, now at ${clockSeconds(RECV)}` })).toBeInTheDocument()
    expect(
      screen.getByText(/excluded from Known then: expected payment-svc heartbeat gap \[09:47, 09:50\) UTC/)
    ).toBeInTheDocument()

    // Step backward to 09:45 -> timeout MUST be excluded from Known then!
    fireEvent.click(screen.getByRole("button", { name: "Previous event" }))
    expect(
      await screen.findByText(new RegExp(`Nothing had reached Paprika by ${clockSeconds(AT_0945)}`))
    ).toBeInTheDocument()
    expect(screen.queryByText("Timeout event")).not.toBeInTheDocument()
    expect(screen.getByText("0 of 1, 1 still to come")).toBeInTheDocument()

    // Known now -> timeout is visible, and it is said that it came late
    fireEvent.click(screen.getByRole("button", { name: "Known now" }))
    expect((await screen.findAllByText("Arrived 2 minutes late")).length).toBeGreaterThanOrEqual(1)
    expect(screen.getByText("Nothing from payment-svc heartbeat")).toBeInTheDocument()
  })

  it("plays from one recorded moment to the next and stops at the last", async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true })
    try {
      const mockGet = vi.fn<IncidentReplayClient["getIncidentReplay"]>(async (req) =>
        makeReplayResponse(ReplayMode.KNOWN_THEN, (req as GetIncidentReplayRequest).playheadUnixMs || AT_0945)
      )
      render(<IncidentReplay namespace="production" application="checkout-api" client={{ getIncidentReplay: mockGet }} />)
      const where = await screen.findByLabelText("Where in the replay")
      expect(where).toHaveValue("1")

      await act(() => vi.advanceTimersByTimeAsync(5000))
      expect(where).toHaveValue("1")

      fireEvent.click(screen.getByRole("button", { name: "2x" }))
      fireEvent.click(screen.getByRole("button", { name: "Play" }))
      await act(() => vi.advanceTimersByTimeAsync(650))
      expect(where).toHaveValue("2")
      await act(() => vi.advanceTimersByTimeAsync(1300))
      expect(where).toHaveValue("3")
      expect(screen.getByRole("button", { name: "Play" })).toBeInTheDocument()
    } finally {
      vi.useRealTimers()
    }
  })

  it("disables Known then cleanly when Paprika receipt timestamps are missing", async () => {
    const noReceipt = new GetIncidentReplayResponse({
      ...makeReplayResponse(ReplayMode.EVENT_HISTORY, RECV),
      knownThenAvailable: false,
      knownThenDisabledReason:
        "Paprika receipt timestamps (paprika_received_at) are absent on this capture; Known then mode is disabled rather than inventing availability times or relabeling collector ObservedTimestamp.",
    })

    render(
      <IncidentReplay
        namespace="production"
        application="checkout-api"
        client={{
          getIncidentReplay: vi.fn().mockResolvedValue(noReceipt),
        }}
      />
    )

    expect(
      await screen.findByText(/Known then mode is disabled/i)
    ).toBeInTheDocument()
    expect(screen.getByRole("button", { name: "Known then" })).toBeDisabled()
  })

  it("says what is played back, and nothing when there is nothing", () => {
    expect(replaySay(makeReplayResponse(ReplayMode.KNOWN_THEN, AT_0945))).toMatch(
      /^12 minutes from .*, played back from what was saved: 1 event\.$/
    )
    expect(replaySay(new GetIncidentReplayResponse({ state: DataState.NOT_CONFIGURED }))).toBeNull()
  })

  it("writes round times under the lanes", () => {
    const start = Number(WIN_START)
    expect(ticksOf(start, Number(WIN_END)).every((tick) => tick % 120_000 === 0)).toBe(true)
    expect(ticksOf(start, start + 60_000).length).toBeLessThanOrEqual(7)
  })
})

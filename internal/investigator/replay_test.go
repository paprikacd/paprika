package investigator

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestEvaluateIncidentReplay_CanonicalF01ThreeClocksAndKnownThenBoundary(t *testing.T) {
	t.Parallel()

	winStart := time.Date(2026, 11, 11, 9, 41, 0, 0, time.UTC)
	winEnd := time.Date(2026, 11, 11, 9, 53, 0, 0, time.UTC)
	occurred := time.Date(2026, 11, 11, 9, 44, 0, 0, time.UTC)
	collectorObs := time.Date(2026, 11, 11, 9, 44, 1, 0, time.UTC)
	paprikaRecv := time.Date(2026, 11, 11, 9, 46, 0, 0, time.UTC)
	gapStart := time.Date(2026, 11, 11, 9, 47, 0, 0, time.UTC)
	gapEnd := time.Date(2026, 11, 11, 9, 50, 0, 0, time.UTC)

	base := ReplayEvaluationInput{
		CaseID:             "case-f01",
		CaptureID:          "cap-f01",
		Scope:              ReplayScope{Service: "checkout-api", Environment: "production", Region: "eu-west-1", Route: "/checkout"},
		WindowStart:        winStart,
		WindowEndExclusive: winEnd,
		Records: []ReplayRecord{
			{
				RecordID:            "ev-timeout",
				Track:               ReplayTrackEvidence,
				TrackLabel:          "Evidence",
				Title:               "Timeout event",
				Summary:             "Checkout request timed out waiting for payment-svc",
				Status:              ReplayEventFailure,
				OccurredAt:          occurred,
				CollectorObservedAt: collectorObs,
				PaprikaReceivedAt:   paprikaRecv,
			},
			{
				RecordID:            "dep-rollout",
				Track:               ReplayTrackDeployment,
				TrackLabel:          "production",
				Title:               "Deployment revision f7b4d6a",
				Summary:             "Production rollout shifted to f7b4d6a",
				Status:              ReplayEventChange,
				OccurredAt:          time.Date(2026, 11, 11, 9, 43, 0, 0, time.UTC),
				CollectorObservedAt: time.Date(2026, 11, 11, 9, 43, 0, 0, time.UTC),
				PaprikaReceivedAt:   time.Date(2026, 11, 11, 9, 43, 5, 0, time.UTC),
				Revision:            "f7b4d6a",
			},
		},
		Gaps: []ReplayTrackGap{
			{
				GapID:             "gap-heartbeat",
				Track:             ReplayTrackEvidence,
				SignalName:        "payment-svc heartbeat",
				Start:             gapStart,
				EndExclusive:      gapEnd,
				Reason:            "collector heartbeat drop",
				RetrospectiveOnly: true,
			},
		},
	}

	// 1. Known then at 09:45:00 -> timeout event MUST be absent (received at 09:46:00).
	at0945 := base
	at0945.Mode = ReplayModeKnownThen
	at0945.Playhead = time.Date(2026, 11, 11, 9, 45, 0, 0, time.UTC)
	eval0945 := EvaluateIncidentReplay(&at0945)

	require.True(t, eval0945.InitiallyPaused)
	require.True(t, eval0945.KnownThenAvailable)
	require.Equal(t, ReplayModeKnownThen, eval0945.EffectiveMode)
	require.Len(t, eval0945.VisibleRecords, 1)
	require.Equal(t, "dep-rollout", eval0945.VisibleRecords[0].Record.RecordID)
	require.Equal(t, int32(1), eval0945.HiddenFutureCount)
	// Heartbeat gap [09:47, 09:50) is after playhead 09:45 -> excluded from Known then, kept as retrospective note.
	require.Empty(t, eval0945.Gaps)
	require.Len(t, eval0945.RetrospectiveNotes, 1)
	require.Contains(t, eval0945.RetrospectiveNotes[0], "[09:47, 09:50) UTC")

	// 2. Known then at 09:46:00 -> timeout event becomes visible with all three distinct clocks intact!
	at0946 := base
	at0946.Mode = ReplayModeKnownThen
	at0946.Playhead = paprikaRecv
	eval0946 := EvaluateIncidentReplay(&at0946)

	require.Len(t, eval0946.VisibleRecords, 2)
	require.Equal(t, "ev-timeout", eval0946.VisibleRecords[1].Record.RecordID)
	require.Equal(t, occurred, eval0946.VisibleRecords[1].Record.OccurredAt)
	require.Equal(t, collectorObs, eval0946.VisibleRecords[1].Record.CollectorObservedAt)
	require.Equal(t, paprikaRecv, eval0946.VisibleRecords[1].Record.PaprikaReceivedAt)
	require.True(t, eval0946.VisibleRecords[1].LateArrival)
	require.Equal(t, int64(120), eval0946.VisibleRecords[1].ArrivalLagSeconds)

	// 3. Event history places timeout at 09:44:00 with clear later-arrival label and per-signal gap intact.
	histIn := base
	histIn.Mode = ReplayModeEventHistory
	histIn.Playhead = paprikaRecv
	evalHist := EvaluateIncidentReplay(&histIn)

	require.Equal(t, ReplayModeEventHistory, evalHist.EffectiveMode)
	require.Len(t, evalHist.VisibleRecords, 2)
	require.Equal(t, occurred, evalHist.VisibleRecords[1].PlacedAt)
	require.Contains(t, evalHist.VisibleRecords[1].LateArrivalLabel, "2m0s later")
	require.Contains(t, evalHist.VisibleRecords[1].LateArrivalLabel, "09:46:00 UTC")
	require.Len(t, evalHist.Gaps, 1)
	require.Equal(t, ReplayTrackEvidence, evalHist.Gaps[0].Track)

	// 4. Missing PaprikaReceivedAt disables Known then rather than relabeling CollectorObservedAt!
	noReceipt := base
	noReceipt.Mode = ReplayModeKnownThen
	noReceipt.Playhead = paprikaRecv
	noReceipt.Records = []ReplayRecord{
		{
			RecordID:            "ev-no-receipt",
			Track:               ReplayTrackEvidence,
			Title:               "Timeout event",
			OccurredAt:          occurred,
			CollectorObservedAt: collectorObs,
			// PaprikaReceivedAt intentionally zero!
		},
	}
	evalNoReceipt := EvaluateIncidentReplay(&noReceipt)
	require.False(t, evalNoReceipt.KnownThenAvailable)
	require.Equal(t, ReplayModeEventHistory, evalNoReceipt.EffectiveMode)
	require.Contains(t, evalNoReceipt.KnownThenDisabledReason, "ObservedTimestamp")
}

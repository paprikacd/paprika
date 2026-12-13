package main

import (
	"bytes"
	"context"
	"testing"
	"time"

	"connectrpc.com/connect"
	"github.com/stretchr/testify/require"

	paprikav1 "github.com/benebsworth/paprika/internal/api/paprika/v1"
	"github.com/benebsworth/paprika/internal/api/paprika/v1/v1connect"
)

type fakeReplayClient struct {
	v1connect.PaprikaServiceClient
	lastReq *paprikav1.GetIncidentReplayRequest
	resp    *paprikav1.GetIncidentReplayResponse
}

func (f *fakeReplayClient) GetIncidentReplay(
	_ context.Context,
	req *connect.Request[paprikav1.GetIncidentReplayRequest],
) (*connect.Response[paprikav1.GetIncidentReplayResponse], error) {
	f.lastReq = req.Msg
	return connect.NewResponse(f.resp), nil
}

func TestAppsReplayCmd_FlagsAndThreeClockOutput(t *testing.T) {
	t.Parallel()

	winStart := time.Date(2026, 11, 11, 9, 41, 0, 0, time.UTC).UnixMilli()
	winEnd := time.Date(2026, 11, 11, 9, 53, 0, 0, time.UTC).UnixMilli()
	occurred := time.Date(2026, 11, 11, 9, 44, 0, 0, time.UTC).UnixMilli()
	obs := time.Date(2026, 11, 11, 9, 44, 1, 0, time.UTC).UnixMilli()
	recv := time.Date(2026, 11, 11, 9, 46, 0, 0, time.UTC).UnixMilli()

	fake := &fakeReplayClient{
		resp: &paprikav1.GetIncidentReplayResponse{
			State:                    paprikav1.DataState_DATA_STATE_OK,
			CaseId:                   "case-f01",
			CaptureId:                "cap-f01",
			ScopeLabel:               "checkout-api / production / eu-west-1 / /checkout",
			WindowStartUnixMs:        winStart,
			WindowEndExclusiveUnixMs: winEnd,
			EffectiveMode:            paprikav1.ReplayMode_REPLAY_MODE_KNOWN_THEN,
			InitiallyPaused:          true,
			PlayheadUnixMs:           recv,
			KnownThenAvailable:       true,
			VisibleRecords: []*paprikav1.EvaluatedReplayRecord{
				{
					Record: &paprikav1.ReplayRecord{
						RecordId:                  "ev-timeout",
						Track:                     paprikav1.ReplayTrackKind_REPLAY_TRACK_KIND_EVIDENCE,
						Title:                     "Timeout event",
						OccurredAtUnixMs:          occurred,
						CollectorObservedAtUnixMs: obs,
						PaprikaReceivedAtUnixMs:   recv,
					},
					Visible:          true,
					LateArrival:      true,
					LateArrivalLabel: "Arrived 2m0s later at 09:46:00 UTC",
				},
			},
			RetrospectiveNotes: []string{"Retrospective capture note — excluded from Known then: payment-svc heartbeat gap [09:47, 09:50) UTC."},
			ScopeNotice:        "Replay is paused initially and moves the playhead across captured evidence only.",
		},
	}

	outFmt := outputTable
	cmd := replayAppCmd(
		context.Background(),
		func() (v1connect.PaprikaServiceClient, error) { return fake, nil },
		func() string { return "production" },
		&outFmt,
	)
	var buf bytes.Buffer
	cmd.SetOut(&buf)
	cmd.SetArgs([]string{"checkout-api", "--case-id", "case-f01", "--mode", "known-then", "--at", "2026-11-11T09:46:00Z"})
	require.NoError(t, cmd.Execute())

	require.NotNil(t, fake.lastReq)
	require.Equal(t, "case-f01", fake.lastReq.GetCaseId())
	require.Equal(t, recv, fake.lastReq.GetPlayheadUnixMs())

	text := buf.String()
	require.Contains(t, text, "09:44:00")
	require.Contains(t, text, "09:44:01")
	require.Contains(t, text, "09:46:00")
	require.Contains(t, text, "Arrived 2m0s later")
	require.Contains(t, text, "[09:47, 09:50) UTC")
}

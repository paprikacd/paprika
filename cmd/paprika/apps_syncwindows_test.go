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

type fakeSyncWindowsClient struct {
	v1connect.PaprikaServiceClient
	gotReq *paprikav1.GetApplicationSyncWindowsRequest
	resp   *paprikav1.GetApplicationSyncWindowsResponse
}

func (f *fakeSyncWindowsClient) GetApplicationSyncWindows(
	_ context.Context,
	req *connect.Request[paprikav1.GetApplicationSyncWindowsRequest],
) (*connect.Response[paprikav1.GetApplicationSyncWindowsResponse], error) {
	f.gotReq = req.Msg
	return connect.NewResponse(f.resp), nil
}

func TestSyncWindowsAppCmd_FormatsForecastAndDistinguishesNextEligible(t *testing.T) {
	t.Parallel()

	melb, err := time.LoadLocation("Australia/Melbourne")
	require.NoError(t, err)

	fakeClient := &fakeSyncWindowsClient{
		resp: &paprikav1.GetApplicationSyncWindowsResponse{
			Namespace:         "payments",
			Name:              "checkout",
			Stage:             "production",
			EffectiveTimezone: "Australia/Melbourne",
			EvaluatedAtUnixMs: time.Date(2026, 11, 11, 14, 25, 0, 0, melb).UnixMilli(),
			Valid:             true,
			Current: &paprikav1.SyncWindowDecision{
				Allowed:              false,
				Code:                 "BLOCKED_ACTIVE_BLOCK",
				Reason:               "Blocked by block rule #2 (15 14 * * *) until 14:45 AEDT.",
				NextTransitionUnixMs: time.Date(2026, 11, 11, 14, 45, 0, 0, melb).UnixMilli(),
			},
			NextEligible: &paprikav1.SyncWindowSpan{
				StartUnixMs: time.Date(2026, 11, 11, 15, 15, 0, 0, melb).UnixMilli(),
				EndUnixMs:   time.Date(2026, 11, 11, 16, 0, 0, 0, melb).UnixMilli(),
			},
			CombinedBlocks: []*paprikav1.SyncWindowCombinedBlock{{
				StartUnixMs: time.Date(2026, 11, 11, 14, 15, 0, 0, melb).UnixMilli(),
				EndUnixMs:   time.Date(2026, 11, 11, 15, 15, 0, 0, melb).UnixMilli(),
				RuleIndexes: []int32{1, 2},
			}},
			Rules: []*paprikav1.SyncWindowRuleExplanation{
				{Index: 0, Kind: "Allow", Schedule: "0 14 * * *", Duration: "2h", EffectiveTimezone: "Australia/Melbourne", AppliesToStage: true, Valid: true},
				{Index: 1, Kind: "Block", Schedule: "15 14 * * *", Duration: "30m", EffectiveTimezone: "Australia/Melbourne", AppliesToStage: true, Valid: true},
			},
			Intervals: []*paprikav1.SyncWindowForecastInterval{
				{
					StartUnixMs:         time.Date(2026, 11, 11, 14, 15, 0, 0, melb).UnixMilli(),
					EndUnixMs:           time.Date(2026, 11, 11, 14, 40, 0, 0, melb).UnixMilli(),
					Allowed:             false,
					Reason:              "Blocked by block rule #2 (15 14 * * *) until 14:45 AEDT.",
					ContainsEvaluatedAt: true,
				},
				{
					StartUnixMs: time.Date(2026, 11, 11, 15, 15, 0, 0, melb).UnixMilli(),
					EndUnixMs:   time.Date(2026, 11, 11, 16, 0, 0, 0, melb).UnixMilli(),
					Allowed:     true,
					Reason:      "Eligible by window rules: within allow rule #1 (0 14 * * *) with no active block.",
				},
			},
			EligibilityNotice: "Window eligibility reflects configured sync-window rules assuming unchanged configuration.",
		},
	}

	output := "table"
	cmd := syncWindowsAppCmd(
		context.Background(),
		func() (v1connect.PaprikaServiceClient, error) { return fakeClient, nil },
		func() string { return "payments" },
		&output,
	)
	var buf bytes.Buffer
	cmd.SetOut(&buf)
	cmd.SetErr(&buf)
	cmd.SetArgs([]string{"checkout", "--stage", "production", "--horizon", "6h", "--timezone", "Australia/Melbourne"})
	require.NoError(t, cmd.Execute())

	require.Equal(t, "payments", fakeClient.gotReq.Namespace)
	require.Equal(t, "checkout", fakeClient.gotReq.Name)
	require.Equal(t, "production", fakeClient.gotReq.Stage)
	require.Equal(t, int64(21600), fakeClient.gotReq.HorizonSeconds)

	out := buf.String()
	require.Contains(t, out, "Status:            Blocked")
	require.Contains(t, out, "Next Transition:   2026-11-11 14:45 AEDT (rule boundary hint, not necessarily eligible)")
	require.Contains(t, out, "Next Eligible:     2026-11-11 15:15–16:00 AEDT (04:15–05:00 UTC)")
	require.Contains(t, out, "Combined Blocks:   2026-11-11 14:15–15:15 AEDT")
	require.Contains(t, out, "Blocked (now)")
	require.Contains(t, out, "Eligible by window rules")
}

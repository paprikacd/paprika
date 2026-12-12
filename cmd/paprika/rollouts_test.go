/*
Copyright 2026.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0

Unless required by applicable law or agreed to in writing, software
distributed under the License is distributed on an "AS IS" BASIS,
WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
See the License for the specific language governing permissions and
limitations under the License.
*/

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"testing"
	"time"

	"connectrpc.com/connect"
	"github.com/stretchr/testify/require"

	paprikav1 "github.com/benebsworth/paprika/internal/api/paprika/v1"
	"github.com/benebsworth/paprika/internal/api/paprika/v1/v1connect"
)

type fakeRolloutCLI struct {
	v1connect.PaprikaServiceClient
	lastReq *paprikav1.GetRolloutDecisionEvidenceRequest
	resp    *paprikav1.GetRolloutDecisionEvidenceResponse
}

func (f *fakeRolloutCLI) GetRolloutDecisionEvidence(
	_ context.Context,
	req *connect.Request[paprikav1.GetRolloutDecisionEvidenceRequest],
) (*connect.Response[paprikav1.GetRolloutDecisionEvidenceResponse], error) {
	f.lastReq = req.Msg
	return connect.NewResponse(f.resp), nil
}

func TestRolloutsEvidenceCmd_TableAndJSON(t *testing.T) {
	t.Parallel()

	errThresh := 1.0
	errObs := 0.8
	latThresh := 300.0
	latObs := 340.0
	fresh := int64(12)

	fakeClient := &fakeRolloutCLI{
		resp: &paprikav1.GetRolloutDecisionEvidenceResponse{
			State:                    paprikav1.DataState_DATA_STATE_OK,
			Rollout:                  &paprikav1.FleetObjectKey{Namespace: "payments", Name: "checkout-api"},
			StrategyType:             "Canary",
			RolloutPhase:             "Paused",
			CanaryTrafficPercent:     5,
			LiveReleaseName:          "rls-1042",
			LiveReleaseRevision:      "7d4f8a12",
			LivePolicyId:             "rollout-policy-03",
			LivePolicyHash:           "abcdef0123456789",
			RetentionLimit:           32,
			AdvanceAvailable:         false,
			AdvanceUnavailableReason: "Unavailable — decision is Blocked.",
			GovernanceNotice:         "Recorded decision for this release, stage, and policy. This is a stable, read-only record, not an authorization for a new action.",
			CurrentReceipt: &paprikav1.RolloutDecisionReceiptView{
				Id:              "rcpt-0-a1b2c3d4",
				ReleaseName:     "rls-1042",
				ReleaseRevision: "7d4f8a12",
				Stage:           "Canary — 5% of traffic",
				PolicyId:        "rollout-policy-03",
				PolicyHash:      "abcdef0123456789",
				Outcome:         paprikav1.RolloutDecisionOutcome_ROLLOUT_DECISION_OUTCOME_BLOCKED,
				Authority:       paprikav1.RolloutDecisionAuthority_ROLLOUT_DECISION_AUTHORITY_AUTOMATED_CHECK,
				Actor:           "rollout-controller",
				PassedChecks:    2,
				FailedChecks:    1,
				DecidedAtUnixMs: time.Date(2026, 12, 12, 11, 0, 0, 0, time.UTC).UnixMilli(),
				Persisted:       true,
				Checks: []*paprikav1.RolloutCheckEvidenceView{
					{
						Name:              "Error ratio",
						Unit:              "%",
						ThresholdOperator: "<=",
						ThresholdValue:    &errThresh,
						ObservedValue:     &errObs,
						Samples:           10000,
						Failures:          80,
						FreshnessSeconds:  &fresh,
						Outcome:           paprikav1.RolloutCheckOutcome_ROLLOUT_CHECK_OUTCOME_PASS,
						Authority:         paprikav1.RolloutDecisionAuthority_ROLLOUT_DECISION_AUTHORITY_AUTOMATED_CHECK,
						Eligible:          true,
					},
					{
						Name:              "Latency p95",
						Unit:              "ms",
						ThresholdOperator: "<=",
						ThresholdValue:    &latThresh,
						ObservedValue:     &latObs,
						Samples:           10000,
						FreshnessSeconds:  &fresh,
						Outcome:           paprikav1.RolloutCheckOutcome_ROLLOUT_CHECK_OUTCOME_FAIL,
						Authority:         paprikav1.RolloutDecisionAuthority_ROLLOUT_DECISION_AUTHORITY_AUTOMATED_CHECK,
						Eligible:          true,
					},
				},
			},
			Receipts: []*paprikav1.RolloutDecisionReceiptSummary{
				{Id: "rcpt-0-a1b2c3d4"},
			},
		},
	}

	outFmt := outputTable
	cmd := newRolloutsCmd(
		context.Background(),
		func() (v1connect.PaprikaServiceClient, error) { return fakeClient, nil },
		func() string { return "payments" },
		&outFmt,
	)
	var buf bytes.Buffer
	cmd.SetOut(&buf)
	cmd.SetArgs([]string{"evidence", "checkout-api", "--receipt", "rcpt-0-a1b2c3d4"})
	require.NoError(t, cmd.Execute())

	require.Equal(t, "payments", fakeClient.lastReq.Namespace)
	require.Equal(t, "checkout-api", fakeClient.lastReq.Name)
	require.Equal(t, "rcpt-0-a1b2c3d4", fakeClient.lastReq.ReceiptId)

	out := buf.String()
	require.Contains(t, out, "rls-1042")
	require.Contains(t, out, "rollout-policy-03")
	require.Contains(t, out, "Blocked (2 passed, 1 failed")
	require.Contains(t, out, "Latency p95")
	require.Contains(t, out, "340 ms")
	require.Contains(t, out, "not an authorization for a new action")

	// JSON output.
	outFmt = outputJSON
	buf.Reset()
	cmd.SetArgs([]string{"evidence", "checkout-api"})
	require.NoError(t, cmd.Execute())
	var decoded map[string]any
	require.NoError(t, json.Unmarshal(buf.Bytes(), &decoded))
	require.Equal(t, "rls-1042", decoded["liveReleaseName"])
}

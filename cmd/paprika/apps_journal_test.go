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
	"testing"
	"time"

	"connectrpc.com/connect"
	"github.com/stretchr/testify/require"

	paprikav1 "github.com/benebsworth/paprika/internal/api/paprika/v1"
	"github.com/benebsworth/paprika/internal/api/paprika/v1/v1connect"
)

type fakeJournalClient struct {
	v1connect.PaprikaServiceClient
	resp    *paprikav1.GetDeploymentExecutionJournalResponse
	lastReq *paprikav1.GetDeploymentExecutionJournalRequest
}

func (f *fakeJournalClient) GetDeploymentExecutionJournal(
	_ context.Context,
	req *connect.Request[paprikav1.GetDeploymentExecutionJournalRequest],
) (*connect.Response[paprikav1.GetDeploymentExecutionJournalResponse], error) {
	f.lastReq = req.Msg
	return connect.NewResponse(f.resp), nil
}

func TestAppsJournalCmd_TableOutputAndFlags(t *testing.T) {
	t.Parallel()

	base := time.Date(2026, 11, 11, 15, 16, 0, 0, time.UTC)
	fc := &fakeJournalClient{
		resp: &paprikav1.GetDeploymentExecutionJournalResponse{
			State:                  paprikav1.DataState_DATA_STATE_OK,
			Application:            &paprikav1.FleetObjectKey{Namespace: "production", Name: "checkout"},
			ReleaseName:            "rel-281",
			ConfigId:               "cfg-042",
			TargetLabel:            "mel-prod / production",
			RetentionLimit:         5000,
			RetentionHorizonUnixMs: base.Add(-time.Hour).UnixMilli(),
			Gaps: []*paprikav1.ExecutionJournalGap{
				{
					GapId:         "gap-1",
					StartAtUnixMs: base.Add(-10 * time.Minute).UnixMilli(),
					EndAtUnixMs:   base.Add(-8 * time.Minute).UnixMilli(),
					Reason:        "recorder_restart",
					Detail:        "Restart gap",
				},
			},
			Events: []*paprikav1.ExecutionJournalEvent{
				{
					EventId:          "evt-apply",
					IngestionSeq:     5,
					OccurredAtUnixMs: base.UnixMilli(),
					Title:            "Apply completed",
					Status:           paprikav1.ExecutionJournalEventStatus_EXECUTION_JOURNAL_EVENT_STATUS_PASSED,
					CausalParentId:   "evt-window",
					ResourceRef: &paprikav1.ExecutionJournalResourceRef{
						Kind:           "Job",
						Name:           "verify-02",
						RetentionState: paprikav1.ExecutionResourceRetentionState_EXECUTION_RESOURCE_RETENTION_STATE_EXPIRED,
					},
				},
			},
			ChronologyNotice: "Recorded history is read-only.",
		},
	}

	output := outputTable
	cmd := journalAppCmd(
		t.Context(),
		func() (v1connect.PaprikaServiceClient, error) { return fc, nil },
		func() string { return "production" },
		&output,
	)
	var buf bytes.Buffer
	cmd.SetOut(&buf)
	cmd.SetArgs([]string{"checkout", "--release", "rel-281", "--limit", "25"})
	require.NoError(t, cmd.Execute())

	require.Equal(t, "production", fc.lastReq.Namespace)
	require.Equal(t, "checkout", fc.lastReq.Name)
	require.Equal(t, "rel-281", fc.lastReq.ReleaseName)
	require.Equal(t, uint32(25), fc.lastReq.PageSize)

	out := buf.String()
	require.Contains(t, out, "Execution journal: production/checkout / rel-281")
	require.Contains(t, out, "Recorder Gaps (1)")
	require.Contains(t, out, "Apply completed")
	require.Contains(t, out, "Job/verify-02 (expired)")
	require.Contains(t, out, "Recorded history is read-only")
}

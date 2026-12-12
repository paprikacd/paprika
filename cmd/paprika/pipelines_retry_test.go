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

	"connectrpc.com/connect"
	"github.com/stretchr/testify/require"

	paprikav1 "github.com/benebsworth/paprika/internal/api/paprika/v1"
	"github.com/benebsworth/paprika/internal/api/paprika/v1/v1connect"
)

type fakePipelineRetryClient struct {
	v1connect.PaprikaServiceClient
	previewResp *paprikav1.GetPipelineRetryPreviewResponse
	retryResp   *paprikav1.RetryStepResponse
	lastPreview *paprikav1.GetPipelineRetryPreviewRequest
	lastRetry   *paprikav1.RetryStepRequest
	retryCalled bool
}

func (f *fakePipelineRetryClient) GetPipelineRetryPreview(
	_ context.Context,
	req *connect.Request[paprikav1.GetPipelineRetryPreviewRequest],
) (*connect.Response[paprikav1.GetPipelineRetryPreviewResponse], error) {
	f.lastPreview = req.Msg
	return connect.NewResponse(f.previewResp), nil
}

func (f *fakePipelineRetryClient) RetryStep(
	_ context.Context,
	req *connect.Request[paprikav1.RetryStepRequest],
) (*connect.Response[paprikav1.RetryStepResponse], error) {
	f.retryCalled = true
	f.lastRetry = req.Msg
	return connect.NewResponse(f.retryResp), nil
}

func sampleCLIPrereview(eligible bool) *paprikav1.GetPipelineRetryPreviewResponse {
	resp := &paprikav1.GetPipelineRetryPreviewResponse{
		PipelineNamespace:   "payments",
		PipelineName:        "pipe-281",
		PipelineUid:         "uid-281",
		Generation:          3,
		ObservedGeneration:  3,
		ResourceVersion:     "rv-opaque-7",
		CurrentExecutionId:  "attempt-02",
		PipelinePhase:       "Failed",
		SelectedStep:        "Deploy",
		SelectedStepPhase:   "Failed",
		Eligible:            eligible,
		PreservedCount:      3,
		AffectedCount:       3,
		RerunCount:          1,
		ResetCount:          2,
		NextExecutionIdNote: "Assigned after acceptance",
		ScopeNotice:         "Ordinary pipeline step retry is distinct from candidate verification retry (32-attempt limit).",
		Steps: []*paprikav1.PipelineRetryStepImpact{
			{Name: "Build", CurrentPhase: "Succeeded", Disposition: paprikav1.PipelineRetryDisposition_PIPELINE_RETRY_DISPOSITION_PRESERVED, Reason: "Completed prerequisite preserved"},
			{Name: "Deploy", CurrentPhase: "Failed", Disposition: paprikav1.PipelineRetryDisposition_PIPELINE_RETRY_DISPOSITION_RERUN, Selected: true, ResetsRetryBudget: true, ConfiguredRetries: 2, Reason: "Selected step reruns"},
			{Name: "Smoke", CurrentPhase: "Skipped", Disposition: paprikav1.PipelineRetryDisposition_PIPELINE_RETRY_DISPOSITION_RESET, ResetsRetryBudget: true, ConfiguredRetries: 1, Reason: "Transitive descendant resets"},
		},
		StopCheck: &paprikav1.PipelineRetryStopCheck{
			Passed:          eligible,
			AllJobsTerminal: eligible,
			ActivePodCount:  0,
			OldJobSummary:   "Terminal confirmed",
			DeletionSummary: "Complete",
		},
	}
	if !eligible {
		resp.Blockers = []*paprikav1.PipelineRetryBlocker{
			{Code: "STOP_CHECK_FAILED", Message: "prior Job jobs/pipe-281-deploy is active"},
		}
	}
	return resp
}

func TestPipelinesRetryCmd_PreviewWithoutYesDoesNotMutate(t *testing.T) {
	t.Parallel()
	fc := &fakePipelineRetryClient{
		previewResp: sampleCLIPrereview(true),
		retryResp:   &paprikav1.RetryStepResponse{ExecutionId: "retry-999"},
	}
	output := outputTable
	cmd := newPipelinesCmd(
		t.Context(),
		func() (v1connect.PaprikaServiceClient, error) { return fc, nil },
		func() string { return "payments" },
		&output,
	)
	var buf bytes.Buffer
	cmd.SetOut(&buf)
	cmd.SetArgs([]string{"retry", "pipe-281", "--step", "Deploy"})

	require.NoError(t, cmd.Execute())
	require.False(t, fc.retryCalled, "preview mode without --yes must never mutate")
	require.NotNil(t, fc.lastPreview)
	require.Equal(t, "Deploy", fc.lastPreview.StepName)

	out := buf.String()
	require.Contains(t, out, "3 preserved · 3 affected")
	require.Contains(t, out, "Assigned after acceptance")
	require.Contains(t, out, "Terminal confirmed")
	require.Contains(t, out, "Rerun")
	require.Contains(t, out, "Reset")
	require.Contains(t, out, "Preserved")
	require.Contains(t, out, "32-attempt")
}

func TestPipelinesRetryCmd_YesBindsSnapshotAndReturnsConfirmedExecutionID(t *testing.T) {
	t.Parallel()
	fc := &fakePipelineRetryClient{
		previewResp: sampleCLIPrereview(true),
		retryResp:   &paprikav1.RetryStepResponse{ExecutionId: "retry-12345", ResourceVersion: "rv-opaque-8"},
	}
	output := outputTable
	cmd := newPipelinesCmd(
		t.Context(),
		func() (v1connect.PaprikaServiceClient, error) { return fc, nil },
		func() string { return "payments" },
		&output,
	)
	var buf bytes.Buffer
	cmd.SetOut(&buf)
	cmd.SetArgs([]string{"retry", "pipe-281", "--step", "Deploy", "--yes"})

	require.NoError(t, cmd.Execute())
	require.True(t, fc.retryCalled)
	require.NotNil(t, fc.lastRetry)
	require.Equal(t, "uid-281", fc.lastRetry.GetExpectedPipelineUid())
	require.EqualValues(t, 3, fc.lastRetry.GetExpectedObservedGeneration())
	require.Equal(t, "rv-opaque-7", fc.lastRetry.GetExpectedResourceVersion())
	require.Equal(t, "attempt-02", fc.lastRetry.GetExpectedExecutionId())
	require.Contains(t, buf.String(), "New execution ID: retry-12345")
}

func TestPipelinesRetryCmd_BlockedPreviewRefusesExecution(t *testing.T) {
	t.Parallel()
	fc := &fakePipelineRetryClient{
		previewResp: sampleCLIPrereview(false),
	}
	output := outputTable
	cmd := newPipelinesCmd(
		t.Context(),
		func() (v1connect.PaprikaServiceClient, error) { return fc, nil },
		func() string { return "payments" },
		&output,
	)
	var buf bytes.Buffer
	cmd.SetOut(&buf)
	cmd.SetErr(&buf)
	cmd.SetArgs([]string{"retry", "pipe-281", "--step", "Deploy", "--yes"})

	err := cmd.Execute()
	require.ErrorContains(t, err, "retry blocked")
	require.False(t, fc.retryCalled)
}

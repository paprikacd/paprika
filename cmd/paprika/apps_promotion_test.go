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

type fakePromotionClient struct {
	v1connect.PaprikaServiceClient
	promoResp     *paprikav1.GetApplicationPromotionResponse
	approveResp   *paprikav1.ApproveApplicationPromotionResponse
	retryResp     *paprikav1.RetryApplicationPromotionVerificationResponse
	approveCalled bool
	retryCalled   bool
	lastApprove   *paprikav1.ApproveApplicationPromotionRequest
	lastRetry     *paprikav1.RetryApplicationPromotionVerificationRequest
}

func (f *fakePromotionClient) GetApplicationPromotion(
	_ context.Context,
	_ *connect.Request[paprikav1.GetApplicationPromotionRequest],
) (*connect.Response[paprikav1.GetApplicationPromotionResponse], error) {
	return connect.NewResponse(f.promoResp), nil
}

func (f *fakePromotionClient) ApproveApplicationPromotion(
	_ context.Context,
	req *connect.Request[paprikav1.ApproveApplicationPromotionRequest],
) (*connect.Response[paprikav1.ApproveApplicationPromotionResponse], error) {
	f.approveCalled = true
	f.lastApprove = req.Msg
	return connect.NewResponse(f.approveResp), nil
}

func (f *fakePromotionClient) RetryApplicationPromotionVerification(
	_ context.Context,
	req *connect.Request[paprikav1.RetryApplicationPromotionVerificationRequest],
) (*connect.Response[paprikav1.RetryApplicationPromotionVerificationResponse], error) {
	f.retryCalled = true
	f.lastRetry = req.Msg
	return connect.NewResponse(f.retryResp), nil
}

func sampleCLIPromotion(canApprove, canRetry bool) *paprikav1.GetApplicationPromotionResponse {
	return &paprikav1.GetApplicationPromotionResponse{
		Namespace:               "payments",
		Name:                    "checkout",
		ApplicationUid:          "uid-app-prod",
		Generation:              5,
		Configured:              true,
		State:                   paprikav1.PromotionReviewState_PROMOTION_REVIEW_STATE_APPROVAL_REQUIRED,
		StateLabel:              "Approval required",
		RouteLabel:              "checkout-staging → production",
		TargetStage:             "production",
		TargetCluster:           "mel-prod",
		DesiredTargetConfigHash: "abcdef1234567890abcdef",
		AcceptedDeployment: &paprikav1.PromotionDeploymentSnapshot{
			ReleaseName: "rel-280",
			ReleaseUid:  "uid-rel-280",
			Revision:    "v2.8.0",
			ConfigHash:  "abcdef1234567890abcdef",
			Deployed:    true,
		},
		Candidate: &paprikav1.PromotionCandidateDetail{
			SourceReleaseName:      "rel-281",
			SourceReleaseUid:       "uid-rel-281",
			Revision:               "v2.8.1",
			Phase:                  "AwaitingApproval",
			VerificationConfigHash: "abcdef1234567890abcdef",
			AttemptsUsed:           0,
			AttemptsLimit:          32,
		},
		CanApprove:             canApprove,
		CanRetryVerification:   canRetry,
		ProductionStatusNotice: "production remains on v2.8.0 (rel-280).",
		GovernanceNotice:       "Candidate approval is separate from generic ApproveGate (#235).",
	}
}

func TestAppsPromotionCmd_ApprovePreviewAndBoundExecution(t *testing.T) {
	t.Parallel()
	fc := &fakePromotionClient{
		promoResp: sampleCLIPromotion(true, false),
		approveResp: &paprikav1.ApproveApplicationPromotionResponse{
			ApplicationNamespace: "payments",
			ApplicationName:      "checkout",
			SourceReleaseName:    "rel-281",
			SourceReleaseUid:     "uid-rel-281",
			TargetConfigHash:     "abcdef1234567890abcdef",
		},
	}
	output := outputTable
	cmd := promotionAppCmd(
		t.Context(),
		func() (v1connect.PaprikaServiceClient, error) { return fc, nil },
		func() string { return "payments" },
		&output,
	)

	var previewBuf bytes.Buffer
	cmd.SetOut(&previewBuf)
	cmd.SetArgs([]string{"approve", "checkout"})
	require.NoError(t, cmd.Execute())
	require.False(t, fc.approveCalled)
	require.Contains(t, previewBuf.String(), "production remains on v2.8.0")
	require.Contains(t, previewBuf.String(), "uid-rel-281")

	var execBuf bytes.Buffer
	cmd.SetOut(&execBuf)
	cmd.SetArgs([]string{"approve", "checkout", "--yes"})
	require.NoError(t, cmd.Execute())
	require.True(t, fc.approveCalled)
	require.Equal(t, "uid-app-prod", fc.lastApprove.ExpectedApplicationUid)
	require.Equal(t, "uid-rel-281", fc.lastApprove.ExpectedSourceReleaseUid)
	require.Equal(t, "abcdef1234567890abcdef", fc.lastApprove.ExpectedTargetConfigHash)
	require.Contains(t, execBuf.String(), "Approved candidate rel-281")
}

func TestAppsPromotionCmd_RetryVerificationBound(t *testing.T) {
	t.Parallel()
	fc := &fakePromotionClient{
		promoResp: sampleCLIPromotion(false, true),
		retryResp: &paprikav1.RetryApplicationPromotionVerificationResponse{
			SourceReleaseName:        "rel-281",
			SourceReleaseUid:         "uid-rel-281",
			VerificationAttemptToken: "11111111-2222-4333-8444-555555555555",
			AttemptsUsed:             1,
			AttemptsLimit:            32,
		},
	}
	output := outputTable
	cmd := promotionAppCmd(
		t.Context(),
		func() (v1connect.PaprikaServiceClient, error) { return fc, nil },
		func() string { return "payments" },
		&output,
	)
	var buf bytes.Buffer
	cmd.SetOut(&buf)
	cmd.SetArgs([]string{"retry-verification", "checkout", "--yes"})
	require.NoError(t, cmd.Execute())
	require.True(t, fc.retryCalled)
	require.Equal(t, "uid-rel-281", fc.lastRetry.ExpectedSourceReleaseUid)
	require.Contains(t, buf.String(), "1/32")
}

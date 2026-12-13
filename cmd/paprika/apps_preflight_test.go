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

type fakePreflightClient struct {
	v1connect.PaprikaServiceClient
	resp    *paprikav1.GetDeploymentPreflightResponse
	lastReq *paprikav1.GetDeploymentPreflightRequest
}

func (f *fakePreflightClient) GetDeploymentPreflight(
	_ context.Context,
	req *connect.Request[paprikav1.GetDeploymentPreflightRequest],
) (*connect.Response[paprikav1.GetDeploymentPreflightResponse], error) {
	f.lastReq = req.Msg
	return connect.NewResponse(f.resp), nil
}

func sampleCLIPreflightResponse() *paprikav1.GetDeploymentPreflightResponse {
	now := time.Date(2026, 11, 14, 10, 0, 0, 0, time.UTC)
	return &paprikav1.GetDeploymentPreflightResponse{
		State:            paprikav1.DataState_DATA_STATE_OK,
		Application:      &paprikav1.FleetObjectKey{Namespace: "production", Name: "checkout"},
		CandidateVersion: "v2.8.1",
		PlanId:           "pln-8f2a1c",
		ContentHash:      "abcdef1234567890abcdef",
		ConfigHash:       "1234567890abcdef123456",
		ObservedAtUnixMs: now.UnixMilli(),
		ExpiresAtUnixMs:  now.Add(15 * time.Minute).UnixMilli(),
		Target: &paprikav1.PreflightTargetIdentity{
			ClusterLabel:    "mel-prod",
			StageName:       "production",
			TargetNamespace: "production",
			ClusterMode:     "direct",
		},
		ApplyCapability: &paprikav1.PreflightCapability{
			Operation: "apply", State: paprikav1.PreflightCapabilityState_PREFLIGHT_CAPABILITY_STATE_SUPPORTED, Detail: "Direct API apply.",
		},
		ReadCapability: &paprikav1.PreflightCapability{
			Operation: "read", State: paprikav1.PreflightCapabilityState_PREFLIGHT_CAPABILITY_STATE_SUPPORTED, Detail: "Authorized live read.",
		},
		VerificationCapability: &paprikav1.PreflightCapability{
			Operation: "verification", State: paprikav1.PreflightCapabilityState_PREFLIGHT_CAPABILITY_STATE_SUPPORTED, Detail: "Smoke gate configured.",
		},
		HooksCapability: &paprikav1.PreflightCapability{
			Operation: "hooks", State: paprikav1.PreflightCapabilityState_PREFLIGHT_CAPABILITY_STATE_UNSUPPORTED, Detail: "PreSync Job/db-migrate unsupported on target.",
		},
		RolloutCapability: &paprikav1.PreflightCapability{
			Operation: "rollout", State: paprikav1.PreflightCapabilityState_PREFLIGHT_CAPABILITY_STATE_NOT_CHECKED, Detail: "Not simulated in preflight.",
		},
		AdmissionCapability: &paprikav1.PreflightCapability{
			Operation: "admission", State: paprikav1.PreflightCapabilityState_PREFLIGHT_CAPABILITY_STATE_SUPPORTED, Detail: "2 passed via dryRun=All.",
		},
		Resources: []*paprikav1.PreflightResourceEntry{
			{
				Kind:                 "Deployment",
				Name:                 "checkout-api",
				Namespace:            "production",
				Action:               paprikav1.PreflightOperationAction_PREFLIGHT_OPERATION_ACTION_UPDATE,
				Status:               paprikav1.PreflightResourceStatus_PREFLIGHT_RESOURCE_STATUS_ADMISSION_PASSED,
				AdmissionState:       paprikav1.PreflightCapabilityState_PREFLIGHT_CAPABILITY_STATE_SUPPORTED,
				ChangedFieldCount:    1,
				ActionableFieldCount: 1,
			},
			{
				Kind:           "Service",
				Name:           "checkout-legacy",
				Namespace:      "production",
				Action:         paprikav1.PreflightOperationAction_PREFLIGHT_OPERATION_ACTION_PROPOSED_PRUNE,
				Status:         paprikav1.PreflightResourceStatus_PREFLIGHT_RESOURCE_STATUS_REVIEW,
				AdmissionState: paprikav1.PreflightCapabilityState_PREFLIGHT_CAPABILITY_STATE_SUPPORTED,
			},
		},
		Hooks: []*paprikav1.PreflightHookEntry{
			{
				Phase:            "PreSync",
				Kind:             "Job",
				Name:             "db-migrate",
				CapabilityState:  paprikav1.PreflightCapabilityState_PREFLIGHT_CAPABILITY_STATE_UNSUPPORTED,
				CapabilityDetail: "Unsupported on target.",
			},
		},
		LocalPolicyFindings: []*paprikav1.PreflightPolicyFinding{
			{
				PolicyName: "require-team-label",
				Severity:   "critical",
				Action:     "enforce",
				Passed:     false,
				Message:    "missing team label",
			},
		},
		Blockers:           []string{"PreSync Job/db-migrate unsupported on target."},
		PointInTimeNotice:  "Preflight is point-in-time evidence only; no changes were applied.",
		RevalidationNotice: "Later execution revalidates live state.",
		NoChangesApplied:   true,
	}
}

func TestAppsPreflightCmd_TableAndJSONOutput(t *testing.T) {
	t.Parallel()

	fc := &fakePreflightClient{resp: sampleCLIPreflightResponse()}
	output := outputTable
	cmd := preflightAppCmd(
		t.Context(),
		func() (v1connect.PaprikaServiceClient, error) { return fc, nil },
		func() string { return "production" },
		&output,
	)
	var buf bytes.Buffer
	cmd.SetOut(&buf)
	cmd.SetArgs([]string{"checkout", "--stage", "production", "--release", "checkout-v2-8-1", "--include-admission=true"})
	require.NoError(t, cmd.Execute())

	require.Equal(t, "production", fc.lastReq.Namespace)
	require.Equal(t, "checkout", fc.lastReq.Name)
	require.Equal(t, "production", fc.lastReq.Stage)
	require.Equal(t, "checkout-v2-8-1", fc.lastReq.ReleaseName)
	require.True(t, fc.lastReq.IncludeAdmission)

	out := buf.String()
	require.Contains(t, out, "No changes applied")
	require.Contains(t, out, "pln-8f2a1c")
	require.Contains(t, out, "mel-prod / production")
	require.Contains(t, out, "Proposed prune")
	require.Contains(t, out, "db-migrate")
	require.Contains(t, out, "require-team-label")
	require.Contains(t, out, "Blockers (1)")

	// Verify JSON mode emits protojson camelCase keys cleanly.
	output = outputJSON
	buf.Reset()
	require.NoError(t, cmd.Execute())
	var decoded map[string]any
	require.NoError(t, json.Unmarshal(buf.Bytes(), &decoded))
	require.Equal(t, "pln-8f2a1c", decoded["planId"])
	require.Equal(t, true, decoded["noChangesApplied"])
}

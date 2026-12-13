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

type fakeRunbookClient struct {
	v1connect.PaprikaServiceClient
	detail   *paprikav1.RunbookChecklistDetail
	lastSave *paprikav1.SaveRunbookChecklistRequest
}

func (f *fakeRunbookClient) GetRunbookChecklist(
	_ context.Context,
	_ *connect.Request[paprikav1.GetRunbookChecklistRequest],
) (*connect.Response[paprikav1.GetRunbookChecklistResponse], error) {
	return connect.NewResponse(&paprikav1.GetRunbookChecklistResponse{Checklist: f.detail}), nil
}

func (f *fakeRunbookClient) SaveRunbookChecklist(
	_ context.Context,
	req *connect.Request[paprikav1.SaveRunbookChecklistRequest],
) (*connect.Response[paprikav1.SaveRunbookChecklistResponse], error) {
	f.lastSave = req.Msg
	return connect.NewResponse(&paprikav1.SaveRunbookChecklistResponse{Checklist: f.detail}), nil
}

func (f *fakeRunbookClient) RunChecklistDiagnosticRead(
	_ context.Context,
	_ *connect.Request[paprikav1.RunChecklistDiagnosticReadRequest],
) (*connect.Response[paprikav1.RunChecklistDiagnosticReadResponse], error) {
	return connect.NewResponse(&paprikav1.RunChecklistDiagnosticReadResponse{
		ObservedRevision: "f7b4d6a",
		Summary:          "1 finding captured",
		CandidateEvidence: []*paprikav1.RunbookStepEvidence{
			{Source: "k8s-events", Summary: "Readiness probe failed"},
		},
	}), nil
}

func TestRunbookAppCmd_GetAttachAttestDiagnose(t *testing.T) {
	t.Parallel()

	ts := time.Date(2026, 11, 11, 9, 42, 0, 0, time.UTC).UnixMilli()
	fake := &fakeRunbookClient{
		detail: &paprikav1.RunbookChecklistDetail{
			Namespace:         "production",
			Application:       "checkout",
			Project:           "payments",
			ChecklistId:       "chk-f19u",
			Title:             "Runbook evidence checklist",
			DefinitionVersion: 1,
			Revision:          2,
			LiveRevision:      "f7b4d6a",
			Counts:            &paprikav1.RunbookChecklistCounts{Verified: 1, InProgress: 1, Blocked: 1},
			Steps: []*paprikav1.RunbookChecklistStep{
				{
					StepId: "step-01", Order: 1, Title: "Confirm impact",
					VerificationState:      paprikav1.RunbookStepVerificationState_RUNBOOK_STEP_VERIFICATION_STATE_VERIFIED,
					VerificationTimeUnixMs: ts,
					AttestationState:       paprikav1.RunbookStepAttestationState_RUNBOOK_STEP_ATTESTATION_STATE_NOT_ATTESTED,
				},
				{
					StepId: "step-03", Order: 3, Title: "Compare cohorts",
					VerificationState: paprikav1.RunbookStepVerificationState_RUNBOOK_STEP_VERIFICATION_STATE_IN_PROGRESS,
					AttestationState:  paprikav1.RunbookStepAttestationState_RUNBOOK_STEP_ATTESTATION_STATE_NOT_ATTESTED,
				},
			},
		},
	}

	outFmt := outputTable
	cmd := runbookAppCmd(context.Background(),
		func() (v1connect.PaprikaServiceClient, error) { return fake, nil },
		func() string { return "production" },
		&outFmt,
	)

	var getBuf bytes.Buffer
	cmd.SetOut(&getBuf)
	cmd.SetArgs([]string{"get", "checkout", "chk-f19u"})
	require.NoError(t, cmd.Execute())
	require.Contains(t, getBuf.String(), "Verified at 09:42 UTC")
	require.Contains(t, getBuf.String(), "Not attested")

	var attachBuf bytes.Buffer
	cmd.SetOut(&attachBuf)
	cmd.SetArgs([]string{"attach", "checkout", "chk-f19u", "--step-id", "step-03", "--source", "svc-checkout", "--summary", "6.2% cohort error"})
	require.NoError(t, cmd.Execute())
	require.NotNil(t, fake.lastSave)
	require.Len(t, fake.lastSave.Steps[1].Evidence, 1)

	var diagBuf bytes.Buffer
	cmd.SetOut(&diagBuf)
	cmd.SetArgs([]string{"diagnose", "checkout", "chk-f19u", "--step-id", "step-03"})
	require.NoError(t, cmd.Execute())
	require.Contains(t, diagBuf.String(), "Readiness probe failed")
}

package apiserver

import (
	"context"
	"testing"
	"time"

	"connectrpc.com/connect"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/proto"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	ctrlfake "sigs.k8s.io/controller-runtime/pkg/client/fake"

	pipelinesv1alpha1 "github.com/benebsworth/paprika/api/pipelines/v1alpha1"
	"github.com/benebsworth/paprika/internal/api/auth"
	paprikav1 "github.com/benebsworth/paprika/internal/api/paprika/v1"
)

func TestRunbookChecklist_SaveStaleProofApprovalBoundaryAndDiagnosticRead(t *testing.T) {
	t.Parallel()

	scheme := runtime.NewScheme()
	require.NoError(t, corev1.AddToScheme(scheme))
	require.NoError(t, pipelinesv1alpha1.AddToScheme(scheme))

	app := &pipelinesv1alpha1.Application{
		ObjectMeta: metav1.ObjectMeta{Namespace: "production", Name: "checkout"},
		Spec: pipelinesv1alpha1.ApplicationSpec{
			Project: "payments",
			Source:  pipelinesv1alpha1.ApplicationSource{Type: "git", Revision: "f7b4d6a"},
			Stages:  []pipelinesv1alpha1.ApplicationPromotionStage{{Name: "prod", Ring: 1}},
		},
		Status: pipelinesv1alpha1.ApplicationStatus{
			Phase:          pipelinesv1alpha1.ApplicationDegraded,
			SourceRevision: "f7b4d6a",
		},
	}
	cl := ctrlfake.NewClientBuilder().WithScheme(scheme).WithObjects(app).Build()
	srv := NewPaprikaServer(cl, nil, WithAuthorizer(preflightTestAuthorizer{allowRead: true, allowWrite: true}))
	now := time.Date(2026, 11, 11, 9, 45, 0, 0, time.UTC)
	srv.Clock = fixedPreflightClock{now: now}

	ctx := auth.WithPrincipal(context.Background(), &auth.Principal{Subject: "oncall@acme.io"})

	// 1. Create a 5-step canonical checklist matching F19 fixture.
	steps := []*paprikav1.RunbookChecklistStep{
		{
			StepId: "step-01", Order: 1, Title: "Confirm impact",
			VerificationState:      paprikav1.RunbookStepVerificationState_RUNBOOK_STEP_VERIFICATION_STATE_VERIFIED,
			VerificationTimeUnixMs: now.Add(-3 * time.Minute).UnixMilli(),
			AttestationState:       paprikav1.RunbookStepAttestationState_RUNBOOK_STEP_ATTESTATION_STATE_NOT_ATTESTED,
		},
		{
			StepId: "step-02", Order: 2, Title: "Identify release",
			VerificationState:      paprikav1.RunbookStepVerificationState_RUNBOOK_STEP_VERIFICATION_STATE_VERIFIED,
			VerificationTimeUnixMs: now.Add(-2 * time.Minute).UnixMilli(),
			AttestationState:       paprikav1.RunbookStepAttestationState_RUNBOOK_STEP_ATTESTATION_STATE_NOT_ATTESTED,
		},
		{
			StepId: "step-03", Order: 3, Title: "Compare cohorts",
			VerificationState: paprikav1.RunbookStepVerificationState_RUNBOOK_STEP_VERIFICATION_STATE_IN_PROGRESS,
			AttestationState:  paprikav1.RunbookStepAttestationState_RUNBOOK_STEP_ATTESTATION_STATE_NOT_ATTESTED,
			Evidence: []*paprikav1.RunbookStepEvidence{{
				Source:           "svc-checkout",
				Window:           "current",
				Revision:         "f7b4d6a",
				CapturedAtUnixMs: now.Add(-1 * time.Minute).UnixMilli(),
				Summary:          "Elevated candidate error rate",
				CohortMetrics: []*paprikav1.RunbookCohortMetric{
					{Label: "Baseline", Failures: 400, Requests: 100000, ErrorPercent: 0.4},
					{Label: "Candidate", Failures: 6200, Requests: 100000, ErrorPercent: 6.2},
				},
			}},
		},
		{
			StepId: "step-04", Order: 4, Title: "Evaluate rollback",
			RequiresApproval:  true,
			ApprovalResolved:  false,
			VerificationState: paprikav1.RunbookStepVerificationState_RUNBOOK_STEP_VERIFICATION_STATE_BLOCKED,
			BlockedReason:     "Owner approval required",
			AttestationState:  paprikav1.RunbookStepAttestationState_RUNBOOK_STEP_ATTESTATION_STATE_NOT_ATTESTED,
		},
		{
			StepId: "step-05", Order: 5, Title: "Verify recovery",
			VerificationState: paprikav1.RunbookStepVerificationState_RUNBOOK_STEP_VERIFICATION_STATE_PENDING,
			AttestationState:  paprikav1.RunbookStepAttestationState_RUNBOOK_STEP_ATTESTATION_STATE_NOT_ATTESTED,
		},
	}

	save1, err := srv.SaveRunbookChecklist(ctx, connect.NewRequest(&paprikav1.SaveRunbookChecklistRequest{
		Namespace:        "production",
		Application:      "checkout",
		Project:          "payments",
		ChecklistId:      "chk-f19u",
		Title:            "Runbook evidence checklist",
		Steps:            steps,
		ExpectedRevision: 0,
	}))
	require.NoError(t, err)
	require.Equal(t, uint32(1), save1.Msg.Checklist.Revision)
	require.Equal(t, uint32(1), save1.Msg.Checklist.DefinitionVersion)
	require.Equal(t, int32(2), save1.Msg.Checklist.Counts.Verified)
	require.Equal(t, int32(1), save1.Msg.Checklist.Counts.InProgress)
	require.Equal(t, int32(1), save1.Msg.Checklist.Counts.Blocked)
	require.Equal(t, int32(1), save1.Msg.Checklist.Counts.Pending)
	require.Equal(t, int32(0), save1.Msg.Checklist.Counts.Attested)

	// 2. Attempting to bypass owner approval on step-04 is rejected with FailedPrecondition.
	bypassSteps := append([]*paprikav1.RunbookChecklistStep(nil), steps...)
	step4Copy, ok := proto.Clone(steps[3]).(*paprikav1.RunbookChecklistStep)
	require.True(t, ok)
	step4Copy.VerificationState = paprikav1.RunbookStepVerificationState_RUNBOOK_STEP_VERIFICATION_STATE_VERIFIED
	bypassSteps[3] = step4Copy
	_, err = srv.SaveRunbookChecklist(ctx, connect.NewRequest(&paprikav1.SaveRunbookChecklistRequest{
		Namespace:        "production",
		Application:      "checkout",
		Project:          "payments",
		ChecklistId:      "chk-f19u",
		Title:            "Runbook evidence checklist",
		Steps:            bypassSteps,
		ExpectedRevision: 1,
	}))
	require.Equal(t, connect.CodeFailedPrecondition, connect.CodeOf(err))

	// 3. Updating operator attestation records actor & timestamp without bumping DefinitionVersion.
	attestedSteps := append([]*paprikav1.RunbookChecklistStep(nil), steps...)
	step1Attest, ok := proto.Clone(steps[0]).(*paprikav1.RunbookChecklistStep)
	require.True(t, ok)
	step1Attest.AttestationState = paprikav1.RunbookStepAttestationState_RUNBOOK_STEP_ATTESTATION_STATE_ATTESTED
	step1Attest.AttestationNote = "Verified impact metrics in dashboard"
	attestedSteps[0] = step1Attest
	save2, err := srv.SaveRunbookChecklist(ctx, connect.NewRequest(&paprikav1.SaveRunbookChecklistRequest{
		Namespace:        "production",
		Application:      "checkout",
		Project:          "payments",
		ChecklistId:      "chk-f19u",
		Title:            "Runbook evidence checklist",
		Steps:            attestedSteps,
		ExpectedRevision: 1,
	}))
	require.NoError(t, err)
	require.Equal(t, uint32(2), save2.Msg.Checklist.Revision)
	require.False(t, save2.Msg.DefinitionVersionBumped)
	require.Equal(t, int32(1), save2.Msg.Checklist.Counts.Attested)
	require.Equal(t, "oncall@acme.io", save2.Msg.Checklist.Steps[0].AttestedBy)

	// 4. Advancing the live Application revision marks attached proof stale WITHOUT rewriting Revision!
	var liveApp pipelinesv1alpha1.Application
	require.NoError(t, cl.Get(ctx, client.ObjectKey{Namespace: "production", Name: "checkout"}, &liveApp))
	liveApp.Status.SourceRevision = "c91e20a"
	require.NoError(t, cl.Update(ctx, &liveApp))

	got, err := srv.GetRunbookChecklist(ctx, connect.NewRequest(&paprikav1.GetRunbookChecklistRequest{
		Namespace: "production", Application: "checkout", ChecklistId: "chk-f19u", Project: "payments",
	}))
	require.NoError(t, err)
	require.Equal(t, int32(1), got.Msg.Checklist.Counts.StaleEvidence)
	require.True(t, got.Msg.Checklist.Steps[2].Evidence[0].Stale)
	require.Equal(t, "f7b4d6a", got.Msg.Checklist.Steps[2].Evidence[0].Revision)

	// 5. ListRunbookChecklists lists the saved checklist.
	listed, err := srv.ListRunbookChecklists(ctx, connect.NewRequest(&paprikav1.ListRunbookChecklistsRequest{
		Namespace: "production", Application: "checkout", Project: "payments",
	}))
	require.NoError(t, err)
	require.Len(t, listed.Msg.Checklists, 1)

	// 6. Explicit bounded diagnostic read reuses Investigate without mutating stored checklist.
	diag, err := srv.RunChecklistDiagnosticRead(ctx, connect.NewRequest(&paprikav1.RunChecklistDiagnosticReadRequest{
		Namespace:   "production",
		Application: "checkout",
		ChecklistId: "chk-f19u",
		StepId:      "step-03",
	}))
	require.NoError(t, err)
	require.Equal(t, "c91e20a", diag.Msg.ObservedRevision)
	require.Contains(t, diag.Msg.ScopeNotice, "Evidence-linked runbook checklist")
}

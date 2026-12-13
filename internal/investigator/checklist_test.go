package investigator

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	pipelinesv1alpha1 "github.com/benebsworth/paprika/api/pipelines/v1alpha1"
)

func TestEvaluateRunbookChecklist_CanonicalFixtureStalenessAndApprovalBoundary(t *testing.T) {
	t.Parallel()

	base := time.Date(2026, 11, 11, 9, 45, 0, 0, time.UTC)
	app := &pipelinesv1alpha1.Application{
		ObjectMeta: metav1.ObjectMeta{Namespace: "production", Name: "checkout"},
		Spec: pipelinesv1alpha1.ApplicationSpec{
			Project: "payments",
			Source:  pipelinesv1alpha1.ApplicationSource{Type: "git", Revision: "f7b4d6a"},
		},
		Status: pipelinesv1alpha1.ApplicationStatus{
			SourceRevision: "f7b4d6a",
		},
	}

	rec := RunbookChecklistRecord{
		Namespace:         "production",
		Application:       "checkout",
		Project:           "payments",
		ChecklistID:       "chk-f19u",
		Title:             "Runbook evidence checklist",
		DefinitionVersion: 1,
		Revision:          2,
		Steps: []ChecklistStep{
			{
				StepID: "step-01", Order: 1, Title: "Confirm impact",
				VerificationState: StepVerificationVerified, VerificationTime: base.Add(-3 * time.Minute),
				AttestationState: StepAttestationNotAttested, ActionState: StepActionNone,
			},
			{
				StepID: "step-02", Order: 2, Title: "Identify release",
				VerificationState: StepVerificationVerified, VerificationTime: base.Add(-2 * time.Minute),
				AttestationState: StepAttestationNotAttested, ActionState: StepActionNone,
			},
			{
				StepID: "step-03", Order: 3, Title: "Compare cohorts",
				VerificationState: StepVerificationInProgress,
				AttestationState:  StepAttestationNotAttested,
				ActionState:       StepActionNone,
				Evidence: []AttachedStepEvidence{{
					EvidenceID: "ev-cohort-1",
					Source:     "svc-checkout",
					Window:     "current",
					Revision:   "f7b4d6a",
					CapturedAt: base.Add(-1 * time.Minute),
					AttachedBy: "sre@acme.io",
					AttachedAt: base.Add(-1 * time.Minute),
					Summary:    "Canary cohort error rate elevated to 6.2% vs 0.4% baseline",
					CohortMetrics: []CohortEvidenceMetric{
						{Label: "Baseline", Failures: 400, Requests: 100000, ErrorPercent: 0.4},
						{Label: "Candidate", Failures: 6200, Requests: 100000, ErrorPercent: 6.2},
					},
				}},
			},
			{
				StepID: "step-04", Order: 4, Title: "Evaluate rollback",
				RequiresApproval:  true,
				ApprovalResolved:  false,
				VerificationState: StepVerificationBlocked,
				BlockedReason:     "Owner approval required",
				AttestationState:  StepAttestationNotAttested,
				ActionState:       StepActionLinkedWorkflow,
				ActionResourceURL: "/dashboard/application/?namespace=production&name=checkout&tab=releases",
			},
			{
				StepID: "step-05", Order: 5, Title: "Verify recovery",
				VerificationState: StepVerificationPending,
				AttestationState:  StepAttestationNotAttested,
				ActionState:       StepActionNone,
			},
		},
	}

	// 1. Live evaluation matches exact counts (2 verified, 1 in progress, 1 blocked, 1 pending; 0 attested).
	evalFresh := EvaluateRunbookChecklist(&rec, app, base, DefaultEvidenceStalenessAge)
	require.Equal(t, int32(2), evalFresh.Counts.Verified)
	require.Equal(t, int32(1), evalFresh.Counts.InProgress)
	require.Equal(t, int32(1), evalFresh.Counts.Blocked)
	require.Equal(t, int32(1), evalFresh.Counts.Pending)
	require.Equal(t, int32(0), evalFresh.Counts.Attested)
	require.Equal(t, int32(0), evalFresh.Counts.StaleEvidence)
	require.True(t, evalFresh.Steps[3].VerificationBlocked)
	require.False(t, evalFresh.Steps[2].HasStaleEvidence)

	// 2. When live Application advances revision, recorded proof becomes stale WITHOUT silently rewriting Revision!
	advancedApp := app.DeepCopy()
	advancedApp.Status.SourceRevision = "c91e20a"
	evalStale := EvaluateRunbookChecklist(&rec, advancedApp, base.Add(2*time.Minute), DefaultEvidenceStalenessAge)
	require.Equal(t, int32(1), evalStale.Counts.StaleEvidence)
	require.True(t, evalStale.Steps[2].HasStaleEvidence)
	require.Equal(t, "f7b4d6a", evalStale.Steps[2].EvaluatedEvidence[0].Attached.Revision)
	require.Contains(t, evalStale.Steps[2].EvaluatedEvidence[0].StaleReason, "without silent refresh")

	// 3. Approval bypass attempt is rejected.
	bypass := rec.Steps[3]
	bypass.VerificationState = StepVerificationVerified
	require.ErrorContains(t, ValidateChecklistStepMutation(&bypass), "approval bypass")

	// 4. Seeding from a Finding turns playbook strings into versioned steps with separate attestation state.
	seeded := SeedChecklistFromFinding(app, &Finding{
		ID:       "crashloop-backoff",
		Severity: SeverityCritical,
		Title:    "Pod crashlooping",
		Evidence: []Evidence{{Source: "k8s-events", Summary: "Back-off restarting failed container"}},
		Playbook: []string{"Inspect container crash logs", "Evaluate rollback if caused by recent release"},
	}, "sre@acme.io", base)
	require.Equal(t, uint32(1), seeded.DefinitionVersion)
	require.Len(t, seeded.Steps, 2)
	require.Len(t, seeded.Steps[0].Evidence, 1)
	require.Equal(t, StepAttestationNotAttested, seeded.Steps[0].AttestationState)
	require.True(t, seeded.Steps[1].RequiresApproval)
	require.Equal(t, StepVerificationBlocked, seeded.Steps[1].VerificationState)
}

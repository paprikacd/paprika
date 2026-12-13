package apiserver

import (
	"context"
	"testing"
	"time"

	"connectrpc.com/connect"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	paprikav1 "github.com/benebsworth/paprika/internal/api/paprika/v1"
	"github.com/benebsworth/paprika/internal/clock"
	"github.com/benebsworth/paprika/internal/journal"
	"github.com/benebsworth/paprika/internal/workflows"
)

func newTestWorkflowRunServer(t *testing.T) (*PaprikaServer, *journal.Store) {
	t.Helper()
	now := time.Date(2026, 12, 13, 14, 0, 0, 0, time.UTC)
	scheme := runtime.NewScheme()
	require.NoError(t, corev1.AddToScheme(scheme))
	k8sClient := fake.NewClientBuilder().WithScheme(scheme).Build()
	jStore, err := journal.Open(journal.StoreOptions{Now: func() time.Time { return now }})
	require.NoError(t, err)
	srv := NewPaprikaServer(k8sClient, nil, WithClock(clock.NewFake(now)), WithExecutionJournal(jStore))
	return srv, jStore
}

func TestWorkflowRunsAPIDeduplicationPauseCancelAndJournalProjection(t *testing.T) {
	ctx := context.Background()
	srv, jStore := newTestWorkflowRunServer(t)

	// Empty list stays honestly empty (no demo data in production).
	emptyList, err := srv.ListWorkflowRuns(ctx, connect.NewRequest(&paprikav1.ListWorkflowRunsRequest{Namespace: "commerce"}))
	require.NoError(t, err)
	assert.Empty(t, emptyList.Msg.GetRuns())

	createReq := &paprikav1.CreateWorkflowRunRequest{
		Namespace:   "commerce",
		Project:     "payments",
		Application: "checkout-api",
		ScopeLabel:  "checkout-api · Production / omega",
		PinnedWorkflow: &paprikav1.PinnedWorkflowVersionProto{
			WorkflowId: "canary-recovery", Version: 7, Digest: "sha256:wf7", Title: "Canary recovery",
		},
		PinnedActions: []*paprikav1.PinnedActionRefProto{{
			ActionId: "kubernetes.patch-env", Version: 2, Digest: "sha256:act2", ImplementationIdentity: "native://patch-env@1.2.0",
		}},
		TriggerPolicy: &paprikav1.WorkflowTriggerPolicyProto{
			IncidentCoalescing: "coalesce_open", ResourceConcurrency: "forbid_overlap", ResourceLockKey: "Deployment/commerce/checkout-api-canary",
		},
		Trigger: &paprikav1.WorkflowTriggerDeliveryProto{
			SourceEventId: "evt-100", TriggerId: "canary-alert", IncidentId: "INC-284", ResourceKey: "Deployment/commerce/checkout-api-canary",
		},
		Steps: []*paprikav1.WorkflowStepDefProto{
			{Name: "collect_metrics", Kind: "action", ActionId: "paprika.rollout-verify"},
			{Name: "apply_patch", Kind: "action", ActionId: "kubernetes.patch-env", DependsOn: []string{"collect_metrics"}, HasExternalSide: true},
		},
	}

	created, err := srv.CreateWorkflowRun(ctx, connect.NewRequest(createReq))
	require.NoError(t, err)
	assert.False(t, created.Msg.GetDeduplicated())
	runID := created.Msg.GetRun().GetRunId()
	require.NotEmpty(t, runID)

	// Duplicate trigger delivery deduplicates strictly.
	dup, err := srv.CreateWorkflowRun(ctx, connect.NewRequest(createReq))
	require.NoError(t, err)
	assert.True(t, dup.Msg.GetDeduplicated())
	assert.Equal(t, runID, dup.Msg.GetRun().GetRunId())

	// Pause and resume scheduling.
	held, err := srv.HoldWorkflowRun(ctx, connect.NewRequest(&paprikav1.HoldWorkflowRunRequest{
		Namespace: "commerce", RunId: runID, Reason: "Maintenance window",
	}))
	require.NoError(t, err)
	assert.True(t, held.Msg.GetRun().GetPaused())
	assert.Empty(t, held.Msg.GetRun().GetReplayPlan().GetNextSchedulableSteps())

	resumed, err := srv.ResumeWorkflowRun(ctx, connect.NewRequest(&paprikav1.ResumeWorkflowRunRequest{
		Namespace: "commerce", RunId: runID,
	}))
	require.NoError(t, err)
	assert.False(t, resumed.Msg.GetRun().GetPaused())
	assert.Equal(t, []string{"collect_metrics"}, resumed.Msg.GetRun().GetReplayPlan().GetNextSchedulableSteps())

	// Cancel run and verify rollback/compensation separation + #246 journal projection.
	cancelled, err := srv.CancelWorkflowRun(ctx, connect.NewRequest(&paprikav1.CancelWorkflowRunRequest{
		Namespace: "commerce", RunId: runID, Reason: "Operator abort",
	}))
	require.NoError(t, err)
	assert.Equal(t, "cancelled", cancelled.Msg.GetRun().GetPhase())
	require.NotNil(t, cancelled.Msg.GetRun().GetCancellation())
	assert.Equal(t, "not_started", cancelled.Msg.GetRun().GetCancellation().GetRollbackCompensation())

	qr := jStore.Query(&journal.QueryOptions{Namespace: "commerce", Application: "checkout-api", Categories: []journal.EventCategory{journal.CategoryWorkflowRun}})
	assert.GreaterOrEqual(t, len(qr.Events), 4)
}

func TestWorkflowRunsAPIWaitResumeSingleUseAndFencing(t *testing.T) {
	ctx := context.Background()
	srv, _ := newTestWorkflowRunServer(t)

	// Seed a durable run with an active human-review wait persisted as a ConfigMap.
	sample := workflows.BuiltinSampleWorkflowRun("commerce", "payments")
	require.NotNil(t, sample)
	require.NoError(t, srv.persistWorkflowRunConfigMap(ctx, sample, nil))
	require.Len(t, sample.Waits, 1)
	wait := sample.Waits[0]

	// Stale fence epoch is rejected.
	_, err := srv.ResumeWorkflowWait(ctx, connect.NewRequest(&paprikav1.ResumeWorkflowWaitRequest{
		Namespace:          "commerce",
		RunId:              sample.RunID,
		WaitId:             wait.WaitID,
		ResumeToken:        wait.ResumeToken,
		ExpectedFenceEpoch: 99,
		ResolutionJson:     `{"approved":true}`,
	}))
	require.Error(t, err)
	assert.Equal(t, connect.CodeFailedPrecondition, connect.CodeOf(err))

	// Valid fence epoch + single-use token consumes the wait cleanly.
	resumed, err := srv.ResumeWorkflowWait(ctx, connect.NewRequest(&paprikav1.ResumeWorkflowWaitRequest{
		Namespace:          "commerce",
		RunId:              sample.RunID,
		WaitId:             wait.WaitID,
		ResumeToken:        wait.ResumeToken,
		ExpectedFenceEpoch: sample.Lease.FenceEpoch,
		ResolutionJson:     `{"approved":true}`,
		DecisionReceiptRef: "rcpt-canary-42",
	}))
	require.NoError(t, err)
	assert.Equal(t, "running", resumed.Msg.GetRun().GetPhase())
	assert.Equal(t, []string{"apply_configuration"}, resumed.Msg.GetRun().GetReplayPlan().GetNextSchedulableSteps())

	// Second consumption of same token fails deterministically.
	_, err = srv.ResumeWorkflowWait(ctx, connect.NewRequest(&paprikav1.ResumeWorkflowWaitRequest{
		Namespace:          "commerce",
		RunId:              sample.RunID,
		WaitId:             wait.WaitID,
		ResumeToken:        wait.ResumeToken,
		ExpectedFenceEpoch: sample.Lease.FenceEpoch,
	}))
	require.Error(t, err)
	assert.Equal(t, connect.CodeFailedPrecondition, connect.CodeOf(err))
}

package apiserver

import (
	"context"
	"testing"
	"time"

	"connectrpc.com/connect"
	"github.com/stretchr/testify/require"
	batchv1 "k8s.io/api/batch/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"
	ctrlfake "sigs.k8s.io/controller-runtime/pkg/client/fake"

	pipelinesv1alpha1 "github.com/benebsworth/paprika/api/pipelines/v1alpha1"
	rolloutsv1alpha1 "github.com/benebsworth/paprika/api/rollouts/v1alpha1"
	"github.com/benebsworth/paprika/internal/api/auth"
	paprikav1 "github.com/benebsworth/paprika/internal/api/paprika/v1"
	"github.com/benebsworth/paprika/internal/journal"
)

func newJournalTestServer(t *testing.T, store *journal.Store, objs ...client.Object) *PaprikaServer {
	t.Helper()
	scheme := runtime.NewScheme()
	require.NoError(t, pipelinesv1alpha1.AddToScheme(scheme))
	require.NoError(t, rolloutsv1alpha1.AddToScheme(scheme))
	require.NoError(t, batchv1.AddToScheme(scheme))

	cl := ctrlfake.NewClientBuilder().WithScheme(scheme).WithObjects(objs...).Build()
	opts := []ServerOption{
		WithAuthorizer(preflightTestAuthorizer{allowRead: true, allowWrite: true}),
	}
	if store != nil {
		opts = append(opts, WithExecutionJournal(store))
	}
	srv := NewPaprikaServer(cl, nil, opts...)
	srv.Clock = fixedPreflightClock{now: time.Date(2026, 11, 11, 15, 25, 0, 0, time.UTC)}
	return srv
}

func TestGetDeploymentExecutionJournal_NotConfiguredAndLiveRetentionAndFeeds(t *testing.T) {
	t.Parallel()

	ctx := auth.WithPrincipal(context.Background(), &auth.Principal{Subject: "sre@acme.io"})

	// 1. Without a configured journal store, all three feeds + journal honestly report NOT_CONFIGURED.
	unconfiguredSrv := newJournalTestServer(t, nil)
	ncResp, err := unconfiguredSrv.GetDeploymentExecutionJournal(ctx, connect.NewRequest(&paprikav1.GetDeploymentExecutionJournalRequest{
		Namespace: "production",
		Name:      "checkout",
	}))
	require.NoError(t, err)
	require.Equal(t, paprikav1.DataState_DATA_STATE_NOT_CONFIGURED, ncResp.Msg.State)
	require.Contains(t, ncResp.Msg.ChronologyNotice, "read-only")

	// 2. With a durable journal store, record causal chain + expired Job + retained Release + source + pipeline run.
	base := time.Date(2026, 11, 11, 14, 0, 0, 0, time.UTC)
	store, err := journal.Open(journal.StoreOptions{
		Dir:            t.TempDir(),
		RetentionLimit: 100,
		Now:            func() time.Time { return base.Add(85 * time.Minute) },
	})
	require.NoError(t, err)

	_, err = store.Record(&journal.EventRecord{
		EventID:         "evt-01",
		Namespace:       "production",
		Project:         "payments",
		Application:     "checkout",
		ReleaseName:     "rel-281",
		ConfigID:        "cfg-042",
		ClusterLabel:    "mel-prod",
		TargetNamespace: "production",
		Category:        journal.CategorySource,
		Operation:       "Source",
		Title:           "Source observed",
		Status:          journal.StatusPassed,
		OccurredAt:      base.Add(2 * time.Minute),
		SourceEvent: &journal.SourceEventFacts{
			Kind:          "git_push",
			RepositoryURL: "https://github.com/example/checkout",
			Reference:     "refs/heads/main",
			Provider:      "github",
			Outcome:       "accepted",
			CommitSHA:     "f7b4d6a",
			TriggeredApps: []string{"production/checkout"},
		},
	})
	require.NoError(t, err)

	_, err = store.Record(&journal.EventRecord{
		EventID:         "evt-02",
		Namespace:       "production",
		Project:         "payments",
		Application:     "checkout",
		ReleaseName:     "rel-281",
		AttemptID:       "attempt-02",
		ConfigID:        "cfg-042",
		ClusterLabel:    "mel-prod",
		TargetNamespace: "production",
		Category:        journal.CategoryVerification,
		Operation:       "Verification",
		Title:           "Verification attempt 02 failed",
		Status:          journal.StatusFailed,
		OccurredAt:      base.Add(7 * time.Minute),
		CausalParentID:  "evt-01",
		ResourceRef: &journal.ExecutionResourceRef{
			Kind:      "Job",
			Namespace: "production",
			Name:      "checkout-verify-02",
			UID:       "uid-deleted-job",
		},
	})
	require.NoError(t, err)

	_, err = store.Record(&journal.EventRecord{
		EventID:         "evt-03",
		Namespace:       "production",
		Project:         "payments",
		Application:     "checkout",
		ReleaseName:     "rel-281",
		ConfigID:        "cfg-042",
		ManifestRef:     "mf-prod",
		ClusterLabel:    "mel-prod",
		TargetNamespace: "production",
		Category:        journal.CategoryApply,
		Operation:       "Apply",
		Title:           "Apply completed",
		Status:          journal.StatusPassed,
		ResultSummary:   "Resources applied",
		OccurredAt:      base.Add(76 * time.Minute),
		CausalParentID:  "evt-02",
		Components: []journal.ComponentDigestRef{
			{Name: "checkout-api", Digest: "sha256:8ac491bf"},
			{Name: "checkout-worker", Digest: "sha256:0ed2b462"},
		},
		ResourceRef: &journal.ExecutionResourceRef{
			Kind:      "Release",
			Namespace: "production",
			Name:      "rel-281",
			UID:       "uid-rel-281",
		},
		LinkedReceipt: &journal.LinkedDecisionReceiptRef{
			RolloutNamespace: "production",
			RolloutName:      "checkout-api",
			ReceiptID:        "rcpt-0-a1b2c3d4",
		},
	})
	require.NoError(t, err)

	_, err = store.Record(&journal.EventRecord{
		EventID:     "evt-04",
		Namespace:   "production",
		Project:     "payments",
		Application: "checkout",
		ReleaseName: "rel-281",
		Category:    journal.CategoryPipelineRun,
		Operation:   "Pipeline",
		Title:       "Verification pipeline finished",
		Status:      journal.StatusPassed,
		OccurredAt:  base.Add(78 * time.Minute),
		PipelineRun: &journal.PipelineRunFacts{
			PipelineNamespace: "production",
			PipelineName:      "checkout-verify",
			RunName:           "checkout-verify-run-03",
			RunNumber:         3,
			Outcome:           "succeeded",
			StepsTotal:        2,
			StepsSucceeded:    2,
		},
	})
	require.NoError(t, err)

	require.NoError(t, store.RecordGap(&journal.RecorderGap{
		GapID:   "gap-restart-1",
		StartAt: base.Add(10 * time.Minute),
		EndAt:   base.Add(12 * time.Minute),
		Reason:  "recorder_restart",
		Detail:  "Control plane restarted; events in this window were not captured.",
	}))

	liveApp := &pipelinesv1alpha1.Application{
		ObjectMeta: metav1.ObjectMeta{Name: "checkout", Namespace: "production"},
		Spec:       pipelinesv1alpha1.ApplicationSpec{Project: "payments"},
		Status:     pipelinesv1alpha1.ApplicationStatus{ReleaseRef: "rel-281"},
	}
	liveRel := &pipelinesv1alpha1.Release{
		ObjectMeta: metav1.ObjectMeta{Name: "rel-281", Namespace: "production", UID: types.UID("uid-rel-281")},
	}
	srv := newJournalTestServer(t, store, liveApp, liveRel)

	// Query full journal.
	jResp, err := srv.GetDeploymentExecutionJournal(ctx, connect.NewRequest(&paprikav1.GetDeploymentExecutionJournalRequest{
		Namespace:   "production",
		Name:        "checkout",
		ReleaseName: "rel-281",
	}))
	require.NoError(t, err)
	j := jResp.Msg
	require.Equal(t, paprikav1.DataState_DATA_STATE_OK, j.State)
	require.Equal(t, "rel-281", j.ReleaseName)
	require.Equal(t, "cfg-042", j.ConfigId)
	require.Len(t, j.Events, 4)
	require.Len(t, j.Gaps, 1)

	// Deleted Job must be honestly marked EXPIRED while retaining recorded terminal facts!
	require.Equal(t, paprikav1.ExecutionResourceRetentionState_EXECUTION_RESOURCE_RETENTION_STATE_EXPIRED, j.Events[1].ResourceRef.RetentionState)
	require.Contains(t, j.Events[1].ResourceRef.RetentionDetail, "no longer retained")

	// Live Release with matching UID is RETAINED, carries linked #235 receipt, and separates apply from health.
	require.Equal(t, paprikav1.ExecutionResourceRetentionState_EXECUTION_RESOURCE_RETENTION_STATE_RETAINED, j.Events[2].ResourceRef.RetentionState)
	require.Equal(t, "rcpt-0-a1b2c3d4", j.Events[2].LinkedReceipt.ReceiptId)
	require.Contains(t, j.Events[2].ScopeNote, "Workload health is recorded in a separate event")

	// ListSourceEvents now serves durable recorded source events!
	srcResp, err := srv.ListSourceEvents(ctx, connect.NewRequest(&paprikav1.ListSourceEventsRequest{
		Kinds: []paprikav1.SourceEventKind{paprikav1.SourceEventKind_SOURCE_EVENT_KIND_GIT_PUSH},
	}))
	require.NoError(t, err)
	require.Equal(t, paprikav1.DataState_DATA_STATE_OK, srcResp.Msg.State)
	require.Len(t, srcResp.Msg.Events, 1)
	require.Equal(t, "f7b4d6a", srcResp.Msg.Events[0].Commit.Revision)

	// ListPipelineRuns and GetPipelineRun now serve durable recorded pipeline runs!
	runsResp, err := srv.ListPipelineRuns(ctx, connect.NewRequest(&paprikav1.ListPipelineRunsRequest{}))
	require.NoError(t, err)
	require.Equal(t, paprikav1.DataState_DATA_STATE_OK, runsResp.Msg.State)
	require.Len(t, runsResp.Msg.Runs, 1)
	require.Equal(t, "checkout-verify-run-03", runsResp.Msg.Runs[0].Identity.Name)

	runResp, err := srv.GetPipelineRun(ctx, connect.NewRequest(&paprikav1.GetPipelineRunRequest{
		Namespace: "production",
		Name:      "checkout-verify-run-03",
	}))
	require.NoError(t, err)
	require.Equal(t, paprikav1.PipelineRunOutcome_PIPELINE_RUN_OUTCOME_SUCCEEDED, runResp.Msg.Run.Outcome)
}

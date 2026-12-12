package apiserver

import (
	"context"
	"errors"
	"testing"
	"time"

	"connectrpc.com/connect"
	"github.com/stretchr/testify/require"
	batchv1 "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/kubernetes/fake"
	k8stesting "k8s.io/client-go/testing"
	"sigs.k8s.io/controller-runtime/pkg/client"

	api "github.com/benebsworth/paprika/api/pipelines/v1alpha1"
	"github.com/benebsworth/paprika/internal/api/auth"
	pb "github.com/benebsworth/paprika/internal/api/paprika/v1"
	"github.com/benebsworth/paprika/internal/api/paprika/v1/v1connect"
	"github.com/benebsworth/paprika/internal/engine"
)

func f27FixturePipeline() *api.Pipeline {
	old := metav1.NewTime(time.Unix(1700000000, 0))
	return &api.Pipeline{
		ObjectMeta: metav1.ObjectMeta{
			Name:            "pipe-281",
			Namespace:       "payments",
			UID:             types.UID("uid-pipe-281-a"),
			Generation:      3,
			ResourceVersion: "4201",
			Labels:          map[string]string{"app.paprika.io/project": "default"},
		},
		Spec: api.PipelineSpec{
			MaxParallel: 2,
			Steps: []api.PipelineStep{
				{Name: "Build", Image: "golang:1.24", Script: "make build"},
				{Name: "Test", Image: "golang:1.24", Script: "make test", Depends: []string{"Build"}},
				{Name: "Lint", Image: "golang:1.24", Script: "make lint", Depends: []string{"Build"}},
				{Name: "Deploy", Image: "deploy:1", Script: "make deploy", Depends: []string{"Test", "Lint"}, Retry: 2},
				{Name: "Smoke", Image: "smoke:1", Script: "make smoke", Depends: []string{"Deploy"}, Retry: 1},
				{Name: "Verify", Image: "verify:1", Script: "make verify", Depends: []string{"Smoke"}},
			},
		},
		Status: api.PipelineStatus{
			Phase:              api.PipelineFailed,
			ObservedGeneration: 3,
			LastExecutionID:    "attempt-02",
			LastExecutionTime:  &old,
			StepStatuses: []api.StepStatus{
				{Name: "Build", Phase: api.StepSucceeded, StartedAt: &old, CompletedAt: &old},
				{Name: "Test", Phase: api.StepSucceeded, StartedAt: &old, CompletedAt: &old},
				{Name: "Lint", Phase: api.StepSucceeded, StartedAt: &old, CompletedAt: &old},
				{Name: "Deploy", Phase: api.StepFailed, StartedAt: &old, CompletedAt: &old, LogRef: "jobs/pipe-281-deploy"},
				{Name: "Smoke", Phase: api.StepSkipped, CompletedAt: &old},
				{Name: "Verify", Phase: api.StepSkipped, CompletedAt: &old},
			},
		},
	}
}

func f27FixtureTerminalJobs() *fake.Clientset {
	return fake.NewSimpleClientset(
		&batchv1.Job{
			ObjectMeta: metav1.ObjectMeta{
				Name:      "pipe-281-build",
				Namespace: "jobs",
				Labels:    map[string]string{engine.StepPipelineLabelKey: "pipe-281", engine.StepNameLabelKey: "Build"},
			},
			Status: batchv1.JobStatus{
				Conditions: []batchv1.JobCondition{{Type: batchv1.JobComplete, Status: corev1.ConditionTrue}},
			},
		},
		&batchv1.Job{
			ObjectMeta: metav1.ObjectMeta{
				Name:      "pipe-281-deploy",
				Namespace: "jobs",
				Labels:    map[string]string{engine.StepPipelineLabelKey: "pipe-281", engine.StepNameLabelKey: "Deploy"},
			},
			Status: batchv1.JobStatus{
				Conditions: []batchv1.JobCondition{{Type: batchv1.JobFailed, Status: corev1.ConditionTrue}},
			},
		},
	)
}

func TestGetPipelineRetryPreview_F27Fixture(t *testing.T) {
	t.Parallel()

	pipeline := f27FixturePipeline()
	cl := newPipelineTestClient(pipeline)
	srv := NewPaprikaServer(cl, nil, WithK8sClient(f27FixtureTerminalJobs()), WithControlPlaneNamespace("jobs"))

	resp, err := srv.GetPipelineRetryPreview(t.Context(), connect.NewRequest(&pb.GetPipelineRetryPreviewRequest{
		PipelineNamespace: "payments",
		PipelineName:      "pipe-281",
		StepName:          "Deploy",
	}))
	require.NoError(t, err)

	msg := resp.Msg
	require.True(t, msg.Eligible)
	require.False(t, msg.IsCancelledPipeline)
	require.Empty(t, msg.Blockers)
	require.Equal(t, "uid-pipe-281-a", msg.PipelineUid)
	require.EqualValues(t, 3, msg.Generation)
	require.EqualValues(t, 3, msg.ObservedGeneration)
	require.NotEmpty(t, msg.ResourceVersion)
	require.Equal(t, "attempt-02", msg.CurrentExecutionId)
	require.Equal(t, "Assigned after acceptance", msg.NextExecutionIdNote)
	require.Contains(t, msg.ScopeNotice, "32-attempt")
	require.EqualValues(t, 3, msg.PreservedCount)
	require.EqualValues(t, 3, msg.AffectedCount)
	require.EqualValues(t, 1, msg.RerunCount)
	require.EqualValues(t, 2, msg.ResetCount)

	require.Len(t, msg.Steps, 6)
	byName := make(map[string]*pb.PipelineRetryStepImpact, len(msg.Steps))
	for _, step := range msg.Steps {
		byName[step.Name] = step
	}
	require.Equal(t, pb.PipelineRetryDisposition_PIPELINE_RETRY_DISPOSITION_PRESERVED, byName["Build"].Disposition)
	require.False(t, byName["Build"].ResetsRetryBudget)
	require.True(t, byName["Build"].HasPriorJob)
	require.Equal(t, pb.PipelineRetryDisposition_PIPELINE_RETRY_DISPOSITION_PRESERVED, byName["Test"].Disposition)
	require.Equal(t, pb.PipelineRetryDisposition_PIPELINE_RETRY_DISPOSITION_PRESERVED, byName["Lint"].Disposition)

	require.Equal(t, pb.PipelineRetryDisposition_PIPELINE_RETRY_DISPOSITION_RERUN, byName["Deploy"].Disposition)
	require.True(t, byName["Deploy"].Selected)
	require.True(t, byName["Deploy"].ResetsRetryBudget)
	require.EqualValues(t, 2, byName["Deploy"].ConfiguredRetries)
	require.Contains(t, byName["Deploy"].RetryBudgetNote, "2 automatic retries")
	require.True(t, byName["Deploy"].HasPriorJob)

	require.Equal(t, pb.PipelineRetryDisposition_PIPELINE_RETRY_DISPOSITION_RESET, byName["Smoke"].Disposition)
	require.True(t, byName["Smoke"].ResetsRetryBudget)
	require.False(t, byName["Smoke"].HasPriorJob, "skipped steps must not invent Job references")
	require.Equal(t, pb.PipelineRetryDisposition_PIPELINE_RETRY_DISPOSITION_RESET, byName["Verify"].Disposition)
	require.False(t, byName["Verify"].HasPriorJob, "skipped steps must not invent Job references")

	require.NotNil(t, msg.StopCheck)
	require.True(t, msg.StopCheck.Passed)
	require.True(t, msg.StopCheck.AllJobsTerminal)
	require.EqualValues(t, 0, msg.StopCheck.ActivePodCount)
	require.False(t, msg.StopCheck.AnyDeleting)
	require.False(t, msg.StopCheck.EvidenceUncertain)
	require.Equal(t, "Terminal confirmed", msg.StopCheck.OldJobSummary)
	require.Equal(t, "Complete", msg.StopCheck.DeletionSummary)
	require.Len(t, msg.StopCheck.Jobs, 2)

	// Preview must never mutate Pipeline status or invent a future execution ID.
	var stored api.Pipeline
	require.NoError(t, cl.Get(t.Context(), client.ObjectKeyFromObject(pipeline), &stored))
	require.Equal(t, api.PipelineFailed, stored.Status.Phase)
	require.Equal(t, "attempt-02", stored.Status.LastExecutionID)
}

func TestGetPipelineRetryPreview_EligibilityAndBlockers(t *testing.T) {
	t.Parallel()

	t.Run("skipped step with unsatisfied prerequisite is blocked", func(t *testing.T) {
		t.Parallel()
		pipeline := f27FixturePipeline()
		cl := newPipelineTestClient(pipeline)
		srv := NewPaprikaServer(cl, nil, WithK8sClient(f27FixtureTerminalJobs()), WithControlPlaneNamespace("jobs"))

		resp, err := srv.GetPipelineRetryPreview(t.Context(), connect.NewRequest(&pb.GetPipelineRetryPreviewRequest{
			PipelineNamespace: "payments",
			PipelineName:      "pipe-281",
			StepName:          "Smoke",
		}))
		require.NoError(t, err)
		require.False(t, resp.Msg.Eligible)
		require.Len(t, resp.Msg.Blockers, 1)
		require.Equal(t, "PREREQUISITE_UNSATISFIED", resp.Msg.Blockers[0].Code)
		require.Equal(t, "Deploy", resp.Msg.Blockers[0].StepName)
	})

	t.Run("skipped step whose prerequisite succeeded is eligible", func(t *testing.T) {
		t.Parallel()
		pipeline := f27FixturePipeline()
		pipeline.Status.StepStatuses[3].Phase = api.StepSucceeded // Deploy succeeded
		cl := newPipelineTestClient(pipeline)
		srv := NewPaprikaServer(cl, nil, WithK8sClient(f27FixtureTerminalJobs()), WithControlPlaneNamespace("jobs"))

		resp, err := srv.GetPipelineRetryPreview(t.Context(), connect.NewRequest(&pb.GetPipelineRetryPreviewRequest{
			PipelineNamespace: "payments",
			PipelineName:      "pipe-281",
			StepName:          "Smoke",
		}))
		require.NoError(t, err)
		require.True(t, resp.Msg.Eligible)
		require.EqualValues(t, 4, resp.Msg.PreservedCount)
		require.EqualValues(t, 2, resp.Msg.AffectedCount)
	})

	t.Run("cancelled pipeline remains blocked without broadening semantics", func(t *testing.T) {
		t.Parallel()
		pipeline := f27FixturePipeline()
		pipeline.Status.Phase = api.PipelineCancelled
		cl := newPipelineTestClient(pipeline)
		srv := NewPaprikaServer(cl, nil, WithK8sClient(f27FixtureTerminalJobs()), WithControlPlaneNamespace("jobs"))

		resp, err := srv.GetPipelineRetryPreview(t.Context(), connect.NewRequest(&pb.GetPipelineRetryPreviewRequest{
			PipelineNamespace: "payments",
			PipelineName:      "pipe-281",
			StepName:          "Deploy",
		}))
		require.NoError(t, err)
		require.False(t, resp.Msg.Eligible)
		require.True(t, resp.Msg.IsCancelledPipeline)
		require.Equal(t, "PIPELINE_CANCELLED", resp.Msg.Blockers[0].Code)
		require.Contains(t, resp.Msg.Blockers[0].Message, "new Pipeline")
	})

	t.Run("active job and missing evidence both block preview", func(t *testing.T) {
		t.Parallel()
		pipeline := f27FixturePipeline()
		cl := newPipelineTestClient(pipeline)

		activeKube := fake.NewSimpleClientset(&batchv1.Job{
			ObjectMeta: metav1.ObjectMeta{
				Name:      "pipe-281-deploy",
				Namespace: "jobs",
				Labels:    map[string]string{engine.StepPipelineLabelKey: "pipe-281", engine.StepNameLabelKey: "Deploy"},
			},
			Status: batchv1.JobStatus{Active: 1},
		})
		srv := NewPaprikaServer(cl, nil, WithK8sClient(activeKube), WithControlPlaneNamespace("jobs"))
		resp, err := srv.GetPipelineRetryPreview(t.Context(), connect.NewRequest(&pb.GetPipelineRetryPreviewRequest{
			PipelineNamespace: "payments",
			PipelineName:      "pipe-281",
			StepName:          "Deploy",
		}))
		require.NoError(t, err)
		require.False(t, resp.Msg.Eligible)
		require.False(t, resp.Msg.StopCheck.Passed)
		require.EqualValues(t, 1, resp.Msg.StopCheck.ActivePodCount)
		require.Equal(t, "STOP_CHECK_FAILED", resp.Msg.Blockers[0].Code)

		errKube := fake.NewSimpleClientset()
		errKube.PrependReactor("list", "jobs", func(k8stesting.Action) (bool, runtime.Object, error) {
			return true, nil, errors.New("apiserver timeout")
		})
		srvUncertain := NewPaprikaServer(cl, nil, WithK8sClient(errKube), WithControlPlaneNamespace("jobs"))
		respUncertain, err := srvUncertain.GetPipelineRetryPreview(t.Context(), connect.NewRequest(&pb.GetPipelineRetryPreviewRequest{
			PipelineNamespace: "payments",
			PipelineName:      "pipe-281",
			StepName:          "Deploy",
		}))
		require.NoError(t, err)
		require.False(t, respUncertain.Msg.Eligible)
		require.True(t, respUncertain.Msg.StopCheck.EvidenceUncertain)
		require.Equal(t, "STOP_CHECK_UNCERTAIN", respUncertain.Msg.Blockers[0].Code)
	})
}

func TestRetryStep_BindingValidationAndConfirmedResponse(t *testing.T) {
	t.Parallel()

	t.Run("bound retry succeeds and returns fresh execution identity", func(t *testing.T) {
		t.Parallel()
		pipeline := f27FixturePipeline()
		cl := newPipelineTestClient(pipeline)
		srv := NewPaprikaServer(cl, nil, WithK8sClient(f27FixtureTerminalJobs()), WithControlPlaneNamespace("jobs"))

		previewResp, err := srv.GetPipelineRetryPreview(t.Context(), connect.NewRequest(&pb.GetPipelineRetryPreviewRequest{
			PipelineNamespace: "payments",
			PipelineName:      "pipe-281",
			StepName:          "Deploy",
		}))
		require.NoError(t, err)
		preview := previewResp.Msg

		retryResp, err := srv.RetryStep(t.Context(), connect.NewRequest(&pb.RetryStepRequest{
			PipelineNamespace:          "payments",
			PipelineName:               "pipe-281",
			StepName:                   "Deploy",
			ExpectedPipelineUid:        ptr(preview.PipelineUid),
			ExpectedObservedGeneration: ptr(preview.ObservedGeneration),
			ExpectedResourceVersion:    ptr(preview.ResourceVersion),
			ExpectedExecutionId:        ptr(preview.CurrentExecutionId),
		}))
		require.NoError(t, err)
		require.NotEmpty(t, retryResp.Msg.ExecutionId)
		require.NotEqual(t, "attempt-02", retryResp.Msg.ExecutionId)
		require.NotEmpty(t, retryResp.Msg.ResourceVersion)

		// Replaying the same reviewed snapshot must fail because execution ID and RV moved.
		_, err = srv.RetryStep(t.Context(), connect.NewRequest(&pb.RetryStepRequest{
			PipelineNamespace:          "payments",
			PipelineName:               "pipe-281",
			StepName:                   "Deploy",
			ExpectedPipelineUid:        ptr(preview.PipelineUid),
			ExpectedObservedGeneration: ptr(preview.ObservedGeneration),
			ExpectedResourceVersion:    ptr(preview.ResourceVersion),
			ExpectedExecutionId:        ptr(preview.CurrentExecutionId),
		}))
		require.Equal(t, connect.CodeFailedPrecondition, connect.CodeOf(err))
	})

	cases := []struct {
		name      string
		mutateReq func(req *pb.RetryStepRequest)
		wantMsg   string
	}{
		{
			name:      "stale pipeline UID",
			mutateReq: func(req *pb.RetryStepRequest) { req.ExpectedPipelineUid = ptr("uid-other") },
			wantMsg:   "pipeline identity changed",
		},
		{
			name:      "stale observed generation",
			mutateReq: func(req *pb.RetryStepRequest) { req.ExpectedObservedGeneration = ptr(int64(2)) },
			wantMsg:   "observed generation changed",
		},
		{
			name:      "stale opaque resource version",
			mutateReq: func(req *pb.RetryStepRequest) { req.ExpectedResourceVersion = ptr("rv-opaque-stale") },
			wantMsg:   "resource version mismatch",
		},
		{
			name:      "stale execution ID",
			mutateReq: func(req *pb.RetryStepRequest) { req.ExpectedExecutionId = ptr("attempt-01") },
			wantMsg:   "execution attempt changed",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			pipeline := f27FixturePipeline()
			cl := newPipelineTestClient(pipeline)
			srv := NewPaprikaServer(cl, nil, WithK8sClient(f27FixtureTerminalJobs()), WithControlPlaneNamespace("jobs"))

			previewResp, err := srv.GetPipelineRetryPreview(t.Context(), connect.NewRequest(&pb.GetPipelineRetryPreviewRequest{
				PipelineNamespace: "payments",
				PipelineName:      "pipe-281",
				StepName:          "Deploy",
			}))
			require.NoError(t, err)
			preview := previewResp.Msg

			req := &pb.RetryStepRequest{
				PipelineNamespace:          "payments",
				PipelineName:               "pipe-281",
				StepName:                   "Deploy",
				ExpectedPipelineUid:        ptr(preview.PipelineUid),
				ExpectedObservedGeneration: ptr(preview.ObservedGeneration),
				ExpectedResourceVersion:    ptr(preview.ResourceVersion),
				ExpectedExecutionId:        ptr(preview.CurrentExecutionId),
			}
			tc.mutateReq(req)

			_, err = srv.RetryStep(t.Context(), connect.NewRequest(req))
			require.Equal(t, connect.CodeFailedPrecondition, connect.CodeOf(err))
			require.ErrorContains(t, err, tc.wantMsg)

			var stored api.Pipeline
			require.NoError(t, cl.Get(t.Context(), client.ObjectKeyFromObject(pipeline), &stored))
			require.Equal(t, api.PipelineFailed, stored.Status.Phase)
			require.Equal(t, "attempt-02", stored.Status.LastExecutionID)
		})
	}
}

func TestGetPipelineRetryPreview_AuthClassification(t *testing.T) {
	t.Parallel()
	action, resource := auth.ActionFor(v1connect.PaprikaServiceGetPipelineRetryPreviewProcedure)
	require.Equal(t, auth.ActionRead, action)
	require.Equal(t, auth.ResourcePipelines, resource)

	// Verify unauthorized project is rejected with PermissionDenied.
	pipeline := f27FixturePipeline()
	pipeline.Labels["app.paprika.io/project"] = "restricted"
	cl := newPipelineTestClient(pipeline)
	authorizer := auth.NewRBACAuthorizer([]auth.RBACRule{{
		Subjects:   []string{"dev@example.com"},
		Actions:    []string{"read"},
		Resources:  []string{"pipelines"},
		Namespaces: []string{"payments"},
		Projects:   []string{"other-project"},
	}})
	srv := NewPaprikaServer(cl, nil,
		WithAuthorizer(authorizer),
		WithK8sClient(f27FixtureTerminalJobs()),
		WithControlPlaneNamespace("jobs"),
	)
	ctx := auth.WithPrincipal(context.Background(), &auth.Principal{Subject: "dev@example.com"})
	_, err := srv.GetPipelineRetryPreview(ctx, connect.NewRequest(&pb.GetPipelineRetryPreviewRequest{
		PipelineNamespace: "payments",
		PipelineName:      "pipe-281",
		StepName:          "Deploy",
	}))
	require.Equal(t, connect.CodePermissionDenied, connect.CodeOf(err))
}

func TestValidateRetryStepBinding_OpaqueResourceVersion(t *testing.T) {
	t.Parallel()
	pipeline := f27FixturePipeline()
	pipeline.ResourceVersion = "opaque/etcd-token-9a4f"

	require.NoError(t, validateRetryStepBinding(pipeline, &pb.RetryStepRequest{
		ExpectedResourceVersion: ptr("opaque/etcd-token-9a4f"),
	}))
	err := validateRetryStepBinding(pipeline, &pb.RetryStepRequest{
		ExpectedResourceVersion: ptr("opaque/etcd-token-9a4e"),
	})
	require.Equal(t, connect.CodeFailedPrecondition, connect.CodeOf(err))
}

package pipelines

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	pipelinesv1alpha1 "github.com/benebsworth/paprika/api/pipelines/v1alpha1"
	"github.com/benebsworth/paprika/internal/journal"
)

type fixedClock time.Time

func (c fixedClock) Now() time.Time { return time.Time(c) }

func TestRecordPipelineRunHistory_DurableIdempotentAndMultiRun(t *testing.T) {
	now := time.Date(2026, 12, 14, 12, 0, 0, 0, time.UTC)
	store, err := journal.Open(journal.StoreOptions{
		Dir: t.TempDir(),
		Now: func() time.Time { return now },
	})
	require.NoError(t, err)

	reconciler := &PipelineReconciler{
		Clock:            fixedClock(now),
		ExecutionJournal: store,
	}

	t0 := metav1.NewTime(now.Add(-40 * time.Second))
	t1 := metav1.NewTime(now.Add(-25 * time.Second))
	t2 := metav1.NewTime(now.Add(-10 * time.Second))

	pipeline := &pipelinesv1alpha1.Pipeline{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "deploy-web",
			Namespace: "prod",
			Labels: map[string]string{
				"app.paprika.io/name":    "web",
				"app.paprika.io/project": "storefront",
			},
			Annotations: map[string]string{
				"paprika.io/triggered-by": "git-webhook",
			},
		},
		Spec: pipelinesv1alpha1.PipelineSpec{
			Steps: []pipelinesv1alpha1.PipelineStep{
				{Name: "build", Image: "golang:1.25", Script: "go build"},
				{Name: "test", Image: "golang:1.25", Script: "go test"},
			},
		},
		Status: pipelinesv1alpha1.PipelineStatus{
			Phase:           pipelinesv1alpha1.PipelineFailed,
			LastExecutionID: "run-deploy-web",
			StepStatuses: []pipelinesv1alpha1.StepStatus{
				{Name: "build", Phase: pipelinesv1alpha1.StepSucceeded, StartedAt: &t0, CompletedAt: &t1},
				{Name: "test", Phase: pipelinesv1alpha1.StepFailed, StartedAt: &t1, CompletedAt: &t2},
			},
		},
	}

	// First failure records run #1.
	reconciler.recordPipelineRunHistory(t.Context(), pipeline)
	// Repeated reconcile on same terminal state is strictly idempotent.
	reconciler.recordPipelineRunHistory(t.Context(), pipeline)

	qr := store.Query(&journal.QueryOptions{
		Namespace:  "prod",
		Categories: []journal.EventCategory{journal.CategoryPipelineRun},
	})
	require.Len(t, qr.Events, 1)
	run1 := qr.Events[0]
	assert.Equal(t, "web", run1.Application)
	assert.Equal(t, "storefront", run1.Project)
	require.NotNil(t, run1.PipelineRun)
	assert.Equal(t, uint64(1), run1.PipelineRun.RunNumber)
	assert.Equal(t, "run-deploy-web", run1.PipelineRun.RunName)
	assert.Equal(t, "failed", run1.PipelineRun.Outcome)
	assert.Equal(t, uint32(2), run1.PipelineRun.StepsTotal)
	assert.Equal(t, uint32(1), run1.PipelineRun.StepsSucceeded)
	assert.Equal(t, int64(30000), run1.PipelineRun.DurationMs)
	require.Len(t, run1.PipelineRun.Steps, 2)
	assert.Equal(t, "golang:1.25", run1.PipelineRun.Steps[0].Image)

	// After retry assigns a new execution ID and succeeds, run #2 is recorded.
	t3 := metav1.NewTime(now.Add(-5 * time.Second))
	t4 := metav1.NewTime(now)
	pipeline.Status.Phase = pipelinesv1alpha1.PipelineSucceeded
	pipeline.Status.LastExecutionID = "retry-999"
	pipeline.Status.StepStatuses = []pipelinesv1alpha1.StepStatus{
		{Name: "build", Phase: pipelinesv1alpha1.StepSucceeded, StartedAt: &t0, CompletedAt: &t1},
		{Name: "test", Phase: pipelinesv1alpha1.StepSucceeded, StartedAt: &t3, CompletedAt: &t4},
	}
	reconciler.recordPipelineRunHistory(t.Context(), pipeline)

	qr = store.Query(&journal.QueryOptions{
		Namespace:  "prod",
		Categories: []journal.EventCategory{journal.CategoryPipelineRun},
		Descending: true,
	})
	require.Len(t, qr.Events, 2)
	assert.Equal(t, uint64(2), qr.Events[0].PipelineRun.RunNumber)
	assert.Equal(t, "retry-999", qr.Events[0].PipelineRun.RunName)
	assert.Equal(t, "succeeded", qr.Events[0].PipelineRun.Outcome)
	assert.Equal(t, uint32(2), qr.Events[0].PipelineRun.StepsSucceeded)

	// GetPipelineRun fetches by namespace + runName.
	fetched, found := store.GetPipelineRun("prod", "retry-999")
	require.True(t, found)
	assert.Equal(t, "succeeded", fetched.PipelineRun.Outcome)
}

func TestRecordPipelineRunHistory_StandalonePipelineDefaultsAppAndProject(t *testing.T) {
	now := time.Date(2026, 12, 14, 12, 0, 0, 0, time.UTC)
	store, err := journal.Open(journal.StoreOptions{Now: func() time.Time { return now }})
	require.NoError(t, err)

	reconciler := &PipelineReconciler{
		Clock:            fixedClock(now),
		ExecutionJournal: store,
	}
	pipeline := &pipelinesv1alpha1.Pipeline{
		ObjectMeta: metav1.ObjectMeta{Name: "adhoc-scan", Namespace: "security"},
		Spec: pipelinesv1alpha1.PipelineSpec{
			Steps: []pipelinesv1alpha1.PipelineStep{{Name: "scan", Image: "trivy:latest", Script: "trivy fs ."}},
		},
		Status: pipelinesv1alpha1.PipelineStatus{
			Phase: pipelinesv1alpha1.PipelineCancelled,
		},
	}

	reconciler.recordPipelineRunHistory(t.Context(), pipeline)
	qr := store.Query(&journal.QueryOptions{Namespace: "security", Categories: []journal.EventCategory{journal.CategoryPipelineRun}})
	require.Len(t, qr.Events, 1)
	assert.Equal(t, "adhoc-scan", qr.Events[0].Application)
	assert.Equal(t, "default", qr.Events[0].Project)
	assert.Equal(t, "cancelled", qr.Events[0].PipelineRun.Outcome)
}

type inMemoryRoundTripper struct {
	handler http.Handler
}

func (rt inMemoryRoundTripper) RoundTrip(req *http.Request) (*http.Response, error) {
	rec := httptest.NewRecorder()
	rt.handler.ServeHTTP(rec, req)
	return rec.Result(), nil
}

func TestRecordPipelineRunHistory_SplitPlaneRemoteRecorder(t *testing.T) {
	now := time.Date(2026, 12, 15, 12, 0, 0, 0, time.UTC)
	dir := t.TempDir()
	apiStore, err := journal.Open(journal.StoreOptions{
		Dir: dir,
		Now: func() time.Time { return now },
	})
	require.NoError(t, err)

	const token = "split-plane-pipeline-journal-token"
	ingest := journal.NewInternalHandler(apiStore, token)
	remote, err := journal.NewRemoteRecorder(
		"http://paprika-api-server.paprika-system.svc.cluster.local:8082",
		token,
		journal.WithHTTPClient(&http.Client{Transport: inMemoryRoundTripper{handler: ingest}}),
		journal.WithRetryDelays([]time.Duration{time.Millisecond}),
	)
	require.NoError(t, err)

	reconciler := &PipelineReconciler{
		Clock:            fixedClock(now),
		ExecutionJournal: remote,
	}

	pipeline := &pipelinesv1alpha1.Pipeline{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "split-ci",
			Namespace: "prod",
			Labels: map[string]string{
				"app.paprika.io/name":    "billing",
				"app.paprika.io/project": "finance",
			},
		},
		Spec: pipelinesv1alpha1.PipelineSpec{
			Steps: []pipelinesv1alpha1.PipelineStep{{Name: "test", Image: "golang:1.25", Script: "go test ./..."}},
		},
		Status: pipelinesv1alpha1.PipelineStatus{
			Phase:           pipelinesv1alpha1.PipelineSucceeded,
			LastExecutionID: "exec-split-1",
			StepStatuses: []pipelinesv1alpha1.StepStatus{
				{Name: "test", Phase: pipelinesv1alpha1.StepSucceeded},
			},
		},
	}

	// Duplicate reconciles remain strictly idempotent across the network hop.
	reconciler.recordPipelineRunHistory(t.Context(), pipeline)
	reconciler.recordPipelineRunHistory(t.Context(), pipeline)

	// Next execution receives RunNumber 2 atomically on the API server's store.
	pipeline.Status.LastExecutionID = "exec-split-2"
	pipeline.Status.Phase = pipelinesv1alpha1.PipelineFailed
	reconciler.recordPipelineRunHistory(t.Context(), pipeline)

	reopened, err := journal.Open(journal.StoreOptions{Dir: dir})
	require.NoError(t, err)
	qr := reopened.Query(&journal.QueryOptions{
		Namespace:  "prod",
		Categories: []journal.EventCategory{journal.CategoryPipelineRun},
	})
	require.Len(t, qr.Events, 2)
	assert.Equal(t, uint64(1), qr.Events[0].PipelineRun.RunNumber)
	assert.Equal(t, "exec-split-1", qr.Events[0].PipelineRun.RunName)
	assert.Equal(t, uint64(2), qr.Events[1].PipelineRun.RunNumber)
	assert.Equal(t, "exec-split-2", qr.Events[1].PipelineRun.RunName)
}

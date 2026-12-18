package workflows

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	pipelinesv1alpha1 "github.com/benebsworth/paprika/api/pipelines/v1alpha1"
)

func newWorkerTestClient(t *testing.T, objs ...client.Object) client.Client {
	t.Helper()
	scheme := runtime.NewScheme()
	require.NoError(t, corev1.AddToScheme(scheme))
	require.NoError(t, pipelinesv1alpha1.AddToScheme(scheme))
	return fake.NewClientBuilder().WithScheme(scheme).WithObjects(objs...).Build()
}

func seedWorkflowRunCM(t *testing.T, run *WorkflowRun) *corev1.ConfigMap {
	t.Helper()
	raw, err := json.Marshal(run)
	require.NoError(t, err)
	return &corev1.ConfigMap{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "wf-run-" + run.RunID,
			Namespace: run.Namespace,
			Labels: map[string]string{
				workflowRunConfigMapKindLabel: workflowRunConfigMapKindValue,
				"paprika.io/project":          run.Project,
			},
		},
		Data: map[string]string{
			workflowRunConfigMapDataKey: string(raw),
		},
	}
}

func TestRunWorkerExecutesReadOnlyDAGAndPersistsReceipts(t *testing.T) {
	t.Parallel()

	now := time.Date(2026, 12, 15, 14, 0, 0, 0, time.UTC)
	store, err := OpenRunStore(RunStoreOptions{Now: func() time.Time { return now }})
	require.NoError(t, err)

	res, err := store.SubmitTrigger(&SubmitTriggerRequest{
		Namespace:   "production",
		Project:     "commerce",
		Application: "checkout-api",
		PinnedWorkflow: PinnedWorkflowVersion{
			WorkflowID: "wf-diag",
			Version:    1,
			Digest:     "sha256:abc",
		},
		Trigger: TriggerDelivery{
			SourceEventID: "evt-1",
			TriggerID:     "trig-1",
			Actor:         "ops",
			ReceivedAt:    now,
		},
		Steps: []WorkflowStepDef{
			{Name: "inspect-app", Kind: "action", ActionID: "read.application.status"},
			{Name: "summarize", Kind: "action", ActionID: "read.summary", DependsOn: []string{"inspect-app"}},
		},
	})
	require.NoError(t, err)

	app := &pipelinesv1alpha1.Application{
		ObjectMeta: metav1.ObjectMeta{Namespace: "production", Name: "checkout-api"},
		Status:     pipelinesv1alpha1.ApplicationStatus{Phase: pipelinesv1alpha1.ApplicationHealthy},
	}
	cm := seedWorkflowRunCM(t, res.Run)
	k8sClient := newWorkerTestClient(t, app, cm)

	worker, err := NewRunWorker(&WorkerConfig{
		Client:   k8sClient,
		WorkerID: "worker-1",
		Now:      func() time.Time { return now.Add(5 * time.Second) },
	})
	require.NoError(t, err)

	advanced := worker.Tick(context.Background())
	require.Equal(t, 1, advanced)

	var updatedCM corev1.ConfigMap
	require.NoError(t, k8sClient.Get(context.Background(), client.ObjectKeyFromObject(cm), &updatedCM))
	updatedRun, ok := decodeRunConfigMap(&updatedCM)
	require.True(t, ok)
	require.Equal(t, RunSucceeded, updatedRun.Phase)
	require.Len(t, updatedRun.Invocations, 2)
	require.Equal(t, StepExecCompleted, updatedRun.Invocations[0].Status)
	require.Contains(t, updatedRun.Invocations[0].CompletedResult, `"applicationPhase":"Healthy"`)
	require.Equal(t, StepExecCompleted, updatedRun.Invocations[1].Status)
}

func TestRunWorkerGatesExternalSideEffectsBehindHumanApprovalAndRespectsLease(t *testing.T) {
	t.Parallel()

	now := time.Date(2026, 12, 15, 14, 0, 0, 0, time.UTC)
	store, err := OpenRunStore(RunStoreOptions{Now: func() time.Time { return now }})
	require.NoError(t, err)

	res, err := store.SubmitTrigger(&SubmitTriggerRequest{
		Namespace:   "production",
		Project:     "commerce",
		Application: "checkout-api",
		PinnedWorkflow: PinnedWorkflowVersion{
			WorkflowID: "wf-remediate",
			Version:    1,
			Digest:     "sha256:def",
		},
		Trigger: TriggerDelivery{
			SourceEventID: "evt-2",
			TriggerID:     "trig-2",
			Actor:         "ops",
			ReceivedAt:    now,
		},
		Steps: []WorkflowStepDef{
			{Name: "read-check", Kind: "action", ActionID: "read.health"},
			{Name: "rollback-release", Kind: "action", ActionID: "write.rollback", DependsOn: []string{"read-check"}, HasExternalSide: true},
		},
	})
	require.NoError(t, err)

	cm := seedWorkflowRunCM(t, res.Run)
	k8sClient := newWorkerTestClient(t, cm)

	worker, err := NewRunWorker(&WorkerConfig{
		Client:   k8sClient,
		WorkerID: "worker-alpha",
		Now:      func() time.Time { return now.Add(5 * time.Second) },
	})
	require.NoError(t, err)

	require.Equal(t, 1, worker.Tick(context.Background()))

	var updatedCM corev1.ConfigMap
	require.NoError(t, k8sClient.Get(context.Background(), client.ObjectKeyFromObject(cm), &updatedCM))
	updatedRun, ok := decodeRunConfigMap(&updatedCM)
	require.True(t, ok)
	require.Equal(t, RunWaiting, updatedRun.Phase)
	require.Equal(t, StepExecCompleted, updatedRun.Invocations[0].Status)
	require.Equal(t, StepExecWaiting, updatedRun.Invocations[1].Status)
	require.Len(t, updatedRun.Waits, 1)
	require.Equal(t, WaitHumanReview, updatedRun.Waits[0].Kind)

	// A competing worker must respect the active lease held by worker-alpha.
	otherWorker, err := NewRunWorker(&WorkerConfig{
		Client:   k8sClient,
		WorkerID: "worker-beta",
		Now:      func() time.Time { return now.Add(10 * time.Second) },
	})
	require.NoError(t, err)
	require.Equal(t, 0, otherWorker.Tick(context.Background()))
}

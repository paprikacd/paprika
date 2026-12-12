package engine

import (
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	batchv1 "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/kubernetes/fake"
	k8stesting "k8s.io/client-go/testing"
)

func TestInspectPipelineJobsStopStatus_TerminalJobsConfirmed(t *testing.T) {
	t.Parallel()

	t1 := metav1.NewTime(time.Unix(1000, 0))
	t2 := metav1.NewTime(time.Unix(1050, 0))
	kube := fake.NewSimpleClientset(
		&batchv1.Job{
			ObjectMeta: metav1.ObjectMeta{
				Name:              "pipe-281-build-1",
				Namespace:         "jobs",
				CreationTimestamp: t1,
				Labels: map[string]string{
					StepPipelineLabelKey: "pipe-281",
					StepNameLabelKey:     "Build",
				},
			},
			Status: batchv1.JobStatus{
				Conditions: []batchv1.JobCondition{{Type: batchv1.JobComplete, Status: corev1.ConditionTrue}},
			},
		},
		&batchv1.Job{
			ObjectMeta: metav1.ObjectMeta{
				Name:              "pipe-281-deploy-1",
				Namespace:         "jobs",
				CreationTimestamp: t2,
				Labels: map[string]string{
					StepPipelineLabelKey: "pipe-281",
					StepNameLabelKey:     "Deploy",
				},
			},
			Status: batchv1.JobStatus{
				Conditions: []batchv1.JobCondition{{Type: batchv1.JobFailed, Status: corev1.ConditionTrue}},
			},
		},
		&corev1.Pod{
			ObjectMeta: metav1.ObjectMeta{
				Name:      "pipe-281-deploy-1-abc",
				Namespace: "jobs",
				Labels: map[string]string{
					StepPipelineLabelKey: "pipe-281",
					"job-name":           "pipe-281-deploy-1",
				},
			},
			Status: corev1.PodStatus{Phase: corev1.PodFailed},
		},
	)

	status := InspectPipelineJobsStopStatus(t.Context(), kube, "jobs", "pipe-281")
	require.True(t, status.Passed)
	require.True(t, status.AllJobsTerminal)
	require.False(t, status.AnyDeleting)
	require.False(t, status.EvidenceUncertain)
	require.Equal(t, int32(0), status.ActivePodCount)
	require.Equal(t, "Terminal confirmed", status.OldJobSummary)
	require.Equal(t, "Complete", status.DeletionSummary)
	require.Empty(t, status.BlockingReason)
	require.Len(t, status.Jobs, 2)
	require.Equal(t, "Build", status.Jobs[0].StepName)
	require.Equal(t, "Complete", status.Jobs[0].Condition)
	require.Equal(t, "Deploy", status.Jobs[1].StepName)
	require.Equal(t, "Failed", status.Jobs[1].Condition)
	require.NoError(t, ValidatePipelineJobsStopped(t.Context(), kube, "jobs", "pipe-281"))
}

func TestInspectPipelineJobsStopStatus_BlocksActiveTerminatingAndUncertain(t *testing.T) {
	t.Parallel()

	t.Run("missing client fails closed", func(t *testing.T) {
		t.Parallel()
		status := InspectPipelineJobsStopStatus(t.Context(), nil, "jobs", "pipe-281")
		require.False(t, status.Passed)
		require.True(t, status.EvidenceUncertain)
		require.Equal(t, "Evidence unavailable", status.OldJobSummary)
		require.Equal(t, "Uncertain", status.DeletionSummary)
		require.Error(t, ValidatePipelineJobsStopped(t.Context(), nil, "jobs", "pipe-281"))
	})

	t.Run("pod list failure fails closed", func(t *testing.T) {
		t.Parallel()
		kube := fake.NewSimpleClientset()
		kube.PrependReactor("list", "pods", func(k8stesting.Action) (bool, runtime.Object, error) {
			return true, nil, errors.New("pod API unavailable")
		})
		status := InspectPipelineJobsStopStatus(t.Context(), kube, "jobs", "pipe-281")
		require.False(t, status.Passed)
		require.True(t, status.EvidenceUncertain)
		require.Contains(t, status.BlockingReason, "pod API unavailable")
	})

	t.Run("terminating pod blocks even when job marked failed", func(t *testing.T) {
		t.Parallel()
		now := metav1.Now()
		kube := fake.NewSimpleClientset(
			&batchv1.Job{
				ObjectMeta: metav1.ObjectMeta{
					Name:      "pipe-281-deploy-1",
					Namespace: "jobs",
					Labels: map[string]string{
						StepPipelineLabelKey: "pipe-281",
						StepNameLabelKey:     "Deploy",
					},
				},
				Status: batchv1.JobStatus{
					Conditions: []batchv1.JobCondition{{Type: batchv1.JobFailed, Status: corev1.ConditionTrue}},
				},
			},
			&corev1.Pod{
				ObjectMeta: metav1.ObjectMeta{
					Name:              "pipe-281-deploy-1-xyz",
					Namespace:         "jobs",
					DeletionTimestamp: &now,
					Finalizers:        []string{"test/hold"},
					Labels: map[string]string{
						StepPipelineLabelKey: "pipe-281",
						"job-name":           "pipe-281-deploy-1",
					},
				},
				Status: corev1.PodStatus{Phase: corev1.PodRunning},
			},
		)

		status := InspectPipelineJobsStopStatus(t.Context(), kube, "jobs", "pipe-281")
		require.False(t, status.Passed)
		require.False(t, status.AllJobsTerminal)
		require.True(t, status.AnyDeleting)
		require.Equal(t, int32(1), status.ActivePodCount)
		require.Equal(t, "Terminating", status.OldJobSummary)
		require.Equal(t, "In progress", status.DeletionSummary)
		require.Error(t, ValidatePipelineJobsStopped(t.Context(), kube, "jobs", "pipe-281"))
	})

	t.Run("orphan active pod blocks retry", func(t *testing.T) {
		t.Parallel()
		kube := fake.NewSimpleClientset(
			&corev1.Pod{
				ObjectMeta: metav1.ObjectMeta{
					Name:      "pipe-281-straggler",
					Namespace: "jobs",
					Labels: map[string]string{
						StepPipelineLabelKey: "pipe-281",
					},
				},
				Status: corev1.PodStatus{Phase: corev1.PodRunning},
			},
		)

		status := InspectPipelineJobsStopStatus(t.Context(), kube, "jobs", "pipe-281")
		require.False(t, status.Passed)
		require.Equal(t, int32(1), status.ActivePodCount)
		require.Contains(t, status.BlockingReason, "1 active or terminating Pod")
	})
}

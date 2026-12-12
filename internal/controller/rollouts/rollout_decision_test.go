package controller

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes/fake"
	"k8s.io/utils/ptr"

	rolloutsv1alpha1 "github.com/benebsworth/paprika/api/rollouts/v1alpha1"
	"github.com/benebsworth/paprika/internal/analysis"
	"github.com/benebsworth/paprika/internal/clock"
	"github.com/benebsworth/paprika/internal/rollout/core"
)

func TestRunAnalysis_RecordsDurableTypedDecisionReceipts(t *testing.T) {
	t.Parallel()

	fixedNow := time.Date(2026, 12, 12, 12, 0, 0, 0, time.UTC)
	k8sPods := fake.NewClientset(&corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "checkout-pod-1",
			Namespace: "payments",
			Labels:    map[string]string{"app": "checkout"},
		},
		Status: corev1.PodStatus{
			ContainerStatuses: []corev1.ContainerStatus{
				{Name: "app", RestartCount: 5},
			},
		},
	})
	analyzer := analysis.NewCELAnalyzer(k8sPods, "payments", nil, nil)
	analyzer.Now = func() time.Time { return fixedNow }

	r := &RolloutReconciler{
		Analyzer: analyzer,
		Clock:    clock.NewFake(fixedNow),
	}

	ro := &rolloutsv1alpha1.Rollout{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "checkout",
			Namespace: "payments",
			Labels:    map[string]string{"app.paprika.io/release": "rls-1042"},
		},
		Spec: rolloutsv1alpha1.RolloutSpec{
			Replicas: ptr.To(int32(4)),
			Strategy: rolloutsv1alpha1.RolloutStrategy{
				Type: "Canary",
				Canary: &rolloutsv1alpha1.CanaryStrategy{
					Steps: []rolloutsv1alpha1.CanaryStep{{SetWeight: 5}},
					Analysis: &rolloutsv1alpha1.RolloutAnalysis{
						Checks: []rolloutsv1alpha1.AnalysisCheck{
							{
								Name:        "Pod restarts",
								Type:        "podMetrics",
								Metric:      "restartRate",
								PodSelector: "app=checkout",
								Threshold:   "1",
							},
							{
								Name:        "Shadow error rate",
								Type:        "podMetrics",
								Metric:      "errorRate",
								PodSelector: "app=missing-shadow",
								Threshold:   "0.01",
								DryRun:      true,
							},
						},
					},
				},
			},
		},
		Status: rolloutsv1alpha1.RolloutStatus{
			CurrentStepIndex:    0,
			CurrentStepWeight:   5,
			CurrentPodHash:      "7d4f8a12",
			StableRS:            "checkout-stable-6b9c",
			CanaryRS:            "checkout-canary-7d4f8a12",
			StableReadyReplicas: 3,
			CanaryReadyReplicas: 1,
		},
	}

	err := r.runAnalysis(context.Background(), ro, &core.SyncResult{Action: core.ActionStep})
	require.Error(t, err)
	require.Len(t, ro.Status.DecisionReceipts, 1)

	rec := ro.Status.DecisionReceipts[0]
	require.Equal(t, rolloutsv1alpha1.RolloutDecisionBlocked, rec.Outcome)
	require.Equal(t, rolloutsv1alpha1.RolloutAuthorityAutomatedCheck, rec.Authority)
	require.Equal(t, "rls-1042", rec.ReleaseName)
	require.Equal(t, "Canary — 5% of traffic", rec.Stage)
	require.Equal(t, int32(1), rec.PassedChecks) // Ready replicas passed
	require.Equal(t, int32(1), rec.FailedChecks) // Pod restarts failed
	require.Equal(t, int32(1), rec.DryRunChecks) // Shadow check kept separate
	require.Len(t, rec.Checks, 3)
	require.Equal(t, rolloutsv1alpha1.RolloutCheckFail, rec.Checks[0].Outcome)
	require.Equal(t, "restarts/pod", rec.Checks[0].Unit)
	require.Equal(t, rolloutsv1alpha1.RolloutAuthorityDryRun, rec.Checks[1].Authority)
	require.Equal(t, rolloutsv1alpha1.RolloutCheckMissing, rec.Checks[1].Outcome)
	require.Equal(t, rolloutsv1alpha1.RolloutCheckPass, rec.Checks[2].Outcome)
}

func TestRunAnalysis_DryRunFailureDoesNotBlockAuthoritativePass(t *testing.T) {
	t.Parallel()

	fixedNow := time.Date(2026, 12, 12, 12, 5, 0, 0, time.UTC)
	k8sPods := fake.NewClientset(&corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "checkout-pod-1",
			Namespace: "payments",
			Labels:    map[string]string{"app": "checkout"},
		},
		Status: corev1.PodStatus{
			ContainerStatuses: []corev1.ContainerStatus{
				{Name: "app", RestartCount: 0},
			},
		},
	})
	analyzer := analysis.NewCELAnalyzer(k8sPods, "payments", nil, nil)
	analyzer.Now = func() time.Time { return fixedNow }

	r := &RolloutReconciler{
		Analyzer: analyzer,
		Clock:    clock.NewFake(fixedNow),
	}

	ro := &rolloutsv1alpha1.Rollout{
		ObjectMeta: metav1.ObjectMeta{Name: "checkout", Namespace: "payments"},
		Spec: rolloutsv1alpha1.RolloutSpec{
			Replicas: ptr.To(int32(2)),
			Strategy: rolloutsv1alpha1.RolloutStrategy{
				Type: "Canary",
				Canary: &rolloutsv1alpha1.CanaryStrategy{
					Steps: []rolloutsv1alpha1.CanaryStep{{SetWeight: 10}},
					Analysis: &rolloutsv1alpha1.RolloutAnalysis{
						Checks: []rolloutsv1alpha1.AnalysisCheck{
							{
								Name:        "Pod restarts",
								Type:        "podMetrics",
								Metric:      "restartRate",
								PodSelector: "app=checkout",
								Threshold:   "2",
							},
							{
								Name:        "Dry-run latency p99",
								Type:        "podMetrics",
								Metric:      "latencyP99",
								PodSelector: "app=checkout",
								Threshold:   "300",
								DryRun:      true,
							},
						},
					},
				},
			},
		},
		Status: rolloutsv1alpha1.RolloutStatus{
			CurrentStepIndex:    0,
			CurrentStepWeight:   10,
			StableRS:            "checkout-stable-111",
			StableReadyReplicas: 2,
		},
	}

	err := r.runAnalysis(context.Background(), ro, &core.SyncResult{Action: core.ActionStep})
	require.NoError(t, err)
	require.Len(t, ro.Status.DecisionReceipts, 1)
	require.Equal(t, rolloutsv1alpha1.RolloutDecisionAllowed, ro.Status.DecisionReceipts[0].Outcome)
	require.Equal(t, int32(2), ro.Status.DecisionReceipts[0].PassedChecks)
	require.Equal(t, int32(1), ro.Status.DecisionReceipts[0].DryRunChecks)
	require.Equal(t, rolloutsv1alpha1.RolloutAuthorityDryRun, ro.Status.DecisionReceipts[0].Checks[1].Authority)
}

package controller

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	k8sfake "k8s.io/client-go/kubernetes/fake"
	"k8s.io/utils/ptr"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	rolloutsv1alpha1 "github.com/benebsworth/paprika/api/rollouts/v1alpha1"
	"github.com/benebsworth/paprika/internal/analysis"
	"github.com/benebsworth/paprika/internal/clock"
	"github.com/benebsworth/paprika/internal/rollout/core"
	"github.com/benebsworth/paprika/internal/rollout/hash"
)

func bgPodTemplate(tag string) rolloutsv1alpha1.RolloutTemplate {
	return rolloutsv1alpha1.RolloutTemplateFromPodTemplate(corev1.PodTemplateSpec{
		ObjectMeta: metav1.ObjectMeta{Labels: map[string]string{"app": "shop", "version": tag}},
		Spec: corev1.PodSpec{
			Containers: []corev1.Container{{Name: "web", Image: "ghcr.io/paprikacd/shop:" + tag}},
		},
	})
}

func TestBlueGreenWorkflow_PrePromotionAnalysisGateAndFastSwitchback(t *testing.T) {
	scheme := runtime.NewScheme()
	require.NoError(t, corev1.AddToScheme(scheme))
	require.NoError(t, appsv1.AddToScheme(scheme))
	require.NoError(t, rolloutsv1alpha1.AddToScheme(scheme))

	clk := clock.NewFake(time.Date(2026, 12, 14, 12, 0, 0, 0, time.UTC))
	previewPod := &corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "shop-preview-pod-1",
			Namespace: "prod",
			Labels:    map[string]string{"app": "shop-preview"},
		},
		Status: corev1.PodStatus{
			ContainerStatuses: []corev1.ContainerStatus{{Name: "web", RestartCount: 5}},
		},
	}
	k8sPods := k8sfake.NewClientset(previewPod)
	analyzer := analysis.NewCELAnalyzer(k8sPods, "prod", nil, nil)
	analyzer.Now = func() time.Time { return clk.Now() }

	ro := &rolloutsv1alpha1.Rollout{
		ObjectMeta: metav1.ObjectMeta{
			Name:       "shop",
			Namespace:  "prod",
			Finalizers: []string{rolloutFinalizer},
		},
		Spec: rolloutsv1alpha1.RolloutSpec{
			Replicas: ptr.To(int32(2)),
			Strategy: rolloutsv1alpha1.RolloutStrategy{
				Type: "BlueGreen",
				BlueGreen: &rolloutsv1alpha1.BlueGreenStrategy{
					ActiveService:         "shop-active",
					PreviewService:        "shop-preview",
					AutoPromotionSeconds:  ptr.To(int32(30)),
					ScaleDownDelaySeconds: ptr.To(int32(60)),
					Analysis: &rolloutsv1alpha1.RolloutAnalysis{
						Checks: []rolloutsv1alpha1.AnalysisCheck{
							{
								Name:        "preview-restarts",
								Type:        "podMetrics",
								Metric:      "restartRate",
								PodSelector: "app=shop-preview",
								Threshold:   "1",
							},
						},
					},
				},
			},
			Template: bgPodTemplate("v1"),
		},
	}

	c := fake.NewClientBuilder().WithScheme(scheme).WithStatusSubresource(ro).WithObjects(ro).Build()
	rec := &RolloutReconciler{
		Client:   c,
		Scheme:   scheme,
		Clock:    clk,
		Analyzer: analyzer,
	}
	req := ctrl.Request{NamespacedName: types.NamespacedName{Namespace: "prod", Name: "shop"}}

	// Step 1: Create initial active RS (v1) and pin ActiveService selector to v1 hash.
	_, err := rec.Reconcile(t.Context(), req)
	require.NoError(t, err)
	require.NoError(t, c.Get(t.Context(), req.NamespacedName, ro))
	v1Hash := hash.Template(bgPodTemplate("v1").PodTemplateSpec())
	assert.Equal(t, "shop-active-"+v1Hash, ro.Status.StableRS)

	var activeSvc corev1.Service
	require.NoError(t, c.Get(t.Context(), client.ObjectKey{Namespace: "prod", Name: "shop-active"}, &activeSvc))
	assert.Equal(t, v1Hash, activeSvc.Spec.Selector["rollouts.paprika.io/revision"])

	// Mark v1 RS ready.
	var v1RS appsv1.ReplicaSet
	require.NoError(t, c.Get(t.Context(), client.ObjectKey{Namespace: "prod", Name: ro.Status.StableRS}, &v1RS))
	v1RS.Status.ReadyReplicas = 2
	require.NoError(t, c.Status().Update(t.Context(), &v1RS))

	// Step 2: Update template to v2 -> preview RS created, PreviewService pinned to v2 hash.
	ro.Spec.Template = bgPodTemplate("v2")
	require.NoError(t, c.Update(t.Context(), ro))
	_, err = rec.Reconcile(t.Context(), req)
	require.NoError(t, err)
	require.NoError(t, c.Get(t.Context(), req.NamespacedName, ro))
	v2Hash := hash.Template(bgPodTemplate("v2").PodTemplateSpec())
	assert.Equal(t, "shop-preview-"+v2Hash, ro.Status.CanaryRS)

	var previewSvc corev1.Service
	require.NoError(t, c.Get(t.Context(), client.ObjectKey{Namespace: "prod", Name: "shop-preview"}, &previewSvc))
	assert.Equal(t, v2Hash, previewSvc.Spec.Selector["rollouts.paprika.io/revision"])

	// Mark v2 preview RS ready so PreviewHealthyAt stamps.
	var v2PreviewRS appsv1.ReplicaSet
	require.NoError(t, c.Get(t.Context(), client.ObjectKey{Namespace: "prod", Name: ro.Status.CanaryRS}, &v2PreviewRS))
	v2PreviewRS.Status.ReadyReplicas = 2
	require.NoError(t, c.Status().Update(t.Context(), &v2PreviewRS))
	_, err = rec.Reconcile(t.Context(), req)
	require.NoError(t, err)

	// Step 3: Advance past AutoPromotionSeconds while preview pod restarts fail -> promotion MUST stay blocked!
	clk.Add(45 * time.Second)
	_, err = rec.Reconcile(t.Context(), req)
	require.NoError(t, err)
	require.NoError(t, c.Get(t.Context(), req.NamespacedName, ro))
	assert.Equal(t, rolloutsv1alpha1.RolloutPhaseDegraded, ro.Status.Phase)
	assert.Equal(t, "shop-active-"+v1Hash, ro.Status.StableRS, "Active RS must remain v1 when analysis fails")
	assert.Nil(t, ro.Status.PromotedAt)
	require.NoError(t, c.Get(t.Context(), client.ObjectKey{Namespace: "prod", Name: "shop-active"}, &activeSvc))
	assert.Equal(t, v1Hash, activeSvc.Spec.Selector["rollouts.paprika.io/revision"])

	// Step 4: Preview pod becomes healthy (0 restarts) -> auto-promotion cuts ActiveService over to v2!
	previewPod.Status.ContainerStatuses[0].RestartCount = 0
	_, err = k8sPods.CoreV1().Pods("prod").UpdateStatus(t.Context(), previewPod, metav1.UpdateOptions{})
	require.NoError(t, err)
	_, err = rec.Reconcile(t.Context(), req)
	require.NoError(t, err)
	require.NoError(t, c.Get(t.Context(), req.NamespacedName, ro))
	assert.Equal(t, "shop-active-"+v2Hash, ro.Status.StableRS)
	assert.Equal(t, "shop-active-"+v1Hash, ro.Status.PreviousActiveRS)
	assert.NotNil(t, ro.Status.PromotedAt)
	require.NoError(t, c.Get(t.Context(), client.ObjectKey{Namespace: "prod", Name: "shop-active"}, &activeSvc))
	assert.Equal(t, v2Hash, activeSvc.Spec.Selector["rollouts.paprika.io/revision"])

	// Step 5: Trigger Abort during ScaleDownDelaySeconds -> Fast Switchback flips ActiveService back to v1!
	ro.Annotations = map[string]string{core.AbortAnnotation: "true"}
	require.NoError(t, c.Update(t.Context(), ro))
	_, err = rec.Reconcile(t.Context(), req)
	require.NoError(t, err)
	require.NoError(t, c.Get(t.Context(), req.NamespacedName, ro))
	assert.Equal(t, rolloutsv1alpha1.RolloutPhaseAborted, ro.Status.Phase)
	assert.Equal(t, "shop-active-"+v1Hash, ro.Status.StableRS)
	assert.Empty(t, ro.Status.PreviousActiveRS)
	assert.Contains(t, ro.Status.Message, "Fast switchback")
	require.NoError(t, c.Get(t.Context(), client.ObjectKey{Namespace: "prod", Name: "shop-active"}, &activeSvc))
	assert.Equal(t, v1Hash, activeSvc.Spec.Selector["rollouts.paprika.io/revision"])
}

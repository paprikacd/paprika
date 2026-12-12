package pipelines

import (
	"testing"

	"github.com/stretchr/testify/require"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	paprikav1 "github.com/benebsworth/paprika/api/pipelines/v1alpha1"
	"github.com/benebsworth/paprika/internal/engine"
)

func buildBoundRollbackTestFixture(t *testing.T) (
	current *paprikav1.Release,
	target *paprikav1.Release,
	stage *paprikav1.Stage,
	snapCM *corev1.ConfigMap,
	binding *engine.RollbackBinding,
) {
	t.Helper()
	manifests := "apiVersion: v1\nkind: ConfigMap\nmetadata:\n  name: checkout-config\n  namespace: payments\ndata:\n  cfg: v1\n"
	current = &paprikav1.Release{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "rel-281",
			Namespace: "payments",
			UID:       types.UID("uid-281"),
			Labels:    map[string]string{engine.ApplicationNameLabelKey: "checkout"},
			Annotations: map[string]string{
				rollbackAnnotation: "1700000000",
			},
		},
		Spec: paprikav1.ReleaseSpec{
			Target:    "production",
			OnFailure: &paprikav1.FailureAction{Action: "rollback"},
		},
		Status: paprikav1.ReleaseStatus{
			Phase:                    paprikav1.ReleaseComplete,
			RenderedManifestSnapshot: "snap-281",
		},
	}
	target = &paprikav1.Release{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "rel-280",
			Namespace: "payments",
			UID:       types.UID("uid-280"),
			Labels:    map[string]string{engine.ApplicationNameLabelKey: "checkout"},
		},
		Spec: paprikav1.ReleaseSpec{Target: "production"},
		Status: paprikav1.ReleaseStatus{
			Phase:                    paprikav1.ReleaseComplete,
			RenderedManifestSnapshot: "snap-280",
		},
	}
	stage = &paprikav1.Stage{
		ObjectMeta: metav1.ObjectMeta{Name: "production", Namespace: "payments", UID: types.UID("uid-stage-prod")},
		Spec: paprikav1.StageSpec{
			Name:    "production",
			Ring:    2,
			Cluster: paprikav1.ClusterRef{Name: "mel-prod", Mode: paprikav1.ClusterModeInCluster},
		},
	}
	snapCM = &corev1.ConfigMap{
		ObjectMeta: metav1.ObjectMeta{Name: "snap-280", Namespace: "payments", UID: types.UID("uid-snap-280")},
		Data:       map[string]string{"manifests.yaml": manifests},
	}
	binding = &engine.RollbackBinding{
		CurrentRelease:    current.Name,
		CurrentReleaseUID: string(current.UID),
		RestoreRelease:    target.Name,
		RestoreReleaseUID: string(target.UID),
		SnapshotName:      snapCM.Name,
		SnapshotUID:       string(snapCM.UID),
		SnapshotHash:      engine.SnapshotManifestHash([]byte(manifests)),
		TargetStage:       stage.Name,
		TargetCluster:     "mel-prod",
		TargetConfigHash:  engine.TargetConfigFingerprint(stage, current),
		SelectionMode:     engine.RollbackSelectionController,
	}
	binding.PlanVersion = engine.ComputeRollbackPlanVersion(binding)
	raw, err := engine.MarshalRollbackBinding(binding)
	require.NoError(t, err)
	current.Annotations[engine.RollbackBindingAnnotation] = raw
	return current, target, stage, snapCM, binding
}

func newRollbackBindingTestClient(objs ...client.Object) client.Client {
	scheme := runtime.NewScheme()
	_ = corev1.AddToScheme(scheme)
	_ = paprikav1.AddToScheme(scheme)
	return fake.NewClientBuilder().
		WithScheme(scheme).
		WithObjects(objs...).
		WithStatusSubresource(&paprikav1.Release{}).
		Build()
}

func TestReleaseReconciler_BoundRollbackRejectsDeletedSnapshotAndChangedTarget(t *testing.T) {
	t.Parallel()

	t.Run("deleted snapshot blocks before apply and clears stale annotations", func(t *testing.T) {
		t.Parallel()
		current, target, stage, _, _ := buildBoundRollbackTestFixture(t)
		cl := newRollbackBindingTestClient(current, target, stage) // snapCM intentionally absent
		r := &ReleaseReconciler{client: cl}

		require.NoError(t, r.rollback(t.Context(), current))

		var updated paprikav1.Release
		require.NoError(t, cl.Get(t.Context(), client.ObjectKeyFromObject(current), &updated))
		require.Equal(t, paprikav1.ReleaseComplete, updated.Status.Phase, "must not mark RolledBack when binding failed")
		require.Empty(t, updated.Status.RolledBackTo)
		require.Empty(t, updated.Annotations[rollbackAnnotation])
		require.Empty(t, updated.Annotations[engine.RollbackBindingAnnotation])
		require.True(t, hasReleaseConditionTrue(updated.Status.Conditions, "RollbackBlocked"))
		require.Contains(t, updated.Status.Conditions[len(updated.Status.Conditions)-1].Message, "missing or deleted")
		require.False(t, r.shouldRollback(&updated), "blocked rollback must not re-trigger without fresh review")
	})

	t.Run("changed target routing blocks before apply", func(t *testing.T) {
		t.Parallel()
		current, target, stage, snapCM, _ := buildBoundRollbackTestFixture(t)
		stage.Spec.Cluster.Name = "syd-prod" // rerouted after plan review
		cl := newRollbackBindingTestClient(current, target, stage, snapCM)
		r := &ReleaseReconciler{client: cl}

		require.NoError(t, r.rollback(t.Context(), current))

		var updated paprikav1.Release
		require.NoError(t, cl.Get(t.Context(), client.ObjectKeyFromObject(current), &updated))
		require.Equal(t, paprikav1.ReleaseComplete, updated.Status.Phase)
		require.True(t, hasReleaseConditionTrue(updated.Status.Conditions, "RollbackBlocked"))
		require.Contains(t, updated.Status.Conditions[len(updated.Status.Conditions)-1].Message, "target routing or stage configuration")
	})

	t.Run("mutated snapshot payload blocks before apply on failed release without auto-loop", func(t *testing.T) {
		t.Parallel()
		current, target, stage, snapCM, _ := buildBoundRollbackTestFixture(t)
		current.Status.Phase = paprikav1.ReleaseFailed
		snapCM.Data["manifests.yaml"] += "# mutated\n"
		cl := newRollbackBindingTestClient(current, target, stage, snapCM)
		r := &ReleaseReconciler{client: cl}

		require.NoError(t, r.rollback(t.Context(), current))

		var updated paprikav1.Release
		require.NoError(t, cl.Get(t.Context(), client.ObjectKeyFromObject(current), &updated))
		require.Equal(t, paprikav1.ReleaseFailed, updated.Status.Phase)
		require.True(t, hasReleaseConditionTrue(updated.Status.Conditions, "RollbackBlocked"))
		require.Contains(t, updated.Status.Conditions[len(updated.Status.Conditions)-1].Message, "content changed")
		require.False(t, r.shouldRollback(&updated), "Failed release with RollbackBlocked must wait for fresh review")
	})
}

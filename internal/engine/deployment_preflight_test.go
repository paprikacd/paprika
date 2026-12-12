package engine

import (
	"testing"

	"github.com/stretchr/testify/require"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"

	clustersv1alpha1 "github.com/benebsworth/paprika/api/clusters/v1alpha1"
	pipelinesv1alpha1 "github.com/benebsworth/paprika/api/pipelines/v1alpha1"
)

func TestEvaluateTargetCapabilities_MixedEvidenceAndAgentLimits(t *testing.T) {
	t.Parallel()

	agentCaps := EvaluateTargetCapabilities(&TargetCapabilityInputs{
		ClusterMode:           clustersv1alpha1.ClusterModeAgent,
		IncludeAdmission:      true,
		CallerCanWrite:        true,
		HasVerificationChecks: true,
		HasRollout:            true,
		RequiredHookNames:     []string{"PreSync Job/db-migrate"},
	})
	require.Equal(t, CapabilitySupported, agentCaps.Apply.State)
	require.Equal(t, CapabilityUnsupported, agentCaps.Read.State)
	require.Equal(t, CapabilitySupported, agentCaps.Verification.State)
	require.Equal(t, CapabilityUnsupported, agentCaps.Hooks.State)
	require.Equal(t, CapabilityUnsupported, agentCaps.Rollout.State)
	require.Equal(t, CapabilityUnsupported, agentCaps.Admission.State)

	// Two admission passes must NEVER override an unsupported required hook.
	mixedCaps := EvaluateTargetCapabilities(&TargetCapabilityInputs{
		ClusterMode:           clustersv1alpha1.ClusterModeDirect,
		LiveReadClientPresent: true,
		IncludeAdmission:      true,
		CallerCanWrite:        true,
		HasVerificationChecks: true,
		AdmissionChecksPassed: 2,
		RequiredHookNames:     []string{"PreSync Job/db-migrate"},
	})
	mixedCaps.Hooks = PreflightCapabilityEntry{
		Operation: "hooks",
		State:     CapabilityUnsupported,
		Detail:    "Required hook unsupported on target.",
	}
	blockers := CollectPreflightBlockers(&mixedCaps, []PreflightHookSummary{{Kind: "Job", Name: "db-migrate", Phase: "PreSync"}}, 0, 0)
	require.Len(t, blockers, 1)
	require.Contains(t, blockers[0], "Required hook unsupported")

	// Read-only callers never run dryRun=All admission and see Not checked honestly.
	readOnlyCaps := EvaluateTargetCapabilities(&TargetCapabilityInputs{
		ClusterMode:           clustersv1alpha1.ClusterModeDirect,
		LiveReadClientPresent: true,
		IncludeAdmission:      true,
		CallerCanWrite:        false,
	})
	require.Equal(t, CapabilitySupported, readOnlyCaps.Read.State)
	require.Equal(t, CapabilityNotChecked, readOnlyCaps.Admission.State)
	require.Contains(t, readOnlyCaps.Admission.Detail, "Write authorization")
}

func TestPartitionPreflightManifestsAndPruneProtection(t *testing.T) {
	t.Parallel()

	raw := []byte(`apiVersion: apps/v1
kind: Deployment
metadata:
  name: checkout-api
  namespace: production
spec:
  replicas: 2
---
apiVersion: batch/v1
kind: Job
metadata:
  name: db-migrate
  namespace: production
  annotations:
    argocd.argoproj.io/hook: PreSync
    argocd.argoproj.io/hook-delete-policy: BeforeHookCreation
spec:
  template: {}
`)

	syncObjs, declaredHooks, err := PartitionPreflightManifests(raw, "production")
	require.NoError(t, err)
	require.Len(t, syncObjs, 1)
	require.Equal(t, "checkout-api", syncObjs[0].GetName())
	require.Len(t, declaredHooks, 1)
	require.Equal(t, "PreSync", declaredHooks[0].Phase)
	require.Equal(t, "db-migrate", declaredHooks[0].Name)

	// Prune disabled -> protected.
	svc := &unstructured.Unstructured{
		Object: map[string]any{
			"apiVersion": "v1",
			"kind":       "Service",
			"metadata":   map[string]any{"name": "checkout-legacy", "namespace": "production"},
		},
	}
	protected, reason := EvaluatePruneProtection(svc, "Service", false, &pipelinesv1alpha1.SyncOptions{Prune: false}, nil)
	require.True(t, protected)
	require.Contains(t, reason, "disabled")

	// Prune enabled & unprotected -> allowed as Proposed prune.
	protected, reason = EvaluatePruneProtection(svc, "Service", false, &pipelinesv1alpha1.SyncOptions{Prune: true}, []pipelinesv1alpha1.ManagementPolicy{pipelinesv1alpha1.ManagementPolicyAll})
	require.False(t, protected)
	require.Empty(t, reason)

	// Management policy excluding Prune -> protected.
	protected, reason = EvaluatePruneProtection(svc, "Service", false, &pipelinesv1alpha1.SyncOptions{Prune: true}, []pipelinesv1alpha1.ManagementPolicy{pipelinesv1alpha1.ManagementPolicyObserve, pipelinesv1alpha1.ManagementPolicyApply})
	require.True(t, protected)
	require.Contains(t, reason, "managementPolicies exclude Prune")

	// Annotation opt-out -> protected.
	svc.SetAnnotations(map[string]string{PruneAnnotationKey: "false"})
	protected, reason = EvaluatePruneProtection(svc, "Service", false, &pipelinesv1alpha1.SyncOptions{Prune: true}, nil)
	require.True(t, protected)
	require.Contains(t, reason, "paprika.io/prune")

	// Cluster-scoped non-allowlisted kind -> protected.
	cr := &unstructured.Unstructured{
		Object: map[string]any{"apiVersion": "v1", "kind": "Namespace", "metadata": map[string]any{"name": "legacy"}},
	}
	protected, reason = EvaluatePruneProtection(cr, "Namespace", true, &pipelinesv1alpha1.SyncOptions{Prune: true}, nil)
	require.True(t, protected)
	require.Contains(t, reason, "pruneClusterScopedKinds")
}

func TestComputePreflightPlanBinding_Deterministic(t *testing.T) {
	t.Parallel()

	app := &pipelinesv1alpha1.Application{
		ObjectMeta: metav1.ObjectMeta{Name: "checkout", Namespace: "payments"},
		Spec:       pipelinesv1alpha1.ApplicationSpec{SyncOptions: &pipelinesv1alpha1.SyncOptions{Prune: true}},
	}
	stage := &pipelinesv1alpha1.Stage{ObjectMeta: metav1.ObjectMeta{Name: "production"}}

	b1 := ComputePreflightPlanBinding([]byte("kind: Service\n"), app, stage, "fleet/mel-prod", "production", "v2.8.1")
	b2 := ComputePreflightPlanBinding([]byte("kind: Service\n"), app, stage, "fleet/mel-prod", "production", "v2.8.1")
	b3 := ComputePreflightPlanBinding([]byte("kind: ConfigMap\n"), app, stage, "fleet/mel-prod", "production", "v2.8.1")

	require.Equal(t, b1, b2)
	require.True(t, len(b1.PlanID) == len("pln-")+6)
	require.NotEqual(t, b1.ContentHash, b3.ContentHash)
	require.NotEqual(t, b1.PlanID, b3.PlanID)
}

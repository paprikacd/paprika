package engine

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"

	pipelinesv1alpha1 "github.com/benebsworth/paprika/api/pipelines/v1alpha1"
)

func TestRollbackCandidateSelection_MatchesControllerRules(t *testing.T) {
	t.Parallel()
	base := time.Date(2026, 11, 11, 10, 0, 0, 0, time.UTC)
	mk := func(name string, offset time.Duration, target string, phase pipelinesv1alpha1.ReleasePhase, snap string) pipelinesv1alpha1.Release {
		return pipelinesv1alpha1.Release{
			ObjectMeta: metav1.ObjectMeta{
				Name:              name,
				Namespace:         "payments",
				UID:               types.UID("uid-" + name),
				CreationTimestamp: metav1.Time{Time: base.Add(offset)},
			},
			Spec:   pipelinesv1alpha1.ReleaseSpec{Target: target},
			Status: pipelinesv1alpha1.ReleaseStatus{Phase: phase, RenderedManifestSnapshot: snap},
		}
	}

	current := mk("rel-281", 4*time.Hour, "production", pipelinesv1alpha1.ReleaseComplete, "snap-281")
	list := &pipelinesv1alpha1.ReleaseList{
		Items: []pipelinesv1alpha1.Release{
			current,
			mk("rel-280", 3*time.Hour, "production", pipelinesv1alpha1.ReleaseSuperseded, "snap-280"),
			mk("rel-279", 2*time.Hour, "production", pipelinesv1alpha1.ReleaseComplete, "snap-279"),
			mk("rel-278-failed", 3*time.Hour+30*time.Minute, "production", pipelinesv1alpha1.ReleaseFailed, "snap-278"),
			mk("rel-277-nosnap", 1*time.Hour, "production", pipelinesv1alpha1.ReleaseComplete, ""),
			mk("rel-other-stage", 3*time.Hour+45*time.Minute, "staging", pipelinesv1alpha1.ReleaseComplete, "snap-staging"),
		},
	}

	candidates := CollectRollbackCandidates(&current, list)
	require.Len(t, candidates, 2)
	require.Equal(t, "rel-280", candidates[0].Name)
	require.Equal(t, "rel-279", candidates[1].Name)

	selected := SelectControllerRollbackTarget(candidates)
	require.NotNil(t, selected)
	require.Equal(t, "rel-279", selected.Name, "Complete release preferred over newer Superseded")
}

func TestValidateRollbackBinding_DetectsAllTamperingAndDrift(t *testing.T) {
	t.Parallel()
	current := &pipelinesv1alpha1.Release{
		ObjectMeta: metav1.ObjectMeta{Name: "rel-281", Namespace: "payments", UID: "uid-281"},
		Spec:       pipelinesv1alpha1.ReleaseSpec{Target: "production"},
		Status:     pipelinesv1alpha1.ReleaseStatus{Phase: pipelinesv1alpha1.ReleaseComplete, RenderedManifestSnapshot: "snap-281"},
	}
	target := &pipelinesv1alpha1.Release{
		ObjectMeta: metav1.ObjectMeta{Name: "rel-280", Namespace: "payments", UID: "uid-280"},
		Spec:       pipelinesv1alpha1.ReleaseSpec{Target: "production"},
		Status:     pipelinesv1alpha1.ReleaseStatus{Phase: pipelinesv1alpha1.ReleaseComplete, RenderedManifestSnapshot: "snap-280"},
	}
	stage := &pipelinesv1alpha1.Stage{
		ObjectMeta: metav1.ObjectMeta{Name: "production", Namespace: "payments", UID: "uid-stage-prod"},
		Spec: pipelinesv1alpha1.StageSpec{
			Name:    "production",
			Ring:    2,
			Cluster: pipelinesv1alpha1.ClusterRef{Name: "mel-prod", Mode: pipelinesv1alpha1.ClusterModeDirect},
		},
	}
	manifests := "apiVersion: v1\nkind: ConfigMap\nmetadata:\n  name: checkout-config\ndata:\n  version: config-39\n"
	snapCM := &corev1.ConfigMap{
		ObjectMeta: metav1.ObjectMeta{Name: "snap-280", Namespace: "payments", UID: "uid-snap-280"},
		Data:       map[string]string{"manifests.yaml": manifests},
	}

	binding := &RollbackBinding{
		CurrentRelease:    current.Name,
		CurrentReleaseUID: string(current.UID),
		RestoreRelease:    target.Name,
		RestoreReleaseUID: string(target.UID),
		SnapshotName:      snapCM.Name,
		SnapshotUID:       string(snapCM.UID),
		SnapshotHash:      SnapshotManifestHash([]byte(manifests)),
		TargetStage:       stage.Name,
		TargetCluster:     "mel-prod",
		TargetConfigHash:  TargetConfigFingerprint(stage, current),
		SelectionMode:     RollbackSelectionController,
	}
	binding.PlanVersion = ComputeRollbackPlanVersion(binding)

	require.NoError(t, ValidateRollbackBinding(binding, current, target, snapCM, stage))

	// Snapshot deleted
	require.ErrorContains(t, ValidateRollbackBinding(binding, current, target, nil, stage), "missing or deleted")

	// Snapshot content mutated
	mutatedCM := snapCM.DeepCopy()
	mutatedCM.Data["manifests.yaml"] = manifests + "# tampered\n"
	require.ErrorContains(t, ValidateRollbackBinding(binding, current, target, mutatedCM, stage), "content changed")

	// Snapshot replaced with new UID
	replacedCM := snapCM.DeepCopy()
	replacedCM.UID = "uid-snap-new"
	require.ErrorContains(t, ValidateRollbackBinding(binding, current, target, replacedCM, stage), "was replaced")

	// Target cluster routing changed
	reroutedStage := stage.DeepCopy()
	reroutedStage.Spec.Cluster.Name = "syd-prod"
	require.ErrorContains(t, ValidateRollbackBinding(binding, current, target, snapCM, reroutedStage), "target routing or stage configuration")

	// Current release UID changed
	replacedCurrent := current.DeepCopy()
	replacedCurrent.UID = "uid-281-new"
	require.ErrorContains(t, ValidateRollbackBinding(binding, replacedCurrent, target, snapCM, stage), "current release identity changed")
}

func TestComputeRollbackResourceDelta_F24FixtureAndSecretRedaction(t *testing.T) {
	t.Parallel()
	currentYAML := `
apiVersion: apps/v1
kind: Deployment
metadata:
  name: checkout-api
  namespace: payments
spec:
  template:
    spec:
      containers:
        - name: api
          image: ghcr.io/acme/checkout@sha256:8ac491bf
---
apiVersion: v1
kind: ConfigMap
metadata:
  name: checkout-config
  namespace: payments
data:
  release: config-42
---
apiVersion: v1
kind: Service
metadata:
  name: checkout
  namespace: payments
spec:
  ports:
    - port: 80
---
apiVersion: v1
kind: Secret
metadata:
  name: checkout-creds
  namespace: payments
stringData:
  token: super-secret-v2
`
	restoreYAML := `
apiVersion: apps/v1
kind: Deployment
metadata:
  name: checkout-api
  namespace: payments
spec:
  template:
    spec:
      containers:
        - name: api
          image: ghcr.io/acme/checkout@sha256:45b2d120
---
apiVersion: v1
kind: ConfigMap
metadata:
  name: checkout-config
  namespace: payments
data:
  release: config-39
---
apiVersion: v1
kind: Service
metadata:
  name: checkout
  namespace: payments
spec:
  ports:
    - port: 80
---
apiVersion: v1
kind: Secret
metadata:
  name: checkout-creds
  namespace: payments
stringData:
  token: super-secret-v1
`

	changes, err := ComputeRollbackResourceDelta([]byte(currentYAML), []byte(restoreYAML))
	require.NoError(t, err)
	require.Len(t, changes, 4)

	byName := make(map[string]RollbackResourceChange, len(changes))
	for _, ch := range changes {
		byName[ch.Name] = ch
	}

	require.Equal(t, "modify", byName["checkout-api"].ChangeKind)
	require.Equal(t, "Image", byName["checkout-api"].FieldSummary)
	require.Equal(t, "ghcr.io/acme/checkout@sha256:8ac491bf", byName["checkout-api"].BeforeSummary)
	require.Equal(t, "ghcr.io/acme/checkout@sha256:45b2d120", byName["checkout-api"].AfterSummary)

	require.Equal(t, "modify", byName["checkout-config"].ChangeKind)
	require.Equal(t, "Config", byName["checkout-config"].FieldSummary)
	require.Equal(t, "config-42", byName["checkout-config"].BeforeSummary)
	require.Equal(t, "config-39", byName["checkout-config"].AfterSummary)

	require.Equal(t, "unchanged", byName["checkout"].ChangeKind)
	require.Equal(t, "Unchanged", byName["checkout"].Summary)

	require.Equal(t, "modify", byName["checkout-creds"].ChangeKind)
	require.Equal(t, "<redacted>", byName["checkout-creds"].BeforeSummary)
	require.NotContains(t, byName["checkout-creds"].Summary, "super-secret")
}

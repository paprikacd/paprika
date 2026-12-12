package pipelines

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	paprikav1 "github.com/benebsworth/paprika/api/pipelines/v1alpha1"
	"github.com/benebsworth/paprika/internal/source"
)

type mutableSourceRenderer struct {
	result    *source.ResolveResult
	resolved  []*paprikav1.Template
	renderErr error
}

func (m *mutableSourceRenderer) ResolveSource(_ context.Context, tmpl *paprikav1.Template) (*source.ResolveResult, error) {
	m.resolved = append(m.resolved, tmpl.DeepCopy())
	return m.result, nil
}

func (m *mutableSourceRenderer) Render(context.Context, *paprikav1.Template, map[string]string) ([]byte, error) {
	if m.renderErr != nil {
		return nil, m.renderErr
	}
	return []byte("apiVersion: v1\nkind: ConfigMap\nmetadata:\n  name: app-cm\n"), nil
}

func failedReleaseRecoveryApp(name string) *paprikav1.Application {
	return &paprikav1.Application{
		ObjectMeta: metav1.ObjectMeta{
			Name:      name,
			Namespace: "default",
			UID:       types.UID(name + "-uid"),
		},
		Spec: paprikav1.ApplicationSpec{
			Source: paprikav1.ApplicationSource{
				Type:         paprikav1.SourceTypeGit,
				RepoURL:      "https://github.com/example/service.git",
				Revision:     "main",
				Path:         "deploy/chart",
				PollInterval: "60s",
				FetchTTL:     "45s",
			},
			Stages: []paprikav1.ApplicationPromotionStage{
				{Name: "dev", Ring: 1},
			},
			SyncPolicy: paprikav1.SyncAuto,
		},
	}
}

func newRecoveryReconciler(t *testing.T, renderer *mutableSourceRenderer, objs ...client.Object) (*ApplicationReconciler, client.Client) {
	t.Helper()
	scheme := runtime.NewScheme()
	require.NoError(t, paprikav1.AddToScheme(scheme))
	c := fake.NewClientBuilder().
		WithScheme(scheme).
		WithObjects(objs...).
		WithStatusSubresource(&paprikav1.Application{}, &paprikav1.Release{}, &paprikav1.Stage{}, &paprikav1.Template{}).
		Build()
	r := &ApplicationReconciler{
		client:           c,
		Scheme:           scheme,
		TemplateRenderer: renderer,
		SourceResolveTTL: 30 * time.Second,
	}
	return r, c
}

func reconcileOnce(t *testing.T, r *ApplicationReconciler, c client.Client, key client.ObjectKey) (ctrl.Result, *paprikav1.Application) {
	t.Helper()
	res, err := r.Reconcile(context.Background(), ctrl.Request{NamespacedName: key})
	require.NoError(t, err)
	var stored paprikav1.Application
	require.NoError(t, c.Get(context.Background(), key, &stored))
	return res, &stored
}

// Reproduces #348: a branch-tracking Application whose Release failed to render
// (e.g. Helm parse error) must report synced=false, surface the Release error
// via RetryNeeded + LastReleaseError, keep polling the branch while Degraded,
// and supersede the broken Release as soon as a fixed commit lands.
func TestFailedReleaseRecovery_PollsTrackedBranchAndSupersedesOnFix(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	brokenSHA := "1111111111111111111111111111111111111111"
	fixedSHA := "2222222222222222222222222222222222222222"
	app := failedReleaseRecoveryApp("web-app")
	app.Status.SourceHash = brokenSHA + ":broken-chart-hash"
	app.Status.SourceRevision = brokenSHA

	renderer := &mutableSourceRenderer{
		result: &source.ResolveResult{Hash: brokenSHA + ":broken-chart-hash", Revision: brokenSHA},
	}
	r, c := newRecoveryReconciler(t, renderer, app)
	key := client.ObjectKeyFromObject(app)

	// Reconcile creates Template, Stage, and the initial Release pinned to brokenSHA.
	_, stored := reconcileOnce(t, r, c, key)
	require.Equal(t, paprikav1.ApplicationPromoting, stored.Status.Phase)
	brokenReleaseName := stored.Status.ReleaseRef
	require.NotEmpty(t, brokenReleaseName)

	// Simulate the Release controller failing with a Helm parse error.
	var brokenRel paprikav1.Release
	require.NoError(t, c.Get(ctx, client.ObjectKey{Namespace: app.Namespace, Name: brokenReleaseName}, &brokenRel))
	brokenRel.Status.Phase = paprikav1.ReleaseFailed
	brokenRel.Status.Conditions = []metav1.Condition{{
		Type:               "Failed",
		Status:             metav1.ConditionTrue,
		Reason:             "RenderFailed",
		Message:            "render manifests: parse error at (_helpers.tpl:174): unexpected EOF",
		LastTransitionTime: metav1.Now(),
	}}
	require.NoError(t, c.Status().Update(ctx, &brokenRel))

	// Application transitions to Degraded, reports Synced=false, and surfaces the
	// Release failure directly on Application status + RetryNeeded condition.
	_, stored = reconcileOnce(t, r, c, key)
	require.Equal(t, paprikav1.ApplicationDegraded, stored.Status.Phase)
	require.False(t, stored.Status.Synced, "a Degraded Application with a failed Release must not report synced=true")
	require.Contains(t, stored.Status.LastReleaseError, "_helpers.tpl:174")
	retryCond := meta.FindStatusCondition(stored.Status.Conditions, paprikav1.ConditionRetryNeeded)
	require.NotNil(t, retryCond)
	require.Equal(t, metav1.ConditionTrue, retryCond.Status)
	require.Contains(t, retryCond.Message, "_helpers.tpl:174")
	require.Contains(t, retryCond.Message, "paprika apps retry web-app")

	// While the broken commit is still at branch head, reconcile polls the branch,
	// stays parked in Degraded with synced=false, and requeues at pollInterval.
	res, stored := reconcileOnce(t, r, c, key)
	require.Equal(t, paprikav1.ApplicationDegraded, stored.Status.Phase)
	require.False(t, stored.Status.Synced)
	require.GreaterOrEqual(t, res.RequeueAfter, 30*time.Second, "Degraded app should requeue on steady-state poll interval")
	require.Equal(t, brokenReleaseName, stored.Status.ReleaseRef)
	require.NotEmpty(t, renderer.resolved, "Degraded app must poll source instead of freezing")

	// Now a fixed commit is pushed to the tracked branch. Expire the local cache
	// entry to simulate the next poll after SourceResolveTTL.
	renderer.result = &source.ResolveResult{Hash: fixedSHA + ":fixed-chart-hash", Revision: fixedSHA}
	r.SourceResolveTTL = 0

	_, stored = reconcileOnce(t, r, c, key)
	require.Equal(t, fixedSHA, stored.Status.SourceRevision, "poll must update status.sourceRevision to the fixed commit")
	require.Equal(t, paprikav1.ApplicationPending, stored.Status.Phase)
	require.Empty(t, stored.Status.ReleaseRef, "old broken release must be superseded and cleared")
	require.Empty(t, stored.Status.LastReleaseError)
	retryCond = meta.FindStatusCondition(stored.Status.Conditions, paprikav1.ConditionRetryNeeded)
	require.NotNil(t, retryCond)
	require.Equal(t, metav1.ConditionFalse, retryCond.Status)

	// Next reconcile creates a new Release pinned to fixedSHA.
	_, stored = reconcileOnce(t, r, c, key)
	require.Equal(t, paprikav1.ApplicationPromoting, stored.Status.Phase)
	fixedReleaseName := stored.Status.ReleaseRef
	require.NotEmpty(t, fixedReleaseName)
	require.NotEqual(t, brokenReleaseName, fixedReleaseName)

	var fixedRel paprikav1.Release
	require.NoError(t, c.Get(ctx, client.ObjectKey{Namespace: app.Namespace, Name: fixedReleaseName}, &fixedRel))
	require.Equal(t, fixedSHA, fixedRel.Annotations[sourceRevisionAnnotation])

	// Once the fixed Release completes, the Application recovers to Healthy with
	// Synced=true and AppliedRevision updated.
	fixedRel.Status.Phase = paprikav1.ReleaseComplete
	require.NoError(t, c.Status().Update(ctx, &fixedRel))
	_, stored = reconcileOnce(t, r, c, key)
	require.Equal(t, paprikav1.ApplicationHealthy, stored.Status.Phase)
	require.True(t, stored.Status.Synced)
	require.Equal(t, fixedSHA, stored.Status.Revision)
	require.Equal(t, fixedSHA, stored.Status.AppliedRevision)
	require.Empty(t, stored.Status.LastReleaseError)
}

// Reproduces #348 bullet 2: explicitly changing spec.source.revision to a fixed
// commit SHA while Degraded must re-resolve that SHA and start a fresh Release,
// even if the chart directory content hash matches.
func TestFailedReleaseRecovery_ExplicitRevisionPinUpdatesAndCreatesFreshRelease(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	brokenSHA := "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	fixedSHA := "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
	app := failedReleaseRecoveryApp("pinned-app")
	app.Status.Phase = paprikav1.ApplicationDegraded
	app.Status.SourceHash = brokenSHA + ":same-content-hash"
	app.Status.SourceRevision = brokenSHA

	brokenRelName := applicationReleaseName(app, &app.Spec.Stages[0])
	app.Status.ReleaseRef = brokenRelName
	brokenRel := &paprikav1.Release{
		ObjectMeta: metav1.ObjectMeta{
			Name:        brokenRelName,
			Namespace:   app.Namespace,
			Annotations: map[string]string{sourceHashAnnotation: app.Status.SourceHash, sourceRevisionAnnotation: brokenSHA},
		},
		Status: paprikav1.ReleaseStatus{
			Phase: paprikav1.ReleaseFailed,
			Conditions: []metav1.Condition{{
				Type: "Failed", Status: metav1.ConditionTrue, Reason: "RenderFailed",
				Message: "render manifests: broken chart", LastTransitionTime: metav1.Now(),
			}},
		},
	}
	renderer := &mutableSourceRenderer{
		result: &source.ResolveResult{Hash: fixedSHA + ":same-content-hash", Revision: fixedSHA},
	}
	r, c := newRecoveryReconciler(t, renderer, app, brokenRel)
	key := client.ObjectKeyFromObject(app)

	// Operator pins spec.source.revision directly to fixedSHA.
	var current paprikav1.Application
	require.NoError(t, c.Get(ctx, key, &current))
	current.Spec.Source.Revision = fixedSHA
	require.NoError(t, c.Update(ctx, &current))

	_, stored := reconcileOnce(t, r, c, key)
	require.Equal(t, fixedSHA, stored.Status.SourceRevision)
	require.Equal(t, paprikav1.ApplicationPending, stored.Status.Phase)
	require.Empty(t, stored.Status.ReleaseRef)

	var tmpl paprikav1.Template
	require.NoError(t, c.Get(ctx, client.ObjectKey{Namespace: app.Namespace, Name: app.Name + "-template"}, &tmpl))
	require.Equal(t, fixedSHA, tmpl.Spec.Git.Revision)
}

// Reproduces #348 bullet 3: deleting a failed Release while Degraded must
// force-refresh the source before recreating a Release so it does not re-pin
// the stale broken commit.
func TestFailedReleaseRecovery_DeletedFailedReleaseRefreshesSourceBeforeRecreating(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	brokenSHA := "cccccccccccccccccccccccccccccccccccccccc"
	fixedSHA := "dddddddddddddddddddddddddddddddddddddddd"
	app := failedReleaseRecoveryApp("deleted-rel-app")
	app.Status.Phase = paprikav1.ApplicationDegraded
	app.Status.SourceHash = brokenSHA + ":broken-hash"
	app.Status.SourceRevision = brokenSHA
	app.Status.ReleaseRef = "deleted-rel-app-release-old"

	renderer := &mutableSourceRenderer{
		result: &source.ResolveResult{Hash: fixedSHA + ":fixed-hash", Revision: fixedSHA},
	}
	r, c := newRecoveryReconciler(t, renderer, app)
	key := client.ObjectKeyFromObject(app)

	// ReleaseRef points to a Release that has already been deleted.
	_, stored := reconcileOnce(t, r, c, key)
	require.Equal(t, fixedSHA, stored.Status.SourceRevision, "deleting a failed release must re-resolve source before recreating")
	require.Equal(t, paprikav1.ApplicationPending, stored.Status.Phase)
	require.Empty(t, stored.Status.ReleaseRef)
	require.NotEmpty(t, renderer.resolved)
	require.Empty(t, renderer.resolved[0].Spec.Git.FetchTTL, "force-refresh must bypass FetchTTL")

	_, stored = reconcileOnce(t, r, c, key)
	require.Equal(t, paprikav1.ApplicationPromoting, stored.Status.Phase)
	var created paprikav1.Release
	require.NoError(t, c.Get(ctx, client.ObjectKey{Namespace: app.Namespace, Name: stored.Status.ReleaseRef}, &created))
	require.Equal(t, fixedSHA, created.Annotations[sourceRevisionAnnotation])
}

// Reproduces #349: retrying a failed first release (including one whose
// SourceHash was initially empty) via paprika.io/sync + paprika.io/manual-sync
// (as set by `paprika apps retry`) force-refreshes source and creates a fresh Release.
func TestFailedReleaseRecovery_ManualRetryRefreshesSourceAndCreatesNewRelease(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	fixedSHA := "eeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeee"
	app := failedReleaseRecoveryApp("first-fail-app")
	app.Status.Phase = paprikav1.ApplicationDegraded
	app.Status.ReleaseRef = stableApplicationReleaseName(app.Name)
	app.Annotations = map[string]string{
		syncAnnotation:       "retry-1",
		manualSyncAnnotation: "retry-1",
	}
	failedFirst := &paprikav1.Release{
		ObjectMeta: metav1.ObjectMeta{
			Name:      app.Status.ReleaseRef,
			Namespace: app.Namespace,
		},
		Status: paprikav1.ReleaseStatus{
			Phase: paprikav1.ReleaseFailed,
			Conditions: []metav1.Condition{{
				Type: "Failed", Status: metav1.ConditionTrue, Reason: "FirstRolloutFailed",
				Message: "pod failed to start", LastTransitionTime: metav1.Now(),
			}},
		},
	}
	renderer := &mutableSourceRenderer{
		result: &source.ResolveResult{Hash: fixedSHA + ":first-good-hash", Revision: fixedSHA},
	}
	r, c := newRecoveryReconciler(t, renderer, app, failedFirst)
	key := client.ObjectKeyFromObject(app)

	_, stored := reconcileOnce(t, r, c, key)
	require.Equal(t, fixedSHA, stored.Status.SourceRevision)
	require.Equal(t, paprikav1.ApplicationPending, stored.Status.Phase)
	require.Empty(t, stored.Status.ReleaseRef, "failed first release must be superseded for the newly resolved source")
	require.NotEmpty(t, renderer.resolved)
	require.Empty(t, renderer.resolved[0].Spec.Git.FetchTTL, "retry must bypass FetchTTL")

	_, stored = reconcileOnce(t, r, c, key)
	require.Equal(t, paprikav1.ApplicationPromoting, stored.Status.Phase)
	require.NotEqual(t, failedFirst.Name, stored.Status.ReleaseRef)

	var nextRel paprikav1.Release
	require.NoError(t, c.Get(ctx, client.ObjectKey{Namespace: app.Namespace, Name: stored.Status.ReleaseRef}, &nextRel))
	require.Equal(t, fixedSHA, nextRel.Annotations[sourceRevisionAnnotation])
}

// Reproduces #350: patching spec.parameters while a newer Release fails to
// render must keep status.appliedRevision and status.appliedParameters on the
// last successfully completed Release, separately from desired spec.parameters
// and status.sourceRevision, while surfacing status.lastReleaseError so tooling
// can fail fast.
func TestAppliedRevisionAndParametersRemainSeparateFromDesiredDuringFailedRelease(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	goodSHA := "1010101010101010101010101010101010101010"
	badSHA := "2020202020202020202020202020202020202020"
	fixedSHA := "3030303030303030303030303030303030303030"

	app := failedReleaseRecoveryApp("knative-svc")
	app.Spec.Parameters = map[string]string{
		"image.digest": "sha256:oldgood",
		"replicas":     "2",
	}
	app.Status.SourceHash = goodSHA + ":v1-hash"
	app.Status.SourceRevision = goodSHA

	renderer := &mutableSourceRenderer{
		result: &source.ResolveResult{Hash: goodSHA + ":v1-hash", Revision: goodSHA},
	}
	r, c := newRecoveryReconciler(t, renderer, app)
	r.SourceResolveTTL = 0
	key := client.ObjectKeyFromObject(app)

	// 1. Deploy and complete release v1 cleanly.
	_, stored := reconcileOnce(t, r, c, key)
	v1RelName := stored.Status.ReleaseRef
	var v1Rel paprikav1.Release
	require.NoError(t, c.Get(ctx, client.ObjectKey{Namespace: app.Namespace, Name: v1RelName}, &v1Rel))
	v1Rel.Status.Phase = paprikav1.ReleaseComplete
	require.NoError(t, c.Status().Update(ctx, &v1Rel))

	_, stored = reconcileOnce(t, r, c, key)
	require.Equal(t, paprikav1.ApplicationHealthy, stored.Status.Phase)
	require.True(t, stored.Status.Synced)
	require.Equal(t, goodSHA, stored.Status.AppliedRevision)
	require.Equal(t, map[string]string{
		"image.digest": "sha256:oldgood",
		"replicas":     "2",
	}, stored.Status.AppliedParameters)

	// 2. Patch spec.parameters[image.digest] to a new digest while the tracked
	// branch holds a broken chart commit.
	var patched paprikav1.Application
	require.NoError(t, c.Get(ctx, key, &patched))
	patched.Spec.Parameters["image.digest"] = "sha256:newpending"
	require.NoError(t, c.Update(ctx, &patched))
	renderer.result = &source.ResolveResult{Hash: badSHA + ":broken-v2-hash", Revision: badSHA}

	_, stored = reconcileOnce(t, r, c, key) // detects source change -> Pending
	require.Equal(t, paprikav1.ApplicationPending, stored.Status.Phase)
	_, stored = reconcileOnce(t, r, c, key) // creates v2 Release
	v2RelName := stored.Status.ReleaseRef
	require.NotEqual(t, v1RelName, v2RelName)

	var v2Rel paprikav1.Release
	require.NoError(t, c.Get(ctx, client.ObjectKey{Namespace: app.Namespace, Name: v2RelName}, &v2Rel))
	v2Rel.Status.Phase = paprikav1.ReleaseFailed
	v2Rel.Status.Conditions = []metav1.Condition{{
		Type: "Failed", Status: metav1.ConditionTrue, Reason: "RenderFailed",
		Message: "render manifests: template error in knative-service.yaml", LastTransitionTime: metav1.Now(),
	}}
	require.NoError(t, c.Status().Update(ctx, &v2Rel))

	// Application must still report the v1 applied revision/parameters while
	// desired spec.parameters carries the new digest and LastReleaseError
	// explains the render failure immediately.
	_, stored = reconcileOnce(t, r, c, key)
	require.Equal(t, paprikav1.ApplicationDegraded, stored.Status.Phase)
	require.False(t, stored.Status.Synced)
	require.Equal(t, "sha256:newpending", stored.Spec.Parameters["image.digest"])
	require.Equal(t, badSHA, stored.Status.SourceRevision)
	require.Equal(t, goodSHA, stored.Status.AppliedRevision, "appliedRevision must stay on the last completed release")
	require.Equal(t, "sha256:oldgood", stored.Status.AppliedParameters["image.digest"], "appliedParameters must stay on the last completed release")
	require.Contains(t, stored.Status.LastReleaseError, "template error in knative-service.yaml")

	// 3. Fix lands on the branch -> v3 succeeds -> appliedRevision & appliedParameters update!
	renderer.result = &source.ResolveResult{Hash: fixedSHA + ":fixed-v3-hash", Revision: fixedSHA}
	_, stored = reconcileOnce(t, r, c, key) // supersedes v2 -> Pending
	require.Equal(t, paprikav1.ApplicationPending, stored.Status.Phase)
	_, stored = reconcileOnce(t, r, c, key) // creates v3
	v3RelName := stored.Status.ReleaseRef
	var v3Rel paprikav1.Release
	require.NoError(t, c.Get(ctx, client.ObjectKey{Namespace: app.Namespace, Name: v3RelName}, &v3Rel))
	v3Rel.Status.Phase = paprikav1.ReleaseComplete
	require.NoError(t, c.Status().Update(ctx, &v3Rel))

	_, stored = reconcileOnce(t, r, c, key)
	require.Equal(t, paprikav1.ApplicationHealthy, stored.Status.Phase)
	require.True(t, stored.Status.Synced)
	require.Equal(t, fixedSHA, stored.Status.AppliedRevision)
	require.Equal(t, "sha256:newpending", stored.Status.AppliedParameters["image.digest"])
	require.Empty(t, stored.Status.LastReleaseError)
}

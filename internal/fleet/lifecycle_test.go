package fleet

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	pipelinesv1alpha1 "github.com/benebsworth/paprika/api/pipelines/v1alpha1"
	rolloutsv1alpha1 "github.com/benebsworth/paprika/api/rollouts/v1alpha1"
)

const (
	na      = LifecycleStateNotApplicable
	pending = LifecycleStatePending
	running = LifecycleStateRunning
	blocked = LifecycleStateBlocked
	done    = LifecycleStateSucceeded
	failed  = LifecycleStateFailed
	unknown = LifecycleStateUnknown
)

func lifecycleApp(phase pipelinesv1alpha1.ApplicationPhase, reason string, buildSteps ...string) *pipelinesv1alpha1.Application {
	app := &pipelinesv1alpha1.Application{ObjectMeta: metav1.ObjectMeta{Namespace: "shop", Name: "cart"}}
	app.Status.Phase = phase
	app.Status.SourceRevision = "8f3c1d2a9b7e6f5041d2c3b4a5968778695a4b3c"
	app.Status.ReleaseRef = "cart-1"
	if reason != "" {
		app.Status.Conditions = []metav1.Condition{{Type: string(phase), Status: metav1.ConditionTrue, Reason: reason}}
	}
	if len(buildSteps) > 0 {
		app.Spec.Build = &pipelinesv1alpha1.ApplicationBuildSpec{}
		for _, name := range buildSteps {
			app.Spec.Build.Steps = append(app.Spec.Build.Steps, pipelinesv1alpha1.ApplicationBuildStep{Name: name})
		}
	}
	return app
}

func lifecycleRelease(phase pipelinesv1alpha1.ReleasePhase, change ...func(*pipelinesv1alpha1.Release)) *pipelinesv1alpha1.Release {
	release := &pipelinesv1alpha1.Release{ObjectMeta: metav1.ObjectMeta{Namespace: "shop", Name: "cart-1"}}
	release.Status.Phase = phase
	release.Status.RenderedManifestSnapshot = "cart-1-manifests"
	for _, apply := range change {
		apply(release)
	}
	return release
}

func unrendered(r *pipelinesv1alpha1.Release) { r.Status.RenderedManifestSnapshot = "" }

func withCondition(conditionType string) func(*pipelinesv1alpha1.Release) {
	return func(r *pipelinesv1alpha1.Release) {
		r.Status.Conditions = append(r.Status.Conditions, metav1.Condition{Type: conditionType, Status: metav1.ConditionTrue})
	}
}

func withRollout(phase rolloutsv1alpha1.RolloutPhase, release *pipelinesv1alpha1.Release) LifecycleRecords {
	release.Status.RolloutRef = "cart-1-rollout"
	rollout := &rolloutsv1alpha1.Rollout{ObjectMeta: metav1.ObjectMeta{Namespace: "shop", Name: "cart-1-rollout"}}
	rollout.Status.Phase = phase
	return LifecycleRecords{Release: release, Rollout: rollout}
}

func TestDeriveLifecycleFollowsTheRelease(t *testing.T) {
	t.Parallel()

	promoting := pipelinesv1alpha1.ApplicationPromoting
	degraded := pipelinesv1alpha1.ApplicationDegraded
	for name, test := range map[string]struct {
		app     *pipelinesv1alpha1.Application
		records LifecycleRecords
		want    LifecycleVector
		detail  map[int]string
	}{
		"rendering": {
			app:     lifecycleApp(promoting, ""),
			records: LifecycleRecords{Release: lifecycleRelease(pipelinesv1alpha1.ReleasePromoting, unrendered)},
			want:    LifecycleVector{done, na, na, running, pending, pending},
			detail:  map[int]string{LifecycleSource: "Revision 8f3c1d2"},
		},
		"applying": {
			app:     lifecycleApp(promoting, ""),
			records: LifecycleRecords{Release: lifecycleRelease(pipelinesv1alpha1.ReleasePromoting)},
			want:    LifecycleVector{done, na, na, done, running, pending},
		},
		"held for an approval": {
			app:     lifecycleApp(promoting, ""),
			records: LifecycleRecords{Release: lifecycleRelease(pipelinesv1alpha1.ReleaseAwaitingApproval, unrendered)},
			want:    LifecycleVector{done, na, na, pending, blocked, pending},
			detail:  map[int]string{LifecycleDeploy: "Waiting for an approval"},
		},
		"canary": {
			app: lifecycleApp(pipelinesv1alpha1.ApplicationCanarying, ""),
			records: LifecycleRecords{Release: lifecycleRelease(pipelinesv1alpha1.ReleaseCanarying, func(r *pipelinesv1alpha1.Release) {
				r.Status.CanaryWeight = 25
			})},
			want:   LifecycleVector{done, na, na, done, running, pending},
			detail: map[int]string{LifecycleDeploy: "25% of traffic"},
		},
		"paused rollout": {
			app:     lifecycleApp(pipelinesv1alpha1.ApplicationCanarying, ""),
			records: withRollout(rolloutsv1alpha1.RolloutPhasePaused, lifecycleRelease(pipelinesv1alpha1.ReleaseCanarying)),
			want:    LifecycleVector{done, na, na, done, blocked, pending},
		},
		"complete with checks": {
			app: lifecycleApp(pipelinesv1alpha1.ApplicationHealthy, ""),
			records: LifecycleRecords{Release: lifecycleRelease(pipelinesv1alpha1.ReleaseComplete, func(r *pipelinesv1alpha1.Release) {
				r.Spec.Verify = []pipelinesv1alpha1.GateConfig{{Type: "http"}, {Type: "http"}}
			})},
			want:   LifecycleVector{done, na, na, done, done, done},
			detail: map[int]string{LifecycleVerify: "2 checks passed"},
		},
		"complete with nothing to check it": {
			app:     lifecycleApp(pipelinesv1alpha1.ApplicationHealthy, ""),
			records: LifecycleRecords{Release: lifecycleRelease(pipelinesv1alpha1.ReleaseComplete)},
			want:    LifecycleVector{done, na, na, done, done, na},
		},
		"manifests that arrive ready": {
			app: lifecycleApp(promoting, ""),
			records: LifecycleRecords{Release: lifecycleRelease(pipelinesv1alpha1.ReleasePromoting, unrendered, func(r *pipelinesv1alpha1.Release) {
				r.Spec.ManifestSource = &pipelinesv1alpha1.ManifestSource{}
			})},
			want: LifecycleVector{done, na, na, na, running, pending},
		},
		"failed to render": {
			app:     lifecycleApp(degraded, "ReleaseFailed"),
			records: LifecycleRecords{Release: lifecycleRelease(pipelinesv1alpha1.ReleaseFailed, unrendered, withCondition("Failed"))},
			want:    LifecycleVector{done, na, na, failed, pending, pending},
		},
		"failed to apply": {
			app:     lifecycleApp(degraded, "ReleaseFailed"),
			records: LifecycleRecords{Release: lifecycleRelease(pipelinesv1alpha1.ReleaseFailed, withCondition("Failed"))},
			want:    LifecycleVector{done, na, na, done, failed, pending},
		},
		"turned down": {
			app:     lifecycleApp(degraded, "ReleaseFailed"),
			records: LifecycleRecords{Release: lifecycleRelease(pipelinesv1alpha1.ReleaseFailed, unrendered)},
			want:    LifecycleVector{done, na, na, pending, failed, pending},
		},
		"failed canary": {
			app:     lifecycleApp(degraded, "ReleaseFailed"),
			records: LifecycleRecords{Release: lifecycleRelease(pipelinesv1alpha1.ReleaseFailed, withCondition("CanaryFailed"))},
			want:    LifecycleVector{done, na, na, done, failed, pending},
		},
		"failed check": {
			app:     lifecycleApp(degraded, "ReleaseFailed"),
			records: LifecycleRecords{Release: lifecycleRelease(pipelinesv1alpha1.ReleaseFailed)},
			want:    LifecycleVector{done, na, na, done, done, failed},
		},
		"failed check after a healthy rollout": {
			app:     lifecycleApp(degraded, "ReleaseFailed"),
			records: withRollout(rolloutsv1alpha1.RolloutPhaseHealthy, lifecycleRelease(pipelinesv1alpha1.ReleaseFailed)),
			want:    LifecycleVector{done, na, na, done, done, failed},
		},
		"sent back": {
			app: lifecycleApp(pipelinesv1alpha1.ApplicationRolledBack, "ReleaseRolledBack"),
			records: LifecycleRecords{Release: lifecycleRelease(pipelinesv1alpha1.ReleaseRolledBack, func(r *pipelinesv1alpha1.Release) {
				r.Status.RolledBackTo = "cart-0"
			})},
			want:   LifecycleVector{done, na, na, done, failed, pending},
			detail: map[int]string{LifecycleDeploy: "Sent back to cart-0"},
		},
		"a new version waits while the last one is complete": {
			app:     lifecycleApp(pipelinesv1alpha1.ApplicationPending, "AwaitingManualSync"),
			records: LifecycleRecords{Release: lifecycleRelease(pipelinesv1alpha1.ReleaseComplete)},
			want:    LifecycleVector{done, na, na, pending, blocked, pending},
			detail:  map[int]string{LifecycleDeploy: "Waiting for someone to sync it"},
		},
		"release that can't be read": {
			app:  lifecycleApp(promoting, ""),
			want: LifecycleVector{done, na, na, unknown, unknown, unknown},
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			test.records.Application = test.app
			steps := DeriveLifecycle(test.records)
			assert.Equal(t, test.want, steps.Vector())
			for step, detail := range test.detail {
				assert.Equal(t, detail, steps[step].Detail)
			}
		})
	}
}

func TestDeriveLifecycleSplitsTheBuildFromItsTests(t *testing.T) {
	t.Parallel()

	at := time.Date(2026, 12, 25, 6, 0, 0, 0, time.UTC)
	status := func(name string, phase pipelinesv1alpha1.StepPhase, from, to int) pipelinesv1alpha1.StepStatus {
		s := pipelinesv1alpha1.StepStatus{Name: name, Phase: phase}
		if from >= 0 {
			s.StartedAt = &metav1.Time{Time: at.Add(time.Duration(from) * time.Minute)}
		}
		if to >= 0 {
			s.CompletedAt = &metav1.Time{Time: at.Add(time.Duration(to) * time.Minute)}
		}
		return s
	}
	pipeline := func(phase pipelinesv1alpha1.PipelinePhase, statuses ...pipelinesv1alpha1.StepStatus) *pipelinesv1alpha1.Pipeline {
		p := &pipelinesv1alpha1.Pipeline{ObjectMeta: metav1.ObjectMeta{Namespace: "shop", Name: "cart-build"}}
		p.Status.Phase = phase
		p.Status.StepStatuses = statuses
		for _, name := range []string{"compile", "unit-tests", "push-image"} {
			p.Spec.Steps = append(p.Spec.Steps, pipelinesv1alpha1.PipelineStep{Name: name})
		}
		return p
	}
	building := lifecycleApp(pipelinesv1alpha1.ApplicationBuilding, "PipelineRunning", "compile", "unit-tests", "push-image")
	stopped := lifecycleApp(pipelinesv1alpha1.ApplicationFailed, "PipelineFailed", "compile", "unit-tests", "push-image")
	complete := lifecycleRelease(pipelinesv1alpha1.ReleaseComplete)

	steps := DeriveLifecycle(LifecycleRecords{Application: building, Release: complete, Pipeline: pipeline(
		pipelinesv1alpha1.PipelineRunning,
		status("compile", pipelinesv1alpha1.StepSucceeded, 0, 3),
		status("unit-tests", pipelinesv1alpha1.StepRunning, 3, -1),
	)})
	// The release on record is the last version's, so the steps after the build
	// are still to come.
	assert.Equal(t, LifecycleVector{done, running, running, pending, pending, pending}, steps.Vector())
	assert.Equal(t, "1 of 2 steps done", steps[LifecycleBuild].Detail)
	assert.True(t, steps[LifecycleBuild].FinishedAt.IsZero())
	assert.Equal(t, "cart-build", steps[LifecycleTest].Reference.Name)

	steps = DeriveLifecycle(LifecycleRecords{Application: stopped, Release: complete, Pipeline: pipeline(
		pipelinesv1alpha1.PipelineFailed,
		status("compile", pipelinesv1alpha1.StepSucceeded, 0, 3),
		status("unit-tests", pipelinesv1alpha1.StepFailed, 3, 5),
	)})
	assert.Equal(t, LifecycleVector{done, pending, failed, pending, pending, pending}, steps.Vector())
	assert.Equal(t, "Stopped at unit-tests", steps[LifecycleTest].Detail)
	assert.Equal(t, 2*time.Minute, steps[LifecycleTest].FinishedAt.Sub(steps[LifecycleTest].StartedAt))

	// Without the Pipeline, nothing says which part of the build it was.
	steps = DeriveLifecycle(LifecycleRecords{Application: stopped, Release: complete})
	assert.Equal(t, LifecycleVector{done, failed, unknown, pending, pending, pending}, steps.Vector())

	released := lifecycleApp(pipelinesv1alpha1.ApplicationHealthy, "", "compile", "unit-tests", "push-image")
	released.Status.Health = pipelinesv1alpha1.HealthHealthy
	for _, p := range []*pipelinesv1alpha1.Pipeline{nil, pipeline(pipelinesv1alpha1.PipelineSucceeded)} {
		steps = DeriveLifecycle(LifecycleRecords{Application: released, Release: complete, Pipeline: p})
		assert.Equal(t, LifecycleVector{done, done, done, done, done, done}, steps.Vector())
	}
}

func TestDeriveLifecycleKnowsATestStepByItsName(t *testing.T) {
	t.Parallel()
	for name, want := range map[string]bool{
		"test": true, "unit-tests": true, "go_test": true, "E2E": true, "lint": true,
		"build": false, "latest-image": false, "contest": false, "attest": false,
	} {
		assert.Equal(t, want, namesATest(name), name)
	}
}

func TestShortRevision(t *testing.T) {
	t.Parallel()
	require.Equal(t, "8f3c1d2", shortRevision("8f3c1d2a9b7e6f5041d2c3b4a5968778695a4b3c"))
	require.Equal(t, "1.24.0-rc.1", shortRevision("1.24.0-rc.1"))
	require.Equal(t, "ab12cd3", shortRevision("sha256:ab12cd34ab12cd34ab12cd34ab12cd34"))
}

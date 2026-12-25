package fleet

import (
	"strconv"
	"strings"
	"time"

	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"

	pipelinesv1alpha1 "github.com/benebsworth/paprika/api/pipelines/v1alpha1"
	rolloutsv1alpha1 "github.com/benebsworth/paprika/api/rollouts/v1alpha1"
)

// LifecycleState is the state of one step on an application's way from its
// source to a checked release. The values match LifecyclePhaseState on the wire.
type LifecycleState uint8

// LifecycleState values.
const (
	LifecycleStateUnspecified   LifecycleState = 0
	LifecycleStateNotApplicable LifecycleState = 1
	LifecycleStatePending       LifecycleState = 2
	LifecycleStateRunning       LifecycleState = 3
	LifecycleStateBlocked       LifecycleState = 4
	LifecycleStateSucceeded     LifecycleState = 5
	LifecycleStateFailed        LifecycleState = 6
	LifecycleStateUnknown       LifecycleState = 7
)

// The six steps, by their place in a LifecycleVector.
const (
	LifecycleSource = iota
	LifecycleBuild
	LifecycleTest
	LifecycleRender
	LifecycleDeploy
	LifecycleVerify
	lifecycleSteps
)

// LifecycleVector is the state of each step, in order. The zero value means the
// steps were not read.
type LifecycleVector [lifecycleSteps]LifecycleState

// LifecycleStep is one step with what explains it.
type LifecycleStep struct {
	State      LifecycleState
	StartedAt  time.Time
	FinishedAt time.Time
	// Detail says why the step is where it is, in the console's own words.
	Detail string
	// Reference is the record the step was read from, when there is one.
	Reference     types.NamespacedName
	ReferenceKind string
}

// Lifecycle is every step of one application, in order.
type Lifecycle [lifecycleSteps]LifecycleStep

// Vector returns the states alone.
func (l *Lifecycle) Vector() LifecycleVector {
	var vector LifecycleVector
	for i := range l {
		vector[i] = l[i].State
	}
	return vector
}

// LifecycleRecords are the records an application's steps are read from. Every
// one but the Application may be missing: a build without its Pipeline is read
// from what the Application says of it, which can't tell a failed test from a
// failed build.
type LifecycleRecords struct {
	Application *pipelinesv1alpha1.Application
	Pipeline    *pipelinesv1alpha1.Pipeline
	Release     *pipelinesv1alpha1.Release
	Rollout     *rolloutsv1alpha1.Rollout
}

// DeriveLifecycle works out how far an application's current version has come.
// It reads only what the controllers recorded and never guesses a result: a
// step nothing reports on is Unknown.
func DeriveLifecycle(records LifecycleRecords) Lifecycle {
	var steps Lifecycle
	app := records.Application
	if app == nil {
		for i := range steps {
			steps[i].State = LifecycleStateUnknown
		}
		return steps
	}

	steps[LifecycleSource] = sourceStep(app)
	steps[LifecycleBuild], steps[LifecycleTest] = buildSteps(app, records.Pipeline)
	if !stepsLeadOn(steps[LifecycleSource], steps[LifecycleBuild], steps[LifecycleTest]) {
		// The release on record belongs to the version before this one.
		for i := LifecycleRender; i <= LifecycleVerify; i++ {
			steps[i].State = LifecycleStatePending
		}
		return steps
	}
	steps[LifecycleRender], steps[LifecycleDeploy], steps[LifecycleVerify] = releaseSteps(records)
	return steps
}

func stepsLeadOn(steps ...LifecycleStep) bool {
	for i := range steps {
		if steps[i].State != LifecycleStateSucceeded && steps[i].State != LifecycleStateNotApplicable {
			return false
		}
	}
	return true
}

func sourceStep(app *pipelinesv1alpha1.Application) LifecycleStep {
	switch phaseReason(app) {
	case "TemplateReconciliationFailed", "InvalidInlineArtifact":
		return LifecycleStep{State: LifecycleStateFailed, Detail: "The source could not be read"}
	}
	switch {
	case app.Status.SourceRevision != "":
		return LifecycleStep{State: LifecycleStateSucceeded, Detail: "Revision " + shortRevision(app.Status.SourceRevision)}
	case app.Status.SourceHash != "", app.Status.ReleaseRef != "":
		return LifecycleStep{State: LifecycleStateSucceeded}
	default:
		return LifecycleStep{State: LifecycleStatePending}
	}
}

// buildSteps splits an application's build in two: the steps that are named as
// tests, and the rest. A Pipeline doesn't type its steps, so the name is all
// there is to go by.
//
//nolint:cyclop // the split and the two places it is read from belong together.
func buildSteps(app *pipelinesv1alpha1.Application, pipeline *pipelinesv1alpha1.Pipeline) (build, test LifecycleStep) {
	unbuilt := LifecycleStep{State: LifecycleStateNotApplicable, Detail: "Paprika doesn't build it"}
	untested := LifecycleStep{State: LifecycleStateNotApplicable, Detail: "Its build has no test step"}
	if app.Spec.Build == nil || len(app.Spec.Build.Steps) == 0 {
		untested.Detail = "Paprika doesn't test it"
		return unbuilt, untested
	}
	var building, testing int
	for i := range app.Spec.Build.Steps {
		if namesATest(app.Spec.Build.Steps[i].Name) {
			testing++
		} else {
			building++
		}
	}

	if pipeline != nil {
		build = pipelineSteps(pipeline, func(name string) bool { return !namesATest(name) })
		test = pipelineSteps(pipeline, namesATest)
	} else {
		build = LifecycleStep{State: buildStateFromApplication(app)}
		test = build
		// The Application doesn't say which of its build's steps is running or
		// failed, only that one is.
		if building > 0 && build.State != LifecycleStateSucceeded && build.State != LifecycleStatePending {
			test.State = LifecycleStateUnknown
		}
	}
	if building == 0 {
		build = LifecycleStep{State: LifecycleStateNotApplicable, Detail: "It only runs tests"}
	}
	if testing == 0 {
		test = untested
	}
	return build, test
}

func buildStateFromApplication(app *pipelinesv1alpha1.Application) LifecycleState {
	switch {
	case app.Status.Phase == pipelinesv1alpha1.ApplicationBuilding:
		return LifecycleStateRunning
	case phaseReason(app) == "PipelineFailed":
		return LifecycleStateFailed
	case app.Status.ReleaseRef != "":
		return LifecycleStateSucceeded
	default:
		return LifecycleStatePending
	}
}

// pipelineSteps rolls the pipeline steps that match up into one.
//
//nolint:cyclop // one branch per step phase and per pipeline phase that decides.
func pipelineSteps(pipeline *pipelinesv1alpha1.Pipeline, match func(string) bool) LifecycleStep {
	step := LifecycleStep{
		Reference:     types.NamespacedName{Namespace: pipeline.Namespace, Name: pipeline.Name},
		ReferenceKind: "Pipeline",
	}
	var total, done, running int
	var failed []string
	for i := range pipeline.Spec.Steps {
		if match(pipeline.Spec.Steps[i].Name) {
			total++
		}
	}
	for i := range pipeline.Status.StepStatuses {
		status := &pipeline.Status.StepStatuses[i]
		if !match(status.Name) {
			continue
		}
		switch status.Phase {
		case pipelinesv1alpha1.StepSucceeded, pipelinesv1alpha1.StepSkipped:
			done++
		case pipelinesv1alpha1.StepRunning:
			running++
		case pipelinesv1alpha1.StepFailed, pipelinesv1alpha1.StepCancelled:
			failed = append(failed, status.Name)
		case pipelinesv1alpha1.StepPending:
		}
		if at := status.StartedAt; at != nil && (step.StartedAt.IsZero() || at.Time.Before(step.StartedAt)) {
			step.StartedAt = at.Time
		}
		if at := status.CompletedAt; at != nil && at.After(step.FinishedAt) {
			step.FinishedAt = at.Time
		}
	}

	switch {
	case len(failed) > 0:
		step.State = LifecycleStateFailed
		step.Detail = "Stopped at " + strings.Join(failed, ", ")
		return step
	case total > 0 && done >= total, pipeline.Status.Phase == pipelinesv1alpha1.PipelineSucceeded:
		step.State = LifecycleStateSucceeded
		return step
	}
	// Not finished yet, so the last completed step says nothing about the end.
	step.FinishedAt = time.Time{}
	switch {
	case running > 0, done > 0 && pipeline.Status.Phase == pipelinesv1alpha1.PipelineRunning:
		step.State = LifecycleStateRunning
		step.Detail = strconv.Itoa(done) + " of " + strconv.Itoa(total) + " steps done"
	default:
		step.State = LifecycleStatePending
	}
	return step
}

// testWords are the words that mark a build step as a test when its name has one.
var testWords = map[string]bool{
	"test": true, "tests": true, "testing": true, "unittest": true, "unittests": true,
	"e2e": true, "integration": true, "lint": true, "vet": true, "check": true, "checks": true,
}

func namesATest(step string) bool {
	for _, word := range strings.FieldsFunc(strings.ToLower(step), func(r rune) bool {
		return (r < 'a' || r > 'z') && (r < '0' || r > '9')
	}) {
		if testWords[word] {
			return true
		}
	}
	return false
}

// releaseSteps reads rendering, deploying and verifying off the release.
//
//nolint:cyclop // one branch per release phase, each naming where the release is.
func releaseSteps(records LifecycleRecords) (render, deploy, verify LifecycleStep) {
	app, release := records.Application, records.Release
	render.State, deploy.State, verify.State = LifecycleStatePending, LifecycleStatePending, LifecycleStatePending

	// What stops the next release from starting outranks the one before it.
	if state, detail := waitingToRelease(app); state != LifecycleStateUnspecified {
		deploy.State, deploy.Detail = state, detail
		return render, deploy, verify
	}
	if release == nil {
		if app.Status.ReleaseRef != "" {
			render.State, deploy.State, verify.State = LifecycleStateUnknown, LifecycleStateUnknown, LifecycleStateUnknown
		}
		return render, deploy, verify
	}

	deploy.Reference = types.NamespacedName{Namespace: release.Namespace, Name: release.Name}
	deploy.ReferenceKind = "Release"
	if records.Rollout != nil {
		deploy.Reference = types.NamespacedName{Namespace: records.Rollout.Namespace, Name: records.Rollout.Name}
		deploy.ReferenceKind = "Rollout"
	}

	inline := release.Spec.ManifestSource != nil
	switch {
	case inline:
		render.State, render.Detail = LifecycleStateNotApplicable, "Its manifests arrive ready"
	case release.Status.RenderedManifestSnapshot != "":
		render.State = LifecycleStateSucceeded
	}
	rendered := inline || release.Status.RenderedManifestSnapshot != ""

	switch release.Status.Phase {
	case pipelinesv1alpha1.ReleasePromoting:
		if rendered {
			deploy.State = LifecycleStateRunning
		} else {
			render.State = LifecycleStateRunning
		}
	case pipelinesv1alpha1.ReleaseAwaitingApproval:
		deploy.State, deploy.Detail = LifecycleStateBlocked, "Waiting for an approval"
	case pipelinesv1alpha1.ReleaseCanarying:
		deploy.State, deploy.Detail = canaryingStep(release, records.Rollout)
	case pipelinesv1alpha1.ReleaseVerifying:
		deploy.State, verify.State = LifecycleStateSucceeded, LifecycleStateRunning
	case pipelinesv1alpha1.ReleaseComplete:
		deploy.State = LifecycleStateSucceeded
		verify.State, verify.Detail = verifiedStep(app, release)
		if render.State == LifecycleStatePending {
			render.State = LifecycleStateSucceeded
		}
	case pipelinesv1alpha1.ReleaseFailed:
		failedSteps(release, records.Rollout, rendered, &render, &deploy, &verify)
	case pipelinesv1alpha1.ReleaseRolledBack:
		deploy.State, deploy.Detail = LifecycleStateFailed, "Sent back to the version before it"
		if release.Status.RolledBackTo != "" {
			deploy.Detail = "Sent back to " + release.Status.RolledBackTo
		}
	case pipelinesv1alpha1.ReleaseSuperseded:
		deploy.State, deploy.Detail = LifecycleStatePending, "A newer release takes its place"
	case pipelinesv1alpha1.ReleasePending:
	}
	return render, deploy, verify
}

// waitingToRelease reports what keeps the application's next release from being
// created, or an unspecified state when nothing does.
func waitingToRelease(app *pipelinesv1alpha1.Application) (state LifecycleState, detail string) {
	if app.Status.Phase == pipelinesv1alpha1.ApplicationFailed {
		// A failed release makes the application Degraded. Failed is what the
		// application itself could not do.
		return LifecycleStateFailed, "The release could not be created"
	}
	if app.Status.Phase == pipelinesv1alpha1.ApplicationPending {
		switch phaseReason(app) {
		case "AwaitingManualSync":
			return LifecycleStateBlocked, "Waiting for someone to sync it"
		case "SyncWindowBlocked":
			return LifecycleStateBlocked, "Waiting for its sync window"
		case "AwaitingPromotion":
			return LifecycleStateBlocked, "Waiting for the release it follows"
		case "AwaitingInlineRelease":
			return LifecycleStatePending, "Waiting for its manifests to be sent"
		case "ManagementPolicyRefused", "ManagementPolicyUnresolved":
			return LifecycleStateBlocked, "Its cluster doesn't allow changes from here"
		}
	}
	return LifecycleStateUnspecified, ""
}

func canaryingStep(release *pipelinesv1alpha1.Release, rollout *rolloutsv1alpha1.Rollout) (state LifecycleState, detail string) {
	if rollout == nil {
		if release.Status.RolloutRef != "" {
			return LifecycleStateRunning, ""
		}
		return LifecycleStateRunning, strconv.Itoa(release.Status.CanaryWeight) + "% of traffic"
	}
	switch rollout.Status.Phase {
	case rolloutsv1alpha1.RolloutPhasePaused:
		return LifecycleStateBlocked, "The rollout is paused"
	case rolloutsv1alpha1.RolloutPhaseFailed, rolloutsv1alpha1.RolloutPhaseDegraded,
		rolloutsv1alpha1.RolloutPhaseAborted, rolloutsv1alpha1.RolloutPhaseRolledBack:
		return LifecycleStateFailed, "The rollout stopped"
	case rolloutsv1alpha1.RolloutPhasePending, rolloutsv1alpha1.RolloutPhaseProgressing, rolloutsv1alpha1.RolloutPhaseHealthy:
	}
	return LifecycleStateRunning, ""
}

// verifiedStep reads what a finished release was checked by: the checks set for
// its releases, or without any, the application's own health since.
func verifiedStep(app *pipelinesv1alpha1.Application, release *pipelinesv1alpha1.Release) (state LifecycleState, detail string) {
	switch count := len(release.Spec.Verify); {
	case count == 1:
		return LifecycleStateSucceeded, "1 check passed"
	case count > 1:
		return LifecycleStateSucceeded, strconv.Itoa(count) + " checks passed"
	}
	switch app.Status.Health {
	case pipelinesv1alpha1.HealthHealthy:
		return LifecycleStateSucceeded, "Everything it runs is healthy"
	case pipelinesv1alpha1.HealthDegraded:
		return LifecycleStateFailed, "Something it runs is not healthy"
	case pipelinesv1alpha1.HealthProgressing:
		return LifecycleStateRunning, "Waiting for everything it runs to be ready"
	case pipelinesv1alpha1.HealthUnknown:
	}
	return LifecycleStateNotApplicable, "Nothing checks its releases"
}

// failedSteps places a failed release's failure on the step it stopped at. The
// controller records why a promotion or a canary failed as a condition, and
// records none when a verification check did.
//
//nolint:cyclop // one branch per way a release can fail.
func failedSteps(release *pipelinesv1alpha1.Release, rollout *rolloutsv1alpha1.Rollout, rendered bool, render, deploy, verify *LifecycleStep) {
	recorded := meta.IsStatusConditionTrue(release.Status.Conditions, "Failed")
	canary := meta.IsStatusConditionTrue(release.Status.Conditions, "CanaryFailed") ||
		meta.IsStatusConditionTrue(release.Status.Conditions, "CanaryPromotionFailed") ||
		release.Status.RolloutRef != "" && (rollout == nil || rollout.Status.Phase != rolloutsv1alpha1.RolloutPhaseHealthy)
	switch {
	case canary:
		if render.State == LifecycleStatePending {
			render.State = LifecycleStateSucceeded
		}
		deploy.State, deploy.Detail = LifecycleStateFailed, "It stopped before it reached everyone"
	case recorded && !rendered:
		render.State, render.Detail = LifecycleStateFailed, "Its manifests could not be made ready"
	case recorded:
		deploy.State, deploy.Detail = LifecycleStateFailed, "Its manifests could not be applied"
	case !rendered:
		deploy.State, deploy.Detail = LifecycleStateFailed, "It was turned down before it was deployed"
	default:
		deploy.State = LifecycleStateSucceeded
		verify.State, verify.Detail = LifecycleStateFailed, "A check failed"
	}
}

// phaseReason returns why the application is in its current phase, as the
// controller recorded it.
func phaseReason(app *pipelinesv1alpha1.Application) string {
	condition := meta.FindStatusCondition(app.Status.Conditions, string(app.Status.Phase))
	if condition == nil || condition.Status != metav1.ConditionTrue {
		return ""
	}
	return condition.Reason
}

// shortRevision shortens a commit hash and leaves a chart version or tag alone.
func shortRevision(revision string) string {
	const short, longVersion = 7, 32
	bare := strings.TrimPrefix(revision, "sha256:")
	if len(bare) >= longVersion && strings.Trim(bare, "0123456789abcdef") == "" {
		return bare[:short]
	}
	if len(revision) > longVersion {
		return revision[:longVersion]
	}
	return revision
}

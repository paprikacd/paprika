// Package canary implements the Canary rollout strategy.
package canary

import (
	"context"
	"errors"
	"fmt"
	"strings"

	corev1 "k8s.io/api/core/v1"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	rolloutsv1alpha1 "github.com/benebsworth/paprika/api/rollouts/v1alpha1"
	"github.com/benebsworth/paprika/internal/rollout/core"
	"github.com/benebsworth/paprika/internal/rollout/hash"
)

// Strategy implements a canary rollout.
type Strategy struct {
	cfg *rolloutsv1alpha1.CanaryStrategy
}

// NewStrategy creates a new Canary strategy.
func NewStrategy(cfg *rolloutsv1alpha1.CanaryStrategy) *Strategy {
	return &Strategy{cfg: cfg}
}

// Type returns the strategy type.
func (s *Strategy) Type() string { return "Canary" }

// Cleanup is a no-op for the Canary strategy.
func (s *Strategy) Cleanup(_ context.Context, _ *rolloutsv1alpha1.Rollout) error {
	return nil
}

// Sync computes the desired ReplicaSets for a canary rollout.
func (s *Strategy) Sync(_ context.Context, ro *rolloutsv1alpha1.Rollout, status *rolloutsv1alpha1.RolloutStatus, in core.SyncInputs) (*core.SyncResult, error) {
	if s.cfg == nil || len(s.cfg.Steps) == 0 {
		return nil, errors.New("canary strategy requires at least one step")
	}

	desiredReplicas := int32(1)
	if ro.Spec.Replicas != nil {
		desiredReplicas = *ro.Spec.Replicas
	}
	hash := hash.Template(ro.Spec.Template.PodTemplateSpec())

	if status.StableRS == "" {
		return &core.SyncResult{
			Phase:   rolloutsv1alpha1.RolloutPhaseProgressing,
			Action:  core.ActionCreateStable,
			Message: "Creating stable ReplicaSet",
			ReplicaSets: []core.ReplicaSetAction{
				makeStableRS(ro, hash, desiredReplicas),
			},
		}, nil
	}

	if core.IsAborted(ro, status) {
		return core.AbortResult(ro, status, hashFromRSName(status.StableRS), desiredReplicas), nil
	}

	stableHash := hashFromRSName(status.StableRS)
	if res := s.startVersion(ro, status, hash, stableHash, desiredReplicas); res != nil {
		return res, nil
	}

	// Advance AT MOST ONE step per reconcile. A no-duration step advances
	// immediately (its weight gets applied via the action list below, and the
	// next reconcile moves on). A duration step stamps CurrentStepStartedAt
	// (once) and waits. The one-step-per-reconcile cadence lets the controller
	// observe each step's weight in metrics and lets traffic routers settle.
	//
	// An operator's promote skips what is left of the current step's wait.
	promoted := core.PromoteRequested(ro)
	if !promoted && in.PrePromotionAnalysis.Status != core.AnalysisGateNotConfigured &&
		in.PrePromotionAnalysis.Status != core.AnalysisGatePassed {
		return s.hold(ro, status, in, hash, stableHash, desiredReplicas), nil
	}
	s.advance(status, in, promoted)

	if status.CurrentStepIndex >= int32(len(s.cfg.Steps)) {
		return finish(ro, hash, stableHash, desiredReplicas, in, promoted), nil
	}

	return &core.SyncResult{
		Phase:          rolloutsv1alpha1.RolloutPhaseProgressing,
		Action:         core.ActionStep,
		Message:        fmt.Sprintf("Canary step %d at weight %d", status.CurrentStepIndex, s.cfg.Steps[status.CurrentStepIndex].SetWeight),
		ReplicaSets:    s.stepReplicaSets(ro, status, hash, stableHash, desiredReplicas),
		PromoteHandled: promoted,
	}, nil
}

// hold keeps a canary at its current step while the step's checks fail or can't
// run yet. The canary keeps its pods and its traffic, so the checks can be run
// again, and a pass lets it go on. An operator can promote past them or abort.
func (s *Strategy) hold(ro *rolloutsv1alpha1.Rollout, status *rolloutsv1alpha1.RolloutStatus, in core.SyncInputs, hash, stableHash string, desiredReplicas int32) *core.SyncResult {
	result := &core.SyncResult{
		Phase:       rolloutsv1alpha1.RolloutPhasePaused,
		Action:      core.ActionPause,
		Message:     fmt.Sprintf("Canary step %d is waiting for its checks", status.CurrentStepIndex),
		ReplicaSets: s.stepReplicaSets(ro, status, hash, stableHash, desiredReplicas),
	}
	if in.PrePromotionAnalysis.Status == core.AnalysisGateFailed {
		result.Phase = rolloutsv1alpha1.RolloutPhaseDegraded
		result.Message = fmt.Sprintf("Canary held at step %d: its checks failed", status.CurrentStepIndex)
	}
	if detail := strings.TrimSpace(in.PrePromotionAnalysis.Message); detail != "" {
		result.Message += ": " + detail
	}
	return result
}

// stepReplicaSets sizes the stable and canary ReplicaSets for the current step.
func (s *Strategy) stepReplicaSets(ro *rolloutsv1alpha1.Rollout, status *rolloutsv1alpha1.RolloutStatus, hash, stableHash string, desiredReplicas int32) []core.ReplicaSetAction {
	step := s.cfg.Steps[status.CurrentStepIndex]
	// The controller routes traffic by this weight right after Sync, so it has
	// to be the weight of the step the ReplicaSets below are sized for.
	status.CurrentStepWeight = step.SetWeight
	stableWeight := 100 - step.SetWeight
	if stableWeight < 0 {
		stableWeight = 0
	}

	stableReplicas := desiredReplicas * stableWeight / 100
	canaryReplicas := desiredReplicas - stableReplicas
	if canaryReplicas < 1 {
		canaryReplicas = 1
	}

	return []core.ReplicaSetAction{
		makeStableRS(ro, stableHash, stableReplicas),
		makeCanaryRS(ro, hash, canaryReplicas),
	}
}

// startVersion begins the canary for a version that has none yet, or returns
// nil when the canary on record already runs the desired template. The canary
// ReplicaSet and the step index outlive a finished rollout, so without this a
// second version would start past its last step and go straight to everyone.
func (s *Strategy) startVersion(ro *rolloutsv1alpha1.Rollout, status *rolloutsv1alpha1.RolloutStatus, hash, stableHash string, desiredReplicas int32) *core.SyncResult {
	previous := ""
	if status.CanaryRS != "" && status.CanaryRS != status.StableRS {
		previous = hashFromRSName(status.CanaryRS)
	}
	if previous == hash || (previous == "" && hash == stableHash) {
		return nil
	}

	// The template went back to the version everyone already has. There is
	// nothing to roll out, only a canary to take away.
	if hash == stableHash {
		status.CurrentStepIndex = int32(len(s.cfg.Steps))
		status.CurrentStepStartedAt = nil
		return &core.SyncResult{
			Phase:   rolloutsv1alpha1.RolloutPhaseHealthy,
			Action:  core.ActionComplete,
			Message: "Stable ReplicaSet matches desired template",
			ReplicaSets: []core.ReplicaSetAction{
				makeStableRS(ro, hash, desiredReplicas),
			},
			PromoteHandled: true,
		}
	}

	status.CurrentStepIndex = 0
	status.CurrentStepStartedAt = nil
	// No traffic until the first step sizes and routes the new canary.
	status.CurrentStepWeight = 0
	actions := []core.ReplicaSetAction{
		makeStableRS(ro, stableHash, desiredReplicas),
	}
	if previous != "" {
		actions = append(actions, retiredCanaryRS(ro, status.CanaryRS, previous))
	}
	return &core.SyncResult{
		Phase:       rolloutsv1alpha1.RolloutPhaseProgressing,
		Action:      core.ActionStep,
		Message:     "Creating canary ReplicaSet",
		ReplicaSets: append(actions, makeCanaryRS(ro, hash, desiredReplicas)),
	}
}

// advance moves status on by at most one step: at once when promoted or when
// the step has no wait, otherwise when its wait is over.
func (s *Strategy) advance(status *rolloutsv1alpha1.RolloutStatus, in core.SyncInputs, promoted bool) {
	if status.CurrentStepIndex >= int32(len(s.cfg.Steps)) {
		return
	}
	step := s.cfg.Steps[status.CurrentStepIndex]
	switch {
	case promoted, step.Duration == nil || step.Duration.Duration <= 0:
		// CurrentStepStartedAt stays nil so the next step's logic re-enters
		// cleanly.
		status.CurrentStepIndex++
		status.CurrentStepStartedAt = nil
	case status.CurrentStepStartedAt == nil:
		now := metav1.NewTime(in.Now())
		status.CurrentStepStartedAt = &now
	case in.Now().Sub(status.CurrentStepStartedAt.Time) >= step.Duration.Duration:
		status.CurrentStepIndex++
		status.CurrentStepStartedAt = nil
	}
}

// finish takes a canary that is past its last step to everyone. The stable
// ReplicaSet is brought up on the new version first, and the rollout is only
// complete, with traffic moved and the old pods retired, once it is ready.
func finish(ro *rolloutsv1alpha1.Rollout, hash, stableHash string, desiredReplicas int32, in core.SyncInputs, promoted bool) *core.SyncResult {
	result := &core.SyncResult{
		Phase:   rolloutsv1alpha1.RolloutPhaseProgressing,
		Action:  core.ActionPromote,
		Message: "Promoting canary to stable",
		ReplicaSets: []core.ReplicaSetAction{
			makeStableRS(ro, hash, desiredReplicas),
		},
		PromoteHandled: promoted,
	}
	if stableHash != hash {
		return result
	}
	if in.StableReadyReplicas < desiredReplicas {
		result.Message = fmt.Sprintf("Promoting canary to stable: %d of %d pods ready", in.StableReadyReplicas, desiredReplicas)
		return result
	}
	result.Phase = rolloutsv1alpha1.RolloutPhaseHealthy
	result.Action = core.ActionComplete
	result.Message = "Canary promoted; stable ReplicaSet matches desired template"
	result.PromoteHandled = true
	return result
}

func makeStableRS(ro *rolloutsv1alpha1.Rollout, hash string, replicas int32) core.ReplicaSetAction {
	return core.ReplicaSetAction{
		Name:     ro.Name + "-stable-" + hash,
		Replicas: replicas,
		Template: ro.Spec.Template.PodTemplateSpec(),
		Labels: map[string]string{
			"rollouts.paprika.io/stable":   "true",
			"rollouts.paprika.io/revision": hash,
			"rollouts.paprika.io/rollout":  ro.Name,
		},
	}
}

func makeCanaryRS(ro *rolloutsv1alpha1.Rollout, hash string, replicas int32) core.ReplicaSetAction {
	return core.ReplicaSetAction{
		Name:     ro.Name + "-canary-" + hash,
		Replicas: replicas,
		Template: ro.Spec.Template.PodTemplateSpec(),
		Labels: map[string]string{
			"rollouts.paprika.io/canary":   "true",
			"rollouts.paprika.io/revision": hash,
			"rollouts.paprika.io/rollout":  ro.Name,
		},
	}
}

// retiredCanaryRS scales away the canary of a version that was replaced before
// it reached everyone. It keeps no canary label, so status moves on to the new one.
func retiredCanaryRS(ro *rolloutsv1alpha1.Rollout, name, hash string) core.ReplicaSetAction {
	return core.ReplicaSetAction{
		Name:     name,
		Replicas: 0,
		Template: nil,
		Labels: map[string]string{
			"rollouts.paprika.io/revision": hash,
			"rollouts.paprika.io/rollout":  ro.Name,
		},
	}
}

func hashFromRSName(name string) string {
	for _, prefix := range []string{"-stable-", "-canary-"} {
		if idx := strings.LastIndex(name, prefix); idx >= 0 {
			return name[idx+len(prefix):]
		}
	}
	if idx := strings.LastIndex(name, "-"); idx >= 0 {
		return name[idx+1:]
	}
	return ""
}

// EmptyTemplate returns a minimal PodTemplateSpec for tests.
func EmptyTemplate(name string) *corev1.PodTemplateSpec {
	return &corev1.PodTemplateSpec{
		ObjectMeta: metav1.ObjectMeta{Labels: map[string]string{"app": name}},
		Spec: corev1.PodSpec{
			Containers: []corev1.Container{{Name: "app", Image: "nginx"}},
		},
	}
}

package core

import (
	"fmt"
	"strings"

	rolloutsv1alpha1 "github.com/benebsworth/paprika/api/rollouts/v1alpha1"
	"github.com/benebsworth/paprika/internal/rollout/hash"
)

// SideBySide drives the strategies that run one new version next to the stable
// one until an operator promotes it: A/B tests and mirrors. They differ in who
// reaches the new version, which the controller's traffic routing decides, and
// share how a version starts, is promoted and is finished.
type SideBySide struct {
	// CanaryReplicas is the size of the new version while it runs beside stable.
	CanaryReplicas int32
	// Running describes the rollout while the new version waits for a promote.
	Running string
}

// Sync computes the desired ReplicaSets for the rollout's current template.
func (s SideBySide) Sync(ro *rolloutsv1alpha1.Rollout, status *rolloutsv1alpha1.RolloutStatus, in SyncInputs) *SyncResult {
	replicas := DesiredReplicas(ro)
	desired := hash.Template(ro.Spec.Template.PodTemplateSpec())

	if status.StableRS == "" {
		return &SyncResult{
			Phase:       rolloutsv1alpha1.RolloutPhaseProgressing,
			Action:      ActionCreateStable,
			Message:     "Creating stable ReplicaSet",
			ReplicaSets: []ReplicaSetAction{sideBySideReplicaSet(ro, "stable", desired, replicas)},
		}
	}

	stable := revisionOf(status.StableRS)
	if IsAborted(ro, status) {
		return AbortResult(ro, status, stable, replicas)
	}

	// Everyone has the desired version, or is about to: there is nothing to run
	// beside it, only what it replaced to take away once its pods are ready.
	if desired == stable {
		return s.finish(ro, desired, replicas, in)
	}

	previous := ""
	if status.CanaryRS != "" {
		previous = revisionOf(status.CanaryRS)
	}
	if previous != desired {
		return s.start(ro, status.CanaryRS, previous, stable, desired, replicas)
	}

	if PromoteRequested(ro) {
		return &SyncResult{
			Phase:          rolloutsv1alpha1.RolloutPhaseProgressing,
			Action:         ActionPromote,
			Message:        "Promoting canary to stable",
			ReplicaSets:    []ReplicaSetAction{sideBySideReplicaSet(ro, "stable", desired, replicas)},
			PromoteHandled: true,
		}
	}

	return &SyncResult{
		Phase:   rolloutsv1alpha1.RolloutPhasePaused,
		Action:  ActionPause,
		Message: s.Running,
		ReplicaSets: []ReplicaSetAction{
			sideBySideReplicaSet(ro, "stable", stable, replicas),
			sideBySideReplicaSet(ro, "canary", desired, s.CanaryReplicas),
		},
	}
}

// start brings a new version up beside the stable one, in place of any earlier
// version that was still waiting for its promote. A promote that was left over
// was meant for that earlier version, so it is dropped with it.
func (s SideBySide) start(ro *rolloutsv1alpha1.Rollout, previousRS, previous, stable, desired string, replicas int32) *SyncResult {
	actions := []ReplicaSetAction{sideBySideReplicaSet(ro, "stable", stable, replicas)}
	// After a promote the finished canary has the stable version. It is already
	// scaled away, and stays that way.
	if previousRS != "" {
		actions = append(actions, ReplicaSetAction{
			Name:     previousRS,
			Replicas: 0,
			Template: nil,
			// No canary label, so status moves on to the new version's.
			Labels: map[string]string{
				"rollouts.paprika.io/revision": previous,
				"rollouts.paprika.io/rollout":  ro.Name,
			},
		})
	}
	return &SyncResult{
		Phase:          rolloutsv1alpha1.RolloutPhaseProgressing,
		Action:         ActionStep,
		Message:        "Creating canary ReplicaSet",
		ReplicaSets:    append(actions, sideBySideReplicaSet(ro, "canary", desired, s.CanaryReplicas)),
		PromoteHandled: true,
	}
}

// finish completes the rollout once the stable pods are ready. Until then the
// pods they replace keep serving.
func (s SideBySide) finish(ro *rolloutsv1alpha1.Rollout, desired string, replicas int32, in SyncInputs) *SyncResult {
	result := &SyncResult{
		Phase:          rolloutsv1alpha1.RolloutPhaseHealthy,
		Action:         ActionComplete,
		Message:        "Stable ReplicaSet matches desired template",
		ReplicaSets:    []ReplicaSetAction{sideBySideReplicaSet(ro, "stable", desired, replicas)},
		PromoteHandled: true,
	}
	if in.StableReadyReplicas < replicas {
		result.Phase = rolloutsv1alpha1.RolloutPhaseProgressing
		result.Action = ActionPromote
		result.Message = fmt.Sprintf("Bringing up stable: %d of %d pods ready", in.StableReadyReplicas, replicas)
	}
	return result
}

// DesiredReplicas returns the rollout's replica count, one when it names none.
func DesiredReplicas(ro *rolloutsv1alpha1.Rollout) int32 {
	if ro.Spec.Replicas != nil {
		return *ro.Spec.Replicas
	}
	return 1
}

func sideBySideReplicaSet(ro *rolloutsv1alpha1.Rollout, role, revision string, replicas int32) ReplicaSetAction {
	return ReplicaSetAction{
		Name:     ro.Name + "-" + role + "-" + revision,
		Replicas: replicas,
		Template: ro.Spec.Template.PodTemplateSpec(),
		Labels: map[string]string{
			"rollouts.paprika.io/" + role:  "true",
			"rollouts.paprika.io/revision": revision,
			"rollouts.paprika.io/rollout":  ro.Name,
		},
	}
}

func revisionOf(replicaSet string) string {
	return replicaSet[strings.LastIndex(replicaSet, "-")+1:]
}

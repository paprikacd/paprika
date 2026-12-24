// Package core defines the shared types for rollout strategies.
package core

import (
	"context"
	"time"

	corev1 "k8s.io/api/core/v1"

	rolloutsv1alpha1 "github.com/benebsworth/paprika/api/rollouts/v1alpha1"
	"github.com/benebsworth/paprika/internal/clock"
)

// Shared annotation constants. Strategies must read these rather than
// redeclaring them locally.
const (
	AbortAnnotation   = "paprika.io/abort"
	PromoteAnnotation = "paprika.io/promote"
)

// Strategy computes the desired next state of a Rollout.
type Strategy interface {
	Type() string
	Sync(ctx context.Context, ro *rolloutsv1alpha1.Rollout, status *rolloutsv1alpha1.RolloutStatus, in SyncInputs) (*SyncResult, error)
	Cleanup(ctx context.Context, ro *rolloutsv1alpha1.Rollout) error
}

// AnalysisGateStatus describes the outcome of pre-promotion analysis evaluated
// before a strategy decides whether to cut over traffic.
type AnalysisGateStatus string

const (
	// AnalysisGateNotConfigured indicates no pre-promotion analysis checks are declared.
	AnalysisGateNotConfigured AnalysisGateStatus = ""
	// AnalysisGatePending indicates pre-promotion analysis cannot pass yet (e.g. preview pods not ready).
	AnalysisGatePending AnalysisGateStatus = "Pending"
	// AnalysisGatePassed indicates all required pre-promotion analysis checks passed.
	AnalysisGatePassed AnalysisGateStatus = "Passed"
	// AnalysisGateFailed indicates at least one required pre-promotion analysis check failed or was blocked.
	AnalysisGateFailed AnalysisGateStatus = "Failed"
)

// AnalysisGateState carries the pre-promotion analysis verdict into strategy Sync.
type AnalysisGateState struct {
	Status  AnalysisGateStatus
	Message string
}

// SyncInputs carries controller-observed state into a strategy Sync call.
// Strategies must not reach back into the cluster; everything they need to
// make a decision is on the Rollout, the status, or this struct.
type SyncInputs struct {
	// Clock is the time source used by strategies for duration/timeout
	// accounting. Injected by the controller; tests should pass a fake.
	Clock clock.Clock

	// StableReadyReplicas is the observed .status.readyReplicas of the RS
	// named in status.StableRS. Zero if the RS does not yet exist.
	StableReadyReplicas int32

	// CanaryReadyReplicas is the observed .status.readyReplicas of the RS
	// named in status.CanaryRS (or the preview RS for BlueGreen). Zero if absent.
	CanaryReadyReplicas int32

	// PrePromotionAnalysis carries the controller's verdict on the checks that
	// have to pass before the rollout moves on: BlueGreen's before cutover, and
	// a Canary's before it leaves the current step.
	PrePromotionAnalysis AnalysisGateState
}

// NewSyncInputs builds a SyncInputs with a real clock and zero readiness.
// Pass a non-nil clock from tests for determinism.
func NewSyncInputs(clk clock.Clock) SyncInputs {
	if clk == nil {
		clk = clock.Real{}
	}
	return SyncInputs{Clock: clk}
}

// WithReadyReplicas returns a copy of in with the given readiness counts.
// Builder-style helper for tests and the controller.
func (in SyncInputs) WithReadyReplicas(stable, canary int32) SyncInputs {
	in.StableReadyReplicas = stable
	in.CanaryReadyReplicas = canary
	return in
}

// WithPrePromotionAnalysis returns a copy of in with the pre-promotion analysis gate state.
func (in SyncInputs) WithPrePromotionAnalysis(gate AnalysisGateState) SyncInputs {
	in.PrePromotionAnalysis = gate
	return in
}

// Now returns the current time from the injected clock.
func (in SyncInputs) Now() time.Time {
	if in.Clock == nil {
		return time.Now()
	}
	return in.Clock.Now()
}

// SyncResult is the output of a strategy Sync call.
type SyncResult struct {
	Phase       rolloutsv1alpha1.RolloutPhase
	Action      Action
	Message     string
	ReplicaSets []ReplicaSetAction

	// PromoteHandled reports that the strategy acted on the operator's promote
	// request, or finished so there is nothing left to promote. The controller
	// then removes PromoteAnnotation, so one press moves a rollout once and
	// never carries over to the next version.
	PromoteHandled bool
}

// Action describes the high-level action the controller should take.
type Action string

const (
	// ActionNone means no action is required.
	ActionNone Action = ""
	// ActionCreateStable creates or recreates the stable ReplicaSet.
	ActionCreateStable Action = "CreateStable"
	// ActionPromote promotes the canary/preview to stable.
	ActionPromote Action = "Promote"
	// ActionStep advances to the next canary step.
	ActionStep Action = "Step"
	// ActionPause waits for a manual or time-based promotion signal.
	ActionPause Action = "Pause"
	// ActionRollback rolls back to the previous stable revision.
	ActionRollback Action = "Rollback"
	// ActionComplete marks the rollout as healthy/complete.
	ActionComplete Action = "Complete"
	// ActionAbort freezes the rollout and routes all traffic to stable.
	ActionAbort Action = "Abort"
)

// ReplicaSetAction describes a ReplicaSet the controller should reconcile.
type ReplicaSetAction struct {
	Name     string
	Replicas int32
	Template *corev1.PodTemplateSpec
	Labels   map[string]string
}

// IsAborted reports whether the Rollout is currently in an aborted state.
// Aborted by annotation OR by durable status.Abort flag.
func IsAborted(ro *rolloutsv1alpha1.Rollout, status *rolloutsv1alpha1.RolloutStatus) bool {
	if status != nil && status.Abort {
		return true
	}
	if ro == nil {
		return false
	}
	_, ok := ro.Annotations[AbortAnnotation]
	return ok
}

// PromoteRequested reports whether an operator asked for this Rollout to be
// promoted and the request has not been acted on yet.
func PromoteRequested(ro *rolloutsv1alpha1.Rollout) bool {
	if ro == nil {
		return false
	}
	_, ok := ro.Annotations[PromoteAnnotation]
	return ok
}

// AbortResult builds a SyncResult that retains the stable RS at desired
// replicas and scales the canary/preview RS (named by status.CanaryRS) to zero.
// Use this from any strategy's Sync when IsAborted is true.
//
// IMPORTANT: the stable RS action deliberately sets Template to nil. The
// controller's executeReplicaSetActions must skip the template overwrite when
// Template is nil (Task 2.2 will update executeReplicaSetActions accordingly)
// — otherwise the stable RS gets rolled forward to the canary template the
// user just aborted.
func AbortResult(ro *rolloutsv1alpha1.Rollout, status *rolloutsv1alpha1.RolloutStatus, stableHash string, desiredReplicas int32) *SyncResult {
	rs := []ReplicaSetAction{
		{
			Name:     status.StableRS,
			Replicas: desiredReplicas,
			Template: nil, // do NOT overwrite the existing RS template
			Labels: map[string]string{
				"rollouts.paprika.io/stable":   "true",
				"rollouts.paprika.io/revision": stableHash,
				"rollouts.paprika.io/rollout":  ro.Name,
			},
		},
	}
	if status.CanaryRS != "" {
		rs = append(rs, ReplicaSetAction{
			Name:     status.CanaryRS,
			Replicas: 0,
			Template: nil, // ditto: scale to 0 without changing the template
			Labels: map[string]string{
				"rollouts.paprika.io/canary":   "true",
				"rollouts.paprika.io/revision": stableHash,
				"rollouts.paprika.io/rollout":  ro.Name,
			},
		})
	}
	return &SyncResult{
		Phase:       rolloutsv1alpha1.RolloutPhaseAborted,
		Action:      ActionAbort,
		Message:     "Rollout aborted; stable ReplicaSet retained",
		ReplicaSets: rs,
	}
}

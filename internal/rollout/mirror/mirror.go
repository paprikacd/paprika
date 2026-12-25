// Package mirror implements the traffic mirroring rollout strategy.
package mirror

import (
	"context"
	"errors"
	"fmt"

	corev1 "k8s.io/api/core/v1"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	rolloutsv1alpha1 "github.com/benebsworth/paprika/api/rollouts/v1alpha1"
	"github.com/benebsworth/paprika/internal/rollout/core"
)

// Strategy implements a traffic mirror rollout.
type Strategy struct {
	cfg *rolloutsv1alpha1.MirrorStrategy
}

// NewStrategy creates a new Mirror strategy.
func NewStrategy(cfg *rolloutsv1alpha1.MirrorStrategy) *Strategy {
	if cfg == nil {
		cfg = &rolloutsv1alpha1.MirrorStrategy{}
	}
	return &Strategy{cfg: cfg}
}

// Type returns the strategy type.
func (s *Strategy) Type() string { return "Mirror" }

// Cleanup is a no-op for the Mirror strategy.
func (s *Strategy) Cleanup(_ context.Context, _ *rolloutsv1alpha1.Rollout) error {
	return nil
}

// Sync computes the desired ReplicaSets for a mirror rollout.
func (s *Strategy) Sync(_ context.Context, ro *rolloutsv1alpha1.Rollout, status *rolloutsv1alpha1.RolloutStatus, in core.SyncInputs) (*core.SyncResult, error) {
	if s.cfg == nil {
		return nil, errors.New("mirror strategy requires configuration")
	}
	if s.cfg.MirrorPercent < 1 || s.cfg.MirrorPercent > 100 {
		return nil, errors.New("mirrorPercent must be between 1 and 100")
	}

	return core.SideBySide{
		// A copy of the traffic needs no more than a quarter of the pods.
		CanaryReplicas: max(core.DesiredReplicas(ro)/4, 1),
		Running:        fmt.Sprintf("Mirroring %d%% of traffic", s.cfg.MirrorPercent),
	}.Sync(ro, status, in), nil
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

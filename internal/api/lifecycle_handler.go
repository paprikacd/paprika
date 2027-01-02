package apiserver

import (
	"context"
	"sync"
	"time"

	"connectrpc.com/connect"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"

	pipelinesv1alpha1 "github.com/benebsworth/paprika/api/pipelines/v1alpha1"
	rolloutsv1alpha1 "github.com/benebsworth/paprika/api/rollouts/v1alpha1"
	"github.com/benebsworth/paprika/internal/api/auth"
	paprikav1 "github.com/benebsworth/paprika/internal/api/paprika/v1"
	"github.com/benebsworth/paprika/internal/fleet"
)

const lifecycleProviderName = "Application, Pipeline, Release and Rollout status"

// lifecycleDataSourceStatus reports the lifecycle as available wherever the
// control plane's own records can be read: it is worked out from them.
func (s *PaprikaServer) lifecycleDataSourceStatus(unavailableReason string) *paprikav1.DataSourceStatus {
	if s.client == nil {
		return &paprikav1.DataSourceStatus{
			DataClass:         paprikav1.DataClass_DATA_CLASS_LIFECYCLE,
			State:             paprikav1.DataState_DATA_STATE_NOT_CONFIGURED,
			UnavailableReason: unavailableReason,
		}
	}
	return &paprikav1.DataSourceStatus{
		DataClass:        paprikav1.DataClass_DATA_CLASS_LIFECYCLE,
		State:            paprikav1.DataState_DATA_STATE_OK,
		Provider:         lifecycleProviderName,
		ObservedAtUnixMs: s.now().UnixMilli(),
	}
}

// applicationLifecycle works out an application's steps from its records. On a
// server that can't read them every step is UNKNOWN and nothing is timestamped.
func (s *PaprikaServer) applicationLifecycle(ctx context.Context, namespace, name string) (*paprikav1.ApplicationLifecycle, error) {
	records, err := s.lifecycleRecords(ctx, namespace, name)
	if err != nil {
		return nil, err
	}
	steps := fleet.DeriveLifecycle(records)
	lifecycle := detailLifecycle(namespace, name, lifecycleStepsToProto(&steps, s.now()))
	if records.Application != nil {
		lifecycle.ObservedAtUnixMs = s.now().UnixMilli()
	}
	return lifecycle, nil
}

// lifecycleRecords reads the application and the records its status names. A
// record that is gone or belongs to something else is left out, which the steps
// then report as unknown.
func (s *PaprikaServer) lifecycleRecords(ctx context.Context, namespace, name string) (fleet.LifecycleRecords, error) {
	if s.client == nil {
		return fleet.LifecycleRecords{}, nil
	}
	var app pipelinesv1alpha1.Application
	if err := s.client.Get(ctx, client.ObjectKey{Namespace: namespace, Name: name}, &app); err != nil {
		return fleet.LifecycleRecords{}, connect.NewError(connect.CodeNotFound, err)
	}
	if err := s.authorizeApplication(ctx, auth.ActionRead, &app); err != nil {
		return fleet.LifecycleRecords{}, connect.NewError(connect.CodePermissionDenied, err)
	}
	records := fleet.LifecycleRecords{Application: &app}

	var (
		pipeline pipelinesv1alpha1.Pipeline
		hasPipe  bool
	)
	if app.Status.PipelineRef != "" && app.Status.ReleaseRef != "" {
		var wg sync.WaitGroup
		wg.Add(1)
		go func() {
			defer wg.Done()
			hasPipe = s.readOwned(ctx, namespace, app.Status.PipelineRef, &pipeline, app.UID)
		}()
		records.Release, records.Rollout = s.readOwnedReleaseAndRollout(ctx, namespace, app.Status.ReleaseRef, app.UID)
		wg.Wait()
	} else {
		hasPipe = s.readOwned(ctx, namespace, app.Status.PipelineRef, &pipeline, app.UID)
		records.Release, records.Rollout = s.readOwnedReleaseAndRollout(ctx, namespace, app.Status.ReleaseRef, app.UID)
	}
	if hasPipe {
		records.Pipeline = &pipeline
	}
	return records, nil
}

func (s *PaprikaServer) readOwnedReleaseAndRollout(
	ctx context.Context,
	namespace, releaseRef string,
	appUID types.UID,
) (rel *pipelinesv1alpha1.Release, ro *rolloutsv1alpha1.Rollout) {
	var release pipelinesv1alpha1.Release
	if !s.readOwned(ctx, namespace, releaseRef, &release, appUID) {
		return nil, nil
	}
	var rollout rolloutsv1alpha1.Rollout
	if s.readOwned(ctx, namespace, release.Status.RolloutRef, &rollout, release.UID) {
		return &release, &rollout
	}
	return &release, nil
}

// readOwned reads a named object and reports whether it is there and has the
// owner that names it.
func (s *PaprikaServer) readOwned(ctx context.Context, namespace, name string, into client.Object, owner types.UID) bool {
	if name == "" || s.client.Get(ctx, client.ObjectKey{Namespace: namespace, Name: name}, into) != nil {
		return false
	}
	for _, reference := range into.GetOwnerReferences() {
		if reference.UID == owner && reference.Controller != nil && *reference.Controller {
			return true
		}
	}
	return false
}

func lifecycleStepsToProto(steps *fleet.Lifecycle, now time.Time) []*paprikav1.LifecyclePhaseStatus {
	phases := make([]*paprikav1.LifecyclePhaseStatus, 0, len(detailLifecyclePhases))
	for i, phase := range detailLifecyclePhases {
		step := &steps[i]
		status := &paprikav1.LifecyclePhaseStatus{
			Phase:         phase,
			State:         lifecycleStateToProto(step.State),
			Detail:        step.Detail,
			ReferenceKind: step.ReferenceKind,
		}
		if step.Reference.Name != "" {
			status.Reference = fleetObjectKeyToProto(step.Reference)
		}
		if !step.StartedAt.IsZero() {
			status.StartedAtUnixMs = step.StartedAt.UnixMilli()
			end := now
			if !step.FinishedAt.IsZero() {
				end = step.FinishedAt
				status.FinishedAtUnixMs = end.UnixMilli()
			}
			status.DurationMs = max(end.Sub(step.StartedAt).Milliseconds(), 0)
		}
		phases = append(phases, status)
	}
	return phases
}

func lifecycleStateToProto(state fleet.LifecycleState) paprikav1.LifecyclePhaseState {
	switch state {
	case fleet.LifecycleStateNotApplicable:
		return paprikav1.LifecyclePhaseState_LIFECYCLE_PHASE_STATE_NOT_APPLICABLE
	case fleet.LifecycleStatePending:
		return paprikav1.LifecyclePhaseState_LIFECYCLE_PHASE_STATE_PENDING
	case fleet.LifecycleStateRunning:
		return paprikav1.LifecyclePhaseState_LIFECYCLE_PHASE_STATE_RUNNING
	case fleet.LifecycleStateBlocked:
		return paprikav1.LifecyclePhaseState_LIFECYCLE_PHASE_STATE_BLOCKED
	case fleet.LifecycleStateSucceeded:
		return paprikav1.LifecyclePhaseState_LIFECYCLE_PHASE_STATE_SUCCEEDED
	case fleet.LifecycleStateFailed:
		return paprikav1.LifecyclePhaseState_LIFECYCLE_PHASE_STATE_FAILED
	case fleet.LifecycleStateUnspecified, fleet.LifecycleStateUnknown:
		return paprikav1.LifecyclePhaseState_LIFECYCLE_PHASE_STATE_UNKNOWN
	default:
		return paprikav1.LifecyclePhaseState_LIFECYCLE_PHASE_STATE_UNKNOWN
	}
}

// lifecycleVectorToProto leaves the vector off a row whose steps were not read,
// such as a satellite's.
func lifecycleVectorToProto(vector fleet.LifecycleVector) *paprikav1.LifecycleVector {
	if vector == (fleet.LifecycleVector{}) {
		return nil
	}
	states := make([]paprikav1.LifecyclePhaseState, 0, len(vector))
	for _, state := range vector {
		states = append(states, lifecycleStateToProto(state))
	}
	return &paprikav1.LifecycleVector{States: states}
}

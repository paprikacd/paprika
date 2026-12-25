package apiserver

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"connectrpc.com/connect"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"sigs.k8s.io/controller-runtime/pkg/client"

	rolloutsv1alpha1 "github.com/benebsworth/paprika/api/rollouts/v1alpha1"
	"github.com/benebsworth/paprika/internal/api/auth"
	paprikav1 "github.com/benebsworth/paprika/internal/api/paprika/v1"
	"github.com/benebsworth/paprika/internal/rollout/core"
)

// maxHoldReasonRunes keeps a hold's reason to a sentence or two.
const maxHoldReasonRunes = 500

// GetRolloutHold returns the hold on a rollout. A rollout that isn't held, or
// isn't there, answers with an empty hold.
func (s *PaprikaServer) GetRolloutHold(
	ctx context.Context,
	req *connect.Request[paprikav1.GetRolloutHoldRequest],
) (*connect.Response[paprikav1.GetRolloutHoldResponse], error) {
	if req == nil || req.Msg == nil {
		return nil, fleetInvalidArgument("request is required")
	}
	if err := s.beginObjectScopedStub(ctx, req.Msg.Namespace, req.Msg.Name, "name"); err != nil {
		return nil, err
	}
	none := connect.NewResponse(&paprikav1.GetRolloutHoldResponse{Hold: &paprikav1.RolloutHold{}})
	if s.client == nil {
		return none, nil
	}
	var ro rolloutsv1alpha1.Rollout
	if err := s.client.Get(ctx, client.ObjectKey{Namespace: req.Msg.Namespace, Name: req.Msg.Name}, &ro); err != nil {
		if apierrors.IsNotFound(err) {
			return none, nil
		}
		return nil, fmt.Errorf("getting rollout: %w", err)
	}
	if !s.authorizeProjectFromLabels(ctx, &ro, auth.ResourceRollouts) {
		return nil, connect.NewError(connect.CodePermissionDenied, auth.ErrUnauthorized)
	}
	return connect.NewResponse(&paprikav1.GetRolloutHoldResponse{Hold: rolloutHoldToProto(&ro, s.now())}), nil
}

// HoldRollout keeps a rollout at its current step, with its pods and its share
// of traffic, until it is resumed or the hold runs out.
func (s *PaprikaServer) HoldRollout(
	ctx context.Context,
	req *connect.Request[paprikav1.HoldRolloutRequest],
) (*connect.Response[paprikav1.HoldRolloutResponse], error) {
	if req == nil || req.Msg == nil {
		return nil, fleetInvalidArgument("request is required")
	}
	hold, err := newRolloutHold(principalSubject(ctx), req.Msg, s.now().UTC().Truncate(time.Second))
	if err != nil {
		return nil, err
	}
	ro, err := s.writableRollout(ctx, req.Msg.Namespace, req.Msg.Name)
	if err != nil {
		return nil, err
	}
	if core.IsAborted(ro, &ro.Status) || isSettledOrAbortedRollout(ro) || ro.Status.Phase == rolloutsv1alpha1.RolloutPhaseFailed {
		return nil, connect.NewError(connect.CodeFailedPrecondition, errors.New("the rollout has already finished, failed or been aborted; there is nothing to hold"))
	}
	if err := core.SetHold(ro, hold); err != nil {
		return nil, connect.NewError(connect.CodeInternal, err)
	}
	if err := s.updateRollout(ctx, ro, "holding"); err != nil {
		return nil, err
	}
	s.recordHumanRolloutDecision(ctx, ro, rolloutsv1alpha1.RolloutDecisionBlocked, hold.By, "ManualHold",
		fmt.Sprintf("Operator held the rollout at %d%% of traffic.", ro.Status.CurrentStepWeight))
	return connect.NewResponse(&paprikav1.HoldRolloutResponse{
		Rollout: convertRollout(ro),
		Hold:    rolloutHoldToProto(ro, s.now()),
	}), nil
}

func newRolloutHold(by string, req *paprikav1.HoldRolloutRequest, now time.Time) (*core.Hold, error) {
	hold := &core.Hold{By: by, Reason: strings.TrimSpace(req.Reason), At: now}
	if utf8.RuneCountInString(hold.Reason) > maxHoldReasonRunes {
		return nil, fleetInvalidArgument("reason is longer than %d characters", maxHoldReasonRunes)
	}
	if req.ExpiresAtUnixMs != 0 {
		expiresAt := time.UnixMilli(req.ExpiresAtUnixMs).UTC()
		if !expiresAt.After(now) {
			return nil, fleetInvalidArgument("expires_at_unix_ms is in the past")
		}
		hold.ExpiresAt = &expiresAt
	}
	return hold, nil
}

// ResumeRollout lifts a hold. A rollout paused in its own manifest stays paused:
// a change here would only last until the next sync.
func (s *PaprikaServer) ResumeRollout(
	ctx context.Context,
	req *connect.Request[paprikav1.ResumeRolloutRequest],
) (*connect.Response[paprikav1.ResumeRolloutResponse], error) {
	if req == nil || req.Msg == nil {
		return nil, fleetInvalidArgument("request is required")
	}
	ro, err := s.writableRollout(ctx, req.Msg.Namespace, req.Msg.Name)
	if err != nil {
		return nil, err
	}
	if !core.HoldOf(ro).Active(s.now()) {
		reason := "the rollout is not held"
		if ro.Spec.Paused {
			reason = "the rollout is paused by spec.paused; set it to false in the manifest to resume"
		}
		return nil, connect.NewError(connect.CodeFailedPrecondition, errors.New(reason))
	}
	delete(ro.Annotations, core.HoldAnnotation)
	if err := s.updateRollout(ctx, ro, "resuming"); err != nil {
		return nil, err
	}
	s.recordHumanRolloutDecision(ctx, ro, rolloutsv1alpha1.RolloutDecisionAllowed, principalSubject(ctx), "ManualResume",
		"Operator lifted the hold on the rollout.")
	return connect.NewResponse(&paprikav1.ResumeRolloutResponse{Rollout: convertRollout(ro)}), nil
}

// writableRollout reads a rollout the caller may change.
func (s *PaprikaServer) writableRollout(ctx context.Context, namespace, name string) (*rolloutsv1alpha1.Rollout, error) {
	if err := validateFleetObjectTarget(namespace, name, "name"); err != nil {
		return nil, err
	}
	ro := &rolloutsv1alpha1.Rollout{}
	if err := s.client.Get(ctx, client.ObjectKey{Namespace: namespace, Name: name}, ro); err != nil {
		if apierrors.IsNotFound(err) {
			return nil, connect.NewError(connect.CodeNotFound, fmt.Errorf("rollout %s/%s not found", namespace, name))
		}
		return nil, fmt.Errorf("getting rollout: %w", err)
	}
	if err := s.authorizeRolloutWrite(ctx, ro); err != nil {
		return nil, connect.NewError(connect.CodePermissionDenied, err)
	}
	return ro, nil
}

// updateRollout stores a rollout, leaving it as the API server returned it.
func (s *PaprikaServer) updateRollout(ctx context.Context, ro *rolloutsv1alpha1.Rollout, doing string) error {
	if err := s.client.Update(ctx, ro); err != nil {
		if apierrors.IsConflict(err) {
			return connect.NewError(connect.CodeAborted, errors.New("the rollout changed while this request ran; try again"))
		}
		return fmt.Errorf("%s rollout: %w", doing, err)
	}
	return nil
}

// rolloutPaused reports whether a rollout stands still, by its manifest or by
// an operator's hold.
func rolloutPaused(ro *rolloutsv1alpha1.Rollout, now time.Time) bool {
	return ro.Spec.Paused || core.HoldOf(ro).Active(now)
}

func rolloutHoldToProto(ro *rolloutsv1alpha1.Rollout, now time.Time) *paprikav1.RolloutHold {
	hold := core.HoldOf(ro)
	if !hold.Active(now) {
		return &paprikav1.RolloutHold{}
	}
	out := &paprikav1.RolloutHold{
		Held:         true,
		HeldBy:       hold.By,
		Reason:       hold.Reason,
		FrozenWeight: ro.Status.CurrentStepWeight,
	}
	if !hold.At.IsZero() {
		out.HeldAtUnixMs = hold.At.UnixMilli()
	}
	if hold.ExpiresAt != nil {
		out.ExpiresAtUnixMs = hold.ExpiresAt.UnixMilli()
	}
	return out
}

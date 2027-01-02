package apiserver

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"time"

	"connectrpc.com/connect"
	"sigs.k8s.io/controller-runtime/pkg/client"

	pipelinesv1alpha1 "github.com/benebsworth/paprika/api/pipelines/v1alpha1"
	rolloutsv1alpha1 "github.com/benebsworth/paprika/api/rollouts/v1alpha1"
	"github.com/benebsworth/paprika/internal/api/auth"
	paprikav1 "github.com/benebsworth/paprika/internal/api/paprika/v1"
	"github.com/benebsworth/paprika/internal/engine"
)

// ListRollouts returns a list of rollouts.
//
//nolint:dupl // mirrors ListStages/ListPipelines list-and-authorize pattern
func (s *PaprikaServer) ListRollouts(
	ctx context.Context,
	req *connect.Request[paprikav1.ListRolloutsRequest],
) (*connect.Response[paprikav1.ListRolloutsResponse], error) {
	started := time.Now()
	var list rolloutsv1alpha1.RolloutList
	opts := []client.ListOption{}
	if req.Msg.Namespace != nil {
		opts = append(opts, client.InNamespace(*req.Msg.Namespace))
	}
	if err := s.client.List(ctx, &list, opts...); err != nil {
		recordAPIList(ctx, "rollouts", started, 0, err)
		return nil, fmt.Errorf("listing rollouts: %w", err)
	}
	rollouts := make([]*paprikav1.Rollout, 0, len(list.Items))
	authCache := s.newListReadAuthCache(auth.ResourceRollouts)
	for i := range list.Items {
		ro := &list.Items[i]
		if !authCache.allowsLabeled(ctx, ro) {
			continue
		}
		rollouts = append(rollouts, convertRollout(ro))
	}
	recordAPIList(ctx, "rollouts", started, len(rollouts), nil)
	return connect.NewResponse(&paprikav1.ListRolloutsResponse{Rollouts: rollouts}), nil
}

// GetRollout returns a single rollout by name and namespace.
func (s *PaprikaServer) GetRollout(
	ctx context.Context,
	req *connect.Request[paprikav1.GetRolloutRequest],
) (*connect.Response[paprikav1.GetRolloutResponse], error) {
	var ro rolloutsv1alpha1.Rollout
	if err := s.client.Get(ctx, client.ObjectKey{Namespace: req.Msg.Namespace, Name: req.Msg.Name}, &ro); err != nil {
		return nil, fmt.Errorf("getting rollout: %w", err)
	}
	if !s.authorizeProjectFromLabels(ctx, &ro, auth.ResourceRollouts) {
		return nil, connect.NewError(connect.CodePermissionDenied, auth.ErrUnauthorized)
	}
	return connect.NewResponse(&paprikav1.GetRolloutResponse{Rollout: convertRollout(&ro)}), nil
}

// PromoteRollout advances the rollout to the next step or final promotion.
func (s *PaprikaServer) PromoteRollout(
	ctx context.Context,
	req *connect.Request[paprikav1.PromoteRolloutRequest],
) (*connect.Response[paprikav1.PromoteRolloutResponse], error) {
	var ro rolloutsv1alpha1.Rollout
	if err := s.client.Get(ctx, client.ObjectKey{Namespace: req.Msg.Namespace, Name: req.Msg.Name}, &ro); err != nil {
		return nil, fmt.Errorf("getting rollout: %w", err)
	}
	if err := s.authorizeRolloutWrite(ctx, &ro); err != nil {
		return nil, err
	}
	if err := validatePromoteReauthorization(&ro); err != nil {
		return nil, err
	}
	if rolloutPaused(&ro, s.now()) {
		// The request would sit there and move the rollout on the moment it resumed.
		return nil, connect.NewError(connect.CodeFailedPrecondition, errors.New("the rollout is held or paused; resume it before promoting it"))
	}
	actor := principalSubject(ctx)
	if ro.Annotations == nil {
		ro.Annotations = make(map[string]string)
	}
	ro.Annotations["paprika.io/promote"] = strconv.FormatInt(s.now().UnixNano(), 10)
	if actor != "" {
		ro.Annotations[engine.RolloutPromoteActorAnnotationKey] = actor
	}
	if err := s.client.Update(ctx, &ro); err != nil {
		return nil, fmt.Errorf("promoting rollout: %w", err)
	}
	var refreshed rolloutsv1alpha1.Rollout
	if err := s.client.Get(ctx, client.ObjectKey{Namespace: req.Msg.Namespace, Name: req.Msg.Name}, &refreshed); err != nil {
		return nil, fmt.Errorf("getting refreshed rollout: %w", err)
	}
	s.recordHumanRolloutDecision(
		ctx,
		&refreshed,
		rolloutsv1alpha1.RolloutDecisionAllowed,
		actor,
		"ManualPromote",
		"Operator promoted rollout after revalidating live release and policy identity.",
	)
	return connect.NewResponse(&paprikav1.PromoteRolloutResponse{Rollout: convertRollout(&refreshed)}), nil
}

// AbortRollout cancels an in-progress rollout.
func (s *PaprikaServer) AbortRollout(
	ctx context.Context,
	req *connect.Request[paprikav1.AbortRolloutRequest],
) (*connect.Response[paprikav1.AbortRolloutResponse], error) {
	var ro rolloutsv1alpha1.Rollout
	if err := s.client.Get(ctx, client.ObjectKey{Namespace: req.Msg.Namespace, Name: req.Msg.Name}, &ro); err != nil {
		return nil, fmt.Errorf("getting rollout: %w", err)
	}
	if err := s.authorizeRolloutWrite(ctx, &ro); err != nil {
		return nil, err
	}
	actor := principalSubject(ctx)
	if ro.Annotations == nil {
		ro.Annotations = make(map[string]string)
	}
	ro.Annotations["paprika.io/abort"] = strconv.FormatInt(s.now().UnixNano(), 10)
	if actor != "" {
		ro.Annotations[engine.RolloutAbortActorAnnotationKey] = actor
	}
	if err := s.client.Update(ctx, &ro); err != nil {
		return nil, fmt.Errorf("aborting rollout: %w", err)
	}
	var refreshed rolloutsv1alpha1.Rollout
	if err := s.client.Get(ctx, client.ObjectKey{Namespace: req.Msg.Namespace, Name: req.Msg.Name}, &refreshed); err != nil {
		return nil, fmt.Errorf("getting refreshed rollout: %w", err)
	}
	s.recordHumanRolloutDecision(
		ctx,
		&refreshed,
		rolloutsv1alpha1.RolloutDecisionAborted,
		actor,
		"ManualAbort",
		"Operator aborted rollout and retained stable revision.",
	)
	return connect.NewResponse(&paprikav1.AbortRolloutResponse{Rollout: convertRollout(&refreshed)}), nil
}

// authorizeRolloutWrite returns a ready connect error: a denial, or the failure
// to read the application that decides.
func (s *PaprikaServer) authorizeRolloutWrite(ctx context.Context, ro *rolloutsv1alpha1.Rollout) error {
	if s.authorizer == nil {
		return nil
	}
	app, err := s.owningApplication(ctx, ro)
	if err != nil {
		return err
	}
	if app == nil {
		err = s.authorizeLabeledProject(ctx, auth.ActionWrite, auth.ResourceRollouts, ro)
	} else {
		err = s.authorizeApplication(ctx, auth.ActionWrite, app)
	}
	if err != nil {
		return connect.NewError(connect.CodePermissionDenied, err)
	}
	return nil
}

// ListAnalysisRuns returns analysis executions, optionally scoped to namespace,
// project, and owning application.
func (s *PaprikaServer) ListAnalysisRuns(
	ctx context.Context,
	req *connect.Request[paprikav1.ListAnalysisRunsRequest],
) (*connect.Response[paprikav1.ListAnalysisRunsResponse], error) {
	started := time.Now()
	var list pipelinesv1alpha1.AnalysisRunList
	opts := []client.ListOption{}
	if req.Msg.Namespace != nil {
		opts = append(opts, client.InNamespace(*req.Msg.Namespace))
	}
	if err := s.client.List(ctx, &list, opts...); err != nil {
		recordAPIList(ctx, "analysisruns", started, 0, err)
		return nil, fmt.Errorf("listing analysis runs: %w", err)
	}

	runs := make([]*paprikav1.AnalysisRun, 0, len(list.Items))
	authCache := s.newListReadAuthCache(auth.ResourceApplications)
	for i := range list.Items {
		run := &list.Items[i]
		if req.Msg.ApplicationName != "" && run.Spec.ApplicationRef != req.Msg.ApplicationName {
			continue
		}
		if req.Msg.Project != "" && run.GetLabels()[projectLabelKey] != req.Msg.Project {
			continue
		}
		if !authCache.allowsLabeled(ctx, run) {
			continue
		}
		runs = append(runs, convertAnalysisRun(run))
	}
	recordAPIList(ctx, "analysisruns", started, len(runs), nil)
	return connect.NewResponse(&paprikav1.ListAnalysisRunsResponse{AnalysisRuns: runs}), nil
}

// GetAnalysisRun returns one analysis execution by namespace/name.
func (s *PaprikaServer) GetAnalysisRun(
	ctx context.Context,
	req *connect.Request[paprikav1.GetAnalysisRunRequest],
) (*connect.Response[paprikav1.GetAnalysisRunResponse], error) {
	var run pipelinesv1alpha1.AnalysisRun
	if err := s.client.Get(ctx, client.ObjectKey{Namespace: req.Msg.Namespace, Name: req.Msg.Name}, &run); err != nil {
		return nil, fmt.Errorf("getting analysis run: %w", err)
	}
	if !s.authorizeProjectFromLabels(ctx, &run, auth.ResourceApplications) {
		return nil, connect.NewError(connect.CodePermissionDenied, auth.ErrUnauthorized)
	}
	return connect.NewResponse(&paprikav1.GetAnalysisRunResponse{AnalysisRun: convertAnalysisRun(&run)}), nil
}

func convertRollout(r *rolloutsv1alpha1.Rollout) *paprikav1.Rollout {
	out := &paprikav1.Rollout{
		Name:                  r.Name,
		Namespace:             r.Namespace,
		StrategyType:          r.Spec.Strategy.Type,
		Phase:                 string(r.Status.Phase),
		CurrentStep:           r.Status.CurrentStepIndex,
		CurrentWeight:         r.Status.CurrentStepWeight,
		StableRs:              r.Status.StableRS,
		CanaryRs:              r.Status.CanaryRS,
		ActiveService:         r.Status.ActiveService,
		PreviewService:        r.Status.PreviewService,
		ObservedGeneration:    r.Status.ObservedGeneration,
		Conditions:            convertConditions(r.Status.Conditions),
		Message:               r.Status.Message,
		TargetKind:            r.Spec.Target.Kind,
		TargetName:            r.Spec.Target.Name,
		Paused:                rolloutPaused(r, time.Now()),
		Abort:                 r.Status.Abort,
		StableReadyReplicas:   r.Status.StableReadyReplicas,
		CanaryReadyReplicas:   r.Status.CanaryReadyReplicas,
		CurrentPodHash:        r.Status.CurrentPodHash,
		PreviousActiveRs:      r.Status.PreviousActiveRS,
		TrafficRouter:         convertRolloutTrafficRouter(r.Spec.TrafficRouter),
		CanarySteps:           convertRolloutCanarySteps(r.Spec.Strategy.Canary),
		AnalysisChecks:        convertRolloutAnalysisChecks(&r.Spec.Strategy),
		AbRoutes:              convertRolloutABRoutes(r.Spec.Strategy.ABTest),
		MirrorPercent:         rolloutMirrorPercent(r.Spec.Strategy.Mirror),
		AutoPromotionSeconds:  rolloutAutoPromotionSeconds(r.Spec.Strategy.BlueGreen),
		ScaleDownDelaySeconds: rolloutScaleDownDelaySeconds(r.Spec.Strategy.BlueGreen),
	}
	if r.Spec.Replicas != nil {
		out.Replicas = *r.Spec.Replicas
	}
	if r.Status.CurrentStepStartedAt != nil {
		out.CurrentStepStartedAt = r.Status.CurrentStepStartedAt.Unix()
	}
	if r.Status.PromotedAt != nil {
		out.PromotedAt = r.Status.PromotedAt.Unix()
	}
	if r.Status.PreviewHealthyAt != nil {
		out.PreviewHealthyAt = r.Status.PreviewHealthyAt.Unix()
	}
	return out
}

func convertRolloutTrafficRouter(in *rolloutsv1alpha1.TrafficRouter) *paprikav1.TrafficRouter {
	if in == nil {
		return nil
	}
	out := &paprikav1.TrafficRouter{Provider: in.Provider}
	if in.Istio != nil {
		out.Istio = &paprikav1.IstioRouterConfig{
			VirtualService: in.Istio.VirtualService,
			Routes:         append([]string(nil), in.Istio.Routes...),
			Hosts:          append([]string(nil), in.Istio.Hosts...),
			StableService:  in.Istio.StableService,
			CanaryService:  in.Istio.CanaryService,
		}
	}
	if in.GatewayAPI != nil {
		out.GatewayApi = &paprikav1.GatewayAPIRouterConfig{
			HttpRoute:     in.GatewayAPI.HTTPRoute,
			StableService: in.GatewayAPI.StableService,
			CanaryService: in.GatewayAPI.CanaryService,
		}
	}
	return out
}

func convertRolloutCanarySteps(in *rolloutsv1alpha1.CanaryStrategy) []*paprikav1.RolloutStep {
	if in == nil {
		return nil
	}
	out := make([]*paprikav1.RolloutStep, 0, len(in.Steps))
	for _, step := range in.Steps {
		converted := &paprikav1.RolloutStep{SetWeight: step.SetWeight}
		if step.Duration != nil {
			converted.Duration = step.Duration.Duration.String()
		}
		out = append(out, converted)
	}
	return out
}

func convertRolloutAnalysisChecks(strategy *rolloutsv1alpha1.RolloutStrategy) []*paprikav1.RolloutAnalysisCheck {
	var checks []rolloutsv1alpha1.AnalysisCheck
	if strategy.Canary != nil && strategy.Canary.Analysis != nil {
		checks = append(checks, strategy.Canary.Analysis.Checks...)
	}
	if strategy.BlueGreen != nil && strategy.BlueGreen.Analysis != nil {
		checks = append(checks, strategy.BlueGreen.Analysis.Checks...)
	}
	if strategy.ABTest != nil && strategy.ABTest.Analysis != nil {
		checks = append(checks, strategy.ABTest.Analysis.Checks...)
	}
	if strategy.Mirror != nil && strategy.Mirror.Analysis != nil {
		checks = append(checks, strategy.Mirror.Analysis.Checks...)
	}
	out := make([]*paprikav1.RolloutAnalysisCheck, 0, len(checks))
	for i := range checks {
		check := checks[i]
		out = append(out, &paprikav1.RolloutAnalysisCheck{
			Type:             check.Type,
			Url:              check.URL,
			HttpHeaders:      copyStringMap(check.HTTPHeaders),
			SuccessThreshold: check.SuccessThreshold,
			TimeoutSeconds:   safeInt32(check.TimeoutSeconds),
			RequestCount:     safeInt32(check.RequestCount),
			Metric:           check.Metric,
			Threshold:        check.Threshold,
			WindowSeconds:    safeInt32(check.WindowSeconds),
			Address:          check.Address,
			Query:            check.Query,
			SuccessCondition: check.SuccessCondition,
			FailureCondition: check.FailureCondition,
		})
	}
	return out
}

func convertRolloutABRoutes(in *rolloutsv1alpha1.ABTestStrategy) []*paprikav1.RolloutABRoute {
	if in == nil {
		return nil
	}
	out := make([]*paprikav1.RolloutABRoute, 0, len(in.Routes))
	for _, route := range in.Routes {
		out = append(out, &paprikav1.RolloutABRoute{
			Type:    route.Type,
			Name:    route.Name,
			Value:   route.Value,
			Service: route.Service,
		})
	}
	return out
}

func rolloutMirrorPercent(in *rolloutsv1alpha1.MirrorStrategy) int32 {
	if in == nil {
		return 0
	}
	return in.MirrorPercent
}

func rolloutAutoPromotionSeconds(in *rolloutsv1alpha1.BlueGreenStrategy) int32 {
	if in == nil || in.AutoPromotionSeconds == nil {
		return 0
	}
	return *in.AutoPromotionSeconds
}

func rolloutScaleDownDelaySeconds(in *rolloutsv1alpha1.BlueGreenStrategy) int32 {
	if in == nil || in.ScaleDownDelaySeconds == nil {
		return 0
	}
	return *in.ScaleDownDelaySeconds
}

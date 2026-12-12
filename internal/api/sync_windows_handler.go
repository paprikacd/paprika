package apiserver

import (
	"context"
	"errors"
	"fmt"
	"math"
	"sort"
	"time"

	"connectrpc.com/connect"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"sigs.k8s.io/controller-runtime/pkg/client"

	pipelinesv1alpha1 "github.com/benebsworth/paprika/api/pipelines/v1alpha1"
	"github.com/benebsworth/paprika/internal/api/auth"
	paprikav1 "github.com/benebsworth/paprika/internal/api/paprika/v1"
	"github.com/benebsworth/paprika/internal/syncwindow"
)

// GetApplicationSyncWindows returns an authoritative combined sync-window
// decision and bounded forecast for an Application without mutating any state.
func (s *PaprikaServer) GetApplicationSyncWindows(
	ctx context.Context,
	req *connect.Request[paprikav1.GetApplicationSyncWindowsRequest],
) (*connect.Response[paprikav1.GetApplicationSyncWindowsResponse], error) {
	if req == nil || req.Msg == nil {
		return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("request is required"))
	}
	if req.Msg.Namespace == "" || req.Msg.Name == "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("namespace and name are required"))
	}

	var app pipelinesv1alpha1.Application
	if err := s.client.Get(ctx, client.ObjectKey{Namespace: req.Msg.Namespace, Name: req.Msg.Name}, &app); err != nil {
		if apierrors.IsNotFound(err) {
			return nil, connect.NewError(connect.CodeNotFound, err)
		}
		return nil, fmt.Errorf("getting application: %w", err)
	}
	if err := s.authorizeApplication(ctx, auth.ActionRead, &app); err != nil {
		return nil, connect.NewError(connect.CodePermissionDenied, err)
	}

	stage := req.Msg.Stage
	if stage == "" {
		stage = resolveApplicationTargetStage(&app)
	}

	opts := buildSyncWindowExplainOptions(req.Msg, stage, s.now())
	exp := syncwindow.NewEvaluator().Explain(app.Spec.SyncWindows, &opts)

	resp := convertSyncWindowExplanation(&app, &exp)
	return connect.NewResponse(resp), nil
}

func resolveApplicationTargetStage(app *pipelinesv1alpha1.Application) string {
	if len(app.Spec.Stages) == 0 {
		return ""
	}
	if app.Status.CurrentStage != "" {
		for i := range app.Spec.Stages {
			if app.Spec.Stages[i].Name == app.Status.CurrentStage {
				return app.Spec.Stages[i].Name
			}
		}
	}
	first := 0
	for i := range app.Spec.Stages {
		if app.Spec.Stages[i].Ring < app.Spec.Stages[first].Ring {
			first = i
		}
	}
	return app.Spec.Stages[first].Name
}

func orderedStageNames(app *pipelinesv1alpha1.Application) []string {
	if len(app.Spec.Stages) == 0 {
		return nil
	}
	stages := make([]pipelinesv1alpha1.ApplicationPromotionStage, len(app.Spec.Stages))
	copy(stages, app.Spec.Stages)
	sort.SliceStable(stages, func(i, j int) bool { return stages[i].Ring < stages[j].Ring })
	names := make([]string, len(stages))
	for i := range stages {
		names[i] = stages[i].Name
	}
	return names
}

func buildSyncWindowExplainOptions(
	msg *paprikav1.GetApplicationSyncWindowsRequest,
	stage string,
	serverNow time.Time,
) syncwindow.ExplainOptions {
	now := serverNow.UTC()
	if msg.EvaluatedAtUnixMs > 0 {
		now = time.UnixMilli(msg.EvaluatedAtUnixMs).UTC()
	}
	var horizonStart time.Time
	if msg.HorizonStartUnixMs > 0 {
		horizonStart = time.UnixMilli(msg.HorizonStartUnixMs).UTC()
	}
	var horizon time.Duration
	if msg.HorizonSeconds > 0 {
		maxSec := int64(syncwindow.MaxForecastHorizon / time.Second)
		sec := min(msg.HorizonSeconds, maxSec)
		horizon = time.Duration(sec) * time.Second
	}
	return syncwindow.ExplainOptions{
		Stage:        stage,
		Now:          now,
		HorizonStart: horizonStart,
		Horizon:      horizon,
		Timezone:     msg.Timezone,
		Manual:       msg.Manual,
	}
}

func convertSyncWindowExplanation(
	app *pipelinesv1alpha1.Application,
	exp *syncwindow.Explanation,
) *paprikav1.GetApplicationSyncWindowsResponse {
	resp := &paprikav1.GetApplicationSyncWindowsResponse{
		Namespace:            app.Namespace,
		Name:                 app.Name,
		Stage:                exp.Stage,
		EffectiveTimezone:    exp.EffectiveTimezone,
		EvaluatedAtUnixMs:    exp.EvaluatedAt.UnixMilli(),
		HorizonStartUnixMs:   exp.HorizonStart.UnixMilli(),
		HorizonEndUnixMs:     exp.HorizonEnd.UnixMilli(),
		ManualOverride:       exp.ManualOverride,
		Valid:                exp.Valid,
		Current:              convertSyncWindowDecision(&exp.Current),
		CurrentEligible:      convertSyncWindowSpan(exp.CurrentEligible),
		NextEligible:         convertSyncWindowSpan(exp.NextEligible),
		Truncated:            exp.Truncated,
		EligibilityNotice:    exp.EligibilityNotice,
		ManualOverrideNotice: exp.ManualOverrideNotice,
		AvailableStages:      orderedStageNames(app),
		SyncPolicy:           string(app.Spec.SyncPolicy),
	}

	resp.ValidationErrors = convertSyncWindowValidationErrors(exp.ValidationErrors)
	resp.Rules = convertSyncWindowRules(exp.Rules)
	resp.Transitions = convertSyncWindowTransitions(exp.Transitions)
	resp.Intervals = convertSyncWindowIntervals(exp.Intervals)
	resp.CombinedBlocks = convertSyncWindowCombinedBlocks(exp.CombinedBlocks)
	return resp
}

func convertSyncWindowDecision(dec *syncwindow.Decision) *paprikav1.SyncWindowDecision {
	out := &paprikav1.SyncWindowDecision{
		Allowed:             dec.Allowed,
		Code:                string(dec.Code),
		Reason:              dec.Reason,
		ActiveRuleIndexes:   toInt32Slice(dec.ActiveRuleIndexes),
		BlockingRuleIndexes: toInt32Slice(dec.BlockingRuleIndexes),
		AllowingRuleIndexes: toInt32Slice(dec.AllowingRuleIndexes),
	}
	if dec.NextTransition != nil {
		out.NextTransitionUnixMs = dec.NextTransition.UnixMilli()
	}
	return out
}

func convertSyncWindowSpan(span *syncwindow.TimeSpan) *paprikav1.SyncWindowSpan {
	if span == nil {
		return nil
	}
	return &paprikav1.SyncWindowSpan{
		StartUnixMs:        span.Start.UnixMilli(),
		EndUnixMs:          span.End.UnixMilli(),
		TruncatedAtHorizon: span.TruncatedAtHorizon,
	}
}

func convertSyncWindowValidationErrors(errs []syncwindow.ValidationError) []*paprikav1.SyncWindowValidationError {
	if len(errs) == 0 {
		return nil
	}
	out := make([]*paprikav1.SyncWindowValidationError, len(errs))
	for i := range errs {
		e := &errs[i]
		out[i] = &paprikav1.SyncWindowValidationError{
			RuleIndex: clampInt32(e.RuleIndex),
			Schedule:  e.Schedule,
			Duration:  e.Duration,
			Timezone:  e.Timezone,
			Message:   e.Message,
		}
	}
	return out
}

func convertSyncWindowRules(rules []syncwindow.RuleExplanation) []*paprikav1.SyncWindowRuleExplanation {
	if len(rules) == 0 {
		return nil
	}
	out := make([]*paprikav1.SyncWindowRuleExplanation, len(rules))
	for i := range rules {
		r := &rules[i]
		occs := make([]*paprikav1.SyncWindowSpan, len(r.Occurrences))
		for j := range r.Occurrences {
			occs[j] = convertSyncWindowSpan(&r.Occurrences[j])
		}
		out[i] = &paprikav1.SyncWindowRuleExplanation{
			Index:             clampInt32(r.Index),
			Kind:              string(r.Kind),
			Schedule:          r.Schedule,
			Duration:          r.Duration,
			Timezone:          r.Timezone,
			EffectiveTimezone: r.EffectiveTimezone,
			Stages:            r.Stages,
			AppliesToStage:    r.AppliesToStage,
			Valid:             r.Valid,
			Error:             r.Error,
			ActiveAtEvaluated: r.ActiveAtEvaluated,
			ActiveSpan:        convertSyncWindowSpan(r.ActiveSpan),
			NextSpan:          convertSyncWindowSpan(r.NextSpan),
			Occurrences:       occs,
		}
	}
	return out
}

func convertSyncWindowTransitions(transitions []syncwindow.Transition) []*paprikav1.SyncWindowTransition {
	if len(transitions) == 0 {
		return nil
	}
	out := make([]*paprikav1.SyncWindowTransition, len(transitions))
	for i := range transitions {
		tr := &transitions[i]
		out[i] = &paprikav1.SyncWindowTransition{
			AtUnixMs:    tr.At.UnixMilli(),
			RuleIndexes: toInt32Slice(tr.RuleIndexes),
			Summary:     tr.Summary,
		}
	}
	return out
}

func convertSyncWindowIntervals(intervals []syncwindow.ForecastInterval) []*paprikav1.SyncWindowForecastInterval {
	if len(intervals) == 0 {
		return nil
	}
	out := make([]*paprikav1.SyncWindowForecastInterval, len(intervals))
	for i := range intervals {
		iv := &intervals[i]
		out[i] = &paprikav1.SyncWindowForecastInterval{
			StartUnixMs:         iv.Start.UnixMilli(),
			EndUnixMs:           iv.End.UnixMilli(),
			Allowed:             iv.Allowed,
			Code:                string(iv.Code),
			Reason:              iv.Reason,
			ActiveRuleIndexes:   toInt32Slice(iv.ActiveRuleIndexes),
			BlockingRuleIndexes: toInt32Slice(iv.BlockingRuleIndexes),
			AllowingRuleIndexes: toInt32Slice(iv.AllowingRuleIndexes),
			ContainsEvaluatedAt: iv.ContainsEvaluatedAt,
		}
	}
	return out
}

func convertSyncWindowCombinedBlocks(blocks []syncwindow.CombinedBlockSpan) []*paprikav1.SyncWindowCombinedBlock {
	if len(blocks) == 0 {
		return nil
	}
	out := make([]*paprikav1.SyncWindowCombinedBlock, len(blocks))
	for i := range blocks {
		b := &blocks[i]
		out[i] = &paprikav1.SyncWindowCombinedBlock{
			StartUnixMs: b.Start.UnixMilli(),
			EndUnixMs:   b.End.UnixMilli(),
			RuleIndexes: toInt32Slice(b.RuleIndexes),
		}
	}
	return out
}

func toInt32Slice(values []int) []int32 {
	if len(values) == 0 {
		return nil
	}
	out := make([]int32, len(values))
	for i, v := range values {
		out[i] = clampInt32(v)
	}
	return out
}

func clampInt32(v int) int32 {
	if v > math.MaxInt32 {
		return math.MaxInt32
	}
	if v < math.MinInt32 {
		return math.MinInt32
	}
	return int32(v)
}

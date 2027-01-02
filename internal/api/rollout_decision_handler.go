package apiserver

import (
	"context"
	"errors"
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"
	"time"

	"connectrpc.com/connect"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"
	logf "sigs.k8s.io/controller-runtime/pkg/log"

	rolloutsv1alpha1 "github.com/benebsworth/paprika/api/rollouts/v1alpha1"
	"github.com/benebsworth/paprika/internal/api/auth"
	paprikav1 "github.com/benebsworth/paprika/internal/api/paprika/v1"
	"github.com/benebsworth/paprika/internal/engine"
)

const (
	rolloutHistoryProviderName = "rollout-decision-receipts"
	defaultHistoryPageSize     = 50
)

func (s *PaprikaServer) rolloutHistoryConfigured() bool {
	return s.client != nil
}

func (s *PaprikaServer) rolloutHistoryDataSourceStatus(
	ctx context.Context,
	namespace *string,
	unavailableReason string,
) *paprikav1.DataSourceStatus {
	absent := &paprikav1.DataSourceStatus{
		DataClass:         paprikav1.DataClass_DATA_CLASS_ROLLOUT_HISTORY,
		State:             paprikav1.DataState_DATA_STATE_NOT_CONFIGURED,
		UnavailableReason: unavailableReason,
	}
	if !s.rolloutHistoryConfigured() {
		return absent
	}
	var listOpts []client.ListOption
	if namespace != nil && strings.TrimSpace(*namespace) != "" {
		listOpts = append(listOpts, client.InNamespace(strings.TrimSpace(*namespace)))
	}
	var roList rolloutsv1alpha1.RolloutList
	if err := s.client.List(ctx, &roList, listOpts...); err != nil {
		return &paprikav1.DataSourceStatus{
			DataClass:         paprikav1.DataClass_DATA_CLASS_ROLLOUT_HISTORY,
			State:             paprikav1.DataState_DATA_STATE_ERROR,
			UnavailableReason: "rollout decision receipts could not be read",
		}
	}
	hasReceipts, latestObserved := s.latestAuthorizedRolloutReceiptTimestamp(ctx, roList.Items)
	if !hasReceipts {
		return absent
	}
	if latestObserved == 0 {
		latestObserved = s.now().UnixMilli()
	}
	return &paprikav1.DataSourceStatus{
		DataClass:        paprikav1.DataClass_DATA_CLASS_ROLLOUT_HISTORY,
		State:            paprikav1.DataState_DATA_STATE_OK,
		Provider:         rolloutHistoryProviderName,
		ObservedAtUnixMs: latestObserved,
		RetentionLimit:   uint32(rolloutsv1alpha1.DefaultRolloutDecisionReceiptLimit),
	}
}

func (s *PaprikaServer) latestAuthorizedRolloutReceiptTimestamp(
	ctx context.Context,
	items []rolloutsv1alpha1.Rollout,
) (hasReceipts bool, latestObserved int64) {
	authCache := s.newListReadAuthCache(auth.ResourceRollouts)
	for i := range items {
		ro := &items[i]
		if len(ro.Status.DecisionReceipts) == 0 || !authCache.allowsLabeled(ctx, ro) {
			continue
		}
		hasReceipts = true
		if ts := ro.Status.DecisionReceipts[0].DecidedAt.UnixMilli(); ts > latestObserved {
			latestObserved = ts
		}
	}
	return hasReceipts, latestObserved
}

// GetRolloutDecisionEvidence returns typed rollout gate evidence, durable
// decision receipts with bounded retention metadata, and live release/policy
// revalidation state.
func (s *PaprikaServer) GetRolloutDecisionEvidence(
	ctx context.Context,
	req *connect.Request[paprikav1.GetRolloutDecisionEvidenceRequest],
) (*connect.Response[paprikav1.GetRolloutDecisionEvidenceResponse], error) {
	if req == nil || req.Msg == nil {
		return nil, fleetInvalidArgument("request is required")
	}
	if err := validateFleetObjectTarget(req.Msg.Namespace, req.Msg.Name, "name"); err != nil {
		return nil, err
	}
	if s.client == nil {
		if _, err := s.authorizeOptionalNamespaceScope(ctx, &req.Msg.Namespace); err != nil {
			return nil, err
		}
		return connect.NewResponse(&paprikav1.GetRolloutDecisionEvidenceResponse{
			State:             paprikav1.DataState_DATA_STATE_NOT_CONFIGURED,
			Rollout:           &paprikav1.FleetObjectKey{Namespace: req.Msg.Namespace, Name: req.Msg.Name},
			GovernanceNotice:  engine.RolloutDecisionGovernanceNotice,
			EvaluatedAtUnixMs: s.now().UnixMilli(),
		}), nil
	}

	var ro rolloutsv1alpha1.Rollout
	if err := s.client.Get(ctx, client.ObjectKey{Namespace: req.Msg.Namespace, Name: req.Msg.Name}, &ro); err != nil {
		if apierrors.IsNotFound(err) {
			return nil, connect.NewError(connect.CodeNotFound, fmt.Errorf("rollout %s/%s not found", req.Msg.Namespace, req.Msg.Name))
		}
		return nil, fmt.Errorf("getting rollout: %w", err)
	}
	if !s.authorizeProjectFromLabels(ctx, &ro, auth.ResourceRollouts) {
		return nil, connect.NewError(connect.CodePermissionDenied, auth.ErrUnauthorized)
	}

	resp, err := buildRolloutDecisionEvidenceResponse(&ro, strings.TrimSpace(req.Msg.ReceiptId), s.now().UTC())
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(resp), nil
}

func buildRolloutDecisionEvidenceResponse(
	ro *rolloutsv1alpha1.Rollout,
	requestedReceiptID string,
	now time.Time,
) (*paprikav1.GetRolloutDecisionEvidenceResponse, error) {
	liveReleaseName, liveReleaseRev := engine.RolloutReleaseIdentity(ro)
	livePolicyID, livePolicyHash := engine.RolloutPolicyIdentity(ro)

	summaries := make([]*paprikav1.RolloutDecisionReceiptSummary, 0, len(ro.Status.DecisionReceipts))
	for i := range ro.Status.DecisionReceipts {
		r := &ro.Status.DecisionReceipts[i]
		matchesLive, _ := engine.ValidateReceiptMatchesLiveRollout(ro, r)
		summaries = append(summaries, rolloutReceiptSummaryToProto(r, matchesLive))
	}

	selected, persisted, selectedIsLatest, err := selectRolloutReceipt(ro, requestedReceiptID, now)
	if err != nil {
		return nil, err
	}

	matchesLive, revalidationReason := engine.ValidateReceiptMatchesLiveRollout(ro, &selected)
	advanceAvail, advanceReason := evaluateAdvanceAvailability(ro, &selected, persisted, selectedIsLatest, matchesLive, revalidationReason)

	limit := ro.Status.DecisionReceiptLimit
	if limit <= 0 {
		limit = rolloutsv1alpha1.DefaultRolloutDecisionReceiptLimit
	}
	var oldestUnixMs int64
	if ro.Status.OldestRetainedDecisionAt != nil {
		oldestUnixMs = ro.Status.OldestRetainedDecisionAt.UnixMilli()
	} else if len(ro.Status.DecisionReceipts) > 0 {
		oldestUnixMs = ro.Status.DecisionReceipts[len(ro.Status.DecisionReceipts)-1].DecidedAt.UnixMilli()
	}

	return &paprikav1.GetRolloutDecisionEvidenceResponse{
		State:                    paprikav1.DataState_DATA_STATE_OK,
		Rollout:                  &paprikav1.FleetObjectKey{Namespace: ro.Namespace, Name: ro.Name},
		StrategyType:             ro.Spec.Strategy.Type,
		RolloutPhase:             string(ro.Status.Phase),
		CanaryTrafficPercent:     engine.RolloutCanaryTrafficPercent(ro),
		LiveReleaseName:          liveReleaseName,
		LiveReleaseRevision:      liveReleaseRev,
		LivePolicyId:             livePolicyID,
		LivePolicyHash:           livePolicyHash,
		CurrentReceipt:           rolloutReceiptToProto(&selected, persisted),
		Receipts:                 summaries,
		RetentionLimit:           safeUint32FromInt32(limit),
		EvictedCount:             safeUint64FromInt64(ro.Status.DecisionReceiptsEvicted),
		OldestRetainedAtUnixMs:   oldestUnixMs,
		SelectedMatchesLive:      matchesLive,
		RevalidationReason:       revalidationReason,
		AdvanceAvailable:         advanceAvail,
		AdvanceUnavailableReason: advanceReason,
		GovernanceNotice:         engine.RolloutDecisionGovernanceNotice,
		EvaluatedAtUnixMs:        now.UnixMilli(),
	}, nil
}

func selectRolloutReceipt(
	ro *rolloutsv1alpha1.Rollout,
	requestedID string,
	now time.Time,
) (receipt rolloutsv1alpha1.RolloutDecisionReceipt, persisted, isLatest bool, err error) {
	if requestedID != "" {
		for i := range ro.Status.DecisionReceipts {
			if ro.Status.DecisionReceipts[i].ID == requestedID {
				return ro.Status.DecisionReceipts[i], true, i == 0, nil
			}
		}
		return rolloutsv1alpha1.RolloutDecisionReceipt{}, false, false, connect.NewError(
			connect.CodeNotFound,
			fmt.Errorf("decision receipt %q not found on rollout %s/%s", requestedID, ro.Namespace, ro.Name),
		)
	}
	if len(ro.Status.DecisionReceipts) > 0 {
		return ro.Status.DecisionReceipts[0], true, true, nil
	}
	return synthesizeLiveRolloutReceipt(ro, now), false, true, nil
}

// synthesizeLiveRolloutReceipt produces an honest, read-only evaluation when a
// Rollout has not yet persisted a durable decision receipt. Declared checks
// without observations report Missing (never Pass).
func synthesizeLiveRolloutReceipt(ro *rolloutsv1alpha1.Rollout, now time.Time) rolloutsv1alpha1.RolloutDecisionReceipt {
	declared := declaredRolloutChecks(&ro.Spec.Strategy, ro.Status.CurrentStepIndex)
	checks := make([]rolloutsv1alpha1.RolloutCheckEvidence, 0, len(declared)+1)
	observedAt := metav1.NewTime(now.UTC())
	for i := range declared {
		c := &declared[i]
		name := strings.TrimSpace(c.Name)
		if name == "" {
			name = c.Metric
		}
		if name == "" {
			name = c.Type
		}
		authority := rolloutsv1alpha1.RolloutAuthorityAutomatedCheck
		if c.DryRun {
			authority = rolloutsv1alpha1.RolloutAuthorityDryRun
		}
		checks = append(checks, rolloutsv1alpha1.RolloutCheckEvidence{
			Name:             name,
			CheckType:        c.Type,
			Metric:           c.Metric,
			Unit:             c.Unit,
			ThresholdDisplay: c.Threshold,
			Source:           checkSourceSummary(c),
			Outcome:          rolloutsv1alpha1.RolloutCheckMissing,
			Authority:        authority,
			DryRun:           c.DryRun,
			Eligible:         false,
			IneligibleReason: "no durable check observation has been recorded yet",
			ObservedAt:       &observedAt,
			Summary:          "No observation recorded yet; missing evidence cannot pass.",
		})
	}
	checks = append(checks, engine.BuildReadyReplicasCheck(ro, now))
	return engine.EvaluateRolloutDecision(ro, checks, "live-evaluator", now)
}

func declaredRolloutChecks(strategy *rolloutsv1alpha1.RolloutStrategy, stepIdx int32) []rolloutsv1alpha1.AnalysisCheck {
	if strategy == nil {
		return nil
	}
	var cfg *rolloutsv1alpha1.RolloutAnalysis
	switch strategy.Type {
	case "Canary":
		cfg = canaryAnalysisConfig(strategy.Canary, stepIdx)
	case "BlueGreen":
		if strategy.BlueGreen != nil {
			cfg = strategy.BlueGreen.Analysis
		}
	case "ABTest":
		if strategy.ABTest != nil {
			cfg = strategy.ABTest.Analysis
		}
	case "Mirror":
		if strategy.Mirror != nil {
			cfg = strategy.Mirror.Analysis
		}
	}
	if cfg == nil {
		return nil
	}
	return cfg.Checks
}

func canaryAnalysisConfig(c *rolloutsv1alpha1.CanaryStrategy, stepIdx int32) *rolloutsv1alpha1.RolloutAnalysis {
	if c == nil {
		return nil
	}
	if idx := int(stepIdx); idx >= 0 && idx < len(c.Steps) && c.Steps[idx].Analysis != nil {
		return c.Steps[idx].Analysis
	}
	return c.Analysis
}

func checkSourceSummary(c *rolloutsv1alpha1.AnalysisCheck) string {
	switch c.Type {
	case "http":
		return c.URL
	case "podMetrics":
		return "pods:" + c.PodSelector
	case "prometheus":
		return c.Address
	default:
		return c.Type
	}
}

func evaluateAdvanceAvailability(
	ro *rolloutsv1alpha1.Rollout,
	receipt *rolloutsv1alpha1.RolloutDecisionReceipt,
	persisted, isLatest, matchesLive bool,
	revalidationReason string,
) (available bool, reason string) {
	if persisted && !isLatest {
		return false, "Unavailable — historical receipt does not authorize a new action."
	}
	if !matchesLive {
		return false, "Unavailable — " + revalidationReason + "."
	}
	if isSettledOrAbortedRollout(ro) {
		return false, fmt.Sprintf("Unavailable — rollout is %s.", settledPhaseLabel(ro))
	}
	if ro.Spec.Strategy.Type == rollingStrategyType {
		return false, "Unavailable — " + rollingPromoteReason + "."
	}
	return advanceAvailabilityForOutcome(receipt.Outcome)
}

func settledPhaseLabel(ro *rolloutsv1alpha1.Rollout) string {
	if ro != nil && ro.Status.Phase != "" {
		return string(ro.Status.Phase)
	}
	return "Aborted"
}

func advanceAvailabilityForOutcome(outcome rolloutsv1alpha1.RolloutDecisionOutcome) (available bool, reason string) {
	switch outcome {
	case rolloutsv1alpha1.RolloutDecisionBlocked:
		return false, "Unavailable — decision is Blocked."
	case rolloutsv1alpha1.RolloutDecisionInconclusive:
		return false, "Unavailable — evidence is Inconclusive."
	case rolloutsv1alpha1.RolloutDecisionAborted:
		return false, "Unavailable — decision is Aborted."
	case rolloutsv1alpha1.RolloutDecisionAllowed:
		return true, ""
	default:
		return false, "Unavailable — decision state is unknown."
	}
}

func isSettledOrAbortedRollout(ro *rolloutsv1alpha1.Rollout) bool {
	if ro == nil || ro.Status.Abort {
		return true
	}
	switch ro.Status.Phase {
	case rolloutsv1alpha1.RolloutPhaseHealthy,
		rolloutsv1alpha1.RolloutPhaseRolledBack,
		rolloutsv1alpha1.RolloutPhaseAborted:
		return true
	case rolloutsv1alpha1.RolloutPhasePending,
		rolloutsv1alpha1.RolloutPhaseProgressing,
		rolloutsv1alpha1.RolloutPhasePaused,
		rolloutsv1alpha1.RolloutPhaseDegraded,
		rolloutsv1alpha1.RolloutPhaseFailed,
		"":
		return false
	default:
		return false
	}
}

// recordHumanRolloutDecision appends a durable human-authority decision receipt
// on Rollout status after an authorized PromoteRollout or AbortRollout action.
func (s *PaprikaServer) recordHumanRolloutDecision(
	ctx context.Context,
	ro *rolloutsv1alpha1.Rollout,
	outcome rolloutsv1alpha1.RolloutDecisionOutcome,
	actor, reason, message string,
) {
	if s.client == nil || ro == nil {
		return
	}
	now := s.now().UTC()
	var carriedChecks []rolloutsv1alpha1.RolloutCheckEvidence
	if len(ro.Status.DecisionReceipts) > 0 {
		prevChecks := ro.Status.DecisionReceipts[0].Checks
		for i := range prevChecks {
			if prevChecks[i].CheckType != "approval" {
				carriedChecks = append(carriedChecks, prevChecks[i])
			}
		}
	}
	if len(carriedChecks) == 0 {
		carriedChecks = append(carriedChecks, engine.BuildReadyReplicasCheck(ro, now))
	}
	receipt := engine.BuildHumanRolloutDecisionReceipt(ro, outcome, actor, reason, message, carriedChecks, now)
	engine.AppendRolloutDecisionReceipt(&ro.Status, &receipt, 0)
	if err := s.client.Status().Update(ctx, ro); err != nil {
		logf.FromContext(ctx).V(1).Info("Best-effort rollout decision status update failed", "rollout", ro.Name, "error", err)
	}
}

type rolloutHistoryFilters struct {
	apps        map[string]struct{}
	clusters    map[string]struct{}
	stages      map[string]struct{}
	sinceUnixMs int64
}

func (s *PaprikaServer) listRolloutHistoryLive(
	ctx context.Context,
	req *connect.Request[paprikav1.ListRolloutHistoryRequest],
) (*connect.Response[paprikav1.ListRolloutHistoryResponse], error) {
	var listOpts []client.ListOption
	if req.Msg.Namespace != nil && strings.TrimSpace(*req.Msg.Namespace) != "" {
		listOpts = append(listOpts, client.InNamespace(strings.TrimSpace(*req.Msg.Namespace)))
	}
	var roList rolloutsv1alpha1.RolloutList
	if err := s.client.List(ctx, &roList, listOpts...); err != nil {
		return nil, fmt.Errorf("listing rollouts for history: %w", err)
	}

	filters := rolloutHistoryFilters{
		apps:        objectKeySet(req.Msg.Applications),
		clusters:    objectKeySet(req.Msg.Clusters),
		stages:      lowerStringSet(req.Msg.Stages),
		sinceUnixMs: req.Msg.SinceUnixMs,
	}

	entries, oldestRetained := s.collectRolloutHistoryEntries(ctx, roList.Items, &filters)
	sortRolloutHistoryEntries(entries)
	stats := buildRolloutHistoryStats(entries, req.Msg.SinceUnixMs)
	page, nextCursor := paginateRolloutHistory(entries, req.Msg.PageSize, req.Msg.Cursor)

	return connect.NewResponse(&paprikav1.ListRolloutHistoryResponse{
		State:                  paprikav1.DataState_DATA_STATE_OK,
		Entries:                page,
		NextCursor:             nextCursor,
		Stats:                  stats,
		RetentionHorizonUnixMs: oldestRetained,
		RetentionLimit:         uint32(rolloutsv1alpha1.DefaultRolloutDecisionReceiptLimit),
	}), nil
}

func (s *PaprikaServer) collectRolloutHistoryEntries(
	ctx context.Context,
	items []rolloutsv1alpha1.Rollout,
	filters *rolloutHistoryFilters,
) (entries []*paprikav1.RolloutHistoryEntry, oldestRetained int64) {
	entries = make([]*paprikav1.RolloutHistoryEntry, 0)
	for i := range items {
		ro := &items[i]
		if !s.authorizeProjectFromLabels(ctx, ro, auth.ResourceRollouts) {
			continue
		}
		roEntries, roOldest := rolloutHistoryEntriesFromRollout(ro, filters)
		entries = append(entries, roEntries...)
		if roOldest > 0 && (oldestRetained == 0 || roOldest < oldestRetained) {
			oldestRetained = roOldest
		}
	}
	return entries, oldestRetained
}

func sortRolloutHistoryEntries(entries []*paprikav1.RolloutHistoryEntry) {
	sort.Slice(entries, func(i, j int) bool {
		if entries[i].FinishedAtUnixMs != entries[j].FinishedAtUnixMs {
			return entries[i].FinishedAtUnixMs > entries[j].FinishedAtUnixMs
		}
		return entries[i].Identity.GetName() < entries[j].Identity.GetName()
	})
}

func paginateRolloutHistory(
	entries []*paprikav1.RolloutHistoryEntry,
	rawPageSize uint32,
	cursor string,
) (page []*paprikav1.RolloutHistoryEntry, nextCursor string) {
	pageSize := int(rawPageSize)
	if pageSize <= 0 {
		pageSize = defaultHistoryPageSize
	}
	offset := parseHistoryCursor(cursor)
	if offset > len(entries) {
		offset = len(entries)
	}
	end := offset + pageSize
	if end < len(entries) {
		return entries[offset:end], strconv.Itoa(end)
	}
	return entries[offset:], ""
}

func rolloutHistoryEntriesFromRollout(
	ro *rolloutsv1alpha1.Rollout,
	filters *rolloutHistoryFilters,
) (entries []*paprikav1.RolloutHistoryEntry, oldest int64) {
	appName := rolloutAppName(ro)
	clusterKey := rolloutClusterKey(ro)
	if !rolloutMatchesHistoryFilters(ro.Namespace, appName, clusterKey, filters) {
		return nil, 0
	}

	if ro.Status.OldestRetainedDecisionAt != nil {
		oldest = ro.Status.OldestRetainedDecisionAt.UnixMilli()
	}

	stepsTotal := rolloutTotalSteps(ro)
	startedMs := ro.CreationTimestamp.UnixMilli()
	entries = make([]*paprikav1.RolloutHistoryEntry, 0, len(ro.Status.DecisionReceipts))

	for i := range ro.Status.DecisionReceipts {
		rec := &ro.Status.DecisionReceipts[i]
		finishedMs := rec.DecidedAt.UnixMilli()
		if oldest == 0 || (finishedMs > 0 && finishedMs < oldest) {
			oldest = finishedMs
		}
		if !receiptMatchesHistoryWindow(rec, finishedMs, filters) {
			continue
		}
		entries = append(entries, buildRolloutHistoryEntry(ro, rec, appName, clusterKey, startedMs, finishedMs, stepsTotal))
	}
	return entries, oldest
}

func rolloutAppName(ro *rolloutsv1alpha1.Rollout) string {
	if v := ro.Labels[engine.ApplicationNameLabelKey]; v != "" {
		return v
	}
	if ro.Spec.Target.Name != "" {
		return ro.Spec.Target.Name
	}
	return ro.Name
}

func rolloutMatchesHistoryFilters(
	namespace, appName string,
	clusterKey *paprikav1.FleetObjectKey,
	filters *rolloutHistoryFilters,
) bool {
	if len(filters.apps) > 0 {
		if _, ok := filters.apps[namespace+"/"+appName]; !ok {
			return false
		}
	}
	if len(filters.clusters) > 0 {
		if clusterKey == nil {
			return false
		}
		if _, ok := filters.clusters[clusterKey.Namespace+"/"+clusterKey.Name]; !ok {
			return false
		}
	}
	return true
}

func receiptMatchesHistoryWindow(
	rec *rolloutsv1alpha1.RolloutDecisionReceipt,
	finishedMs int64,
	filters *rolloutHistoryFilters,
) bool {
	if filters.sinceUnixMs > 0 && finishedMs < filters.sinceUnixMs {
		return false
	}
	if len(filters.stages) > 0 {
		if _, ok := filters.stages[strings.ToLower(rec.Stage)]; !ok {
			return false
		}
	}
	return true
}

func buildRolloutHistoryEntry(
	ro *rolloutsv1alpha1.Rollout,
	rec *rolloutsv1alpha1.RolloutDecisionReceipt,
	appName string,
	clusterKey *paprikav1.FleetObjectKey,
	startedMs, finishedMs int64,
	stepsTotal uint32,
) *paprikav1.RolloutHistoryEntry {
	durationMs := int64(0)
	if startedMs > 0 && finishedMs >= startedMs {
		durationMs = finishedMs - startedMs
	}
	return &paprikav1.RolloutHistoryEntry{
		Identity:         &paprikav1.FleetObjectKey{Namespace: ro.Namespace, Name: rec.ID},
		Application:      &paprikav1.FleetObjectKey{Namespace: ro.Namespace, Name: appName},
		Rollout:          &paprikav1.FleetObjectKey{Namespace: ro.Namespace, Name: ro.Name},
		Release:          &paprikav1.FleetObjectKey{Namespace: ro.Namespace, Name: rec.ReleaseName},
		Stage:            rec.Stage,
		Cluster:          clusterKey,
		Strategy:         ro.Spec.Strategy.Type,
		Outcome:          rolloutHistoryOutcomeFromReceipt(rec, ro),
		StartedAtUnixMs:  startedMs,
		FinishedAtUnixMs: finishedMs,
		DurationMs:       durationMs,
		StepsCompleted:   safeUint32FromInt32(rec.StepIndex),
		StepsTotal:       stepsTotal,
		FinalWeight:      rec.TrafficWeight,
		Revision:         rec.ReleaseRevision,
		Reason:           rec.Reason,
		Message:          rec.Message,
		TriggeredBy:      rec.Actor,
	}
}

func buildRolloutHistoryStats(entries []*paprikav1.RolloutHistoryEntry, sinceUnixMs int64) *paprikav1.RolloutHistoryStats {
	stats := &paprikav1.RolloutHistoryStats{
		State:             paprikav1.DataState_DATA_STATE_OK,
		Total:             uint64(len(entries)),
		SampleSize:        uint64(len(entries)),
		WindowStartUnixMs: sinceUnixMs,
	}
	if len(entries) == 0 {
		return stats
	}
	durations := make([]int64, 0, len(entries))
	oldestEntry := int64(0)
	for _, e := range entries {
		if oldestEntry == 0 || (e.FinishedAtUnixMs > 0 && e.FinishedAtUnixMs < oldestEntry) {
			oldestEntry = e.FinishedAtUnixMs
		}
		if e.DurationMs > 0 {
			durations = append(durations, e.DurationMs)
		}
		tallyRolloutHistoryOutcome(stats, e.Outcome)
	}
	if stats.WindowStartUnixMs == 0 {
		stats.WindowStartUnixMs = oldestEntry
	}
	stats.MedianDurationMs, stats.P90DurationMs = durationPercentiles(durations)
	return stats
}

func tallyRolloutHistoryOutcome(stats *paprikav1.RolloutHistoryStats, outcome paprikav1.RolloutOutcome) {
	switch outcome {
	case paprikav1.RolloutOutcome_ROLLOUT_OUTCOME_SUCCEEDED:
		stats.Succeeded++
	case paprikav1.RolloutOutcome_ROLLOUT_OUTCOME_ABORTED:
		stats.Aborted++
	case paprikav1.RolloutOutcome_ROLLOUT_OUTCOME_FAILED:
		stats.Failed++
	case paprikav1.RolloutOutcome_ROLLOUT_OUTCOME_ROLLED_BACK:
		stats.RolledBack++
	case paprikav1.RolloutOutcome_ROLLOUT_OUTCOME_SUPERSEDED,
		paprikav1.RolloutOutcome_ROLLOUT_OUTCOME_UNSPECIFIED:
	}
}

func durationPercentiles(durations []int64) (median, p90 int64) {
	if len(durations) == 0 {
		return 0, 0
	}
	sort.Slice(durations, func(i, j int) bool { return durations[i] < durations[j] })
	median = durations[len(durations)/2]
	p90Idx := int(math.Ceil(float64(len(durations))*0.9)) - 1
	if p90Idx < 0 {
		p90Idx = 0
	}
	if p90Idx >= len(durations) {
		p90Idx = len(durations) - 1
	}
	return median, durations[p90Idx]
}

func rolloutHistoryOutcomeFromReceipt(rec *rolloutsv1alpha1.RolloutDecisionReceipt, ro *rolloutsv1alpha1.Rollout) paprikav1.RolloutOutcome {
	switch rec.Outcome {
	case rolloutsv1alpha1.RolloutDecisionAllowed:
		return paprikav1.RolloutOutcome_ROLLOUT_OUTCOME_SUCCEEDED
	case rolloutsv1alpha1.RolloutDecisionAborted:
		if ro.Status.Phase == rolloutsv1alpha1.RolloutPhaseRolledBack {
			return paprikav1.RolloutOutcome_ROLLOUT_OUTCOME_ROLLED_BACK
		}
		return paprikav1.RolloutOutcome_ROLLOUT_OUTCOME_ABORTED
	case rolloutsv1alpha1.RolloutDecisionBlocked, rolloutsv1alpha1.RolloutDecisionInconclusive:
		return paprikav1.RolloutOutcome_ROLLOUT_OUTCOME_FAILED
	default:
		return paprikav1.RolloutOutcome_ROLLOUT_OUTCOME_UNSPECIFIED
	}
}

func rolloutClusterKey(ro *rolloutsv1alpha1.Rollout) *paprikav1.FleetObjectKey {
	if ro.Spec.Cluster == nil || ro.Spec.Cluster.Name == "" {
		return nil
	}
	ns := ro.Spec.Cluster.Namespace
	if ns == "" {
		ns = ro.Namespace
	}
	return &paprikav1.FleetObjectKey{Namespace: ns, Name: ro.Spec.Cluster.Name}
}

func rolloutTotalSteps(ro *rolloutsv1alpha1.Rollout) uint32 {
	if ro.Spec.Strategy.Type == "Canary" && ro.Spec.Strategy.Canary != nil {
		return safeUint32FromInt(len(ro.Spec.Strategy.Canary.Steps))
	}
	return 1
}

func rolloutReceiptToProto(rec *rolloutsv1alpha1.RolloutDecisionReceipt, persisted bool) *paprikav1.RolloutDecisionReceiptView {
	checks := make([]*paprikav1.RolloutCheckEvidenceView, 0, len(rec.Checks))
	for i := range rec.Checks {
		checks = append(checks, rolloutCheckToProto(&rec.Checks[i]))
	}
	return &paprikav1.RolloutDecisionReceiptView{
		Id:               rec.ID,
		ReleaseName:      rec.ReleaseName,
		ReleaseRevision:  rec.ReleaseRevision,
		Stage:            rec.Stage,
		StepIndex:        rec.StepIndex,
		TrafficWeight:    rec.TrafficWeight,
		PolicyId:         rec.PolicyID,
		PolicyHash:       rec.PolicyHash,
		Outcome:          rolloutDecisionOutcomeToProto(rec.Outcome),
		Authority:        rolloutDecisionAuthorityToProto(rec.Authority),
		Actor:            rec.Actor,
		Reason:           rec.Reason,
		Message:          rec.Message,
		PassedChecks:     safeUint32FromInt32(rec.PassedChecks),
		FailedChecks:     safeUint32FromInt32(rec.FailedChecks),
		IneligibleChecks: safeUint32FromInt32(rec.IneligibleChecks),
		DryRunChecks:     safeUint32FromInt32(rec.DryRunChecks),
		DecidedAtUnixMs:  rec.DecidedAt.UnixMilli(),
		Persisted:        persisted,
		Checks:           checks,
	}
}

func rolloutReceiptSummaryToProto(rec *rolloutsv1alpha1.RolloutDecisionReceipt, matchesLive bool) *paprikav1.RolloutDecisionReceiptSummary {
	return &paprikav1.RolloutDecisionReceiptSummary{
		Id:               rec.ID,
		ReleaseName:      rec.ReleaseName,
		ReleaseRevision:  rec.ReleaseRevision,
		Stage:            rec.Stage,
		PolicyId:         rec.PolicyID,
		Outcome:          rolloutDecisionOutcomeToProto(rec.Outcome),
		Authority:        rolloutDecisionAuthorityToProto(rec.Authority),
		Actor:            rec.Actor,
		PassedChecks:     safeUint32FromInt32(rec.PassedChecks),
		FailedChecks:     safeUint32FromInt32(rec.FailedChecks),
		IneligibleChecks: safeUint32FromInt32(rec.IneligibleChecks),
		DecidedAtUnixMs:  rec.DecidedAt.UnixMilli(),
		MatchesLive:      matchesLive,
	}
}

func rolloutCheckToProto(c *rolloutsv1alpha1.RolloutCheckEvidence) *paprikav1.RolloutCheckEvidenceView {
	out := &paprikav1.RolloutCheckEvidenceView{
		Name:                c.Name,
		CheckType:           c.CheckType,
		Metric:              c.Metric,
		Unit:                c.Unit,
		ThresholdOperator:   c.ThresholdOperator,
		ThresholdValue:      c.ThresholdValue,
		ThresholdDisplay:    c.ThresholdDisplay,
		ObservedValue:       c.ObservedValue,
		BaselineValue:       c.BaselineValue,
		Samples:             c.Samples,
		Failures:            c.Failures,
		MinSamples:          c.MinSamples,
		CoveragePercent:     c.CoveragePercent,
		MinCoveragePercent:  c.MinCoveragePercent,
		WindowSeconds:       c.WindowSeconds,
		MaxStalenessSeconds: c.MaxStalenessSeconds,
		FreshnessSeconds:    c.FreshnessSeconds,
		Source:              c.Source,
		Outcome:             rolloutCheckOutcomeToProto(c.Outcome),
		Authority:           rolloutDecisionAuthorityToProto(c.Authority),
		DryRun:              c.DryRun,
		Eligible:            c.Eligible,
		IneligibleReason:    c.IneligibleReason,
		Summary:             c.Summary,
	}
	if c.ObservedAt != nil {
		out.ObservedAtUnixMs = c.ObservedAt.UnixMilli()
	}
	return out
}

func rolloutDecisionOutcomeToProto(v rolloutsv1alpha1.RolloutDecisionOutcome) paprikav1.RolloutDecisionOutcome {
	switch v {
	case rolloutsv1alpha1.RolloutDecisionAllowed:
		return paprikav1.RolloutDecisionOutcome_ROLLOUT_DECISION_OUTCOME_ALLOWED
	case rolloutsv1alpha1.RolloutDecisionBlocked:
		return paprikav1.RolloutDecisionOutcome_ROLLOUT_DECISION_OUTCOME_BLOCKED
	case rolloutsv1alpha1.RolloutDecisionAborted:
		return paprikav1.RolloutDecisionOutcome_ROLLOUT_DECISION_OUTCOME_ABORTED
	case rolloutsv1alpha1.RolloutDecisionInconclusive:
		return paprikav1.RolloutDecisionOutcome_ROLLOUT_DECISION_OUTCOME_INCONCLUSIVE
	default:
		return paprikav1.RolloutDecisionOutcome_ROLLOUT_DECISION_OUTCOME_UNSPECIFIED
	}
}

func rolloutCheckOutcomeToProto(v rolloutsv1alpha1.RolloutCheckOutcome) paprikav1.RolloutCheckOutcome {
	switch v {
	case rolloutsv1alpha1.RolloutCheckPass:
		return paprikav1.RolloutCheckOutcome_ROLLOUT_CHECK_OUTCOME_PASS
	case rolloutsv1alpha1.RolloutCheckFail:
		return paprikav1.RolloutCheckOutcome_ROLLOUT_CHECK_OUTCOME_FAIL
	case rolloutsv1alpha1.RolloutCheckMissing:
		return paprikav1.RolloutCheckOutcome_ROLLOUT_CHECK_OUTCOME_MISSING
	case rolloutsv1alpha1.RolloutCheckStale:
		return paprikav1.RolloutCheckOutcome_ROLLOUT_CHECK_OUTCOME_STALE
	case rolloutsv1alpha1.RolloutCheckPartial:
		return paprikav1.RolloutCheckOutcome_ROLLOUT_CHECK_OUTCOME_PARTIAL
	case rolloutsv1alpha1.RolloutCheckError:
		return paprikav1.RolloutCheckOutcome_ROLLOUT_CHECK_OUTCOME_ERROR
	case rolloutsv1alpha1.RolloutCheckInconclusive:
		return paprikav1.RolloutCheckOutcome_ROLLOUT_CHECK_OUTCOME_INCONCLUSIVE
	default:
		return paprikav1.RolloutCheckOutcome_ROLLOUT_CHECK_OUTCOME_UNSPECIFIED
	}
}

func rolloutDecisionAuthorityToProto(v rolloutsv1alpha1.RolloutDecisionAuthority) paprikav1.RolloutDecisionAuthority {
	switch v {
	case rolloutsv1alpha1.RolloutAuthorityAutomatedCheck:
		return paprikav1.RolloutDecisionAuthority_ROLLOUT_DECISION_AUTHORITY_AUTOMATED_CHECK
	case rolloutsv1alpha1.RolloutAuthorityHumanApproval:
		return paprikav1.RolloutDecisionAuthority_ROLLOUT_DECISION_AUTHORITY_HUMAN_APPROVAL
	case rolloutsv1alpha1.RolloutAuthorityDryRun:
		return paprikav1.RolloutDecisionAuthority_ROLLOUT_DECISION_AUTHORITY_DRY_RUN
	default:
		return paprikav1.RolloutDecisionAuthority_ROLLOUT_DECISION_AUTHORITY_UNSPECIFIED
	}
}

func objectKeySet(keys []*paprikav1.FleetObjectKey) map[string]struct{} {
	if len(keys) == 0 {
		return nil
	}
	set := make(map[string]struct{}, len(keys))
	for _, k := range keys {
		if k == nil {
			continue
		}
		set[k.Namespace+"/"+k.Name] = struct{}{}
	}
	return set
}

func lowerStringSet(vals []string) map[string]struct{} {
	if len(vals) == 0 {
		return nil
	}
	set := make(map[string]struct{}, len(vals))
	for _, v := range vals {
		set[strings.ToLower(strings.TrimSpace(v))] = struct{}{}
	}
	return set
}

func parseHistoryCursor(cursor string) int {
	if strings.TrimSpace(cursor) == "" {
		return 0
	}
	n, err := strconv.Atoi(strings.TrimSpace(cursor))
	if err != nil || n < 0 {
		return 0
	}
	return n
}

func safeUint32FromInt32(v int32) uint32 {
	if v <= 0 {
		return 0
	}
	return uint32(v)
}

func safeUint32FromInt(v int) uint32 {
	if v <= 0 {
		return 0
	}
	if v > math.MaxUint32 {
		return math.MaxUint32
	}
	return uint32(v)
}

func safeUint64FromInt64(v int64) uint64 {
	if v <= 0 {
		return 0
	}
	return uint64(v)
}

const (
	rollingStrategyType = "Rolling"
	// rollingPromoteReason says why promoting a rolling update is refused rather
	// than accepted and ignored: it has no step or wait to skip.
	rollingPromoteReason = "a rolling update moves on by itself as its new pods become ready, so there is nothing to promote"
)

func validatePromoteReauthorization(ro *rolloutsv1alpha1.Rollout) error {
	if isSettledOrAbortedRollout(ro) {
		return connect.NewError(
			connect.CodeFailedPrecondition,
			errors.New("cannot promote a settled or aborted rollout; revalidate live rollout state"),
		)
	}
	if ro.Spec.Strategy.Type == rollingStrategyType {
		return connect.NewError(connect.CodeFailedPrecondition, errors.New(rollingPromoteReason))
	}
	return nil
}

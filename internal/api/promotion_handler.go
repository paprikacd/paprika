package apiserver

import (
	"context"
	"errors"
	"fmt"
	"math"
	"slices"
	"strings"

	"connectrpc.com/connect"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"

	pipelinesv1alpha1 "github.com/benebsworth/paprika/api/pipelines/v1alpha1"
	"github.com/benebsworth/paprika/internal/api/auth"
	paprikav1 "github.com/benebsworth/paprika/internal/api/paprika/v1"
	"github.com/benebsworth/paprika/internal/engine"
	"github.com/benebsworth/paprika/internal/journal"
)

const (
	promotionReadyConditionName = "PromotionReady"
	promotionGovernanceNotice   = "Candidate promotion approval authorizes this exact source release UID and desired target configuration via paprika.io/promote. Generic stage ApproveGate is a separate operation; durable gate decision receipts are tracked in #235."
)

// GetApplicationPromotion projects accepted deployment intent, pending promotion
// candidate identity, target configuration fingerprints, verification attempts,
// and review/retry eligibility without mutating the Application.
func (s *PaprikaServer) GetApplicationPromotion(
	ctx context.Context,
	req *connect.Request[paprikav1.GetApplicationPromotionRequest],
) (*connect.Response[paprikav1.GetApplicationPromotionResponse], error) {
	if strings.TrimSpace(req.Msg.Namespace) == "" || strings.TrimSpace(req.Msg.Name) == "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("namespace and name are required"))
	}

	app, err := s.fetchAndAuthorizePromotionApp(ctx, req.Msg.Namespace, req.Msg.Name, auth.ActionRead)
	if err != nil {
		return nil, err
	}

	resp, err := s.buildApplicationPromotionResponse(ctx, app)
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(resp), nil
}

// ApproveApplicationPromotion records candidate-specific approval bound to the
// exact reviewed Application UID, generation, source Release UID, and target
// configuration hash. Generic stage ApproveGate does not stand in for this RPC.
func (s *PaprikaServer) ApproveApplicationPromotion(
	ctx context.Context,
	req *connect.Request[paprikav1.ApproveApplicationPromotionRequest],
) (*connect.Response[paprikav1.ApproveApplicationPromotionResponse], error) {
	if err := validatePromotionActionBindings(
		req.Msg.Namespace, req.Msg.Name,
		req.Msg.ExpectedApplicationUid, req.Msg.ExpectedSourceReleaseUid, req.Msg.ExpectedTargetConfigHash,
	); err != nil {
		return nil, connect.NewError(connect.CodeInvalidArgument, err)
	}

	app, err := s.fetchAndAuthorizePromotionApp(ctx, req.Msg.Namespace, req.Msg.Name, auth.ActionWrite)
	if err != nil {
		return nil, err
	}

	liveHash, err := validateBoundPromotionAction(
		app,
		req.Msg.ExpectedApplicationUid,
		req.Msg.ExpectedGeneration,
		req.Msg.ExpectedSourceReleaseUid,
		req.Msg.ExpectedTargetConfigHash,
		"AwaitingApproval",
	)
	if err != nil {
		return nil, connect.NewError(connect.CodeFailedPrecondition, err)
	}
	candidate := app.Status.Promotion
	if candidate.VerificationConfigHash != liveHash {
		return nil, connect.NewError(connect.CodeFailedPrecondition,
			errors.New("target configuration changed since candidate verification completed; wait for re-verification and refresh promotion review"))
	}

	if err := s.patchPromotionAnnotation(ctx, app, engine.PromotionApprovalAnnotation, candidate.SourceReleaseUID,
		"application changed concurrently while approving promotion candidate; refresh review and retry",
		"recording promotion candidate approval",
	); err != nil {
		return nil, err
	}

	s.recordApplicationJournalEvent(ctx, app, &journal.EventRecord{
		ReleaseName:   candidate.SourceRelease,
		ReleaseUID:    candidate.SourceReleaseUID,
		ConfigHash:    liveHash,
		Category:      journal.CategoryApproval,
		Operation:     "Approval",
		Title:         "Approval bound",
		Status:        journal.StatusPassed,
		ResultSummary: "Promotion candidate approved for target configuration",
	})

	return connect.NewResponse(&paprikav1.ApproveApplicationPromotionResponse{
		ApplicationNamespace: app.Namespace,
		ApplicationName:      app.Name,
		SourceReleaseName:    candidate.SourceRelease,
		SourceReleaseUid:     candidate.SourceReleaseUID,
		TargetConfigHash:     liveHash,
		ResourceVersion:      app.ResourceVersion,
	}), nil
}

// RetryApplicationPromotionVerification requests a bounded fresh verification
// attempt (max 32 attempts per source release) bound to the exact reviewed
// candidate UID and desired target configuration.
func (s *PaprikaServer) RetryApplicationPromotionVerification(
	ctx context.Context,
	req *connect.Request[paprikav1.RetryApplicationPromotionVerificationRequest],
) (*connect.Response[paprikav1.RetryApplicationPromotionVerificationResponse], error) {
	if err := validatePromotionActionBindings(
		req.Msg.Namespace, req.Msg.Name,
		req.Msg.ExpectedApplicationUid, req.Msg.ExpectedSourceReleaseUid, req.Msg.ExpectedTargetConfigHash,
	); err != nil {
		return nil, connect.NewError(connect.CodeInvalidArgument, err)
	}

	app, err := s.fetchAndAuthorizePromotionApp(ctx, req.Msg.Namespace, req.Msg.Name, auth.ActionWrite)
	if err != nil {
		return nil, err
	}

	liveHash, err := validateBoundPromotionAction(
		app,
		req.Msg.ExpectedApplicationUid,
		req.Msg.ExpectedGeneration,
		req.Msg.ExpectedSourceReleaseUid,
		req.Msg.ExpectedTargetConfigHash,
		"Failed",
	)
	if err != nil {
		return nil, connect.NewError(connect.CodeFailedPrecondition, err)
	}
	candidate := app.Status.Promotion
	if retryErr := s.validatePromotionRetryPreconditions(ctx, candidate); retryErr != nil {
		return nil, connect.NewError(connect.CodeFailedPrecondition, retryErr)
	}

	token, err := allocateFreshPromotionToken(candidate)
	if err != nil {
		return nil, err
	}

	if err := s.patchPromotionAnnotation(ctx, app, engine.PromotionRetryAnnotation, candidate.SourceReleaseUID+":"+token,
		"application changed concurrently while requesting verification retry; refresh review and retry",
		"recording promotion verification retry",
	); err != nil {
		return nil, err
	}

	return connect.NewResponse(&paprikav1.RetryApplicationPromotionVerificationResponse{
		ApplicationNamespace:     app.Namespace,
		ApplicationName:          app.Name,
		SourceReleaseName:        candidate.SourceRelease,
		SourceReleaseUid:         candidate.SourceReleaseUID,
		VerificationAttemptToken: token,
		AttemptsUsed:             safeUint32(len(candidate.ConsumedVerificationAttempts) + 1),
		AttemptsLimit:            engine.PromotionRetryLimit,
		TargetConfigHash:         liveHash,
		ResourceVersion:          app.ResourceVersion,
	}), nil
}

func (s *PaprikaServer) fetchAndAuthorizePromotionApp(
	ctx context.Context,
	namespace, name string,
	action auth.Action,
) (*pipelinesv1alpha1.Application, error) {
	var app pipelinesv1alpha1.Application
	if err := s.client.Get(ctx, client.ObjectKey{Namespace: namespace, Name: name}, &app); err != nil {
		if apierrors.IsNotFound(err) {
			return nil, connect.NewError(connect.CodeNotFound, fmt.Errorf("application %s/%s not found", namespace, name))
		}
		return nil, fmt.Errorf("getting application: %w", err)
	}
	if err := s.authorizeApplication(ctx, action, &app); err != nil {
		return nil, connect.NewError(connect.CodePermissionDenied, err)
	}
	return &app, nil
}

func (s *PaprikaServer) validatePromotionRetryPreconditions(
	ctx context.Context,
	candidate *pipelinesv1alpha1.ApplicationPromotionStatus,
) error {
	if len(candidate.ConsumedVerificationAttempts) >= engine.PromotionRetryLimit {
		return fmt.Errorf("candidate has consumed all %d verification retries; a new upstream Release is required", engine.PromotionRetryLimit)
	}
	if candidate.VerificationPipelineRef != "" && s.k8sClient != nil && s.controlPlaneNamespace != "" {
		if stopErr := engine.ValidatePipelineJobsStopped(ctx, s.k8sClient, s.controlPlaneNamespace, candidate.VerificationPipelineRef); stopErr != nil {
			return fmt.Errorf("checking active verification jobs: %w", stopErr)
		}
	}
	return nil
}

func (s *PaprikaServer) patchPromotionAnnotation(
	ctx context.Context,
	app *pipelinesv1alpha1.Application,
	key, value, conflictMsg, errCtx string,
) error {
	base := app.DeepCopy()
	if app.Annotations == nil {
		app.Annotations = make(map[string]string)
	}
	app.Annotations[key] = value
	if err := s.client.Patch(ctx, app, client.MergeFromWithOptions(base, client.MergeFromWithOptimisticLock{})); err != nil {
		if apierrors.IsConflict(err) {
			return connect.NewError(connect.CodeFailedPrecondition, errors.New(conflictMsg))
		}
		return fmt.Errorf("%s: %w", errCtx, err)
	}
	return nil
}

func validatePromotionActionBindings(namespace, name, appUID, sourceReleaseUID, configHash string) error {
	if strings.TrimSpace(namespace) == "" || strings.TrimSpace(name) == "" {
		return errors.New("namespace and name are required")
	}
	if strings.TrimSpace(appUID) == "" || strings.TrimSpace(sourceReleaseUID) == "" || strings.TrimSpace(configHash) == "" {
		return errors.New("expected_application_uid, expected_source_release_uid, and expected_target_config_hash are required to bind candidate actions")
	}
	return nil
}

func validateBoundPromotionAction(
	app *pipelinesv1alpha1.Application,
	expectedAppUID string,
	expectedGeneration int64,
	expectedSourceReleaseUID string,
	expectedTargetConfigHash string,
	requiredPhase string,
) (string, error) {
	if err := validateAppPromotionBinding(app, expectedAppUID, expectedGeneration); err != nil {
		return "", err
	}
	if err := validateCandidatePromotionBinding(app.Status.Promotion, expectedSourceReleaseUID, requiredPhase); err != nil {
		return "", err
	}
	liveHash, err := engine.PromotionVerificationConfigHash(&app.Spec)
	if err != nil {
		return "", fmt.Errorf("compute target configuration hash: %w", err)
	}
	if liveHash != expectedTargetConfigHash {
		return "", errors.New("desired target configuration changed since promotion review; refresh review before acting")
	}
	return liveHash, nil
}

func validateAppPromotionBinding(app *pipelinesv1alpha1.Application, expectedAppUID string, expectedGeneration int64) error {
	if string(app.UID) != expectedAppUID {
		return fmt.Errorf("application identity changed since promotion review (expected UID %q, live UID %q); refresh review", expectedAppUID, string(app.UID))
	}
	if expectedGeneration > 0 && app.Generation != expectedGeneration {
		return fmt.Errorf("application spec generation changed since promotion review (expected %d, live %d); refresh review", expectedGeneration, app.Generation)
	}
	if app.Spec.Trigger == nil || app.Spec.Trigger.Type != pipelinesv1alpha1.ApplicationTriggerPromotion {
		return errors.New("application does not use a Promotion trigger")
	}
	return nil
}

func validateCandidatePromotionBinding(candidate *pipelinesv1alpha1.ApplicationPromotionStatus, expectedSourceReleaseUID, requiredPhase string) error {
	if candidate == nil || candidate.SourceReleaseUID == "" {
		return errors.New("no promotion candidate is currently pending review")
	}
	if candidate.SourceReleaseUID != expectedSourceReleaseUID {
		return fmt.Errorf("promotion candidate changed since review (expected release UID %q, live UID %q); refresh review", expectedSourceReleaseUID, candidate.SourceReleaseUID)
	}
	if candidate.Phase != requiredPhase {
		return fmt.Errorf("candidate phase is %q (expected %q); refresh promotion review", candidate.Phase, requiredPhase)
	}
	return nil
}

func allocateFreshPromotionToken(candidate *pipelinesv1alpha1.ApplicationPromotionStatus) (string, error) {
	for range 8 {
		token, err := engine.NewPromotionRetryToken()
		if err != nil {
			return "", fmt.Errorf("allocate promotion retry token: %w", err)
		}
		if token != candidate.VerificationAttempt && !slices.Contains(candidate.ConsumedVerificationAttempts, token) {
			return token, nil
		}
	}
	return "", errors.New("failed to generate unique promotion retry token")
}

func (s *PaprikaServer) buildApplicationPromotionResponse(
	ctx context.Context,
	app *pipelinesv1alpha1.Application,
) (*paprikav1.GetApplicationPromotionResponse, error) {
	desiredHash, err := engine.PromotionVerificationConfigHash(&app.Spec)
	if err != nil {
		return nil, fmt.Errorf("computing desired promotion target hash: %w", err)
	}

	targetStage, targetCluster := s.resolvePromotionTarget(ctx, app)
	accepted := s.buildAcceptedDeploymentSnapshot(ctx, app, desiredHash, targetStage, targetCluster)
	configured := app.Spec.Trigger != nil && app.Spec.Trigger.Type == pipelinesv1alpha1.ApplicationTriggerPromotion

	resp := &paprikav1.GetApplicationPromotionResponse{
		Namespace:                    app.Namespace,
		Name:                         app.Name,
		ApplicationUid:               string(app.UID),
		Generation:                   app.Generation,
		ObservedGeneration:           app.Status.ObservedGeneration,
		ResourceVersion:              app.ResourceVersion,
		SyncPolicy:                   string(app.Spec.SyncPolicy),
		Configured:                   configured,
		TargetStage:                  targetStage,
		TargetCluster:                targetCluster,
		DesiredTargetConfigHash:      desiredHash,
		AcceptedMatchesDesiredConfig: accepted.ConfigHash != "" && accepted.ConfigHash == desiredHash,
		AcceptedDeployment:           accepted,
		GovernanceNotice:             promotionGovernanceNotice,
	}

	if !configured {
		resp.State = paprikav1.PromotionReviewState_PROMOTION_REVIEW_STATE_NOT_CONFIGURED
		resp.StateLabel = "Not configured"
		resp.ProductionStatusNotice = buildProductionStatusNotice(targetStage, accepted, nil)
		return resp, nil
	}

	resp.RouteLabel = buildPromotionRouteLabel(app, targetStage)
	cond := findAppCondition(app.Status.Conditions, promotionReadyConditionName)
	candidate := s.buildPromotionCandidateDetail(ctx, app, desiredHash)
	resp.Candidate = candidate
	resp.EvidenceObservedAtUnixMs = resolveEvidenceObservedAt(app, accepted, cond)

	state, stateLabel, blockedReason, blockedMsg := classifyPromotionReviewState(app, candidate, cond, desiredHash)
	resp.State = state
	resp.StateLabel = stateLabel
	resp.BlockedReason = blockedReason
	resp.BlockedMessage = blockedMsg
	resp.Checks = buildPromotionChecks(app, candidate, cond, state, resp.RouteLabel, desiredHash)
	resp.CanApprove, resp.ApproveDisabledReason = evaluatePromotionApproveAction(app, candidate, state)
	resp.CanRetryVerification, resp.RetryDisabledReason = evaluatePromotionRetryAction(candidate, state)
	resp.ProductionStatusNotice = buildProductionStatusNotice(targetStage, accepted, candidate)
	return resp, nil
}

func (s *PaprikaServer) resolvePromotionTarget(ctx context.Context, app *pipelinesv1alpha1.Application) (stageName, clusterName string) {
	stageName = app.Status.CurrentStage
	if stageName == "" && len(app.Spec.Stages) > 0 {
		stageName = app.Spec.Stages[0].Name
	}
	if stageName == "" {
		return "", ""
	}
	var stage pipelinesv1alpha1.Stage
	if err := s.client.Get(ctx, client.ObjectKey{Namespace: app.Namespace, Name: stageName}, &stage); err == nil {
		clusterName = stage.Spec.Cluster.Name
		if clusterName == "" {
			clusterName = "in-cluster"
		}
	}
	return stageName, clusterName
}

func (s *PaprikaServer) buildAcceptedDeploymentSnapshot(
	ctx context.Context,
	app *pipelinesv1alpha1.Application,
	desiredHash, targetStage, targetCluster string,
) *paprikav1.PromotionDeploymentSnapshot {
	snap := &paprikav1.PromotionDeploymentSnapshot{
		TargetStage:   targetStage,
		TargetCluster: targetCluster,
		ConfigHash:    resolveAcceptedConfigHash(app, desiredHash),
	}
	applyDeploymentObservation(snap, app)
	s.enrichAcceptedReleaseMetadata(ctx, app, snap)
	snap.Deployed = snap.ReleaseName != "" || snap.Revision != ""
	return snap
}

func resolveAcceptedConfigHash(app *pipelinesv1alpha1.Application, desiredHash string) string {
	if app.Status.AcceptedDeployment != nil {
		if h, err := engine.PromotionVerificationConfigHash(app.Status.AcceptedDeployment); err == nil {
			return h
		}
		return ""
	}
	if app.Status.ReleaseRef != "" {
		return desiredHash
	}
	return ""
}

func applyDeploymentObservation(snap *paprikav1.PromotionDeploymentSnapshot, app *pipelinesv1alpha1.Application) {
	if obs := app.Status.DeploymentObservation; obs != nil {
		snap.ReleaseName = obs.Release
		snap.ReleaseUid = obs.ReleaseUID
		snap.Revision = obs.Revision
		snap.ObservedGeneration = obs.ObservedGeneration
		if !obs.ObservedAt.IsZero() {
			snap.ObservedAtUnixMs = obs.ObservedAt.UnixMilli()
		}
	}
	snap.ReleaseName = firstNonEmpty(snap.ReleaseName, app.Status.ReleaseRef)
	snap.Revision = firstNonEmpty(snap.Revision, app.Status.AppliedRevision, app.Status.SourceRevision)
}

func (s *PaprikaServer) enrichAcceptedReleaseMetadata(
	ctx context.Context,
	app *pipelinesv1alpha1.Application,
	snap *paprikav1.PromotionDeploymentSnapshot,
) {
	if snap.ReleaseName != "" {
		var rel pipelinesv1alpha1.Release
		if err := s.client.Get(ctx, client.ObjectKey{Namespace: app.Namespace, Name: snap.ReleaseName}, &rel); err == nil {
			snap.ReleaseUid = firstNonEmpty(snap.ReleaseUid, string(rel.UID))
			snap.ComponentDigest = extractReleaseDigest(&rel)
		}
	}
	snap.ComponentDigest = firstNonEmpty(snap.ComponentDigest, app.Status.SourceHash)
}

func (s *PaprikaServer) buildPromotionCandidateDetail(
	ctx context.Context,
	app *pipelinesv1alpha1.Application,
	desiredHash string,
) *paprikav1.PromotionCandidateDetail {
	c := app.Status.Promotion
	if c == nil {
		return nil
	}
	sourceNS := c.SourceApplication.Namespace
	if sourceNS == "" {
		sourceNS = app.Namespace
	}
	approvalVal := app.Annotations[engine.PromotionApprovalAnnotation]
	detail := &paprikav1.PromotionCandidateDetail{
		SourceApplicationNamespace: sourceNS,
		SourceApplicationName:      c.SourceApplication.Name,
		SourceApplicationUid:       c.SourceApplicationUID,
		SourceReleaseName:          c.SourceRelease,
		SourceReleaseUid:           c.SourceReleaseUID,
		Revision:                   c.Revision,
		Phase:                      c.Phase,
		VerificationPipelineRef:    c.VerificationPipelineRef,
		VerificationConfigHash:     c.VerificationConfigHash,
		DesiredConfigHash:          desiredHash,
		ConfigMatchesDesired:       c.VerificationConfigHash != "" && c.VerificationConfigHash == desiredHash,
		VerificationAttempt:        c.VerificationAttempt,
		AttemptsUsed:               safeUint32(len(c.ConsumedVerificationAttempts)),
		AttemptsLimit:              engine.PromotionRetryLimit,
		Message:                    c.Message,
		ApprovalRecorded:           approvalVal != "" && approvalVal == c.SourceReleaseUID,
		ApprovalStale:              approvalVal != "" && approvalVal != c.SourceReleaseUID,
	}
	if c.VerificationStartedAt != nil && !c.VerificationStartedAt.IsZero() {
		detail.VerificationStartedAtUnixMs = c.VerificationStartedAt.UnixMilli()
	}
	if c.SourceRelease != "" {
		var srcRel pipelinesv1alpha1.Release
		if err := s.client.Get(ctx, client.ObjectKey{Namespace: sourceNS, Name: c.SourceRelease}, &srcRel); err == nil {
			detail.ComponentDigest = extractReleaseDigest(&srcRel)
		}
	}
	return detail
}

func extractReleaseDigest(rel *pipelinesv1alpha1.Release) string {
	if rel.Spec.ManifestSource != nil && rel.Spec.ManifestSource.Artifact != nil && len(rel.Spec.ManifestSource.Artifact.Images) > 0 {
		images := rel.Spec.ManifestSource.Artifact.Images
		keys := make([]string, 0, len(images))
		for k := range images {
			keys = append(keys, k)
		}
		slices.Sort(keys)
		parts := make([]string, 0, len(keys))
		for _, k := range keys {
			parts = append(parts, fmt.Sprintf("%s=%s", k, images[k]))
		}
		return strings.Join(parts, ", ")
	}
	if hash := rel.Annotations["paprika.io/source-hash"]; hash != "" {
		return hash
	}
	if hash := rel.Annotations["paprika.io/manifest-hash"]; hash != "" {
		return hash
	}
	return ""
}

func buildPromotionRouteLabel(app *pipelinesv1alpha1.Application, targetStage string) string {
	fromName := "upstream"
	if app.Spec.Trigger != nil && app.Spec.Trigger.From != nil && app.Spec.Trigger.From.Name != "" {
		fromName = app.Spec.Trigger.From.Name
	}
	toName := targetStage
	if toName == "" {
		toName = app.Name
	}
	return fmt.Sprintf("%s → %s", fromName, toName)
}

func findAppCondition(conditions []metav1.Condition, condType string) *metav1.Condition {
	for i := range conditions {
		if conditions[i].Type == condType {
			return &conditions[i]
		}
	}
	return nil
}

func resolveEvidenceObservedAt(
	app *pipelinesv1alpha1.Application,
	accepted *paprikav1.PromotionDeploymentSnapshot,
	cond *metav1.Condition,
) int64 {
	if cond != nil && !cond.LastTransitionTime.IsZero() {
		return cond.LastTransitionTime.UnixMilli()
	}
	if app.Status.Promotion != nil && app.Status.Promotion.VerificationStartedAt != nil {
		return app.Status.Promotion.VerificationStartedAt.UnixMilli()
	}
	if accepted != nil && accepted.ObservedAtUnixMs > 0 {
		return accepted.ObservedAtUnixMs
	}
	return 0
}

func classifyPromotionReviewState(
	app *pipelinesv1alpha1.Application,
	candidate *paprikav1.PromotionCandidateDetail,
	cond *metav1.Condition,
	desiredHash string,
) (state paprikav1.PromotionReviewState, label, blockedReason, blockedMsg string) {
	if cond != nil && cond.Status == metav1.ConditionFalse {
		blockedReason = cond.Reason
		blockedMsg = cond.Message
	}
	if candidate == nil {
		return classifyMissingCandidateState(blockedReason, blockedMsg)
	}
	if blockedMsg == "" && candidate.Message != "" && candidate.Phase != "Complete" && candidate.Phase != "Ready" {
		blockedMsg = candidate.Message
	}
	if overrideState, overrideLabel, overrideReason, overrideMsg, ok := classifyCandidateBlockedOverride(candidate, desiredHash, blockedReason, blockedMsg); ok {
		return overrideState, overrideLabel, overrideReason, overrideMsg
	}
	return classifyCandidatePhase(app, candidate, blockedReason, blockedMsg)
}

func classifyMissingCandidateState(blockedReason, blockedMsg string) (state paprikav1.PromotionReviewState, label, reason, msg string) {
	if isEvidenceMissingReason(blockedReason) {
		return paprikav1.PromotionReviewState_PROMOTION_REVIEW_STATE_UNSUPPORTED_OR_MISSING_EVIDENCE,
			"Missing evidence", blockedReason, blockedMsg
	}
	return paprikav1.PromotionReviewState_PROMOTION_REVIEW_STATE_NO_CANDIDATE,
		"No candidate", blockedReason, blockedMsg
}

func classifyCandidateBlockedOverride(
	candidate *paprikav1.PromotionCandidateDetail,
	desiredHash, blockedReason, blockedMsg string,
) (state paprikav1.PromotionReviewState, label, reason, msg string, matched bool) {
	if candidate.Phase != "Complete" && candidate.VerificationConfigHash != "" && candidate.VerificationConfigHash != desiredHash {
		return paprikav1.PromotionReviewState_PROMOTION_REVIEW_STATE_CONFIG_REVERIFICATION,
			"Re-verification required",
			firstNonEmpty(blockedReason, "TargetConfigurationChanged"),
			firstNonEmpty(blockedMsg, "Desired target specification changed since verification started; re-verification is required."),
			true
	}
	if candidate.ApprovalStale || strings.Contains(blockedReason, "ApprovalExpired") {
		return paprikav1.PromotionReviewState_PROMOTION_REVIEW_STATE_APPROVAL_EXPIRED,
			"Approval invalidated",
			firstNonEmpty(blockedReason, "ApprovalInvalidated"),
			firstNonEmpty(blockedMsg, "Existing paprika.io/promote annotation does not match the current candidate release UID; a fresh review is required."),
			true
	}
	if isHealthHoldReason(blockedReason) {
		return paprikav1.PromotionReviewState_PROMOTION_REVIEW_STATE_HEALTH_HOLD,
			"Health hold", blockedReason, blockedMsg, true
	}
	if isEvidenceMissingReason(blockedReason) {
		return paprikav1.PromotionReviewState_PROMOTION_REVIEW_STATE_UNSUPPORTED_OR_MISSING_EVIDENCE,
			"Missing evidence", blockedReason, blockedMsg, true
	}
	return paprikav1.PromotionReviewState_PROMOTION_REVIEW_STATE_UNSPECIFIED, "", "", "", false
}

func classifyCandidatePhase(
	app *pipelinesv1alpha1.Application,
	candidate *paprikav1.PromotionCandidateDetail,
	blockedReason, blockedMsg string,
) (state paprikav1.PromotionReviewState, label, reason, msg string) {
	switch candidate.Phase {
	case "AwaitingApproval":
		if candidate.ApprovalRecorded {
			return paprikav1.PromotionReviewState_PROMOTION_REVIEW_STATE_READY, "Approval recorded", blockedReason, "Candidate approval recorded; awaiting controller admission."
		}
		return paprikav1.PromotionReviewState_PROMOTION_REVIEW_STATE_APPROVAL_REQUIRED, "Approval required", firstNonEmpty(blockedReason, "PromotionAwaitingApproval"), blockedMsg
	case "Failed":
		return paprikav1.PromotionReviewState_PROMOTION_REVIEW_STATE_FAILED, "Verification failed", firstNonEmpty(blockedReason, "PromotionVerificationFailed"), blockedMsg
	case "Ready":
		return paprikav1.PromotionReviewState_PROMOTION_REVIEW_STATE_READY, "Ready for admission", "", ""
	case "Promoting":
		return paprikav1.PromotionReviewState_PROMOTION_REVIEW_STATE_PROMOTING, "Promoting", "", ""
	case "Complete":
		if app.Status.AcceptedDeployment != nil && candidate.DesiredConfigHash != "" {
			return paprikav1.PromotionReviewState_PROMOTION_REVIEW_STATE_COMPLETE, "Accepted", "", ""
		}
		return paprikav1.PromotionReviewState_PROMOTION_REVIEW_STATE_COMPLETE, "Complete", "", ""
	default:
		return paprikav1.PromotionReviewState_PROMOTION_REVIEW_STATE_VERIFICATION_RUNNING, "Verification running", blockedReason, blockedMsg
	}
}

func isHealthHoldReason(reason string) bool {
	return strings.Contains(reason, "Observation") ||
		strings.Contains(reason, "Health") ||
		strings.Contains(reason, "Unhealthy") ||
		strings.Contains(reason, "NotReady") ||
		strings.Contains(reason, "Drift")
}

func isEvidenceMissingReason(reason string) bool {
	return strings.Contains(reason, "Unavailable") ||
		strings.Contains(reason, "ReferenceRequired") ||
		strings.Contains(reason, "Unsupported") ||
		strings.Contains(reason, "Missing") ||
		strings.Contains(reason, "CandidateChanged")
}

func buildPromotionChecks(
	app *pipelinesv1alpha1.Application,
	candidate *paprikav1.PromotionCandidateDetail,
	cond *metav1.Condition,
	state paprikav1.PromotionReviewState,
	routeLabel, desiredHash string,
) []*paprikav1.PromotionCheckItem {
	return []*paprikav1.PromotionCheckItem{
		buildVerificationCheck(candidate, routeLabel),
		buildEvidenceCheck(candidate, cond, state),
		buildConfigBindingCheck(candidate, desiredHash),
		buildApprovalCheck(app, candidate, state),
	}
}

func buildVerificationCheck(candidate *paprikav1.PromotionCandidateDetail, routeLabel string) *paprikav1.PromotionCheckItem {
	item := &paprikav1.PromotionCheckItem{
		Code:  "PROMOTION_VERIFICATION",
		Label: "Promotion verification",
		Scope: routeLabel,
	}
	if candidate == nil {
		item.Status = "pending"
		item.Detail = "Waiting for an eligible completed upstream release."
		return item
	}
	switch candidate.Phase {
	case "AwaitingApproval", "Ready", "Promoting", "Complete":
		item.Status = "passed"
		item.Detail = "Upstream verification tests and gates passed for this candidate."
	case "Failed":
		item.Status = "failed"
		item.Detail = firstNonEmpty(candidate.Message, "Verification tests or gates failed.")
	default:
		item.Status = "pending"
		item.Detail = firstNonEmpty(candidate.Message, "Verification pipeline and gates are running.")
	}
	return item
}

func buildEvidenceCheck(
	candidate *paprikav1.PromotionCandidateDetail,
	cond *metav1.Condition,
	state paprikav1.PromotionReviewState,
) *paprikav1.PromotionCheckItem {
	scope := "upstream observation"
	if candidate != nil && candidate.Revision != "" {
		scope = "candidate " + shortIdentifier(candidate.Revision, 12)
	}
	item := &paprikav1.PromotionCheckItem{
		Code:  "EVIDENCE_COMPLETENESS",
		Label: "Evidence & health hold",
		Scope: scope,
	}
	//nolint:exhaustive // Remaining states represent observed candidates with recorded upstream evidence.
	switch state {
	case paprikav1.PromotionReviewState_PROMOTION_REVIEW_STATE_HEALTH_HOLD:
		item.Status = "blocked"
		item.Detail = condMessageOrDefault(cond, "Upstream observation window or health hold is active.")
	case paprikav1.PromotionReviewState_PROMOTION_REVIEW_STATE_UNSUPPORTED_OR_MISSING_EVIDENCE:
		item.Status = "missing"
		item.Detail = condMessageOrDefault(cond, "Upstream evidence is unavailable or unsupported.")
	case paprikav1.PromotionReviewState_PROMOTION_REVIEW_STATE_NO_CANDIDATE:
		item.Status = "pending"
		item.Detail = "No candidate observed yet."
	default:
		item.Status = "passed"
		item.Detail = "Upstream release UID and source observation recorded."
	}
	return item
}

func buildConfigBindingCheck(candidate *paprikav1.PromotionCandidateDetail, desiredHash string) *paprikav1.PromotionCheckItem {
	item := &paprikav1.PromotionCheckItem{
		Code:  "CONFIGURATION_BINDING",
		Label: "Configuration binding",
		Scope: shortIdentifier(desiredHash, 12),
	}
	if candidate == nil {
		item.Status = "pending"
		item.Detail = "Waiting for candidate to bind target configuration."
		return item
	}
	if candidate.ConfigMatchesDesired {
		item.Status = "passed"
		item.Detail = "Verified target specification hash matches desired Application spec."
		return item
	}
	item.Status = "blocked"
	item.Detail = "Desired Application spec differs from last verified configuration; re-verification required."
	return item
}

func buildApprovalCheck(
	app *pipelinesv1alpha1.Application,
	candidate *paprikav1.PromotionCandidateDetail,
	state paprikav1.PromotionReviewState,
) *paprikav1.PromotionCheckItem {
	item := &paprikav1.PromotionCheckItem{
		Code:  "CANDIDATE_APPROVAL",
		Label: "Candidate approval",
		Scope: string(app.Spec.SyncPolicy) + " sync",
	}
	if app.Spec.SyncPolicy != pipelinesv1alpha1.SyncManual {
		item.Status = "passed"
		item.Detail = "Automatic promotion admission after verification passes."
		return item
	}
	//nolint:exhaustive // Remaining states await verification before approval opens.
	switch state {
	case paprikav1.PromotionReviewState_PROMOTION_REVIEW_STATE_APPROVAL_EXPIRED:
		item.Status = "blocked"
		item.Detail = "Prior approval does not match this candidate UID; fresh review required."
	case paprikav1.PromotionReviewState_PROMOTION_REVIEW_STATE_APPROVAL_REQUIRED:
		item.Status = "blocked"
		item.Detail = "Explicit candidate-bound approval required before admission."
	case paprikav1.PromotionReviewState_PROMOTION_REVIEW_STATE_READY,
		paprikav1.PromotionReviewState_PROMOTION_REVIEW_STATE_PROMOTING,
		paprikav1.PromotionReviewState_PROMOTION_REVIEW_STATE_COMPLETE:
		item.Status = "passed"
		item.Detail = "Candidate approval accepted for this source release UID."
	default:
		item.Status = "pending"
		item.Detail = "Approval opens once verification completes for the current configuration."
	}
	return item
}

func evaluatePromotionApproveAction(
	app *pipelinesv1alpha1.Application,
	candidate *paprikav1.PromotionCandidateDetail,
	state paprikav1.PromotionReviewState,
) (allowed bool, reason string) {
	if candidate == nil || candidate.SourceReleaseUid == "" {
		return false, "No promotion candidate is awaiting approval."
	}
	if candidate.ApprovalRecorded {
		return false, "Candidate approval is already recorded and waiting for controller admission."
	}
	if !candidate.ConfigMatchesDesired {
		return false, "Desired target configuration changed; re-verification must finish before approval."
	}
	if state == paprikav1.PromotionReviewState_PROMOTION_REVIEW_STATE_APPROVAL_REQUIRED && candidate.Phase == "AwaitingApproval" {
		return true, ""
	}
	if app.Spec.SyncPolicy != pipelinesv1alpha1.SyncManual {
		return false, "Manual candidate approval is only required when syncPolicy is Manual."
	}
	return false, fmt.Sprintf("Candidate must be in AwaitingApproval phase (currently %s).", firstNonEmpty(candidate.Phase, "Pending"))
}

func evaluatePromotionRetryAction(
	candidate *paprikav1.PromotionCandidateDetail,
	state paprikav1.PromotionReviewState,
) (allowed bool, reason string) {
	if candidate == nil || candidate.SourceReleaseUid == "" {
		return false, "No failed promotion candidate to retry."
	}
	if candidate.Phase != "Failed" || state != paprikav1.PromotionReviewState_PROMOTION_REVIEW_STATE_FAILED {
		return false, "Verification retry is only available when candidate verification has Failed."
	}
	if candidate.AttemptsUsed >= candidate.AttemptsLimit {
		return false, fmt.Sprintf("All %d candidate verification retries have been consumed; a new upstream Release is required.", candidate.AttemptsLimit)
	}
	if !candidate.ConfigMatchesDesired {
		return false, "Desired target configuration changed; controller will re-verify automatically."
	}
	return true, ""
}

func buildProductionStatusNotice(
	targetStage string,
	accepted *paprikav1.PromotionDeploymentSnapshot,
	candidate *paprikav1.PromotionCandidateDetail,
) string {
	stageLabel := firstNonEmpty(targetStage, "Target environment")
	if candidate != nil && candidate.Phase == "Complete" {
		return fmt.Sprintf("%s is running accepted release %s.", stageLabel, firstNonEmpty(candidate.Revision, candidate.SourceReleaseName))
	}
	if accepted != nil && accepted.Deployed {
		return fmt.Sprintf(
			"%s remains on %s (%s). Verification or pending candidate review does not deploy changes until admitted.",
			stageLabel,
			firstNonEmpty(accepted.Revision, accepted.ReleaseName),
			firstNonEmpty(accepted.ReleaseName, "accepted release"),
		)
	}
	return fmt.Sprintf("No accepted release is deployed on %s yet; pending candidate intent is not deployed.", stageLabel)
}

func condMessageOrDefault(cond *metav1.Condition, fallback string) string {
	if cond != nil && cond.Message != "" {
		return cond.Message
	}
	return fallback
}

func shortIdentifier(val string, limit int) string {
	if len(val) <= limit {
		return val
	}
	return val[:limit]
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if strings.TrimSpace(v) != "" {
			return v
		}
	}
	return ""
}

func safeUint32(n int) uint32 {
	if n <= 0 {
		return 0
	}
	if n > math.MaxUint32 {
		return math.MaxUint32
	}
	return uint32(n)
}

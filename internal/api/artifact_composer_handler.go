package apiserver

import (
	"context"
	"crypto/subtle"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"sync"

	"connectrpc.com/connect"
	"github.com/pmezard/go-difflib/difflib"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	k8sptr "k8s.io/utils/ptr"
	"sigs.k8s.io/controller-runtime/pkg/client"

	pipelinesv1alpha1 "github.com/benebsworth/paprika/api/pipelines/v1alpha1"
	"github.com/benebsworth/paprika/internal/api/auth"
	paprikav1 "github.com/benebsworth/paprika/internal/api/paprika/v1"
	"github.com/benebsworth/paprika/internal/engine"
	"github.com/benebsworth/paprika/internal/journal"
)

const (
	artifactVersionAnnotation            = "paprika.io/artifact-version"
	artifactPublicationKeyAnnotation     = "paprika.io/last-artifact-publication-key"
	artifactManifestHashAnnotation       = "paprika.io/artifact-manifest-hash"
	artifactPublicationTokenAnnotation   = "paprika.io/artifact-publication-token"
	artifactComposerNotConfiguredReason  = "kubernetes control-plane client is not configured for versioned artifact composition"
	maxArtifactComposerChainTargets      = 16
	artifactPromotionSourceRevAnnotation = "paprika.io/source-revision"
	artifactPromotionSourceHashAnnot     = "paprika.io/source-hash"
)

// GetArtifactComposer projects shared versioned artifact identity separately
// from each target Application's configuration and immutable manifest snapshot.
func (s *PaprikaServer) GetArtifactComposer(
	ctx context.Context,
	req *connect.Request[paprikav1.GetArtifactComposerRequest],
) (*connect.Response[paprikav1.GetArtifactComposerResponse], error) {
	if req == nil || req.Msg == nil {
		return nil, fleetInvalidArgument("request is required")
	}
	ns := strings.TrimSpace(req.Msg.Namespace)
	name := strings.TrimSpace(req.Msg.Name)
	if ns == "" || name == "" {
		return nil, fleetInvalidArgument("namespace and name are required")
	}
	if s.client == nil {
		return connect.NewResponse(&paprikav1.GetArtifactComposerResponse{
			State:             paprikav1.DataState_DATA_STATE_NOT_CONFIGURED,
			UnavailableReason: artifactComposerNotConfiguredReason,
			Application:       &paprikav1.FleetObjectKey{Namespace: ns, Name: name},
			BindingNotice:     engine.ArtifactBindingNotice,
			PublicationNotice: engine.ArtifactPublicationNotice,
		}), nil
	}

	var app pipelinesv1alpha1.Application
	if err := s.client.Get(ctx, client.ObjectKey{Namespace: ns, Name: name}, &app); err != nil {
		if apierrors.IsNotFound(err) {
			return nil, connect.NewError(connect.CodeNotFound, fmt.Errorf("application %s/%s not found", ns, name))
		}
		return nil, fmt.Errorf("getting application %s/%s: %w", ns, name, err)
	}
	if err := s.authorizeApplication(ctx, auth.ActionRead, &app); err != nil {
		return nil, connect.NewError(connect.CodePermissionDenied, err)
	}

	chain := s.collectArtifactPromotionChain(ctx, &app)
	sharedArtifact := extractSharedComposerArtifact(&app, chain)
	targets := s.buildArtifactTargetSummaries(ctx, chain, sharedArtifact)

	return connect.NewResponse(&paprikav1.GetArtifactComposerResponse{
		State:             paprikav1.DataState_DATA_STATE_OK,
		Application:       &paprikav1.FleetObjectKey{Namespace: app.Namespace, Name: app.Name},
		Artifact:          sharedArtifact,
		Targets:           targets,
		ObservedAtUnixMs:  s.now().UTC().UnixMilli(),
		BindingNotice:     engine.ArtifactBindingNotice,
		PublicationNotice: engine.ArtifactPublicationNotice,
	}), nil
}

func (s *PaprikaServer) buildArtifactTargetSummaries(
	ctx context.Context,
	chain []pipelinesv1alpha1.Application,
	sharedArtifact *paprikav1.VersionedArtifactIdentity,
) []*paprikav1.ArtifactTargetManifestSummary {
	targets := make([]*paprikav1.ArtifactTargetManifestSummary, len(chain))
	if len(chain) == 1 {
		targets[0] = s.buildArtifactTargetSummary(ctx, &chain[0], sharedArtifact)
		return targets
	}
	var wg sync.WaitGroup
	wg.Add(len(chain))
	for i := range chain {
		go func(idx int) {
			defer wg.Done()
			targets[idx] = s.buildArtifactTargetSummary(ctx, &chain[idx], sharedArtifact)
		}(i)
	}
	wg.Wait()
	return targets
}

// ReviewArtifactPublication validates candidate shared artifact identity,
// target-specific manifests, upstream correspondence, and snapshot immutability
// without performing any mutations, returning a bound review token.
func (s *PaprikaServer) ReviewArtifactPublication(
	ctx context.Context,
	req *connect.Request[paprikav1.ReviewArtifactPublicationRequest],
) (*connect.Response[paprikav1.ReviewArtifactPublicationResponse], error) {
	if req == nil || req.Msg == nil {
		return nil, fleetInvalidArgument("request is required")
	}
	ns := strings.TrimSpace(req.Msg.ApplicationNamespace)
	name := strings.TrimSpace(req.Msg.ApplicationName)
	if ns == "" || name == "" {
		return nil, fleetInvalidArgument("application_namespace and application_name are required")
	}
	if s.client == nil {
		return nil, connect.NewError(connect.CodeFailedPrecondition, errors.New(artifactComposerNotConfiguredReason))
	}

	var app pipelinesv1alpha1.Application
	if err := s.client.Get(ctx, client.ObjectKey{Namespace: ns, Name: name}, &app); err != nil {
		if apierrors.IsNotFound(err) {
			return nil, connect.NewError(connect.CodeNotFound, fmt.Errorf("application %s/%s not found", ns, name))
		}
		return nil, fmt.Errorf("getting application %s/%s: %w", ns, name, err)
	}
	if err := s.authorizeApplication(ctx, auth.ActionRead, &app); err != nil {
		return nil, connect.NewError(connect.CodePermissionDenied, err)
	}

	review := s.evaluateArtifactPublicationReview(ctx, &app, &artifactPublicationInput{
		artifact:          req.Msg.Artifact,
		configMapName:     strings.TrimSpace(req.Msg.ConfigMapName),
		manifestsYAML:     req.Msg.ManifestsYaml,
		upstreamNamespace: strings.TrimSpace(req.Msg.UpstreamNamespace),
		upstreamName:      strings.TrimSpace(req.Msg.UpstreamName),
	})
	return connect.NewResponse(review.response), nil
}

// PublishVersionedArtifact executes an explicitly reviewed versioned artifact
// publication bound to exact content, Application UID, and expected current intent.
// Publishing records an immutable snapshot and binds spec.source.inline only;
// it never requests deployment, creates a Release, or bypasses ApplyBundle's guard.
func (s *PaprikaServer) PublishVersionedArtifact(
	ctx context.Context,
	req *connect.Request[paprikav1.PublishVersionedArtifactRequest],
) (*connect.Response[paprikav1.PublishVersionedArtifactResponse], error) {
	app, err := s.loadAndAuthorizePublishTarget(ctx, req)
	if err != nil {
		return nil, err
	}

	msg := req.Msg
	input := &artifactPublicationInput{
		artifact:          msg.Artifact,
		configMapName:     strings.TrimSpace(msg.ConfigMapName),
		manifestsYAML:     msg.ManifestsYaml,
		upstreamNamespace: strings.TrimSpace(msg.UpstreamNamespace),
		upstreamName:      strings.TrimSpace(msg.UpstreamName),
	}

	if replay := s.checkIdempotentArtifactReplay(ctx, app, msg, input); replay != nil {
		return connect.NewResponse(replay), nil
	}
	if err := verifyExpectedArtifactIntent(app, msg); err != nil {
		return nil, err
	}

	review := s.evaluateArtifactPublicationReview(ctx, app, input)
	if !constantTimeTokenMatch(review.response.ReviewToken, strings.TrimSpace(msg.ReviewToken)) {
		return nil, connect.NewError(connect.CodeFailedPrecondition,
			errors.New("review token does not match current candidate content, artifact identity, or target intent; review publication again"))
	}
	if !review.response.ReadyToPublish {
		return nil, connect.NewError(connect.CodeFailedPrecondition,
			fmt.Errorf("publication blocked: %s", firstBlockingArtifactReason(review.response.ValidationIssues)))
	}

	return s.commitVersionedArtifactPublication(ctx, app, msg, review)
}

func (s *PaprikaServer) loadAndAuthorizePublishTarget(
	ctx context.Context,
	req *connect.Request[paprikav1.PublishVersionedArtifactRequest],
) (*pipelinesv1alpha1.Application, error) {
	if err := validatePublishArtifactRequest(req); err != nil {
		return nil, err
	}
	if s.client == nil {
		return nil, connect.NewError(connect.CodeFailedPrecondition, errors.New(artifactComposerNotConfiguredReason))
	}
	msg := req.Msg
	ns := strings.TrimSpace(msg.ApplicationNamespace)
	name := strings.TrimSpace(msg.ApplicationName)

	var app pipelinesv1alpha1.Application
	if err := s.client.Get(ctx, client.ObjectKey{Namespace: ns, Name: name}, &app); err != nil {
		if apierrors.IsNotFound(err) {
			return nil, connect.NewError(connect.CodeNotFound, fmt.Errorf("application %s/%s not found", ns, name))
		}
		return nil, fmt.Errorf("getting application %s/%s: %w", ns, name, err)
	}
	if err := s.authorizeApplication(ctx, auth.ActionWrite, &app); err != nil {
		return nil, connect.NewError(connect.CodePermissionDenied, err)
	}
	if string(app.UID) != strings.TrimSpace(msg.ExpectedApplicationUid) {
		return nil, connect.NewError(connect.CodeFailedPrecondition,
			errors.New("application identity changed since review; re-review before publishing"))
	}
	return &app, nil
}

type artifactPublicationInput struct {
	artifact          *paprikav1.VersionedArtifactIdentity
	configMapName     string
	manifestsYAML     string
	upstreamNamespace string
	upstreamName      string
}

type evaluatedArtifactReview struct {
	response       *paprikav1.ReviewArtifactPublicationResponse
	inlineArtifact *pipelinesv1alpha1.InlineArtifact
	cmName         string
	manifestHash   string
}

func validatePublishArtifactRequest(req *connect.Request[paprikav1.PublishVersionedArtifactRequest]) error {
	if req == nil || req.Msg == nil {
		return fleetInvalidArgument("request is required")
	}
	msg := req.Msg
	if strings.TrimSpace(msg.ApplicationNamespace) == "" || strings.TrimSpace(msg.ApplicationName) == "" {
		return fleetInvalidArgument("application_namespace and application_name are required")
	}
	if strings.TrimSpace(msg.ReviewToken) == "" {
		return fleetInvalidArgument("review_token is required; review publication first")
	}
	if strings.TrimSpace(msg.ExpectedApplicationUid) == "" || strings.TrimSpace(msg.ExpectedResourceVersion) == "" {
		return fleetInvalidArgument("expected_application_uid and expected_resource_version are required")
	}
	return nil
}

func verifyExpectedArtifactIntent(app *pipelinesv1alpha1.Application, msg *paprikav1.PublishVersionedArtifactRequest) error {
	if app.ResourceVersion != strings.TrimSpace(msg.ExpectedResourceVersion) {
		return connect.NewError(connect.CodeFailedPrecondition,
			errors.New("concurrent publisher or edit detected: application resourceVersion changed since review"))
	}
	curHash, curCM := currentInlineArtifactIntent(app)
	if curHash != strings.TrimSpace(msg.ExpectedCurrentManifestHash) || curCM != strings.TrimSpace(msg.ExpectedCurrentConfigMap) {
		return connect.NewError(connect.CodeFailedPrecondition,
			errors.New("stale candidate binding: current target artifact intent changed since review"))
	}
	return nil
}

func (s *PaprikaServer) checkIdempotentArtifactReplay(
	ctx context.Context,
	app *pipelinesv1alpha1.Application,
	msg *paprikav1.PublishVersionedArtifactRequest,
	input *artifactPublicationInput,
) *paprikav1.PublishVersionedArtifactResponse {
	idemKey := strings.TrimSpace(msg.IdempotencyKey)
	if idemKey == "" || app.Annotations[artifactPublicationKeyAnnotation] != idemKey {
		return nil
	}
	inlineArt := protoToInlineArtifact(input.artifact)
	manifestHash := engine.ComputeArtifactManifestHash([]byte(input.manifestsYAML))
	cmName := input.configMapName
	if cmName == "" {
		cmName = engine.DeterministicArtifactConfigMapName(app.Name, manifestHash)
	}
	if !applicationMatchesInlineTarget(app, cmName, manifestHash, inlineArt) {
		return nil
	}
	if !s.immutableConfigMapMatchesHash(ctx, app.Namespace, cmName, manifestHash) {
		return nil
	}
	return &paprikav1.PublishVersionedArtifactResponse{
		Published:            true,
		IdempotentReplay:     true,
		ConfigMapCreated:     false,
		ConfigMapName:        cmName,
		ManifestHash:         manifestHash,
		ApplicationNamespace: app.Namespace,
		ApplicationName:      app.Name,
		ApplicationUid:       string(app.UID),
		NewResourceVersion:   app.ResourceVersion,
		NewGeneration:        app.Generation,
		PublicationState:     paprikav1.ArtifactPublicationState_ARTIFACT_PUBLICATION_STATE_PUBLISHED,
		PublishedAtUnixMs:    s.now().UTC().UnixMilli(),
		PublicationNotice:    engine.ArtifactPublicationNotice,
	}
}

func (s *PaprikaServer) commitVersionedArtifactPublication(
	ctx context.Context,
	app *pipelinesv1alpha1.Application,
	msg *paprikav1.PublishVersionedArtifactRequest,
	review *evaluatedArtifactReview,
) (*connect.Response[paprikav1.PublishVersionedArtifactResponse], error) {
	if review.response.IdempotentNoop {
		return connect.NewResponse(&paprikav1.PublishVersionedArtifactResponse{
			Published:            true,
			IdempotentReplay:     true,
			ConfigMapCreated:     false,
			ConfigMapName:        review.cmName,
			ManifestHash:         review.manifestHash,
			ApplicationNamespace: app.Namespace,
			ApplicationName:      app.Name,
			ApplicationUid:       string(app.UID),
			NewResourceVersion:   app.ResourceVersion,
			NewGeneration:        app.Generation,
			PublicationState:     paprikav1.ArtifactPublicationState_ARTIFACT_PUBLICATION_STATE_PUBLISHED,
			PublishedAtUnixMs:    s.now().UTC().UnixMilli(),
			PublicationNotice:    engine.ArtifactPublicationNotice,
		}), nil
	}

	cmObj, createdByUs, err := s.ensureImmutableArtifactConfigMap(ctx, app, review, msg.ManifestsYaml)
	if err != nil {
		return nil, err
	}

	updated := app.DeepCopy()
	updated.Spec.Source.Type = pipelinesv1alpha1.SourceTypeInline
	updated.Spec.Source.Inline = &pipelinesv1alpha1.InlineSourceSpec{
		ConfigMapRef: review.cmName,
		ManifestHash: review.manifestHash,
		Artifact:     review.inlineArtifact.DeepCopy(),
	}
	if updated.Annotations == nil {
		updated.Annotations = make(map[string]string)
	}
	if ver := strings.TrimSpace(msg.Artifact.GetVersion()); ver != "" {
		updated.Annotations[artifactVersionAnnotation] = ver
	}
	if key := strings.TrimSpace(msg.IdempotencyKey); key != "" {
		updated.Annotations[artifactPublicationKeyAnnotation] = key
	}

	if updateErr := s.client.Update(ctx, updated); updateErr != nil {
		cleanupNote := s.cleanupOwnedArtifactConfigMap(ctx, cmObj, createdByUs)
		if apierrors.IsConflict(updateErr) {
			return nil, connect.NewError(connect.CodeFailedPrecondition,
				fmt.Errorf("concurrent publisher conflict while updating application (%s): %w", cleanupNote, updateErr))
		}
		return nil, fmt.Errorf("updating application inline artifact (%s): %w", cleanupNote, updateErr)
	}

	s.recordApplicationJournalEvent(ctx, updated, &journal.EventRecord{
		ConfigID:      review.response.ConfigId,
		ConfigHash:    review.response.ConfigHash,
		ManifestRef:   review.cmName,
		Revision:      review.inlineArtifact.Revision,
		Category:      journal.CategoryCandidate,
		Operation:     "Artifact publication",
		Title:         "Versioned artifact published",
		Status:        journal.StatusPassed,
		ResultSummary: "Immutable snapshot published to spec.source.inline (deployment not requested)",
	})

	return connect.NewResponse(&paprikav1.PublishVersionedArtifactResponse{
		Published:            true,
		IdempotentReplay:     false,
		ConfigMapCreated:     createdByUs,
		ConfigMapName:        review.cmName,
		ManifestHash:         review.manifestHash,
		ApplicationNamespace: updated.Namespace,
		ApplicationName:      updated.Name,
		ApplicationUid:       string(updated.UID),
		NewResourceVersion:   updated.ResourceVersion,
		NewGeneration:        updated.Generation,
		PublicationState:     paprikav1.ArtifactPublicationState_ARTIFACT_PUBLICATION_STATE_PUBLISHED,
		PublishedAtUnixMs:    s.now().UTC().UnixMilli(),
		PublicationNotice:    engine.ArtifactPublicationNotice,
	}), nil
}

func (s *PaprikaServer) ensureImmutableArtifactConfigMap(
	ctx context.Context,
	app *pipelinesv1alpha1.Application,
	review *evaluatedArtifactReview,
	manifestsYAML string,
) (*corev1.ConfigMap, bool, error) {
	cm := &corev1.ConfigMap{
		ObjectMeta: metav1.ObjectMeta{
			Name:      review.cmName,
			Namespace: app.Namespace,
			Labels: map[string]string{
				managedByLabel: "paprika",
				nameLabel:      app.Name,
			},
			Annotations: map[string]string{
				artifactManifestHashAnnotation:     review.manifestHash,
				artifactPublicationTokenAnnotation: review.response.ReviewToken,
			},
		},
		Immutable: k8sptr.To(true),
		Data: map[string]string{
			"manifests.yaml": manifestsYAML,
		},
	}
	if err := s.client.Create(ctx, cm); err == nil {
		return cm, true, nil
	} else if !apierrors.IsAlreadyExists(err) {
		return nil, false, fmt.Errorf("creating immutable snapshot ConfigMap %s/%s: %w", app.Namespace, review.cmName, err)
	}

	var existing corev1.ConfigMap
	if getErr := s.client.Get(ctx, client.ObjectKey{Namespace: app.Namespace, Name: review.cmName}, &existing); getErr != nil {
		return nil, false, fmt.Errorf("reading existing snapshot ConfigMap %s/%s: %w", app.Namespace, review.cmName, getErr)
	}
	if !isOwnedArtifactSnapshotConfigMap(&existing, app.Name) {
		return nil, false, connect.NewError(connect.CodePermissionDenied,
			fmt.Errorf("existing ConfigMap %s/%s belongs to another application or control-plane record", app.Namespace, review.cmName))
	}
	if existing.Immutable == nil || !*existing.Immutable {
		return nil, false, connect.NewError(connect.CodeFailedPrecondition,
			fmt.Errorf("existing ConfigMap %s/%s is mutable; versioned artifacts require an immutable snapshot", app.Namespace, review.cmName))
	}
	if engine.ComputeArtifactManifestHash([]byte(existing.Data["manifests.yaml"])) != review.manifestHash {
		return nil, false, connect.NewError(connect.CodeAlreadyExists,
			fmt.Errorf("snapshot ConfigMap %s/%s already exists with different content (collision)", app.Namespace, review.cmName))
	}
	return &existing, false, nil
}

func (s *PaprikaServer) cleanupOwnedArtifactConfigMap(ctx context.Context, cm *corev1.ConfigMap, createdByUs bool) string {
	if !createdByUs || cm == nil {
		return "no newly created snapshot to clean up"
	}
	if err := s.client.Delete(ctx, cm); err != nil && !apierrors.IsNotFound(err) {
		return fmt.Sprintf("reconciliation required: failed to clean up newly created ConfigMap %s/%s: %v", cm.Namespace, cm.Name, err)
	}
	return fmt.Sprintf("cleaned up newly created ConfigMap %s/%s", cm.Namespace, cm.Name)
}

func (s *PaprikaServer) evaluateArtifactPublicationReview(
	ctx context.Context,
	app *pipelinesv1alpha1.Application,
	input *artifactPublicationInput,
) *evaluatedArtifactReview {
	inlineArt := protoToInlineArtifact(input.artifact)
	targetNS := firstNonEmpty(app.Spec.Source.TargetNamespace, app.Namespace)
	validation := engine.ValidateTargetArtifactManifests([]byte(input.manifestsYAML), inlineArt, targetNS, targetNS)
	issues := toProtoArtifactIssues(validation.Issues)

	cmName := input.configMapName
	if cmName == "" {
		cmName = engine.DeterministicArtifactConfigMapName(app.Name, validation.ManifestHash)
	}

	cmExists, cmImmutable, cmIssues := s.inspectCandidateSnapshotConfigMap(ctx, app.Namespace, app.Name, cmName, validation.ManifestHash)
	issues = append(issues, cmIssues...)

	upstreamIssues := s.validateUpstreamArtifactCorrespondence(ctx, app, inlineArt, input.upstreamNamespace, input.upstreamName)
	issues = append(issues, upstreamIssues...)

	curHash, curCM := currentInlineArtifactIntent(app)
	currentYAML := s.loadCurrentInlineManifestYAML(ctx, app)
	unifiedDiff := computeManifestUnifiedDiff(currentYAML, input.manifestsYAML, curCM, cmName)

	token := engine.ComputeArtifactPublicationToken(&engine.ArtifactPublicationTokenInput{
		ApplicationUID:              string(app.UID),
		ApplicationNamespace:        app.Namespace,
		ApplicationName:             app.Name,
		ExpectedResourceVersion:     app.ResourceVersion,
		ExpectedCurrentManifestHash: curHash,
		ExpectedCurrentConfigMap:    curCM,
		ConfigMapName:               cmName,
		ManifestHash:                validation.ManifestHash,
		Artifact:                    inlineArt,
	})

	configID, configHash := engine.ComputeTargetArtifactConfigHash(app)
	idempotentNoop := applicationMatchesInlineTarget(app, cmName, validation.ManifestHash, inlineArt) && cmExists && cmImmutable
	readyToPublish := !hasBlockingProtoArtifactIssues(issues)

	normalizedIdentity := buildNormalizedArtifactIdentity(input.artifact, &validation)

	return &evaluatedArtifactReview{
		inlineArtifact: inlineArt,
		cmName:         cmName,
		manifestHash:   validation.ManifestHash,
		response: &paprikav1.ReviewArtifactPublicationResponse{
			ReadyToPublish:              readyToPublish,
			IdempotentNoop:              idempotentNoop,
			ReviewToken:                 token,
			ApplicationNamespace:        app.Namespace,
			ApplicationName:             app.Name,
			ExpectedApplicationUid:      string(app.UID),
			ExpectedResourceVersion:     app.ResourceVersion,
			ExpectedCurrentManifestHash: curHash,
			ExpectedCurrentConfigMap:    curCM,
			ConfigMapName:               cmName,
			ConfigMapExists:             cmExists,
			ConfigMapImmutable:          cmImmutable,
			ManifestHash:                validation.ManifestHash,
			ConfigId:                    configID,
			ConfigHash:                  configHash,
			Artifact:                    normalizedIdentity,
			ComponentBindings:           toProtoComponentBindings(validation.Components),
			ValidationIssues:            issues,
			UnifiedDiff:                 unifiedDiff,
			ObservedAtUnixMs:            s.now().UTC().UnixMilli(),
			BindingNotice:               engine.ArtifactBindingNotice,
			PublicationNotice:           engine.ArtifactPublicationNotice,
		},
	}
}

func isOwnedArtifactSnapshotConfigMap(cm *corev1.ConfigMap, appName string) bool {
	if cm == nil {
		return true
	}
	if strings.TrimSpace(cm.Labels["paprika.io/kind"]) != "" {
		return false
	}
	if owner := strings.TrimSpace(cm.Labels[nameLabel]); owner != "" && owner != appName {
		return false
	}
	return true
}

func (s *PaprikaServer) inspectCandidateSnapshotConfigMap(
	ctx context.Context,
	namespace, appName, cmName, manifestHash string,
) (exists, immutable bool, issues []*paprikav1.ArtifactValidationIssue) {
	var cm corev1.ConfigMap
	err := s.client.Get(ctx, client.ObjectKey{Namespace: namespace, Name: cmName}, &cm)
	if err != nil {
		if apierrors.IsNotFound(err) {
			return false, true, nil
		}
		return false, false, []*paprikav1.ArtifactValidationIssue{{
			Code:     "SNAPSHOT_READ_ERROR",
			Field:    "config_map_name",
			Message:  fmt.Sprintf("Unable to inspect ConfigMap %s/%s: %v", namespace, cmName, err),
			Blocking: true,
		}}
	}
	if !isOwnedArtifactSnapshotConfigMap(&cm, appName) {
		return true, false, []*paprikav1.ArtifactValidationIssue{{
			Code:     "CONFIGMAP_OWNERSHIP_CONFLICT",
			Field:    "config_map_name",
			Message:  fmt.Sprintf("ConfigMap %s/%s belongs to another application or control-plane record.", namespace, cmName),
			Blocking: true,
		}}
	}
	isImmutable := cm.Immutable != nil && *cm.Immutable
	if !isImmutable {
		issues = append(issues, &paprikav1.ArtifactValidationIssue{
			Code:     "MUTABLE_SNAPSHOT",
			Field:    "config_map_name",
			Message:  fmt.Sprintf("Existing ConfigMap %s/%s is mutable; immutable: true is required.", namespace, cmName),
			Blocking: true,
		})
	}
	existingHash := engine.ComputeArtifactManifestHash([]byte(cm.Data["manifests.yaml"]))
	if existingHash != manifestHash {
		issues = append(issues, &paprikav1.ArtifactValidationIssue{
			Code:     "COLLISION",
			Field:    "config_map_name",
			Message:  fmt.Sprintf("ConfigMap %s/%s already exists with different manifest content (%s).", namespace, cmName, abbreviateHash(existingHash)),
			Blocking: true,
		})
	}
	return true, isImmutable, issues
}

func (s *PaprikaServer) validateUpstreamArtifactCorrespondence(
	ctx context.Context,
	app *pipelinesv1alpha1.Application,
	candidate *pipelinesv1alpha1.InlineArtifact,
	overrideNS, overrideName string,
) []*paprikav1.ArtifactValidationIssue {
	upNS, upName := resolveUpstreamRef(app, overrideNS, overrideName)
	if upName == "" {
		return nil
	}
	var upstream pipelinesv1alpha1.Application
	if err := s.client.Get(ctx, client.ObjectKey{Namespace: upNS, Name: upName}, &upstream); err != nil {
		return []*paprikav1.ArtifactValidationIssue{{
			Code:     "UPSTREAM_UNAVAILABLE",
			Field:    "upstream",
			Message:  fmt.Sprintf("Upstream Application %s/%s could not be read: %v", upNS, upName, err),
			Blocking: true,
		}}
	}
	if err := s.authorizeApplication(ctx, auth.ActionRead, &upstream); err != nil {
		return []*paprikav1.ArtifactValidationIssue{{
			Code:     "UPSTREAM_UNAUTHORIZED",
			Field:    "upstream",
			Message:  fmt.Sprintf("Read authorization required for upstream Application %s/%s.", upNS, upName),
			Blocking: true,
		}}
	}
	var upArt *pipelinesv1alpha1.InlineArtifact
	if upstream.Spec.Source.Type == pipelinesv1alpha1.SourceTypeInline && upstream.Spec.Source.Inline != nil {
		upArt = upstream.Spec.Source.Inline.Artifact
	}
	if err := engine.CompatibleVersionedArtifacts(candidate, upArt); err != nil {
		return []*paprikav1.ArtifactValidationIssue{{
			Code:     "UPSTREAM_MISMATCH",
			Field:    "artifact",
			Message:  fmt.Sprintf("Upstream %s/%s artifact mismatch: %v", upNS, upName, err),
			Blocking: true,
		}}
	}
	return s.validateUpstreamReleaseBinding(ctx, &upstream, upArt)
}

func (s *PaprikaServer) validateUpstreamReleaseBinding(
	ctx context.Context,
	upstream *pipelinesv1alpha1.Application,
	upArt *pipelinesv1alpha1.InlineArtifact,
) []*paprikav1.ArtifactValidationIssue {
	if upstream.Status.ReleaseRef == "" || upstream.Spec.Source.Inline == nil {
		return nil
	}
	var rel pipelinesv1alpha1.Release
	if err := s.client.Get(ctx, client.ObjectKey{Namespace: upstream.Namespace, Name: upstream.Status.ReleaseRef}, &rel); err != nil {
		return nil
	}
	if rel.Spec.ManifestSource == nil ||
		rel.Spec.ManifestSource.ConfigMapRef != upstream.Spec.Source.Inline.ConfigMapRef ||
		!reflect.DeepEqual(rel.Spec.ManifestSource.Artifact, upArt) ||
		rel.Annotations[artifactPromotionSourceRevAnnotation] != upArt.Revision ||
		rel.Annotations[artifactPromotionSourceHashAnnot] != upstream.Spec.Source.Inline.ManifestHash {
		return []*paprikav1.ArtifactValidationIssue{{
			Code:     "STALE_UPSTREAM_CANDIDATE",
			Field:    "upstream",
			Message:  fmt.Sprintf("Upstream active Release %s does not bind the declared upstream inline artifact snapshot.", rel.Name),
			Blocking: true,
		}}
	}
	return nil
}

func (s *PaprikaServer) collectArtifactPromotionChain(
	ctx context.Context,
	root *pipelinesv1alpha1.Application,
) []pipelinesv1alpha1.Application {
	visited := map[string]struct{}{
		root.Namespace + "/" + root.Name: {},
	}
	ancestors := s.walkArtifactAncestors(ctx, root, visited)
	slices.Reverse(ancestors)

	chain := make([]pipelinesv1alpha1.Application, 0, len(ancestors)+1)
	chain = append(chain, ancestors...)
	chain = append(chain, *root)
	descendants := s.collectArtifactDescendants(ctx, chain, visited)
	chain = append(chain, descendants...)
	if len(chain) > maxArtifactComposerChainTargets {
		return chain[:maxArtifactComposerChainTargets]
	}
	return chain
}

func (s *PaprikaServer) walkArtifactAncestors(
	ctx context.Context,
	current *pipelinesv1alpha1.Application,
	visited map[string]struct{},
) []pipelinesv1alpha1.Application {
	var ancestors []pipelinesv1alpha1.Application
	cursor := current
	for len(ancestors) < maxArtifactComposerChainTargets {
		upNS, upName := resolveUpstreamRef(cursor, "", "")
		if upName == "" {
			break
		}
		key := upNS + "/" + upName
		if _, seen := visited[key]; seen {
			break
		}
		var up pipelinesv1alpha1.Application
		if err := s.client.Get(ctx, client.ObjectKey{Namespace: upNS, Name: upName}, &up); err != nil {
			break
		}
		if err := s.authorizeApplication(ctx, auth.ActionRead, &up); err != nil {
			break
		}
		visited[key] = struct{}{}
		ancestors = append(ancestors, up)
		cursor = &up
	}
	return ancestors
}

func (s *PaprikaServer) collectArtifactDescendants(
	ctx context.Context,
	existing []pipelinesv1alpha1.Application,
	visited map[string]struct{},
) []pipelinesv1alpha1.Application {
	var list pipelinesv1alpha1.ApplicationList
	if err := s.client.List(ctx, &list); err != nil {
		return nil
	}
	var out []pipelinesv1alpha1.Application
	frontier := make([]string, 0, len(existing))
	for i := range existing {
		frontier = append(frontier, existing[i].Namespace+"/"+existing[i].Name)
	}
	for len(frontier) > 0 && len(visited) < maxArtifactComposerChainTargets {
		parentKey := frontier[0]
		frontier = frontier[1:]
		for i := range list.Items {
			cand := list.Items[i]
			candKey := cand.Namespace + "/" + cand.Name
			if _, seen := visited[candKey]; seen {
				continue
			}
			upNS, upName := resolveUpstreamRef(&cand, "", "")
			if upNS+"/"+upName != parentKey {
				continue
			}
			if err := s.authorizeApplication(ctx, auth.ActionRead, &cand); err != nil {
				continue
			}
			visited[candKey] = struct{}{}
			out = append(out, cand)
			frontier = append(frontier, candKey)
		}
	}
	return out
}

func extractSharedComposerArtifact(
	focus *pipelinesv1alpha1.Application,
	chain []pipelinesv1alpha1.Application,
) *paprikav1.VersionedArtifactIdentity {
	var chosen *pipelinesv1alpha1.Application
	if focus.Spec.Source.Inline != nil && focus.Spec.Source.Inline.Artifact != nil {
		chosen = focus
	} else {
		for i := range chain {
			if chain[i].Spec.Source.Inline != nil && chain[i].Spec.Source.Inline.Artifact != nil {
				chosen = &chain[i]
				break
			}
		}
	}
	if chosen == nil {
		return &paprikav1.VersionedArtifactIdentity{
			Repository: focus.Spec.Source.RepoURL,
			Revision:   firstNonEmpty(focus.Status.SourceRevision, focus.Status.Revision),
			Version:    firstNonEmpty(focus.Annotations[artifactVersionAnnotation], focus.Status.AppliedRevision, focus.Status.Revision),
		}
	}
	art := chosen.Spec.Source.Inline.Artifact
	repo := art.Repository
	if norm, err := engine.CanonicalArtifactRepository(repo); err == nil {
		repo = norm
	}
	names := make([]string, 0, len(art.Images))
	for k := range art.Images {
		names = append(names, k)
	}
	slices.Sort(names)
	components := make([]*paprikav1.ArtifactComponentImage, 0, len(names))
	for _, comp := range names {
		img := string(art.Images[comp])
		digest := engine.BestEffortArtifactImageDigest(comp, img)
		components = append(components, &paprikav1.ArtifactComponentImage{
			Name:         comp,
			Image:        img,
			Digest:       digest,
			BindingState: paprikav1.ArtifactComponentBindingState_ARTIFACT_COMPONENT_BINDING_STATE_UNVALIDATED,
		})
	}
	return &paprikav1.VersionedArtifactIdentity{
		Repository: repo,
		Revision:   art.Revision,
		Version:    firstNonEmpty(chosen.Annotations[artifactVersionAnnotation], focus.Annotations[artifactVersionAnnotation], abbreviateHash(art.Revision)),
		Components: components,
	}
}

func (s *PaprikaServer) buildArtifactTargetSummary(
	ctx context.Context,
	app *pipelinesv1alpha1.Application,
	shared *paprikav1.VersionedArtifactIdentity,
) *paprikav1.ArtifactTargetManifestSummary {
	targetNS := firstNonEmpty(app.Spec.Source.TargetNamespace, app.Namespace)
	configID, configHash := engine.ComputeTargetArtifactConfigHash(app)
	upNS, upName := resolveUpstreamRef(app, "", "")
	stageLabel := resolveComposerTargetLabel(app)

	summary := &paprikav1.ArtifactTargetManifestSummary{
		TargetName:           stageLabel,
		ApplicationNamespace: app.Namespace,
		ApplicationName:      app.Name,
		ApplicationUid:       string(app.UID),
		ResourceVersion:      app.ResourceVersion,
		Generation:           app.Generation,
		TargetNamespace:      targetNS,
		ConfigId:             configID,
		ConfigHash:           configHash,
		PublicationState:     paprikav1.ArtifactPublicationState_ARTIFACT_PUBLICATION_STATE_NOT_PUBLISHED,
		BindingState:         paprikav1.ArtifactComponentBindingState_ARTIFACT_COMPONENT_BINDING_STATE_UNVALIDATED,
		UpstreamNamespace:    upNS,
		UpstreamName:         upName,
		Description:          fmt.Sprintf("%s manifest for %s %s.", stageLabel, app.Name, firstNonEmpty(shared.GetVersion(), "draft")),
	}

	if app.Spec.Source.Type != pipelinesv1alpha1.SourceTypeInline || app.Spec.Source.Inline == nil || app.Spec.Source.Inline.ConfigMapRef == "" {
		return summary
	}

	inline := app.Spec.Source.Inline
	summary.ConfigMapName = inline.ConfigMapRef
	summary.ManifestHash = inline.ManifestHash

	var cm corev1.ConfigMap
	if err := s.client.Get(ctx, client.ObjectKey{Namespace: app.Namespace, Name: inline.ConfigMapRef}, &cm); err != nil {
		summary.PublicationState = paprikav1.ArtifactPublicationState_ARTIFACT_PUBLICATION_STATE_UNAVAILABLE
		summary.ValidationIssues = []*paprikav1.ArtifactValidationIssue{{
			Code:     "SNAPSHOT_UNAVAILABLE",
			Field:    "config_map_name",
			Message:  fmt.Sprintf("Declared snapshot ConfigMap %s/%s is unavailable: %v", app.Namespace, inline.ConfigMapRef, err),
			Blocking: true,
		}}
		return summary
	}

	populateLoadedTargetSnapshot(summary, &cm, inline, targetNS)
	return summary
}

func populateLoadedTargetSnapshot(
	summary *paprikav1.ArtifactTargetManifestSummary,
	cm *corev1.ConfigMap,
	inline *pipelinesv1alpha1.InlineSourceSpec,
	targetNS string,
) {
	summary.SnapshotImmutable = cm.Immutable != nil && *cm.Immutable
	rawYAML := cm.Data["manifests.yaml"]
	summary.CurrentManifestYaml = rawYAML
	actualHash := engine.ComputeArtifactManifestHash([]byte(rawYAML))

	var issues []*paprikav1.ArtifactValidationIssue
	if !summary.SnapshotImmutable {
		issues = append(issues, &paprikav1.ArtifactValidationIssue{
			Code:     "MUTABLE_SNAPSHOT",
			Field:    "config_map_name",
			Message:  fmt.Sprintf("Snapshot ConfigMap %s is mutable; immutable: true is required.", cm.Name),
			Blocking: true,
		})
	}
	if inline.ManifestHash != "" && actualHash != inline.ManifestHash {
		issues = append(issues, &paprikav1.ArtifactValidationIssue{
			Code:     "HASH_MISMATCH",
			Field:    "manifest_hash",
			Message:  "Snapshot ConfigMap bytes differ from declared spec.source.inline.manifestHash.",
			Blocking: true,
		})
	}
	if inline.Artifact != nil {
		val := engine.ValidateTargetArtifactManifests([]byte(rawYAML), inline.Artifact, targetNS, targetNS)
		summary.BindingState = toProtoBindingState(val.OverallBinding)
		summary.ComponentBindings = toProtoComponentBindings(val.Components)
		issues = append(issues, toProtoArtifactIssues(val.Issues)...)
	}
	summary.ValidationIssues = issues
	if hasBlockingProtoArtifactIssues(issues) {
		summary.PublicationState = paprikav1.ArtifactPublicationState_ARTIFACT_PUBLICATION_STATE_DRIFTED
	} else {
		summary.PublicationState = paprikav1.ArtifactPublicationState_ARTIFACT_PUBLICATION_STATE_PUBLISHED
	}
}

func resolveComposerTargetLabel(app *pipelinesv1alpha1.Application) string {
	if app.Status.CurrentStage != "" {
		return app.Status.CurrentStage
	}
	if len(app.Spec.Stages) > 0 && app.Spec.Stages[0].Name != "" {
		return app.Spec.Stages[0].Name
	}
	return app.Namespace
}

func resolveUpstreamRef(app *pipelinesv1alpha1.Application, overrideNS, overrideName string) (ns, name string) {
	if overrideName != "" {
		return firstNonEmpty(overrideNS, app.Namespace), overrideName
	}
	if app.Spec.Trigger != nil && app.Spec.Trigger.Type == pipelinesv1alpha1.ApplicationTriggerPromotion && app.Spec.Trigger.From != nil {
		return firstNonEmpty(app.Spec.Trigger.From.Namespace, app.Namespace), app.Spec.Trigger.From.Name
	}
	return "", ""
}

func currentInlineArtifactIntent(app *pipelinesv1alpha1.Application) (manifestHash, configMapRef string) {
	if app.Spec.Source.Inline == nil {
		return "", ""
	}
	return app.Spec.Source.Inline.ManifestHash, app.Spec.Source.Inline.ConfigMapRef
}

func applicationMatchesInlineTarget(
	app *pipelinesv1alpha1.Application,
	cmName, manifestHash string,
	art *pipelinesv1alpha1.InlineArtifact,
) bool {
	if app.Spec.Source.Type != pipelinesv1alpha1.SourceTypeInline || app.Spec.Source.Inline == nil {
		return false
	}
	return app.Spec.Source.Inline.ConfigMapRef == cmName &&
		app.Spec.Source.Inline.ManifestHash == manifestHash &&
		reflect.DeepEqual(app.Spec.Source.Inline.Artifact, art)
}

func (s *PaprikaServer) immutableConfigMapMatchesHash(ctx context.Context, ns, name, wantHash string) bool {
	var cm corev1.ConfigMap
	if err := s.client.Get(ctx, client.ObjectKey{Namespace: ns, Name: name}, &cm); err != nil {
		return false
	}
	if cm.Immutable == nil || !*cm.Immutable {
		return false
	}
	return engine.ComputeArtifactManifestHash([]byte(cm.Data["manifests.yaml"])) == wantHash
}

func (s *PaprikaServer) loadCurrentInlineManifestYAML(ctx context.Context, app *pipelinesv1alpha1.Application) string {
	if app.Spec.Source.Inline == nil || app.Spec.Source.Inline.ConfigMapRef == "" {
		return ""
	}
	var cm corev1.ConfigMap
	if err := s.client.Get(ctx, client.ObjectKey{Namespace: app.Namespace, Name: app.Spec.Source.Inline.ConfigMapRef}, &cm); err != nil {
		return ""
	}
	return cm.Data["manifests.yaml"]
}

func protoToInlineArtifact(p *paprikav1.VersionedArtifactIdentity) *pipelinesv1alpha1.InlineArtifact {
	if p == nil {
		return nil
	}
	images := make(map[string]pipelinesv1alpha1.ArtifactImageReference, len(p.Components))
	for _, c := range p.Components {
		if c == nil {
			continue
		}
		images[strings.TrimSpace(c.Name)] = pipelinesv1alpha1.ArtifactImageReference(strings.TrimSpace(c.Image))
	}
	repo := strings.TrimSpace(p.Repository)
	if norm, err := engine.CanonicalArtifactRepository(repo); err == nil {
		repo = norm
	}
	return &pipelinesv1alpha1.InlineArtifact{
		Repository: repo,
		Revision:   strings.TrimSpace(p.Revision),
		Images:     images,
	}
}

func buildNormalizedArtifactIdentity(
	reqArt *paprikav1.VersionedArtifactIdentity,
	val *engine.TargetArtifactValidation,
) *paprikav1.VersionedArtifactIdentity {
	repo := val.CanonicalRepository
	rev := ""
	ver := ""
	if reqArt != nil {
		if repo == "" {
			repo = strings.TrimSpace(reqArt.Repository)
		}
		rev = strings.TrimSpace(reqArt.Revision)
		ver = strings.TrimSpace(reqArt.Version)
	}
	return &paprikav1.VersionedArtifactIdentity{
		Repository: repo,
		Revision:   rev,
		Version:    ver,
		Components: toProtoComponentBindings(val.Components),
	}
}

func toProtoArtifactIssues(in []engine.ArtifactValidationIssue) []*paprikav1.ArtifactValidationIssue {
	out := make([]*paprikav1.ArtifactValidationIssue, 0, len(in))
	for _, issue := range in {
		out = append(out, &paprikav1.ArtifactValidationIssue{
			Code:     issue.Code,
			Field:    issue.Field,
			Message:  issue.Message,
			Blocking: issue.Blocking,
		})
	}
	return out
}

func toProtoComponentBindings(in []engine.ArtifactComponentBinding) []*paprikav1.ArtifactComponentImage {
	out := make([]*paprikav1.ArtifactComponentImage, 0, len(in))
	for _, c := range in {
		out = append(out, &paprikav1.ArtifactComponentImage{
			Name:          c.Name,
			Image:         c.Image,
			Digest:        c.Digest,
			BindingState:  toProtoBindingState(c.State),
			BindingDetail: c.Detail,
		})
	}
	return out
}

func toProtoBindingState(s engine.ArtifactBindingState) paprikav1.ArtifactComponentBindingState {
	switch s {
	case engine.ArtifactBindingMatch:
		return paprikav1.ArtifactComponentBindingState_ARTIFACT_COMPONENT_BINDING_STATE_MATCH
	case engine.ArtifactBindingMismatch:
		return paprikav1.ArtifactComponentBindingState_ARTIFACT_COMPONENT_BINDING_STATE_MISMATCH
	case engine.ArtifactBindingMissing:
		return paprikav1.ArtifactComponentBindingState_ARTIFACT_COMPONENT_BINDING_STATE_MISSING
	case engine.ArtifactBindingUnvalidated:
		return paprikav1.ArtifactComponentBindingState_ARTIFACT_COMPONENT_BINDING_STATE_UNVALIDATED
	default:
		return paprikav1.ArtifactComponentBindingState_ARTIFACT_COMPONENT_BINDING_STATE_UNSPECIFIED
	}
}

func hasBlockingProtoArtifactIssues(issues []*paprikav1.ArtifactValidationIssue) bool {
	for _, issue := range issues {
		if issue.Blocking {
			return true
		}
	}
	return false
}

func firstBlockingArtifactReason(issues []*paprikav1.ArtifactValidationIssue) string {
	for _, issue := range issues {
		if issue.Blocking {
			return issue.Message
		}
	}
	return "candidate validation failed"
}

func computeManifestUnifiedDiff(currentYAML, candidateYAML, curCM, nextCM string) string {
	if currentYAML == candidateYAML {
		return ""
	}
	fromLabel := firstNonEmpty(curCM, "(not published)")
	diff, err := difflib.GetUnifiedDiffString(difflib.UnifiedDiff{
		A:        difflib.SplitLines(currentYAML),
		B:        difflib.SplitLines(candidateYAML),
		FromFile: fromLabel,
		ToFile:   nextCM,
		Context:  3,
	})
	if err != nil {
		return ""
	}
	return diff
}

func constantTimeTokenMatch(expected, provided string) bool {
	if expected == "" || len(expected) != len(provided) {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(expected), []byte(provided)) == 1
}

func abbreviateHash(hash string) string {
	if len(hash) <= 12 {
		return hash
	}
	return hash[:12]
}

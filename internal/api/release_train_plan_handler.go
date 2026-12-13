package apiserver

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"sort"
	"strings"

	"connectrpc.com/connect"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"

	pipelinesv1alpha1 "github.com/benebsworth/paprika/api/pipelines/v1alpha1"
	"github.com/benebsworth/paprika/internal/api/auth"
	paprikav1 "github.com/benebsworth/paprika/internal/api/paprika/v1"
	"github.com/benebsworth/paprika/internal/engine"
)

const (
	releaseTrainPlanKindLabel      = "paprika.io/kind"
	releaseTrainPlanKindValue      = "release-train-plan"
	releaseTrainPlanProjectLabel   = "paprika.io/project"
	releaseTrainPlanNameAnnotation = "paprika.io/release-train-plan"
	releaseTrainPlanPayloadKey     = "plan.json"
	releaseTrainPlanMaxMembers     = 64
)

// ListReleaseTrainPlans lists project-scoped saved multi-application version-set plans.
func (s *PaprikaServer) ListReleaseTrainPlans(
	ctx context.Context,
	req *connect.Request[paprikav1.ListReleaseTrainPlansRequest],
) (*connect.Response[paprikav1.ListReleaseTrainPlansResponse], error) {
	if req == nil || req.Msg == nil {
		return nil, fleetInvalidArgument("request is required")
	}
	if s.client == nil {
		return connect.NewResponse(&paprikav1.ListReleaseTrainPlansResponse{
			PlanningOnlyNotice: engine.ReleaseTrainPlanningOnlyNotice,
		}), nil
	}

	ns := strings.TrimSpace(req.Msg.Namespace)
	projectFilter := strings.TrimSpace(req.Msg.Project)
	var listOpts []client.ListOption
	listOpts = append(listOpts, client.MatchingLabels{
		releaseTrainPlanKindLabel: releaseTrainPlanKindValue,
	})
	if ns != "" {
		listOpts = append(listOpts, client.InNamespace(ns))
	}

	var cms corev1.ConfigMapList
	if err := s.client.List(ctx, &cms, listOpts...); err != nil {
		return nil, fmt.Errorf("listing release train plans: %w", err)
	}

	summaries := s.collectAuthorizedTrainSummaries(ctx, cms.Items, projectFilter)
	sortReleaseTrainSummaries(summaries)

	return connect.NewResponse(&paprikav1.ListReleaseTrainPlansResponse{
		Plans:              summaries,
		PlanningOnlyNotice: engine.ReleaseTrainPlanningOnlyNotice,
	}), nil
}

func (s *PaprikaServer) collectAuthorizedTrainSummaries(
	ctx context.Context,
	items []corev1.ConfigMap,
	projectFilter string,
) []*paprikav1.ReleaseTrainPlanSummary {
	summaries := make([]*paprikav1.ReleaseTrainPlanSummary, 0, len(items))
	for i := range items {
		rec, ok := decodeReleaseTrainPlanConfigMap(&items[i])
		if !ok || (projectFilter != "" && rec.Project != projectFilter) {
			continue
		}
		if s.authorizeNamespaceProject(ctx, rec.Namespace, rec.Project, auth.ActionRead, auth.ResourceApplications) != nil {
			continue
		}
		eval, evalErr := s.evaluateReleaseTrainRecord(ctx, &rec, false)
		if evalErr != nil {
			continue
		}
		summaries = append(summaries, toProtoReleaseTrainSummary(&eval))
	}
	return summaries
}

func sortReleaseTrainSummaries(summaries []*paprikav1.ReleaseTrainPlanSummary) {
	sort.Slice(summaries, func(i, j int) bool {
		if summaries[i].UpdatedAtUnixMs != summaries[j].UpdatedAtUnixMs {
			return summaries[i].UpdatedAtUnixMs > summaries[j].UpdatedAtUnixMs
		}
		if summaries[i].Namespace != summaries[j].Namespace {
			return summaries[i].Namespace < summaries[j].Namespace
		}
		return summaries[i].Name < summaries[j].Name
	})
}

// GetReleaseTrainPlan reads one project-scoped version-set plan and evaluates
// live pin drift, constituent blockers, dependencies, and RollingSync owner context.
func (s *PaprikaServer) GetReleaseTrainPlan(
	ctx context.Context,
	req *connect.Request[paprikav1.GetReleaseTrainPlanRequest],
) (*connect.Response[paprikav1.GetReleaseTrainPlanResponse], error) {
	if req == nil || req.Msg == nil {
		return nil, fleetInvalidArgument("request is required")
	}
	ns := strings.TrimSpace(req.Msg.Namespace)
	name := strings.TrimSpace(req.Msg.Name)
	if ns == "" || name == "" {
		return nil, fleetInvalidArgument("namespace and name are required")
	}
	if s.client == nil {
		return nil, connect.NewError(connect.CodeUnavailable, errors.New("kubernetes client not configured"))
	}

	rec, _, err := s.getReleaseTrainPlanConfigMap(ctx, ns, name)
	if err != nil {
		return nil, err
	}
	if authErr := s.authorizeNamespaceProject(ctx, rec.Namespace, rec.Project, auth.ActionRead, auth.ResourceApplications); authErr != nil {
		return nil, connect.NewError(connect.CodePermissionDenied, authErr)
	}

	eval, err := s.evaluateReleaseTrainRecord(ctx, &rec, true)
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&paprikav1.GetReleaseTrainPlanResponse{
		Plan: toProtoReleaseTrainDetail(&eval),
	}), nil
}

// ReviewReleaseTrainPlan performs a read-only preview of a proposed multi-application
// version set, pinning live identities and evaluating blockers/dependencies without saving.
func (s *PaprikaServer) ReviewReleaseTrainPlan(
	ctx context.Context,
	req *connect.Request[paprikav1.ReviewReleaseTrainPlanRequest],
) (*connect.Response[paprikav1.ReviewReleaseTrainPlanResponse], error) {
	if req == nil || req.Msg == nil {
		return nil, fleetInvalidArgument("request is required")
	}
	spec, err := parseReleaseTrainDraft(req.Msg.Namespace, req.Msg.Name, req.Msg.Project, req.Msg.Description, req.Msg.Members, req.Msg.CompatibilityAssumptions)
	if err != nil {
		return nil, err
	}
	if authErr := s.authorizeNamespaceProject(ctx, spec.namespace, spec.project, auth.ActionRead, auth.ResourceApplications); authErr != nil {
		return nil, connect.NewError(connect.CodePermissionDenied, authErr)
	}

	rec, err := s.buildPinnedRecordFromDraft(ctx, &spec, 0)
	if err != nil {
		return nil, err
	}
	eval, err := s.evaluateReleaseTrainRecord(ctx, &rec, true)
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&paprikav1.ReviewReleaseTrainPlanResponse{
		Plan: toProtoReleaseTrainDetail(&eval),
	}), nil
}

// SaveReleaseTrainPlan persists a project-scoped version-set plan or refreshes a
// changed/stale version set into revision+1 with optimistic concurrency on expected_revision.
// Planning only: saving never deploys, approves, or mutates any member Application.
func (s *PaprikaServer) SaveReleaseTrainPlan(
	ctx context.Context,
	req *connect.Request[paprikav1.SaveReleaseTrainPlanRequest],
) (*connect.Response[paprikav1.SaveReleaseTrainPlanResponse], error) {
	if req == nil || req.Msg == nil {
		return nil, fleetInvalidArgument("request is required")
	}
	spec, err := parseReleaseTrainDraft(req.Msg.Namespace, req.Msg.Name, req.Msg.Project, req.Msg.Description, req.Msg.Members, req.Msg.CompatibilityAssumptions)
	if err != nil {
		return nil, err
	}
	if s.client == nil {
		return nil, connect.NewError(connect.CodeUnavailable, errors.New("kubernetes client not configured"))
	}
	if authErr := s.authorizeNamespaceProject(ctx, spec.namespace, spec.project, auth.ActionWrite, auth.ResourceApplications); authErr != nil {
		return nil, connect.NewError(connect.CodePermissionDenied, authErr)
	}

	existingRec, existingCM, err := s.findExistingReleaseTrainPlan(ctx, spec.namespace, spec.name)
	if err != nil {
		return nil, err
	}
	nextRevision, err := validateSaveReleaseTrainPreconditions(existingRec, &spec, req.Msg.ExpectedRevision)
	if err != nil {
		return nil, err
	}
	freshRec, err := s.buildPinnedRecordFromDraft(ctx, &spec, nextRevision)
	if err != nil {
		return nil, err
	}
	return s.commitReleaseTrainPlanSave(ctx, existingRec, existingCM, &freshRec)
}

func validateSaveReleaseTrainPreconditions(
	existing *engine.ReleaseTrainPlanRecord,
	spec *parsedReleaseTrainDraft,
	expectedRevision uint32,
) (uint32, error) {
	if existing == nil {
		if expectedRevision != 0 {
			return 0, connect.NewError(connect.CodeFailedPrecondition,
				fmt.Errorf("plan %s/%s does not exist yet (expected revision %d)", spec.namespace, spec.name, expectedRevision))
		}
		return 1, nil
	}
	if existing.Project != spec.project {
		return 0, connect.NewError(connect.CodePermissionDenied,
			fmt.Errorf("plan %s/%s belongs to project %q, not %q", spec.namespace, spec.name, existing.Project, spec.project))
	}
	if expectedRevision != existing.Revision {
		return 0, connect.NewError(connect.CodeFailedPrecondition,
			fmt.Errorf("plan %s/%s is at revision %d (expected %d); refresh and retry", spec.namespace, spec.name, existing.Revision, expectedRevision))
	}
	return existing.Revision + 1, nil
}

func (s *PaprikaServer) commitReleaseTrainPlanSave(
	ctx context.Context,
	existingRec *engine.ReleaseTrainPlanRecord,
	existingCM *corev1.ConfigMap,
	freshRec *engine.ReleaseTrainPlanRecord,
) (*connect.Response[paprikav1.SaveReleaseTrainPlanResponse], error) {
	if existingRec != nil && existingRec.Fingerprint == freshRec.Fingerprint && existingRec.Description == freshRec.Description {
		eval, evalErr := s.evaluateReleaseTrainRecord(ctx, existingRec, true)
		if evalErr != nil {
			return nil, evalErr
		}
		return connect.NewResponse(&paprikav1.SaveReleaseTrainPlanResponse{
			Plan:            toProtoReleaseTrainDetail(&eval),
			RevisionCreated: false,
			UnchangedNoop:   true,
		}), nil
	}
	if persistErr := s.persistReleaseTrainPlanConfigMap(ctx, freshRec, existingCM); persistErr != nil {
		return nil, persistErr
	}
	eval, err := s.evaluateReleaseTrainRecord(ctx, freshRec, true)
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&paprikav1.SaveReleaseTrainPlanResponse{
		Plan:            toProtoReleaseTrainDetail(&eval),
		RevisionCreated: true,
		UnchangedNoop:   false,
	}), nil
}

type parsedReleaseTrainDraft struct {
	namespace   string
	name        string
	project     string
	description string
	members     []client.ObjectKey
	assumptions []engine.DeclaredCompatibilityAssumption
}

func parseReleaseTrainDraft(
	namespace, name, project, description string,
	rawMembers []*paprikav1.FleetObjectKey,
	rawCompat []*paprikav1.ReleaseTrainCompatibilityInput,
) (parsedReleaseTrainDraft, error) {
	ns := strings.TrimSpace(namespace)
	planName := strings.TrimSpace(name)
	if ns == "" || planName == "" {
		return parsedReleaseTrainDraft{}, fleetInvalidArgument("namespace and name are required")
	}
	if len(rawMembers) == 0 {
		return parsedReleaseTrainDraft{}, fleetInvalidArgument("at least one member application is required")
	}
	if len(rawMembers) > releaseTrainPlanMaxMembers {
		return parsedReleaseTrainDraft{}, fleetInvalidArgument("at most %d member applications are allowed per plan", releaseTrainPlanMaxMembers)
	}

	members, err := deduplicateTrainMemberKeys(rawMembers, ns)
	if err != nil {
		return parsedReleaseTrainDraft{}, err
	}
	assumptions, err := parseCompatibilityInputs(rawCompat, ns)
	if err != nil {
		return parsedReleaseTrainDraft{}, err
	}
	return parsedReleaseTrainDraft{
		namespace:   ns,
		name:        planName,
		project:     firstNonEmpty(strings.TrimSpace(project), auth.DefaultProjectName),
		description: strings.TrimSpace(description),
		members:     members,
		assumptions: assumptions,
	}, nil
}

func deduplicateTrainMemberKeys(raw []*paprikav1.FleetObjectKey, defaultNS string) ([]client.ObjectKey, error) {
	seen := make(map[string]struct{}, len(raw))
	out := make([]client.ObjectKey, 0, len(raw))
	for _, m := range raw {
		if m == nil {
			continue
		}
		mNS := firstNonEmpty(strings.TrimSpace(m.Namespace), defaultNS)
		mName := strings.TrimSpace(m.Name)
		if mNS == "" || mName == "" {
			return nil, fleetInvalidArgument("every member must specify name and namespace")
		}
		key := mNS + "/" + mName
		if _, dup := seen[key]; dup {
			continue
		}
		seen[key] = struct{}{}
		out = append(out, client.ObjectKey{Namespace: mNS, Name: mName})
	}
	if len(out) == 0 {
		return nil, fleetInvalidArgument("at least one valid member application is required")
	}
	return out, nil
}

func parseCompatibilityInputs(
	raw []*paprikav1.ReleaseTrainCompatibilityInput,
	defaultNS string,
) ([]engine.DeclaredCompatibilityAssumption, error) {
	out := make([]engine.DeclaredCompatibilityAssumption, 0, len(raw))
	for _, c := range raw {
		if c == nil {
			continue
		}
		fromNS := firstNonEmpty(strings.TrimSpace(c.FromNamespace), defaultNS)
		fromName := strings.TrimSpace(c.FromName)
		toNS := firstNonEmpty(strings.TrimSpace(c.ToNamespace), defaultNS)
		toName := strings.TrimSpace(c.ToName)
		if fromName == "" || toName == "" {
			return nil, fleetInvalidArgument("compatibility assumptions require from_name and to_name")
		}
		out = append(out, engine.DeclaredCompatibilityAssumption{
			FromNamespace: fromNS,
			FromName:      fromName,
			ToNamespace:   toNS,
			ToName:        toName,
			Status:        fromProtoCompatibilityStatus(c.Status),
			Note:          strings.TrimSpace(c.Note),
		})
	}
	return out, nil
}

func (s *PaprikaServer) buildPinnedRecordFromDraft(
	ctx context.Context,
	draft *parsedReleaseTrainDraft,
	revision uint32,
) (engine.ReleaseTrainPlanRecord, error) {
	if s.client == nil {
		return engine.ReleaseTrainPlanRecord{}, connect.NewError(connect.CodeUnavailable, errors.New("kubernetes client not configured"))
	}
	now := s.now().UTC()
	actor := principalActorFromContext(ctx)

	liveApps, liveRels, liveSets, _, err := s.loadReleaseTrainLiveContext(ctx, draft.members, true)
	if err != nil {
		return engine.ReleaseTrainPlanRecord{}, err
	}

	pinned := make([]engine.PinnedTrainMember, 0, len(draft.members))
	for _, key := range draft.members {
		id := key.Namespace + "/" + key.Name
		app := liveApps[id]
		if app == nil {
			return engine.ReleaseTrainPlanRecord{}, connect.NewError(connect.CodeNotFound,
				fmt.Errorf("member application %s not found", id))
		}
		rel := findLiveReleaseForApp(app, liveRels)
		ownerSet := findOwnerSetForApp(app, liveSets)
		pinned = append(pinned, engine.BuildPinnedTrainMember(app, rel, ownerSet, now))
	}

	assumptions := slices.Clone(draft.assumptions)
	for i := range assumptions {
		assumptions[i].DeclaredBy = actor
		assumptions[i].DeclaredAt = now
	}

	rec := engine.ReleaseTrainPlanRecord{
		Namespace:                draft.namespace,
		Name:                     draft.name,
		Project:                  draft.project,
		Revision:                 revision,
		Description:              draft.description,
		Fingerprint:              engine.ComputeReleaseTrainFingerprint(pinned, assumptions),
		Members:                  pinned,
		CompatibilityAssumptions: assumptions,
		UpdatedAt:                now,
		UpdatedBy:                actor,
		ObservedAt:               now,
	}
	return rec, nil
}

func (s *PaprikaServer) evaluateReleaseTrainRecord(
	ctx context.Context,
	rec *engine.ReleaseTrainPlanRecord,
	strictMemberAuth bool,
) (engine.ReleaseTrainEvaluation, error) {
	keys := make([]client.ObjectKey, 0, len(rec.Members))
	for i := range rec.Members {
		keys = append(keys, client.ObjectKey{Namespace: rec.Members[i].Namespace, Name: rec.Members[i].Name})
	}
	liveApps, liveRels, liveSets, ownerApps, err := s.loadReleaseTrainLiveContext(ctx, keys, strictMemberAuth)
	if err != nil {
		return engine.ReleaseTrainEvaluation{}, err
	}

	// Also fetch any upstream promotion target applications not already in member keys
	// so observed promotion dependencies resolve accurately without guessing.
	s.loadUpstreamPromotionTargets(ctx, liveApps)

	eval := engine.EvaluateReleaseTrainPlan(&engine.ReleaseTrainEvaluationInput{
		Plan:              *rec,
		LiveApplications:  liveApps,
		LiveReleases:      liveRels,
		LiveAppSets:       liveSets,
		OwnerApplications: ownerApps,
		Now:               s.now().UTC(),
	})
	return eval, nil
}

func (s *PaprikaServer) loadReleaseTrainLiveContext(
	ctx context.Context,
	keys []client.ObjectKey,
	strictMemberAuth bool,
) (
	liveApps map[string]*pipelinesv1alpha1.Application,
	liveRels map[string]*pipelinesv1alpha1.Release,
	liveSets map[string]*pipelinesv1alpha1.ApplicationSet,
	ownerApps map[string][]string,
	err error,
) {
	liveApps = make(map[string]*pipelinesv1alpha1.Application, len(keys))
	liveRels = make(map[string]*pipelinesv1alpha1.Release, len(keys))
	liveSets = make(map[string]*pipelinesv1alpha1.ApplicationSet)
	ownerApps = make(map[string][]string)

	for _, key := range keys {
		var app pipelinesv1alpha1.Application
		getErr := s.client.Get(ctx, key, &app)
		if getErr != nil {
			if apierrors.IsNotFound(getErr) {
				continue
			}
			return nil, nil, nil, nil, fmt.Errorf("getting application %s/%s: %w", key.Namespace, key.Name, getErr)
		}
		if authErr := s.authorizeApplication(ctx, auth.ActionRead, &app); authErr != nil {
			if strictMemberAuth {
				return nil, nil, nil, nil, connect.NewError(connect.CodePermissionDenied, authErr)
			}
			continue
		}
		appCopy := app
		liveApps[key.Namespace+"/"+key.Name] = &appCopy
		s.loadMemberRelatedObjects(ctx, &appCopy, liveRels, liveSets, ownerApps)
	}
	return liveApps, liveRels, liveSets, ownerApps, nil
}

func (s *PaprikaServer) loadMemberRelatedObjects(
	ctx context.Context,
	app *pipelinesv1alpha1.Application,
	liveRels map[string]*pipelinesv1alpha1.Release,
	liveSets map[string]*pipelinesv1alpha1.ApplicationSet,
	ownerApps map[string][]string,
) {
	s.loadLiveReleaseByKey(ctx, app.Namespace, app.Status.ReleaseRef, liveRels)
	if app.Status.Promotion != nil && app.Status.Promotion.SourceRelease != "" {
		upNS := firstNonEmpty(app.Status.Promotion.SourceApplication.Namespace, app.Namespace)
		s.loadLiveReleaseByKey(ctx, upNS, app.Status.Promotion.SourceRelease, liveRels)
	}

	ownerName := detectAppOwnerSetName(app)
	if ownerName == "" {
		return
	}
	ownerKey := app.Namespace + "/" + ownerName
	if _, loaded := liveSets[ownerKey]; loaded {
		return
	}
	var appSet pipelinesv1alpha1.ApplicationSet
	if err := s.client.Get(ctx, client.ObjectKey{Namespace: app.Namespace, Name: ownerName}, &appSet); err == nil {
		setCopy := appSet
		liveSets[ownerKey] = &setCopy
		s.loadOwnerSetChildren(ctx, &setCopy, ownerKey, ownerApps)
	}
}

func (s *PaprikaServer) loadLiveReleaseByKey(
	ctx context.Context,
	ns, relName string,
	liveRels map[string]*pipelinesv1alpha1.Release,
) {
	if relName == "" {
		return
	}
	key := ns + "/" + relName
	if _, ok := liveRels[key]; ok {
		return
	}
	var rel pipelinesv1alpha1.Release
	if err := s.client.Get(ctx, client.ObjectKey{Namespace: ns, Name: relName}, &rel); err == nil {
		relCopy := rel
		liveRels[key] = &relCopy
	}
}

func (s *PaprikaServer) loadOwnerSetChildren(
	ctx context.Context,
	ownerSet *pipelinesv1alpha1.ApplicationSet,
	ownerKey string,
	ownerApps map[string][]string,
) {
	var list pipelinesv1alpha1.ApplicationList
	if err := s.client.List(ctx, &list,
		client.InNamespace(ownerSet.Namespace),
		client.MatchingLabels{engine.ApplicationSetOwnerLabelKey: ownerSet.Name},
	); err != nil {
		return
	}
	children := make([]string, 0, len(list.Items))
	for i := range list.Items {
		children = append(children, list.Items[i].Namespace+"/"+list.Items[i].Name)
	}
	sort.Strings(children)
	ownerApps[ownerKey] = children
}

func (s *PaprikaServer) loadUpstreamPromotionTargets(
	ctx context.Context,
	liveApps map[string]*pipelinesv1alpha1.Application,
) {
	existingKeys := slices.Collect(maps.Keys(liveApps))
	for _, k := range existingKeys {
		app := liveApps[k]
		if app == nil || app.Spec.Trigger == nil ||
			app.Spec.Trigger.Type != pipelinesv1alpha1.ApplicationTriggerPromotion ||
			app.Spec.Trigger.From == nil {
			continue
		}
		upNS := firstNonEmpty(app.Spec.Trigger.From.Namespace, app.Namespace)
		upName := app.Spec.Trigger.From.Name
		upKey := upNS + "/" + upName
		if _, ok := liveApps[upKey]; ok {
			continue
		}
		var upApp pipelinesv1alpha1.Application
		if err := s.client.Get(ctx, client.ObjectKey{Namespace: upNS, Name: upName}, &upApp); err == nil {
			if s.authorizeApplication(ctx, auth.ActionRead, &upApp) == nil {
				upCopy := upApp
				liveApps[upKey] = &upCopy
			}
		}
	}
}

func (s *PaprikaServer) getReleaseTrainPlanConfigMap(
	ctx context.Context,
	ns, name string,
) (engine.ReleaseTrainPlanRecord, *corev1.ConfigMap, error) {
	cmName := releaseTrainPlanConfigMapName(name)
	var cm corev1.ConfigMap
	if err := s.client.Get(ctx, client.ObjectKey{Namespace: ns, Name: cmName}, &cm); err != nil {
		if apierrors.IsNotFound(err) {
			return engine.ReleaseTrainPlanRecord{}, nil, connect.NewError(connect.CodeNotFound,
				fmt.Errorf("release train plan %s/%s not found", ns, name))
		}
		return engine.ReleaseTrainPlanRecord{}, nil, fmt.Errorf("getting release train plan %s/%s: %w", ns, name, err)
	}
	rec, ok := decodeReleaseTrainPlanConfigMap(&cm)
	if !ok {
		return engine.ReleaseTrainPlanRecord{}, nil, connect.NewError(connect.CodeInternal,
			fmt.Errorf("release train plan %s/%s payload is corrupt", ns, name))
	}
	return rec, &cm, nil
}

func (s *PaprikaServer) findExistingReleaseTrainPlan(
	ctx context.Context,
	ns, name string,
) (*engine.ReleaseTrainPlanRecord, *corev1.ConfigMap, error) {
	rec, cm, err := s.getReleaseTrainPlanConfigMap(ctx, ns, name)
	if err != nil {
		if connect.CodeOf(err) == connect.CodeNotFound {
			return nil, nil, nil
		}
		return nil, nil, err
	}
	return &rec, cm, nil
}

func (s *PaprikaServer) persistReleaseTrainPlanConfigMap(
	ctx context.Context,
	rec *engine.ReleaseTrainPlanRecord,
	existingCM *corev1.ConfigMap,
) error {
	raw, err := json.Marshal(rec)
	if err != nil {
		return fmt.Errorf("marshaling release train plan: %w", err)
	}
	cmName := releaseTrainPlanConfigMapName(rec.Name)
	labels := map[string]string{
		"app.paprika.io/managed-by":  "paprika",
		releaseTrainPlanKindLabel:    releaseTrainPlanKindValue,
		releaseTrainPlanProjectLabel: sanitizeK8sLabelValue(rec.Project),
	}
	annotations := map[string]string{
		releaseTrainPlanNameAnnotation: rec.Name,
		releaseTrainPlanProjectLabel:   rec.Project,
	}

	if existingCM == nil {
		cm := &corev1.ConfigMap{
			ObjectMeta: metav1.ObjectMeta{
				Namespace:   rec.Namespace,
				Name:        cmName,
				Labels:      labels,
				Annotations: annotations,
			},
			Data: map[string]string{releaseTrainPlanPayloadKey: string(raw)},
		}
		if createErr := s.client.Create(ctx, cm); createErr != nil {
			if apierrors.IsAlreadyExists(createErr) {
				return connect.NewError(connect.CodeFailedPrecondition,
					fmt.Errorf("release train plan %s/%s already exists; refresh and retry", rec.Namespace, rec.Name))
			}
			return fmt.Errorf("creating release train plan %s/%s: %w", rec.Namespace, rec.Name, createErr)
		}
		return nil
	}

	updated := existingCM.DeepCopy()
	updated.Labels = labels
	updated.Annotations = annotations
	updated.Data = map[string]string{releaseTrainPlanPayloadKey: string(raw)}
	if updateErr := s.client.Update(ctx, updated); updateErr != nil {
		if apierrors.IsConflict(updateErr) {
			return connect.NewError(connect.CodeFailedPrecondition,
				fmt.Errorf("concurrent edit conflict on release train plan %s/%s; refresh and retry", rec.Namespace, rec.Name))
		}
		return fmt.Errorf("updating release train plan %s/%s: %w", rec.Namespace, rec.Name, updateErr)
	}
	return nil
}

func decodeReleaseTrainPlanConfigMap(cm *corev1.ConfigMap) (engine.ReleaseTrainPlanRecord, bool) {
	if cm == nil || cm.Data == nil {
		return engine.ReleaseTrainPlanRecord{}, false
	}
	raw, ok := cm.Data[releaseTrainPlanPayloadKey]
	if !ok || strings.TrimSpace(raw) == "" {
		return engine.ReleaseTrainPlanRecord{}, false
	}
	var rec engine.ReleaseTrainPlanRecord
	if err := json.Unmarshal([]byte(raw), &rec); err != nil || rec.Name == "" {
		return engine.ReleaseTrainPlanRecord{}, false
	}
	rec.Namespace = firstNonEmpty(rec.Namespace, cm.Namespace)
	rec.Project = firstNonEmpty(rec.Project, cm.Annotations[releaseTrainPlanProjectLabel], auth.DefaultProjectName)
	return rec, true
}

func releaseTrainPlanConfigMapName(planName string) string {
	const prefix = "paprika-train-plan-"
	var b strings.Builder
	for _, r := range strings.ToLower(strings.TrimSpace(planName)) {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '-' {
			b.WriteRune(r)
		} else {
			b.WriteByte('-')
		}
	}
	slug := strings.Trim(b.String(), "-")
	if slug == "" {
		slug = "plan"
	}
	sum := sha256.Sum256([]byte(strings.TrimSpace(planName)))
	suffix := "-" + hex.EncodeToString(sum[:4])
	maxSlug := 63 - len(prefix) - len(suffix)
	if len(slug) > maxSlug {
		slug = strings.TrimRight(slug[:maxSlug], "-")
	}
	return prefix + slug + suffix
}

func sanitizeK8sLabelValue(v string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(strings.TrimSpace(v)) {
		if isK8sLabelChar(r) {
			b.WriteRune(r)
		} else {
			b.WriteByte('-')
		}
	}
	out := strings.Trim(b.String(), "-_.")
	if out == "" {
		return auth.DefaultProjectName
	}
	if len(out) > 63 {
		out = strings.TrimRight(out[:63], "-_.")
	}
	return out
}

func isK8sLabelChar(r rune) bool {
	return (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '-' || r == '_' || r == '.'
}

func detectAppOwnerSetName(app *pipelinesv1alpha1.Application) string {
	for _, ref := range app.OwnerReferences {
		if ref.Kind == "ApplicationSet" && ref.Name != "" {
			return ref.Name
		}
	}
	return strings.TrimSpace(app.Labels[engine.ApplicationSetOwnerLabelKey])
}

func findLiveReleaseForApp(app *pipelinesv1alpha1.Application, liveRels map[string]*pipelinesv1alpha1.Release) *pipelinesv1alpha1.Release {
	if app.Status.Promotion != nil && app.Status.Promotion.SourceRelease != "" {
		upNS := firstNonEmpty(app.Status.Promotion.SourceApplication.Namespace, app.Namespace)
		if rel := liveRels[upNS+"/"+app.Status.Promotion.SourceRelease]; rel != nil {
			return rel
		}
	}
	if app.Status.ReleaseRef != "" {
		return liveRels[app.Namespace+"/"+app.Status.ReleaseRef]
	}
	return nil
}

func findOwnerSetForApp(app *pipelinesv1alpha1.Application, liveSets map[string]*pipelinesv1alpha1.ApplicationSet) *pipelinesv1alpha1.ApplicationSet {
	owner := detectAppOwnerSetName(app)
	if owner == "" {
		return nil
	}
	return liveSets[app.Namespace+"/"+owner]
}

// --- Proto conversion helpers ---

func toProtoReleaseTrainSummary(eval *engine.ReleaseTrainEvaluation) *paprikav1.ReleaseTrainPlanSummary {
	readyCount := int32(0)
	for i := range eval.Members {
		if eval.Members[i].Readiness == engine.MemberReadinessReady {
			readyCount++
		}
	}
	return &paprikav1.ReleaseTrainPlanSummary{
		Namespace:         eval.Record.Namespace,
		Name:              eval.Record.Name,
		Project:           eval.Record.Project,
		Revision:          eval.Record.Revision,
		TargetLabel:       eval.TargetLabel,
		PrimaryOwnerLabel: eval.PrimaryOwnerLabel,
		PlanState:         toProtoTrainPlanState(eval.PlanState),
		PlanStateLabel:    eval.PlanStateLabel,
		PlanStale:         eval.PlanStale,
		MemberCount:       safeInt32(len(eval.Members)),
		ReadyCount:        readyCount,
		UpdatedAtUnixMs:   unixMsOrZero(eval.Record.UpdatedAt),
		UpdatedBy:         eval.Record.UpdatedBy,
	}
}

func toProtoReleaseTrainDetail(eval *engine.ReleaseTrainEvaluation) *paprikav1.ReleaseTrainPlanDetail {
	members := make([]*paprikav1.ReleaseTrainEvaluatedMember, 0, len(eval.Members))
	for i := range eval.Members {
		members = append(members, toProtoTrainEvaluatedMember(&eval.Members[i]))
	}
	deps := make([]*paprikav1.ReleaseTrainDependencyEdge, 0, len(eval.Dependencies))
	for i := range eval.Dependencies {
		deps = append(deps, toProtoTrainDependencyEdge(&eval.Dependencies[i]))
	}
	return &paprikav1.ReleaseTrainPlanDetail{
		Namespace:                 eval.Record.Namespace,
		Name:                      eval.Record.Name,
		Project:                   eval.Record.Project,
		Revision:                  eval.Record.Revision,
		TargetLabel:               eval.TargetLabel,
		Description:               eval.Record.Description,
		Fingerprint:               eval.Record.Fingerprint,
		PrimaryOwnerLabel:         eval.PrimaryOwnerLabel,
		PlanState:                 toProtoTrainPlanState(eval.PlanState),
		PlanStateLabel:            eval.PlanStateLabel,
		PlanStale:                 eval.PlanStale,
		RefreshCreatesNewRevision: eval.RefreshCreatesNewRevision,
		Members:                   members,
		Dependencies:              deps,
		PlanBlockers:              toProtoTrainBlockers(eval.PlanBlockers),
		MembershipDrift:           toProtoTrainDrifts(eval.MembershipDrift),
		UpdatedAtUnixMs:           unixMsOrZero(eval.Record.UpdatedAt),
		UpdatedBy:                 eval.Record.UpdatedBy,
		ObservedAtUnixMs:          unixMsOrZero(eval.ObservedAt),
		PlanningOnlyNotice:        eval.PlanningOnlyNotice,
	}
}

func toProtoTrainEvaluatedMember(m *engine.EvaluatedTrainMember) *paprikav1.ReleaseTrainEvaluatedMember {
	out := &paprikav1.ReleaseTrainEvaluatedMember{
		Pinned:         toProtoTrainPinnedMember(&m.Pinned),
		Readiness:      toProtoTrainReadiness(m.Readiness),
		ReadinessLabel: m.ReadinessLabel,
		Stale:          m.Stale,
		Drift:          toProtoTrainDrifts(m.Drift),
		Blockers:       toProtoTrainBlockers(m.Blockers),
		Links: &paprikav1.ReleaseTrainMemberLinks{
			OverviewUrl:  m.Links.OverviewURL,
			PromotionUrl: m.Links.PromotionURL,
			PreflightUrl: m.Links.PreflightURL,
			JournalUrl:   m.Links.JournalURL,
			OwnerUrl:     m.Links.OwnerOwnerURL,
		},
	}
	if m.Live != nil {
		out.Live = toProtoTrainPinnedMember(m.Live)
	}
	if m.RollingSync != nil {
		out.RollingSync = &paprikav1.ReleaseTrainRollingSyncContext{
			ApplicationSetNamespace: m.RollingSync.ApplicationSetNamespace,
			ApplicationSetName:      m.RollingSync.ApplicationSetName,
			StrategyType:            m.RollingSync.StrategyType,
			StepIndex:               m.RollingSync.StepIndex,
			TotalSteps:              m.RollingSync.TotalSteps,
			UnmatchedTrailingBatch:  m.RollingSync.UnmatchedTrailingBatch,
			MatchLabels:             maps.Clone(m.RollingSync.MatchLabels),
			MaxUpdate:               m.RollingSync.MaxUpdate,
			ActiveStep:              m.RollingSync.ActiveStep,
			PendingApps:             slices.Clone(m.RollingSync.PendingApps),
			WaitingFor:              m.RollingSync.WaitingFor,
			OwnerNote:               m.RollingSync.OwnerNote,
		}
	}
	return out
}

func toProtoTrainPinnedMember(m *engine.PinnedTrainMember) *paprikav1.ReleaseTrainPinnedMember {
	return &paprikav1.ReleaseTrainPinnedMember{
		Namespace:        m.Namespace,
		Name:             m.Name,
		Project:          m.Project,
		ApplicationUid:   m.ApplicationUID,
		ReleaseName:      m.ReleaseName,
		ReleaseUid:       m.ReleaseUID,
		Version:          m.Version,
		SourceRevision:   m.SourceRevision,
		ImageIdentity:    m.ImageIdentity,
		ConfigId:         m.ConfigID,
		TargetConfigHash: m.TargetConfigHash,
		TargetLabel:      m.TargetLabel,
		OwnerKind:        m.OwnerKind,
		OwnerNamespace:   m.OwnerNamespace,
		OwnerName:        m.OwnerName,
		OwnerController:  m.OwnerController,
		ObservedAtUnixMs: unixMsOrZero(m.ObservedAt),
	}
}

func toProtoTrainDependencyEdge(e *engine.TrainDependencyEdge) *paprikav1.ReleaseTrainDependencyEdge {
	return &paprikav1.ReleaseTrainDependencyEdge{
		FromNamespace:       e.FromNamespace,
		FromName:            e.FromName,
		ToNamespace:         e.ToNamespace,
		ToName:              e.ToName,
		Source:              toProtoTrainDependencySource(e.Source),
		CompatibilityStatus: toProtoTrainCompatibilityStatus(e.CompatibilityStatus),
		Resolved:            e.Resolved,
		InCycle:             e.InCycle,
		Note:                e.Note,
	}
}

func toProtoTrainBlockers(in []engine.TrainBlocker) []*paprikav1.ReleaseTrainBlocker {
	out := make([]*paprikav1.ReleaseTrainBlocker, 0, len(in))
	for i := range in {
		b := in[i]
		out = append(out, &paprikav1.ReleaseTrainBlocker{
			Code:        b.Code,
			Category:    b.Category,
			MemberKey:   b.MemberKey,
			Summary:     b.Summary,
			Detail:      b.Detail,
			WorkflowUrl: b.WorkflowURL,
		})
	}
	return out
}

func toProtoTrainDrifts(in []engine.PinDriftFinding) []*paprikav1.ReleaseTrainDriftFinding {
	out := make([]*paprikav1.ReleaseTrainDriftFinding, 0, len(in))
	for i := range in {
		d := in[i]
		out = append(out, &paprikav1.ReleaseTrainDriftFinding{
			Kind:        toProtoTrainDriftKind(d.Kind),
			MemberKey:   d.MemberKey,
			Field:       d.Field,
			PinnedValue: d.PinnedValue,
			LiveValue:   d.LiveValue,
			Detail:      d.Detail,
		})
	}
	return out
}

var trainPlanStateToProto = map[engine.ReleaseTrainPlanState]paprikav1.ReleaseTrainPlanState{
	engine.ReleaseTrainPlanStateReady:       paprikav1.ReleaseTrainPlanState_RELEASE_TRAIN_PLAN_STATE_READY,
	engine.ReleaseTrainPlanStateNeedsReview: paprikav1.ReleaseTrainPlanState_RELEASE_TRAIN_PLAN_STATE_NEEDS_REVIEW,
	engine.ReleaseTrainPlanStateStale:       paprikav1.ReleaseTrainPlanState_RELEASE_TRAIN_PLAN_STATE_STALE,
	engine.ReleaseTrainPlanStateBlocked:     paprikav1.ReleaseTrainPlanState_RELEASE_TRAIN_PLAN_STATE_BLOCKED,
}

func toProtoTrainPlanState(s engine.ReleaseTrainPlanState) paprikav1.ReleaseTrainPlanState {
	if v, ok := trainPlanStateToProto[s]; ok {
		return v
	}
	return paprikav1.ReleaseTrainPlanState_RELEASE_TRAIN_PLAN_STATE_UNSPECIFIED
}

var trainReadinessToProto = map[engine.ReleaseTrainMemberReadiness]paprikav1.ReleaseTrainMemberReadiness{
	engine.MemberReadinessReady:            paprikav1.ReleaseTrainMemberReadiness_RELEASE_TRAIN_MEMBER_READINESS_READY,
	engine.MemberReadinessVerifying:        paprikav1.ReleaseTrainMemberReadiness_RELEASE_TRAIN_MEMBER_READINESS_VERIFYING,
	engine.MemberReadinessAwaitingApproval: paprikav1.ReleaseTrainMemberReadiness_RELEASE_TRAIN_MEMBER_READINESS_AWAITING_APPROVAL,
	engine.MemberReadinessBlockedByWindow:  paprikav1.ReleaseTrainMemberReadiness_RELEASE_TRAIN_MEMBER_READINESS_BLOCKED_BY_WINDOW,
	engine.MemberReadinessBlockedByDep:     paprikav1.ReleaseTrainMemberReadiness_RELEASE_TRAIN_MEMBER_READINESS_BLOCKED_BY_DEPENDENCY,
	engine.MemberReadinessDrifted:          paprikav1.ReleaseTrainMemberReadiness_RELEASE_TRAIN_MEMBER_READINESS_DRIFTED,
	engine.MemberReadinessDegraded:         paprikav1.ReleaseTrainMemberReadiness_RELEASE_TRAIN_MEMBER_READINESS_DEGRADED,
	engine.MemberReadinessFailed:           paprikav1.ReleaseTrainMemberReadiness_RELEASE_TRAIN_MEMBER_READINESS_FAILED,
	engine.MemberReadinessUnknown:          paprikav1.ReleaseTrainMemberReadiness_RELEASE_TRAIN_MEMBER_READINESS_UNKNOWN,
}

func toProtoTrainReadiness(r engine.ReleaseTrainMemberReadiness) paprikav1.ReleaseTrainMemberReadiness {
	if v, ok := trainReadinessToProto[r]; ok {
		return v
	}
	return paprikav1.ReleaseTrainMemberReadiness_RELEASE_TRAIN_MEMBER_READINESS_UNSPECIFIED
}

var trainDepSourceToProto = map[engine.DependencySource]paprikav1.ReleaseTrainDependencySource{
	engine.DependencySourceObservedPromotion:     paprikav1.ReleaseTrainDependencySource_RELEASE_TRAIN_DEPENDENCY_SOURCE_OBSERVED_PROMOTION,
	engine.DependencySourceObservedOwner:         paprikav1.ReleaseTrainDependencySource_RELEASE_TRAIN_DEPENDENCY_SOURCE_OBSERVED_OWNER,
	engine.DependencySourceDeclaredCompatibility: paprikav1.ReleaseTrainDependencySource_RELEASE_TRAIN_DEPENDENCY_SOURCE_DECLARED_COMPATIBILITY,
}

func toProtoTrainDependencySource(s engine.DependencySource) paprikav1.ReleaseTrainDependencySource {
	if v, ok := trainDepSourceToProto[s]; ok {
		return v
	}
	return paprikav1.ReleaseTrainDependencySource_RELEASE_TRAIN_DEPENDENCY_SOURCE_UNSPECIFIED
}

var trainCompatToProto = map[engine.CompatibilityStatus]paprikav1.ReleaseTrainCompatibilityStatus{
	engine.CompatibilityCompatible:   paprikav1.ReleaseTrainCompatibilityStatus_RELEASE_TRAIN_COMPATIBILITY_STATUS_COMPATIBLE,
	engine.CompatibilityIncompatible: paprikav1.ReleaseTrainCompatibilityStatus_RELEASE_TRAIN_COMPATIBILITY_STATUS_INCOMPATIBLE,
	engine.CompatibilityUnknown:      paprikav1.ReleaseTrainCompatibilityStatus_RELEASE_TRAIN_COMPATIBILITY_STATUS_UNKNOWN,
}

func toProtoTrainCompatibilityStatus(s engine.CompatibilityStatus) paprikav1.ReleaseTrainCompatibilityStatus {
	if v, ok := trainCompatToProto[s]; ok {
		return v
	}
	return paprikav1.ReleaseTrainCompatibilityStatus_RELEASE_TRAIN_COMPATIBILITY_STATUS_UNSPECIFIED
}

func fromProtoCompatibilityStatus(s paprikav1.ReleaseTrainCompatibilityStatus) engine.CompatibilityStatus {
	switch s {
	case paprikav1.ReleaseTrainCompatibilityStatus_RELEASE_TRAIN_COMPATIBILITY_STATUS_COMPATIBLE:
		return engine.CompatibilityCompatible
	case paprikav1.ReleaseTrainCompatibilityStatus_RELEASE_TRAIN_COMPATIBILITY_STATUS_INCOMPATIBLE:
		return engine.CompatibilityIncompatible
	case paprikav1.ReleaseTrainCompatibilityStatus_RELEASE_TRAIN_COMPATIBILITY_STATUS_UNKNOWN,
		paprikav1.ReleaseTrainCompatibilityStatus_RELEASE_TRAIN_COMPATIBILITY_STATUS_UNSPECIFIED:
		return engine.CompatibilityUnknown
	default:
		return engine.CompatibilityUnknown
	}
}

var trainDriftKindToProto = map[engine.PinDriftKind]paprikav1.ReleaseTrainDriftKind{
	engine.DriftCandidateReplaced: paprikav1.ReleaseTrainDriftKind_RELEASE_TRAIN_DRIFT_KIND_CANDIDATE_REPLACED,
	engine.DriftConfigChanged:     paprikav1.ReleaseTrainDriftKind_RELEASE_TRAIN_DRIFT_KIND_CONFIG_CHANGED,
	engine.DriftOwnerChanged:      paprikav1.ReleaseTrainDriftKind_RELEASE_TRAIN_DRIFT_KIND_OWNER_CHANGED,
	engine.DriftMemberMissing:     paprikav1.ReleaseTrainDriftKind_RELEASE_TRAIN_DRIFT_KIND_MEMBER_MISSING,
	engine.DriftMembershipChanged: paprikav1.ReleaseTrainDriftKind_RELEASE_TRAIN_DRIFT_KIND_MEMBERSHIP_CHANGED,
}

func toProtoTrainDriftKind(k engine.PinDriftKind) paprikav1.ReleaseTrainDriftKind {
	if v, ok := trainDriftKindToProto[k]; ok {
		return v
	}
	return paprikav1.ReleaseTrainDriftKind_RELEASE_TRAIN_DRIFT_KIND_UNSPECIFIED
}

package apiserver

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"

	"connectrpc.com/connect"
	"golang.org/x/sync/errgroup"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"sigs.k8s.io/controller-runtime/pkg/client"

	pipelinesv1alpha1 "github.com/benebsworth/paprika/api/pipelines/v1alpha1"
	"github.com/benebsworth/paprika/internal/api/auth"
	paprikav1 "github.com/benebsworth/paprika/internal/api/paprika/v1"
	"github.com/benebsworth/paprika/internal/engine"
	"github.com/benebsworth/paprika/internal/journal"
)

const (
	rollbackSourceRevisionAnnotation = "paprika.io/source-revision"
	rollbackScopeNotice              = "Resource rollback only: re-applies retained Kubernetes manifests to the target cluster. Rollback does not create a new Release CR, Kubernetes updates are not atomic across resources, and database changes, migrations, or external side effects are not implicitly reversed."
)

// GetReleaseRollbackPlan projects the exact controller-selected (or explicitly
// chosen eligible) restore snapshot, target Stage/Cluster routing, SHA-256
// snapshot hash, and resource delta without mutating the Release.
func (s *PaprikaServer) GetReleaseRollbackPlan(
	ctx context.Context,
	req *connect.Request[paprikav1.GetReleaseRollbackPlanRequest],
) (*connect.Response[paprikav1.GetReleaseRollbackPlanResponse], error) {
	if strings.TrimSpace(req.Msg.Namespace) == "" || strings.TrimSpace(req.Msg.Name) == "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("namespace and name are required"))
	}

	var release pipelinesv1alpha1.Release
	if err := s.client.Get(ctx, client.ObjectKey{Namespace: req.Msg.Namespace, Name: req.Msg.Name}, &release); err != nil {
		if apierrors.IsNotFound(err) {
			return nil, connect.NewError(connect.CodeNotFound, fmt.Errorf("release %s/%s not found", req.Msg.Namespace, req.Msg.Name))
		}
		return nil, fmt.Errorf("getting release: %w", err)
	}

	app, err := s.authorizeReleaseRollbackRead(ctx, &release)
	if err != nil {
		return nil, err
	}

	plan, _, err := s.buildReleaseRollbackPlan(ctx, &release, app, strings.TrimSpace(req.Msg.RestoreReleaseName))
	if err != nil {
		return nil, err
	}
	if app != nil {
		s.recordApplicationJournalEvent(ctx, app, &journal.EventRecord{
			ReleaseName:   release.Name,
			ReleaseUID:    string(release.UID),
			Category:      journal.CategoryRollbackPreview,
			Operation:     "Rollback preview",
			Title:         "Rollback preview requested",
			Status:        journal.StatusPending,
			ResultSummary: "Read-only rollback plan previewed (rollback not executed)",
		})
	}
	return connect.NewResponse(plan), nil
}

func (s *PaprikaServer) authorizeReleaseRollbackRead(
	ctx context.Context,
	release *pipelinesv1alpha1.Release,
) (*pipelinesv1alpha1.Application, error) {
	appName := release.Labels[engine.ApplicationNameLabelKey]
	if appName != "" {
		var app pipelinesv1alpha1.Application
		if err := s.client.Get(ctx, client.ObjectKey{Namespace: release.Namespace, Name: appName}, &app); err == nil {
			if authErr := s.authorizeApplication(ctx, auth.ActionRead, &app); authErr != nil {
				return nil, connect.NewError(connect.CodePermissionDenied, authErr)
			}
			return &app, nil
		}
	}
	if !s.authorizeProjectFromLabels(ctx, release, auth.ResourceReleases) {
		return nil, connect.NewError(connect.CodePermissionDenied, auth.ErrUnauthorized)
	}
	return nil, nil
}

type builtRollbackArtifacts struct {
	binding    *engine.RollbackBinding
	target     *pipelinesv1alpha1.Release
	snapshotCM *corev1.ConfigMap
	stage      *pipelinesv1alpha1.Stage
}

func (s *PaprikaServer) buildReleaseRollbackPlan(
	ctx context.Context,
	current *pipelinesv1alpha1.Release,
	app *pipelinesv1alpha1.Application,
	requestedRestore string,
) (*paprikav1.GetReleaseRollbackPlanResponse, *builtRollbackArtifacts, error) {
	appName := current.Labels[engine.ApplicationNameLabelKey]
	candidates, controllerDefault, err := s.listRollbackCandidates(ctx, current, appName)
	if err != nil {
		return nil, nil, err
	}

	var blockers []*paprikav1.RollbackPlanBlocker
	blockers = append(blockers, collectSourceReleaseBlockers(current, appName)...)

	selectedTarget, selectionMode, targetBlockers := chooseRollbackTarget(candidates, controllerDefault, requestedRestore)
	blockers = append(blockers, targetBlockers...)

	inputs, err := s.loadRollbackPlanInputs(ctx, current, selectedTarget)
	if err != nil {
		return nil, nil, err
	}
	blockers = append(blockers, inputs.blockers...)

	targetIdentity := buildTargetIdentity(inputs.stage, current)
	binding := buildRollbackBinding(current, selectedTarget, inputs.restoreCM, inputs.restoreManifests, inputs.stage, selectionMode)
	deltas, diffBlocker := computePlanDeltas(inputs.currentManifests, inputs.restoreManifests)
	if diffBlocker != nil {
		blockers = append(blockers, diffBlocker)
	}

	syncPolicy := applicationSyncPolicy(app)
	resp := &paprikav1.GetReleaseRollbackPlanResponse{
		ApplicationName:       appName,
		PlanVersion:           bindingPlanVersion(binding),
		ObservedAtUnixMs:      s.now().UTC().UnixMilli(),
		Eligible:              len(blockers) == 0 && binding != nil,
		SelectionMode:         selectionMode,
		CurrentRelease:        buildReleaseIdentity(current, inputs.currentCM, inputs.currentManifests),
		RestoreSnapshot:       buildReleaseIdentity(selectedTarget, inputs.restoreCM, inputs.restoreManifests),
		Target:                targetIdentity,
		Changes:               deltas,
		Blockers:              blockers,
		Candidates:            s.buildCandidateSummaries(ctx, current.Namespace, candidates, controllerDefault, selectedTarget, inputs.restoreCM != nil && len(inputs.restoreManifests) > 0),
		ScopeNotice:           rollbackScopeNotice,
		SyncBehaviorNotice:    buildRollbackSyncNotice(syncPolicy),
		ApplicationSyncPolicy: syncPolicy,
	}

	return resp, &builtRollbackArtifacts{
		binding:    binding,
		target:     selectedTarget,
		snapshotCM: inputs.restoreCM,
		stage:      inputs.stage,
	}, nil
}

type rollbackPlanInputs struct {
	currentCM        *corev1.ConfigMap
	currentManifests []byte
	restoreCM        *corev1.ConfigMap
	restoreManifests []byte
	stage            *pipelinesv1alpha1.Stage
	blockers         []*paprikav1.RollbackPlanBlocker
}

func (s *PaprikaServer) loadRollbackPlanInputs(
	ctx context.Context,
	current, selectedTarget *pipelinesv1alpha1.Release,
) (*rollbackPlanInputs, error) {
	var (
		out            rollbackPlanInputs
		restoreBlocker *paprikav1.RollbackPlanBlocker
		stageBlocker   *paprikav1.RollbackPlanBlocker
	)
	g, gctx := errgroup.WithContext(ctx)
	g.Go(func() error {
		cm, manifests, err := s.fetchSnapshotConfigMap(gctx, current.Namespace, engine.ReleaseSnapshotName(current))
		if err != nil {
			return err
		}
		out.currentCM = cm
		out.currentManifests = manifests
		return nil
	})
	g.Go(func() error {
		cm, manifests, blocker, err := s.loadRestoreSnapshot(gctx, current.Namespace, selectedTarget)
		if err != nil {
			return err
		}
		out.restoreCM = cm
		out.restoreManifests = manifests
		restoreBlocker = blocker
		return nil
	})
	g.Go(func() error {
		stage, blocker, err := s.fetchRollbackStage(gctx, current.Namespace, current.Spec.Target)
		if err != nil {
			return err
		}
		out.stage = stage
		stageBlocker = blocker
		return nil
	})
	if err := g.Wait(); err != nil {
		return nil, fmt.Errorf("load rollback plan inputs: %w", err)
	}
	if restoreBlocker != nil {
		out.blockers = append(out.blockers, restoreBlocker)
	}
	if stageBlocker != nil {
		out.blockers = append(out.blockers, stageBlocker)
	}
	return &out, nil
}

func computePlanDeltas(currentManifests, restoreManifests []byte) ([]*paprikav1.RollbackResourceDelta, *paprikav1.RollbackPlanBlocker) {
	if len(restoreManifests) == 0 {
		return nil, nil
	}
	rawChanges, err := engine.ComputeRollbackResourceDelta(currentManifests, restoreManifests)
	if err != nil {
		return nil, &paprikav1.RollbackPlanBlocker{
			Code:    "SNAPSHOT_PARSE_ERROR",
			Message: fmt.Sprintf("Failed to parse manifest snapshots for diff: %v", err),
		}
	}
	return convertRollbackResourceDeltas(rawChanges), nil
}

func bindingPlanVersion(binding *engine.RollbackBinding) string {
	if binding == nil {
		return ""
	}
	return binding.PlanVersion
}

func applicationSyncPolicy(app *pipelinesv1alpha1.Application) string {
	if app == nil {
		return ""
	}
	return string(app.Spec.SyncPolicy)
}

func (s *PaprikaServer) listRollbackCandidates(
	ctx context.Context,
	current *pipelinesv1alpha1.Release,
	appName string,
) (candidates []*pipelinesv1alpha1.Release, controllerDefault *pipelinesv1alpha1.Release, err error) {
	if appName == "" {
		return nil, nil, nil
	}
	var list pipelinesv1alpha1.ReleaseList
	if err = s.client.List(ctx, &list,
		client.InNamespace(current.Namespace),
		client.MatchingLabels{engine.ApplicationNameLabelKey: appName},
	); err != nil {
		return nil, nil, fmt.Errorf("listing application releases for rollback plan: %w", err)
	}
	candidates = engine.CollectRollbackCandidates(current, &list)
	controllerDefault = engine.SelectControllerRollbackTarget(candidates)
	return candidates, controllerDefault, nil
}

func collectSourceReleaseBlockers(current *pipelinesv1alpha1.Release, appName string) []*paprikav1.RollbackPlanBlocker {
	var blockers []*paprikav1.RollbackPlanBlocker
	if appName == "" {
		blockers = append(blockers, &paprikav1.RollbackPlanBlocker{
			Code:    "MISSING_APPLICATION_LABEL",
			Message: fmt.Sprintf("Release %q is missing the %s label required to locate prior snapshots.", current.Name, engine.ApplicationNameLabelKey),
		})
	}
	if current.Status.Phase == pipelinesv1alpha1.ReleaseRolledBack {
		blockers = append(blockers, &paprikav1.RollbackPlanBlocker{
			Code:    "RELEASE_ALREADY_ROLLED_BACK",
			Message: fmt.Sprintf("Release %q is already in phase RolledBack and cannot be rolled back again.", current.Name),
		})
	}
	if current.Status.Phase == pipelinesv1alpha1.ReleaseSuperseded {
		blockers = append(blockers, &paprikav1.RollbackPlanBlocker{
			Code:    "RELEASE_SUPERSEDED",
			Message: fmt.Sprintf("Release %q has already been superseded; roll back from the active current release instead.", current.Name),
		})
	}
	return blockers
}

func chooseRollbackTarget(
	candidates []*pipelinesv1alpha1.Release,
	controllerDefault *pipelinesv1alpha1.Release,
	requestedRestore string,
) (selected *pipelinesv1alpha1.Release, mode string, blockers []*paprikav1.RollbackPlanBlocker) {
	if requestedRestore == "" {
		if controllerDefault == nil {
			return nil, engine.RollbackSelectionController, []*paprikav1.RollbackPlanBlocker{{
				Code:    "NO_ELIGIBLE_SNAPSHOT",
				Message: "No eligible prior release with a retained manifest snapshot exists for this application and target stage.",
			}}
		}
		return controllerDefault, engine.RollbackSelectionController, nil
	}
	for _, c := range candidates {
		if c.Name == requestedRestore {
			return c, engine.RollbackSelectionExplicit, nil
		}
	}
	return nil, engine.RollbackSelectionExplicit, []*paprikav1.RollbackPlanBlocker{{
		Code:    "RESTORE_TARGET_INELIGIBLE",
		Message: fmt.Sprintf("Requested restore release %q is not an eligible same-target non-failed release with a snapshot.", requestedRestore),
	}}
}

func (s *PaprikaServer) fetchSnapshotConfigMap(
	ctx context.Context,
	namespace, name string,
) (cm *corev1.ConfigMap, manifests []byte, err error) {
	if name == "" {
		return nil, nil, nil
	}
	var obj corev1.ConfigMap
	if getErr := s.client.Get(ctx, client.ObjectKey{Namespace: namespace, Name: name}, &obj); getErr != nil {
		if apierrors.IsNotFound(getErr) {
			return nil, nil, nil
		}
		return nil, nil, fmt.Errorf("fetching snapshot ConfigMap %q: %w", name, getErr)
	}
	raw := obj.Data["manifests.yaml"]
	if strings.TrimSpace(raw) == "" {
		return &obj, nil, nil
	}
	return &obj, []byte(raw), nil
}

func (s *PaprikaServer) loadRestoreSnapshot(
	ctx context.Context,
	namespace string,
	selectedTarget *pipelinesv1alpha1.Release,
) (cm *corev1.ConfigMap, manifests []byte, blocker *paprikav1.RollbackPlanBlocker, err error) {
	if selectedTarget == nil {
		return nil, nil, nil, nil
	}
	snapName := engine.ReleaseSnapshotName(selectedTarget)
	cm, manifests, err = s.fetchSnapshotConfigMap(ctx, namespace, snapName)
	if err != nil {
		return nil, nil, nil, err
	}
	if cm == nil {
		return nil, nil, &paprikav1.RollbackPlanBlocker{
			Code:    "SNAPSHOT_UNAVAILABLE",
			Message: fmt.Sprintf("Restore snapshot ConfigMap %q for release %q is missing or was garbage-collected.", snapName, selectedTarget.Name),
		}, nil
	}
	if len(manifests) == 0 {
		return cm, nil, &paprikav1.RollbackPlanBlocker{
			Code:    "SNAPSHOT_EMPTY",
			Message: fmt.Sprintf("Restore snapshot ConfigMap %q is missing its manifests.yaml payload.", snapName),
		}, nil
	}
	return cm, manifests, nil, nil
}

func (s *PaprikaServer) fetchRollbackStage(
	ctx context.Context,
	namespace, stageName string,
) (stage *pipelinesv1alpha1.Stage, blocker *paprikav1.RollbackPlanBlocker, err error) {
	if stageName == "" {
		return nil, &paprikav1.RollbackPlanBlocker{
			Code:    "TARGET_STAGE_UNAVAILABLE",
			Message: "Release has no target stage configured.",
		}, nil
	}
	var obj pipelinesv1alpha1.Stage
	if getErr := s.client.Get(ctx, client.ObjectKey{Namespace: namespace, Name: stageName}, &obj); getErr != nil {
		if apierrors.IsNotFound(getErr) {
			return nil, &paprikav1.RollbackPlanBlocker{
				Code:    "TARGET_STAGE_UNAVAILABLE",
				Message: fmt.Sprintf("Target Stage %s/%s no longer exists or cannot be resolved.", namespace, stageName),
			}, nil
		}
		return nil, nil, fmt.Errorf("fetching target stage %q: %w", stageName, getErr)
	}
	return &obj, nil, nil
}

func buildReleaseIdentity(
	release *pipelinesv1alpha1.Release,
	cm *corev1.ConfigMap,
	manifests []byte,
) *paprikav1.RollbackReleaseIdentity {
	if release == nil {
		return nil
	}
	id := &paprikav1.RollbackReleaseIdentity{
		Namespace:        release.Namespace,
		Name:             release.Name,
		Uid:              string(release.UID),
		Phase:            string(release.Status.Phase),
		Revision:         release.Annotations[rollbackSourceRevisionAnnotation],
		Pipeline:         release.Spec.Pipeline,
		Target:           release.Spec.Target,
		CreatedAt:        release.CreationTimestamp.Unix(),
		SnapshotName:     engine.ReleaseSnapshotName(release),
		SnapshotRetained: cm != nil && len(manifests) > 0,
	}
	if cm != nil {
		id.SnapshotUid = string(cm.UID)
	}
	if len(manifests) > 0 {
		id.SnapshotHash = engine.SnapshotManifestHash(manifests)
	}
	return id
}

func buildTargetIdentity(stage *pipelinesv1alpha1.Stage, current *pipelinesv1alpha1.Release) *paprikav1.RollbackTargetIdentity {
	id := &paprikav1.RollbackTargetIdentity{
		StageName:        current.Spec.Target,
		TargetConfigHash: engine.TargetConfigFingerprint(stage, current),
		StageAvailable:   stage != nil,
	}
	if stage != nil {
		id.StageUid = string(stage.UID)
		id.Ring = safeInt32(stage.Spec.Ring)
		id.ClusterName = stage.Spec.Cluster.Name
		id.ClusterMode = string(stage.Spec.Cluster.Mode)
		if id.ClusterName == "" && id.ClusterMode == "" {
			id.ClusterName = "in-cluster"
			id.ClusterMode = string(pipelinesv1alpha1.ClusterModeInCluster)
		}
	}
	return id
}

func buildRollbackBinding(
	current *pipelinesv1alpha1.Release,
	target *pipelinesv1alpha1.Release,
	restoreCM *corev1.ConfigMap,
	restoreManifests []byte,
	stage *pipelinesv1alpha1.Stage,
	selectionMode string,
) *engine.RollbackBinding {
	if current == nil || target == nil || restoreCM == nil || len(restoreManifests) == 0 || stage == nil {
		return nil
	}
	clusterName := stage.Spec.Cluster.Name
	if clusterName == "" {
		clusterName = "in-cluster"
	}
	b := &engine.RollbackBinding{
		CurrentRelease:    current.Name,
		CurrentReleaseUID: string(current.UID),
		RestoreRelease:    target.Name,
		RestoreReleaseUID: string(target.UID),
		SnapshotName:      restoreCM.Name,
		SnapshotUID:       string(restoreCM.UID),
		SnapshotHash:      engine.SnapshotManifestHash(restoreManifests),
		TargetStage:       stage.Name,
		TargetCluster:     clusterName,
		TargetConfigHash:  engine.TargetConfigFingerprint(stage, current),
		SelectionMode:     selectionMode,
	}
	b.PlanVersion = engine.ComputeRollbackPlanVersion(b)
	return b
}

func (s *PaprikaServer) buildCandidateSummaries(
	ctx context.Context,
	namespace string,
	candidates []*pipelinesv1alpha1.Release,
	controllerDefault *pipelinesv1alpha1.Release,
	selectedTarget *pipelinesv1alpha1.Release,
	selectedRetained bool,
) []*paprikav1.RollbackCandidateSummary {
	out := make([]*paprikav1.RollbackCandidateSummary, len(candidates))
	sem := make(chan struct{}, 8)
	var wg sync.WaitGroup
	for i, c := range candidates {
		snapName := engine.ReleaseSnapshotName(c)
		if selectedTarget != nil && c.Name == selectedTarget.Name {
			out[i] = newRollbackCandidateSummary(c, snapName, selectedRetained, controllerDefault)
			continue
		}
		wg.Add(1)
		sem <- struct{}{}
		go func(idx int, candidate *pipelinesv1alpha1.Release, name string) {
			defer wg.Done()
			defer func() { <-sem }()
			cm, manifests, err := s.fetchSnapshotConfigMap(ctx, namespace, name)
			retained := err == nil && cm != nil && len(manifests) > 0
			out[idx] = newRollbackCandidateSummary(candidate, name, retained, controllerDefault)
		}(i, c, snapName)
	}
	wg.Wait()
	return out
}

func newRollbackCandidateSummary(
	c *pipelinesv1alpha1.Release,
	snapName string,
	retained bool,
	controllerDefault *pipelinesv1alpha1.Release,
) *paprikav1.RollbackCandidateSummary {
	return &paprikav1.RollbackCandidateSummary{
		Name:               c.Name,
		Uid:                string(c.UID),
		Phase:              string(c.Status.Phase),
		Revision:           c.Annotations[rollbackSourceRevisionAnnotation],
		CreatedAt:          c.CreationTimestamp.Unix(),
		SnapshotName:       snapName,
		SnapshotRetained:   retained,
		ControllerSelected: controllerDefault != nil && c.Name == controllerDefault.Name,
	}
}

func convertRollbackResourceDeltas(changes []engine.RollbackResourceChange) []*paprikav1.RollbackResourceDelta {
	out := make([]*paprikav1.RollbackResourceDelta, 0, len(changes))
	for i := range changes {
		ch := &changes[i]
		out = append(out, &paprikav1.RollbackResourceDelta{
			ApiVersion:    ch.APIVersion,
			Kind:          ch.Kind,
			Namespace:     ch.Namespace,
			Name:          ch.Name,
			ChangeKind:    ch.ChangeKind,
			FieldSummary:  ch.FieldSummary,
			BeforeSummary: ch.BeforeSummary,
			AfterSummary:  ch.AfterSummary,
			Summary:       ch.Summary,
			ChangedPaths:  ch.ChangedPaths,
		})
	}
	return out
}

func buildRollbackSyncNotice(syncPolicy string) string {
	if strings.EqualFold(syncPolicy, "Auto") {
		return "Rollback spends this release's automatic retry cap so the same failed revision is not immediately re-applied. However, Auto sync is enabled: a new source commit or explicit manual sync will converge desired Git state unless you also revert the source or switch to Manual sync."
	}
	return "Rollback marks this release RolledBack and re-applies the retained snapshot manifests. Future desired-state syncs remain controlled by the Application's sync policy and source revision."
}

func hasRollbackBindingFields(req *paprikav1.RollbackReleaseRequest) bool {
	return req.ExpectedCurrentReleaseUid != nil ||
		req.RestoreReleaseName != nil ||
		req.ExpectedRestoreReleaseUid != nil ||
		req.ExpectedSnapshotName != nil ||
		req.ExpectedSnapshotUid != nil ||
		req.ExpectedSnapshotHash != nil ||
		req.ExpectedTargetConfigHash != nil ||
		req.ExpectedPlanVersion != nil
}

func (s *PaprikaServer) prepareBoundRollback(
	ctx context.Context,
	release *pipelinesv1alpha1.Release,
	app *pipelinesv1alpha1.Application,
	req *paprikav1.RollbackReleaseRequest,
) (*engine.RollbackBinding, error) {
	plan, artifacts, err := s.buildReleaseRollbackPlan(ctx, release, app, strings.TrimSpace(req.GetRestoreReleaseName()))
	if err != nil {
		return nil, err
	}
	if !plan.Eligible || artifacts.binding == nil {
		msg := "rollback plan is not eligible; refresh plan to inspect blockers"
		if len(plan.Blockers) > 0 {
			msg = plan.Blockers[0].Message
		}
		return nil, connect.NewError(connect.CodeFailedPrecondition, errors.New(msg))
	}

	binding := artifacts.binding
	if err := checkRollbackExpectations(req, binding); err != nil {
		return nil, connect.NewError(connect.CodeFailedPrecondition, err)
	}
	if err := engine.ValidateRollbackBinding(binding, release, artifacts.target, artifacts.snapshotCM, artifacts.stage); err != nil {
		return nil, connect.NewError(connect.CodeFailedPrecondition, err)
	}
	return binding, nil
}

func checkRollbackExpectations(req *paprikav1.RollbackReleaseRequest, live *engine.RollbackBinding) error {
	if err := checkRollbackReleaseExpectations(req, live); err != nil {
		return err
	}
	return checkRollbackSnapshotAndTargetExpectations(req, live)
}

func checkRollbackReleaseExpectations(req *paprikav1.RollbackReleaseRequest, live *engine.RollbackBinding) error {
	if req.ExpectedCurrentReleaseUid != nil && *req.ExpectedCurrentReleaseUid != live.CurrentReleaseUID {
		return fmt.Errorf("current release identity changed since rollback plan (expected UID %q, live UID %q); refresh rollback plan", *req.ExpectedCurrentReleaseUid, live.CurrentReleaseUID)
	}
	if req.ExpectedRestoreReleaseUid != nil && *req.ExpectedRestoreReleaseUid != live.RestoreReleaseUID {
		return fmt.Errorf("restore release identity changed since rollback plan (expected UID %q, live UID %q); refresh rollback plan", *req.ExpectedRestoreReleaseUid, live.RestoreReleaseUID)
	}
	if req.ExpectedSnapshotName != nil && *req.ExpectedSnapshotName != live.SnapshotName {
		return fmt.Errorf("restore snapshot changed since rollback plan (expected %q, live %q); refresh rollback plan", *req.ExpectedSnapshotName, live.SnapshotName)
	}
	return nil
}

func checkRollbackSnapshotAndTargetExpectations(req *paprikav1.RollbackReleaseRequest, live *engine.RollbackBinding) error {
	if req.ExpectedSnapshotUid != nil && *req.ExpectedSnapshotUid != live.SnapshotUID {
		return errors.New("restore snapshot ConfigMap was replaced since rollback plan; refresh rollback plan")
	}
	if req.ExpectedSnapshotHash != nil && *req.ExpectedSnapshotHash != live.SnapshotHash {
		return errors.New("restore snapshot hash changed since rollback plan; refresh rollback plan")
	}
	if req.ExpectedTargetConfigHash != nil && *req.ExpectedTargetConfigHash != live.TargetConfigHash {
		return errors.New("target Stage/Cluster routing changed since rollback plan; refresh rollback plan")
	}
	if req.ExpectedPlanVersion != nil && *req.ExpectedPlanVersion != live.PlanVersion {
		return fmt.Errorf("rollback plan version %q is stale (live plan %q); refresh rollback plan before executing", *req.ExpectedPlanVersion, live.PlanVersion)
	}
	return nil
}

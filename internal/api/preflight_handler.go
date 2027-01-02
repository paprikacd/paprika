package apiserver

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

	"connectrpc.com/connect"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/client-go/dynamic"
	"sigs.k8s.io/controller-runtime/pkg/client"

	clustersv1alpha1 "github.com/benebsworth/paprika/api/clusters/v1alpha1"
	pipelinesv1alpha1 "github.com/benebsworth/paprika/api/pipelines/v1alpha1"
	policyv1alpha1 "github.com/benebsworth/paprika/api/policy/v1alpha1"
	rolloutsv1alpha1 "github.com/benebsworth/paprika/api/rollouts/v1alpha1"
	"github.com/benebsworth/paprika/internal/api/auth"
	paprikav1 "github.com/benebsworth/paprika/internal/api/paprika/v1"
	"github.com/benebsworth/paprika/internal/engine"
	"github.com/benebsworth/paprika/internal/policy"
)

const (
	preflightCollectionTimeout   = 15 * time.Second
	maxPreflightResourcesPerApp  = 250
	preflightNotConfiguredReason = "Kubernetes control-plane client is not configured for deployment preflight."
)

// GetDeploymentPreflight computes a read-only, target-aware deployment plan
// against the Application's actual resolved target Stage and Cluster.
//
// Invariants (F25 / #242):
//   - Never mutates Kubernetes state (only DryRun: ["All"] on the resolved target
//     dynamic client when include_admission=true and caller has write auth).
//   - Never substitutes management-cluster reads for a remote or agent cluster.
//   - Keeps apply, read, verification, hooks, rollout, and admission states
//     explicit and separate.
//   - Keeps local CEL policy findings separate from server-side admission.
func (s *PaprikaServer) GetDeploymentPreflight(
	ctx context.Context,
	req *connect.Request[paprikav1.GetDeploymentPreflightRequest],
) (*connect.Response[paprikav1.GetDeploymentPreflightResponse], error) {
	if req == nil || req.Msg == nil {
		return nil, fleetInvalidArgument("request is required")
	}
	ns := strings.TrimSpace(req.Msg.Namespace)
	name := strings.TrimSpace(req.Msg.Name)
	if ns == "" || name == "" {
		return nil, fleetInvalidArgument("namespace and name are required")
	}
	if s.client == nil {
		return connect.NewResponse(notConfiguredPreflightResponse(ns, name)), nil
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
	callerCanWrite := s.authorizeApplication(ctx, auth.ActionWrite, &app) == nil

	preflightCtx, cancel := context.WithTimeout(ctx, preflightCollectionTimeout)
	defer cancel()

	resp, err := s.buildDeploymentPreflight(preflightCtx, &app, req.Msg, callerCanWrite)
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(resp), nil
}

func notConfiguredPreflightResponse(ns, name string) *paprikav1.GetDeploymentPreflightResponse {
	return &paprikav1.GetDeploymentPreflightResponse{
		State:              paprikav1.DataState_DATA_STATE_NOT_CONFIGURED,
		UnavailableReason:  preflightNotConfiguredReason,
		Application:        &paprikav1.FleetObjectKey{Namespace: ns, Name: name},
		PointInTimeNotice:  engine.DeploymentPreflightPointInTimeNotice,
		RevalidationNotice: engine.DeploymentPreflightRevalidationNotice,
		NoChangesApplied:   true,
	}
}

type resolvedPreflightTarget struct {
	stage              *pipelinesv1alpha1.Stage
	inlineStage        *pipelinesv1alpha1.ApplicationPromotionStage
	stageName          string
	clusterRef         pipelinesv1alpha1.ClusterRef
	target             targetCluster
	targetErr          error
	clusterMode        clustersv1alpha1.ClusterMode
	clusterUnreachable bool
	unavailableWhy     string
	effectivePolicies  []pipelinesv1alpha1.ManagementPolicy
	dyn                dynamic.Interface
	mapper             meta.RESTMapper
	targetNamespace    string
}

type preflightAdmissionCounts struct {
	passed  int
	failed  int
	unknown int
}

func (s *PaprikaServer) buildDeploymentPreflight(
	ctx context.Context,
	app *pipelinesv1alpha1.Application,
	req *paprikav1.GetDeploymentPreflightRequest,
	callerCanWrite bool,
) (*paprikav1.GetDeploymentPreflightResponse, error) {
	observedAt := s.now().UTC()

	release, err := s.resolvePreflightRelease(ctx, app, strings.TrimSpace(req.ReleaseName))
	if err != nil {
		return nil, err
	}
	resolved, err := s.resolvePreflightTarget(ctx, app, release, strings.TrimSpace(req.Stage))
	if err != nil {
		return nil, err
	}

	rawManifests := s.loadPreflightManifestBytes(ctx, app, release)
	syncObjs, declaredHooks, parseErr := engine.PartitionPreflightManifests(rawManifests, resolved.targetNamespace)

	canRead := preflightCanReadTarget(resolved)
	canAdmit := canRead && req.IncludeAdmission && callerCanWrite

	var (
		localFindings       []*paprikav1.PreflightPolicyFinding
		enforcedPolicyFails int
		wg                  sync.WaitGroup
	)
	wg.Add(1)
	go func() {
		defer wg.Done()
		localFindings, enforcedPolicyFails = s.evaluatePreflightLocalPolicies(ctx, app, rawManifests, resolved.targetNamespace)
	}()
	entries, admCounts := s.evaluatePreflightResources(
		ctx, app, resolved, syncObjs, canRead, canAdmit, req.IncludeAdmission, callerCanWrite,
	)
	wg.Wait()

	caps := s.computePreflightCapabilities(
		ctx, app, resolved, declaredHooks, req.IncludeAdmission, callerCanWrite, admCounts,
	)

	candidateVersion := resolvePreflightCandidateVersion(app, release)
	clusterKey := firstNonEmpty(resolved.target.key, "in-cluster")
	binding := engine.ComputePreflightPlanBinding(
		rawManifests, app, resolved.stage, clusterKey, resolved.targetNamespace, candidateVersion,
	)

	blockers := engine.CollectPreflightBlockers(&caps, declaredHooks, enforcedPolicyFails, admCounts.failed)
	if parseErr != nil {
		blockers = append(blockers, fmt.Sprintf("Failed to parse candidate manifests: %v", parseErr))
	} else if len(rawManifests) == 0 {
		blockers = append(blockers, "No rendered candidate manifests are available for preflight evaluation.")
	}

	return assemblePreflightResponse(
		app, release, resolved, candidateVersion, binding, observedAt,
		&caps, entries, declaredHooks, localFindings, admCounts, enforcedPolicyFails, blockers,
	), nil
}

func (s *PaprikaServer) resolvePreflightRelease(
	ctx context.Context,
	app *pipelinesv1alpha1.Application,
	requestedName string,
) (*pipelinesv1alpha1.Release, error) {
	if requestedName != "" {
		var rel pipelinesv1alpha1.Release
		if err := s.client.Get(ctx, client.ObjectKey{Namespace: app.Namespace, Name: requestedName}, &rel); err != nil {
			if apierrors.IsNotFound(err) {
				return nil, connect.NewError(connect.CodeNotFound, fmt.Errorf("release %s/%s not found", app.Namespace, requestedName))
			}
			return nil, fmt.Errorf("getting release %s/%s: %w", app.Namespace, requestedName, err)
		}
		return &rel, nil
	}
	if app.Status.ReleaseRef == "" {
		return nil, nil
	}
	var rel pipelinesv1alpha1.Release
	if err := s.client.Get(ctx, client.ObjectKey{Namespace: app.Namespace, Name: app.Status.ReleaseRef}, &rel); err != nil {
		if apierrors.IsNotFound(err) {
			return nil, nil
		}
		return nil, fmt.Errorf("getting active release %s/%s: %w", app.Namespace, app.Status.ReleaseRef, err)
	}
	return &rel, nil
}

func (s *PaprikaServer) resolvePreflightTarget(
	ctx context.Context,
	app *pipelinesv1alpha1.Application,
	release *pipelinesv1alpha1.Release,
	requestedStage string,
) (*resolvedPreflightTarget, error) {
	res := &resolvedPreflightTarget{
		targetNamespace: firstNonEmpty(app.Spec.Source.TargetNamespace, app.Namespace),
		clusterMode:     clustersv1alpha1.ClusterModeInCluster,
	}

	stageCR, inlineStage, stageName, err := s.findPreflightStage(ctx, app, release, requestedStage)
	if err != nil {
		return nil, err
	}
	res.stage = stageCR
	res.inlineStage = inlineStage
	res.stageName = stageName

	var stagePolicies []pipelinesv1alpha1.ManagementPolicy
	switch {
	case stageCR != nil:
		res.clusterRef = stageCR.Spec.Cluster
		stagePolicies = stageCR.Spec.ManagementPolicies
	case inlineStage != nil:
		res.clusterRef = inlineStage.Cluster
		stagePolicies = inlineStage.ManagementPolicies
	default:
		res.target, res.targetErr = s.applicationTargetCluster(ctx, app)
	}

	s.populatePreflightClusterTransport(ctx, app.Namespace, res, stagePolicies)
	return res, nil
}

func (s *PaprikaServer) findPreflightStage(
	ctx context.Context,
	app *pipelinesv1alpha1.Application,
	release *pipelinesv1alpha1.Release,
	requestedStage string,
) (*pipelinesv1alpha1.Stage, *pipelinesv1alpha1.ApplicationPromotionStage, string, error) {
	if requestedStage != "" {
		return s.findExplicitPreflightStage(ctx, app, requestedStage)
	}
	candidate := ""
	if release != nil {
		candidate = firstNonEmpty(release.Spec.Target, release.Status.CurrentStage)
	}
	if candidate == "" {
		var err error
		candidate, err = s.currentStageName(ctx, app)
		if err != nil {
			return nil, nil, "", err
		}
	}
	if candidate != "" {
		if st := s.getStageIfPresent(ctx, app.Namespace, candidate); st != nil {
			return st, nil, firstNonEmpty(st.Spec.Name, st.Name), nil
		}
		if st := s.getStageIfPresent(ctx, app.Namespace, app.Name+"-"+candidate); st != nil {
			return st, nil, firstNonEmpty(st.Spec.Name, st.Name), nil
		}
		if inline := findInlineStage(app.Spec.Stages, candidate); inline != nil {
			return nil, inline, inline.Name, nil
		}
	}
	if len(app.Spec.Stages) == 1 {
		st := &app.Spec.Stages[0]
		return nil, st, st.Name, nil
	}
	return nil, nil, firstNonEmpty(app.Status.CurrentStage, "default"), nil
}

func (s *PaprikaServer) findExplicitPreflightStage(
	ctx context.Context,
	app *pipelinesv1alpha1.Application,
	requestedStage string,
) (*pipelinesv1alpha1.Stage, *pipelinesv1alpha1.ApplicationPromotionStage, string, error) {
	if st := s.getStageIfPresent(ctx, app.Namespace, requestedStage); st != nil {
		return st, nil, firstNonEmpty(st.Spec.Name, st.Name), nil
	}
	if st := s.getStageIfPresent(ctx, app.Namespace, app.Name+"-"+requestedStage); st != nil {
		return st, nil, firstNonEmpty(st.Spec.Name, st.Name), nil
	}
	if inline := findInlineStage(app.Spec.Stages, requestedStage); inline != nil {
		return nil, inline, inline.Name, nil
	}
	return nil, nil, "", connect.NewError(connect.CodeNotFound,
		fmt.Errorf("stage %q not found for application %s/%s", requestedStage, app.Namespace, app.Name))
}

func (s *PaprikaServer) getStageIfPresent(ctx context.Context, ns, name string) *pipelinesv1alpha1.Stage {
	var st pipelinesv1alpha1.Stage
	if err := s.client.Get(ctx, client.ObjectKey{Namespace: ns, Name: name}, &st); err != nil {
		return nil
	}
	return &st
}

func findInlineStage(stages []pipelinesv1alpha1.ApplicationPromotionStage, name string) *pipelinesv1alpha1.ApplicationPromotionStage {
	for i := range stages {
		if strings.EqualFold(stages[i].Name, name) {
			return &stages[i]
		}
	}
	return nil
}

func (s *PaprikaServer) populatePreflightClusterTransport(
	ctx context.Context,
	appNS string,
	res *resolvedPreflightTarget,
	stagePolicies []pipelinesv1alpha1.ManagementPolicy,
) {
	if res.stage != nil || res.inlineStage != nil {
		res.target, res.targetErr = s.resolveClusterRef(ctx, &res.clusterRef, appNS)
	}

	clusterPolicies := s.loadPreflightClusterPoliciesAndMode(ctx, appNS, res)
	res.effectivePolicies = pipelinesv1alpha1.IntersectManagementPolicies(clusterPolicies, stagePolicies)

	if res.targetErr != nil {
		res.clusterUnreachable = true
		if res.unavailableWhy == "" {
			res.unavailableWhy = res.targetErr.Error()
		}
		return
	}
	if res.target.agent || res.clusterMode == clustersv1alpha1.ClusterModeAgent {
		res.clusterMode = clustersv1alpha1.ClusterModeAgent
		return
	}
	if res.clusterUnreachable {
		return
	}
	dyn, err := s.targetDynamicClient(ctx, res.target)
	if err != nil {
		res.clusterUnreachable = true
		res.unavailableWhy = err.Error()
		return
	}
	res.dyn = dyn
	res.mapper = targetMapper(s, res.target)
}

func (s *PaprikaServer) loadPreflightClusterPoliciesAndMode(
	ctx context.Context,
	appNS string,
	res *resolvedPreflightTarget,
) []pipelinesv1alpha1.ManagementPolicy {
	if res.clusterRef.Name == "" {
		switch {
		case res.target.agent:
			res.clusterMode = clustersv1alpha1.ClusterModeAgent
		case res.target.key != "":
			res.clusterMode = clustersv1alpha1.ClusterModeDirect
		}
		return nil
	}
	clusterNS := firstNonEmpty(res.clusterRef.Namespace, appNS)
	var cl clustersv1alpha1.Cluster
	if err := s.client.Get(ctx, client.ObjectKey{Namespace: clusterNS, Name: res.clusterRef.Name}, &cl); err != nil {
		return nil
	}
	res.clusterMode = firstClusterMode(cl.Spec.Mode, clustersv1alpha1.ClusterModeDirect)
	if unhealthy, reason := preflightClusterPhaseUnreachable(&cl); unhealthy {
		res.clusterUnreachable = true
		res.unavailableWhy = reason
	}
	return cl.Spec.ManagementPolicies
}

func preflightClusterPhaseUnreachable(cl *clustersv1alpha1.Cluster) (unreachable bool, reason string) {
	switch cl.Status.Phase {
	case clustersv1alpha1.ClusterPhaseUnhealthy:
		return true, "Registered target cluster is unhealthy."
	case clustersv1alpha1.ClusterPhaseDisabled:
		return true, "Registered target cluster is disabled."
	case clustersv1alpha1.ClusterPhasePending, clustersv1alpha1.ClusterPhaseHealthy, "":
		return false, ""
	default:
		return false, ""
	}
}

func firstClusterMode(primary, fallback clustersv1alpha1.ClusterMode) clustersv1alpha1.ClusterMode {
	if primary != "" {
		return primary
	}
	return fallback
}

func (s *PaprikaServer) loadPreflightManifestBytes(
	ctx context.Context,
	app *pipelinesv1alpha1.Application,
	release *pipelinesv1alpha1.Release,
) []byte {
	if release != nil {
		if raw := s.loadReleaseSnapshotBytes(ctx, app.Namespace, release); len(raw) > 0 {
			return raw
		}
	}
	if raw := s.loadSnapshotManifestBytes(ctx, app); len(raw) > 0 {
		return raw
	}
	if s.renderer != nil {
		return s.renderTemplateManifestBytes(ctx, app)
	}
	return nil
}

func (s *PaprikaServer) loadReleaseSnapshotBytes(
	ctx context.Context,
	ns string,
	release *pipelinesv1alpha1.Release,
) []byte {
	cmName := release.Status.RenderedManifestSnapshot
	if cmName == "" && release.Spec.ManifestSource != nil {
		cmName = release.Spec.ManifestSource.ConfigMapRef
	}
	if cmName == "" {
		return nil
	}
	var cm corev1.ConfigMap
	if err := s.client.Get(ctx, client.ObjectKey{Namespace: ns, Name: cmName}, &cm); err != nil {
		return nil
	}
	if raw := cm.Data["manifests.yaml"]; raw != "" {
		return []byte(raw)
	}
	return nil
}

func (s *PaprikaServer) evaluatePreflightLocalPolicies(
	ctx context.Context,
	app *pipelinesv1alpha1.Application,
	rawManifests []byte,
	targetNamespace string,
) (findings []*paprikav1.PreflightPolicyFinding, enforcedFailures int) {
	if len(rawManifests) == 0 {
		return nil, 0
	}
	var list policyv1alpha1.PolicyList
	if err := s.client.List(ctx, &list); err != nil || len(list.Items) == 0 {
		return nil, 0
	}
	applicable := filterPoliciesForProject(list.Items, firstNonEmpty(app.Spec.Project, "default"))
	if len(applicable) == 0 {
		return nil, 0
	}
	evalRes, err := policy.NewCELEvaluator(applicable).Evaluate(ctx, rawManifests, policy.EvaluateOptions{
		Namespace: targetNamespace,
	})
	if err != nil || evalRes == nil {
		return nil, 0
	}
	findings = make([]*paprikav1.PreflightPolicyFinding, 0, len(evalRes.Results))
	for _, r := range evalRes.Results {
		findings = append(findings, &paprikav1.PreflightPolicyFinding{
			PolicyName: r.Name,
			Severity:   r.Severity,
			Action:     r.Action,
			Passed:     r.Passed,
			Message:    r.Message,
		})
		if !r.Passed && strings.EqualFold(r.Action, string(policyv1alpha1.PolicyActionEnforce)) {
			enforcedFailures++
		}
	}
	return findings, enforcedFailures
}

func filterPoliciesForProject(policies []policyv1alpha1.Policy, project string) []policyv1alpha1.Policy {
	out := make([]policyv1alpha1.Policy, 0, len(policies))
	for i := range policies {
		p := policies[i]
		if len(p.Spec.Projects) == 0 || slices.Contains(p.Spec.Projects, project) {
			out = append(out, p)
		}
	}
	return out
}

func preflightCanReadTarget(resolved *resolvedPreflightTarget) bool {
	if resolved.clusterMode == clustersv1alpha1.ClusterModeAgent {
		return false
	}
	if resolved.clusterUnreachable || resolved.dyn == nil {
		return false
	}
	return pipelinesv1alpha1.Allows(resolved.effectivePolicies, pipelinesv1alpha1.ManagementPolicyObserve)
}

func (s *PaprikaServer) evaluatePreflightResources(
	ctx context.Context,
	app *pipelinesv1alpha1.Application,
	resolved *resolvedPreflightTarget,
	syncObjs []*unstructured.Unstructured,
	canRead, canAdmit, includeAdmission, callerCanWrite bool,
) ([]*paprikav1.PreflightResourceEntry, preflightAdmissionCounts) {
	owner, _, onCall := extractAppOperationsOwner(app)
	entries := make([]*paprikav1.PreflightResourceEntry, 0, len(syncObjs))
	desiredKeys := make(map[string]struct{}, len(syncObjs)*2)
	var counts preflightAdmissionCounts

	limit := min(len(syncObjs), maxPreflightResourcesPerApp)
	for i := range limit {
		obj := syncObjs[i]
		resNS := firstNonEmpty(obj.GetNamespace(), resolved.targetNamespace)
		desiredKeys[preflightScopedKey(obj.GetKind(), resNS, obj.GetName())] = struct{}{}
		desiredKeys[obj.GetKind()+"/"+obj.GetName()] = struct{}{}

		entry := evaluateDesiredPreflightObject(
			ctx, app, resolved, obj, resNS, canRead, canAdmit, includeAdmission, callerCanWrite,
			owner, onCall, &counts,
		)
		entries = append(entries, entry)
	}

	pruneEntries := evaluatePrunePreflightResources(
		ctx, app, resolved, desiredKeys, canRead, canAdmit, includeAdmission, callerCanWrite,
		owner, onCall, &counts,
	)
	entries = append(entries, pruneEntries...)
	slices.SortFunc(entries, comparePreflightResourceEntries)
	return entries, counts
}

func evaluateDesiredPreflightObject(
	ctx context.Context,
	app *pipelinesv1alpha1.Application,
	resolved *resolvedPreflightTarget,
	desired *unstructured.Unstructured,
	resNS string,
	canRead, canAdmit, includeAdmission, callerCanWrite bool,
	owner, onCall string,
	counts *preflightAdmissionCounts,
) *paprikav1.PreflightResourceEntry {
	group, version := resolveInitialGroupVersion(resolved.mapper, desired, desired.GetKind())
	entry := &paprikav1.PreflightResourceEntry{
		Group:     group,
		Version:   version,
		Kind:      desired.GetKind(),
		Name:      desired.GetName(),
		Namespace: resNS,
		Owner:     owner,
		OnCall:    onCall,
	}

	if !canRead {
		entry.Action = paprikav1.PreflightOperationAction_PREFLIGHT_OPERATION_ACTION_UNKNOWN
		entry.Status = paprikav1.PreflightResourceStatus_PREFLIGHT_RESOURCE_STATUS_UNKNOWN
		entry.StatusDetail = preflightUnreadableDetail(resolved)
		entry.AdmissionState = defaultSkippedAdmissionState(resolved, includeAdmission, callerCanWrite)
		entry.AdmissionDetail = preflightUnreadableDetail(resolved)
		return entry
	}

	live, mapping, err := getLiveResource(ctx, resolved.dyn, resolved.mapper, desired.GetKind(), desired.GetName(), resNS)
	if err != nil {
		if apierrors.IsNotFound(err) {
			applyPreflightCreateEntry(ctx, resolved, desired, &mapping, resNS, canAdmit, includeAdmission, callerCanWrite, entry, counts)
			return entry
		}
		entry.Action = paprikav1.PreflightOperationAction_PREFLIGHT_OPERATION_ACTION_UNKNOWN
		entry.Status = paprikav1.PreflightResourceStatus_PREFLIGHT_RESOURCE_STATUS_UNKNOWN
		entry.StatusDetail = fmt.Sprintf("Live read failed on target cluster: %v", err)
		entry.AdmissionState = paprikav1.PreflightCapabilityState_PREFLIGHT_CAPABILITY_STATE_UNREACHABLE
		entry.AdmissionDetail = entry.StatusDetail
		counts.unknown++
		return entry
	}

	if mapping.scope == meta.RESTScopeNameRoot {
		entry.Namespace = ""
	}
	entry.Group = mapping.gvk.Group
	entry.Version = mapping.gvk.Version
	entry.LiveResourceVersion = live.GetResourceVersion()

	applyPreflightLiveComparison(ctx, app, resolved, desired, live, &mapping, canAdmit, includeAdmission, callerCanWrite, entry, counts)
	return entry
}

func applyPreflightCreateEntry(
	ctx context.Context,
	resolved *resolvedPreflightTarget,
	desired *unstructured.Unstructured,
	mapping *resolvedResourceMapping,
	resNS string,
	canAdmit, includeAdmission, callerCanWrite bool,
	entry *paprikav1.PreflightResourceEntry,
	counts *preflightAdmissionCounts,
) {
	if mapping.scope == meta.RESTScopeNameRoot {
		entry.Namespace = ""
	}
	entry.Action = paprikav1.PreflightOperationAction_PREFLIGHT_OPERATION_ACTION_CREATE
	if !canAdmit {
		entry.Status = paprikav1.PreflightResourceStatus_PREFLIGHT_RESOURCE_STATUS_REVIEW
		entry.StatusDetail = "Resource does not exist on target; admission not run."
		entry.AdmissionState = defaultSkippedAdmissionState(resolved, includeAdmission, callerCanWrite)
		entry.AdmissionDetail = admissionSkipDetail(resolved, includeAdmission, callerCanWrite)
		return
	}
	if mapping.gvr.Resource == "" {
		resolvedMap, err := resolveResourceMapping(resolved.mapper, desired.GetKind())
		if err != nil {
			entry.Status = paprikav1.PreflightResourceStatus_PREFLIGHT_RESOURCE_STATUS_REVIEW
			entry.AdmissionState = paprikav1.PreflightCapabilityState_PREFLIGHT_CAPABILITY_STATE_NOT_CHECKED
			entry.AdmissionDetail = err.Error()
			counts.unknown++
			return
		}
		*mapping = resolvedMap
	}
	candidate := desired.DeepCopy()
	if mapping.scope != meta.RESTScopeNameRoot {
		candidate.SetNamespace(resNS)
	}
	if err := dryRunCreateOnTarget(ctx, resolved.dyn, mapping, candidate); err != nil {
		entry.Status = paprikav1.PreflightResourceStatus_PREFLIGHT_RESOURCE_STATUS_BLOCKED
		entry.StatusDetail = "Server-side dryRun=All create rejected."
		entry.AdmissionState = paprikav1.PreflightCapabilityState_PREFLIGHT_CAPABILITY_STATE_FAILED
		entry.AdmissionDetail = err.Error()
		counts.failed++
		return
	}
	entry.Status = paprikav1.PreflightResourceStatus_PREFLIGHT_RESOURCE_STATUS_ADMISSION_PASSED
	entry.StatusDetail = "Server-side dryRun=All create passed on target cluster."
	entry.AdmissionState = paprikav1.PreflightCapabilityState_PREFLIGHT_CAPABILITY_STATE_SUPPORTED
	entry.AdmissionDetail = "dryRun=All Create accepted by target API server."
	counts.passed++
}

func applyPreflightLiveComparison(
	ctx context.Context,
	app *pipelinesv1alpha1.Application,
	resolved *resolvedPreflightTarget,
	desired, live *unstructured.Unstructured,
	mapping *resolvedResourceMapping,
	canAdmit, includeAdmission, callerCanWrite bool,
	entry *paprikav1.PreflightResourceEntry,
	counts *preflightAdmissionCounts,
) {
	summary := engine.ComputeObjectFieldDrift(desired, live, app.Spec.IgnoreDifferences)
	entry.ChangedFieldCount = safeUint32(summary.ChangedFieldCount)
	entry.ActionableFieldCount = safeUint32(summary.ActionableFieldCount)
	entry.IgnoredFieldCount = safeUint32(summary.IgnoredFieldCount)
	entry.LastAppliedBy = summary.LastAppliedBy
	entry.Fields = make([]*paprikav1.FleetDriftFieldEntry, 0, len(summary.Fields))
	for _, f := range summary.Fields {
		entry.Fields = append(entry.Fields, &paprikav1.FleetDriftFieldEntry{
			Path: f.Path, Desired: f.Desired, Live: f.Live, Ignored: f.Ignored, FieldManager: f.FieldManager,
		})
	}

	if summary.ActionableFieldCount == 0 {
		entry.Action = paprikav1.PreflightOperationAction_PREFLIGHT_OPERATION_ACTION_UNCHANGED
		entry.Status = paprikav1.PreflightResourceStatus_PREFLIGHT_RESOURCE_STATUS_UNCHANGED
		entry.StatusDetail = "Desired manifest matches live target resource."
		entry.AdmissionState = paprikav1.PreflightCapabilityState_PREFLIGHT_CAPABILITY_STATE_NOT_CHECKED
		entry.AdmissionDetail = "No actionable spec changes require server-side admission."
		return
	}

	entry.Action = paprikav1.PreflightOperationAction_PREFLIGHT_OPERATION_ACTION_UPDATE
	if !canAdmit {
		entry.Status = paprikav1.PreflightResourceStatus_PREFLIGHT_RESOURCE_STATUS_REVIEW
		entry.StatusDetail = fmt.Sprintf("%d actionable field change(s) planned; admission not run.", summary.ActionableFieldCount)
		entry.AdmissionState = defaultSkippedAdmissionState(resolved, includeAdmission, callerCanWrite)
		entry.AdmissionDetail = admissionSkipDetail(resolved, includeAdmission, callerCanWrite)
		return
	}

	candidate := desired.DeepCopy()
	candidate.SetResourceVersion(live.GetResourceVersion())
	if mapping.scope != meta.RESTScopeNameRoot {
		candidate.SetNamespace(entry.Namespace)
	}
	if err := dryRunUpdateOnTarget(ctx, resolved.dyn, mapping, candidate); err != nil {
		entry.Status = paprikav1.PreflightResourceStatus_PREFLIGHT_RESOURCE_STATUS_BLOCKED
		entry.StatusDetail = "Server-side dryRun=All update rejected."
		entry.AdmissionState = paprikav1.PreflightCapabilityState_PREFLIGHT_CAPABILITY_STATE_FAILED
		entry.AdmissionDetail = err.Error()
		counts.failed++
		return
	}
	entry.Status = paprikav1.PreflightResourceStatus_PREFLIGHT_RESOURCE_STATUS_ADMISSION_PASSED
	entry.StatusDetail = fmt.Sprintf("Server-side dryRun=All update passed (%d field change(s)).", summary.ActionableFieldCount)
	entry.AdmissionState = paprikav1.PreflightCapabilityState_PREFLIGHT_CAPABILITY_STATE_SUPPORTED
	entry.AdmissionDetail = "dryRun=All Update accepted by target API server."
	counts.passed++
}

func evaluatePrunePreflightResources(
	ctx context.Context,
	app *pipelinesv1alpha1.Application,
	resolved *resolvedPreflightTarget,
	desiredKeys map[string]struct{},
	canRead, canAdmit, includeAdmission, callerCanWrite bool,
	owner, onCall string,
	counts *preflightAdmissionCounts,
) []*paprikav1.PreflightResourceEntry {
	var out []*paprikav1.PreflightResourceEntry
	for _, r := range app.Status.Resources {
		resNS := firstNonEmpty(r.Namespace, resolved.targetNamespace)
		if isDesiredResource(desiredKeys, r.Kind, resNS, r.Name) {
			continue
		}
		entry := evaluateSinglePruneCandidate(
			ctx, app, resolved, r, resNS, canRead, canAdmit, includeAdmission, callerCanWrite,
			owner, onCall, counts,
		)
		if entry != nil {
			out = append(out, entry)
		}
	}
	return out
}

func fetchPruneCandidateLive(
	ctx context.Context,
	resolved *resolvedPreflightTarget,
	r pipelinesv1alpha1.ResourceSync,
	resNS string,
	canRead bool,
) (live *unstructured.Unstructured, mapping resolvedResourceMapping, clusterScoped, absent bool) {
	if !canRead {
		if m, err := resolveResourceMapping(resolved.mapper, r.Kind); err == nil {
			return nil, m, m.scope == meta.RESTScopeNameRoot, false
		}
		return nil, resolvedResourceMapping{}, false, false
	}
	fetched, m, err := getLiveResource(ctx, resolved.dyn, resolved.mapper, r.Kind, r.Name, resNS)
	if err != nil {
		return nil, m, m.scope == meta.RESTScopeNameRoot, apierrors.IsNotFound(err)
	}
	return fetched, m, m.scope == meta.RESTScopeNameRoot, false
}

func evaluateSinglePruneCandidate(
	ctx context.Context,
	app *pipelinesv1alpha1.Application,
	resolved *resolvedPreflightTarget,
	r pipelinesv1alpha1.ResourceSync,
	resNS string,
	canRead, canAdmit, includeAdmission, callerCanWrite bool,
	owner, onCall string,
	counts *preflightAdmissionCounts,
) *paprikav1.PreflightResourceEntry {
	live, mapping, clusterScoped, absent := fetchPruneCandidateLive(ctx, resolved, r, resNS, canRead)
	if absent {
		return nil
	}
	if clusterScoped {
		resNS = ""
	}
	protected, reason := engine.EvaluatePruneProtection(
		live, r.Kind, clusterScoped, app.Spec.SyncOptions, resolved.effectivePolicies,
	)

	entry := &paprikav1.PreflightResourceEntry{
		Group:                 mapping.gvk.Group,
		Version:               mapping.gvk.Version,
		Kind:                  r.Kind,
		Name:                  r.Name,
		Namespace:             resNS,
		PruneProtected:        protected,
		PruneProtectionReason: reason,
		Owner:                 owner,
		OnCall:                onCall,
	}
	if live != nil {
		entry.LiveResourceVersion = live.GetResourceVersion()
		mgr, _ := engine.ExtractLatestFieldManager(live.GetManagedFields())
		entry.LastAppliedBy = mgr
	}
	if protected {
		entry.Action = paprikav1.PreflightOperationAction_PREFLIGHT_OPERATION_ACTION_PRUNE_PROTECTED
		entry.Status = paprikav1.PreflightResourceStatus_PREFLIGHT_RESOURCE_STATUS_REVIEW
		entry.StatusDetail = reason
		entry.AdmissionState = paprikav1.PreflightCapabilityState_PREFLIGHT_CAPABILITY_STATE_NOT_CHECKED
		entry.AdmissionDetail = "Protected resource will not be deleted."
		return entry
	}

	applyProposedPruneAdmission(ctx, resolved, &mapping, live, resNS, r.Name, canAdmit, includeAdmission, callerCanWrite, entry, counts)
	return entry
}

func applyProposedPruneAdmission(
	ctx context.Context,
	resolved *resolvedPreflightTarget,
	mapping *resolvedResourceMapping,
	live *unstructured.Unstructured,
	resNS, name string,
	canAdmit, includeAdmission, callerCanWrite bool,
	entry *paprikav1.PreflightResourceEntry,
	counts *preflightAdmissionCounts,
) {
	entry.Action = paprikav1.PreflightOperationAction_PREFLIGHT_OPERATION_ACTION_PROPOSED_PRUNE
	if !canAdmit || live == nil {
		entry.Status = paprikav1.PreflightResourceStatus_PREFLIGHT_RESOURCE_STATUS_REVIEW
		entry.StatusDetail = "Stale resource proposed for deletion; verify impact before rollout."
		entry.AdmissionState = defaultSkippedAdmissionState(resolved, includeAdmission, callerCanWrite)
		entry.AdmissionDetail = admissionSkipDetail(resolved, includeAdmission, callerCanWrite)
		return
	}
	if err := dryRunDeleteOnTarget(ctx, resolved.dyn, mapping, resNS, name); err != nil {
		entry.Status = paprikav1.PreflightResourceStatus_PREFLIGHT_RESOURCE_STATUS_BLOCKED
		entry.StatusDetail = "Server-side dryRun=All delete rejected."
		entry.AdmissionState = paprikav1.PreflightCapabilityState_PREFLIGHT_CAPABILITY_STATE_FAILED
		entry.AdmissionDetail = err.Error()
		counts.failed++
		return
	}
	entry.Status = paprikav1.PreflightResourceStatus_PREFLIGHT_RESOURCE_STATUS_REVIEW
	entry.StatusDetail = "Server-side dryRun=All delete passed; proposed prune requires operator review."
	entry.AdmissionState = paprikav1.PreflightCapabilityState_PREFLIGHT_CAPABILITY_STATE_SUPPORTED
	entry.AdmissionDetail = "dryRun=All Delete accepted by target API server."
	counts.passed++
}

func dryRunCreateOnTarget(ctx context.Context, dyn dynamic.Interface, mapping *resolvedResourceMapping, obj *unstructured.Unstructured) error {
	opts := metav1.CreateOptions{DryRun: []string{metav1.DryRunAll}}
	ri := dyn.Resource(mapping.gvr)
	if mapping.scope == meta.RESTScopeNameRoot {
		if _, err := ri.Create(ctx, obj, opts); err != nil {
			return fmt.Errorf("dry-run create %s/%s: %w", obj.GetKind(), obj.GetName(), err)
		}
		return nil
	}
	if _, err := ri.Namespace(obj.GetNamespace()).Create(ctx, obj, opts); err != nil {
		return fmt.Errorf("dry-run create %s/%s/%s: %w", obj.GetKind(), obj.GetNamespace(), obj.GetName(), err)
	}
	return nil
}

func dryRunUpdateOnTarget(ctx context.Context, dyn dynamic.Interface, mapping *resolvedResourceMapping, obj *unstructured.Unstructured) error {
	opts := metav1.UpdateOptions{DryRun: []string{metav1.DryRunAll}}
	ri := dyn.Resource(mapping.gvr)
	if mapping.scope == meta.RESTScopeNameRoot {
		if _, err := ri.Update(ctx, obj, opts); err != nil {
			return fmt.Errorf("dry-run update %s/%s: %w", obj.GetKind(), obj.GetName(), err)
		}
		return nil
	}
	if _, err := ri.Namespace(obj.GetNamespace()).Update(ctx, obj, opts); err != nil {
		return fmt.Errorf("dry-run update %s/%s/%s: %w", obj.GetKind(), obj.GetNamespace(), obj.GetName(), err)
	}
	return nil
}

func dryRunDeleteOnTarget(ctx context.Context, dyn dynamic.Interface, mapping *resolvedResourceMapping, ns, name string) error {
	opts := metav1.DeleteOptions{DryRun: []string{metav1.DryRunAll}}
	ri := dyn.Resource(mapping.gvr)
	if mapping.scope == meta.RESTScopeNameRoot {
		if err := ri.Delete(ctx, name, opts); err != nil {
			return fmt.Errorf("dry-run delete %s: %w", name, err)
		}
		return nil
	}
	if err := ri.Namespace(ns).Delete(ctx, name, opts); err != nil {
		return fmt.Errorf("dry-run delete %s/%s: %w", ns, name, err)
	}
	return nil
}

func (s *PaprikaServer) computePreflightCapabilities(
	ctx context.Context,
	app *pipelinesv1alpha1.Application,
	resolved *resolvedPreflightTarget,
	declaredHooks []engine.PreflightHookSummary,
	includeAdmission, callerCanWrite bool,
	counts preflightAdmissionCounts,
) engine.PreflightCapabilities {
	hookNames := make([]string, 0, len(declaredHooks))
	for _, h := range declaredHooks {
		hookNames = append(hookNames, fmt.Sprintf("%s %s/%s", h.Phase, h.Kind, h.Name))
	}
	return engine.EvaluateTargetCapabilities(&engine.TargetCapabilityInputs{
		ClusterMode:            resolved.clusterMode,
		ClusterUnreachable:     resolved.clusterUnreachable,
		ClusterUnavailableWhy:  resolved.unavailableWhy,
		LiveReadClientPresent:  resolved.dyn != nil,
		IncludeAdmission:       includeAdmission,
		CallerCanWrite:         callerCanWrite,
		HasVerificationChecks:  preflightHasVerification(app, resolved),
		HasRollout:             s.preflightHasRollout(ctx, app, resolved),
		RequiredHookNames:      hookNames,
		AdmissionChecksPassed:  counts.passed,
		AdmissionChecksFailed:  counts.failed,
		AdmissionChecksUnknown: counts.unknown,
		ManagementPolicies:     resolved.effectivePolicies,
	})
}

func preflightHasVerification(app *pipelinesv1alpha1.Application, resolved *resolvedPreflightTarget) bool {
	if len(app.Spec.HealthChecks) > 0 {
		return true
	}
	if resolved.stage != nil && (len(resolved.stage.Spec.Gates) > 0 || resolved.stage.Spec.Canary != nil) {
		return true
	}
	if resolved.inlineStage != nil && (len(resolved.inlineStage.Gates) > 0 || resolved.inlineStage.Canary != nil) {
		return true
	}
	return false
}

func (s *PaprikaServer) preflightHasRollout(ctx context.Context, app *pipelinesv1alpha1.Application, resolved *resolvedPreflightTarget) bool {
	if resolved.stage != nil && resolved.stage.Spec.RolloutStrategy != nil {
		return true
	}
	if resolved.inlineStage != nil && resolved.inlineStage.RolloutStrategy != nil {
		return true
	}
	var list rolloutsv1alpha1.RolloutList
	if err := s.client.List(ctx, &list,
		client.InNamespace(app.Namespace),
		client.MatchingLabels{engine.ApplicationNameLabelKey: app.Name},
	); err == nil && len(list.Items) > 0 {
		return true
	}
	return false
}

func assemblePreflightResponse(
	app *pipelinesv1alpha1.Application,
	release *pipelinesv1alpha1.Release,
	resolved *resolvedPreflightTarget,
	candidateVersion string,
	binding engine.PreflightPlanBinding,
	observedAt time.Time,
	caps *engine.PreflightCapabilities,
	entries []*paprikav1.PreflightResourceEntry,
	declaredHooks []engine.PreflightHookSummary,
	localFindings []*paprikav1.PreflightPolicyFinding,
	admCounts preflightAdmissionCounts,
	enforcedPolicyFails int,
	blockers []string,
) *paprikav1.GetDeploymentPreflightResponse {
	clusterNS, clusterName, clusterLabel := resolveClusterIdentityFields(resolved.target, resolved.targetErr)
	if resolved.clusterRef.Name != "" && clusterName == "unknown" {
		clusterNS = firstNonEmpty(resolved.clusterRef.Namespace, app.Namespace)
		clusterName = resolved.clusterRef.Name
		clusterLabel = resolved.clusterRef.Name
	}

	policyStrings := make([]string, 0, len(resolved.effectivePolicies))
	for _, p := range resolved.effectivePolicies {
		policyStrings = append(policyStrings, string(p))
	}

	hookEntries := make([]*paprikav1.PreflightHookEntry, 0, len(declaredHooks))
	for _, h := range declaredHooks {
		hookEntries = append(hookEntries, &paprikav1.PreflightHookEntry{
			Kind:             h.Kind,
			Name:             h.Name,
			Namespace:        h.Namespace,
			Phase:            h.Phase,
			DeletePolicy:     firstNonEmpty(h.DeletePolicy, "BeforeHookCreation"),
			CapabilityState:  toProtoCapabilityState(caps.Hooks.State),
			CapabilityDetail: caps.Hooks.Detail,
		})
	}

	releaseName := ""
	if release != nil {
		releaseName = release.Name
	}
	respState := paprikav1.DataState_DATA_STATE_OK
	unavailableReason := ""
	if resolved.clusterUnreachable {
		unavailableReason = resolved.unavailableWhy
	}

	return &paprikav1.GetDeploymentPreflightResponse{
		State:                  respState,
		UnavailableReason:      unavailableReason,
		Application:            &paprikav1.FleetObjectKey{Namespace: app.Namespace, Name: app.Name},
		CandidateVersion:       candidateVersion,
		ReleaseName:            releaseName,
		PlanId:                 binding.PlanID,
		ContentHash:            binding.ContentHash,
		ConfigHash:             binding.ConfigHash,
		ObservedAtUnixMs:       observedAt.UnixMilli(),
		ExpiresAtUnixMs:        observedAt.Add(engine.DefaultPreflightPlanTTL).UnixMilli(),
		Target:                 &paprikav1.PreflightTargetIdentity{ClusterNamespace: clusterNS, ClusterName: clusterName, ClusterLabel: clusterLabel, StageName: resolved.stageName, TargetNamespace: resolved.targetNamespace, ClusterMode: string(resolved.clusterMode), ManagementPolicies: policyStrings},
		ApplyCapability:        toProtoCapability(caps.Apply),
		ReadCapability:         toProtoCapability(caps.Read),
		VerificationCapability: toProtoCapability(caps.Verification),
		HooksCapability:        toProtoCapability(caps.Hooks),
		RolloutCapability:      toProtoCapability(caps.Rollout),
		AdmissionCapability:    toProtoCapability(caps.Admission),
		Resources:              entries,
		Hooks:                  hookEntries,
		LocalPolicyFindings:    localFindings,
		AdmissionPassedCount:   safeUint32(admCounts.passed),
		AdmissionFailedCount:   safeUint32(admCounts.failed),
		AdmissionUnknownCount:  safeUint32(admCounts.unknown),
		LocalPolicyFailedCount: safeUint32(enforcedPolicyFails),
		Blockers:               blockers,
		PointInTimeNotice:      engine.DeploymentPreflightPointInTimeNotice,
		RevalidationNotice:     engine.DeploymentPreflightRevalidationNotice,
		NoChangesApplied:       true,
	}
}

func resolvePreflightCandidateVersion(app *pipelinesv1alpha1.Application, release *pipelinesv1alpha1.Release) string {
	if release != nil {
		if v := firstNonEmpty(
			release.Annotations[rollbackSourceRevisionAnnotation],
			release.Spec.Parameters["version"],
			release.Name,
		); v != "" {
			return v
		}
	}
	return firstNonEmpty(
		app.Status.AppliedRevision,
		app.Status.SourceRevision,
		app.Status.Revision,
		app.Spec.Source.Revision,
		"head",
	)
}

func toProtoCapability(c engine.PreflightCapabilityEntry) *paprikav1.PreflightCapability {
	return &paprikav1.PreflightCapability{
		Operation: c.Operation,
		State:     toProtoCapabilityState(c.State),
		Detail:    c.Detail,
	}
}

func toProtoCapabilityState(s engine.PreflightCapabilityState) paprikav1.PreflightCapabilityState {
	switch s {
	case engine.CapabilitySupported:
		return paprikav1.PreflightCapabilityState_PREFLIGHT_CAPABILITY_STATE_SUPPORTED
	case engine.CapabilityUnsupported:
		return paprikav1.PreflightCapabilityState_PREFLIGHT_CAPABILITY_STATE_UNSUPPORTED
	case engine.CapabilityUnreachable:
		return paprikav1.PreflightCapabilityState_PREFLIGHT_CAPABILITY_STATE_UNREACHABLE
	case engine.CapabilityNotChecked:
		return paprikav1.PreflightCapabilityState_PREFLIGHT_CAPABILITY_STATE_NOT_CHECKED
	case engine.CapabilityFailed:
		return paprikav1.PreflightCapabilityState_PREFLIGHT_CAPABILITY_STATE_FAILED
	default:
		return paprikav1.PreflightCapabilityState_PREFLIGHT_CAPABILITY_STATE_UNSPECIFIED
	}
}

func defaultSkippedAdmissionState(resolved *resolvedPreflightTarget, includeAdmission, callerCanWrite bool) paprikav1.PreflightCapabilityState {
	if resolved.clusterMode == clustersv1alpha1.ClusterModeAgent {
		return paprikav1.PreflightCapabilityState_PREFLIGHT_CAPABILITY_STATE_UNSUPPORTED
	}
	if resolved.clusterUnreachable {
		return paprikav1.PreflightCapabilityState_PREFLIGHT_CAPABILITY_STATE_UNREACHABLE
	}
	if !includeAdmission || !callerCanWrite {
		return paprikav1.PreflightCapabilityState_PREFLIGHT_CAPABILITY_STATE_NOT_CHECKED
	}
	return paprikav1.PreflightCapabilityState_PREFLIGHT_CAPABILITY_STATE_UNREACHABLE
}

func admissionSkipDetail(resolved *resolvedPreflightTarget, includeAdmission, callerCanWrite bool) string {
	if resolved.clusterMode == clustersv1alpha1.ClusterModeAgent {
		return "Satellite agent cluster does not expose a direct API for server-side dryRun=All admission."
	}
	if !includeAdmission {
		return "Server-side dryRun=All admission checks were disabled by request."
	}
	if !callerCanWrite {
		return "Write authorization is required to run server-side dryRun=All admission checks."
	}
	return preflightUnreadableDetail(resolved)
}

func preflightUnreadableDetail(resolved *resolvedPreflightTarget) string {
	if resolved.clusterMode == clustersv1alpha1.ClusterModeAgent {
		return "Satellite agent cluster does not support live resource reads from the control plane."
	}
	if !pipelinesv1alpha1.Allows(resolved.effectivePolicies, pipelinesv1alpha1.ManagementPolicyObserve) {
		return "Effective cluster and stage managementPolicies exclude Observe."
	}
	return firstNonEmpty(resolved.unavailableWhy, "Target cluster live read client is unavailable.")
}

func preflightScopedKey(kind, ns, name string) string {
	return kind + "/" + ns + "/" + name
}

func isDesiredResource(desiredKeys map[string]struct{}, kind, ns, name string) bool {
	if _, ok := desiredKeys[preflightScopedKey(kind, ns, name)]; ok {
		return true
	}
	_, ok := desiredKeys[kind+"/"+name]
	return ok
}

func comparePreflightResourceEntries(a, b *paprikav1.PreflightResourceEntry) int {
	ra, rb := preflightActionRank(a.Action), preflightActionRank(b.Action)
	if ra != rb {
		return ra - rb
	}
	if c := strings.Compare(a.Kind, b.Kind); c != 0 {
		return c
	}
	return strings.Compare(a.Name, b.Name)
}

func preflightActionRank(action paprikav1.PreflightOperationAction) int {
	switch action {
	case paprikav1.PreflightOperationAction_PREFLIGHT_OPERATION_ACTION_PROPOSED_PRUNE:
		return 0
	case paprikav1.PreflightOperationAction_PREFLIGHT_OPERATION_ACTION_UPDATE:
		return 1
	case paprikav1.PreflightOperationAction_PREFLIGHT_OPERATION_ACTION_CREATE:
		return 2
	case paprikav1.PreflightOperationAction_PREFLIGHT_OPERATION_ACTION_PRUNE_PROTECTED:
		return 3
	case paprikav1.PreflightOperationAction_PREFLIGHT_OPERATION_ACTION_HOOK:
		return 4
	case paprikav1.PreflightOperationAction_PREFLIGHT_OPERATION_ACTION_UNKNOWN:
		return 5
	case paprikav1.PreflightOperationAction_PREFLIGHT_OPERATION_ACTION_UNCHANGED:
		return 6
	case paprikav1.PreflightOperationAction_PREFLIGHT_OPERATION_ACTION_UNSPECIFIED:
		return 7
	default:
		return 8
	}
}

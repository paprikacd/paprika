package apiserver

import (
	"context"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"connectrpc.com/connect"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/client-go/dynamic"
	"sigs.k8s.io/controller-runtime/pkg/client"
	k8syaml "sigs.k8s.io/yaml"

	clustersv1alpha1 "github.com/benebsworth/paprika/api/clusters/v1alpha1"
	pipelinesv1alpha1 "github.com/benebsworth/paprika/api/pipelines/v1alpha1"
	"github.com/benebsworth/paprika/internal/api/auth"
	paprikav1 "github.com/benebsworth/paprika/internal/api/paprika/v1"
	"github.com/benebsworth/paprika/internal/engine"
)

const (
	driftDetailProviderName    = "paprika-diff"
	driftDetailStalenessBudget = 60 * time.Second
	driftCollectionTimeout     = 10 * time.Second
	maxDriftResourcesPerApp    = 200
	maxFleetDriftAppsScanned   = 50
	defaultFleetDriftPageSize  = 100
	maxFleetDriftPageSize      = 200
	maxFleetRecurrenceGroups   = 20

	driftRecurrenceHonestyNotice = "Cross-fleet recurrence groups identical differences observed in the current snapshot. Temporal drift history is shown only when retained observations exist."
	driftTargetUnavailableReason = "target cluster is unreachable or satellite-only; live drift detail cannot be read from the control plane"
	driftLiveReadFailedReason    = "live resource could not be read from the target cluster"
	driftDesiredMissingReason    = "desired manifest snapshot is unavailable for field-level comparison"
)

func (s *PaprikaServer) driftDetailConfigured() bool {
	return s.client != nil && (s.dynamicClient != nil || s.kubeClients != nil)
}

func (s *PaprikaServer) driftDetailDataSourceStatus(unavailableReason string) *paprikav1.DataSourceStatus {
	if !s.driftDetailConfigured() {
		return &paprikav1.DataSourceStatus{
			DataClass:         paprikav1.DataClass_DATA_CLASS_DRIFT_DETAIL,
			State:             paprikav1.DataState_DATA_STATE_NOT_CONFIGURED,
			UnavailableReason: unavailableReason,
		}
	}
	return &paprikav1.DataSourceStatus{
		DataClass:         paprikav1.DataClass_DATA_CLASS_DRIFT_DETAIL,
		State:             paprikav1.DataState_DATA_STATE_OK,
		Provider:          driftDetailProviderName,
		ObservedAtUnixMs:  s.now().UnixMilli(),
		StalenessBudgetMs: driftDetailStalenessBudget.Milliseconds(),
	}
}

func (s *PaprikaServer) listDriftDetails(
	ctx context.Context,
	req *connect.Request[paprikav1.ListDriftDetailsRequest],
) (*connect.Response[paprikav1.ListDriftDetailsResponse], error) {
	if req == nil || req.Msg == nil {
		return nil, fleetInvalidArgument("request is required")
	}
	if req.Msg.PageSize > maxFleetPageSize {
		return nil, fleetInvalidArgument("page_size must not exceed %d", maxFleetPageSize)
	}
	if !s.driftDetailConfigured() {
		return s.listDriftDetailsNotConfigured(ctx, req.Msg)
	}
	return s.listDriftDetailsLive(ctx, req.Msg)
}

func (s *PaprikaServer) listDriftDetailsNotConfigured(
	ctx context.Context,
	msg *paprikav1.ListDriftDetailsRequest,
) (*connect.Response[paprikav1.ListDriftDetailsResponse], error) {
	if err := s.beginObjectScopedStub(ctx, msg.Namespace, msg.Application, "application"); err != nil {
		return nil, err
	}
	return connect.NewResponse(&paprikav1.ListDriftDetailsResponse{
		State:     paprikav1.DataState_DATA_STATE_NOT_CONFIGURED,
		Resources: []*paprikav1.ResourceDriftDetail{},
	}), nil
}

func (s *PaprikaServer) listDriftDetailsLive(
	ctx context.Context,
	msg *paprikav1.ListDriftDetailsRequest,
) (*connect.Response[paprikav1.ListDriftDetailsResponse], error) {
	if err := validateDriftObjectRequest(msg.Namespace, msg.Application); err != nil {
		return nil, err
	}
	offset, err := parseDriftOffsetCursor(msg.Cursor)
	if err != nil {
		return nil, err
	}
	app, err := s.fetchAndAuthorizePromotionApp(ctx, msg.Namespace, msg.Application, auth.ActionRead)
	if err != nil {
		return nil, err
	}

	readCtx, cancel := context.WithTimeout(ctx, driftCollectionTimeout)
	defer cancel()

	evaluatedAt := s.now().UTC()
	collected := s.collectApplicationDrift(readCtx, app, msg.IncludeFields, evaluatedAt)

	pageSize := int(msg.PageSize)
	if pageSize <= 0 {
		pageSize = maxFleetPageSize
	}
	page, nextCursor := sliceDriftPage(collected.details, offset, pageSize)

	return connect.NewResponse(&paprikav1.ListDriftDetailsResponse{
		State:             collected.state,
		Resources:         page,
		DriftedCount:      collected.driftedCount,
		MissingCount:      collected.missingCount,
		PrunedCount:       collected.prunedCount,
		NextCursor:        nextCursor,
		EvaluatedAtUnixMs: evaluatedAt.UnixMilli(),
		IgnoreRules:       ignoreDiffRulesToProto(app.Spec.IgnoreDifferences),
	}), nil
}

// GetFleetDriftReview collects bounded, authorized fleet-wide drift details,
// cluster alignment/reachability states, existing ignore-rule context, and
// current-snapshot recurring differences without performing any mutations.
func (s *PaprikaServer) GetFleetDriftReview(
	ctx context.Context,
	req *connect.Request[paprikav1.GetFleetDriftReviewRequest],
) (*connect.Response[paprikav1.GetFleetDriftReviewResponse], error) {
	if req == nil || req.Msg == nil {
		return nil, fleetInvalidArgument("request is required")
	}
	if req.Msg.PageSize > maxFleetDriftPageSize {
		return nil, fleetInvalidArgument("page_size must not exceed %d", maxFleetDriftPageSize)
	}
	if !s.driftDetailConfigured() {
		return connect.NewResponse(&paprikav1.GetFleetDriftReviewResponse{
			State:             paprikav1.DataState_DATA_STATE_NOT_CONFIGURED,
			UnavailableReason: driftDetailUnavailableReason,
			RecurrenceNotice:  driftRecurrenceHonestyNotice,
		}), nil
	}

	indexGen, err := s.optionalFleetGeneration(ctx, req.Msg.Namespace)
	if err != nil {
		return nil, err
	}

	apps, err := s.listAuthorizedApplicationsForDrift(ctx, req.Msg)
	if err != nil {
		return nil, err
	}

	readCtx, cancel := context.WithTimeout(ctx, driftCollectionTimeout)
	defer cancel()

	evaluatedAt := s.now().UTC()
	resp := s.buildFleetDriftReviewResponse(readCtx, req.Msg, apps, evaluatedAt, indexGen)
	return connect.NewResponse(resp), nil
}

func (s *PaprikaServer) optionalFleetGeneration(ctx context.Context, namespace string) (uint64, error) {
	if s.fleetIndex == nil {
		return 0, nil
	}
	var nsPtr *string
	if strings.TrimSpace(namespace) != "" {
		ns := strings.TrimSpace(namespace)
		nsPtr = &ns
	}
	return s.authorizeOptionalNamespaceScope(ctx, nsPtr)
}

func (s *PaprikaServer) listAuthorizedApplicationsForDrift(
	ctx context.Context,
	req *paprikav1.GetFleetDriftReviewRequest,
) ([]pipelinesv1alpha1.Application, error) {
	var listOpts []client.ListOption
	if ns := strings.TrimSpace(req.Namespace); ns != "" {
		listOpts = append(listOpts, client.InNamespace(ns))
	}
	var appList pipelinesv1alpha1.ApplicationList
	if err := s.client.List(ctx, &appList, listOpts...); err != nil {
		return nil, fmt.Errorf("listing applications for drift review: %w", err)
	}
	authorized := make([]pipelinesv1alpha1.Application, 0, len(appList.Items))
	projectFilter := strings.ToLower(strings.TrimSpace(req.Project))
	for i := range appList.Items {
		app := appList.Items[i]
		if err := s.authorizeApplication(ctx, auth.ActionRead, &app); err != nil {
			continue
		}
		if projectFilter != "" && !matchesProjectFilter(&app, projectFilter) {
			continue
		}
		authorized = append(authorized, app)
	}
	slices.SortFunc(authorized, func(a, b pipelinesv1alpha1.Application) int {
		if c := strings.Compare(a.Namespace, b.Namespace); c != 0 {
			return c
		}
		return strings.Compare(a.Name, b.Name)
	})
	return authorized, nil
}

func matchesProjectFilter(app *pipelinesv1alpha1.Application, filter string) bool {
	proj := strings.ToLower(app.Spec.Project)
	if proj == "" {
		proj = "default"
	}
	qualified := strings.ToLower(app.Namespace) + "/" + proj
	return proj == filter || qualified == filter
}

func (s *PaprikaServer) buildFleetDriftReviewResponse(
	ctx context.Context,
	req *paprikav1.GetFleetDriftReviewRequest,
	apps []pipelinesv1alpha1.Application,
	evaluatedAt time.Time,
	indexGen uint64,
) *paprikav1.GetFleetDriftReviewResponse {
	clusterAcc := s.seedRegisteredClusters(ctx, req)
	pageSize := int(req.PageSize)
	if pageSize <= 0 {
		pageSize = defaultFleetDriftPageSize
	}

	truncated := false
	scanApps := apps
	if len(scanApps) > maxFleetDriftAppsScanned {
		scanApps = scanApps[:maxFleetDriftAppsScanned]
		truncated = true
	}

	clusterFilter := strings.ToLower(strings.TrimSpace(req.Cluster))
	searchFilter := strings.ToLower(strings.TrimSpace(req.Search))

	var allEntries []*paprikav1.FleetDriftResourceEntry
	var scanned uint32

	for i := range scanApps {
		app := &scanApps[i]
		collected := s.collectApplicationDrift(ctx, app, req.IncludeFields, evaluatedAt)
		if clusterFilter != "" && !matchesClusterFilter(collected.clusterNS, collected.clusterName, collected.clusterLabel, clusterFilter) {
			continue
		}
		scanned++
		recordClusterApplicationOutcome(clusterAcc, collected, evaluatedAt)
		for _, entry := range collected.fleetEntries {
			if searchFilter != "" && !matchesFleetDriftSearch(entry, searchFilter) {
				continue
			}
			allEntries = append(allEntries, entry)
		}
	}

	slices.SortFunc(allEntries, compareFleetDriftEntries)
	recurrence := aggregateFleetDriftRecurrence(allEntries)
	if len(allEntries) > pageSize {
		allEntries = allEntries[:pageSize]
		truncated = true
	}

	cells, aligned, drifted, unreachable := finalizeClusterCells(clusterAcc)
	return &paprikav1.GetFleetDriftReviewResponse{
		State:                    paprikav1.DataState_DATA_STATE_OK,
		EvaluatedAtUnixMs:        evaluatedAt.UnixMilli(),
		IndexGeneration:          indexGen,
		TotalClusters:            safeUint32(len(cells)),
		AlignedClusters:          aligned,
		DriftedClusters:          drifted,
		UnreachableClusters:      unreachable,
		Clusters:                 cells,
		Resources:                allEntries,
		RecurringDifferences:     recurrence,
		TotalApplicationsScanned: scanned,
		Truncated:                truncated,
		RecurrenceNotice:         driftRecurrenceHonestyNotice,
	}
}

type clusterCellAccumulator struct {
	cell              *paprikav1.FleetDriftClusterCell
	explicitUnhealthy bool
}

func (s *PaprikaServer) seedRegisteredClusters(
	ctx context.Context,
	req *paprikav1.GetFleetDriftReviewRequest,
) map[string]*clusterCellAccumulator {
	acc := make(map[string]*clusterCellAccumulator)
	var listOpts []client.ListOption
	if ns := strings.TrimSpace(req.Namespace); ns != "" {
		listOpts = append(listOpts, client.InNamespace(ns))
	}
	var clusterList clustersv1alpha1.ClusterList
	if err := s.client.List(ctx, &clusterList, listOpts...); err != nil {
		return acc
	}
	clusterFilter := strings.ToLower(strings.TrimSpace(req.Cluster))
	for i := range clusterList.Items {
		c := &clusterList.Items[i]
		label := c.Name
		if clusterFilter != "" && !matchesClusterFilter(c.Namespace, c.Name, label, clusterFilter) {
			continue
		}
		key := clusterAccumulatorKey(c.Namespace, c.Name)
		unhealthy, reason := clusterReachabilityState(c)
		observedMs := int64(0)
		if c.Status.LastHealthCheckTime != nil && !c.Status.LastHealthCheckTime.IsZero() {
			observedMs = c.Status.LastHealthCheckTime.UnixMilli()
		}
		acc[key] = &clusterCellAccumulator{
			explicitUnhealthy: unhealthy,
			cell: &paprikav1.FleetDriftClusterCell{
				ClusterNamespace: c.Namespace,
				ClusterName:      c.Name,
				ClusterLabel:     label,
				StatusReason:     reason,
				ObservedAtUnixMs: observedMs,
			},
		}
	}
	return acc
}

func clusterReachabilityState(c *clustersv1alpha1.Cluster) (unhealthy bool, reason string) {
	if c.Spec.Mode == clustersv1alpha1.ClusterModeAgent {
		if c.Status.Phase != clustersv1alpha1.ClusterPhaseHealthy {
			return true, "Satellite cluster is not healthy; live drift state unknown"
		}
		return true, "Satellite-only cluster; control plane cannot read live manifests directly"
	}
	switch c.Status.Phase {
	case clustersv1alpha1.ClusterPhaseHealthy:
		return false, ""
	case clustersv1alpha1.ClusterPhaseUnhealthy:
		return true, "Cluster API unreachable or unhealthy"
	case clustersv1alpha1.ClusterPhaseDisabled:
		return true, "Cluster is disabled"
	case clustersv1alpha1.ClusterPhasePending:
		return true, "Cluster health check is pending"
	default:
		return true, "Cluster health is unknown"
	}
}

func recordClusterApplicationOutcome(
	acc map[string]*clusterCellAccumulator,
	collected *appDriftCollection,
	evaluatedAt time.Time,
) {
	key := clusterAccumulatorKey(collected.clusterNS, collected.clusterName)
	item, exists := acc[key]
	if !exists {
		item = &clusterCellAccumulator{
			cell: &paprikav1.FleetDriftClusterCell{
				ClusterNamespace: collected.clusterNS,
				ClusterName:      collected.clusterName,
				ClusterLabel:     firstNonEmpty(collected.clusterLabel, collected.clusterName, "in-cluster"),
				ObservedAtUnixMs: evaluatedAt.UnixMilli(),
			},
		}
		acc[key] = item
	}
	if item.cell.ObservedAtUnixMs == 0 {
		item.cell.ObservedAtUnixMs = evaluatedAt.UnixMilli()
	}
	item.cell.TotalApplications++
	if collected.unreachable {
		item.cell.UnreachableApplications++
		if item.cell.StatusReason == "" {
			item.cell.StatusReason = firstNonEmpty(collected.unavailableReason, driftTargetUnavailableReason)
		}
	}
	if collected.driftedCount > 0 || collected.missingCount > 0 || collected.prunedCount > 0 {
		item.cell.DriftedApplications++
	}
}

func finalizeClusterCells(acc map[string]*clusterCellAccumulator) (
	cells []*paprikav1.FleetDriftClusterCell,
	aligned, drifted, unreachable uint32,
) {
	cells = make([]*paprikav1.FleetDriftClusterCell, 0, len(acc))
	for _, item := range acc {
		c := item.cell
		switch {
		case item.explicitUnhealthy || c.UnreachableApplications > 0:
			c.Status = paprikav1.FleetDriftClusterStatus_FLEET_DRIFT_CLUSTER_STATUS_UNREACHABLE
			unreachable++
		case c.DriftedApplications > 0:
			c.Status = paprikav1.FleetDriftClusterStatus_FLEET_DRIFT_CLUSTER_STATUS_DRIFTED
			drifted++
		default:
			c.Status = paprikav1.FleetDriftClusterStatus_FLEET_DRIFT_CLUSTER_STATUS_ALIGNED
			aligned++
		}
		cells = append(cells, c)
	}
	slices.SortFunc(cells, func(a, b *paprikav1.FleetDriftClusterCell) int {
		if c := strings.Compare(a.ClusterLabel, b.ClusterLabel); c != 0 {
			return c
		}
		return strings.Compare(a.ClusterNamespace, b.ClusterNamespace)
	})
	return cells, aligned, drifted, unreachable
}

type appDriftCollection struct {
	state             paprikav1.DataState
	unavailableReason string
	unreachable       bool
	clusterNS         string
	clusterName       string
	clusterLabel      string
	driftedCount      uint32
	missingCount      uint32
	prunedCount       uint32
	details           []*paprikav1.ResourceDriftDetail
	fleetEntries      []*paprikav1.FleetDriftResourceEntry
}

func (s *PaprikaServer) collectApplicationDrift(
	ctx context.Context,
	app *pipelinesv1alpha1.Application,
	includeFields bool,
	evaluatedAt time.Time,
) *appDriftCollection {
	res := &appDriftCollection{
		state: paprikav1.DataState_DATA_STATE_OK,
	}
	target, targetErr := s.applicationTargetCluster(ctx, app)
	res.clusterNS, res.clusterName, res.clusterLabel = resolveClusterIdentityFields(target, targetErr)
	dyn := s.targetDynamicClientOrNil(ctx, target, targetErr)
	mapper := targetMapper(s, target)

	if targetErr != nil || target.agent || dyn == nil {
		res.unreachable = true
		res.state = paprikav1.DataState_DATA_STATE_NOT_AVAILABLE
		res.unavailableReason = driftTargetUnavailableReason
		s.appendUnreachableAppEntries(res, app, evaluatedAt)
		return res
	}

	desiredDocs := s.loadDesiredManifestIndex(ctx, app)
	targets := selectDriftTargetResources(app, desiredDocs)
	owner, ownerLabel, onCall := extractAppOperationsOwner(app)
	desiredRevision := firstNonEmpty(app.Status.AppliedRevision, app.Status.SourceRevision, app.Status.Revision)

	for _, r := range targets {
		detail, fleetEntry, outcome := s.evaluateSingleResourceDrift(
			ctx, app, dyn, mapper, desiredDocs, r, includeFields, evaluatedAt,
			res.clusterNS, res.clusterName, res.clusterLabel, desiredRevision, owner, ownerLabel, onCall,
		)
		res.details = append(res.details, detail)
		res.fleetEntries = append(res.fleetEntries, fleetEntry)
		res.driftedCount += outcome.drifted
		res.missingCount += outcome.missing
		res.prunedCount += outcome.pruned
		if outcome.unreachable {
			res.unreachable = true
		}
	}
	return res
}

type singleDriftOutcome struct {
	drifted     uint32
	missing     uint32
	pruned      uint32
	unreachable bool
}

func (s *PaprikaServer) evaluateSingleResourceDrift(
	ctx context.Context,
	app *pipelinesv1alpha1.Application,
	dyn dynamic.Interface,
	mapper meta.RESTMapper,
	desiredDocs *desiredManifestIndex,
	r pipelinesv1alpha1.ResourceSync,
	includeFields bool,
	evaluatedAt time.Time,
	clusterNS, clusterName, clusterLabel, desiredRevision, owner, ownerLabel, onCall string,
) (*paprikav1.ResourceDriftDetail, *paprikav1.FleetDriftResourceEntry, singleDriftOutcome) {
	resourceNS := r.Namespace
	if resourceNS == "" {
		resourceNS = app.Namespace
	}
	desiredObj := desiredDocs.lookup(r.Kind, resourceNS, r.Name)
	group, version := resolveInitialGroupVersion(mapper, desiredObj, r.Kind)

	detail := &paprikav1.ResourceDriftDetail{
		Group:     group,
		Version:   version,
		Kind:      r.Kind,
		Name:      r.Name,
		Namespace: resourceNS,
	}
	entry := &paprikav1.FleetDriftResourceEntry{
		ClusterNamespace:     clusterNS,
		ClusterName:          clusterName,
		ClusterLabel:         clusterLabel,
		ApplicationNamespace: app.Namespace,
		ApplicationName:      app.Name,
		Project:              firstNonEmpty(app.Spec.Project, "default"),
		Group:                group,
		Version:              version,
		Kind:                 r.Kind,
		ResourceName:         r.Name,
		ResourceNamespace:    resourceNS,
		DesiredRevision:      desiredRevision,
		ObservedAtUnixMs:     evaluatedAt.UnixMilli(),
		Owner:                owner,
		OwnerLabel:           ownerLabel,
		OnCall:               onCall,
	}

	outcome := evaluateLiveVsDesired(ctx, app, dyn, mapper, desiredObj, r, includeFields, evaluatedAt, detail, entry)
	matchedRules := engine.MatchingIgnoreRules(app.Spec.IgnoreDifferences, detail.Group, detail.Kind, detail.Name, detail.Namespace)
	entry.ExistingIgnoreRules = ignoreDiffRulesToProto(matchedRules)
	return detail, entry, outcome
}

func evaluateLiveVsDesired(
	ctx context.Context,
	app *pipelinesv1alpha1.Application,
	dyn dynamic.Interface,
	mapper meta.RESTMapper,
	desiredObj *unstructured.Unstructured,
	r pipelinesv1alpha1.ResourceSync,
	includeFields bool,
	evaluatedAt time.Time,
	detail *paprikav1.ResourceDriftDetail,
	entry *paprikav1.FleetDriftResourceEntry,
) singleDriftOutcome {
	live, mapping, err := getLiveResource(ctx, dyn, mapper, r.Kind, r.Name, detail.Namespace)
	if err != nil {
		return applyLiveFetchError(err, r.Status, evaluatedAt, detail, entry)
	}

	detail.Group = mapping.gvk.Group
	detail.Version = mapping.gvk.Version
	entry.Group = mapping.gvk.Group
	entry.Version = mapping.gvk.Version
	entry.ResourceVersion = live.GetResourceVersion()
	if mapping.scope == meta.RESTScopeNameRoot {
		detail.Namespace = ""
		entry.ResourceNamespace = ""
	}

	if r.Status == "Pruned" {
		return applyPrunedOutcome(live, evaluatedAt, detail, entry)
	}
	if desiredObj == nil {
		return applyMissingDesiredOutcome(live, r.Status, evaluatedAt, detail, entry)
	}
	return applyComputedFieldDrift(app, desiredObj, live, includeFields, evaluatedAt, detail, entry)
}

func applyLiveFetchError(
	err error,
	recordedStatus string,
	evaluatedAt time.Time,
	detail *paprikav1.ResourceDriftDetail,
	entry *paprikav1.FleetDriftResourceEntry,
) singleDriftOutcome {
	if apierrors.IsNotFound(err) {
		detail.Sync = paprikav1.FleetSyncState_FLEET_SYNC_STATE_OUT_OF_SYNC
		detail.Reason = paprikav1.DriftReason_DRIFT_REASON_RESOURCE_MISSING
		detail.DetailState = paprikav1.DataState_DATA_STATE_OK
		detail.DriftDetectedAtUnixMs = evaluatedAt.UnixMilli()
		entry.SyncState = detail.Sync
		entry.Reason = detail.Reason
		entry.DetailState = detail.DetailState
		if recordedStatus == "Pruned" {
			detail.Reason = paprikav1.DriftReason_DRIFT_REASON_PRUNE_PENDING
			entry.Reason = detail.Reason
			return singleDriftOutcome{pruned: 1}
		}
		return singleDriftOutcome{missing: 1}
	}
	detail.Sync = paprikav1.FleetSyncState_FLEET_SYNC_STATE_UNKNOWN
	detail.DetailState = paprikav1.DataState_DATA_STATE_NOT_AVAILABLE
	entry.SyncState = detail.Sync
	entry.DetailState = detail.DetailState
	entry.UnavailableReason = driftLiveReadFailedReason
	return singleDriftOutcome{unreachable: true}
}

func applyPrunedOutcome(
	live *unstructured.Unstructured,
	evaluatedAt time.Time,
	detail *paprikav1.ResourceDriftDetail,
	entry *paprikav1.FleetDriftResourceEntry,
) singleDriftOutcome {
	mgr, ts := engine.ExtractLatestFieldManager(live.GetManagedFields())
	detail.Sync = paprikav1.FleetSyncState_FLEET_SYNC_STATE_OUT_OF_SYNC
	detail.Reason = paprikav1.DriftReason_DRIFT_REASON_PRUNE_PENDING
	detail.DetailState = paprikav1.DataState_DATA_STATE_OK
	detail.LastAppliedBy = mgr
	detail.DriftDetectedAtUnixMs = observedTimestampMs(ts, evaluatedAt)
	if !ts.IsZero() {
		detail.LastAppliedAtUnixMs = ts.UnixMilli()
	}
	entry.SyncState = detail.Sync
	entry.Reason = detail.Reason
	entry.DetailState = detail.DetailState
	entry.LastAppliedBy = detail.LastAppliedBy
	entry.LastAppliedAtUnixMs = detail.LastAppliedAtUnixMs
	return singleDriftOutcome{pruned: 1}
}

func applyMissingDesiredOutcome(
	live *unstructured.Unstructured,
	recordedStatus string,
	evaluatedAt time.Time,
	detail *paprikav1.ResourceDriftDetail,
	entry *paprikav1.FleetDriftResourceEntry,
) singleDriftOutcome {
	mgr, ts := engine.ExtractLatestFieldManager(live.GetManagedFields())
	detail.LastAppliedBy = mgr
	if !ts.IsZero() {
		detail.LastAppliedAtUnixMs = ts.UnixMilli()
	}
	entry.LastAppliedBy = detail.LastAppliedBy
	entry.LastAppliedAtUnixMs = detail.LastAppliedAtUnixMs

	if recordedStatus == "Synced" {
		detail.Sync = paprikav1.FleetSyncState_FLEET_SYNC_STATE_SYNCED
		detail.DetailState = paprikav1.DataState_DATA_STATE_OK
		entry.SyncState = detail.Sync
		entry.DetailState = detail.DetailState
		return singleDriftOutcome{}
	}
	detail.Sync = mapResourceSyncStatus(recordedStatus)
	detail.DetailState = paprikav1.DataState_DATA_STATE_NOT_AVAILABLE
	detail.DriftDetectedAtUnixMs = observedTimestampMs(ts, evaluatedAt)
	entry.SyncState = detail.Sync
	entry.DetailState = detail.DetailState
	entry.UnavailableReason = driftDesiredMissingReason
	if detail.Sync == paprikav1.FleetSyncState_FLEET_SYNC_STATE_OUT_OF_SYNC {
		return singleDriftOutcome{drifted: 1}
	}
	return singleDriftOutcome{}
}

func applyComputedFieldDrift(
	app *pipelinesv1alpha1.Application,
	desiredObj, live *unstructured.Unstructured,
	includeFields bool,
	evaluatedAt time.Time,
	detail *paprikav1.ResourceDriftDetail,
	entry *paprikav1.FleetDriftResourceEntry,
) singleDriftOutcome {
	summary := engine.ComputeObjectFieldDrift(desiredObj, live, app.Spec.IgnoreDifferences)
	detail.DetailState = paprikav1.DataState_DATA_STATE_OK
	detail.ChangedFieldCount = safeUint32(summary.ChangedFieldCount)
	detail.FieldsTruncated = summary.FieldsTruncated
	detail.LastAppliedBy = summary.LastAppliedBy
	if !summary.LastAppliedAt.IsZero() {
		detail.LastAppliedAtUnixMs = summary.LastAppliedAt.UnixMilli()
	}

	entry.DetailState = detail.DetailState
	entry.ChangedFieldCount = detail.ChangedFieldCount
	entry.ActionableFieldCount = safeUint32(summary.ActionableFieldCount)
	entry.IgnoredFieldCount = safeUint32(summary.IgnoredFieldCount)
	entry.FieldsTruncated = summary.FieldsTruncated
	entry.LastAppliedBy = detail.LastAppliedBy
	entry.LastAppliedAtUnixMs = detail.LastAppliedAtUnixMs

	if includeFields {
		detail.Fields = make([]*paprikav1.DriftedField, 0, len(summary.Fields))
		entry.Fields = make([]*paprikav1.FleetDriftFieldEntry, 0, len(summary.Fields))
		for _, f := range summary.Fields {
			detail.Fields = append(detail.Fields, &paprikav1.DriftedField{
				Path: f.Path, Desired: f.Desired, Live: f.Live, Ignored: f.Ignored,
			})
			entry.Fields = append(entry.Fields, &paprikav1.FleetDriftFieldEntry{
				Path: f.Path, Desired: f.Desired, Live: f.Live, Ignored: f.Ignored, FieldManager: f.FieldManager,
			})
		}
	}

	switch {
	case summary.ActionableFieldCount > 0:
		detail.Sync = paprikav1.FleetSyncState_FLEET_SYNC_STATE_OUT_OF_SYNC
		detail.Reason = paprikav1.DriftReason_DRIFT_REASON_FIELD_CHANGED
		detail.DriftDetectedAtUnixMs = observedTimestampMs(summary.LastAppliedAt, evaluatedAt)
		entry.SyncState = detail.Sync
		entry.Reason = detail.Reason
		return singleDriftOutcome{drifted: 1}
	case summary.IgnoredFieldCount > 0:
		detail.Sync = paprikav1.FleetSyncState_FLEET_SYNC_STATE_SYNCED
		detail.Reason = paprikav1.DriftReason_DRIFT_REASON_IGNORED
		detail.DriftDetectedAtUnixMs = observedTimestampMs(summary.LastAppliedAt, evaluatedAt)
		entry.SyncState = detail.Sync
		entry.Reason = detail.Reason
		return singleDriftOutcome{}
	default:
		detail.Sync = paprikav1.FleetSyncState_FLEET_SYNC_STATE_SYNCED
		detail.Reason = paprikav1.DriftReason_DRIFT_REASON_UNSPECIFIED
		entry.SyncState = detail.Sync
		entry.Reason = detail.Reason
		return singleDriftOutcome{}
	}
}

func (s *PaprikaServer) appendUnreachableAppEntries(
	res *appDriftCollection,
	app *pipelinesv1alpha1.Application,
	evaluatedAt time.Time,
) {
	owner, ownerLabel, onCall := extractAppOperationsOwner(app)
	desiredRevision := firstNonEmpty(app.Status.AppliedRevision, app.Status.SourceRevision, app.Status.Revision)
	limit := min(len(app.Status.Resources), maxDriftResourcesPerApp)
	for i := range limit {
		r := app.Status.Resources[i]
		ns := firstNonEmpty(r.Namespace, app.Namespace)
		detail := &paprikav1.ResourceDriftDetail{
			Kind:        r.Kind,
			Name:        r.Name,
			Namespace:   ns,
			Sync:        paprikav1.FleetSyncState_FLEET_SYNC_STATE_UNKNOWN,
			DetailState: paprikav1.DataState_DATA_STATE_NOT_AVAILABLE,
		}
		res.details = append(res.details, detail)
		res.fleetEntries = append(res.fleetEntries, &paprikav1.FleetDriftResourceEntry{
			ClusterNamespace:     res.clusterNS,
			ClusterName:          res.clusterName,
			ClusterLabel:         res.clusterLabel,
			ApplicationNamespace: app.Namespace,
			ApplicationName:      app.Name,
			Project:              firstNonEmpty(app.Spec.Project, "default"),
			Kind:                 r.Kind,
			ResourceName:         r.Name,
			ResourceNamespace:    ns,
			DesiredRevision:      desiredRevision,
			SyncState:            paprikav1.FleetSyncState_FLEET_SYNC_STATE_UNKNOWN,
			DetailState:          paprikav1.DataState_DATA_STATE_NOT_AVAILABLE,
			ObservedAtUnixMs:     evaluatedAt.UnixMilli(),
			ExistingIgnoreRules:  ignoreDiffRulesToProto(engine.MatchingIgnoreRules(app.Spec.IgnoreDifferences, "", r.Kind, r.Name, ns)),
			Owner:                owner,
			OwnerLabel:           ownerLabel,
			OnCall:               onCall,
			UnavailableReason:    driftTargetUnavailableReason,
		})
	}
}

type desiredManifestIndex struct {
	byScoped map[string]*unstructured.Unstructured
	byName   map[string]*unstructured.Unstructured
	ordered  []*unstructured.Unstructured
}

func (idx *desiredManifestIndex) lookup(kind, namespace, name string) *unstructured.Unstructured {
	if idx == nil {
		return nil
	}
	if obj, ok := idx.byScoped[kind+"/"+namespace+"/"+name]; ok {
		return obj
	}
	return idx.byName[kind+"/"+name]
}

func (s *PaprikaServer) loadDesiredManifestIndex(ctx context.Context, app *pipelinesv1alpha1.Application) *desiredManifestIndex {
	manifests := s.loadSnapshotManifestBytes(ctx, app)
	if len(manifests) == 0 && s.renderer != nil {
		manifests = s.renderTemplateManifestBytes(ctx, app)
	}
	if len(manifests) == 0 {
		return nil
	}
	return parseDesiredManifestIndex(manifests, app.Namespace)
}

func (s *PaprikaServer) loadSnapshotManifestBytes(ctx context.Context, app *pipelinesv1alpha1.Application) []byte {
	if app.Status.ReleaseRef == "" {
		return nil
	}
	var rel pipelinesv1alpha1.Release
	if err := s.client.Get(ctx, client.ObjectKey{Namespace: app.Namespace, Name: app.Status.ReleaseRef}, &rel); err != nil {
		return nil
	}
	cmName := rel.Status.RenderedManifestSnapshot
	if cmName == "" && rel.Spec.ManifestSource != nil {
		cmName = rel.Spec.ManifestSource.ConfigMapRef
	}
	if cmName == "" {
		return nil
	}
	var cm corev1.ConfigMap
	if err := s.client.Get(ctx, client.ObjectKey{Namespace: app.Namespace, Name: cmName}, &cm); err != nil {
		return nil
	}
	if raw := cm.Data["manifests.yaml"]; raw != "" {
		return []byte(raw)
	}
	return nil
}

func (s *PaprikaServer) renderTemplateManifestBytes(ctx context.Context, app *pipelinesv1alpha1.Application) []byte {
	var tmpl pipelinesv1alpha1.Template
	if err := s.client.Get(ctx, client.ObjectKey{Namespace: app.Namespace, Name: app.Name + "-template"}, &tmpl); err != nil {
		return nil
	}
	params := make(map[string]string, len(app.Spec.Parameters)+1)
	for k, v := range app.Spec.Parameters {
		params[k] = v
	}
	releaseName := firstNonEmpty(app.Status.ReleaseRef, app.Name+"-release")
	s.mergeReleaseParams(ctx, app, releaseName, params)
	if _, ok := params["release-name"]; !ok {
		params["release-name"] = releaseName
	}
	manifests, err := s.renderer.Render(ctx, &tmpl, params)
	if err != nil {
		return nil
	}
	return manifests
}

func parseDesiredManifestIndex(manifests []byte, defaultNamespace string) *desiredManifestIndex {
	idx := &desiredManifestIndex{
		byScoped: make(map[string]*unstructured.Unstructured),
		byName:   make(map[string]*unstructured.Unstructured),
	}
	for _, doc := range engine.SplitYAMLDocuments(manifests) {
		var raw map[string]any
		if err := k8syaml.Unmarshal(doc, &raw); err != nil || raw == nil {
			continue
		}
		obj := &unstructured.Unstructured{Object: raw}
		if obj.GetKind() == "" || obj.GetName() == "" {
			continue
		}
		ns := firstNonEmpty(obj.GetNamespace(), defaultNamespace)
		idx.byScoped[obj.GetKind()+"/"+ns+"/"+obj.GetName()] = obj
		idx.byName[obj.GetKind()+"/"+obj.GetName()] = obj
		idx.ordered = append(idx.ordered, obj)
	}
	return idx
}

func selectDriftTargetResources(app *pipelinesv1alpha1.Application, desired *desiredManifestIndex) []pipelinesv1alpha1.ResourceSync {
	if len(app.Status.Resources) > 0 {
		limit := min(len(app.Status.Resources), maxDriftResourcesPerApp)
		return app.Status.Resources[:limit]
	}
	if desired == nil || len(desired.ordered) == 0 {
		return nil
	}
	limit := min(len(desired.ordered), maxDriftResourcesPerApp)
	out := make([]pipelinesv1alpha1.ResourceSync, 0, limit)
	for i := range limit {
		obj := desired.ordered[i]
		out = append(out, pipelinesv1alpha1.ResourceSync{
			Kind:      obj.GetKind(),
			Name:      obj.GetName(),
			Namespace: firstNonEmpty(obj.GetNamespace(), app.Namespace),
		})
	}
	return out
}

type recurrenceKey struct {
	kind    string
	path    string
	desired string
	live    string
	ignored bool
}

type recurrenceAcc struct {
	group      *paprikav1.FleetDriftRecurrenceGroup
	clusterSet map[string]struct{}
	appSet     map[string]struct{}
}

func aggregateFleetDriftRecurrence(entries []*paprikav1.FleetDriftResourceEntry) []*paprikav1.FleetDriftRecurrenceGroup {
	groups := collectRecurrenceBuckets(entries)
	result := make([]*paprikav1.FleetDriftRecurrenceGroup, 0, len(groups))
	for _, acc := range groups {
		if acc.group.OccurrenceCount < 2 {
			continue
		}
		acc.group.Clusters = sortedMapKeys(acc.clusterSet)
		acc.group.Applications = sortedMapKeys(acc.appSet)
		result = append(result, acc.group)
	}
	slices.SortFunc(result, compareRecurrenceGroups)
	if len(result) > maxFleetRecurrenceGroups {
		return result[:maxFleetRecurrenceGroups]
	}
	return result
}

func collectRecurrenceBuckets(entries []*paprikav1.FleetDriftResourceEntry) map[recurrenceKey]*recurrenceAcc {
	groups := make(map[recurrenceKey]*recurrenceAcc)
	for _, entry := range entries {
		appKey := entry.ApplicationNamespace + "/" + entry.ApplicationName
		for _, f := range entry.Fields {
			key := recurrenceKey{kind: entry.Kind, path: f.Path, desired: f.Desired, live: f.Live, ignored: f.Ignored}
			acc, ok := groups[key]
			if !ok {
				acc = &recurrenceAcc{
					group: &paprikav1.FleetDriftRecurrenceGroup{
						Kind: entry.Kind, FieldPath: f.Path, Desired: f.Desired, Live: f.Live, Ignored: f.Ignored,
					},
					clusterSet: make(map[string]struct{}),
					appSet:     make(map[string]struct{}),
				}
				groups[key] = acc
			}
			acc.group.OccurrenceCount++
			if entry.ClusterLabel != "" {
				acc.clusterSet[entry.ClusterLabel] = struct{}{}
			}
			acc.appSet[appKey] = struct{}{}
		}
	}
	return groups
}

func compareRecurrenceGroups(a, b *paprikav1.FleetDriftRecurrenceGroup) int {
	if a.OccurrenceCount != b.OccurrenceCount {
		if a.OccurrenceCount > b.OccurrenceCount {
			return -1
		}
		return 1
	}
	if c := strings.Compare(a.Kind, b.Kind); c != 0 {
		return c
	}
	return strings.Compare(a.FieldPath, b.FieldPath)
}

func compareFleetDriftEntries(a, b *paprikav1.FleetDriftResourceEntry) int {
	ra, rb := fleetDriftEntryRank(a), fleetDriftEntryRank(b)
	if ra != rb {
		return ra - rb
	}
	if c := strings.Compare(a.ClusterLabel, b.ClusterLabel); c != 0 {
		return c
	}
	if c := strings.Compare(a.ApplicationName, b.ApplicationName); c != 0 {
		return c
	}
	return strings.Compare(a.ResourceName, b.ResourceName)
}

func fleetDriftEntryRank(e *paprikav1.FleetDriftResourceEntry) int {
	if e.SyncState == paprikav1.FleetSyncState_FLEET_SYNC_STATE_OUT_OF_SYNC {
		return 0
	}
	if e.SyncState == paprikav1.FleetSyncState_FLEET_SYNC_STATE_UNKNOWN || e.DetailState != paprikav1.DataState_DATA_STATE_OK {
		return 1
	}
	if e.IgnoredFieldCount > 0 {
		return 2
	}
	return 3
}

func validateDriftObjectRequest(namespace, appName string) error {
	if strings.TrimSpace(namespace) == "" {
		return fleetInvalidArgument("namespace is required")
	}
	if strings.TrimSpace(appName) == "" {
		return fleetInvalidArgument("application is required")
	}
	return nil
}

func parseDriftOffsetCursor(cursor string) (int, error) {
	if strings.TrimSpace(cursor) == "" {
		return 0, nil
	}
	n, err := strconv.Atoi(strings.TrimPrefix(cursor, "offset:"))
	if err != nil || n < 0 {
		return 0, fleetInvalidArgument("invalid pagination cursor")
	}
	return n, nil
}

func sliceDriftPage(items []*paprikav1.ResourceDriftDetail, offset, pageSize int) (page []*paprikav1.ResourceDriftDetail, nextCursor string) {
	if offset >= len(items) {
		return []*paprikav1.ResourceDriftDetail{}, ""
	}
	end := min(offset+pageSize, len(items))
	if end < len(items) {
		nextCursor = fmt.Sprintf("offset:%d", end)
	}
	return items[offset:end], nextCursor
}

func resolveClusterIdentityFields(target targetCluster, targetErr error) (ns, name, label string) {
	if targetErr != nil {
		return "", "unknown", "unreachable"
	}
	if target.key == "" {
		return "", "in-cluster", "in-cluster"
	}
	parts := strings.SplitN(target.key, "/", 2)
	if len(parts) == 2 {
		return parts[0], parts[1], parts[1]
	}
	return "", target.key, firstNonEmpty(target.label, target.key)
}

func resolveInitialGroupVersion(mapper meta.RESTMapper, desired *unstructured.Unstructured, kind string) (group, version string) {
	if desired != nil && desired.GetAPIVersion() != "" {
		return splitAPIVersion(desired.GetAPIVersion())
	}
	if mapping, err := resolveResourceMapping(mapper, kind); err == nil {
		return mapping.gvk.Group, mapping.gvk.Version
	}
	return "", ""
}

func splitAPIVersion(apiVersion string) (group, version string) {
	if i := strings.LastIndex(apiVersion, "/"); i >= 0 {
		return apiVersion[:i], apiVersion[i+1:]
	}
	return "", apiVersion
}

func extractAppOperationsOwner(app *pipelinesv1alpha1.Application) (owner, ownerLabel, onCall string) {
	if app.Spec.Operations == nil {
		return "", "", ""
	}
	return app.Spec.Operations.Owner, app.Spec.Operations.OwnerLabel, app.Spec.Operations.OnCall
}

func mapResourceSyncStatus(status string) paprikav1.FleetSyncState {
	switch status {
	case "Synced":
		return paprikav1.FleetSyncState_FLEET_SYNC_STATE_SYNCED
	case "OutOfSync", "Missing", "Pruned":
		return paprikav1.FleetSyncState_FLEET_SYNC_STATE_OUT_OF_SYNC
	default:
		return paprikav1.FleetSyncState_FLEET_SYNC_STATE_UNKNOWN
	}
}

func observedTimestampMs(managedAt, fallback time.Time) int64 {
	if !managedAt.IsZero() {
		return managedAt.UnixMilli()
	}
	return fallback.UnixMilli()
}

func clusterAccumulatorKey(ns, name string) string {
	return ns + "/" + name
}

func matchesClusterFilter(ns, name, label, filter string) bool {
	return strings.EqualFold(name, filter) ||
		strings.EqualFold(label, filter) ||
		strings.EqualFold(ns+"/"+name, filter)
}

func matchesFleetDriftSearch(e *paprikav1.FleetDriftResourceEntry, query string) bool {
	return strings.Contains(strings.ToLower(e.ApplicationName), query) ||
		strings.Contains(strings.ToLower(e.ResourceName), query) ||
		strings.Contains(strings.ToLower(e.Kind), query) ||
		strings.Contains(strings.ToLower(e.ClusterLabel), query) ||
		strings.Contains(strings.ToLower(e.ApplicationNamespace), query)
}

func sortedMapKeys(m map[string]struct{}) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	slices.Sort(out)
	return out
}

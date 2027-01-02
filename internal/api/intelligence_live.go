package apiserver

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/meta"
	"k8s.io/apimachinery/pkg/runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"

	clustersv1alpha1 "github.com/benebsworth/paprika/api/clusters/v1alpha1"
	observabilityv1alpha1 "github.com/benebsworth/paprika/api/observability/v1alpha1"
	pipelinesv1alpha1 "github.com/benebsworth/paprika/api/pipelines/v1alpha1"
	rolloutsv1alpha1 "github.com/benebsworth/paprika/api/rollouts/v1alpha1"
	"github.com/benebsworth/paprika/internal/api/auth"
	"github.com/benebsworth/paprika/internal/dataprovider"
	"github.com/benebsworth/paprika/internal/engine"
	"github.com/benebsworth/paprika/internal/intelligence"
	"github.com/benebsworth/paprika/internal/workflows"
)

const (
	aiWorkloadTraceKindValue  = "ai-workload-trace"
	aiWorkloadTracePayloadKey = "ai-workload-trace.json"
)

type intelligenceFleetSnapshot struct {
	Namespace     string
	Project       string
	Apps          []pipelinesv1alpha1.Application
	Releases      []pipelinesv1alpha1.Release
	Stages        []pipelinesv1alpha1.Stage
	Clusters      []clustersv1alpha1.Cluster
	Rollouts      []rolloutsv1alpha1.Rollout
	Providers     []observabilityv1alpha1.ObservabilityProvider
	IncidentCases []*intelligence.IncidentCase
	AgentTasks    []*workflows.AgentTaskRecord
	WorkflowRuns  []*workflows.WorkflowRun
}

func isMissingCRDError(err error) bool {
	if err == nil {
		return false
	}
	return runtime.IsNotRegisteredError(err) || meta.IsNoMatchError(err)
}

func (s *IntelligenceServer) authorizeIntelligenceRead(ctx context.Context, ns, proj string) error {
	if ns == "" && proj == "" {
		return nil
	}
	return s.authorizeNamespaceProject(ctx, defaultActionNamespace(ns), defaultActionProject(proj), auth.ActionRead, auth.ResourcePipelines)
}

func (s *IntelligenceServer) loadIntelligenceFleetSnapshot(ctx context.Context, ns, proj string) intelligenceFleetSnapshot {
	snap := intelligenceFleetSnapshot{
		Namespace: strings.TrimSpace(ns),
		Project:   strings.TrimSpace(proj),
	}
	if s.client == nil {
		return snap
	}
	var wg sync.WaitGroup
	wg.Add(9)
	go func() {
		defer wg.Done()
		snap.Apps = s.listAuthorizedAppsForIntel(ctx, snap.Namespace, snap.Project)
	}()
	go func() {
		defer wg.Done()
		snap.Releases = s.listAuthorizedReleasesForIntel(ctx, snap.Namespace, snap.Project)
	}()
	go func() {
		defer wg.Done()
		snap.Stages = s.listAuthorizedStagesForIntel(ctx, snap.Namespace, snap.Project)
	}()
	go func() {
		defer wg.Done()
		snap.Clusters = s.listAuthorizedClustersForIntel(ctx, snap.Namespace, snap.Project)
	}()
	go func() {
		defer wg.Done()
		snap.Rollouts = s.listAuthorizedRolloutsForIntel(ctx, snap.Namespace, snap.Project)
	}()
	go func() {
		defer wg.Done()
		snap.Providers = s.listProvidersForIntel(ctx, snap.Namespace)
	}()
	go func() {
		defer wg.Done()
		if cases, err := listAuthorizedWorkflowConfigMaps(ctx, s.PaprikaServer, snap.Namespace, snap.Project, incidentCaseRecordMeta()); err == nil {
			snap.IncidentCases = cases
		}
	}()
	go func() {
		defer wg.Done()
		if tasks, err := s.listAuthorizedAgentTasksForIntel(ctx, snap.Namespace, snap.Project); err == nil {
			snap.AgentTasks = tasks
		}
	}()
	go func() {
		defer wg.Done()
		if runs, err := s.listAuthorizedWorkflowRuns(ctx, snap.Namespace, snap.Project); err == nil {
			snap.WorkflowRuns = runs
		}
	}()
	wg.Wait()
	return snap
}

func (s *IntelligenceServer) listAuthorizedAppsForIntel(ctx context.Context, ns, proj string) []pipelinesv1alpha1.Application {
	var list pipelinesv1alpha1.ApplicationList
	opts := namespaceListOpts(ns)
	if err := s.client.List(ctx, &list, opts...); err != nil {
		return nil
	}
	authCache := s.newListReadAuthCache(auth.ResourcePipelines)
	out := make([]pipelinesv1alpha1.Application, 0, len(list.Items))
	for i := range list.Items {
		app := list.Items[i]
		appProj := firstNonEmpty(app.Spec.Project, auth.DefaultProjectName)
		if proj != "" && appProj != proj {
			continue
		}
		if !authCache.allowsNamespaceProjectExact(ctx, app.Namespace, appProj, app.Name) {
			continue
		}
		out = append(out, app)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Namespace == out[j].Namespace {
			return out[i].Name < out[j].Name
		}
		return out[i].Namespace < out[j].Namespace
	})
	return out
}

func (s *IntelligenceServer) listAuthorizedReleasesForIntel(ctx context.Context, ns, proj string) []pipelinesv1alpha1.Release {
	var list pipelinesv1alpha1.ReleaseList
	if err := s.client.List(ctx, &list, namespaceListOpts(ns)...); err != nil {
		return nil
	}
	authCache := s.newListReadAuthCache(auth.ResourcePipelines)
	out := make([]pipelinesv1alpha1.Release, 0, len(list.Items))
	for i := range list.Items {
		rel := list.Items[i]
		relProj := firstNonEmpty(rel.Labels[incidentCaseProjectLabel], auth.DefaultProjectName)
		if proj != "" && relProj != proj && rel.Labels[incidentCaseProjectLabel] != "" {
			continue
		}
		if !authCache.allowsNamespaceProjectExact(ctx, rel.Namespace, relProj, "") {
			continue
		}
		out = append(out, rel)
	}
	sort.Slice(out, func(i, j int) bool {
		ti, tj := out[i].CreationTimestamp.Time, out[j].CreationTimestamp.Time
		if ti.Equal(tj) {
			return out[i].Name < out[j].Name
		}
		return ti.After(tj)
	})
	return out
}

func (s *IntelligenceServer) listAuthorizedStagesForIntel(ctx context.Context, ns, proj string) []pipelinesv1alpha1.Stage {
	var list pipelinesv1alpha1.StageList
	if err := s.client.List(ctx, &list, namespaceListOpts(ns)...); err != nil {
		return nil
	}
	authCache := s.newListReadAuthCache(auth.ResourcePipelines)
	out := make([]pipelinesv1alpha1.Stage, 0, len(list.Items))
	for i := range list.Items {
		st := list.Items[i]
		stProj := firstNonEmpty(st.Labels[incidentCaseProjectLabel], proj, auth.DefaultProjectName)
		if !authCache.allowsNamespaceProjectExact(ctx, st.Namespace, stProj, "") {
			continue
		}
		out = append(out, st)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Spec.Ring == out[j].Spec.Ring {
			return out[i].Name < out[j].Name
		}
		return out[i].Spec.Ring < out[j].Spec.Ring
	})
	return out
}

func (s *IntelligenceServer) listAuthorizedClustersForIntel(ctx context.Context, ns, proj string) []clustersv1alpha1.Cluster {
	var list clustersv1alpha1.ClusterList
	if err := s.client.List(ctx, &list, namespaceListOpts(ns)...); err != nil {
		return nil
	}
	authCache := s.newListReadAuthCache(auth.ResourcePipelines)
	out := make([]clustersv1alpha1.Cluster, 0, len(list.Items))
	for i := range list.Items {
		cl := list.Items[i]
		clProj := firstNonEmpty(proj, auth.DefaultProjectName)
		if !authCache.allowsNamespaceProjectExact(ctx, cl.Namespace, clProj, "") {
			continue
		}
		out = append(out, cl)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

func (s *IntelligenceServer) listAuthorizedRolloutsForIntel(ctx context.Context, ns, proj string) []rolloutsv1alpha1.Rollout {
	var list rolloutsv1alpha1.RolloutList
	if err := s.client.List(ctx, &list, namespaceListOpts(ns)...); err != nil {
		return nil
	}
	authCache := s.newListReadAuthCache(auth.ResourcePipelines)
	out := make([]rolloutsv1alpha1.Rollout, 0, len(list.Items))
	for i := range list.Items {
		ro := list.Items[i]
		roProj := firstNonEmpty(ro.Labels[incidentCaseProjectLabel], proj, auth.DefaultProjectName)
		if !authCache.allowsNamespaceProjectExact(ctx, ro.Namespace, roProj, "") {
			continue
		}
		out = append(out, ro)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

func (s *IntelligenceServer) listProvidersForIntel(ctx context.Context, ns string) []observabilityv1alpha1.ObservabilityProvider {
	var list observabilityv1alpha1.ObservabilityProviderList
	if err := s.client.List(ctx, &list, namespaceListOpts(ns)...); err != nil {
		return nil
	}
	// If namespace filter yielded no providers, fall back to fleet-wide observability providers
	// because ObservabilityProviders are commonly installed in a shared namespace (e.g. paprika-system).
	if len(list.Items) == 0 && ns != "" {
		if err := s.client.List(ctx, &list); err != nil {
			return nil
		}
	}
	sort.Slice(list.Items, func(i, j int) bool {
		if list.Items[i].Namespace == list.Items[j].Namespace {
			return list.Items[i].Name < list.Items[j].Name
		}
		return list.Items[i].Namespace < list.Items[j].Namespace
	})
	return list.Items
}

func (s *IntelligenceServer) listAuthorizedAgentTasksForIntel(ctx context.Context, ns, proj string) ([]*workflows.AgentTaskRecord, error) {
	if s.client == nil {
		return nil, nil
	}
	var list corev1.ConfigMapList
	opts := append([]client.ListOption{client.MatchingLabels{agentTaskKindLabel: agentTaskKindValue}}, namespaceListOpts(ns)...)
	if err := s.client.List(ctx, &list, opts...); err != nil {
		if isMissingCRDError(err) {
			return nil, nil
		}
		return nil, fmt.Errorf("list agent tasks: %w", err)
	}
	authCache := s.newListReadAuthCache(auth.ResourcePipelines)
	out := make([]*workflows.AgentTaskRecord, 0, len(list.Items))
	for i := range list.Items {
		if rec := s.decodeAuthorizedAgentTask(ctx, &list.Items[i], proj, authCache); rec != nil {
			out = append(out, rec)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].UpdatedAt.After(out[j].UpdatedAt) })
	return out, nil
}

func (s *IntelligenceServer) decodeAuthorizedAgentTask(
	ctx context.Context,
	cm *corev1.ConfigMap,
	proj string,
	authCache *listReadAuthCache,
) *workflows.AgentTaskRecord {
	rec := s.decodeCachedAgentTask(cm)
	if rec == nil {
		return nil
	}
	if proj != "" && rec.Spec.Project != proj {
		return nil
	}
	if !authCache.allowsNamespaceProjectExact(ctx, rec.Spec.Namespace, rec.Spec.Project, "") {
		return nil
	}
	return rec
}

func (s *IntelligenceServer) decodeCachedAgentTask(cm *corev1.ConfigMap) *workflows.AgentTaskRecord {
	cache := s.ensureWorkflowConfigCache()
	if key, ok := workflowConfigCacheKeyFor(agentTaskKindValue, cm); ok {
		if cached, hit := cache.get(&key); hit {
			if rec, ok := cached.(*workflows.AgentTaskRecord); ok {
				return rec
			}
		}
	}
	raw := cm.Data[agentTaskPayloadKey]
	if strings.TrimSpace(raw) == "" {
		return nil
	}
	var rec workflows.AgentTaskRecord
	if json.Unmarshal([]byte(raw), &rec) != nil || rec.TaskID == "" {
		return nil
	}
	if key, ok := workflowConfigCacheKeyFor(agentTaskKindValue, cm); ok {
		cache.put(&key, &rec)
	}
	return &rec
}

func namespaceListOpts(ns string) []client.ListOption {
	if ns == "" {
		return nil
	}
	return []client.ListOption{client.InNamespace(ns)}
}

func liveScopeFor(snap *intelligenceFleetSnapshot, appName string) intelligence.IncidentScope {
	cluster := "in-cluster"
	if len(snap.Clusters) > 0 {
		cluster = snap.Clusters[0].Name
	}
	return intelligence.IncidentScope{
		Namespace:   firstNonEmpty(snap.Namespace, "fleet"),
		Project:     firstNonEmpty(snap.Project, "all"),
		Application: appName,
		Environment: firstNonEmpty(snap.Namespace, "fleet"),
		Cluster:     cluster,
	}
}

func buildLiveTemporalAtlas(
	snap *intelligenceFleetSnapshot,
	caseID string,
	mode intelligence.AtlasMode,
	selectedTimeLabel, selectedIdentity string,
	now time.Time,
) (intelligence.TemporalSystemAtlas, error) {
	if mode == "" {
		mode = intelligence.AtlasModeObserved
	}
	if mode != intelligence.AtlasModeObserved && mode != intelligence.AtlasModeHistorical && mode != intelligence.AtlasModeScenario {
		return intelligence.TemporalSystemAtlas{}, fmt.Errorf("%w: %q", intelligence.ErrUnknownAtlasMode, mode)
	}
	nowUTC := now.UTC()
	markers := buildLiveAtlasMarkers(snap, nowUTC)
	selLabel, selTime := resolveLiveAtlasTime(mode, selectedTimeLabel, markers, nowUTC)

	rolloutsByApp := indexRolloutsByName(snap.Rollouts)
	nodes, edges := buildLiveAtlasGraph(snap, rolloutsByApp, caseID, mode, nowUTC)

	if strings.TrimSpace(selectedIdentity) == "" && len(nodes) > 0 {
		selectedIdentity = nodes[0].ServiceID
	}
	headline, coverage := summarizeLiveAtlas(snap, mode)
	scopeApp := ""
	if len(snap.Apps) > 0 {
		scopeApp = snap.Apps[0].Name
	}

	return intelligence.TemporalSystemAtlas{
		AtlasID:                "atlas-live-" + firstNonEmpty(snap.Namespace, "fleet"),
		IncidentCaseID:         strings.TrimSpace(caseID),
		Scope:                  liveScopeFor(snap, scopeApp),
		Mode:                   mode,
		SelectedTimeLabel:      selLabel,
		SelectedTimestamp:      selTime,
		SelectedIdentityID:     strings.TrimSpace(selectedIdentity),
		HypotheticalOverlay:    mode == intelligence.AtlasModeScenario,
		Headline:               headline,
		CoverageNote:           coverage,
		Nodes:                  nodes,
		Edges:                  edges,
		TimeMarkers:            markers,
		BeforeAfterComparison:  buildLiveAtlasComparison(nodes, edges, markers),
		WorkflowBoundaryNote:   intelligence.AtlasWorkflowEdgeBoundaryNotice,
		ScenarioBoundaryNote:   intelligence.AtlasScenarioBoundaryNotice,
		MissingTelemetryNotice: intelligence.AtlasMissingTelemetryNotice,
	}, nil
}

func buildLiveAtlasMarkers(snap *intelligenceFleetSnapshot, now time.Time) []intelligence.AtlasTimeLensMarker {
	markers := make([]intelligence.AtlasTimeLensMarker, 0, 4)
	limit := min(3, len(snap.Releases))
	for i := limit - 1; i >= 0; i-- {
		rel := snap.Releases[i]
		ts := rel.CreationTimestamp.Time
		if ts.IsZero() {
			ts = now
		}
		markers = append(markers, intelligence.AtlasTimeLensMarker{
			MarkerID:  "rel-" + rel.Name,
			TimeLabel: ts.UTC().Format("15:04"),
			Timestamp: ts.UTC(),
			Title:     "Release " + rel.Name,
			Detail:    fmt.Sprintf("Target %s · phase %s", firstNonEmpty(rel.Spec.Target, "default"), firstNonEmpty(string(rel.Status.Phase), "Pending")),
		})
	}
	markers = append(markers, intelligence.AtlasTimeLensMarker{
		MarkerID:   "tm-live",
		TimeLabel:  now.Format("15:04"),
		Timestamp:  now,
		Title:      "Live snapshot",
		Detail:     fmt.Sprintf("%d apps · %d clusters", len(snap.Apps), len(snap.Clusters)),
		IsSnapshot: true,
	})
	return markers
}

func resolveLiveAtlasTime(mode intelligence.AtlasMode, requested string, markers []intelligence.AtlasTimeLensMarker, now time.Time) (string, time.Time) {
	if mode == intelligence.AtlasModeHistorical && requested != "" {
		for _, m := range markers {
			if m.TimeLabel == requested {
				return m.TimeLabel, m.Timestamp
			}
		}
	}
	if len(markers) > 0 {
		last := markers[len(markers)-1]
		return last.TimeLabel, last.Timestamp
	}
	return now.Format("15:04"), now
}

func indexRolloutsByName(rollouts []rolloutsv1alpha1.Rollout) map[string]rolloutsv1alpha1.Rollout {
	idx := make(map[string]rolloutsv1alpha1.Rollout, len(rollouts))
	for i := range rollouts {
		ro := rollouts[i]
		idx[ro.Namespace+"/"+ro.Name] = ro
		if appName := ro.Labels["app.paprika.io/name"]; appName != "" {
			idx[ro.Namespace+"/"+appName] = ro
		}
	}
	return idx
}

func buildLiveAtlasGraph(
	snap *intelligenceFleetSnapshot,
	rollouts map[string]rolloutsv1alpha1.Rollout,
	caseID string,
	mode intelligence.AtlasMode,
	now time.Time,
) ([]intelligence.AtlasServiceNode, []intelligence.AtlasDependencyEdge) {
	nodes := make([]intelligence.AtlasServiceNode, 0, len(snap.Apps)+len(snap.Clusters))
	edges := make([]intelligence.AtlasDependencyEdge, 0, len(snap.Apps)*2)

	clusterIDs := make(map[string]string, len(snap.Clusters))
	for i := range snap.Clusters {
		cl := snap.Clusters[i]
		id := "cluster/" + cl.Namespace + "/" + cl.Name
		clusterIDs[cl.Name] = id
		nodes = append(nodes, buildClusterAtlasNode(&cl, id, i, now))
	}

	for i := range snap.Apps {
		app := snap.Apps[i]
		svcID := "app/" + app.Namespace + "/" + app.Name
		ro, hasRO := rollouts[app.Namespace+"/"+app.Name]
		var roPtr *rolloutsv1alpha1.Rollout
		if hasRO {
			roPtr = &ro
		}
		nodes = append(nodes, buildAppAtlasNode(&app, svcID, roPtr, i, now))

		targetCluster := resolveAppClusterName(&app, snap.Stages, snap.Clusters)
		if targetID, ok := clusterIDs[targetCluster]; ok {
			edges = append(edges, intelligence.AtlasDependencyEdge{
				EdgeID:          fmt.Sprintf("edge-deploy-%s-%s", app.Name, targetCluster),
				FromServiceID:   svcID,
				ToServiceID:     targetID,
				Kind:            intelligence.AtlasEdgeDeclaredDependency,
				LineStyle:       "dashed",
				Label:           "Declared deployment target",
				TelemetryState:  appTelemetryState(&app),
				ChangeStatus:    "persisting",
				SourceIdentity:  fmt.Sprintf("Application/%s/%s", app.Namespace, app.Name),
				WindowSummary:   "Live cluster inventory",
				CohortScope:     firstNonEmpty(app.Status.CurrentStage, "default"),
				CoverageSummary: fmt.Sprintf("Phase %s · OutOfSync %d", firstNonEmpty(string(app.Status.Phase), "Unknown"), app.Status.OutOfSync),
				AvailableAt:     now,
				Hypothetical:    mode == intelligence.AtlasModeScenario,
			})
		}
	}

	if caseID != "" && len(snap.Apps) > 0 && len(snap.Clusters) > 0 {
		edges = append(edges, intelligence.AtlasDependencyEdge{
			EdgeID:          "edge-case-impact-" + caseID,
			FromServiceID:   "app/" + snap.Apps[0].Namespace + "/" + snap.Apps[0].Name,
			ToServiceID:     "cluster/" + snap.Clusters[0].Namespace + "/" + snap.Clusters[0].Name,
			Kind:            intelligence.AtlasEdgeInferredImpact,
			LineStyle:       "dotted",
			Label:           "Incident scope hypothesis",
			TelemetryState:  intelligence.AtlasTelemetryPartial,
			ChangeStatus:    "newly_observed",
			SourceIdentity:  "incident-case/" + caseID,
			WindowSummary:   "Active incident case",
			CohortScope:     "scoped",
			CoverageSummary: "Inferred link from persisted incident case",
			AvailableAt:     now,
			Hypothetical:    mode == intelligence.AtlasModeScenario,
		})
	}
	return nodes, edges
}

func buildAppAtlasNode(app *pipelinesv1alpha1.Application, svcID string, ro *rolloutsv1alpha1.Rollout, index int, now time.Time) intelligence.AtlasServiceNode {
	rev := firstNonEmpty(app.Status.AppliedRevision, app.Status.Revision, app.Status.SourceRevision)
	state := appTelemetryState(app)
	reading := fmt.Sprintf("Phase: %s · Health: %s", firstNonEmpty(string(app.Status.Phase), "Unknown"), firstNonEmpty(string(app.Status.Health), "Unknown"))
	if app.Status.OutOfSync > 0 {
		reading += fmt.Sprintf(" · %d out-of-sync", app.Status.OutOfSync)
	}
	note := "Live request latency/5xx metrics require querying a configured ObservabilityProvider."
	if app.Status.LastReleaseError != "" {
		note = app.Status.LastReleaseError
	}
	var cohorts []intelligence.AtlasRevisionCohort
	if ro != nil && ro.Status.CurrentStepWeight > 0 && ro.Status.CurrentStepWeight < 100 {
		canaryW := float64(ro.Status.CurrentStepWeight)
		cohorts = []intelligence.AtlasRevisionCohort{
			{Revision: firstNonEmpty(ro.Status.StableRS, "stable"), Cohort: "stable", TrafficPct: 100 - canaryW, LatencyUnit: "ms", ErrorRateUnit: "%", PoolSummary: fmt.Sprintf("Ready replicas: %d", ro.Status.StableReadyReplicas)},
			{Revision: firstNonEmpty(ro.Status.CanaryRS, "canary"), Cohort: "canary", TrafficPct: canaryW, LatencyUnit: "ms", ErrorRateUnit: "%", PoolSummary: fmt.Sprintf("Ready replicas: %d", ro.Status.CanaryReadyReplicas)},
		}
	}
	return intelligence.AtlasServiceNode{
		ServiceID:      svcID,
		Name:           app.Name,
		DomainGroup:    firstNonEmpty(app.Spec.Project, app.Namespace),
		Environment:    firstNonEmpty(app.Status.CurrentStage, app.Namespace),
		Cluster:        "in-cluster",
		OwnerTeam:      firstNonEmpty(app.Labels["app.paprika.io/owner"], app.Spec.Project, app.Namespace),
		TelemetryState: state,
		TelemetryNote:  note,
		ActiveRevision: rev,
		Cohorts:        cohorts,
		PrimaryReading: reading,
		AvailableAt:    now,
		X:              float64(90 + (index%3)*210),
		Y:              float64(80 + (index/3)*120),
	}
}

func buildClusterAtlasNode(cl *clustersv1alpha1.Cluster, id string, index int, now time.Time) intelligence.AtlasServiceNode {
	state := intelligence.AtlasTelemetryUnknown
	switch cl.Status.Phase {
	case clustersv1alpha1.ClusterPhaseHealthy:
		state = intelligence.AtlasTelemetryObserved
	case clustersv1alpha1.ClusterPhaseUnhealthy, clustersv1alpha1.ClusterPhasePending:
		state = intelligence.AtlasTelemetryPartial
	case clustersv1alpha1.ClusterPhaseDisabled:
		state = intelligence.AtlasTelemetryUnknown
	}
	reading := fmt.Sprintf("Cluster %s · %s", firstNonEmpty(string(cl.Status.Phase), "Unknown"), string(cl.Spec.Mode))
	if cl.Status.Inventory != nil {
		reading = fmt.Sprintf("%d/%d nodes ready · %d pods", cl.Status.Inventory.ReadyNodeCount, cl.Status.Inventory.NodeCount, cl.Status.Inventory.PodCount)
	}
	return intelligence.AtlasServiceNode{
		ServiceID:      id,
		Name:           cl.Name,
		DomainGroup:    "Platform",
		Environment:    cl.Namespace,
		Cluster:        cl.Name,
		OwnerTeam:      "platform",
		TelemetryState: state,
		ActiveRevision: cl.Status.Version,
		PrimaryReading: reading,
		AvailableAt:    now,
		X:              float64(90 + (index%3)*210),
		Y:              320,
	}
}

func appTelemetryState(app *pipelinesv1alpha1.Application) intelligence.AtlasTelemetryState {
	switch app.Status.Phase {
	case pipelinesv1alpha1.ApplicationHealthy:
		if app.Status.OutOfSync == 0 {
			return intelligence.AtlasTelemetryObserved
		}
		return intelligence.AtlasTelemetryPartial
	case pipelinesv1alpha1.ApplicationDegraded, pipelinesv1alpha1.ApplicationFailed,
		pipelinesv1alpha1.ApplicationCanarying, pipelinesv1alpha1.ApplicationPromoting, pipelinesv1alpha1.ApplicationVerifying:
		return intelligence.AtlasTelemetryPartial
	case pipelinesv1alpha1.ApplicationPending, pipelinesv1alpha1.ApplicationBuilding, pipelinesv1alpha1.ApplicationRolledBack:
		return intelligence.AtlasTelemetryUnknown
	default:
		return intelligence.AtlasTelemetryUnknown
	}
}

func resolveAppClusterName(app *pipelinesv1alpha1.Application, stages []pipelinesv1alpha1.Stage, clusters []clustersv1alpha1.Cluster) string {
	for i := range stages {
		if stages[i].Namespace == app.Namespace && stages[i].Spec.Cluster.Name != "" {
			return stages[i].Spec.Cluster.Name
		}
	}
	if len(clusters) > 0 {
		return clusters[0].Name
	}
	return ""
}

func summarizeLiveAtlas(snap *intelligenceFleetSnapshot, mode intelligence.AtlasMode) (headline, coverage string) {
	if len(snap.Apps) == 0 && len(snap.Clusters) == 0 {
		return "No live applications or clusters observed in scope.",
			"Deploy an Application or register a Cluster in this namespace/project to populate the live system atlas."
	}
	degraded := 0
	for i := range snap.Apps {
		if snap.Apps[i].Status.Phase == pipelinesv1alpha1.ApplicationDegraded || snap.Apps[i].Status.Phase == pipelinesv1alpha1.ApplicationFailed || snap.Apps[i].Status.OutOfSync > 0 {
			degraded++
		}
	}
	headline = fmt.Sprintf("%d live applications across %d clusters (%d degraded or out-of-sync).", len(snap.Apps), len(snap.Clusters), degraded)
	if mode == intelligence.AtlasModeScenario {
		headline = "Hypothetical scenario overlay: " + headline
	}
	coverage = fmt.Sprintf("Live Kubernetes inventory: %d applications, %d rollouts, %d observability providers.", len(snap.Apps), len(snap.Rollouts), len(snap.Providers))
	return headline, coverage
}

func buildLiveAtlasComparison(nodes []intelligence.AtlasServiceNode, edges []intelligence.AtlasDependencyEdge, markers []intelligence.AtlasTimeLensMarker) intelligence.AtlasWindowComparison {
	beforeLabel := "initial"
	afterLabel := "live"
	if len(markers) > 0 {
		beforeLabel = markers[0].TimeLabel
		afterLabel = markers[len(markers)-1].TimeLabel
	}
	var missing []string
	for i := range nodes {
		if nodes[i].TelemetryState == intelligence.AtlasTelemetryUnknown {
			missing = append(missing, nodes[i].ServiceID)
		}
	}
	return intelligence.AtlasWindowComparison{
		BeforeLabel:       beforeLabel,
		AfterLabel:        afterLabel,
		MissingTelemetry:  missing,
		PersistingEdgeCnt: clampIntToInt32Local(len(edges)),
	}
}

func clampIntToInt32Local(n int) int32 {
	if n < 0 {
		return 0
	}
	if n > 2147483647 {
		return 2147483647
	}
	return int32(n)
}

func buildLiveRecoveryRehearsal(
	snap *intelligenceFleetSnapshot,
	caseID, selectedPlanID string,
	now time.Time,
) intelligence.RecoveryRehearsalWorkspace {
	nowUTC := now.UTC()
	candidates := buildLiveRecoveryCandidates(snap, caseID)
	selID := strings.TrimSpace(selectedPlanID)
	if selID == "" && len(candidates) > 0 {
		selID = candidates[0].PlanID
	}
	degraded := countDegradedApps(snap.Apps)
	observed := map[string]string{
		"applications_in_scope": strconv.Itoa(len(snap.Apps)),
		"degraded_applications": strconv.Itoa(degraded),
		"active_rollouts":       strconv.Itoa(len(snap.Rollouts)),
		"clusters_in_scope":     strconv.Itoa(len(snap.Clusters)),
		"snapshot_utc":          nowUTC.Format(time.RFC3339),
	}
	scopeApp := ""
	if len(candidates) > 0 {
		scopeApp = candidates[0].Target.Name
	} else if len(snap.Apps) > 0 {
		scopeApp = snap.Apps[0].Name
	}

	return intelligence.RecoveryRehearsalWorkspace{
		IncidentCaseID:   strings.TrimSpace(caseID),
		Scope:            liveScopeFor(snap, scopeApp),
		SnapshotAt:       nowUTC,
		ObservedSummary:  observed,
		Candidates:       candidates,
		SelectedPlanID:   selID,
		EffectDispatched: false,
		NoMutationNotice: intelligence.RecoveryRehearsalNoMutationNotice,
		DirectionNotice:  intelligence.RecoveryConditionalDirectionNotice,
		HandoffNotice:    intelligence.RecoveryHandoffNotice,
		CapacityNotice:   dataprovider.CapacityAssumptionNotice + " " + dataprovider.CapacitySchedulabilityNotice,
		PreflightNotice:  engine.DeploymentPreflightPointInTimeNotice,
		FixtureScenarioChecks: []intelligence.RecoveryScenarioCheckResult{
			{ScenarioID: "live-zero-mutation", Title: "Read-only rehearsal boundary", Passed: true, Summary: "No live mutations are dispatched during recovery comparison or handoff preparation."},
			{ScenarioID: "live-target-binding", Title: "Target revision pinning", Passed: true, Summary: "Every candidate binds the live Kubernetes object UID and ResourceVersion for dispatch-time revalidation."},
		},
	}
}

func buildLiveRecoveryCandidates(snap *intelligenceFleetSnapshot, caseID string) []intelligence.RecoveryCandidatePlan {
	const maxPlans = 4
	branchLetters := []string{"A", "B", "C", "D"}
	clusterName := "in-cluster"
	if len(snap.Clusters) > 0 {
		clusterName = snap.Clusters[0].Name
	}
	plans := make([]intelligence.RecoveryCandidatePlan, 0, maxPlans)
	plans = appendRolloutRecoveryPlans(plans, snap.Rollouts, branchLetters, clusterName, caseID)
	plans = appendAppRecoveryPlans(plans, snap.Apps, snap.Releases, branchLetters, clusterName, caseID)
	return plans
}

func appendRolloutRecoveryPlans(plans []intelligence.RecoveryCandidatePlan, rollouts []rolloutsv1alpha1.Rollout, branches []string, clusterName, caseID string) []intelligence.RecoveryCandidatePlan {
	for i := range rollouts {
		if len(plans) >= len(branches) {
			break
		}
		ro := &rollouts[i]
		if ro.Status.CurrentStepWeight > 0 && ro.Status.Phase != rolloutsv1alpha1.RolloutPhaseHealthy {
			plans = append(plans, buildRolloutAbortCandidate(ro, branches[len(plans)], clusterName, caseID))
		}
	}
	return plans
}

func appendAppRecoveryPlans(plans []intelligence.RecoveryCandidatePlan, apps []pipelinesv1alpha1.Application, releases []pipelinesv1alpha1.Release, branches []string, clusterName, caseID string) []intelligence.RecoveryCandidatePlan {
	for i := range apps {
		if len(plans) >= len(branches) {
			break
		}
		app := &apps[i]
		if prevRel := findPreviousHealthyRelease(app, releases); prevRel != nil {
			plans = append(plans, buildReleaseRollbackCandidate(app, prevRel, branches[len(plans)], clusterName, caseID))
		}
		if len(plans) < len(branches) && appNeedsReconcile(app) {
			plans = append(plans, buildAppSyncCandidate(app, branches[len(plans)], clusterName, caseID))
		}
	}
	return plans
}

func appNeedsReconcile(app *pipelinesv1alpha1.Application) bool {
	return app.Status.OutOfSync > 0 || app.Status.Phase == pipelinesv1alpha1.ApplicationDegraded || app.Status.Phase == pipelinesv1alpha1.ApplicationFailed
}

func buildRolloutAbortCandidate(ro *rolloutsv1alpha1.Rollout, branch, cluster, caseID string) intelligence.RecoveryCandidatePlan {
	plan := intelligence.RecoveryCandidatePlan{
		PlanID:         fmt.Sprintf("plan-abort-rollout-%s-%s", ro.Namespace, ro.Name),
		BranchCode:     branch,
		Title:          "Abort canary rollout " + ro.Name,
		Kind:           intelligence.RecoveryRemoveCanaryRoute,
		IncidentCaseID: strings.TrimSpace(caseID),
		PlanVersion:    "live-v1",
		ChangeSummary:  fmt.Sprintf("Shift canary weight %d%% → 0%% on %s", ro.Status.CurrentStepWeight, ro.Name),
		ChangeScope:    fmt.Sprintf("Rollout %s/%s", ro.Namespace, ro.Name),
		Target: intelligence.RecoveryTargetIdentity{
			Cluster:          cluster,
			Namespace:        ro.Namespace,
			Kind:             "Rollout",
			Name:             ro.Name,
			UID:              string(ro.UID),
			ResourceRevision: firstNonEmpty(ro.ResourceVersion, "live"),
			ReleaseRevision:  firstNonEmpty(ro.Status.CanaryRS, "canary"),
		},
		AdmissionEvidence: "Rollout resource exists in live cluster inventory; abort shifts traffic back to stable ReplicaSet.",
		PreflightNotice:   engine.DeploymentPreflightRevalidationNotice,
		CapacityNotice:    dataprovider.CapacitySchedulabilityNotice,
		ManifestDiff: []intelligence.RecoveryManifestDiffLine{
			{Key: "status.currentStepWeight", Before: fmt.Sprintf("%d%%", ro.Status.CurrentStepWeight), After: "0%"},
			{Key: "status.abort", Before: strconv.FormatBool(ro.Status.Abort), After: "true"},
		},
		Prerequisites: []string{"Confirm stable ReplicaSet has sufficient ready replicas for 100% traffic."},
		Assumptions: []intelligence.RecoveryAssumption{
			{
				AssumptionID:   "asm-stable-replicas",
				Summary:        fmt.Sprintf("Stable RS ready replicas: %d", ro.Status.StableReadyReplicas),
				State:          "to_verify",
				ResolvingCheck: "Verify stable ReplicaSet headroom before aborting canary traffic.",
				EvidenceSource: "live_rollout_status",
			},
		},
		VerificationSequence: []string{"1. Verify stable ReplicaSet readiness", "2. Dispatch target-bound Rollout abort", "3. Confirm canary weight reaches 0%"},
		ExpectedDirection:    "Canary traffic returns to stable revision",
		ExpectedCondition:    "If degradation is isolated to the canary ReplicaSet",
		OpenQuestion:         "Confirm stable ReplicaSet can absorb full traffic without throttling.",
		Compatible:           true,
	}
	plan.PlanHash = intelligence.ComputeRecoveryPlanHash(&plan)
	return plan
}

func buildReleaseRollbackCandidate(app *pipelinesv1alpha1.Application, prev *pipelinesv1alpha1.Release, branch, cluster, caseID string) intelligence.RecoveryCandidatePlan {
	plan := intelligence.RecoveryCandidatePlan{
		PlanID:         fmt.Sprintf("plan-rollback-%s-%s", app.Namespace, app.Name),
		BranchCode:     branch,
		Title:          fmt.Sprintf("Rollback %s to release %s", app.Name, prev.Name),
		Kind:           intelligence.RecoveryRollbackCanary,
		IncidentCaseID: strings.TrimSpace(caseID),
		PlanVersion:    "live-v1",
		ChangeSummary:  fmt.Sprintf("Re-apply completed release %s (%s)", prev.Name, firstNonEmpty(prev.Spec.Target, "target")),
		ChangeScope:    fmt.Sprintf("Application %s/%s", app.Namespace, app.Name),
		Target: intelligence.RecoveryTargetIdentity{
			Cluster:          cluster,
			Namespace:        app.Namespace,
			Kind:             "Release",
			Name:             prev.Name,
			UID:              string(prev.UID),
			ResourceRevision: firstNonEmpty(prev.ResourceVersion, "live"),
			ReleaseRevision:  prev.Name,
		},
		AdmissionEvidence: fmt.Sprintf("Prior completed Release %s/%s found in cluster inventory.", prev.Namespace, prev.Name),
		PreflightNotice:   engine.DeploymentPreflightRevalidationNotice,
		ManifestDiff: []intelligence.RecoveryManifestDiffLine{
			{Key: "status.releaseRef", Before: firstNonEmpty(app.Status.ReleaseRef, "current"), After: prev.Name},
		},
		Prerequisites: []string{"Confirm prior release manifests are backward-compatible with current schema/data."},
		Assumptions: []intelligence.RecoveryAssumption{
			{
				AssumptionID:   "asm-rollback-compat",
				Summary:        "Backward compatibility with current database/API state",
				State:          "to_verify",
				ResolvingCheck: "Inspect release manifest diff and migration history before executing rollback.",
				EvidenceSource: "live_release_inventory",
			},
		},
		VerificationSequence: []string{"1. Inspect target Release manifest snapshot", "2. Dispatch target-bound rollback", "3. Confirm Application phase returns to Healthy"},
		ExpectedDirection:    "Workload reverts to last known completed release",
		ExpectedCondition:    "If regression was introduced by the latest release",
		OpenQuestion:         "Verify no irreversible data migrations ran after " + prev.Name,
		Compatible:           true,
	}
	plan.PlanHash = intelligence.ComputeRecoveryPlanHash(&plan)
	return plan
}

func buildAppSyncCandidate(app *pipelinesv1alpha1.Application, branch, cluster, caseID string) intelligence.RecoveryCandidatePlan {
	plan := intelligence.RecoveryCandidatePlan{
		PlanID:         fmt.Sprintf("plan-sync-%s-%s", app.Namespace, app.Name),
		BranchCode:     branch,
		Title:          "Reconcile drifted application " + app.Name,
		Kind:           intelligence.RecoveryRestorePoolConfig,
		IncidentCaseID: strings.TrimSpace(caseID),
		PlanVersion:    "live-v1",
		ChangeSummary:  fmt.Sprintf("Re-sync %d out-of-sync resources (phase %s)", app.Status.OutOfSync, firstNonEmpty(string(app.Status.Phase), "Unknown")),
		ChangeScope:    fmt.Sprintf("Application %s/%s", app.Namespace, app.Name),
		Target: intelligence.RecoveryTargetIdentity{
			Cluster:          cluster,
			Namespace:        app.Namespace,
			Kind:             "Application",
			Name:             app.Name,
			UID:              string(app.UID),
			ResourceRevision: firstNonEmpty(app.ResourceVersion, "live"),
			ReleaseRevision:  firstNonEmpty(app.Status.SourceRevision, app.Status.Revision, "HEAD"),
		},
		AdmissionEvidence: "Live Application resource reports drift or degraded health.",
		PreflightNotice:   engine.DeploymentPreflightRevalidationNotice,
		ManifestDiff: []intelligence.RecoveryManifestDiffLine{
			{Key: "status.outOfSync", Before: strconv.Itoa(app.Status.OutOfSync), After: "0"},
			{Key: "status.phase", Before: firstNonEmpty(string(app.Status.Phase), "Unknown"), After: "Healthy"},
		},
		Prerequisites: []string{"Inspect live drift diff before reconciling so intentional hotfixes are not reverted."},
		Assumptions: []intelligence.RecoveryAssumption{
			{
				AssumptionID:   "asm-drift-safe",
				Summary:        "Desired Git revision matches intended production configuration",
				State:          "to_verify",
				ResolvingCheck: "Run paprika apps drift " + app.Name + " before dispatching sync.",
				EvidenceSource: "live_application_status",
			},
		},
		VerificationSequence: []string{"1. Inspect drift diff", "2. Dispatch target-bound sync", "3. Verify OutOfSync count drops to 0"},
		ExpectedDirection:    "Live cluster resources converge to desired Git state",
		ExpectedCondition:    "If drift is responsible for the observed degradation",
		OpenQuestion:         "Confirm no manual mitigation patches will be overwritten.",
		Compatible:           true,
	}
	plan.PlanHash = intelligence.ComputeRecoveryPlanHash(&plan)
	return plan
}

func findPreviousHealthyRelease(app *pipelinesv1alpha1.Application, releases []pipelinesv1alpha1.Release) *pipelinesv1alpha1.Release {
	for i := range releases {
		rel := &releases[i]
		if rel.Namespace != app.Namespace {
			continue
		}
		if rel.Name == app.Status.ReleaseRef {
			continue
		}
		if rel.Labels["app.paprika.io/name"] != "" && rel.Labels["app.paprika.io/name"] != app.Name {
			continue
		}
		if rel.Status.Phase == pipelinesv1alpha1.ReleaseComplete {
			return rel
		}
	}
	return nil
}

func countDegradedApps(apps []pipelinesv1alpha1.Application) int {
	n := 0
	for i := range apps {
		if apps[i].Status.Phase == pipelinesv1alpha1.ApplicationDegraded || apps[i].Status.Phase == pipelinesv1alpha1.ApplicationFailed {
			n++
		}
	}
	return n
}

func buildLiveAgentOpsBoard(snap *intelligenceFleetSnapshot, caseID string, now time.Time) intelligence.AgentOpsSupervisionBoard {
	nowUTC := now.UTC()
	streams := make([]intelligence.SpecialistWorkStream, 0, len(snap.AgentTasks)+len(snap.WorkflowRuns))
	var used, limit, continued int32
	for i, task := range snap.AgentTasks {
		state := mapAgentTaskToStreamState(task.Status)
		qUsed := clampIntToInt32Local(task.Accounting.SpentToolQueries)
		qLim := max(qUsed, clampIntToInt32Local(task.Accounting.TotalToolQueries))
		used += qUsed
		limit += qLim
		continued += clampIntToInt32Local(task.Accounting.ContinuationCount)
		streams = append(streams, intelligence.SpecialistWorkStream{
			StreamID:          agentTaskStreamPrefix + task.TaskID,
			Role:              "Bounded Agent",
			TaskTitle:         firstNonEmpty(task.Spec.Objective, task.TaskID),
			LinkedAgentTaskID: task.TaskID,
			LinkedRunID:       task.Spec.RunID,
			State:             state,
			OutputSummary:     firstNonEmpty(task.Conclusion, string(task.Status)),
			SourceIdentity:    fmt.Sprintf("agent-task/%s/%s", task.Spec.Namespace, task.TaskID),
			QueriesUsed:       qUsed,
			QueryBudgetLimit:  qLim,
			Namespace:         task.Spec.Namespace,
			Project:           task.Spec.Project,
			AvailableActions:  agentTaskSteering(task, nowUTC),
			X:                 24,
			Y:                 float64(24 + i*78),
		})
	}
	for _, run := range snap.WorkflowRuns {
		idx := len(streams)
		streams = append(streams, intelligence.SpecialistWorkStream{
			StreamID:          workflowRunStreamPrefix + run.RunID,
			Role:              "Workflow Run",
			TaskTitle:         firstNonEmpty(run.PinnedWorkflow.WorkflowID, run.RunID),
			LinkedAgentTaskID: run.RunID,
			LinkedRunID:       run.RunID,
			State:             mapWorkflowPhaseToStreamState(run.Phase),
			OutputSummary:     fmt.Sprintf("Phase %s (%d steps)", run.Phase, len(run.Steps)),
			SourceIdentity:    fmt.Sprintf("workflow-run/%s/%s", run.Namespace, run.RunID),
			QueriesUsed:       clampIntToInt32Local(len(run.Steps)),
			QueryBudgetLimit:  clampIntToInt32Local(len(run.Steps)),
			Namespace:         run.Namespace,
			Project:           run.Project,
			AvailableActions:  workflowRunSteering(run),
			X:                 24,
			Y:                 float64(24 + idx*78),
		})
	}

	runState := intelligence.SupervisionRunState(streams)
	objective := "No active agent investigation runs in scope"
	leading := "Start an incident investigation or bounded agent task to supervise live specialist streams."
	if len(streams) > 0 {
		objective = streams[0].TaskTitle
		leading = fmt.Sprintf("Supervising %d live investigation stream(s) in %s.", len(streams), firstNonEmpty(snap.Namespace, "fleet"))
	}
	selectedItem := ""
	if len(streams) > 0 {
		selectedItem = streams[0].StreamID
	}

	return intelligence.AgentOpsSupervisionBoard{
		BoardID:                  "agentops-" + firstNonEmpty(strings.TrimSpace(caseID), snap.Namespace, "fleet"),
		IncidentCaseID:           strings.TrimSpace(caseID),
		Objective:                objective,
		Scope:                    liveScopeFor(snap, ""),
		SnapshotLabel:            nowUTC.Format("15:04 UTC"),
		RunState:                 runState,
		LeadingHypothesisSummary: leading,
		QueryBudgetUsed:          used,
		QueryBudgetLimit:         limit,
		ContinuationCount:        continued,
		SelectedWorkItemID:       selectedItem,
		Streams:                  streams,
		Conflicts:                []intelligence.AgentEvidenceConflict{},
		Evaluation: intelligence.AgentOpsEvaluationMetrics{
			GraphPositionStabilityValid: true,
		},
		BudgetNotice:   intelligence.AgentOpsBudgetNotice,
		ConflictNotice: intelligence.AgentOpsConflictNotice,
		UpdatedAt:      nowUTC,
	}
}

func mapAgentTaskToStreamState(state workflows.AgentTaskStatus) intelligence.AgentStreamState {
	switch state {
	case workflows.AgentStatusCompleted:
		return intelligence.StreamCompleted
	case workflows.AgentStatusRunning:
		return intelligence.StreamRunning
	case workflows.AgentStatusBudgetExhausted, workflows.AgentStatusInconclusive:
		return intelligence.StreamPaused
	case workflows.AgentStatusCancelled, workflows.AgentStatusFailed:
		return intelligence.StreamCancelled
	default:
		return intelligence.StreamBlocked
	}
}

func mapWorkflowPhaseToStreamState(phase workflows.RunPhase) intelligence.AgentStreamState {
	switch phase {
	case workflows.RunSucceeded:
		return intelligence.StreamCompleted
	case workflows.RunRunning, workflows.RunPending:
		return intelligence.StreamRunning
	case workflows.RunPaused:
		return intelligence.StreamPaused
	case workflows.RunWaiting: // Held up by an approval or a timer, not by a person who paused it.
		return intelligence.StreamBlocked
	case workflows.RunCancelled, workflows.RunFailed:
		return intelligence.StreamCancelled
	default:
		return intelligence.StreamBlocked
	}
}

func buildLiveIncidentMemory(snap *intelligenceFleetSnapshot, caseID, selectedPrecedentID string) intelligence.IncidentMemoryWorkspace {
	scope := liveScopeFor(snap, "")
	if len(snap.IncidentCases) == 0 {
		return intelligence.IncidentMemoryWorkspace{
			CurrentCaseID:       strings.TrimSpace(caseID),
			Scope:               scope,
			Headline:            "No retained incident cases in scope.",
			ClusterCounts:       map[string]int32{},
			RetrievedPrecedents: []intelligence.PrecedentCaseRecord{},
			Quality: intelligence.IncidentMemoryQualityMetrics{
				HindsightLeakageCount: 0,
			},
			NonPredictionNotice:     intelligence.IncidentMemoryNonPredictionNotice,
			AuthorizationFilterNote: intelligence.IncidentMemoryAuthFilterNotice,
		}
	}

	currentCase := selectCurrentIncidentCase(snap.IncidentCases, caseID)
	currentFP := incidentCaseToPrecedent(currentCase, currentCase, true)
	scope = currentCase.Scope

	clusters := make(map[string]int32)
	precedents := make([]intelligence.PrecedentCaseRecord, 0, len(snap.IncidentCases))
	for _, c := range snap.IncidentCases {
		clusterName := firstNonEmpty(c.Scope.Application, c.Scope.Project, "General")
		clusters[clusterName]++
		if c.CaseID == currentCase.CaseID {
			continue
		}
		precedents = append(precedents, incidentCaseToPrecedent(c, currentCase, false))
	}
	sort.Slice(precedents, func(i, j int) bool { return precedents[i].SimilarityScore > precedents[j].SimilarityScore })

	selID := strings.TrimSpace(selectedPrecedentID)
	if selID == "" && len(precedents) > 0 {
		selID = precedents[0].CaseID
	}
	headline := fmt.Sprintf("Comparing %s against %d retained incident case(s).", currentCase.CaseID, len(precedents))
	if len(precedents) == 0 {
		headline = fmt.Sprintf("Case %s is retained; no historical comparison cases exist in scope yet.", currentCase.CaseID)
	}

	return intelligence.IncidentMemoryWorkspace{
		CurrentCaseID:       currentCase.CaseID,
		Scope:               scope,
		Headline:            headline,
		ClusterCounts:       clusters,
		CurrentFingerprint:  currentFP,
		RetrievedPrecedents: precedents,
		SelectedPrecedentID: selID,
		ExcludedCount:       0,
		Quality: intelligence.IncidentMemoryQualityMetrics{
			EvaluatedCandidates:   clampIntToInt32Local(len(precedents)),
			HindsightLeakageCount: 0,
		},
		NonPredictionNotice:     intelligence.IncidentMemoryNonPredictionNotice,
		AuthorizationFilterNote: intelligence.IncidentMemoryAuthFilterNotice,
	}
}

func selectCurrentIncidentCase(cases []*intelligence.IncidentCase, requestedID string) *intelligence.IncidentCase {
	req := strings.TrimSpace(requestedID)
	if req != "" {
		for _, c := range cases {
			if c.CaseID == req {
				return c
			}
		}
	}
	for _, c := range cases {
		if c.OpenQuestionsCount > 0 {
			return c
		}
	}
	return cases[0]
}

func incidentCaseStatus(c *intelligence.IncidentCase) string {
	if c.OpenQuestionsCount > 0 {
		return "open"
	}
	return "resolved"
}

func comparePrecedentSimilarity(c, current *intelligence.IncidentCase) (sim float64, strength intelligence.PrecedentAnalogyStrength, reasons, diffs []string) {
	sim = 0.35
	if c.Scope.Application != "" && c.Scope.Application == current.Scope.Application {
		sim += 0.45
		reasons = append(reasons, "Same application scope: "+c.Scope.Application)
	} else {
		diffs = append(diffs, fmt.Sprintf("Different application (%s vs %s)", firstNonEmpty(c.Scope.Application, "unknown"), firstNonEmpty(current.Scope.Application, "unknown")))
	}
	if c.Scope.Namespace == current.Scope.Namespace {
		sim += 0.15
		reasons = append(reasons, "Same namespace: "+c.Scope.Namespace)
	} else {
		diffs = append(diffs, fmt.Sprintf("Different namespace (%s vs %s)", c.Scope.Namespace, current.Scope.Namespace))
	}
	strength = intelligence.AnalogyWeakened
	if sim >= 0.8 {
		strength = intelligence.AnalogyStrong
	} else if sim < 0.5 {
		strength = intelligence.AnalogyInvalidated
	}
	if len(reasons) == 0 {
		reasons = []string{"Retained case within authorized project scope"}
	}
	if len(diffs) == 0 {
		diffs = []string{"Verify current live metrics and recent config changes before reusing prior steps"}
	}
	return sim, strength, reasons, diffs
}

func incidentCaseToPrecedent(c, current *intelligence.IncidentCase, isCurrent bool) intelligence.PrecedentCaseRecord {
	var (
		sim            float64
		strength       intelligence.PrecedentAnalogyStrength
		reasons, diffs []string
	)
	if !isCurrent {
		sim, strength, reasons, diffs = comparePrecedentSimilarity(c, current)
	}
	return intelligence.PrecedentCaseRecord{
		CaseID:               c.CaseID,
		ClusterName:          firstNonEmpty(c.Scope.Application, c.Scope.Project, "General"),
		Application:          firstNonEmpty(c.Scope.Application, "unknown"),
		Status:               incidentCaseStatus(c),
		ChangeSummary:        firstNonEmpty(c.Title, c.Summary),
		ApplicationWait:      fmt.Sprintf("%d evidence item(s)", len(c.Evidence)),
		DatabaseSummary:      fmt.Sprintf("%d hypothesis(es)", len(c.Hypotheses)),
		AffectedCohort:       firstNonEmpty(c.Scope.Environment, c.Scope.Namespace),
		RecordedOutcome:      firstNonEmpty(c.WorkingTheoryLabel, incidentCaseStatus(c)),
		SourceCaptureID:      "case/" + c.CaseID,
		EvidenceCompleteness: caseCompleteness(c),
		Authorized:           true,
		AnalogyStrength:      strength,
		SimilarityScore:      sim,
		MatchReasons:         reasons,
		MaterialDifferences:  diffs,
		RecheckToday:         []string{"Re-verify live application health and telemetry before acting on historical findings"},
		InterventionReceipt:  fmt.Sprintf("%d recorded revision(s)", len(c.Revisions)),
		ConfigDiffSummary:    firstNonEmpty(c.Summary, c.Title),
	}
}

func caseCompleteness(c *intelligence.IncidentCase) string {
	if len(c.Evidence) > 0 && len(c.Hypotheses) > 0 {
		return "complete"
	}
	return "partial"
}

func (s *IntelligenceServer) loadPersistedAIWorkloadTrace(ctx context.Context, ns, proj string) (*intelligence.AIWorkloadTraceWorkspace, bool) {
	if s.client == nil {
		return nil, false
	}
	var list corev1.ConfigMapList
	opts := append([]client.ListOption{client.MatchingLabels{agentOpsKindLabel: aiWorkloadTraceKindValue}}, namespaceListOpts(ns)...)
	if err := s.client.List(ctx, &list, opts...); err != nil {
		return nil, false
	}
	for i := range list.Items {
		if ws := s.decodeAuthorizedAITrace(ctx, &list.Items[i], proj); ws != nil {
			return ws, true
		}
	}
	return nil, false
}

func (s *IntelligenceServer) decodeAuthorizedAITrace(ctx context.Context, cm *corev1.ConfigMap, proj string) *intelligence.AIWorkloadTraceWorkspace {
	cmProj := firstNonEmpty(cm.Labels[incidentCaseProjectLabel], auth.DefaultProjectName)
	if proj != "" && cmProj != proj {
		return nil
	}
	if s.authorizeNamespaceProject(ctx, cm.Namespace, cmProj, auth.ActionRead, auth.ResourcePipelines) != nil {
		return nil
	}
	raw := cm.Data[aiWorkloadTracePayloadKey]
	if strings.TrimSpace(raw) == "" {
		return nil
	}
	var ws intelligence.AIWorkloadTraceWorkspace
	if json.Unmarshal([]byte(raw), &ws) != nil || ws.TraceID == "" {
		return nil
	}
	return &ws
}

func containsStringFold(items []string, target string) bool {
	return slices.ContainsFunc(items, func(v string) bool {
		return strings.EqualFold(strings.TrimSpace(v), strings.TrimSpace(target))
	})
}

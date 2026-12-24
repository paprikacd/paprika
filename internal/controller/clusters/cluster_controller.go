/*
Copyright 2026.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0

Unless required by applicable law or agreed to in writing, software
distributed under the License is distributed on an "AS IS" BASIS,
WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
See the License for the specific language governing permissions and
limitations under the License.
*/

package clusters

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"math"
	"sync"
	"time"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/metadata"
	"k8s.io/client-go/rest"
	"k8s.io/client-go/util/retry"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/builder"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/event"
	logf "sigs.k8s.io/controller-runtime/pkg/log"
	"sigs.k8s.io/controller-runtime/pkg/predicate"

	clustersv1alpha1 "github.com/benebsworth/paprika/api/clusters/v1alpha1"
	"github.com/benebsworth/paprika/internal/clusterconfig"
	"github.com/benebsworth/paprika/internal/clusterprovider"
	"github.com/benebsworth/paprika/internal/kube"
	"github.com/benebsworth/paprika/internal/metrics"
	"github.com/benebsworth/paprika/internal/observability"
)

// ClusterReconciler reconciles a Cluster object.
type ClusterReconciler struct {
	client     client.Client
	Scheme     *runtime.Scheme
	RESTConfig *rest.Config

	// clients holds one warm Kubernetes client per managed cluster, so a
	// health check reuses its connection pool instead of rebuilding one every
	// reconcile. Lazily created so existing construction sites keep working.
	clients     *kube.Clients
	clientsOnce sync.Once
}

// clientCache returns the shared per-cluster client cache, creating it once.
func (r *ClusterReconciler) clientCache() *kube.Clients {
	r.clientsOnce.Do(func() {
		if r.clients == nil {
			r.clients = kube.NewClients()
		}
	})
	return r.clients
}

// +kubebuilder:rbac:groups=clusters.paprika.io,resources=clusters,verbs=get;list;watch;create;update;patch;delete
// +kubebuilder:rbac:groups=clusters.paprika.io,resources=clusters/status,verbs=get;update;patch
// +kubebuilder:rbac:groups=clusters.paprika.io,resources=clusters/finalizers,verbs=update
// +kubebuilder:rbac:groups=core,resources=secrets,verbs=get;list;watch

// Reconcile performs a health/connectivity check for the Cluster.
func (r *ClusterReconciler) Reconcile(ctx context.Context, req ctrl.Request) (_ ctrl.Result, spanErr error) {
	ctx, endSpan := observability.ReconcileSpan(ctx, "Cluster", req)
	defer func() { endSpan(spanErr) }()

	log := logf.FromContext(ctx)

	var cluster clustersv1alpha1.Cluster
	if err := r.client.Get(ctx, req.NamespacedName, &cluster); err != nil {
		if k8sErr := client.IgnoreNotFound(err); k8sErr != nil {
			return ctrl.Result{}, fmt.Errorf("getting cluster: %w", k8sErr)
		}
		// The Cluster is gone; drop its client so the connections it held do
		// not outlive the object.
		r.clientCache().Forget(req.Namespace + "/" + req.Name)
		return ctrl.Result{}, nil
	}

	if cluster.Spec.Disabled {
		if cluster.Spec.Satellite != nil {
			return r.reconcileSatellite(ctx, req.NamespacedName)
		}
		return r.updatePhase(ctx, &cluster, clustersv1alpha1.ClusterPhaseDisabled, "Disabled", "cluster is disabled")
	}
	if cluster.Spec.Satellite != nil {
		return r.reconcileSatellite(ctx, req.NamespacedName)
	}

	cfg, err := r.buildConfig(ctx, &cluster)
	if err != nil {
		log.Error(err, "Failed to build cluster config", "cluster", cluster.Name)
		return r.updatePhase(ctx, &cluster, clustersv1alpha1.ClusterPhaseUnhealthy, "ConfigError", err.Error())
	}

	if cluster.Spec.Mode == clustersv1alpha1.ClusterModeAgent {
		return r.updatePhase(ctx, &cluster, clustersv1alpha1.ClusterPhasePending, "AwaitingAgent", "waiting for agent connection")
	}

	version, cli, healthCfg, checkErr := r.checkHealth(ctx, cfg, &cluster)
	if checkErr != nil {
		log.Error(checkErr, "Cluster health check failed", "cluster", cluster.Name)
		return r.updatePhase(ctx, &cluster, clustersv1alpha1.ClusterPhaseUnhealthy, "HealthCheckFailed", checkErr.Error())
	}

	cluster.Status.Version = version

	// Inventory and provider enrichment ride the health check: both read the
	// same connection, and a failure in either degrades its own status field
	// rather than the cluster's phase — a cluster whose nodes cannot be
	// listed is still a cluster deployments can reach.
	nodes, invErr := r.gatherInventory(ctx, cli, r.optionalMetadataClient(&cluster, healthCfg), &cluster)
	if invErr != nil {
		log.Error(invErr, "Cluster inventory gather failed", "cluster", cluster.Name)
		cluster.Status.Inventory = nil
	}
	cluster.Status.Provider = r.enrichProvider(ctx, &cluster, cfg, nodes)

	return r.updatePhase(ctx, &cluster, clustersv1alpha1.ClusterPhaseHealthy, "Ready", "cluster is reachable")
}

var (
	podsInventoryGVR       = schema.GroupVersionResource{Version: "v1", Resource: "pods"}
	namespacesInventoryGVR = schema.GroupVersionResource{Version: "v1", Resource: "namespaces"}
)

// gatherInventory lists the cluster's workload surface — nodes, pods,
// namespaces — and folds it into status.inventory. The nodes are returned
// alongside the inventory because provider detection and derived node pools
// read the same list; listing twice would double the cost of every check.
// When a PartialObjectMetadata client is available, pod and namespace counts
// are fetched as lightweight metadata lists instead of downloading full Pod
// specs and statuses (~30-50x less payload and GC pressure).
func (r *ClusterReconciler) gatherInventory(
	ctx context.Context,
	cli kubernetes.Interface,
	metaCli metadata.Interface,
	cluster *clustersv1alpha1.Cluster,
) ([]corev1.Node, error) {
	nodeList, err := cli.CoreV1().Nodes().List(ctx, metav1.ListOptions{ResourceVersion: "0"})
	if err != nil {
		return nil, fmt.Errorf("listing nodes: %w", err)
	}
	podCount, runningPodCount, err := countClusterPods(ctx, cli, metaCli)
	if err != nil {
		return nil, fmt.Errorf("listing pods: %w", err)
	}
	nsCount, err := countClusterNamespaces(ctx, cli, metaCli)
	if err != nil {
		return nil, fmt.Errorf("listing namespaces: %w", err)
	}

	inv := &clustersv1alpha1.ClusterInventory{
		NodeCount:       clampInt32(len(nodeList.Items)),
		PodCount:        clampInt32(podCount),
		RunningPodCount: clampInt32(runningPodCount),
		NamespaceCount:  clampInt32(nsCount),
	}
	regions, zones, kubelets := map[string]struct{}{}, map[string]struct{}{}, map[string]struct{}{}
	for i := range nodeList.Items {
		foldNodeIntoInventory(&nodeList.Items[i], inv, regions, zones, kubelets)
	}
	inv.Regions = sortedKeys(regions)
	inv.Zones = sortedKeys(zones)
	inv.KubeletVersions = sortedKeys(kubelets)

	cluster.Status.Inventory = inv
	return nodeList.Items, nil
}

const k8sTableAcceptHeader = "application/json;as=Table;v=v1;g=meta.k8s.io"

type k8sTableRowCount struct {
	Rows []json.RawMessage `json:"rows"`
}

func countClusterPods(ctx context.Context, cli kubernetes.Interface, metaCli metadata.Interface) (total, running int, err error) {
	if totalCount, runCount, ok := countClusterPodsFast(ctx, cli, metaCli); ok {
		return totalCount, runCount, nil
	}
	podList, err := cli.CoreV1().Pods("").List(ctx, metav1.ListOptions{ResourceVersion: "0"})
	if err != nil {
		return 0, 0, fmt.Errorf("listing pods: %w", err)
	}
	for i := range podList.Items {
		if podList.Items[i].Status.Phase == corev1.PodRunning {
			running++
		}
	}
	return len(podList.Items), running, nil
}

func countClusterPodsFast(ctx context.Context, cli kubernetes.Interface, metaCli metadata.Interface) (total, running int, ok bool) {
	if metaCli == nil {
		return 0, 0, false
	}
	totalCount, totalOK := countMetadataFast(ctx, metaCli, podsInventoryGVR)
	if !totalOK {
		return 0, 0, false
	}
	if runCount, tableOK := countPodsTableFast(ctx, cli); tableOK {
		return totalCount, runCount, true
	}
	runMeta, runErr := metaCli.Resource(podsInventoryGVR).List(ctx, metav1.ListOptions{
		FieldSelector:   "status.phase=Running",
		ResourceVersion: "0",
	})
	if runErr != nil {
		return 0, 0, false
	}
	return totalCount, len(runMeta.Items), true
}

// countPodsTableFast counts Running pods using the server-side Table projection
// with includeObject=None, omitting managedFields, labels, annotations, spec,
// and status (~100x smaller wire and Go allocation footprint than
// PartialObjectMetadata lists). Falls back cleanly on fake clients or servers
// that reject Table media types.
func countPodsTableFast(ctx context.Context, cli kubernetes.Interface) (int, bool) {
	if cli == nil || cli.CoreV1() == nil {
		return 0, false
	}
	restCli := cli.CoreV1().RESTClient()
	if restCli == nil {
		return 0, false
	}
	if rc, ok := restCli.(*rest.RESTClient); ok && rc == nil {
		return 0, false
	}
	raw, err := restCli.Get().
		AbsPath("/api/v1/pods").
		SetHeader("Accept", k8sTableAcceptHeader).
		Param("fieldSelector", "status.phase=Running").
		Param("resourceVersion", "0").
		Param("includeObject", "None").
		DoRaw(ctx)
	if err != nil || len(raw) == 0 {
		return 0, false
	}
	var tbl k8sTableRowCount
	if err := json.Unmarshal(raw, &tbl); err != nil || tbl.Rows == nil {
		return 0, false
	}
	return len(tbl.Rows), true
}

func countClusterNamespaces(ctx context.Context, cli kubernetes.Interface, metaCli metadata.Interface) (int, error) {
	if metaCli != nil {
		if totalCount, ok := countMetadataFast(ctx, metaCli, namespacesInventoryGVR); ok {
			return totalCount, nil
		}
	}
	nsList, err := cli.CoreV1().Namespaces().List(ctx, metav1.ListOptions{ResourceVersion: "0"})
	if err != nil {
		return 0, fmt.Errorf("listing namespaces: %w", err)
	}
	return len(nsList.Items), nil
}

// countMetadataFast counts cluster-wide objects using a Limit:1 metadata LIST
// when the API server reports RemainingItemCount, transferring one metadata
// envelope (~300 bytes) instead of the entire collection. ResourceVersion must
// stay empty on the paginated probe because Kubernetes ignores Limit when
// ResourceVersion="0" is served from the watch cache. Falls back to a watch-
// cache metadata LIST if pagination omits RemainingItemCount.
func countMetadataFast(ctx context.Context, metaCli metadata.Interface, gvr schema.GroupVersionResource) (int, bool) {
	page, err := metaCli.Resource(gvr).List(ctx, metav1.ListOptions{
		Limit: 1,
	})
	if err != nil {
		return 0, false
	}
	if page.Continue == "" {
		return len(page.Items), true
	}
	if page.RemainingItemCount != nil {
		return len(page.Items) + int(*page.RemainingItemCount), true
	}
	full, err := metaCli.Resource(gvr).List(ctx, metav1.ListOptions{ResourceVersion: "0"})
	if err != nil {
		return 0, false
	}
	return len(full.Items), true
}

// foldNodeIntoInventory accumulates one node's readiness and topology into
// the inventory being built.
func foldNodeIntoInventory(
	node *corev1.Node,
	inv *clustersv1alpha1.ClusterInventory,
	regions, zones, kubelets map[string]struct{},
) {
	for _, cond := range node.Status.Conditions {
		if cond.Type == corev1.NodeReady && cond.Status == corev1.ConditionTrue {
			inv.ReadyNodeCount++
		}
	}
	if region := node.Labels["topology.kubernetes.io/region"]; region != "" {
		regions[region] = struct{}{}
	}
	if zone := node.Labels["topology.kubernetes.io/zone"]; zone != "" {
		zones[zone] = struct{}{}
	}
	if node.Status.NodeInfo.KubeletVersion != "" {
		kubelets[node.Status.NodeInfo.KubeletVersion] = struct{}{}
	}
}

// clampInt32 bounds a count for the int32 status field — a cluster with more
// than 2^31 pods has bigger problems than this guard, but the conversion
// still must not wrap.
func clampInt32(n int) int32 {
	if n > math.MaxInt32 {
		return math.MaxInt32
	}
	return int32(n) //nolint:gosec // bounded above
}

// enrichProvider resolves the cluster's cloud provider and fills
// status.provider. Detection from node providerIDs always runs — a Cluster
// with no spec.provider still reports "vultr" and its node-label-derived
// pools — while the provider API call only happens when a credential can be
// resolved. The returned status is nil only when nothing could be resolved
// at all, which keeps an uninstrumented cluster free of a misleading entry.
func (r *ClusterReconciler) enrichProvider(
	ctx context.Context,
	cluster *clustersv1alpha1.Cluster,
	cfg *rest.Config,
	nodes []corev1.Node,
) *clustersv1alpha1.ClusterProviderStatus {
	spec := cluster.Spec.Provider
	providerType := clusterprovider.ResolveType(spec, nodes)
	if providerType == "" {
		return nil
	}

	status := &clustersv1alpha1.ClusterProviderStatus{
		Type:       providerType,
		NodePools:  clusterprovider.NodePoolsFromNodes(providerType, nodes),
		ObservedAt: &metav1.Time{Time: time.Now()},
	}

	creds, err := r.providerCredentials(ctx, cluster)
	if err != nil {
		status.State = clusterprovider.StateNotConfigured
		status.Reason = "provider credentials could not be read; check credentialsSecretRef"
		return status
	}

	provider, err := clusterprovider.New(providerType)
	if err != nil {
		status.State = clusterprovider.StateError
		status.Reason = "the resolved provider is not implemented in this build"
		return status
	}

	endpoint := cluster.Spec.Server
	if endpoint == "" && cfg != nil {
		endpoint = cfg.Host
	}
	details, err := provider.Describe(ctx, &clusterprovider.Request{
		ClusterID:      specClusterID(spec),
		Region:         specRegion(spec),
		Project:        specProject(spec),
		SubscriptionID: specSubscriptionID(spec),
		Endpoint:       endpoint,
		Credentials:    creds,
	})
	applyProviderOutcome(ctx, cluster, status, details, err)
	return status
}

// applyProviderOutcome folds one Describe result into the provider status.
// The reasons are fixed sentences rather than the error text: a provider
// error can carry endpoints, subscription IDs or credential fragments, none
// of which belong on a status field an MCP caller can read.
func applyProviderOutcome(
	ctx context.Context,
	cluster *clustersv1alpha1.Cluster,
	status *clustersv1alpha1.ClusterProviderStatus,
	details *clusterprovider.Details,
	err error,
) {
	switch {
	case err == nil:
		status.State = clusterprovider.StateOK
		status.ClusterID = details.ClusterID
		status.Region = details.Region
		if len(details.NodePools) > 0 {
			status.NodePools = mergePools(details.NodePools, status.NodePools)
		}
	case errors.Is(err, clusterprovider.ErrNotConfigured):
		status.State = clusterprovider.StateNotConfigured
		status.Reason = "provider detected; configure spec.provider credentials for full enrichment"
	case errors.Is(err, clusterprovider.ErrForbidden):
		status.State = clusterprovider.StateForbidden
		status.Reason = "the provider credential was refused; check the credential's permissions"
	case errors.Is(err, clusterprovider.ErrNotMatched):
		status.State = clusterprovider.StateNotAvailable
		status.Reason = "no managed cluster matched; set spec.provider.clusterId to the provider's identifier"
	default:
		logf.FromContext(ctx).Error(err, "Provider enrichment failed", "cluster", cluster.Name)
		status.State = clusterprovider.StateError
		status.Reason = "provider enrichment failed; see the controller logs"
	}
}

// mergePools fills figures the provider API does not report from the
// node-label-derived set. Some provider APIs report pool shape (plan,
// autoscaler bounds) without live figures — Vultr v2 returns count: null
// and no sizing at all — where the Kubernetes node list already knows the
// truth. A pool the provider reports that no node matches keeps its zeroes:
// that is real (provisioned but empty), not missing data.
func mergePools(
	reported []clustersv1alpha1.ClusterNodePool,
	derived []clustersv1alpha1.ClusterNodePool,
) []clustersv1alpha1.ClusterNodePool {
	byName := make(map[string]clustersv1alpha1.ClusterNodePool, len(derived))
	for _, p := range derived {
		byName[p.Name] = p
	}
	out := make([]clustersv1alpha1.ClusterNodePool, len(reported))
	for i, p := range reported {
		out[i] = p
		d, ok := byName[p.Name]
		if !ok {
			continue
		}
		if out[i].NodeCount == 0 {
			out[i].NodeCount = d.NodeCount
		}
		if out[i].AllocatableCPUMillis == 0 {
			out[i].AllocatableCPUMillis = d.AllocatableCPUMillis
		}
		if out[i].AllocatableMemoryBytes == 0 {
			out[i].AllocatableMemoryBytes = d.AllocatableMemoryBytes
		}
	}
	return out
}

// providerCredentials reads the credentialsSecretRef document. A nil ref is
// not an error — ambient identity (IRSA, workload identity) is a first-class
// auth pattern — it just means Describe gets no credential document.
func (r *ClusterReconciler) providerCredentials(
	ctx context.Context,
	cluster *clustersv1alpha1.Cluster,
) ([]byte, error) {
	ref := cluster.Spec.Provider
	if ref == nil || ref.CredentialsSecretRef == nil {
		return nil, nil
	}
	ns := ref.CredentialsSecretRef.Namespace
	if ns == "" {
		ns = cluster.Namespace
	}
	var secret corev1.Secret
	if err := r.client.Get(ctx, client.ObjectKey{Namespace: ns, Name: ref.CredentialsSecretRef.Name}, &secret); err != nil {
		return nil, fmt.Errorf("reading provider credentials secret: %w", err)
	}
	key := ref.CredentialsSecretRef.Key
	if key == "" {
		key = "credentials"
	}
	data, ok := secret.Data[key]
	if !ok {
		return nil, fmt.Errorf("provider credentials secret missing key %q", key)
	}
	return data, nil
}

func specClusterID(spec *clustersv1alpha1.ClusterProviderSpec) string {
	if spec == nil {
		return ""
	}
	return spec.ClusterID
}

func specRegion(spec *clustersv1alpha1.ClusterProviderSpec) string {
	if spec == nil {
		return ""
	}
	return spec.Region
}

func specProject(spec *clustersv1alpha1.ClusterProviderSpec) string {
	if spec == nil {
		return ""
	}
	return spec.Project
}

func specSubscriptionID(spec *clustersv1alpha1.ClusterProviderSpec) string {
	if spec == nil {
		return ""
	}
	return spec.SubscriptionID
}

func sortedKeys(set map[string]struct{}) []string {
	out := make([]string, 0, len(set))
	for k := range set {
		out = append(out, k)
	}
	for i := 1; i < len(out); i++ {
		for j := i; j > 0 && out[j] < out[j-1]; j-- {
			out[j], out[j-1] = out[j-1], out[j]
		}
	}
	return out
}

// buildConfig resolves the connection details for cluster. The mode-by-mode
// rules live in internal/clusterconfig because the console's capacity
// providers resolve the very same clusters and must not develop a second,
// slightly different idea of how a fleet cluster is reached.
func (r *ClusterReconciler) buildConfig(ctx context.Context, cluster *clustersv1alpha1.Cluster) (*rest.Config, error) {
	cfg, err := clusterconfig.ForCluster(ctx, r.client, cluster)
	if err != nil {
		return nil, fmt.Errorf("resolving cluster config: %w", err)
	}
	return cfg, nil
}

func (r *ClusterReconciler) checkHealth(ctx context.Context, cfg *rest.Config, cluster *clustersv1alpha1.Cluster) (string, kubernetes.Interface, *rest.Config, error) {
	if cfg == nil {
		return "", nil, nil, errors.New("no rest config for health check")
	}

	timeout := 10 * time.Second
	if cluster.Spec.HealthCheck != nil && cluster.Spec.HealthCheck.Timeout != "" {
		if d, err := time.ParseDuration(cluster.Spec.HealthCheck.Timeout); err == nil {
			timeout = d
		}
	}

	// Discovery's ServerVersion takes no context, so the deadline has to ride
	// on the config. The previous code derived a timeout context and then
	// discarded it, which meant the configured health-check timeout did
	// nothing at all.
	//
	// Discovery only ever touches built-in endpoints, so it can send and
	// receive protobuf; custom resources would need JSON requests.
	healthCfg := kube.RequestTimeout(kube.WithProtobufBothWays(cfg), timeout)

	// One client per cluster, reused across reconciles. Building a clientset
	// per health check discarded the connection pool every time, so each pass
	// paid a fresh TCP and TLS handshake against every managed cluster.
	cli, err := r.clientCache().For(clusterCacheKey(cluster), healthCfg)
	if err != nil {
		return "", nil, nil, fmt.Errorf("building kubernetes client: %w", err)
	}

	version, err := cli.Discovery().ServerVersion()
	if err != nil {
		return "", nil, nil, fmt.Errorf("discovering server version: %w", err)
	}
	return version.GitVersion, cli, healthCfg, nil
}

// clusterCacheKey identifies a cluster in the client cache. Namespace and name
// are stable for the object's lifetime; rotated credentials are handled by the
// cache's own fingerprinting, not by this key.
func clusterCacheKey(cluster *clustersv1alpha1.Cluster) string {
	return cluster.Namespace + "/" + cluster.Name
}

func (r *ClusterReconciler) optionalMetadataClient(cluster *clustersv1alpha1.Cluster, cfg *rest.Config) metadata.Interface {
	metaCli, err := r.clientCache().MetadataFor(clusterCacheKey(cluster), cfg)
	if err != nil {
		return nil
	}
	return metaCli
}

func (r *ClusterReconciler) updatePhase(ctx context.Context, cluster *clustersv1alpha1.Cluster, phase clustersv1alpha1.ClusterPhase, reason, message string) (ctrl.Result, error) {
	log := logf.FromContext(ctx)

	if cluster.Status.Phase != phase {
		cluster.Status.Phase = phase
	}
	cluster.Status.ObservedGeneration = cluster.Generation
	cluster.Status.LastHealthCheckTime = &metav1.Time{Time: time.Now()}

	meta.SetStatusCondition(&cluster.Status.Conditions, metav1.Condition{
		Type:               string(phase),
		Status:             metav1.ConditionTrue,
		ObservedGeneration: cluster.Generation,
		LastTransitionTime: metav1.Now(),
		Reason:             reason,
		Message:            message,
	})

	desiredStatus := cluster.Status.DeepCopy()
	if err := retry.RetryOnConflict(retry.DefaultRetry, func() error {
		var fresh clustersv1alpha1.Cluster
		if err := r.client.Get(ctx, types.NamespacedName{Name: cluster.Name, Namespace: cluster.Namespace}, &fresh); err != nil {
			return fmt.Errorf("fetching cluster for status update: %w", err)
		}
		base := fresh.DeepCopy()
		// Own only the fields the health check produces. The satellite reporter
		// writes status.satellite from another process on its own schedule, and
		// replacing the whole status rolled those observations back to whatever
		// this reconcile read at the start — which then forced the reporter into a
		// conflict retry whose backoff is measured in seconds once a registration
		// carries a large application list.
		fresh.Status.Phase = desiredStatus.Phase
		fresh.Status.ObservedGeneration = fresh.Generation
		fresh.Status.LastHealthCheckTime = desiredStatus.LastHealthCheckTime
		fresh.Status.Conditions = desiredStatus.Conditions
		fresh.Status.Inventory = desiredStatus.Inventory
		fresh.Status.Provider = desiredStatus.Provider
		fresh.Status.Version = desiredStatus.Version
		if err := r.client.Status().Patch(ctx, &fresh, client.MergeFrom(base)); err != nil {
			return fmt.Errorf("updating cluster status: %w", err)
		}
		return nil
	}); err != nil {
		log.Error(err, "Failed to update cluster status", "cluster", cluster.Name)
		return ctrl.Result{}, fmt.Errorf("patching cluster status: %w", err)
	}

	interval := 30 * time.Second
	if cluster.Spec.HealthCheck != nil && cluster.Spec.HealthCheck.Interval != "" {
		if d, err := time.ParseDuration(cluster.Spec.HealthCheck.Interval); err == nil {
			interval = d
		}
	}
	return ctrl.Result{RequeueAfter: interval}, nil
}

// SetupWithManager sets up the controller with the Manager.
// satelliteObservations is the scrape-time view of every satellite
// registration: how long ago it last reported and how much it reported.
func (r *ClusterReconciler) satelliteObservations(ctx context.Context) []metrics.SatelliteObservation {
	var list clustersv1alpha1.ClusterList
	if err := r.client.List(ctx, &list); err != nil {
		return nil
	}
	now := time.Now()
	out := make([]metrics.SatelliteObservation, 0, len(list.Items))
	for i := range list.Items {
		cluster := &list.Items[i]
		state := cluster.Status.Satellite
		if state == nil && cluster.Spec.Mode != clustersv1alpha1.ClusterModeAgent {
			continue
		}
		observation := metrics.SatelliteObservation{Namespace: cluster.Namespace, Name: cluster.Name}
		if state != nil {
			observation.Applications = int64(len(state.Applications))
			if state.LastSeen != nil {
				observation.HasReport = true
				observation.ReportAgeSeconds = now.Sub(state.LastSeen.Time).Seconds()
			}
		}
		out = append(out, observation)
	}
	return out
}

// clusterUpdateFilter suppresses observation-only status echoes written by
// ClusterReconciler itself (LastHealthCheckTime, Inventory, Phase, Conditions)
// so healthy clusters obey their configured RequeueAfter interval instead of
// spinning continuously, while waking immediately on spec/metadata/deletion
// edits or newly received satellite reports.
func clusterUpdateFilter() predicate.Predicate {
	return predicate.Funcs{
		UpdateFunc: func(e event.UpdateEvent) bool {
			if e.ObjectOld == nil || e.ObjectNew == nil {
				return true
			}
			if clusterMetaChanged(e.ObjectOld, e.ObjectNew) {
				return true
			}
			oldCluster, oldOK := e.ObjectOld.(*clustersv1alpha1.Cluster)
			newCluster, newOK := e.ObjectNew.(*clustersv1alpha1.Cluster)
			if !oldOK || !newOK {
				return true
			}
			return satelliteReportChanged(oldCluster.Status.Satellite, newCluster.Status.Satellite)
		},
	}
}

func clusterMetaChanged(oldObj, newObj client.Object) bool {
	if oldObj.GetGeneration() != newObj.GetGeneration() {
		return true
	}
	if !newObj.GetDeletionTimestamp().IsZero() && oldObj.GetDeletionTimestamp().IsZero() {
		return true
	}
	return !maps.Equal(oldObj.GetAnnotations(), newObj.GetAnnotations()) ||
		!maps.Equal(oldObj.GetLabels(), newObj.GetLabels())
}

func satelliteReportChanged(oldSat, newSat *clustersv1alpha1.SatelliteStatus) bool {
	if oldSat == nil || newSat == nil {
		return oldSat != newSat
	}
	if oldSat.Sequence != newSat.Sequence {
		return true
	}
	if oldSat.LastSeen == nil || newSat.LastSeen == nil {
		return oldSat.LastSeen != newSat.LastSeen
	}
	return !oldSat.LastSeen.Equal(newSat.LastSeen)
}

func (r *ClusterReconciler) SetupWithManager(mgr ctrl.Manager) error {
	r.client = mgr.GetClient()
	// Report freshness is what tells an operator a satellite went quiet: the
	// fleet view keeps serving the last accepted report, so nothing else in the
	// process knows how old it is.
	if _, err := metrics.RegisterSatelliteGauges(r.satelliteObservations); err != nil {
		return fmt.Errorf("register satellite gauges: %w", err)
	}
	err := ctrl.NewControllerManagedBy(mgr).
		For(&clustersv1alpha1.Cluster{}, builder.WithPredicates(clusterUpdateFilter())).
		Named("clusters-cluster").
		Complete(r)
	if err != nil {
		return fmt.Errorf("setting up cluster controller: %w", err)
	}
	return nil
}

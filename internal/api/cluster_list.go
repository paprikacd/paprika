package apiserver

import (
	"context"
	"sort"
	"strings"
	"sync"

	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"

	clustersv1alpha1 "github.com/benebsworth/paprika/api/clusters/v1alpha1"
	pipelinesv1alpha1 "github.com/benebsworth/paprika/api/pipelines/v1alpha1"
	"github.com/benebsworth/paprika/internal/api/auth"
	paprikav1 "github.com/benebsworth/paprika/internal/api/paprika/v1"
	"github.com/benebsworth/paprika/internal/clusterprovider"
	"github.com/benebsworth/paprika/internal/fleet"
)

// The cluster projection: the Cluster CRs this control plane knows about,
// rendered onto the console's Cluster message.
//
// It is a projection of two sources and nothing else. The Cluster object
// supplies identity and everything the operator declared or the cluster
// controller observed — mode, server, phase, conditions, version. The fleet
// snapshot supplies how many authorized applications point at it, which is
// also what decides whether a caller sees it at all. Nothing here is
// synthesised: a data class no collector has produced still reports
// NOT_CONFIGURED with a zero beside it, exactly as the stub did.

// clusterCapacityConcurrency bounds how many clusters a single ListClusters
// reads capacity for at once. Each read is a round trip to a different API
// server, so serialising a page of them would make one slow cluster the page's
// latency; letting all of them go at once would make one page a burst of
// connections across the whole fleet.
const clusterCapacityConcurrency = 8

// clusterReferences counts what points at one cluster from within the caller's
// authorized scope. Both counts are authorized counts: an application the
// caller cannot read is not counted, so the number on the card cannot be used
// to infer the existence of another tenant's workload.
type clusterReferences struct {
	applications uint64
	targets      uint64
}

// listAuthorizedClusters returns every cluster the caller may see, sorted by
// namespace then name so a cursor can resume at a stable position.
//
// A nil client is not an error: the API server can be built without one (the
// console stubs are), and an inventory that cannot be read is an empty
// inventory, not a failed request.
func (s *PaprikaServer) listAuthorizedClusters(
	ctx context.Context,
	snapshot *fleet.Snapshot,
	scope fleet.QueryScope,
	namespace *string,
	includeUnreferenced bool,
) ([]clustersv1alpha1.Cluster, map[fleet.ClusterKey]clusterReferences, error) {
	references := authorizedClusterReferences(snapshot, scope)
	if s.client == nil {
		return nil, references, nil
	}

	var list clustersv1alpha1.ClusterList
	options := make([]client.ListOption, 0, 1)
	if namespace != nil {
		options = append(options, client.InNamespace(*namespace))
	}
	if err := s.client.List(ctx, &list, options...); err != nil {
		return nil, nil, mapFleetError(err)
	}

	visible := make([]clustersv1alpha1.Cluster, 0, len(list.Items))
	for i := range list.Items {
		key := types.NamespacedName{Namespace: list.Items[i].Namespace, Name: list.Items[i].Name}
		if _, referenced := references[key]; !referenced && !includeUnreferenced {
			continue
		}
		visible = append(visible, list.Items[i])
	}
	sort.Slice(visible, func(i, j int) bool {
		if visible[i].Namespace != visible[j].Namespace {
			return visible[i].Namespace < visible[j].Namespace
		}
		return visible[i].Name < visible[j].Name
	})

	return visible, references, nil
}

// authorizedClusterReferences counts, per cluster, the applications and stage
// targets inside scope that deploy to it.
//
// The postings are walked rather than the application map because they are
// already keyed by cluster, and every candidate is checked against scope: the
// snapshot is shared by every caller, so its postings say what exists, never
// what this caller may see.
func authorizedClusterReferences(
	snapshot *fleet.Snapshot,
	scope fleet.QueryScope,
) map[fleet.ClusterKey]clusterReferences {
	references := make(map[fleet.ClusterKey]clusterReferences, len(snapshot.ByCluster))
	for key, ids := range snapshot.ByCluster {
		counted := clusterReferences{}
		for id := range ids {
			summary, known := snapshot.Applications[id]
			if !known {
				continue
			}
			if !scope.Authorizes(summary.Project, id.Name) {
				continue
			}
			counted.applications++
			for i := range summary.Targets {
				if summary.Targets[i].Cluster == key {
					counted.targets++
				}
			}
		}
		if counted.applications > 0 {
			references[key] = counted
		}
	}

	return references
}

// authorizedClusterReferenceFor counts authorized applications and targets for
// a single cluster key without scanning every cluster posting in the snapshot.
func authorizedClusterReferenceFor(
	snapshot *fleet.Snapshot,
	scope fleet.QueryScope,
	key fleet.ClusterKey,
) clusterReferences {
	ids := snapshot.ByCluster[key]
	if len(ids) == 0 {
		return clusterReferences{}
	}
	var counted clusterReferences
	for id := range ids {
		summary, known := snapshot.Applications[id]
		if !known || !scope.Authorizes(summary.Project, id.Name) {
			continue
		}
		counted.applications++
		for i := range summary.Targets {
			if summary.Targets[i].Cluster == key {
				counted.targets++
			}
		}
	}
	return counted
}

// clusterMessages projects one page of clusters, pairing each with the fleet
// summary and reference counts held under its own identity.
func clusterMessages(
	page []clustersv1alpha1.Cluster,
	snapshot *fleet.Snapshot,
	references map[fleet.ClusterKey]clusterReferences,
) []*paprikav1.Cluster {
	messages := make([]*paprikav1.Cluster, 0, len(page))
	for i := range page {
		key := types.NamespacedName{Namespace: page[i].Namespace, Name: page[i].Name}
		messages = append(messages, clusterMessage(&page[i], snapshot.Clusters[key], references[key]))
	}

	return messages
}

// clusterMessage projects one Cluster onto the wire.
//
// It starts from the degraded shape and fills in only what has actually been
// observed, so a field this control plane does not collect keeps the state the
// stub gave it rather than acquiring a plausible-looking zero. Capacity is left
// to the caller: it is the one class that costs a round trip per cluster.
func clusterMessage(
	cluster *clustersv1alpha1.Cluster,
	summary fleet.ClusterSummary,
	references clusterReferences,
) *paprikav1.Cluster {
	message := notConfiguredCluster(cluster.Namespace, cluster.Name)
	message.DisplayName = cluster.Spec.DisplayName
	message.Mode = clusterModeMessage(cluster.Spec.Mode)
	message.Server = cluster.Spec.Server
	message.ServiceAccount = cluster.Spec.ServiceAccount
	message.Labels = cluster.Spec.Labels
	message.Disabled = cluster.Spec.Disabled
	message.Phase = clusterPhaseMessage(cluster.Status.Phase)
	// Connection comes from the fleet index rather than being re-derived here:
	// it is the same reachability every other fleet view reports, so a cluster
	// card and the fleet map cannot disagree about whether a cluster is up.
	message.Connection = fleetConnectionToProto(summary.Connection)
	message.KubernetesVersion = cluster.Status.Version
	message.ObservedGeneration = cluster.Status.ObservedGeneration
	// Only a recorded time is reported: an unset timestamp must stay 0 rather
	// than becoming the Unix epoch, which reads as a real date.
	if !cluster.CreationTimestamp.IsZero() {
		message.CreatedAtUnixMs = cluster.CreationTimestamp.UnixMilli()
	}
	if cluster.Status.LastHealthCheckTime != nil {
		message.LastHealthCheckUnixMs = cluster.Status.LastHealthCheckTime.UnixMilli()
	}
	message.Conditions = convertConditions(cluster.Status.Conditions)
	message.ApplicationCount = references.applications
	message.TargetCount = references.targets
	if cluster.Spec.HealthCheck != nil {
		message.HealthCheckInterval = cluster.Spec.HealthCheck.Interval
		message.HealthCheckTimeout = cluster.Spec.HealthCheck.Timeout
	}
	message.Inventory = clusterInventoryMessage(cluster.Status.Inventory)
	if cluster.Spec.Satellite != nil && summary.Connection != fleet.ConnectionStateHealthy {
		message.Inventory.State = paprikav1.DataState_DATA_STATE_NOT_AVAILABLE
		message.Inventory.UnavailableReason = "satellite inventory is unavailable until reporting resumes"
	}
	message.Provider = clusterProviderMessage(cluster.Status.Provider)
	message.ManagementPolicies = managementPolicyStrings(cluster)
	message.Satellite = satelliteStatusMessage(cluster.Status.Satellite)

	return message
}

// managementPolicyStrings reports the ceiling the control plane will enforce,
// with "*" expanded so a client never has to interpret the wildcard itself.
func managementPolicyStrings(cluster *clustersv1alpha1.Cluster) []string {
	effective := pipelinesv1alpha1.IntersectManagementPolicies(
		cluster.Spec.ManagementPolicies, pipelinesv1alpha1.DefaultManagementPolicies())
	policies := make([]string, 0, len(effective))
	for _, policy := range effective {
		policies = append(policies, string(policy))
	}
	return policies
}

// satelliteStatusMessage projects the satellite block. Nil means the cluster
// has no satellite at all, which differs from a satellite that has never
// reported: that is a message with empty state, not an absent one.
func satelliteStatusMessage(state *clustersv1alpha1.SatelliteStatus) *paprikav1.ClusterSatellite {
	if state == nil {
		return nil
	}
	message := &paprikav1.ClusterSatellite{
		OperatingState:    string(state.OperatingState),
		ActiveOverrides:   uint32(max(state.ActiveOverrides, 0)),
		EffectivePolicies: managementPolicyNames(state.EffectivePolicies),
	}
	if state.LastSeen != nil {
		message.LastSeenUnixMs = state.LastSeen.UnixMilli()
	}
	if state.AutonomousSince != nil {
		message.AutonomousSinceUnixMs = state.AutonomousSince.UnixMilli()
	}
	return message
}

func managementPolicyNames(policies []pipelinesv1alpha1.ManagementPolicy) []string {
	names := make([]string, 0, len(policies))
	for _, policy := range policies {
		names = append(names, string(policy))
	}
	return names
}

// clusterInventoryMessage projects the controller-gathered inventory onto the
// wire. A nil inventory is one the controller has never produced — it keeps
// the stub's NOT_CONFIGURED shape rather than reporting zeroed counts that
// would read as a measured empty cluster.
func clusterInventoryMessage(inv *clustersv1alpha1.ClusterInventory) *paprikav1.ClusterInventory {
	if inv == nil {
		return notConfiguredClusterInventory()
	}
	return &paprikav1.ClusterInventory{
		State:           paprikav1.DataState_DATA_STATE_OK,
		NodeCount:       uint32(max(inv.NodeCount, 0)),
		ReadyNodeCount:  uint32(max(inv.ReadyNodeCount, 0)),
		PodCount:        uint32(max(inv.PodCount, 0)),
		RunningPodCount: uint32(max(inv.RunningPodCount, 0)),
		NamespaceCount:  uint32(max(inv.NamespaceCount, 0)),
		Regions:         inv.Regions,
		Zones:           inv.Zones,
		KubeletVersions: inv.KubeletVersions,
	}
}

func notConfiguredClusterInventory() *paprikav1.ClusterInventory {
	return &paprikav1.ClusterInventory{
		State:             paprikav1.DataState_DATA_STATE_NOT_CONFIGURED,
		Regions:           []string{},
		Zones:             []string{},
		KubeletVersions:   []string{},
		UnavailableReason: clusterInventoryUnavailableReason,
	}
}

// clusterProviderMessage projects status.provider onto the wire. The CRD's
// state strings are the data-provider vocabulary spelt out, so the mapping
// is a switch rather than a cast — a new state is a compile-time decision
// here, not a silently mistranslated one.
func clusterProviderMessage(status *clustersv1alpha1.ClusterProviderStatus) *paprikav1.ClusterProvider {
	if status == nil {
		return nil
	}
	message := &paprikav1.ClusterProvider{
		Type:              status.Type,
		ProviderClusterId: status.ClusterID,
		Region:            status.Region,
		UnavailableReason: status.Reason,
	}
	switch status.State {
	case clusterprovider.StateOK:
		message.State = paprikav1.DataState_DATA_STATE_OK
	case clusterprovider.StateNotConfigured:
		message.State = paprikav1.DataState_DATA_STATE_NOT_CONFIGURED
	case clusterprovider.StateNotAvailable:
		message.State = paprikav1.DataState_DATA_STATE_NOT_AVAILABLE
	case clusterprovider.StateError:
		message.State = paprikav1.DataState_DATA_STATE_ERROR
	case clusterprovider.StateForbidden:
		message.State = paprikav1.DataState_DATA_STATE_FORBIDDEN
	default:
		message.State = paprikav1.DataState_DATA_STATE_UNSPECIFIED
	}
	if status.ObservedAt != nil {
		message.ObservedAtUnixMs = status.ObservedAt.UnixMilli()
	}
	pools := make([]*paprikav1.ClusterNodePool, 0, len(status.NodePools))
	for i := range status.NodePools {
		pool := &status.NodePools[i]
		pools = append(pools, &paprikav1.ClusterNodePool{
			Name:                   pool.Name,
			NodeCount:              uint32(max(pool.NodeCount, 0)),
			MachineType:            pool.MachineType,
			MinNodes:               uint32(max(pool.MinNodes, 0)),
			MaxNodes:               uint32(max(pool.MaxNodes, 0)),
			AutoScaled:             pool.AutoScaled,
			AllocatableCpuMillis:   max(pool.AllocatableCPUMillis, 0),
			AllocatableMemoryBytes: max(pool.AllocatableMemoryBytes, 0),
		})
	}
	message.NodePools = pools
	return message
}

// clusterModeMessage maps the CRD's mode onto the wire enum. Spelled out rather
// than cast so a new mode is a compile-time concern here, not a silently
// mistranslated one.
func clusterModeMessage(mode clustersv1alpha1.ClusterMode) paprikav1.ClusterMode {
	switch mode {
	case clustersv1alpha1.ClusterModeInCluster:
		return paprikav1.ClusterMode_CLUSTER_MODE_IN_CLUSTER
	case clustersv1alpha1.ClusterModeDirect:
		return paprikav1.ClusterMode_CLUSTER_MODE_DIRECT
	case clustersv1alpha1.ClusterModeAgent:
		return paprikav1.ClusterMode_CLUSTER_MODE_AGENT
	default:
		return paprikav1.ClusterMode_CLUSTER_MODE_UNSPECIFIED
	}
}

// clusterPhaseMessage maps the CRD's phase onto the wire enum. An empty phase
// means the cluster controller has not reported one yet, which is UNSPECIFIED
// rather than any particular health.
func clusterPhaseMessage(phase clustersv1alpha1.ClusterPhase) paprikav1.ClusterPhase {
	switch phase {
	case clustersv1alpha1.ClusterPhasePending:
		return paprikav1.ClusterPhase_CLUSTER_PHASE_PENDING
	case clustersv1alpha1.ClusterPhaseHealthy:
		return paprikav1.ClusterPhase_CLUSTER_PHASE_HEALTHY
	case clustersv1alpha1.ClusterPhaseUnhealthy:
		return paprikav1.ClusterPhase_CLUSTER_PHASE_UNHEALTHY
	case clustersv1alpha1.ClusterPhaseDisabled:
		return paprikav1.ClusterPhase_CLUSTER_PHASE_DISABLED
	default:
		return paprikav1.ClusterPhase_CLUSTER_PHASE_UNSPECIFIED
	}
}

// attachClusterCapacity fills in the capacity meter for every cluster on a
// page, through the same providers and the same resolution GetCluster uses.
//
// One deadline covers the whole page rather than each cluster separately, so a
// fleet of unreachable clusters costs one capacity timeout instead of one per
// cluster. A cluster the budget did not reach reports its own non-OK state,
// which is a state the console already renders.
func (s *PaprikaServer) attachClusterCapacity(ctx context.Context, clusters []*paprikav1.Cluster) {
	readCtx, cancel := context.WithTimeout(ctx, capacityReadTimeout)
	defer cancel()

	slots := make(chan struct{}, clusterCapacityConcurrency)
	var group sync.WaitGroup
	for i := range clusters {
		cluster := clusters[i]
		slots <- struct{}{}
		group.Go(func() {
			defer func() { <-slots }()
			cluster.Capacity = s.clusterCapacity(readCtx, cluster.Identity.Namespace, cluster.Identity.Name)
		})
	}
	group.Wait()
}

// pageClusters returns the slice of clusters starting after cursor, and the
// cursor a caller resumes with.
//
// The cursor is the "<namespace>/<name>" of the last cluster served, and
// resuming means seeking to the first identity strictly after it. That survives
// a cluster being registered or removed between pages — which a positional
// cursor would not — and it addresses nothing the caller was not just shown.
func pageClusters(
	clusters []clustersv1alpha1.Cluster,
	cursor string,
	pageSize uint32,
) (page []clustersv1alpha1.Cluster, nextCursor string) {
	start := 0
	if cursor != "" {
		namespace, name, _ := strings.Cut(cursor, "/")
		start = sort.Search(len(clusters), func(i int) bool {
			return clusterSortsAfter(&clusters[i], namespace, name)
		})
	}

	end := start + int(pageSize)
	if end >= len(clusters) {
		return clusters[start:], ""
	}

	return clusters[start:end], clusterCursor(&clusters[end-1])
}

func clusterCursor(cluster *clustersv1alpha1.Cluster) string {
	return cluster.Namespace + "/" + cluster.Name
}

// clusterSortsAfter reports whether cluster comes strictly after the identity a
// cursor names, in the (namespace, name) order the page is sorted in.
//
// The comparison is on the pair, not on the joined cursor string, because the
// two orders disagree: '-' sorts before '/', so "tenant-b/a" precedes
// "tenant/a" as a string while its cluster follows in namespace order. Seeking
// with a comparison that disagrees with the sort would skip or repeat rows at
// exactly the page boundary, which is the hardest place to notice it.
func clusterSortsAfter(cluster *clustersv1alpha1.Cluster, namespace, name string) bool {
	if cluster.Namespace != namespace {
		return cluster.Namespace > namespace
	}

	return cluster.Name > name
}

// authorizeUnreferencedClusters gates include_unreferenced, which reveals
// clusters no application the caller can read deploys to.
//
// That is an inventory of the install rather than a view of the caller's own
// workloads, so it is an admin read. With no authorizer configured there is no
// tenancy boundary to cross and the flag is simply honoured.
func (s *PaprikaServer) authorizeUnreferencedClusters(
	ctx context.Context,
	namespace *string,
	requested bool,
) error {
	if !requested || s.authorizer == nil {
		return nil
	}
	principal := auth.PrincipalFromContext(ctx)
	if principal == nil {
		return mapFleetError(auth.ErrUnauthorized)
	}
	scoped := ""
	if namespace != nil {
		scoped = *namespace
	}
	err := s.authorizer.Authorize(
		ctx, principal, auth.ActionAdmin, auth.ResourceApplications, scoped, "",
	)
	if err != nil {
		return mapFleetError(err)
	}

	return nil
}

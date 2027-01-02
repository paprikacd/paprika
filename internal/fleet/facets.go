package fleet

import (
	"sort"

	"k8s.io/apimachinery/pkg/types"
)

// FacetDimension identifies one self-excluding filter dimension.
type FacetDimension uint8

const (
	FacetDimensionUnspecified FacetDimension = 0
	FacetDimensionProject     FacetDimension = 1
	FacetDimensionNamespace   FacetDimension = 2
	FacetDimensionCluster     FacetDimension = 3
	FacetDimensionStage       FacetDimension = 4
	FacetDimensionHealth      FacetDimension = 5
	FacetDimensionSync        FacetDimension = 6
	FacetDimensionRelease     FacetDimension = 7
	FacetDimensionRollout     FacetDimension = 8
	FacetDimensionSourceType  FacetDimension = 9
)

// FacetBucket uses Object for namespaced project/Cluster identities and Value
// for canonical scalar values. Dimension determines which key form is valid.
type FacetBucket struct {
	Dimension FacetDimension
	Object    types.NamespacedName
	Value     string
	Label     string
	Count     uint64
}

// Facets returns positive buckets in fixed dimension/key order. Authorization
// and name search are evaluated once before any aggregate is calculated; each
// dimension then applies every active filter except its own.
func (s *Snapshot) Facets(
	scope QueryScope,
	//nolint:gocritic // Public query methods consistently accept an immutable value object.
	filter ApplicationFilter,
	search string,
) ([]FacetBucket, error) {
	normalizedSearch, err := NormalizeSearch(search)
	if err != nil {
		return nil, err
	}
	searched, err := s.authorizedSelection(scope, normalizedSearch, false)
	if err != nil {
		return nil, err
	}
	normalized := filter.Normalized()
	filtered := s.applyNormalizedFilter(searched.selection, &normalized)
	return s.facetsFromSelection(searched.selection, filtered, &normalized), nil
}

// singlePassFacetCounts holds all 9 facet accumulators computed in one scan
// over the fully-filtered selection for every dimension whose own filter is
// empty.
type singlePassFacetCounts struct {
	projects   map[types.NamespacedName]uint64
	namespaces map[string]uint64
	clusters   map[types.NamespacedName]uint64
	stages     map[string]uint64
	health     [7]uint64
	sync       [4]uint64
	release    [10]uint64
	rollout    [9]uint64
	sourceType [7]uint64
}

type facetPassFlags struct {
	project   bool
	namespace bool
	cluster   bool
	stage     bool
}

func newFacetPassFlags(filter *ApplicationFilter) facetPassFlags {
	return facetPassFlags{
		project:   len(filter.Projects) == 0,
		namespace: len(filter.Namespaces) == 0,
		cluster:   len(filter.Clusters) == 0,
		stage:     len(filter.Stages) == 0,
	}
}

func (s *Snapshot) initFacetPassCounts(flags *facetPassFlags) singlePassFacetCounts {
	var acc singlePassFacetCounts
	if flags.project {
		acc.projects = make(map[types.NamespacedName]uint64, len(s.ByProject))
	}
	if flags.namespace {
		acc.namespaces = make(map[string]uint64, len(s.ByNamespace))
	}
	if flags.cluster {
		acc.clusters = make(map[types.NamespacedName]uint64, len(s.ByCluster))
	}
	if flags.stage {
		acc.stages = make(map[string]uint64, len(s.ByStage))
	}
	return acc
}

func accumulateFacetIdentity(
	acc *singlePassFacetCounts,
	flags *facetPassFlags,
	id types.NamespacedName,
	app *ApplicationSummary,
	seenClusters map[ClusterKey]struct{},
	seenStages map[string]struct{},
) (nextClusters map[ClusterKey]struct{}, nextStages map[string]struct{}) {
	if flags.project && app.Project != (ProjectKey{}) {
		acc.projects[app.Project]++
	}
	if flags.namespace && id.Namespace != "" {
		acc.namespaces[id.Namespace]++
	}
	nextClusters = seenClusters
	if flags.cluster {
		nextClusters = accumulateAppClusters(acc.clusters, seenClusters, app.Targets)
	}
	nextStages = seenStages
	if flags.stage {
		nextStages = accumulateAppStages(acc.stages, seenStages, app.Targets)
	}
	return nextClusters, nextStages
}

func accumulateFacetEnums(acc *singlePassFacetCounts, app *ApplicationSummary) {
	if int(app.Health) < len(acc.health) {
		acc.health[app.Health]++
	}
	if int(app.Sync) < len(acc.sync) {
		acc.sync[app.Sync]++
	}
	if int(app.ReleaseState) < len(acc.release) {
		acc.release[app.ReleaseState]++
	}
	if int(app.RolloutState) < len(acc.rollout) {
		acc.rollout[app.RolloutState]++
	}
	if int(app.SourceType) < len(acc.sourceType) {
		acc.sourceType[app.SourceType]++
	}
}

func (s *Snapshot) collectUnfilteredFacetPass(filtered idSelection, filter *ApplicationFilter) singlePassFacetCounts {
	flags := newFacetPassFlags(filter)
	acc := s.initFacetPassCounts(&flags)
	var seenClusters map[ClusterKey]struct{}
	var seenStages map[string]struct{}

	filtered.forEach(s, func(id types.NamespacedName) {
		app := s.Applications[id]
		seenClusters, seenStages = accumulateFacetIdentity(&acc, &flags, id, &app, seenClusters, seenStages)
		accumulateFacetEnums(&acc, &app)
	})
	return acc
}

func (s *Snapshot) facetsFromSelection(searched, filtered idSelection, filter *ApplicationFilter) []FacetBucket {
	acc := s.collectUnfilteredFacetPass(filtered, filter)
	buckets := make([]FacetBucket, 0, len(acc.projects)+len(acc.namespaces)+len(acc.clusters)+len(acc.stages)+16)

	buckets = append(buckets, s.resolveProjectFacets(searched, filter, acc.projects)...)
	buckets = append(buckets, s.resolveNamespaceFacets(searched, filter, acc.namespaces)...)
	buckets = append(buckets, s.resolveClusterFacets(searched, filter, acc.clusters)...)
	buckets = append(buckets, s.resolveStageFacets(searched, filter, acc.stages)...)
	buckets = s.appendEnumFacets(buckets, searched, filter, &acc)
	return buckets
}

func (s *Snapshot) resolveProjectFacets(
	searched idSelection,
	filter *ApplicationFilter,
	precomputed map[types.NamespacedName]uint64,
) []FacetBucket {
	if len(filter.Projects) == 0 {
		return objectFacetBuckets(FacetDimensionProject, precomputed, projectFacetLabel)
	}
	return s.projectFacetBuckets(s.facetCandidates(searched, filter, FacetDimensionProject))
}

func projectFacetLabel(key types.NamespacedName) string { return key.Name }

func (s *Snapshot) resolveNamespaceFacets(
	searched idSelection,
	filter *ApplicationFilter,
	precomputed map[string]uint64,
) []FacetBucket {
	if len(filter.Namespaces) == 0 {
		return scalarBuckets(FacetDimensionNamespace, precomputed)
	}
	return s.namespaceFacetBuckets(s.facetCandidates(searched, filter, FacetDimensionNamespace))
}

func (s *Snapshot) resolveClusterFacets(
	searched idSelection,
	filter *ApplicationFilter,
	precomputed map[types.NamespacedName]uint64,
) []FacetBucket {
	if len(filter.Clusters) == 0 {
		return objectFacetBuckets(FacetDimensionCluster, precomputed, s.clusterLabel)
	}
	return s.clusterFacetBuckets(s.facetCandidates(searched, filter, FacetDimensionCluster))
}

func (s *Snapshot) resolveStageFacets(
	searched idSelection,
	filter *ApplicationFilter,
	precomputed map[string]uint64,
) []FacetBucket {
	if len(filter.Stages) == 0 {
		return scalarBuckets(FacetDimensionStage, precomputed)
	}
	return s.stageFacetBuckets(s.facetCandidates(searched, filter, FacetDimensionStage))
}

func (s *Snapshot) appendEnumFacets(
	buckets []FacetBucket,
	searched idSelection,
	filter *ApplicationFilter,
	acc *singlePassFacetCounts,
) []FacetBucket {
	healthCounts := acc.health
	if len(filter.Health) > 0 {
		healthCounts = s.countHealthFacets(s.facetCandidates(searched, filter, FacetDimensionHealth))
	}
	buckets = appendOrderedHealthFacets(buckets, &healthCounts)

	syncCounts := acc.sync
	if len(filter.Sync) > 0 {
		syncCounts = s.countSyncFacets(s.facetCandidates(searched, filter, FacetDimensionSync))
	}
	buckets = appendOrderedSyncFacets(buckets, &syncCounts)

	releaseCounts := acc.release
	if len(filter.ReleaseStates) > 0 {
		releaseCounts = s.countReleaseFacets(s.facetCandidates(searched, filter, FacetDimensionRelease))
	}
	buckets = appendOrderedReleaseFacets(buckets, &releaseCounts)

	rolloutCounts := acc.rollout
	if len(filter.RolloutStates) > 0 {
		rolloutCounts = s.countRolloutFacets(s.facetCandidates(searched, filter, FacetDimensionRollout))
	}
	buckets = appendOrderedRolloutFacets(buckets, &rolloutCounts)

	sourceCounts := acc.sourceType
	if len(filter.SourceTypes) > 0 {
		sourceCounts = s.countSourceTypeFacets(s.facetCandidates(searched, filter, FacetDimensionSourceType))
	}
	return appendOrderedSourceTypeFacets(buckets, &sourceCounts)
}

func (s *Snapshot) facetCandidates(base idSelection, filter *ApplicationFilter, own FacetDimension) idSelection {
	sel := base
	if own != FacetDimensionProject {
		sel = intersectSelection(sel, s.ByProject, filter.Projects)
	}
	if own != FacetDimensionNamespace {
		sel = intersectSelection(sel, s.ByNamespace, filter.Namespaces)
	}
	if own != FacetDimensionCluster {
		sel = intersectSelection(sel, s.ByCluster, filter.Clusters)
	}
	if own != FacetDimensionStage {
		sel = intersectSelection(sel, s.ByStage, filter.Stages)
	}
	return s.facetStateCandidates(sel, filter, own)
}

func (s *Snapshot) facetStateCandidates(base idSelection, filter *ApplicationFilter, own FacetDimension) idSelection {
	sel := base
	if own != FacetDimensionHealth {
		sel = intersectSelection(sel, s.ByHealth, filter.Health)
	}
	if own != FacetDimensionSync {
		sel = intersectSelection(sel, s.BySync, filter.Sync)
	}
	if own != FacetDimensionRelease {
		sel = intersectSelection(sel, s.ByRelease, filter.ReleaseStates)
	}
	if own != FacetDimensionRollout {
		sel = intersectSelection(sel, s.ByRollout, filter.RolloutStates)
	}
	if own != FacetDimensionSourceType {
		sel = intersectSelection(sel, s.BySourceType, filter.SourceTypes)
	}
	return sel
}

func (s *Snapshot) projectFacetBuckets(sel idSelection) []FacetBucket {
	counts := make(map[types.NamespacedName]uint64, len(s.ByProject))
	sel.forEach(s, func(id types.NamespacedName) {
		project := s.Applications[id].Project
		if project != (ProjectKey{}) {
			counts[project]++
		}
	})
	return objectFacetBuckets(FacetDimensionProject, counts, projectFacetLabel)
}

func (s *Snapshot) namespaceFacetBuckets(sel idSelection) []FacetBucket {
	counts := make(map[string]uint64, len(s.ByNamespace))
	sel.forEach(s, func(id types.NamespacedName) {
		if id.Namespace != "" {
			counts[id.Namespace]++
		}
	})
	return scalarBuckets(FacetDimensionNamespace, counts)
}

func (s *Snapshot) clusterFacetBuckets(sel idSelection) []FacetBucket {
	counts := make(map[types.NamespacedName]uint64, len(s.ByCluster))
	var seen map[ClusterKey]struct{}
	sel.forEach(s, func(id types.NamespacedName) {
		seen = accumulateAppClusters(counts, seen, s.Applications[id].Targets)
	})
	return objectFacetBuckets(FacetDimensionCluster, counts, s.clusterLabel)
}

func accumulateAppClusters(
	counts map[types.NamespacedName]uint64,
	seen map[ClusterKey]struct{},
	targets []StageTargetSummary,
) map[ClusterKey]struct{} {
	switch len(targets) {
	case 0:
		return seen
	case 1:
		if targets[0].Cluster != (ClusterKey{}) {
			counts[targets[0].Cluster]++
		}
		return seen
	default:
		if seen == nil {
			seen = make(map[ClusterKey]struct{}, len(targets))
		} else {
			clear(seen)
		}
		for i := range targets {
			if targets[i].Cluster != (ClusterKey{}) {
				seen[targets[i].Cluster] = struct{}{}
			}
		}
		for cluster := range seen {
			counts[cluster]++
		}
		return seen
	}
}

func (s *Snapshot) clusterLabel(key types.NamespacedName) string {
	if label := s.Clusters[key].DisplayName; label != "" {
		return label
	}
	return key.Name
}

func (s *Snapshot) stageFacetBuckets(sel idSelection) []FacetBucket {
	counts := make(map[string]uint64, len(s.ByStage))
	var seen map[string]struct{}
	sel.forEach(s, func(id types.NamespacedName) {
		seen = accumulateAppStages(counts, seen, s.Applications[id].Targets)
	})
	return scalarBuckets(FacetDimensionStage, counts)
}

func accumulateAppStages(
	counts map[string]uint64,
	seen map[string]struct{},
	targets []StageTargetSummary,
) map[string]struct{} {
	switch len(targets) {
	case 0:
		return seen
	case 1:
		if targets[0].Stage != "" {
			counts[targets[0].Stage]++
		}
		return seen
	default:
		if seen == nil {
			seen = make(map[string]struct{}, len(targets))
		} else {
			clear(seen)
		}
		for i := range targets {
			if targets[i].Stage != "" {
				seen[targets[i].Stage] = struct{}{}
			}
		}
		for stage := range seen {
			counts[stage]++
		}
		return seen
	}
}

func (s *Snapshot) countHealthFacets(sel idSelection) [7]uint64 {
	var counts [7]uint64
	sel.forEach(s, func(id types.NamespacedName) {
		if v := s.Applications[id].Health; int(v) < len(counts) {
			counts[v]++
		}
	})
	return counts
}

func (s *Snapshot) countSyncFacets(sel idSelection) [4]uint64 {
	var counts [4]uint64
	sel.forEach(s, func(id types.NamespacedName) {
		if v := s.Applications[id].Sync; int(v) < len(counts) {
			counts[v]++
		}
	})
	return counts
}

func (s *Snapshot) countReleaseFacets(sel idSelection) [10]uint64 {
	var counts [10]uint64
	sel.forEach(s, func(id types.NamespacedName) {
		if v := s.Applications[id].ReleaseState; int(v) < len(counts) {
			counts[v]++
		}
	})
	return counts
}

func (s *Snapshot) countRolloutFacets(sel idSelection) [9]uint64 {
	var counts [9]uint64
	sel.forEach(s, func(id types.NamespacedName) {
		if v := s.Applications[id].RolloutState; int(v) < len(counts) {
			counts[v]++
		}
	})
	return counts
}

func (s *Snapshot) countSourceTypeFacets(sel idSelection) [7]uint64 {
	var counts [7]uint64
	sel.forEach(s, func(id types.NamespacedName) {
		if v := s.Applications[id].SourceType; int(v) < len(counts) {
			counts[v]++
		}
	})
	return counts
}

// Pre-sorted enum orders matching sort.Strings on each dimension's canonical
// value so enum facets emit deterministically with zero maps or sorting.
var (
	orderedHealthFacetOrder = [...]Health{
		HealthDegraded, HealthFailed, HealthHealthy, HealthMissing, HealthProgressing, HealthUnknown,
	}
	orderedSyncFacetOrder = [...]SyncState{
		SyncStateOutOfSync, SyncStateSynced, SyncStateUnknown,
	}
	orderedReleaseFacetOrder = [...]ReleaseState{
		ReleaseStateAwaitingApproval, ReleaseStateCanarying, ReleaseStateComplete, ReleaseStateFailed,
		ReleaseStatePending, ReleaseStatePromoting, ReleaseStateRolledBack, ReleaseStateSuperseded, ReleaseStateVerifying,
	}
	orderedRolloutFacetOrder = [...]RolloutState{
		RolloutStateAborted, RolloutStateDegraded, RolloutStateFailed, RolloutStateHealthy,
		RolloutStatePaused, RolloutStatePending, RolloutStateProgressing, RolloutStateRolledBack,
	}
	orderedSourceTypeFacetOrder = [...]SourceType{
		SourceTypeGit, SourceTypeHelm, SourceTypeInline, SourceTypeKustomize, SourceTypeOCI, SourceTypeS3,
	}
)

func appendOrderedHealthFacets(buckets []FacetBucket, counts *[7]uint64) []FacetBucket {
	for _, value := range orderedHealthFacetOrder {
		if count := counts[value]; count > 0 {
			label := canonicalHealth(value)
			buckets = append(buckets, FacetBucket{Dimension: FacetDimensionHealth, Value: label, Label: label, Count: count})
		}
	}
	return buckets
}

func appendOrderedSyncFacets(buckets []FacetBucket, counts *[4]uint64) []FacetBucket {
	for _, value := range orderedSyncFacetOrder {
		if count := counts[value]; count > 0 {
			label := canonicalSync(value)
			buckets = append(buckets, FacetBucket{Dimension: FacetDimensionSync, Value: label, Label: label, Count: count})
		}
	}
	return buckets
}

func appendOrderedReleaseFacets(buckets []FacetBucket, counts *[10]uint64) []FacetBucket {
	for _, value := range orderedReleaseFacetOrder {
		if count := counts[value]; count > 0 {
			label := canonicalRelease(value)
			buckets = append(buckets, FacetBucket{Dimension: FacetDimensionRelease, Value: label, Label: label, Count: count})
		}
	}
	return buckets
}

func appendOrderedRolloutFacets(buckets []FacetBucket, counts *[9]uint64) []FacetBucket {
	for _, value := range orderedRolloutFacetOrder {
		if count := counts[value]; count > 0 {
			label := canonicalRollout(value)
			buckets = append(buckets, FacetBucket{Dimension: FacetDimensionRollout, Value: label, Label: label, Count: count})
		}
	}
	return buckets
}

func appendOrderedSourceTypeFacets(buckets []FacetBucket, counts *[7]uint64) []FacetBucket {
	for _, value := range orderedSourceTypeFacetOrder {
		if count := counts[value]; count > 0 {
			label := canonicalSourceType(value)
			buckets = append(buckets, FacetBucket{Dimension: FacetDimensionSourceType, Value: label, Label: label, Count: count})
		}
	}
	return buckets
}

func objectFacetBuckets(
	dimension FacetDimension,
	counts map[types.NamespacedName]uint64,
	label func(types.NamespacedName) string,
) []FacetBucket {
	keys := make([]types.NamespacedName, 0, len(counts))
	for key := range counts {
		keys = append(keys, key)
	}
	keys = sortedUniqueObjectKeys(keys)
	buckets := make([]FacetBucket, 0, len(keys))
	for _, key := range keys {
		buckets = append(buckets, FacetBucket{
			Dimension: dimension,
			Object:    key,
			Label:     label(key),
			Count:     counts[key],
		})
	}
	return buckets
}

func scalarBuckets(dimension FacetDimension, counts map[string]uint64) []FacetBucket {
	keys := make([]string, 0, len(counts))
	for key := range counts {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	buckets := make([]FacetBucket, 0, len(keys))
	for _, key := range keys {
		buckets = append(buckets, FacetBucket{
			Dimension: dimension,
			Value:     key,
			Label:     key,
			Count:     counts[key],
		})
	}
	return buckets
}

func canonicalHealth(value Health) string {
	switch value {
	case HealthHealthy:
		return "healthy"
	case HealthProgressing:
		return "progressing"
	case HealthDegraded:
		return "degraded"
	case HealthFailed:
		return "failed"
	case HealthUnknown:
		return "unknown"
	case HealthMissing:
		return "missing"
	case HealthUnspecified:
		return ""
	default:
		return ""
	}
}

func canonicalSync(value SyncState) string {
	switch value {
	case SyncStateSynced:
		return "synced"
	case SyncStateOutOfSync:
		return "out_of_sync"
	case SyncStateUnknown:
		return "unknown"
	case SyncStateUnspecified:
		return ""
	default:
		return ""
	}
}

var canonicalReleaseValues = [...]string{
	ReleaseStateUnspecified:      "",
	ReleaseStatePending:          "pending",
	ReleaseStatePromoting:        "promoting",
	ReleaseStateCanarying:        "canarying",
	ReleaseStateVerifying:        "verifying",
	ReleaseStateComplete:         "complete",
	ReleaseStateFailed:           "failed",
	ReleaseStateRolledBack:       "rolled_back",
	ReleaseStateSuperseded:       "superseded",
	ReleaseStateAwaitingApproval: "awaiting_approval",
}

func canonicalRelease(value ReleaseState) string {
	if int(value) >= len(canonicalReleaseValues) {
		return ""
	}
	return canonicalReleaseValues[value]
}

var canonicalRolloutValues = [...]string{
	RolloutStateUnspecified: "",
	RolloutStatePending:     "pending",
	RolloutStateProgressing: "progressing",
	RolloutStatePaused:      "paused",
	RolloutStateHealthy:     "healthy",
	RolloutStateDegraded:    "degraded",
	RolloutStateFailed:      "failed",
	RolloutStateRolledBack:  "rolled_back",
	RolloutStateAborted:     "aborted",
}

func canonicalRollout(value RolloutState) string {
	if int(value) >= len(canonicalRolloutValues) {
		return ""
	}
	return canonicalRolloutValues[value]
}

func canonicalSourceType(value SourceType) string {
	switch value {
	case SourceTypeGit:
		return "git"
	case SourceTypeHelm:
		return "helm"
	case SourceTypeKustomize:
		return "kustomize"
	case SourceTypeS3:
		return "s3"
	case SourceTypeOCI:
		return "oci"
	case SourceTypeInline:
		return "inline"
	case SourceTypeUnspecified:
		return ""
	default:
		return ""
	}
}

package fleet

import (
	"fmt"
	"testing"

	"github.com/stretchr/testify/require"
	"k8s.io/apimachinery/pkg/types"
)

func buildFleetPerfSnapshot(tb testing.TB, count int) (*Snapshot, QueryScope) {
	tb.Helper()
	builder := NewSnapshot(1)
	scope := QueryScope{Projects: make(ProjectSet)}
	healths := []Health{HealthHealthy, HealthProgressing, HealthDegraded, HealthFailed}
	syncs := []SyncState{SyncStateSynced, SyncStateOutOfSync, SyncStateUnknown}
	releases := []ReleaseState{ReleaseStateComplete, ReleaseStatePromoting, ReleaseStateFailed, ReleaseStateAwaitingApproval}
	rollouts := []RolloutState{RolloutStateHealthy, RolloutStateProgressing, RolloutStatePaused, RolloutStateDegraded}
	sources := []SourceType{SourceTypeGit, SourceTypeHelm, SourceTypeOCI}

	for i := range count {
		ns := fmt.Sprintf("ns-%02d", i%10)
		proj := ProjectKey{Namespace: ns, Name: fmt.Sprintf("proj-%02d", i%5)}
		scope.Projects[proj] = struct{}{}
		id := types.NamespacedName{Namespace: ns, Name: fmt.Sprintf("app-%04d", i)}
		stage := fmt.Sprintf("stage-%d", i%3)
		cluster := ClusterKey{Namespace: "paprika-system", Name: fmt.Sprintf("cluster-%d", i%4)}
		h := healths[i%len(healths)]
		sy := syncs[i%len(syncs)]
		rel := releases[i%len(releases)]
		ro := rollouts[i%len(rollouts)]
		src := sources[i%len(sources)]

		summary := ApplicationSummary{
			Identity:      id,
			Project:       proj,
			Health:        h,
			Sync:          sy,
			ReleaseState:  rel,
			RolloutState:  ro,
			SourceType:    src,
			ResourceCount: uint32(5 + i%20),
			Targets: []StageTargetSummary{
				{StableID: fmt.Sprintf("%s/%s:%s", ns, id.Name, stage), Stage: stage, Cluster: cluster, Health: h},
			},
		}
		builder.Applications[id] = summary
		addPosting(builder.ByProject, proj, id)
		addPosting(builder.ByNamespace, ns, id)
		addPosting(builder.ByCluster, cluster, id)
		addPosting(builder.ByStage, stage, id)
		addPosting(builder.ByHealth, h, id)
		addPosting(builder.BySync, sy, id)
		addPosting(builder.ByRelease, rel, id)
		addPosting(builder.ByRollout, ro, id)
		addPosting(builder.BySourceType, src, id)
	}
	builder.rebuildSearchIndex()
	return builder, scope
}

func addPosting[K comparable](index map[K]IDSet, key K, id types.NamespacedName) {
	set := index[key]
	if set == nil {
		set = make(IDSet)
		index[key] = set
	}
	set[id] = struct{}{}
}

func TestSinglePassFacetsMatchesFilteredDimensions(t *testing.T) {
	t.Parallel()

	snap, scope := buildFleetPerfSnapshot(t, 200)
	filter := ApplicationFilter{
		Namespaces: []string{"ns-00", "ns-01"},
		Health:     []Health{HealthDegraded, HealthFailed},
	}

	facets, err := snap.Facets(scope, filter, "")
	require.NoError(t, err)
	require.NotEmpty(t, facets)

	// Self-excluding Health facet must include Healthy & Progressing counts
	// within ns-00 and ns-01, while filtered Project/Sync dimensions only count
	// Degraded+Failed apps in ns-00 and ns-01.
	var healthTotal, syncTotal uint64
	for _, b := range facets {
		if b.Dimension == FacetDimensionHealth {
			healthTotal += b.Count
		} else if b.Dimension == FacetDimensionSync {
			syncTotal += b.Count
		}
	}
	require.Equal(t, uint64(40), healthTotal)
	require.Equal(t, uint64(20), syncTotal)
}

func BenchmarkSnapshotQueryMatrixUncached(b *testing.B) {
	snap, scope := buildFleetPerfSnapshot(b, 1000)
	query := FleetMatrixQuery{
		RowGroup:    GroupDimensionProject,
		ColumnGroup: GroupDimensionStage,
		SizeMetric:  SizeMetricResourceCount,
	}
	filter := query.Filter.Normalized()
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		mat, err := snap.queryMatrixUncached(scope, &query, &filter, "", SizeMetricResourceCount, nil)
		if err != nil || mat.Total != 1000 {
			b.Fatalf("queryMatrixUncached failed: total=%d err=%v", mat.Total, err)
		}
	}
}

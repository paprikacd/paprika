package fleet

import (
	"fmt"
	"sync"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestSnapshotQueryCacheHitsIsolatesTenantsAndClones(t *testing.T) {
	projectA := ProjectKey{Namespace: "apps", Name: "alpha"}
	projectB := ProjectKey{Namespace: "apps", Name: "beta"}
	index := NewIndex()
	require.NoError(t, index.Install(paginationSnapshot(1,
		paginationApplication("apps", "checkout", projectA),
		paginationApplication("apps", "billing", projectB),
	)))
	snapshot := requireSnapshot(t, index)

	scopeA := QueryScope{
		Projects: ProjectSet{projectA: {}},
		CapabilitiesByProject: map[ProjectKey]CapabilitySet{
			projectA: {CapabilityApplicationSync: {}},
		},
	}
	scopeAReadOnly := QueryScope{
		Projects: ProjectSet{projectA: {}},
	}
	scopeB := QueryScope{
		Projects: ProjectSet{projectB: {}},
	}

	page1, err := snapshot.QueryApplications(scopeA, ApplicationQuery{}, "")
	require.NoError(t, err)
	require.Len(t, page1.Applications, 1)
	require.Equal(t, "checkout", page1.Applications[0].Summary.Identity.Name)
	require.Equal(t, []Capability{CapabilityApplicationSync}, page1.Applications[0].Capabilities)
	require.Equal(t, 1, snapshot.queryCache.len())

	// Mutating the returned page must not corrupt cached entries.
	page1.Applications[0].Summary.Identity.Name = "corrupted"
	page1.Applications[0].Capabilities[0] = CapabilityReleaseRollback
	if len(page1.Facets) > 0 {
		page1.Facets[0].Label = "corrupted"
	}

	page2, err := snapshot.QueryApplications(scopeA, ApplicationQuery{}, "")
	require.NoError(t, err)
	require.Equal(t, "checkout", page2.Applications[0].Summary.Identity.Name)
	require.Equal(t, []Capability{CapabilityApplicationSync}, page2.Applications[0].Capabilities)
	require.Equal(t, 1, snapshot.queryCache.len())

	// Different capabilities in the same project must not share an application page entry.
	pageRO, err := snapshot.QueryApplications(scopeAReadOnly, ApplicationQuery{}, "")
	require.NoError(t, err)
	require.Empty(t, pageRO.Applications[0].Capabilities)
	require.Equal(t, 2, snapshot.queryCache.len())

	// Different project scope must never leak projectA applications.
	pageB, err := snapshot.QueryApplications(scopeB, ApplicationQuery{}, "")
	require.NoError(t, err)
	require.Len(t, pageB.Applications, 1)
	require.Equal(t, "billing", pageB.Applications[0].Summary.Identity.Name)
	require.Equal(t, 3, snapshot.queryCache.len())
}

func TestSnapshotQueryCacheBypassesClosureLimits(t *testing.T) {
	project := ProjectKey{Namespace: "apps", Name: "alpha"}
	index := NewIndex()
	require.NoError(t, index.Install(paginationSnapshot(1,
		paginationApplication("apps", "checkout", project),
		paginationApplication("apps", "worker", project),
	)))
	snapshot := requireSnapshot(t, index)

	onlyCheckout := QueryScope{
		Projects: ProjectSet{project: {}},
		Limits: map[ProjectKey]ApplicationLimit{
			project: {Visible: func(name string) bool { return name == "checkout" }},
		},
	}
	onlyWorker := QueryScope{
		Projects: ProjectSet{project: {}},
		Limits: map[ProjectKey]ApplicationLimit{
			project: {Visible: func(name string) bool { return name == "worker" }},
		},
	}

	pageCheckout, err := snapshot.QueryApplications(onlyCheckout, ApplicationQuery{}, "")
	require.NoError(t, err)
	require.Len(t, pageCheckout.Applications, 1)
	require.Equal(t, "checkout", pageCheckout.Applications[0].Summary.Identity.Name)

	pageWorker, err := snapshot.QueryApplications(onlyWorker, ApplicationQuery{}, "")
	require.NoError(t, err)
	require.Len(t, pageWorker.Applications, 1)
	require.Equal(t, "worker", pageWorker.Applications[0].Summary.Identity.Name)
	require.Equal(t, 0, snapshot.queryCache.len())
}

func TestSnapshotQueryCacheInvalidatesAcrossEditsAndBoundsSize(t *testing.T) {
	project := ProjectKey{Namespace: "apps", Name: "alpha"}
	index := NewIndex()
	require.NoError(t, index.Install(paginationSnapshot(1,
		paginationApplication("apps", "checkout", project),
	)))
	base := requireSnapshot(t, index)
	scope := QueryScope{Projects: ProjectSet{project: {}}}

	baseMap, err := base.QueryMap(scope, FleetMapQuery{}, nil)
	require.NoError(t, err)
	require.Equal(t, uint64(1), baseMap.Total)
	require.Equal(t, 1, base.queryCache.len())

	baseMatrix, err := base.QueryMatrix(scope, FleetMatrixQuery{
		RowGroup:    GroupDimensionProject,
		ColumnGroup: GroupDimensionHealth,
	}, nil)
	require.NoError(t, err)
	require.Equal(t, uint64(1), baseMatrix.Total)
	require.Equal(t, 2, base.queryCache.len())

	// Copy-on-write snapshot editing must allocate a fresh empty query cache.
	editor := newSnapshotEditor(base)
	added := paginationApplication("apps", "worker", project)
	editor.upsertApplication(&added)
	next := editor.next
	next.Generation = 2
	require.Equal(t, 0, next.queryCache.len())

	nextMap, err := next.QueryMap(scope, FleetMapQuery{}, nil)
	require.NoError(t, err)
	require.Equal(t, uint64(2), nextMap.Total)

	// Bound check: inserting more than maxEntries never grows beyond maxEntries.
	bounded := newSnapshotQueryCache(4)
	base.queryCache = bounded
	for idx := range 12 {
		_, qErr := base.QueryApplications(scope, ApplicationQuery{Search: fmt.Sprintf("q-%d", idx)}, "")
		require.NoError(t, qErr)
	}
	require.Equal(t, 4, bounded.len())
}

func TestSnapshotQueryCacheConcurrentReadsAreRaceFree(t *testing.T) {
	project := ProjectKey{Namespace: "apps", Name: "alpha"}
	index := NewIndex()
	require.NoError(t, index.Install(paginationSnapshot(1,
		paginationApplication("apps", "checkout", project),
		paginationApplication("apps", "worker", project),
	)))
	snapshot := requireSnapshot(t, index)
	scope := QueryScope{Projects: ProjectSet{project: {}}}

	var wg sync.WaitGroup
	for worker := range 8 {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			for iter := range 25 {
				page, err := snapshot.QueryApplications(scope, ApplicationQuery{
					PageSize: uint32(1 + (id+iter)%2),
				}, "")
				require.NoError(t, err)
				require.NotEmpty(t, page.Applications)

				fMap, err := snapshot.QueryMap(scope, FleetMapQuery{}, nil)
				require.NoError(t, err)
				require.Equal(t, uint64(2), fMap.Total)

				matrix, err := snapshot.QueryMatrix(scope, FleetMatrixQuery{
					RowGroup:    GroupDimensionProject,
					ColumnGroup: GroupDimensionHealth,
				}, nil)
				require.NoError(t, err)
				require.Equal(t, uint64(2), matrix.Total)
			}
		}(worker)
	}
	wg.Wait()
}

func benchmarkFleetSnapshot(b *testing.B, appCount int) (*Snapshot, QueryScope) {
	b.Helper()
	projects := make([]ProjectKey, 20)
	projectSet := make(ProjectSet, len(projects))
	for i := range projects {
		p := ProjectKey{Namespace: fmt.Sprintf("ns-%d", i%5), Name: fmt.Sprintf("proj-%d", i)}
		projects[i] = p
		projectSet[p] = struct{}{}
	}
	apps := make([]ApplicationSummary, appCount)
	for i := range apps {
		p := projects[i%len(projects)]
		apps[i] = paginationApplication(p.Namespace, fmt.Sprintf("service-%04d", i), p)
	}
	index := NewIndex()
	if err := index.Install(paginationSnapshot(1, apps...)); err != nil {
		b.Fatal(err)
	}
	snap, err := index.LoadSnapshot()
	if err != nil {
		b.Fatal(err)
	}
	return snap, QueryScope{Projects: projectSet}
}

func BenchmarkSnapshotQueryApplicationsUncached(b *testing.B) {
	snapshot, scope := benchmarkFleetSnapshot(b, 2000)
	snapshot.queryCache = nil
	query := ApplicationQuery{Sort: SortFieldImpact, Direction: SortDirectionDesc, PageSize: 60}

	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		page, err := snapshot.QueryApplications(scope, query, "")
		if err != nil || len(page.Applications) == 0 {
			b.Fatalf("unexpected query result: len=%d err=%v", len(page.Applications), err)
		}
	}
}

func BenchmarkSnapshotQueryApplicationsCached(b *testing.B) {
	snapshot, scope := benchmarkFleetSnapshot(b, 2000)
	query := ApplicationQuery{Sort: SortFieldImpact, Direction: SortDirectionDesc, PageSize: 60}

	// Warm cache once.
	if _, err := snapshot.QueryApplications(scope, query, ""); err != nil {
		b.Fatal(err)
	}

	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		page, err := snapshot.QueryApplications(scope, query, "")
		if err != nil || len(page.Applications) == 0 {
			b.Fatalf("unexpected query result: len=%d err=%v", len(page.Applications), err)
		}
	}
}

func BenchmarkSnapshotQueryMapUncached(b *testing.B) {
	snapshot, scope := benchmarkFleetSnapshot(b, 2000)
	snapshot.queryCache = nil
	query := FleetMapQuery{Group: GroupDimensionProject}

	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		result, err := snapshot.QueryMap(scope, query, nil)
		if err != nil || result.Total == 0 {
			b.Fatalf("unexpected map result: total=%d err=%v", result.Total, err)
		}
	}
}

func BenchmarkSnapshotQueryMapCached(b *testing.B) {
	snapshot, scope := benchmarkFleetSnapshot(b, 2000)
	query := FleetMapQuery{Group: GroupDimensionProject}

	if _, err := snapshot.QueryMap(scope, query, nil); err != nil {
		b.Fatal(err)
	}

	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		result, err := snapshot.QueryMap(scope, query, nil)
		if err != nil || result.Total == 0 {
			b.Fatalf("unexpected map result: total=%d err=%v", result.Total, err)
		}
	}
}

func TestSnapshotQueryCacheStatusHitsIsolatesTenantsAndClones(t *testing.T) {
	projectA := ProjectKey{Namespace: "apps", Name: "alpha"}
	projectB := ProjectKey{Namespace: "apps", Name: "beta"}
	degradedA := paginationApplication("apps", "checkout", projectA)
	degradedA.Health = HealthDegraded
	failedB := paginationApplication("apps", "billing", projectB)
	failedB.Health = HealthFailed

	index := NewIndex()
	require.NoError(t, index.Install(paginationSnapshot(1, degradedA, failedB)))
	snapshot := requireSnapshot(t, index)

	scopeA := QueryScope{
		Projects: ProjectSet{projectA: {}},
		CapabilitiesByProject: map[ProjectKey]CapabilitySet{
			projectA: {CapabilityApplicationSync: {}},
		},
	}
	scopeAReadOnly := QueryScope{Projects: ProjectSet{projectA: {}}}
	scopeB := QueryScope{Projects: ProjectSet{projectB: {}}}

	st1, err := snapshot.QueryStatus(scopeA, StatusQuery{AttentionLimit: 12})
	require.NoError(t, err)
	require.Equal(t, uint64(1), st1.Total)
	require.Len(t, st1.Attention, 1)
	require.Equal(t, []Capability{CapabilityApplicationSync}, st1.Attention[0].Capabilities)
	require.Equal(t, 1, snapshot.queryCache.len())

	// Mutating returned maps and slices must not corrupt cached entries.
	st1.Health[HealthDegraded] = 999
	st1.Attention[0].Summary.Identity.Name = "corrupted"
	st1.Attention[0].Capabilities[0] = CapabilityReleaseRollback

	st2, err := snapshot.QueryStatus(scopeA, StatusQuery{AttentionLimit: 12})
	require.NoError(t, err)
	require.Equal(t, uint64(1), st2.Health[HealthDegraded])
	require.Equal(t, "checkout", st2.Attention[0].Summary.Identity.Name)
	require.Equal(t, []Capability{CapabilityApplicationSync}, st2.Attention[0].Capabilities)
	require.Equal(t, 1, snapshot.queryCache.len())

	stRO, err := snapshot.QueryStatus(scopeAReadOnly, StatusQuery{AttentionLimit: 12})
	require.NoError(t, err)
	require.Empty(t, stRO.Attention[0].Capabilities)
	require.Equal(t, 2, snapshot.queryCache.len())

	stB, err := snapshot.QueryStatus(scopeB, StatusQuery{AttentionLimit: 12})
	require.NoError(t, err)
	require.Equal(t, "billing", stB.Attention[0].Summary.Identity.Name)
	require.Equal(t, 3, snapshot.queryCache.len())

	// Closure-based Limits must bypass cache.
	limited := QueryScope{
		Projects: ProjectSet{projectA: {}},
		Limits: map[ProjectKey]ApplicationLimit{
			projectA: {Visible: func(name string) bool { return name == "checkout" }},
		},
	}
	_, err = snapshot.QueryStatus(limited, StatusQuery{AttentionLimit: 12})
	require.NoError(t, err)
	require.Equal(t, 3, snapshot.queryCache.len())
}

func BenchmarkSnapshotQueryStatusUncached(b *testing.B) {
	snapshot, scope := benchmarkFleetSnapshot(b, 2000)
	snapshot.queryCache = nil
	query := StatusQuery{AttentionLimit: 12}

	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		st, err := snapshot.QueryStatus(scope, query)
		if err != nil || st.Total == 0 {
			b.Fatalf("unexpected status result: total=%d err=%v", st.Total, err)
		}
	}
}

func BenchmarkSnapshotQueryStatusCached(b *testing.B) {
	snapshot, scope := benchmarkFleetSnapshot(b, 2000)
	query := StatusQuery{AttentionLimit: 12}

	if _, err := snapshot.QueryStatus(scope, query); err != nil {
		b.Fatal(err)
	}

	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		st, err := snapshot.QueryStatus(scope, query)
		if err != nil || st.Total == 0 {
			b.Fatalf("unexpected status result: total=%d err=%v", st.Total, err)
		}
	}
}

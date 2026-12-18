package stream

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"k8s.io/apimachinery/pkg/runtime/schema"
)

func TestSavedQueryStore_CRUDPersistenceAndSorting(t *testing.T) {
	dir := t.TempDir()
	now := time.Date(2026, 12, 18, 2, 0, 0, 0, time.UTC)
	store := NewSavedQueryStore(dir, func() time.Time { return now })

	// Invalid IDs and missing names are rejected cleanly.
	_, err := store.Upsert(&SavedStreamQuery{Name: ""})
	require.Error(t, err)
	_, err = store.Upsert(&SavedStreamQuery{ID: "Bad ID!", Name: "Invalid"})
	require.Error(t, err)

	q1, err := store.Upsert(&SavedStreamQuery{
		Name:            "Cert Manager Renewals",
		Description:     "Watch Certificate CRDs across clusters",
		Tags:            []string{"CRD", "tls", "crd"},
		Pinned:          true,
		WatchBackground: true,
		Filter: SavedQueryFilter{
			Kinds:       []string{"Certificate"},
			APIVersions: []string{"cert-manager.io/v1"},
			MinSeverity: SeverityWarning,
		},
		HotWindowSeconds: 600,
	})
	require.NoError(t, err)
	require.Equal(t, "cert-manager-renewals", q1.ID)
	require.Equal(t, []string{"crd", "tls"}, q1.Tags)
	require.True(t, q1.Pinned)
	require.True(t, q1.WatchBackground)

	q2, err := store.Upsert(&SavedStreamQuery{
		ID:     "canary-errors",
		Name:   "Canary Errors",
		Pinned: false,
		Filter: SavedQueryFilter{
			Namespaces:  []string{"commerce"},
			MinSeverity: SeverityError,
		},
	})
	require.NoError(t, err)
	store.RecordUse(q2.ID)
	store.RecordUse(q2.ID)

	// Pinned items sort first, then by use count descending.
	list := store.List()
	require.Len(t, list, 2)
	require.Equal(t, q1.ID, list[0].ID)
	require.Equal(t, q2.ID, list[1].ID)
	require.Equal(t, uint64(2), list[1].UseCount)

	// Update preserves createdAt and useCount.
	now = now.Add(time.Minute)
	updated, err := store.Upsert(&SavedStreamQuery{
		ID:     q2.ID,
		Name:   "Canary Errors v2",
		Pinned: true,
		Filter: q2.Filter,
	})
	require.NoError(t, err)
	require.Equal(t, uint64(2), updated.UseCount)
	require.Equal(t, q2.CreatedAt, updated.CreatedAt)

	// Reload from disk verifies crash-safe persistence.
	reloaded := NewSavedQueryStore(dir, func() time.Time { return now })
	got, ok := reloaded.Get("canary-errors")
	require.True(t, ok)
	require.Equal(t, "Canary Errors v2", got.Name)
	require.True(t, got.Pinned)
	require.Equal(t, uint64(2), got.UseCount)

	// Delete persists cleanly.
	require.True(t, reloaded.Delete("canary-errors"))
	require.False(t, reloaded.Delete("canary-errors"))
	reloaded2 := NewSavedQueryStore(dir, func() time.Time { return now })
	require.Len(t, reloaded2.List(), 1)
}

func TestEngine_SavedQueryMergeAndLiveTailCursor(t *testing.T) {
	eng := NewEngine(&Config{DisableMetrics: true})
	defer eng.Close()

	_, err := eng.SavedQueries().Upsert(&SavedStreamQuery{
		ID:     "cert-warnings",
		Name:   "Certificate warnings",
		Pinned: true,
		Filter: SavedQueryFilter{
			Kinds:       []string{"Certificate"},
			APIVersions: []string{"cert-manager.io/v1"},
			MinSeverity: SeverityWarning,
		},
	})
	require.NoError(t, err)

	// Seed one matching Certificate warning and one unrelated Pod info record.
	eng.Ingest(&Record{
		Signal:   SignalK8sResource,
		Severity: SeverityWarning,
		Entity: EntityKey{
			Cluster: "prod-eu", Namespace: "edge", Application: "edge-gw",
			Kind: "Certificate", APIVersion: "cert-manager.io/v1", Name: "edge-tls",
		},
		Summary: "Certificate edge/edge-tls renewal pending",
	})
	eng.Ingest(&Record{
		Signal:   SignalK8sResource,
		Severity: SeverityInfo,
		Entity: EntityKey{
			Cluster: "prod-eu", Namespace: "edge", Application: "edge-gw",
			Kind: "Pod", APIVersion: "v1", Name: "edge-gw-1",
		},
		Summary: "Pod healthy",
	})

	// 1. Seeded tail with IncludeSnapshot=true returns buffered match and exact cursor.
	first, err := eng.Tail(context.Background(), &TailRequest{
		SavedQueryID:    "cert-warnings",
		IncludeSnapshot: true,
		Wait:            0,
		MaxRecords:      10,
	})
	require.NoError(t, err)
	require.NotNil(t, first.SavedQuery)
	require.Equal(t, "cert-warnings", first.SavedQuery.ID)
	require.Len(t, first.Records, 1)
	require.Equal(t, "edge-tls", first.Records[0].Entity.Name)
	require.Greater(t, first.NextSequence, uint64(0))

	// 2. Live cursor tail with inline cluster narrowing override wakes up on new matching record.
	go func() {
		time.Sleep(40 * time.Millisecond)
		// Non-matching cluster should be filtered out by the inline override.
		eng.Ingest(&Record{
			Signal:   SignalK8sResource,
			Severity: SeverityError,
			Entity: EntityKey{
				Cluster: "staging-us", Namespace: "edge", Application: "edge-gw",
				Kind: "Certificate", APIVersion: "cert-manager.io/v1", Name: "staging-tls",
			},
			Summary: "Staging cert error",
		})
		// Matching cluster + CRD should deliver immediately.
		eng.Ingest(&Record{
			Signal:   SignalK8sResource,
			Severity: SeverityCritical,
			Entity: EntityKey{
				Cluster: "prod-eu", Namespace: "edge", Application: "edge-gw",
				Kind: "Certificate", APIVersion: "cert-manager.io/v1", Name: "api-tls",
			},
			Summary: "Certificate edge/api-tls expired",
		})
	}()

	second, err := eng.Tail(context.Background(), &TailRequest{
		SavedQueryID: "cert-warnings",
		Filter: &Filter{
			Clusters: map[string]bool{"prod-eu": true},
			Signals:  map[string]bool{string(SignalK8sResource): true},
		},
		AfterSequence: first.NextSequence,
		Wait:          2 * time.Second,
		MaxRecords:    10,
	})
	require.NoError(t, err)
	require.Len(t, second.Records, 1)
	require.Equal(t, "api-tls", second.Records[0].Entity.Name)
	require.Greater(t, second.NextSequence, first.NextSequence)

	// Confirm usage counter incremented cleanly (2 tail calls) and base saved query stayed unmutated.
	saved, ok := eng.SavedQueries().Get("cert-warnings")
	require.True(t, ok)
	require.Equal(t, uint64(2), saved.UseCount)
	require.Empty(t, saved.Filter.Clusters)

	// Unknown saved query ID returns ErrSavedQueryNotFound.
	_, err = eng.Tail(context.Background(), &TailRequest{SavedQueryID: "does-not-exist"})
	require.ErrorIs(t, err, ErrSavedQueryNotFound)
}

func TestK8sStreamer_WatchBackgroundSavedQueryAttachesClusterScopedCRD(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	emu := newMultiClusterK8sEmulator(t, 2, fleetEmulated10CRDs)
	clusterNames := emu.ClusterNames()
	for _, cl := range clusterNames {
		emu.SeedClusterRealisticObjects(cl, 2, 1)
	}

	eng := NewEngine(&Config{DisableMetrics: true})
	defer eng.Close()

	streamer := NewK8sStreamer(eng)
	defer func() {
		cancel()
		streamer.Close()
	}()

	for _, cl := range clusterNames {
		require.NoError(t, streamer.AttachCluster(ctx, &ClusterSource{
			Name:       cl,
			RestConfig: emu.RestConfigFor(cl),
		}))
	}

	certGVR := schema.GroupVersionResource{Group: "cert-manager.io", Version: "v1", Resource: "certificates"}
	for _, cl := range clusterNames {
		require.Equal(t, 0, emu.ActiveWatcherCountFor(cl, certGVR))
	}

	// Save a cluster-scoped WatchBackground query targeting Certificate on fleet-000 only.
	_, err := eng.SavedQueries().Upsert(&SavedStreamQuery{
		ID:              "fleet0-certs",
		Name:            "Fleet 0 Certificates",
		WatchBackground: true,
		Filter: SavedQueryFilter{
			Clusters:    []string{"fleet-000"},
			Kinds:       []string{"Certificate"},
			APIVersions: []string{"cert-manager.io/v1"},
		},
	})
	require.NoError(t, err)

	assertOnlyClusterWatchesGVR(t, emu, clusterNames, "fleet-000", certGVR)
}

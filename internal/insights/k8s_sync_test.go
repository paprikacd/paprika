package insights

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/kubernetes/fake"
	k8stesting "k8s.io/client-go/testing"
)

func testDashboardJSON(id, title string) Dashboard {
	raw, _ := json.Marshal(map[string]any{
		"schemaVersion":   1,
		"id":              id,
		"title":           title,
		"description":     "Test dashboard",
		"timeRange":       "24h",
		"refreshInterval": 0,
		"widgets":         []any{},
	})
	return raw
}

func testSavedQueryJSON(id, providerID, expr string) json.RawMessage {
	raw, _ := json.Marshal(map[string]any{
		"schemaVersion": 1,
		"id":            id,
		"name":          "Test query " + id,
		"description":   "",
		"providerId":    providerID,
		"kind":          "metrics",
		"query":         expr,
	})
	return raw
}

func TestKubeMirrorRoundTripAcrossPodRestart(t *testing.T) {
	ctx := context.Background()
	client := fake.NewClientset()
	mirror, err := NewKubeMirror(client, "paprika-e2e", "paprika-e2e-insights")
	require.NoError(t, err)

	// Pod 1 writes dashboards (including revisions), saved queries, ownership, and a managed provider.
	dir1 := t.TempDir()
	store1, err := OpenStoreWithMirror(ctx, dir1, mirror)
	require.NoError(t, err)
	srv1, err := NewServer(Config{InsecureDev: true}, store1)
	require.NoError(t, err)

	dashV1 := testDashboardJSON("shorted-web-tier", "Web Tier v1")
	etag1, rev1, err := store1.PutRevision("shorted-web-tier", dashV1, "", "*", RevisionMeta{Message: "initial"})
	require.NoError(t, err)
	require.Equal(t, uint32(1), rev1)

	dashV2 := testDashboardJSON("shorted-web-tier", "Web Tier v2")
	etag2, rev2, err := store1.PutRevision("shorted-web-tier", dashV2, etag1, "", RevisionMeta{Message: "update title"})
	require.NoError(t, err)
	require.Equal(t, uint32(2), rev2)

	sqDoc := testSavedQueryJSON("cache-hit-rate", "prom-1", "rate(hits_total[5m])")
	sqEtag, err := srv1.savedQueries.put("cache-hit-rate", sqDoc, "", "*")
	require.NoError(t, err)
	require.NotEmpty(t, sqEtag)

	require.NoError(t, srv1.ownership.set(ownershipDashboards, "shorted-web-tier", Ownership{
		Manager:   "paprika-cli",
		Source:    "dashboards/web-tier.ts",
		AppliedAt: "2026-12-11T00:00:00Z",
	}))

	_, err = srv1.providers.put(&ProviderConfig{
		ID:   "managed-prom",
		Name: "Managed Prometheus",
		Type: "prometheus",
		URL:  "http://prometheus.monitoring.svc.cluster.local:9090",
	}, "", "*")
	require.NoError(t, err)
	alertRule := AlertRule{
		ID:              "deephost-production-build-failed",
		Name:            "DeepHost production build failed",
		ProviderID:      "deephost-prometheus",
		Query:           `sum(increase(deephost_build_terminal_total{phase="failed",environment="production",automated="true"}[1h]))`,
		Kind:            "metrics",
		Operator:        ">",
		Threshold:       0,
		ForMinutes:      1,
		Severity:        "warning",
		Channels:        []string{},
		EmitChartEvents: true,
		Enabled:         true,
		State:           "normal",
	}
	require.NoError(t, srv1.alertRules.upsert(&alertRule))

	// Verify ConfigMaps exist in Kubernetes with expected labels.
	cms, err := client.CoreV1().ConfigMaps("paprika-e2e").List(ctx, metav1.ListOptions{
		LabelSelector: kubeStoreLabel + "=paprika-e2e-insights",
	})
	require.NoError(t, err)
	require.GreaterOrEqual(t, len(cms.Items), 5)

	// Pod 2 starts on a brand-new emptyDir with the same Kubernetes cluster.
	dir2 := t.TempDir()
	mirror2, err := NewKubeMirror(client, "paprika-e2e", "paprika-e2e-insights")
	require.NoError(t, err)
	store2, err := OpenStoreWithMirror(ctx, dir2, mirror2)
	require.NoError(t, err)
	srv2, err := NewServer(Config{InsecureDev: true}, store2)
	require.NoError(t, err)

	gotDoc, gotTag, err := store2.Get("shorted-web-tier")
	require.NoError(t, err)
	require.Equal(t, etag2, gotTag)
	require.Equal(t, dashV2, gotDoc)

	revs, err := store2.Revisions("shorted-web-tier")
	require.NoError(t, err)
	require.Len(t, revs, 2)
	oldDoc, oldTag, err := store2.RevisionDocument("shorted-web-tier", 1)
	require.NoError(t, err)
	require.Equal(t, etag1, oldTag)
	require.Equal(t, dashV1, oldDoc)

	gotSQ, gotSQTag, err := srv2.savedQueries.get("cache-hit-rate")
	require.NoError(t, err)
	require.Equal(t, sqEtag, gotSQTag)
	require.Equal(t, sqDoc, gotSQ)

	own, ok := srv2.ownership.get(ownershipDashboards, "shorted-web-tier")
	require.True(t, ok)
	require.Equal(t, "paprika-cli", own.Manager)

	_, ok = srv2.providers.get("managed-prom")
	require.True(t, ok)
	gotRule, ok := srv2.alertRules.get("deephost-production-build-failed")
	require.True(t, ok)
	require.Equal(t, alertRule.Name, gotRule.Name)
	require.Equal(t, alertRule.Query, gotRule.Query)
	require.True(t, gotRule.Enabled)

	// Deletes propagate to Kubernetes and stay deleted after a third restart.
	require.NoError(t, store2.Delete("shorted-web-tier", etag2))
	require.NoError(t, srv2.savedQueries.remove("cache-hit-rate", sqEtag))
	require.NoError(t, srv2.ownership.clear(ownershipDashboards, "shorted-web-tier"))
	require.NoError(t, srv2.providers.remove("managed-prom", ""))
	removed, err := srv2.alertRules.remove("deephost-production-build-failed")
	require.NoError(t, err)
	require.True(t, removed)

	dir3 := t.TempDir()
	store3, err := OpenStoreWithMirror(ctx, dir3, mirror2)
	require.NoError(t, err)
	srv3, err := NewServer(Config{InsecureDev: true}, store3)
	require.NoError(t, err)
	require.Empty(t, store3.List())
	require.Empty(t, srv3.savedQueries.list(""))
	require.Empty(t, srv3.ownership.all(ownershipDashboards))
	require.Empty(t, srv3.providers.list())
	_, ok = srv3.alertRules.get("deephost-production-build-failed")
	require.False(t, ok)
}

func TestKubeMirrorSeedsPreExistingLocalData(t *testing.T) {
	ctx := context.Background()
	localDir := t.TempDir()

	// Populate a local PVC-style directory without K8s mirroring first.
	localStore, err := OpenStore(localDir)
	require.NoError(t, err)
	localSrv, err := NewServer(Config{InsecureDev: true}, localStore)
	require.NoError(t, err)

	doc := testDashboardJSON("Shorted_Prod_Overview_2026", "Prod Overview")
	wantTag, _, err := localStore.PutRevision("Shorted_Prod_Overview_2026", doc, "", "*", RevisionMeta{Message: "seed"})
	require.NoError(t, err)
	_, err = localSrv.savedQueries.put("sq-1", testSavedQueryJSON("sq-1", "p1", "up"), "", "*")
	require.NoError(t, err)
	require.NoError(t, localSrv.alertRules.upsert(&AlertRule{
		ID: "local-alert", Name: "Local alert", ProviderID: "deephost-prometheus",
		Query: "up", Kind: "metrics", Operator: ">", Threshold: 0,
		Severity: "warning", Channels: []string{}, Enabled: true, State: "normal",
	}))

	// Upgrade to K8s mirroring: Bootstrap seeds existing local files up to ConfigMaps.
	client := fake.NewClientset()
	mirror, err := NewKubeMirror(client, "paprika-e2e", "paprika-e2e-insights")
	require.NoError(t, err)
	require.NoError(t, mirror.Bootstrap(ctx, localDir))

	// A fresh emptyDir pod recovers everything seeded from the old PVC.
	freshDir := t.TempDir()
	freshStore, err := OpenStoreWithMirror(ctx, freshDir, mirror)
	require.NoError(t, err)
	freshSrv, err := NewServer(Config{InsecureDev: true}, freshStore)
	require.NoError(t, err)

	gotDoc, gotTag, err := freshStore.Get("Shorted_Prod_Overview_2026")
	require.NoError(t, err)
	require.Equal(t, wantTag, gotTag)
	require.Equal(t, doc, gotDoc)

	revs, err := freshStore.Revisions("Shorted_Prod_Overview_2026")
	require.NoError(t, err)
	require.Len(t, revs, 1)

	_, _, err = freshSrv.savedQueries.get("sq-1")
	require.NoError(t, err)
	_, ok := freshSrv.alertRules.get("local-alert")
	require.True(t, ok)
}

func TestKubeMirrorFailsClosedWhenAPIRefusesWrites(t *testing.T) {
	ctx := context.Background()
	client := fake.NewClientset()
	client.PrependReactor("create", "configmaps", func(_ k8stesting.Action) (bool, runtime.Object, error) {
		return true, nil, errors.New("etcd unavailable")
	})
	mirror, err := NewKubeMirror(client, "paprika-e2e", "paprika-e2e-insights")
	require.NoError(t, err)

	dir := t.TempDir()
	store, err := OpenStoreWithMirror(ctx, dir, mirror)
	require.NoError(t, err)

	_, _, err = store.PutRevision("failing-dash", testDashboardJSON("failing-dash", "Fail"), "", "*", RevisionMeta{})
	require.ErrorContains(t, err, "etcd unavailable")
	require.Empty(t, store.List())
	_, statErr := os.Stat(filepath.Join(dir, "failing-dash.json"))
	require.ErrorIs(t, statErr, os.ErrNotExist)
}

func TestKubeObjectNameAlwaysValidDNS1123(t *testing.T) {
	longID := strings.Repeat("AbC_123-", 10)
	name := kubeObjectName("paprika-e2e-insights", "dash", longID)
	require.LessOrEqual(t, len(name), kubeMaxObjectNameLen)
	require.Equal(t, strings.ToLower(name), name)
	require.False(t, strings.HasPrefix(name, "-"))
	require.False(t, strings.HasSuffix(name, "-"))
	require.NotEqual(t, name, kubeObjectName("paprika-e2e-insights", "dash", longID+"x"))
}

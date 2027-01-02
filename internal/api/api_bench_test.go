package apiserver

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"connectrpc.com/connect"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	clustersv1alpha1 "github.com/benebsworth/paprika/api/clusters/v1alpha1"
	corev1alpha1 "github.com/benebsworth/paprika/api/core/v1alpha1"
	pipelinesv1alpha1 "github.com/benebsworth/paprika/api/pipelines/v1alpha1"
	rolloutsv1alpha1 "github.com/benebsworth/paprika/api/rollouts/v1alpha1"
	"github.com/benebsworth/paprika/internal/api/auth"
	intelligencev1 "github.com/benebsworth/paprika/internal/api/paprika/intelligence/v1"
	paprikav1 "github.com/benebsworth/paprika/internal/api/paprika/v1"
	"github.com/benebsworth/paprika/internal/audit"
	"github.com/benebsworth/paprika/internal/engine"
	"github.com/benebsworth/paprika/internal/fleet"
	"github.com/benebsworth/paprika/internal/intelligence"
)

type apiBenchFixture struct {
	server    *PaprikaServer
	intel     *IntelligenceServer
	ctx       context.Context
	principal *auth.Principal
}

func newAPIBenchFixture(b *testing.B, projectCount, appsPerProject, clusterCount, releaseCount, rolloutCount, incidentCount int) *apiBenchFixture {
	b.Helper()

	scheme := runtime.NewScheme()
	for _, add := range []func(*runtime.Scheme) error{
		corev1.AddToScheme,
		corev1alpha1.AddToScheme,
		clustersv1alpha1.AddToScheme,
		pipelinesv1alpha1.AddToScheme,
		rolloutsv1alpha1.AddToScheme,
	} {
		if err := add(scheme); err != nil {
			b.Fatal(err)
		}
	}

	objs := make([]client.Object, 0, projectCount+clusterCount+releaseCount+rolloutCount+incidentCount)
	snap := fleet.NewSnapshot(1)
	principal := &auth.Principal{Subject: "bench-operator", Groups: []string{"platform-team"}}

	projects := make([]fleet.ProjectKey, projectCount)
	for p := range projectCount {
		ns := fmt.Sprintf("ns-%d", p%5)
		name := fmt.Sprintf("proj-%02d", p)
		pk := fleet.ProjectKey{Namespace: ns, Name: name}
		projects[p] = pk
		snap.Projects[pk] = fleet.ProjectSummary{Identity: pk}
		objs = append(objs, &corev1alpha1.AppProject{
			ObjectMeta: metav1.ObjectMeta{Namespace: ns, Name: name},
			Spec: corev1alpha1.AppProjectSpec{
				Roles: []corev1alpha1.AppProjectRole{
					{Name: "ops", Subjects: []string{"group:platform-team"}, Actions: []string{"read", "write"}, Role: "deployer"},
				},
			},
		})
	}

	clusters := make([]fleet.ClusterKey, clusterCount)
	for c := range clusterCount {
		ns := fmt.Sprintf("ns-%d", c%5)
		name := fmt.Sprintf("cluster-%02d", c)
		ck := fleet.ClusterKey{Namespace: ns, Name: name}
		clusters[c] = ck
		snap.Clusters[ck] = fleet.ClusterSummary{Identity: ck}
		objs = append(objs, &clustersv1alpha1.Cluster{
			ObjectMeta: metav1.ObjectMeta{Namespace: ns, Name: name},
			Spec: clustersv1alpha1.ClusterSpec{
				DisplayName: name,
				Mode:        clustersv1alpha1.ClusterModeDirect,
			},
		})
	}

	for p, pk := range projects {
		for a := range appsPerProject {
			appID := types.NamespacedName{Namespace: pk.Namespace, Name: fmt.Sprintf("app-%02d-%03d", p, a)}
			ck := clusters[(p*appsPerProject+a)%len(clusters)]
			health := fleet.HealthHealthy
			if a%10 == 0 {
				health = fleet.HealthDegraded
			}
			summary := fleet.ApplicationSummary{
				Identity:      appID,
				Project:       pk,
				Health:        health,
				Sync:          fleet.SyncStateSynced,
				ResourceCount: 12,
				Targets: []fleet.StageTargetSummary{
					{Stage: "prod", Cluster: ck, Health: health},
				},
			}
			snap.Applications[appID] = summary
			if snap.ByProject[pk] == nil {
				snap.ByProject[pk] = make(fleet.IDSet)
			}
			snap.ByProject[pk][appID] = struct{}{}
			if snap.ByNamespace[pk.Namespace] == nil {
				snap.ByNamespace[pk.Namespace] = make(fleet.IDSet)
			}
			snap.ByNamespace[pk.Namespace][appID] = struct{}{}
			if snap.ByCluster[ck] == nil {
				snap.ByCluster[ck] = make(fleet.IDSet)
			}
			snap.ByCluster[ck][appID] = struct{}{}
			if snap.ByStage["prod"] == nil {
				snap.ByStage["prod"] = make(fleet.IDSet)
			}
			snap.ByStage["prod"][appID] = struct{}{}
			if snap.ByHealth[health] == nil {
				snap.ByHealth[health] = make(fleet.IDSet)
			}
			snap.ByHealth[health][appID] = struct{}{}
			if snap.BySync[fleet.SyncStateSynced] == nil {
				snap.BySync[fleet.SyncStateSynced] = make(fleet.IDSet)
			}
			snap.BySync[fleet.SyncStateSynced][appID] = struct{}{}
		}
	}

	now := time.Now().UTC()
	for r := range releaseCount {
		pk := projects[r%min(5, len(projects))]
		objs = append(objs, &pipelinesv1alpha1.Release{
			ObjectMeta: metav1.ObjectMeta{
				Namespace:         pk.Namespace,
				Name:              fmt.Sprintf("rel-%04d", r),
				CreationTimestamp: metav1.NewTime(now.Add(-time.Duration(r) * time.Minute)),
				Labels: map[string]string{
					projectLabelKey:                pk.Name,
					engine.ApplicationNameLabelKey: fmt.Sprintf("app-%02d-000", r%min(5, len(projects))),
				},
			},
			Spec: pipelinesv1alpha1.ReleaseSpec{},
		})
	}

	for r := range rolloutCount {
		pk := projects[r%min(5, len(projects))]
		objs = append(objs, &rolloutsv1alpha1.Rollout{
			ObjectMeta: metav1.ObjectMeta{
				Namespace: pk.Namespace,
				Name:      fmt.Sprintf("ro-%04d", r),
				Labels: map[string]string{
					projectLabelKey: pk.Name,
				},
			},
		})
	}

	for inc := range incidentCount {
		pk := projects[inc%min(5, len(projects))]
		rec := intelligence.IncidentCase{
			CaseID:    fmt.Sprintf("case-%04d", inc),
			Title:     fmt.Sprintf("Elevated latency #%d", inc),
			UpdatedAt: now.Add(-time.Duration(inc) * time.Minute),
			Scope: intelligence.IncidentScope{
				Namespace:   pk.Namespace,
				Project:     pk.Name,
				Application: fmt.Sprintf("app-%02d-000", inc%min(5, len(projects))),
			},
		}
		raw, err := json.Marshal(rec)
		if err != nil {
			b.Fatal(err)
		}
		objs = append(objs, &corev1.ConfigMap{
			ObjectMeta: metav1.ObjectMeta{
				Namespace:       pk.Namespace,
				Name:            fmt.Sprintf("inc-cm-%04d", inc),
				UID:             types.UID(fmt.Sprintf("uid-inc-%04d", inc)),
				ResourceVersion: "1",
				Labels: map[string]string{
					incidentCaseKindLabel:    incidentCaseKindValue,
					incidentCaseProjectLabel: pk.Name,
				},
			},
			Data: map[string]string{incidentCasePayloadKey: string(raw)},
		})
	}

	ctrlClient := fake.NewClientBuilder().WithScheme(scheme).WithObjects(objs...).Build()
	idx := fleet.NewIndex()
	if err := idx.Install(snap); err != nil {
		b.Fatal(err)
	}
	authorizer := auth.NewProjectAuthorizer(ctrlClient)
	srv := NewPaprikaServer(ctrlClient, nil,
		WithFleetIndex(idx),
		WithAuthorizer(authorizer),
	)
	return &apiBenchFixture{
		server:    srv,
		intel:     NewIntelligenceServer(srv),
		ctx:       auth.WithPrincipal(context.Background(), principal),
		principal: principal,
	}
}

func BenchmarkAPI_QueryApplications(b *testing.B) {
	fx := newAPIBenchFixture(b, 25, 40, 20, 0, 0, 0)
	req := connect.NewRequest(&paprikav1.QueryApplicationsRequest{PageSize: 60})
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		resp, err := fx.server.QueryApplications(fx.ctx, req)
		if err != nil || len(resp.Msg.Applications) == 0 {
			b.Fatalf("QueryApplications failed: err=%v len=%d", err, len(resp.Msg.Applications))
		}
	}
}

func BenchmarkAPI_QueryFleetMap(b *testing.B) {
	fx := newAPIBenchFixture(b, 25, 40, 20, 0, 0, 0)
	req := connect.NewRequest(&paprikav1.QueryFleetMapRequest{Group: paprikav1.FleetGroupDimension_FLEET_GROUP_DIMENSION_PROJECT})
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		resp, err := fx.server.QueryFleetMap(fx.ctx, req)
		if err != nil || len(resp.Msg.Roots) == 0 {
			b.Fatalf("QueryFleetMap failed: err=%v", err)
		}
	}
}

func BenchmarkAPI_QueryFleetMatrix(b *testing.B) {
	fx := newAPIBenchFixture(b, 25, 40, 20, 0, 0, 0)
	req := connect.NewRequest(&paprikav1.QueryFleetMatrixRequest{
		RowGroup:    paprikav1.FleetGroupDimension_FLEET_GROUP_DIMENSION_PROJECT,
		ColumnGroup: paprikav1.FleetGroupDimension_FLEET_GROUP_DIMENSION_CLUSTER,
	})
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		resp, err := fx.server.QueryFleetMatrix(fx.ctx, req)
		if err != nil || len(resp.Msg.Cells) == 0 {
			b.Fatalf("QueryFleetMatrix failed: err=%v", err)
		}
	}
}

func BenchmarkAPI_GetSystemStatus(b *testing.B) {
	fx := newAPIBenchFixture(b, 25, 40, 20, 0, 0, 0)
	req := connect.NewRequest(&paprikav1.GetSystemStatusRequest{AttentionLimit: 12})
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		resp, err := fx.server.GetSystemStatus(fx.ctx, req)
		if err != nil || resp.Msg.Total == 0 {
			b.Fatalf("GetSystemStatus failed: err=%v", err)
		}
	}
}

func BenchmarkAPI_GetCluster(b *testing.B) {
	fx := newAPIBenchFixture(b, 25, 40, 20, 0, 0, 0)
	req := connect.NewRequest(&paprikav1.GetClusterRequest{Namespace: "ns-0", Name: "cluster-00"})
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		resp, err := fx.server.GetCluster(fx.ctx, req)
		if err != nil || resp.Msg.Cluster == nil {
			b.Fatalf("GetCluster failed: err=%v", err)
		}
	}
}

func BenchmarkAPI_ListReleases_Paginated(b *testing.B) {
	fx := newAPIBenchFixture(b, 10, 10, 5, 500, 0, 0)
	req := connect.NewRequest(&paprikav1.ListReleasesRequest{PageSize: 20, PageOffset: 0})
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		resp, err := fx.server.ListReleases(fx.ctx, req)
		if err != nil || len(resp.Msg.Releases) != 20 {
			b.Fatalf("ListReleases failed: err=%v len=%d", err, len(resp.Msg.Releases))
		}
	}
}

func BenchmarkAPI_ListRollouts(b *testing.B) {
	fx := newAPIBenchFixture(b, 10, 10, 5, 0, 200, 0)
	req := connect.NewRequest(&paprikav1.ListRolloutsRequest{})
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		resp, err := fx.server.ListRollouts(fx.ctx, req)
		if err != nil || len(resp.Msg.Rollouts) != 200 {
			b.Fatalf("ListRollouts failed: err=%v len=%d", err, len(resp.Msg.Rollouts))
		}
	}
}

func BenchmarkAPI_ListIncidentCases(b *testing.B) {
	fx := newAPIBenchFixture(b, 10, 10, 5, 0, 0, 100)
	req := connect.NewRequest(&intelligencev1.ListIncidentCasesRequest{})
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		resp, err := fx.intel.ListIncidentCases(fx.ctx, req)
		if err != nil || len(resp.Msg.Cases) != 100 {
			b.Fatalf("ListIncidentCases failed: err=%v len=%d", err, len(resp.Msg.Cases))
		}
	}
}

func BenchmarkAPI_AuditInterceptor_Read(b *testing.B) {
	interceptor := NewAuditInterceptor(audit.NoopAuditor{}, nil)
	next := interceptor(func(_ context.Context, _ connect.AnyRequest) (connect.AnyResponse, error) {
		return connect.NewResponse(&paprikav1.GetSystemStatusResponse{}), nil
	})
	req := connect.NewRequest(&paprikav1.GetSystemStatusRequest{})
	ctx := context.Background()
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		if _, err := next(ctx, req); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkAPI_MetricsMiddleware(b *testing.B) {
	handler := MetricsMiddleware(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	req := httptest.NewRequestWithContext(context.Background(), http.MethodPost, "/paprika.v1.PaprikaService/QueryApplications", http.NoBody)
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
	}
}

package apiserver

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"connectrpc.com/connect"
	"github.com/stretchr/testify/require"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	clustersv1alpha1 "github.com/benebsworth/paprika/api/clusters/v1alpha1"
	corev1alpha1 "github.com/benebsworth/paprika/api/core/v1alpha1"
	pipelinesv1alpha1 "github.com/benebsworth/paprika/api/pipelines/v1alpha1"
	"github.com/benebsworth/paprika/internal/api/auth"
	streamv1 "github.com/benebsworth/paprika/internal/api/paprika/stream/v1"
	paprikav1 "github.com/benebsworth/paprika/internal/api/paprika/v1"
	"github.com/benebsworth/paprika/internal/api/paprika/v1/v1connect"
	"github.com/benebsworth/paprika/internal/fleet"
	"github.com/benebsworth/paprika/internal/stream"
)

func TestSavedQueryWriteEnforcesGlobalAndExistingScope(t *testing.T) {
	t.Parallel()
	c, as := newEnforceCase(t)
	srv := NewStreamServer(c.srv)
	store := srv.ensureStreamEngine().SavedQueries()

	// Seed a saved query scoped to another namespace ("bank") and a global one.
	_, err := store.Upsert(&stream.SavedStreamQuery{
		ID:   "bank-errors",
		Name: "Bank errors",
		Filter: stream.SavedQueryFilter{
			Namespaces: []string{"bank"},
		},
	})
	require.NoError(t, err)
	_, err = store.Upsert(&stream.SavedStreamQuery{
		ID:     "fleet-global",
		Name:   "Fleet global",
		Filter: stream.SavedQueryFilter{},
	})
	require.NoError(t, err)

	asDeployer := func(who string) context.Context {
		return auth.WithPermission(as(who), auth.PermissionStreamManage)
	}

	// Single-project deployer cannot create an unscoped (global) saved query.
	_, err = srv.UpsertSavedQuery(asDeployer("dee"), connect.NewRequest(&streamv1.UpsertSavedQueryRequest{
		Query: &streamv1.SavedStreamQuery{
			Id:     "hijack-global",
			Name:   "Hijack global",
			Filter: &streamv1.StreamFilter{},
		},
	}))
	require.Equal(t, connect.CodePermissionDenied, connect.CodeOf(err))

	// Single-project deployer cannot delete a global saved query.
	_, err = srv.DeleteSavedQuery(asDeployer("dee"), connect.NewRequest(&streamv1.DeleteSavedQueryRequest{
		QueryId: "fleet-global",
	}))
	require.Equal(t, connect.CodePermissionDenied, connect.CodeOf(err))

	// Caller with namespace write in "shop" cannot overwrite a "bank" query by
	// reusing its ID with namespaces=["shop"].
	shopOnlyAuthorizer, err := auth.BuildAuthorizer(auth.Config{
		Enabled: true,
		RBACRules: []auth.RBACRule{{
			Subjects:   []string{"shop-admin"},
			Role:       auth.RoleMaintainer,
			Namespaces: []string{roleTestNamespace},
		}},
		Roles: &auth.RoleConfig{Mode: auth.ModeEnforce, Owners: []string{"root"}},
	}, c.cl)
	require.NoError(t, err)
	c.srv.authorizer = shopOnlyAuthorizer

	_, err = srv.UpsertSavedQuery(asDeployer("shop-admin"), connect.NewRequest(&streamv1.UpsertSavedQueryRequest{
		Query: &streamv1.SavedStreamQuery{
			Id:   "bank-errors",
			Name: "Overwritten",
			Filter: &streamv1.StreamFilter{
				Namespaces: []string{roleTestNamespace},
			},
		},
	}))
	require.Equal(t, connect.CodePermissionDenied, connect.CodeOf(err))

	// Verify the original "bank-errors" query was not modified.
	got, ok := store.Get("bank-errors")
	require.True(t, ok)
	require.Equal(t, []string{"bank"}, got.Filter.Namespaces)

	// Install owner can update and delete global saved queries.
	_, err = srv.UpsertSavedQuery(asDeployer("root"), connect.NewRequest(&streamv1.UpsertSavedQueryRequest{
		Query: &streamv1.SavedStreamQuery{
			Id:     "fleet-global",
			Name:   "Fleet global updated",
			Filter: &streamv1.StreamFilter{},
		},
	}))
	require.NoError(t, err)
	_, err = srv.DeleteSavedQuery(asDeployer("root"), connect.NewRequest(&streamv1.DeleteSavedQueryRequest{
		QueryId: "fleet-global",
	}))
	require.NoError(t, err)
}

func TestGetClusterAndCapacityScenariosEnforceClusterTenancy(t *testing.T) {
	t.Parallel()
	scheme := runtime.NewScheme()
	require.NoError(t, corev1alpha1.AddToScheme(scheme))
	require.NoError(t, clustersv1alpha1.AddToScheme(scheme))
	require.NoError(t, pipelinesv1alpha1.AddToScheme(scheme))

	ownCluster := &clustersv1alpha1.Cluster{
		ObjectMeta: metav1.ObjectMeta{Namespace: roleTestNamespace, Name: "cluster-own"},
		Spec:       clustersv1alpha1.ClusterSpec{Mode: clustersv1alpha1.ClusterModeDirect, Server: "https://own.example"},
	}
	hiddenCluster := &clustersv1alpha1.Cluster{
		ObjectMeta: metav1.ObjectMeta{Namespace: roleTestNamespace, Name: "cluster-hidden"},
		Spec:       clustersv1alpha1.ClusterSpec{Mode: clustersv1alpha1.ClusterModeDirect, Server: "https://hidden.example"},
	}
	ownProject := &corev1alpha1.AppProject{
		ObjectMeta: metav1.ObjectMeta{Namespace: roleTestNamespace, Name: roleTestWritable},
		Spec: corev1alpha1.AppProjectSpec{
			Roles: []corev1alpha1.AppProjectRole{{Name: "viewers", Role: "viewer", Subjects: []string{"dee"}}},
		},
	}
	hiddenProject := &corev1alpha1.AppProject{
		ObjectMeta: metav1.ObjectMeta{Namespace: roleTestNamespace, Name: roleTestHidden},
	}
	cl := fake.NewClientBuilder().WithScheme(scheme).WithObjects(ownCluster, hiddenCluster, ownProject, hiddenProject).Build()

	authorizer, err := auth.BuildAuthorizer(auth.Config{
		Enabled: true,
		Roles:   &auth.RoleConfig{Mode: auth.ModeEnforce, Owners: []string{"root"}},
	}, cl)
	require.NoError(t, err)

	index := fleet.NewIndex()
	installFleetAuthorizationSnapshot(t, index, []fleet.ApplicationSummary{
		{
			Identity:       types.NamespacedName{Namespace: roleTestNamespace, Name: "web"},
			Project:        fleet.ProjectKey{Namespace: roleTestNamespace, Name: roleTestWritable},
			CurrentCluster: fleet.ClusterKey{Namespace: roleTestNamespace, Name: "cluster-own"},
			Targets:        []fleet.StageTargetSummary{{Stage: "prod", Cluster: fleet.ClusterKey{Namespace: roleTestNamespace, Name: "cluster-own"}}},
		},
		{
			Identity:       types.NamespacedName{Namespace: roleTestNamespace, Name: "vault"},
			Project:        fleet.ProjectKey{Namespace: roleTestNamespace, Name: roleTestHidden},
			CurrentCluster: fleet.ClusterKey{Namespace: roleTestNamespace, Name: "cluster-hidden"},
			Targets:        []fleet.StageTargetSummary{{Stage: "prod", Cluster: fleet.ClusterKey{Namespace: roleTestNamespace, Name: "cluster-hidden"}}},
		},
	})
	srv := NewPaprikaServer(cl, nil, WithAuthorizer(authorizer), WithFleetIndex(index), WithControlPlaneNamespace(roleTestNamespace))

	as := func(who string) context.Context {
		return auth.WithPermission(auth.WithPrincipal(context.Background(), &auth.Principal{Subject: who}), auth.PermissionClustersView)
	}

	// dee can read the cluster referenced by her authorized application.
	ownResp, err := srv.GetCluster(as("dee"), connect.NewRequest(&paprikav1.GetClusterRequest{
		Namespace: roleTestNamespace, Name: "cluster-own",
	}))
	require.NoError(t, err)
	require.Equal(t, "https://own.example", ownResp.Msg.GetCluster().GetServer())

	// dee cannot read a cluster in the same namespace that only another project deploys to.
	_, err = srv.GetCluster(as("dee"), connect.NewRequest(&paprikav1.GetClusterRequest{
		Namespace: roleTestNamespace, Name: "cluster-hidden",
	}))
	require.Equal(t, connect.CodePermissionDenied, connect.CodeOf(err))

	// Same tenancy boundary for GetClusterCapacityScenarios.
	_, err = srv.GetClusterCapacityScenarios(as("dee"), connect.NewRequest(&paprikav1.GetClusterCapacityScenariosRequest{
		Namespace: roleTestNamespace, Name: "cluster-own",
	}))
	require.NoError(t, err)

	_, err = srv.GetClusterCapacityScenarios(as("dee"), connect.NewRequest(&paprikav1.GetClusterCapacityScenariosRequest{
		Namespace: roleTestNamespace, Name: "cluster-hidden",
	}))
	require.Equal(t, connect.CodePermissionDenied, connect.CodeOf(err))

	// Install owner can read unreferenced/other-project clusters.
	rootResp, err := srv.GetCluster(as("root"), connect.NewRequest(&paprikav1.GetClusterRequest{
		Namespace: roleTestNamespace, Name: "cluster-hidden",
	}))
	require.NoError(t, err)
	require.Equal(t, "https://hidden.example", rootResp.Msg.GetCluster().GetServer())
}

func TestResolveSourceAndRenderRequireFullNamespacePermission(t *testing.T) {
	t.Parallel()
	c, _ := newEnforceCase(t)
	signingKey := []byte("0123456789abcdef0123456789abcdef")
	interceptor, err := auth.Interceptor(t.Context(), auth.Config{
		Enabled:     true,
		TokenSecret: signingKey,
		Roles:       &auth.RoleConfig{Mode: auth.ModeEnforce, Owners: []string{"root"}},
	}, c.cl)
	require.NoError(t, err)

	_, handler := v1connect.NewPaprikaServiceHandler(c.srv, connect.WithInterceptors(interceptor))
	ts := httptest.NewServer(handler)
	t.Cleanup(ts.Close)
	cli := v1connect.NewPaprikaServiceClient(ts.Client(), ts.URL)

	mint := func(sub string) string {
		tok, tokErr := auth.IssueTokenWithOptions(auth.TokenOptions{
			Subject: sub, Audience: auth.ConsoleAPIAudience, Secret: signingKey,
		})
		require.NoError(t, tokErr)
		return tok
	}

	// dee only has a role on web/docs in project "own" (not all projects in "shop").
	// Render and ResolveSource accept arbitrary spec_json and can reference
	// namespace Secrets, so single-app roles must not pass the interceptor.
	for _, ns := range []string{roleTestNamespace, ""} {
		renderReq := connect.NewRequest(&paprikav1.RenderRequest{Namespace: ns, Name: "tmpl", Type: "helm"})
		renderReq.Header().Set("Authorization", "Bearer "+mint("dee"))
		_, err = cli.Render(t.Context(), renderReq)
		require.Equal(t, connect.CodePermissionDenied, connect.CodeOf(err), "Render namespace=%q", ns)

		resolveReq := connect.NewRequest(&paprikav1.ResolveSourceRequest{Namespace: ns, Name: "tmpl", Type: "helm"})
		resolveReq.Header().Set("Authorization", "Bearer "+mint("dee"))
		_, err = cli.ResolveSource(t.Context(), resolveReq)
		require.Equal(t, connect.CodePermissionDenied, connect.CodeOf(err), "ResolveSource namespace=%q", ns)
	}

	// Install owner passes auth and hits the handler (Unimplemented because no renderer is configured).
	ownerReq := connect.NewRequest(&paprikav1.RenderRequest{Namespace: roleTestNamespace, Name: "tmpl", Type: "helm"})
	ownerReq.Header().Set("Authorization", "Bearer "+mint("root"))
	_, err = cli.Render(t.Context(), ownerReq)
	require.Equal(t, connect.CodeUnimplemented, connect.CodeOf(err))
}

func TestGetObservabilityProviderTypeRejectsPathTraversal(t *testing.T) {
	t.Parallel()
	gatewayHits := 0
	gateway := catalogGatewayServer(t, func(w http.ResponseWriter, _ *http.Request) {
		gatewayHits++
		w.WriteHeader(http.StatusOK)
	})
	server := observabilityProvidersServer(t, gateway.URL, usageTestIssuer, usageTestSecret)

	for _, bad := range []string{
		"../providers",
		"../usage",
		"prometheus/../../providers",
		"prometheus?foo=bar",
		"prometheus#frag",
		"..",
		"-leading-dash",
		"UPPERCASE",
		"has space",
	} {
		_, err := server.GetObservabilityProviderType(context.Background(),
			connect.NewRequest(&paprikav1.GetObservabilityProviderTypeRequest{Type: bad}))
		require.Equal(t, connect.CodeInvalidArgument, connect.CodeOf(err), "input=%q", bad)
	}
	require.Zero(t, gatewayHits, "rejected provider types must never reach the internal gateway")
}

// Verify client.Object is unused-free via compile assertion.
var _ client.Object = (*clustersv1alpha1.Cluster)(nil)

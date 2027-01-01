package apiserver

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"connectrpc.com/connect"
	"github.com/stretchr/testify/require"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	clustersv1alpha1 "github.com/benebsworth/paprika/api/clusters/v1alpha1"
	corev1alpha1 "github.com/benebsworth/paprika/api/core/v1alpha1"
	pipelinesv1alpha1 "github.com/benebsworth/paprika/api/pipelines/v1alpha1"
	"github.com/benebsworth/paprika/internal/api/auth"
	intelligencev1 "github.com/benebsworth/paprika/internal/api/paprika/intelligence/v1"
	streamv1 "github.com/benebsworth/paprika/internal/api/paprika/stream/v1"
	paprikav1 "github.com/benebsworth/paprika/internal/api/paprika/v1"
	"github.com/benebsworth/paprika/internal/api/paprika/v1/v1connect"
	workflowsv1 "github.com/benebsworth/paprika/internal/api/paprika/workflows/v1"
	"github.com/benebsworth/paprika/internal/clock"
	"github.com/benebsworth/paprika/internal/fleet"
	"github.com/benebsworth/paprika/internal/intelligence"
	"github.com/benebsworth/paprika/internal/stream"
	"github.com/benebsworth/paprika/internal/workflows"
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

func newTwoProjectSecurityFixture(t *testing.T) (*PaprikaServer, *WorkflowPlatformServer, *IntelligenceServer, func(string) context.Context) {
	t.Helper()
	scheme := runtime.NewScheme()
	require.NoError(t, corev1.AddToScheme(scheme))
	require.NoError(t, corev1alpha1.AddToScheme(scheme))
	require.NoError(t, pipelinesv1alpha1.AddToScheme(scheme))

	ownProj := &corev1alpha1.AppProject{
		ObjectMeta: metav1.ObjectMeta{Namespace: roleTestNamespace, Name: "own"},
		Spec: corev1alpha1.AppProjectSpec{
			Roles: []corev1alpha1.AppProjectRole{
				{Name: "own-writers", Actions: []string{"read", "write"}, Subjects: []string{"alice"}},
			},
		},
	}
	payProj := &corev1alpha1.AppProject{
		ObjectMeta: metav1.ObjectMeta{Namespace: roleTestNamespace, Name: "payments"},
		Spec: corev1alpha1.AppProjectSpec{
			Roles: []corev1alpha1.AppProjectRole{
				{Name: "pay-writers", Actions: []string{"read", "write"}, Subjects: []string{"bob"}},
			},
		},
	}
	cl := fake.NewClientBuilder().WithScheme(scheme).WithObjects(ownProj, payProj).Build()
	authorizer, err := auth.BuildAuthorizer(auth.Config{Enabled: true}, cl)
	require.NoError(t, err)

	now := time.Date(2026, 12, 14, 10, 0, 0, 0, time.UTC)
	base := NewPaprikaServer(cl, nil, WithAuthorizer(authorizer), WithClock(clock.NewFake(now)))
	as := func(who string) context.Context {
		return auth.WithPrincipal(context.Background(), &auth.Principal{Subject: who})
	}
	return base, NewWorkflowPlatformServer(base), NewIntelligenceServer(base), as
}

func TestIncidentCaseUpsertRejectsCrossProjectOverwriteAndHistoryLeak(t *testing.T) {
	t.Parallel()
	_, _, intel, as := newTwoProjectSecurityFixture(t)

	seed := intelligence.BuildINC284SyntheticCase(time.Date(2026, 12, 14, 10, 0, 0, 0, time.UTC))
	seed.CaseID = "INC-PAY-SECRET"
	seed.Scope.Namespace = roleTestNamespace
	seed.Scope.Project = "payments"

	_, err := intel.UpsertIncidentCase(as("bob"), connect.NewRequest(&intelligencev1.UpsertIncidentCaseRequest{
		IncidentCase: toProtoIncidentCaseDetail(&seed),
	}))
	require.NoError(t, err)

	// alice (project "own" writer) attempts to overwrite/hijack bob's case by reusing its case_id.
	hijack := seed
	hijack.Scope.Project = "own"
	hijack.Title = "Hijacked"
	hijack.Revisions = nil
	_, err = intel.UpsertIncidentCase(as("alice"), connect.NewRequest(&intelligencev1.UpsertIncidentCaseRequest{
		IncidentCase: toProtoIncidentCaseDetail(&hijack),
	}))
	require.Equal(t, connect.CodePermissionDenied, connect.CodeOf(err))

	// Bob's original incident case must remain intact in project "payments".
	got, err := intel.GetIncidentCase(as("bob"), connect.NewRequest(&intelligencev1.GetIncidentCaseRequest{
		Namespace: roleTestNamespace, CaseId: "INC-PAY-SECRET",
	}))
	require.NoError(t, err)
	require.Equal(t, "payments", got.Msg.GetIncidentCase().GetScope().GetProject())
	require.NotEqual(t, "Hijacked", got.Msg.GetIncidentCase().GetTitle())
}

func TestAgentOpsBoardAndTemplateDraftEnforceProjectIsolation(t *testing.T) {
	t.Parallel()
	_, _, intel, as := newTwoProjectSecurityFixture(t)

	// Persist a payments-owned AgentOps board.
	payBoard := intelligence.AgentOpsSupervisionBoard{
		BoardID:        "board-secret-payments",
		IncidentCaseID: "INC-PAY-BOARD",
	}
	require.NoError(t, intel.saveJSONConfigMap(as("bob"), roleTestNamespace, "payments",
		agentOpsConfigMapName("INC-PAY-BOARD"), agentOpsKindValue, agentOpsPayloadKey, &payBoard))

	// alice in project "own" must NOT read bob's persisted AgentOps board.
	ownResp, err := intel.GetAgentOpsBoard(as("alice"), connect.NewRequest(&intelligencev1.GetAgentOpsBoardRequest{
		Namespace: roleTestNamespace, Project: "own", IncidentCaseId: "INC-PAY-BOARD",
	}))
	require.NoError(t, err)
	require.NotEqual(t, "board-secret-payments", ownResp.Msg.GetBoard().GetBoardId())

	// alice must NOT overwrite bob's persisted ConfigMap (AgentOps board or template draft).
	err = intel.saveJSONConfigMap(as("alice"), roleTestNamespace, "own",
		agentOpsConfigMapName("INC-PAY-BOARD"), agentOpsKindValue, agentOpsPayloadKey,
		&intelligence.AgentOpsSupervisionBoard{BoardID: "hijacked", IncidentCaseID: "INC-PAY-BOARD"})
	require.Equal(t, connect.CodePermissionDenied, connect.CodeOf(err))

	// Bob still reads his intact board.
	bobResp, err := intel.GetAgentOpsBoard(as("bob"), connect.NewRequest(&intelligencev1.GetAgentOpsBoardRequest{
		Namespace: roleTestNamespace, Project: "payments", IncidentCaseId: "INC-PAY-BOARD",
	}))
	require.NoError(t, err)
	require.Equal(t, "board-secret-payments", bobResp.Msg.GetBoard().GetBoardId())
}

func TestWorkflowActionDraftAndPublishRejectCrossProjectIDOR(t *testing.T) {
	t.Parallel()
	base, _, _, as := newTwoProjectSecurityFixture(t)

	spec := toProtoWorkflowActionSpec(&workflows.BuiltinActions(roleTestNamespace, "payments")[0].PublishedVersions[1].Spec)
	spec.ActionId = "pay-restart"
	spec.Title = "Payments private action"

	// bob creates a draft action in project "payments".
	saved, err := base.SaveWorkflowActionDraft(as("bob"), connect.NewRequest(&paprikav1.SaveWorkflowActionDraftRequest{
		Namespace: roleTestNamespace, Project: "payments", ActionId: "pay-restart", Spec: spec,
	}))
	require.NoError(t, err)

	// alice (project "own") cannot overwrite or publish bob's action by sending project="own".
	_, err = base.SaveWorkflowActionDraft(as("alice"), connect.NewRequest(&paprikav1.SaveWorkflowActionDraftRequest{
		Namespace: roleTestNamespace, Project: "own", ActionId: "pay-restart",
		ExpectedRevision: saved.Msg.GetAction().GetRevision(), Spec: spec,
	}))
	require.Equal(t, connect.CodePermissionDenied, connect.CodeOf(err))

	_, err = base.PublishWorkflowActionVersion(as("alice"), connect.NewRequest(&paprikav1.PublishWorkflowActionVersionRequest{
		Namespace: roleTestNamespace, Project: "own", ActionId: "pay-restart",
		ExpectedRevision: saved.Msg.GetAction().GetRevision(),
	}))
	require.Equal(t, connect.CodePermissionDenied, connect.CodeOf(err))
}

func TestWorkflowDraftAndInspectorRejectCrossProjectIDORAndExfiltration(t *testing.T) {
	t.Parallel()
	base, wfSrv, _, as := newTwoProjectSecurityFixture(t)

	bobDraft := sampleWorkflowDraftProto()
	bobDraft.Title = "Payments Secret Workflow"
	_, err := wfSrv.SaveWorkflowDraft(as("bob"), connect.NewRequest(&workflowsv1.SaveWorkflowDraftRequest{
		Namespace: roleTestNamespace, Project: "payments", WorkflowId: "pay-wf", Draft: bobDraft,
	}))
	require.NoError(t, err)

	// alice cannot overwrite or read bob's workflow via SaveWorkflowDraft (even with stale revision).
	aliceDraft := sampleWorkflowDraftProto()
	aliceDraft.Title = "Hijack"
	_, err = wfSrv.SaveWorkflowDraft(as("alice"), connect.NewRequest(&workflowsv1.SaveWorkflowDraftRequest{
		Namespace: roleTestNamespace, Project: "own", WorkflowId: "pay-wf", ExpectedRevision: 99, Draft: aliceDraft,
	}))
	require.Equal(t, connect.CodePermissionDenied, connect.CodeOf(err))

	// alice creates a run in project "own" referencing bob's workflow_id "pay-wf".
	runResp, err := base.CreateWorkflowRun(as("alice"), connect.NewRequest(&paprikav1.CreateWorkflowRunRequest{
		Namespace: roleTestNamespace, Project: "own", Application: "web",
		PinnedWorkflow: &paprikav1.PinnedWorkflowVersionProto{WorkflowId: "pay-wf", Version: 1, Digest: "sha256:x"},
		Trigger:        &paprikav1.WorkflowTriggerDeliveryProto{SourceEventId: "evt-a", TriggerId: "trig-a"},
		Steps:          []*paprikav1.WorkflowStepDefProto{{Name: "step1", Kind: "action", ActionId: "noop"}},
	}))
	require.NoError(t, err)

	// Neither GetRunInspector nor PromoteRunToTemplateDraft may leak bob's "pay-wf" graph nodes/title.
	insp, err := wfSrv.GetRunInspector(as("alice"), connect.NewRequest(&workflowsv1.GetRunInspectorRequest{
		Namespace: roleTestNamespace, RunId: runResp.Msg.GetRun().GetRunId(),
	}))
	require.NoError(t, err)
	for _, n := range insp.Msg.GetNodes() {
		require.NotEqual(t, "incident-trigger", n.GetStepName())
		require.NotEqual(t, "Release diff", n.GetTitle())
	}

	promo, err := wfSrv.PromoteRunToTemplateDraft(as("alice"), connect.NewRequest(&workflowsv1.PromoteRunToTemplateDraftRequest{
		Namespace: roleTestNamespace, SourceRunId: runResp.Msg.GetRun().GetRunId(), DraftWorkflowId: "alice-promoted",
	}))
	require.NoError(t, err)
	for _, n := range promo.Msg.GetDefinition().GetDraft().GetNodes() {
		require.NotEqual(t, "collect-diff", n.GetId())
	}
}

func TestCreateWorkflowRunIsolatesDeduplicationAndCoalescingAcrossProjects(t *testing.T) {
	t.Parallel()
	base, _, _, as := newTwoProjectSecurityFixture(t)

	makeReq := func(project string) *paprikav1.CreateWorkflowRunRequest {
		return &paprikav1.CreateWorkflowRunRequest{
			Namespace:   roleTestNamespace,
			Project:     project,
			Application: "shared-app",
			PinnedWorkflow: &paprikav1.PinnedWorkflowVersionProto{
				WorkflowId: "wf-shared", Version: 1, Digest: "sha256:wf1",
			},
			TriggerPolicy: &paprikav1.WorkflowTriggerPolicyProto{
				IncidentCoalescing:  "coalesce_open",
				ResourceConcurrency: "forbid_overlap",
				ResourceLockKey:     "Deployment/shop/shared",
			},
			Trigger: &paprikav1.WorkflowTriggerDeliveryProto{
				SourceEventId: "evt-shared", TriggerId: "trig-shared", IncidentId: "INC-SHARED", ResourceKey: "Deployment/shop/shared",
			},
			Steps: []*paprikav1.WorkflowStepDefProto{
				{Name: "step1", Kind: "action", ActionId: "noop"},
			},
		}
	}

	bobRun, err := base.CreateWorkflowRun(as("bob"), connect.NewRequest(makeReq("payments")))
	require.NoError(t, err)
	require.Equal(t, "payments", bobRun.Msg.GetRun().GetProject())

	// alice submits identical source_event_id, trigger_id, incident_id, and resource_lock_key in project "own".
	// It must create an isolated run in "own" and NEVER deduplicate, coalesce, or block against "payments".
	aliceRun, err := base.CreateWorkflowRun(as("alice"), connect.NewRequest(makeReq("own")))
	require.NoError(t, err)
	require.Equal(t, "own", aliceRun.Msg.GetRun().GetProject())
	require.False(t, aliceRun.Msg.GetDeduplicated())
	require.False(t, aliceRun.Msg.GetCoalesced())
	require.NotEqual(t, bobRun.Msg.GetRun().GetRunId(), aliceRun.Msg.GetRun().GetRunId())

	// Verify bob's run was not mutated with any coalesced trigger from alice.
	bobGot, err := base.GetWorkflowRun(as("bob"), connect.NewRequest(&paprikav1.GetWorkflowRunRequest{
		Namespace: roleTestNamespace, RunId: bobRun.Msg.GetRun().GetRunId(),
	}))
	require.NoError(t, err)
	require.Empty(t, bobGot.Msg.GetRun().GetCoalescedTriggers())
}

func TestArtifactComposerRejectsCrossAppAndControlPlaneConfigMaps(t *testing.T) {
	t.Parallel()
	base, _, _, as := newTwoProjectSecurityFixture(t)

	immutable := true
	webApp := &pipelinesv1alpha1.Application{
		ObjectMeta: metav1.ObjectMeta{Namespace: roleTestNamespace, Name: "web", UID: "uid-web"},
		Spec:       pipelinesv1alpha1.ApplicationSpec{Project: "own"},
	}
	otherAppCM := &corev1.ConfigMap{
		ObjectMeta: metav1.ObjectMeta{
			Namespace: roleTestNamespace,
			Name:      "payments-api-snap-secret",
			Labels:    map[string]string{managedByLabel: "paprika", nameLabel: "payments-api"},
		},
		Immutable: &immutable,
		Data:      map[string]string{"manifests.yaml": "apiVersion: v1\nkind: ConfigMap\nmetadata:\n  name: secret\n"},
	}
	controlPlaneCM := &corev1.ConfigMap{
		ObjectMeta: metav1.ObjectMeta{
			Namespace: roleTestNamespace,
			Name:      "paprika-wfdef-deadbeef",
			Labels:    map[string]string{"paprika.io/kind": "workflow-definition", "paprika.io/project": "payments"},
		},
		Immutable: &immutable,
		Data:      map[string]string{"workflow-definition.json": `{"workflowId":"pay-wf"}`},
	}
	require.NoError(t, base.client.Create(t.Context(), webApp))
	require.NoError(t, base.client.Create(t.Context(), otherAppCM))
	require.NoError(t, base.client.Create(t.Context(), controlPlaneCM))

	for _, targetCM := range []string{otherAppCM.Name, controlPlaneCM.Name} {
		revResp, err := base.ReviewArtifactPublication(as("alice"), connect.NewRequest(&paprikav1.ReviewArtifactPublicationRequest{
			ApplicationNamespace: roleTestNamespace,
			ApplicationName:      "web",
			ConfigMapName:        targetCM,
			ManifestsYaml:        "apiVersion: v1\nkind: ConfigMap\nmetadata:\n  name: web-cfg\n  namespace: shop\n",
			Artifact: &paprikav1.VersionedArtifactIdentity{
				Repository: "https://github.com/org/web",
				Revision:   "abc1234",
				Version:    "1.0.0",
			},
		}))
		require.NoError(t, err)
		require.False(t, revResp.Msg.GetReadyToPublish())
		foundOwnershipConflict := false
		for _, issue := range revResp.Msg.GetValidationIssues() {
			if issue.GetCode() == "CONFIGMAP_OWNERSHIP_CONFLICT" && issue.GetBlocking() {
				foundOwnershipConflict = true
			}
			require.NotEqual(t, "COLLISION", issue.GetCode(), "must not leak existing content hash of unowned ConfigMap")
		}
		require.True(t, foundOwnershipConflict, "expected CONFIGMAP_OWNERSHIP_CONFLICT for %s", targetCM)

		// Direct ensureImmutableArtifactConfigMap call must also fail closed with PermissionDenied.
		_, _, ensureErr := base.ensureImmutableArtifactConfigMap(as("alice"), webApp, &evaluatedArtifactReview{
			cmName:       targetCM,
			manifestHash: "deadbeef",
			response:     &paprikav1.ReviewArtifactPublicationResponse{ReviewToken: "tok"},
		}, "apiVersion: v1\nkind: ConfigMap\n")
		require.Equal(t, connect.CodePermissionDenied, connect.CodeOf(ensureErr), "targetCM=%s", targetCM)
	}
}

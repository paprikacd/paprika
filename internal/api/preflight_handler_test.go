package apiserver

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"connectrpc.com/connect"
	"github.com/stretchr/testify/require"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	dynamicfake "k8s.io/client-go/dynamic/fake"
	k8stesting "k8s.io/client-go/testing"
	"sigs.k8s.io/controller-runtime/pkg/client"
	ctrlfake "sigs.k8s.io/controller-runtime/pkg/client/fake"

	clustersv1alpha1 "github.com/benebsworth/paprika/api/clusters/v1alpha1"
	pipelinesv1alpha1 "github.com/benebsworth/paprika/api/pipelines/v1alpha1"
	policyv1alpha1 "github.com/benebsworth/paprika/api/policy/v1alpha1"
	rolloutsv1alpha1 "github.com/benebsworth/paprika/api/rollouts/v1alpha1"
	"github.com/benebsworth/paprika/internal/api/auth"
	paprikav1 "github.com/benebsworth/paprika/internal/api/paprika/v1"
)

const preflightCandidateYAML = `apiVersion: apps/v1
kind: Deployment
metadata:
  name: checkout-api
  namespace: production
  labels:
    app: checkout-api
spec:
  replicas: 4
---
apiVersion: v1
kind: ConfigMap
metadata:
  name: checkout-flags
  namespace: production
data:
  checkout_v2: "true"
---
apiVersion: batch/v1
kind: Job
metadata:
  name: db-migrate
  namespace: production
  annotations:
    argocd.argoproj.io/hook: PreSync
    argocd.argoproj.io/hook-delete-policy: BeforeHookCreation
spec:
  template: {}
`

type preflightTestAuthorizer struct {
	allowRead  bool
	allowWrite bool
}

func (a preflightTestAuthorizer) Authorize(_ context.Context, _ *auth.Principal, action auth.Action, _ auth.Resource, _, _ string) error {
	if action == auth.ActionRead && a.allowRead {
		return nil
	}
	if action == auth.ActionWrite && a.allowWrite {
		return nil
	}
	return auth.ErrUnauthorized
}

func (a preflightTestAuthorizer) AuthorizedProjects(_ context.Context, _ *auth.Principal, action auth.Action, _ auth.Resource, candidates []auth.ProjectRef) ([]auth.ProjectRef, error) {
	if (action == auth.ActionRead && a.allowRead) || (action == auth.ActionWrite && a.allowWrite) {
		return candidates, nil
	}
	return nil, nil
}

type fixedPreflightClock struct {
	now time.Time
}

func (c fixedPreflightClock) Now() time.Time { return c.now }

func newPreflightTestServer(
	t *testing.T,
	ctrlObjs []client.Object,
	liveObjs []runtime.Object,
	opts ...ServerOption,
) (*PaprikaServer, *dynamicfake.FakeDynamicClient) {
	t.Helper()
	scheme := runtime.NewScheme()
	require.NoError(t, corev1.AddToScheme(scheme))
	require.NoError(t, pipelinesv1alpha1.AddToScheme(scheme))
	require.NoError(t, clustersv1alpha1.AddToScheme(scheme))
	require.NoError(t, policyv1alpha1.AddToScheme(scheme))
	require.NoError(t, rolloutsv1alpha1.AddToScheme(scheme))

	cl := ctrlfake.NewClientBuilder().
		WithScheme(scheme).
		WithObjects(ctrlObjs...).
		WithStatusSubresource(
			&pipelinesv1alpha1.Application{},
			&pipelinesv1alpha1.Release{},
			&pipelinesv1alpha1.Stage{},
			&clustersv1alpha1.Cluster{},
		).
		Build()

	dynScheme := runtime.NewScheme()
	dyn := dynamicfake.NewSimpleDynamicClientWithCustomListKinds(dynScheme, map[schema.GroupVersionResource]string{
		{Group: "apps", Version: "v1", Resource: "deployments"}: "DeploymentList",
		{Group: "", Version: "v1", Resource: "services"}:        "ServiceList",
		{Group: "", Version: "v1", Resource: "configmaps"}:      "ConfigMapList",
		{Group: "batch", Version: "v1", Resource: "jobs"}:       "JobList",
	}, liveObjs...)

	allOpts := append([]ServerOption{WithDynamicClient(dyn)}, opts...)
	return NewPaprikaServer(cl, nil, allOpts...), dyn
}

func installStrictDryRunReactor(t *testing.T, dyn *dynamicfake.FakeDynamicClient, rejectName string) *[]string {
	t.Helper()
	var recorded []string
	dyn.PrependReactor("create", "*", func(action k8stesting.Action) (bool, runtime.Object, error) {
		ca, ok := action.(k8stesting.CreateActionImpl)
		require.True(t, ok, "expected CreateActionImpl")
		require.True(t, slices.Contains(ca.CreateOptions.DryRun, metav1.DryRunAll), "create must specify dryRun=All")
		obj, ok := ca.GetObject().(*unstructured.Unstructured)
		require.True(t, ok, "expected *unstructured.Unstructured")
		recorded = append(recorded, "create:"+obj.GetKind()+"/"+obj.GetName())
		if rejectName != "" && obj.GetName() == rejectName {
			return true, nil, errors.New("admission webhook denied resource")
		}
		return true, obj, nil
	})
	dyn.PrependReactor("update", "*", func(action k8stesting.Action) (bool, runtime.Object, error) {
		ua, ok := action.(k8stesting.UpdateActionImpl)
		require.True(t, ok, "expected UpdateActionImpl")
		require.True(t, slices.Contains(ua.UpdateOptions.DryRun, metav1.DryRunAll), "update must specify dryRun=All")
		obj, ok := ua.GetObject().(*unstructured.Unstructured)
		require.True(t, ok, "expected *unstructured.Unstructured")
		recorded = append(recorded, "update:"+obj.GetKind()+"/"+obj.GetName())
		if rejectName != "" && obj.GetName() == rejectName {
			return true, nil, errors.New("admission webhook denied resource")
		}
		return true, obj, nil
	})
	dyn.PrependReactor("delete", "*", func(action k8stesting.Action) (bool, runtime.Object, error) {
		da, ok := action.(k8stesting.DeleteActionImpl)
		require.True(t, ok, "expected DeleteActionImpl")
		require.True(t, slices.Contains(da.DeleteOptions.DryRun, metav1.DryRunAll), "delete must specify dryRun=All")
		recorded = append(recorded, "delete:"+da.GetName())
		if rejectName != "" && da.GetName() == rejectName {
			return true, nil, errors.New("admission webhook denied delete")
		}
		return true, nil, nil
	})
	return &recorded
}

func TestGetDeploymentPreflight_DirectTargetDryRunPruneAndPolicies(t *testing.T) {
	t.Parallel()

	now := time.Date(2026, 11, 14, 10, 0, 0, 0, time.UTC)
	app := &pipelinesv1alpha1.Application{
		ObjectMeta: metav1.ObjectMeta{Name: "checkout", Namespace: "production"},
		Spec: pipelinesv1alpha1.ApplicationSpec{
			Project:     "payments",
			SyncOptions: &pipelinesv1alpha1.SyncOptions{Prune: true},
			Stages: []pipelinesv1alpha1.ApplicationPromotionStage{
				{
					Name:  "production",
					Ring:  1,
					Gates: []pipelinesv1alpha1.GateConfig{{Type: "smoke-test", Endpoint: "https://checkout.internal/healthz"}},
				},
			},
		},
		Status: pipelinesv1alpha1.ApplicationStatus{
			ReleaseRef:   "checkout-v2-8-1",
			CurrentStage: "production",
			Resources: []pipelinesv1alpha1.ResourceSync{
				{Kind: "Deployment", Name: "checkout-api", Namespace: "production"},
				{Kind: "Service", Name: "checkout-legacy", Namespace: "production"},
				{Kind: "Service", Name: "checkout-keep", Namespace: "production"},
			},
		},
	}
	stage := &pipelinesv1alpha1.Stage{
		ObjectMeta: metav1.ObjectMeta{Name: "checkout-production", Namespace: "production"},
		Spec: pipelinesv1alpha1.StageSpec{
			Name:  "production",
			Gates: []pipelinesv1alpha1.GateConfig{{Type: "smoke-test", Endpoint: "https://checkout.internal/healthz"}},
		},
	}
	release := &pipelinesv1alpha1.Release{
		ObjectMeta: metav1.ObjectMeta{
			Name:        "checkout-v2-8-1",
			Namespace:   "production",
			Annotations: map[string]string{rollbackSourceRevisionAnnotation: "v2.8.1"},
		},
		Spec:   pipelinesv1alpha1.ReleaseSpec{Target: "checkout-production"},
		Status: pipelinesv1alpha1.ReleaseStatus{RenderedManifestSnapshot: "checkout-snap-v2-8-1"},
	}
	snapCM := &corev1.ConfigMap{
		ObjectMeta: metav1.ObjectMeta{Name: "checkout-snap-v2-8-1", Namespace: "production"},
		Data:       map[string]string{"manifests.yaml": preflightCandidateYAML},
	}
	enforcePolicy := &policyv1alpha1.Policy{
		ObjectMeta: metav1.ObjectMeta{Name: "require-team-label"},
		Spec: policyv1alpha1.PolicySpec{
			Severity:      policyv1alpha1.PolicySeverityCritical,
			DefaultAction: policyv1alpha1.PolicyActionEnforce,
			Match:         policyv1alpha1.PolicyMatch{Kinds: []string{"Deployment"}},
			Expression:    `"team" in labels`,
		},
	}

	liveDeploy := &unstructured.Unstructured{
		Object: map[string]any{
			"apiVersion": "apps/v1",
			"kind":       "Deployment",
			"metadata": map[string]any{
				"name":            "checkout-api",
				"namespace":       "production",
				"resourceVersion": "42",
			},
			"spec": map[string]any{"replicas": int64(2)},
		},
	}
	liveLegacySvc := &unstructured.Unstructured{
		Object: map[string]any{
			"apiVersion": "v1",
			"kind":       "Service",
			"metadata": map[string]any{
				"name":            "checkout-legacy",
				"namespace":       "production",
				"resourceVersion": "11",
			},
		},
	}
	liveKeepSvc := &unstructured.Unstructured{
		Object: map[string]any{
			"apiVersion": "v1",
			"kind":       "Service",
			"metadata": map[string]any{
				"name":            "checkout-keep",
				"namespace":       "production",
				"resourceVersion": "12",
				"annotations":     map[string]any{"paprika.io/prune": "false"},
			},
		},
	}

	srv, dyn := newPreflightTestServer(
		t,
		[]client.Object{app, stage, release, snapCM, enforcePolicy},
		[]runtime.Object{liveDeploy, liveLegacySvc, liveKeepSvc},
		WithAuthorizer(preflightTestAuthorizer{allowRead: true, allowWrite: true}),
	)
	srv.Clock = fixedPreflightClock{now: now}
	dryRunCalls := installStrictDryRunReactor(t, dyn, "")

	ctx := auth.WithPrincipal(context.Background(), &auth.Principal{Subject: "operator@acme.io"})
	resp, err := srv.GetDeploymentPreflight(ctx, connect.NewRequest(&paprikav1.GetDeploymentPreflightRequest{
		Namespace:        "production",
		Name:             "checkout",
		IncludeAdmission: true,
	}))
	require.NoError(t, err)
	msg := resp.Msg

	require.Equal(t, paprikav1.DataState_DATA_STATE_OK, msg.State)
	require.True(t, msg.NoChangesApplied)
	require.Equal(t, "v2.8.1", msg.CandidateVersion)
	require.NotEmpty(t, msg.PlanId)
	require.NotEmpty(t, msg.ContentHash)
	require.NotEmpty(t, msg.ConfigHash)
	require.Equal(t, now.UnixMilli(), msg.ObservedAtUnixMs)
	require.Equal(t, now.Add(15*time.Minute).UnixMilli(), msg.ExpiresAtUnixMs)
	require.Contains(t, msg.PointInTimeNotice, "no changes were applied")
	require.Contains(t, msg.RevalidationNotice, "revalidates")

	// Capabilities remain explicit and separate.
	require.Equal(t, paprikav1.PreflightCapabilityState_PREFLIGHT_CAPABILITY_STATE_SUPPORTED, msg.ApplyCapability.State)
	require.Equal(t, paprikav1.PreflightCapabilityState_PREFLIGHT_CAPABILITY_STATE_SUPPORTED, msg.ReadCapability.State)
	require.Equal(t, paprikav1.PreflightCapabilityState_PREFLIGHT_CAPABILITY_STATE_SUPPORTED, msg.VerificationCapability.State)
	require.Equal(t, paprikav1.PreflightCapabilityState_PREFLIGHT_CAPABILITY_STATE_SUPPORTED, msg.HooksCapability.State)
	require.Equal(t, paprikav1.PreflightCapabilityState_PREFLIGHT_CAPABILITY_STATE_NOT_CHECKED, msg.RolloutCapability.State)
	require.Equal(t, paprikav1.PreflightCapabilityState_PREFLIGHT_CAPABILITY_STATE_SUPPORTED, msg.AdmissionCapability.State)

	// Verify exact resource actions (Update, Create, Proposed prune, Prune protected) and hook separation.
	byName := make(map[string]*paprikav1.PreflightResourceEntry, len(msg.Resources))
	for _, r := range msg.Resources {
		byName[r.Name] = r
	}
	require.Len(t, msg.Resources, 4)
	require.Equal(t, paprikav1.PreflightOperationAction_PREFLIGHT_OPERATION_ACTION_UPDATE, byName["checkout-api"].Action)
	require.Equal(t, paprikav1.PreflightResourceStatus_PREFLIGHT_RESOURCE_STATUS_ADMISSION_PASSED, byName["checkout-api"].Status)
	require.Equal(t, paprikav1.PreflightOperationAction_PREFLIGHT_OPERATION_ACTION_CREATE, byName["checkout-flags"].Action)
	require.Equal(t, paprikav1.PreflightResourceStatus_PREFLIGHT_RESOURCE_STATUS_ADMISSION_PASSED, byName["checkout-flags"].Status)
	require.Equal(t, paprikav1.PreflightOperationAction_PREFLIGHT_OPERATION_ACTION_PROPOSED_PRUNE, byName["checkout-legacy"].Action)
	require.Equal(t, paprikav1.PreflightResourceStatus_PREFLIGHT_RESOURCE_STATUS_REVIEW, byName["checkout-legacy"].Status)
	require.Equal(t, paprikav1.PreflightOperationAction_PREFLIGHT_OPERATION_ACTION_PRUNE_PROTECTED, byName["checkout-keep"].Action)
	require.True(t, byName["checkout-keep"].PruneProtected)

	// Declared PreSync hook is classified separately and never executed.
	require.Len(t, msg.Hooks, 1)
	require.Equal(t, "db-migrate", msg.Hooks[0].Name)
	require.Equal(t, "PreSync", msg.Hooks[0].Phase)

	// Protected resource never even receives a dry-run delete.
	require.ElementsMatch(t, []string{
		"update:Deployment/checkout-api",
		"create:ConfigMap/checkout-flags",
		"delete:checkout-legacy",
	}, *dryRunCalls)
	require.Equal(t, uint32(3), msg.AdmissionPassedCount)

	// Mixed-evidence guarantee: 3 server admission passes NEVER clear enforced local policy failure!
	require.Equal(t, uint32(1), msg.LocalPolicyFailedCount)
	require.Len(t, msg.LocalPolicyFindings, 1)
	require.False(t, msg.LocalPolicyFindings[0].Passed)
	require.NotEmpty(t, msg.Blockers)
	require.Contains(t, msg.Blockers[0], "enforced local policy")
}

func TestGetDeploymentPreflight_AgentClusterNeverReadsManagementCluster(t *testing.T) {
	t.Parallel()

	agentCluster := &clustersv1alpha1.Cluster{
		ObjectMeta: metav1.ObjectMeta{Name: "edge-syd", Namespace: "fleet"},
		Spec:       clustersv1alpha1.ClusterSpec{Mode: clustersv1alpha1.ClusterModeAgent},
		Status:     clustersv1alpha1.ClusterStatus{Phase: clustersv1alpha1.ClusterPhaseHealthy},
	}
	stage := &pipelinesv1alpha1.Stage{
		ObjectMeta: metav1.ObjectMeta{Name: "checkout-edge", Namespace: "production"},
		Spec: pipelinesv1alpha1.StageSpec{
			Name:    "edge",
			Cluster: pipelinesv1alpha1.ClusterRef{Name: "edge-syd", Namespace: "fleet"},
		},
	}
	app := &pipelinesv1alpha1.Application{
		ObjectMeta: metav1.ObjectMeta{Name: "checkout", Namespace: "production"},
		Spec:       pipelinesv1alpha1.ApplicationSpec{Project: "payments"},
		Status:     pipelinesv1alpha1.ApplicationStatus{ReleaseRef: "checkout-v2-8-1"},
	}
	release := &pipelinesv1alpha1.Release{
		ObjectMeta: metav1.ObjectMeta{
			Name:        "checkout-v2-8-1",
			Namespace:   "production",
			Annotations: map[string]string{rollbackSourceRevisionAnnotation: "v2.8.1"},
		},
		Spec:   pipelinesv1alpha1.ReleaseSpec{Target: "checkout-edge"},
		Status: pipelinesv1alpha1.ReleaseStatus{RenderedManifestSnapshot: "checkout-snap"},
	}
	snapCM := &corev1.ConfigMap{
		ObjectMeta: metav1.ObjectMeta{Name: "checkout-snap", Namespace: "production"},
		Data:       map[string]string{"manifests.yaml": preflightCandidateYAML},
	}

	srv, mgmtDyn := newPreflightTestServer(
		t,
		[]client.Object{agentCluster, stage, app, release, snapCM},
		nil,
		WithAuthorizer(preflightTestAuthorizer{allowRead: true, allowWrite: true}),
	)

	ctx := auth.WithPrincipal(context.Background(), &auth.Principal{Subject: "operator@acme.io"})
	resp, err := srv.GetDeploymentPreflight(ctx, connect.NewRequest(&paprikav1.GetDeploymentPreflightRequest{
		Namespace:        "production",
		Name:             "checkout",
		IncludeAdmission: true,
	}))
	require.NoError(t, err)
	msg := resp.Msg

	// Management cluster dynamic client must NEVER be queried for a satellite target.
	require.Empty(t, mgmtDyn.Actions(), "management cluster dynamic client must not be touched for agent target")

	require.Equal(t, "agent", msg.Target.ClusterMode)
	require.Equal(t, paprikav1.PreflightCapabilityState_PREFLIGHT_CAPABILITY_STATE_SUPPORTED, msg.ApplyCapability.State)
	require.Equal(t, paprikav1.PreflightCapabilityState_PREFLIGHT_CAPABILITY_STATE_UNSUPPORTED, msg.ReadCapability.State)
	require.Equal(t, paprikav1.PreflightCapabilityState_PREFLIGHT_CAPABILITY_STATE_UNSUPPORTED, msg.HooksCapability.State)
	require.Equal(t, paprikav1.PreflightCapabilityState_PREFLIGHT_CAPABILITY_STATE_UNSUPPORTED, msg.RolloutCapability.State)
	require.Equal(t, paprikav1.PreflightCapabilityState_PREFLIGHT_CAPABILITY_STATE_UNSUPPORTED, msg.AdmissionCapability.State)

	// Required hook on agent cluster produces an explicit blocker and Unknown sync actions.
	require.NotEmpty(t, msg.Blockers)
	require.Contains(t, msg.Blockers[0], "db-migrate")
	for _, r := range msg.Resources {
		require.Equal(t, paprikav1.PreflightOperationAction_PREFLIGHT_OPERATION_ACTION_UNKNOWN, r.Action)
		require.Equal(t, paprikav1.PreflightResourceStatus_PREFLIGHT_RESOURCE_STATUS_UNKNOWN, r.Status)
	}
}

func TestGetDeploymentPreflight_ReadOnlyCallerSkipsAdmission(t *testing.T) {
	t.Parallel()

	app := &pipelinesv1alpha1.Application{
		ObjectMeta: metav1.ObjectMeta{Name: "checkout", Namespace: "production"},
		Spec: pipelinesv1alpha1.ApplicationSpec{
			Project: "payments",
			Stages:  []pipelinesv1alpha1.ApplicationPromotionStage{{Name: "production", Ring: 1}},
		},
		Status: pipelinesv1alpha1.ApplicationStatus{ReleaseRef: "checkout-v2-8-1"},
	}
	release := &pipelinesv1alpha1.Release{
		ObjectMeta: metav1.ObjectMeta{
			Name:        "checkout-v2-8-1",
			Namespace:   "production",
			Annotations: map[string]string{rollbackSourceRevisionAnnotation: "v2.8.1"},
		},
		Status: pipelinesv1alpha1.ReleaseStatus{RenderedManifestSnapshot: "checkout-snap"},
	}
	snapCM := &corev1.ConfigMap{
		ObjectMeta: metav1.ObjectMeta{Name: "checkout-snap", Namespace: "production"},
		Data:       map[string]string{"manifests.yaml": preflightCandidateYAML},
	}

	srv, dyn := newPreflightTestServer(
		t,
		[]client.Object{app, release, snapCM},
		nil,
		WithAuthorizer(preflightTestAuthorizer{allowRead: true, allowWrite: false}),
	)

	ctx := auth.WithPrincipal(context.Background(), &auth.Principal{Subject: "viewer@acme.io"})
	resp, err := srv.GetDeploymentPreflight(ctx, connect.NewRequest(&paprikav1.GetDeploymentPreflightRequest{
		Namespace:        "production",
		Name:             "checkout",
		IncludeAdmission: true,
	}))
	require.NoError(t, err)
	msg := resp.Msg

	require.Equal(t, paprikav1.PreflightCapabilityState_PREFLIGHT_CAPABILITY_STATE_SUPPORTED, msg.ReadCapability.State)
	require.Equal(t, paprikav1.PreflightCapabilityState_PREFLIGHT_CAPABILITY_STATE_NOT_CHECKED, msg.AdmissionCapability.State)
	require.Contains(t, msg.AdmissionCapability.Detail, "Write authorization")

	for _, action := range dyn.Actions() {
		require.Equal(t, "get", action.GetVerb(), "read-only preflight must never call create/update/delete")
	}
}

func TestGetDeploymentPreflight_AdmissionRejectionAndNotConfigured(t *testing.T) {
	t.Parallel()

	// Unconfigured control-plane client.
	emptySrv := NewPaprikaServer(nil, nil)
	ncResp, err := emptySrv.GetDeploymentPreflight(context.Background(), connect.NewRequest(&paprikav1.GetDeploymentPreflightRequest{
		Namespace: "production",
		Name:      "checkout",
	}))
	require.NoError(t, err)
	require.Equal(t, paprikav1.DataState_DATA_STATE_NOT_CONFIGURED, ncResp.Msg.State)
	require.True(t, ncResp.Msg.NoChangesApplied)

	// Admission rejection blocks the resource and populates blockers.
	app := &pipelinesv1alpha1.Application{
		ObjectMeta: metav1.ObjectMeta{Name: "checkout", Namespace: "production"},
		Spec: pipelinesv1alpha1.ApplicationSpec{
			Project: "payments",
			Stages:  []pipelinesv1alpha1.ApplicationPromotionStage{{Name: "production", Ring: 1}},
		},
		Status: pipelinesv1alpha1.ApplicationStatus{ReleaseRef: "checkout-v2-8-1"},
	}
	release := &pipelinesv1alpha1.Release{
		ObjectMeta: metav1.ObjectMeta{
			Name:        "checkout-v2-8-1",
			Namespace:   "production",
			Annotations: map[string]string{rollbackSourceRevisionAnnotation: "v2.8.1"},
		},
		Status: pipelinesv1alpha1.ReleaseStatus{RenderedManifestSnapshot: "checkout-snap"},
	}
	snapCM := &corev1.ConfigMap{
		ObjectMeta: metav1.ObjectMeta{Name: "checkout-snap", Namespace: "production"},
		Data:       map[string]string{"manifests.yaml": preflightCandidateYAML},
	}

	srv, dyn := newPreflightTestServer(
		t,
		[]client.Object{app, release, snapCM},
		nil,
		WithAuthorizer(preflightTestAuthorizer{allowRead: true, allowWrite: true}),
	)
	_ = installStrictDryRunReactor(t, dyn, "checkout-flags")

	ctx := auth.WithPrincipal(context.Background(), &auth.Principal{Subject: "operator@acme.io"})
	resp, err := srv.GetDeploymentPreflight(ctx, connect.NewRequest(&paprikav1.GetDeploymentPreflightRequest{
		Namespace:        "production",
		Name:             "checkout",
		IncludeAdmission: true,
	}))
	require.NoError(t, err)
	msg := resp.Msg

	require.Equal(t, paprikav1.PreflightCapabilityState_PREFLIGHT_CAPABILITY_STATE_FAILED, msg.AdmissionCapability.State)
	require.Equal(t, uint32(1), msg.AdmissionFailedCount)
	require.NotEmpty(t, msg.Blockers)

	// Missing explicit stage returns CodeNotFound.
	_, err = srv.GetDeploymentPreflight(ctx, connect.NewRequest(&paprikav1.GetDeploymentPreflightRequest{
		Namespace: "production",
		Name:      "checkout",
		Stage:     "nonexistent-stage",
	}))
	require.Error(t, err)
	require.Equal(t, connect.CodeNotFound, connect.CodeOf(err))
}

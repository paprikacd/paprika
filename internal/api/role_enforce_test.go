package apiserver

import (
	"context"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"connectrpc.com/connect"
	"github.com/stretchr/testify/require"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"

	corev1alpha1 "github.com/benebsworth/paprika/api/core/v1alpha1"
	pipelinesv1alpha1 "github.com/benebsworth/paprika/api/pipelines/v1alpha1"
	rolloutsv1alpha1 "github.com/benebsworth/paprika/api/rollouts/v1alpha1"
	"github.com/benebsworth/paprika/internal/api/auth"
	streamv1 "github.com/benebsworth/paprika/internal/api/paprika/stream/v1"
	paprikav1 "github.com/benebsworth/paprika/internal/api/paprika/v1"
	"github.com/benebsworth/paprika/internal/api/paprika/v1/v1connect"
	"github.com/benebsworth/paprika/internal/audit"
	"github.com/benebsworth/paprika/internal/engine"
	"github.com/benebsworth/paprika/internal/fleet"
	"github.com/benebsworth/paprika/internal/stream"
)

// newEnforceCase serves project "own" with the applications web, docs and
// ledger, where dee deploys and reads web, reads docs, and maintains nothing.
func newEnforceCase(t *testing.T) (roleTestCase, func(who string) context.Context) {
	t.Helper()
	c := newRoleTestCase(t, nil,
		roleTestApplication("web", roleTestWritable),
		roleTestApplication("docs", roleTestWritable),
		roleTestApplication("ledger", roleTestWritable),
	)
	var project corev1alpha1.AppProject
	require.NoError(t, c.cl.Get(t.Context(), client.ObjectKey{Namespace: roleTestNamespace, Name: roleTestWritable}, &project))
	project.Spec.Roles = []corev1alpha1.AppProjectRole{
		{Name: "deployers", Role: "deployer", Subjects: []string{"dee"}, Applications: []string{"web"}},
		{Name: "readers", Role: "viewer", Subjects: []string{"dee"}, Applications: []string{"docs"}},
		{Name: "approvers", Role: "approver", Subjects: []string{"ann"}},
		{Name: "maintainers", Role: "maintainer", Subjects: []string{"max"}, Applications: []string{"web", "new-*"}},
	}
	require.NoError(t, c.cl.Update(t.Context(), &project))
	authorizer, err := auth.BuildAuthorizer(auth.Config{Enabled: true, Roles: &auth.RoleConfig{Mode: auth.ModeEnforce, Owners: []string{"root"}}}, c.cl)
	require.NoError(t, err)
	index := fleet.NewIndex()
	key := fleet.ProjectKey{Namespace: roleTestNamespace, Name: roleTestWritable}
	summaries := make([]fleet.ApplicationSummary, 0, 3)
	for _, name := range []string{"web", "docs", "ledger"} {
		summaries = append(summaries, fleet.ApplicationSummary{Identity: types.NamespacedName{Namespace: roleTestNamespace, Name: name}, Project: key})
	}
	installFleetAuthorizationSnapshot(t, index, summaries)
	c.srv = NewPaprikaServer(c.cl, nil, WithAuthorizer(authorizer), WithFleetIndex(index), WithControlPlaneNamespace(roleTestNamespace))
	return c, func(who string) context.Context {
		return auth.WithPermission(auth.WithPrincipal(context.Background(), &auth.Principal{Subject: who}), auth.PermissionApplicationsView)
	}
}

// Every list shows the applications someone has a role for, and says what they
// may do with each.
func TestEnforceShowsApplicationsByRole(t *testing.T) {
	t.Parallel()
	c, as := newEnforceCase(t)
	for who, want := range map[string][]string{
		"dee": {"docs", "web"}, "ann": {"docs", "ledger", "web"}, "max": {"web"}, "root": {"docs", "ledger", "web"}, "stranger": {},
	} {
		listed, err := c.srv.ListApplications(as(who), connect.NewRequest(&paprikav1.ListApplicationsRequest{}))
		require.NoError(t, err)
		require.ElementsMatch(t, want, collect(listed.Msg.Applications, (*paprikav1.Application).GetName), who)

		queried, err := c.srv.QueryApplications(as(who), connect.NewRequest(&paprikav1.QueryApplicationsRequest{}))
		require.NoError(t, err)
		require.ElementsMatch(t, want, collect(queried.Msg.Applications, func(a *paprikav1.ApplicationSummary) string { return a.GetIdentity().GetName() }), who)
	}

	capabilities := func(who string) map[string][]paprikav1.FleetCapability {
		queried, err := c.srv.QueryApplications(as(who), connect.NewRequest(&paprikav1.QueryApplicationsRequest{}))
		require.NoError(t, err)
		got := map[string][]paprikav1.FleetCapability{}
		for _, app := range queried.Msg.Applications {
			got[app.GetIdentity().GetName()] = app.GetCapabilities()
		}
		return got
	}
	dee := capabilities("dee")
	require.Contains(t, dee["web"], paprikav1.FleetCapability_FLEET_CAPABILITY_APPLICATION_SYNC)
	require.NotContains(t, dee["web"], paprikav1.FleetCapability_FLEET_CAPABILITY_GATE_APPROVE, "someone who deploys doesn't approve")
	require.Empty(t, dee["docs"])
	require.Equal(t, []paprikav1.FleetCapability{paprikav1.FleetCapability_FLEET_CAPABILITY_GATE_APPROVE}, capabilities("ann")["ledger"])
}

// A Rollout from someone's own manifests names its application and no project.
// Whoever may see the application sees it too.
func TestEnforceFindsTheProjectOfAnUnlabeledObject(t *testing.T) {
	t.Parallel()
	c, as := newEnforceCase(t)
	for _, name := range []string{"web", "ledger"} {
		require.NoError(t, c.cl.Create(t.Context(), &rolloutsv1alpha1.Rollout{ObjectMeta: metav1.ObjectMeta{
			Name: name + "-own", Namespace: roleTestNamespace, Labels: map[string]string{engine.ApplicationNameLabelKey: name},
		}}))
	}
	for who, want := range map[string][]string{"dee": {"web-own"}, "ann": {"ledger-own", "web-own"}, "stranger": {}} {
		listed, err := c.srv.ListRollouts(as(who), connect.NewRequest(&paprikav1.ListRolloutsRequest{}))
		require.NoError(t, err)
		var own []string
		for _, name := range collect(listed.Msg.Rollouts, (*paprikav1.Rollout).GetName) {
			if strings.HasSuffix(name, "-own") {
				own = append(own, name)
			}
		}
		require.ElementsMatch(t, want, own, who)
	}
}

// A bundle can only create or replace an application the caller has a role for.
func TestEnforceChecksTheApplicationInABundle(t *testing.T) {
	t.Parallel()
	c, as := newEnforceCase(t)
	apply := func(who, name, namespace string) error {
		ctx := auth.WithPermission(as(who), auth.PermissionApplicationsEdit)
		_, err := c.srv.ApplyBundle(ctx, connect.NewRequest(&paprikav1.ApplyBundleRequest{
			Name: name, Namespace: namespace, Project: roleTestWritable, Manifests: sampleManifests(),
		}))
		return err
	}
	for name, who := range map[string]string{"ledger": "max", "web": "dee", "docs": "ann"} {
		require.Equal(t, connect.CodePermissionDenied, connect.CodeOf(apply(who, name, roleTestNamespace)), "%s on %s", who, name)
	}
	require.Equal(t, connect.CodePermissionDenied, connect.CodeOf(apply("max", "new-one", "elsewhere")))
	var namespace corev1.Namespace
	require.Error(t, c.cl.Get(t.Context(), client.ObjectKey{Name: "elsewhere"}, &namespace), "a refused bundle creates no namespace")

	require.NoError(t, apply("max", "new-one", roleTestNamespace))
	var app pipelinesv1alpha1.Application
	require.NoError(t, c.cl.Get(t.Context(), client.ObjectKey{Namespace: roleTestNamespace, Name: "new-one"}, &app))
}

func TestEnforceFiltersTheStream(t *testing.T) {
	t.Parallel()
	c, as := newEnforceCase(t)
	srv := NewStreamServer(c.srv)
	ingest(srv.ensureStreamEngine(), "web", "docs", "ledger", "unlabelled")
	srv.ensureStreamEngine().Ingest(&stream.Record{
		Signal: stream.SignalK8sEvent, Severity: stream.SeverityCritical, Source: "k8s/events", WireEncoding: stream.WireK8sProtobuf,
		Entity: stream.EntityKey{Cluster: "prod", Kind: "Node", Name: "node-1"}, Summary: "node",
	})
	// The empty name is the node, which belongs to no namespace.
	for who, want := range map[string][]string{"dee": {"docs", "web"}, "max": {"web"}, "stranger": nil, "root": {"", "docs", "ledger", "unlabelled", "web"}} {
		snapshot, err := srv.GetStreamSnapshot(as(who), connect.NewRequest(&streamv1.GetStreamSnapshotRequest{}))
		require.NoError(t, err)
		seen := collect(snapshot.Msg.GetRecords(), func(r *streamv1.StreamRecord) string { return r.GetEntity().GetApplication() })
		slices.Sort(seen)
		require.ElementsMatch(t, want, slices.Compact(seen), who)
	}
}

func TestRestartAndScaleNeedLessThanAPatch(t *testing.T) {
	t.Parallel()
	for patch, want := range map[string]bool{
		`{"spec":{"replicas":3}}`:       true,
		` { "spec": {"replicas": 0} } `: true,
		`{"spec":{"template":{"metadata":{"annotations":{"kubectl.kubernetes.io/restartedAt":"2026-12-25T00:00:00Z"}}}}}`: true,
		`{"spec":{"replicas":3,"paused":true}}`:                            false,
		`{"spec":{"replicas":"3"}}`:                                        false,
		`{"spec":{"replicas":null}}`:                                       false,
		`{"spec":{"paused":true}}`:                                         false,
		`{"spec":{"replicas":3},"metadata":{"labels":{"a":"b"}}}`:          false,
		`{"spec":{"paused":true},"spec":{"replicas":3}}`:                   false,
		`{"spec":{"template":{"metadata":{"annotations":{"other":"x"}}}}}`: false,
		`{"spec":{"template":{"spec":{"serviceAccountName":"admin"}}}}`:    false,
		`[{"op":"replace","path":"/spec/replicas","value":3}]`:             false,
		`{}`: false, ``: false, `null`: false, `{"spec":`: false,
	} {
		require.Equal(t, want, restartsOrScales([]byte(patch)), patch)
	}

	c, as := newEnforceCase(t)
	patch := func(who, body string) connect.Code {
		ctx := auth.WithPermission(as(who), auth.PermissionApplicationsRestart)
		_, err := c.srv.ApplyResourcePatch(ctx, connect.NewRequest(&paprikav1.ApplyResourcePatchRequest{
			Namespace: roleTestNamespace, Name: "web", Kind: "Deployment", ResourceName: "web", Patch: body,
		}))
		return connect.CodeOf(err)
	}
	const scale, pause = `{"spec":{"replicas":3}}`, `{"spec":{"paused":true}}`
	// The test server has no cluster behind it, so an allowed patch stops there.
	require.Equal(t, connect.CodeUnavailable, patch("dee", scale))
	require.Equal(t, connect.CodePermissionDenied, patch("dee", pause))
	require.Equal(t, connect.CodeUnavailable, patch("max", pause))
	require.Equal(t, connect.CodePermissionDenied, patch("ann", scale))
}

// A change that is refused is recorded, with the agent that asked for it.
func TestARefusedChangeIsRecorded(t *testing.T) {
	t.Parallel()
	recorder := &recordingAuditor{}
	secret := []byte("0123456789abcdef0123456789abcdef")
	c, _ := newEnforceCase(t)
	interceptor, err := auth.Interceptor(t.Context(), auth.Config{Enabled: true, TokenSecret: secret, Roles: &auth.RoleConfig{
		Mode: auth.ModeEnforce, Owners: []string{"root"}, Refused: AuditRefusals(recorder),
	}}, c.cl)
	require.NoError(t, err)
	_, handler := v1connect.NewPaprikaServiceHandler(c.srv, connect.WithInterceptors(interceptor))
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)
	client := v1connect.NewPaprikaServiceClient(server.Client(), server.URL)
	token, err := auth.IssueTokenWithOptions(auth.TokenOptions{Subject: "root", Agent: "Claude", Audience: auth.ConsoleAPIAudience, Secret: secret})
	require.NoError(t, err)

	reject := connect.NewRequest(&paprikav1.RejectGateRequest{Name: "web", Namespace: roleTestNamespace})
	reject.Header().Set("Authorization", "Bearer "+token)
	_, err = client.RejectGate(t.Context(), reject)
	require.Equal(t, connect.CodePermissionDenied, connect.CodeOf(err))
	require.Len(t, recorder.events, 1)
	require.Equal(t, "reject", recorder.events[0].Action)
	require.Equal(t, "root", recorder.events[0].Principal)
	require.Equal(t, "Claude", recorder.events[0].Extra["agent"])
	require.False(t, recorder.events[0].Success)
	require.Contains(t, recorder.events[0].Error, "the most an agent may do")
}

type recordingAuditor struct{ events []audit.Event }

func (r *recordingAuditor) Record(_ context.Context, event audit.Event) {
	r.events = append(r.events, event)
}

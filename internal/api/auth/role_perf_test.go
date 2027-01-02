package auth

import (
	"context"
	"fmt"
	"testing"

	"github.com/stretchr/testify/require"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	toolscache "k8s.io/client-go/tools/cache"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	corev1alpha1 "github.com/benebsworth/paprika/api/core/v1alpha1"
)

func buildRolePerfFixture(tb testing.TB, count int) (
	authz *enforcingAuthorizer,
	candidates []ProjectRef,
	objects []client.Object,
) {
	tb.Helper()
	indexer := toolscache.NewIndexer(toolscache.MetaNamespaceKeyFunc, toolscache.Indexers{})
	objects = make([]client.Object, 0, count)
	candidates = make([]ProjectRef, 0, count)
	for i := range count {
		ns := fmt.Sprintf("ns-%02d", i%10)
		name := fmt.Sprintf("proj-%03d", i)
		roles := []corev1alpha1.AppProjectRole{
			{Name: "other", Subjects: []string{"group:other"}, Role: string(RoleViewer)},
		}
		switch i % 4 {
		case 0:
			roles = append(roles, corev1alpha1.AppProjectRole{
				Name: "ops-viewer", Subjects: []string{"group:ops"}, Role: string(RoleViewer),
			})
		case 1:
			roles = append(roles, corev1alpha1.AppProjectRole{
				Name: "alice-scoped", Subjects: []string{"user:alice@example.com"}, Role: string(RoleDeployer),
				Applications: []string{"checkout-*"},
			})
		case 2:
			roles = append(roles, corev1alpha1.AppProjectRole{
				Name: "legacy-rw", Subjects: []string{"alice"}, Actions: []string{string(ActionRead), string(ActionWrite)},
			})
		}
		ap := &corev1alpha1.AppProject{
			ObjectMeta: metav1.ObjectMeta{Namespace: ns, Name: name},
			Spec:       corev1alpha1.AppProjectSpec{Roles: roles},
		}
		require.NoError(tb, indexer.Add(ap))
		objects = append(objects, ap)
		candidates = append(candidates, ProjectRef{Namespace: ns, Name: name})
	}

	rules := []RBACRule{
		{Subjects: []string{"group:platform"}, Role: RoleMaintainer, Namespaces: []string{"ns-00", "ns-01"}},
		{Subjects: []string{"user:sre@example.com"}, Role: RoleViewer, Namespaces: []string{"*"}, Projects: []string{"proj-003", "proj-007"}},
		{Subjects: []string{"group:ops", "alice", "user:alice@example.com"}, Actions: []string{string(ActionRead), string(ActionWrite)}, Resources: []string{string(ResourceApplications), string(ResourceCompute)}, Namespaces: []string{"ns-00", "ns-01", "ns-02", "ns-03", "ns-04", "ns-05"}, Projects: []string{"*"}},
	}
	projects := NewProjectAuthorizer(&informerBackedReader{
		Reader:   fake.NewClientBuilder().WithObjects(objects...).Build(),
		informer: &stubInformer{indexer: indexer},
	})
	model := newRoleModel(rules, []string{"group:owners", "user:owner@example.com"}, projects)
	return &enforcingAuthorizer{model: model}, candidates, objects
}

func TestEnforcingAuthorizerAuthorizedProjectsMatchesAuthorize(t *testing.T) {
	t.Parallel()

	authz, candidates, _ := buildRolePerfFixture(t, 40)
	candidates = append(candidates,
		ProjectRef{Namespace: "ns-00", Name: "missing-proj"},
		ProjectRef{Namespace: "ns-00", Name: ""},
		ProjectRef{Namespace: "", Name: "proj-000"},
	)

	principals := []*Principal{
		nil,
		{Subject: "owner-1", Groups: []string{"owners"}},
		{Subject: "owner-email", Email: "OWNER@example.com", EmailVerified: true},
		{Subject: "alice", Email: "alice@example.com", EmailVerified: true, Groups: []string{"ops"}},
		{Subject: "alice-unverified", Email: "alice@example.com", EmailVerified: false, Groups: []string{"ops"}},
		{Subject: "alice-agent", Agent: "claude", Email: "alice@example.com", EmailVerified: true, Groups: []string{"owners"}},
		{Subject: "plat", Groups: []string{"platform"}},
		{Subject: "sre", Email: "sre@example.com", EmailVerified: true},
		{Subject: "nobody"},
	}

	contexts := []struct {
		name string
		ctx  context.Context
	}{
		{name: "plain", ctx: context.Background()},
		{name: "first-named", ctx: withFirstCheck(context.Background(), true)},
		{name: "first-unnamed", ctx: withFirstCheck(context.Background(), false)},
		{name: "with-app", ctx: WithApplication(context.Background(), "checkout-api")},
		{name: "with-perm-sync", ctx: WithPermission(context.Background(), PermissionApplicationsSync)},
		{name: "with-perm-delete", ctx: WithPermission(context.Background(), PermissionApplicationsDelete)},
	}

	for _, tc := range contexts {
		for _, p := range principals {
			for _, action := range []Action{ActionRead, ActionWrite} {
				for _, resource := range []Resource{ResourceApplications, ResourceCompute} {
					got, err := authz.AuthorizedProjects(tc.ctx, p, action, resource, candidates)
					require.NoError(t, err)
					want, err := filterAuthorizedProjects(tc.ctx, authz, p, action, resource, candidates)
					require.NoError(t, err)
					require.Equal(t, want, got, "ctx=%s principal=%v action=%s resource=%s", tc.name, p, action, resource)
				}
			}
		}
	}
}

func TestRoleModelNamesInProjectsSingleListParity(t *testing.T) {
	t.Parallel()

	p1 := &corev1alpha1.AppProject{
		ObjectMeta: metav1.ObjectMeta{Namespace: "ns-a", Name: "shared"},
		Spec: corev1alpha1.AppProjectSpec{
			Roles: []corev1alpha1.AppProjectRole{
				{Name: "ops", Subjects: []string{"group:ops"}, Role: string(RoleViewer)},
			},
		},
	}
	p2 := &corev1alpha1.AppProject{
		ObjectMeta: metav1.ObjectMeta{Namespace: "ns-b", Name: "shared"},
		Spec: corev1alpha1.AppProjectSpec{
			Roles: []corev1alpha1.AppProjectRole{
				{Name: "other", Subjects: []string{"group:other"}, Role: string(RoleViewer)},
			},
		},
	}
	p3 := &corev1alpha1.AppProject{
		ObjectMeta: metav1.ObjectMeta{Namespace: "ns-a", Name: "solo"},
		Spec: corev1alpha1.AppProjectSpec{
			Roles: []corev1alpha1.AppProjectRole{
				{Name: "ops", Subjects: []string{"group:ops"}, Role: string(RoleViewer)},
			},
		},
	}

	base := fake.NewClientBuilder().WithObjects(p1, p2, p3).Build()
	counting := &countingReader{Reader: base}
	model := newRoleModel(
		[]RBACRule{
			{Subjects: []string{"group:ops"}, Role: RoleViewer, Namespaces: []string{"*"}, Projects: []string{"install-only"}},
		},
		nil,
		NewProjectAuthorizer(counting),
	)

	principal := &Principal{Subject: "alice", Groups: []string{"ops"}}
	n := need{Permission: PermissionApplicationsView, Action: ActionRead, Resource: ResourceApplications}
	names, everywhere, err := model.projectNames(context.Background(), principal, &n)
	require.NoError(t, err)
	require.False(t, everywhere)
	// "shared" is only allowed in ns-a (denied in ns-b), so it must be excluded.
	require.Equal(t, []string{"install-only", "solo"}, names)
	// Must never issue per-project Get calls after listing AppProjects.
	require.Equal(t, int32(0), counting.gets.Load())
}

func BenchmarkRoleAllows(b *testing.B) {
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		if !RoleAdmin.Allows(PermissionInstallView) || RoleViewer.Allows(PermissionApplicationsDelete) {
			b.Fatal("unexpected Role.Allows result")
		}
	}
}

func BenchmarkEnforcingAuthorizerAuthorize(b *testing.B) {
	authz, _, _ := buildRolePerfFixture(b, 50)
	ctx := WithPermission(context.Background(), PermissionApplicationsView)
	p := &Principal{Subject: "alice", Email: "alice@example.com", EmailVerified: true, Groups: []string{"ops"}}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if err := authz.Authorize(ctx, p, ActionRead, ResourceApplications, "ns-00", "proj-000"); err != nil {
			b.Fatalf("Authorize failed: %v", err)
		}
	}
}

func BenchmarkEnforcingAuthorizerAuthorizedProjects(b *testing.B) {
	authz, candidates, _ := buildRolePerfFixture(b, 100)
	ctx := WithPermission(context.Background(), PermissionApplicationsView)
	p := &Principal{Subject: "alice", Email: "alice@example.com", EmailVerified: true, Groups: []string{"ops"}}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		got, err := authz.AuthorizedProjects(ctx, p, ActionRead, ResourceApplications, candidates)
		if err != nil || len(got) == 0 {
			b.Fatalf("AuthorizedProjects failed: len=%d err=%v", len(got), err)
		}
	}
}

func BenchmarkRoleModelProjectNames(b *testing.B) {
	authz, _, _ := buildRolePerfFixture(b, 50)
	p := &Principal{Subject: "alice", Email: "alice@example.com", EmailVerified: true, Groups: []string{"ops"}}
	n := need{Permission: PermissionApplicationsView, Action: ActionRead, Resource: ResourceApplications}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		names, everywhere, err := authz.model.projectNames(context.Background(), p, &n)
		if err != nil || everywhere || len(names) == 0 {
			b.Fatalf("projectNames failed: names=%d everywhere=%v err=%v", len(names), everywhere, err)
		}
	}
}

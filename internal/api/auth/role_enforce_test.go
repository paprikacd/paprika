package auth

import (
	"cmp"
	"context"
	"math/rand/v2"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"connectrpc.com/connect"
	"github.com/stretchr/testify/require"
	"sigs.k8s.io/controller-runtime/pkg/client"

	corev1alpha1 "github.com/benebsworth/paprika/api/core/v1alpha1"
)

func giveRole(role, subject string, applications ...string) corev1alpha1.AppProjectRole {
	return corev1alpha1.AppProjectRole{Name: role + "-" + subject, Role: role, Subjects: []string{subject}, Applications: applications}
}

func enforce(t *testing.T, reader client.Reader, rules ...RBACRule) *enforcingAuthorizer {
	t.Helper()
	authorizer, err := BuildAuthorizer(Config{Roles: &RoleConfig{Mode: ModeEnforce, Owners: []string{"user:root@example.com"}}, RBACRules: rules}, reader)
	require.NoError(t, err)
	enforcing, ok := authorizer.(*enforcingAuthorizer)
	require.True(t, ok)
	return enforcing
}

// Every API method against every role: the call goes through exactly when the
// role has the method's permission.
func TestEnforceDecidesEveryMethodByRole(t *testing.T) {
	t.Parallel()
	roles := []Role{RoleViewer, RoleDeployer, RoleApprover, RoleMaintainer, RoleOwner}
	entries := make([]corev1alpha1.AppProjectRole, 0, len(roles))
	for _, role := range roles {
		entries = append(entries, giveRole(string(role), "all-"+string(role)), giveRole(string(role), "web-"+string(role), "web"))
	}
	authorizer := enforce(t, roleReader(t, roleProject("prod", "checkout", entries...), roleProject("prod", "bank")))
	root := &Principal{Subject: "x", Email: "root@example.com", EmailVerified: true}
	for procedure, needs := range procedurePermissions {
		if needs.Permission.ReadOnly() {
			needs.Action = ActionRead // Handlers check a method that only reads for read.
		}
		call := func(p *Principal, project, application string) bool {
			ctx := WithApplication(withPermission(context.Background(), needs.Permission), application)
			err := authorizer.Authorize(ctx, p, needs.Action, needs.Resource, "prod", project)
			if err != nil {
				require.ErrorIs(t, err, ErrUnauthorized)
			}
			return err == nil
		}
		for _, role := range roles {
			whole, one := &Principal{Subject: "all-" + string(role)}, &Principal{Subject: "web-" + string(role)}
			want := role.Allows(needs.Permission)
			require.Equal(t, want, call(whole, "checkout", "web"), "%s: %s", role, procedure)
			require.Equal(t, want, call(whole, "checkout", ""), "%s: %s", role, procedure)
			require.Equal(t, want, call(one, "checkout", "web"), "%s: %s", role, procedure)
			require.False(t, call(one, "checkout", "api"), "%s on web only: %s", role, procedure)
			require.False(t, call(one, "checkout", ""), "%s on web only: %s", role, procedure)
			require.False(t, call(whole, "bank", "web"), "%s: %s", role, procedure)
			require.False(t, call(whole, "missing", "web"), "%s: %s", role, procedure)
			require.False(t, call(whole, "default", "web"), "a default project that doesn't exist gives nothing")
			require.False(t, call(whole, "", ""), "a role in one of two projects")
		}
		require.True(t, call(root, "bank", "web"), procedure)
		require.True(t, call(root, "", ""), procedure)
		require.False(t, call(&Principal{Subject: "stranger"}, "checkout", "web"), procedure)
		require.False(t, call(nil, "checkout", "web"), procedure)
	}
}

func TestEnforceNamesTheRoleSomeoneNeeds(t *testing.T) {
	t.Parallel()
	authorizer := enforce(t, roleReader(t, roleProject("prod", "checkout", giveRole("viewer", "sam"))))
	ctx := WithApplication(withPermission(context.Background(), PermissionReleasesRollback), "web")
	err := authorizer.Authorize(ctx, &Principal{Subject: "sam"}, ActionWrite, ResourceReleases, "prod", "checkout")
	require.EqualError(t, err, "releases.rollback needs the deployer role on application prod/web: unauthorized")
}

// A page that only reads may ask what else it can offer. That question must
// never be answered with the permission to read.
func TestAReadMethodAsksForMoreByAction(t *testing.T) {
	t.Parallel()
	authorizer := enforce(t, roleReader(t, roleProject("prod", "checkout", giveRole("viewer", "vic"), giveRole("maintainer", "max"))))
	ctx := WithApplication(withPermission(context.Background(), PermissionApplicationsView), "web")
	for _, action := range []Action{ActionWrite, ActionAdmin} {
		require.Error(t, authorizer.Authorize(ctx, &Principal{Subject: "vic"}, action, ResourceApplications, "prod", "checkout"))
	}
	require.NoError(t, authorizer.Authorize(ctx, &Principal{Subject: "max"}, ActionWrite, ResourceApplications, "prod", "checkout"))
	require.Error(t, authorizer.Authorize(ctx, &Principal{Subject: "max"}, ActionAdmin, ResourceApplications, "prod", "checkout"))
}

func TestPermissionOfNeverUnderstatesAWrite(t *testing.T) {
	t.Parallel()
	resources := []Resource{
		ResourceApplications, ResourcePipelines, ResourceReleases, ResourceStages, ResourceTemplates, ResourceArtifacts, ResourceRollouts,
		ResourceInsights, ResourceObservabilityProviders, ResourceWorkloads, ResourceCompute, ResourceAgents, "something new",
	}
	for _, resource := range resources {
		for _, action := range []Action{ActionWrite, ActionAdmin} {
			permission := PermissionOf(action, resource)
			require.False(t, RoleViewer.Allows(permission), "%s %s", action, resource)
			require.False(t, RoleApprover.Allows(permission), "%s %s", action, resource)
		}
		require.True(t, PermissionOf(ActionRead, resource).ReadOnly() || resource == ResourceAgents, resource)
	}
}

func TestApplicationScope(t *testing.T) {
	t.Parallel()
	authorizer := enforce(t,
		roleReader(t, roleProject("prod", "checkout", giveRole("viewer", "sam"), giveRole("deployer", "sam", "web", "pay-*"), giveRole("owner", "kim", "["))),
		RBACRule{Subjects: []string{"ida"}, Role: RoleViewer, Namespaces: []string{"prod"}, Projects: []string{"checkout"}})
	ref := ProjectRef{Namespace: "prod", Name: "checkout"}
	scope := func(who string, permission Permission) ApplicationScope {
		got, err := authorizer.ApplicationScope(context.Background(), &Principal{Subject: who}, permission, ref)
		require.NoError(t, err)
		return got
	}
	require.True(t, scope("sam", PermissionApplicationsView).All)
	sync := scope("sam", PermissionApplicationsSync)
	for name, want := range map[string]bool{"web": true, "pay-api": true, "pay": false, "api": false, "": false} {
		require.Equal(t, want, sync.Covers(name), name)
	}
	edit := scope("sam", PermissionApplicationsEdit)
	require.True(t, edit.Empty())
	require.True(t, scope("ida", PermissionApplicationsView).All)
	broken := scope("kim", PermissionApplicationsView)
	require.False(t, broken.Covers("["), "a pattern that can't be read covers nothing")
	none, err := authorizer.ApplicationScope(context.Background(), nil, PermissionApplicationsView, ref)
	require.NoError(t, err)
	require.True(t, none.Empty())
}

// The scope and the single check must never disagree, and nothing that rules
// without a role refuse is allowed unless a role in auth.rbac gives it.
func TestEnforceProperties(t *testing.T) {
	t.Parallel()
	random := rand.New(rand.NewPCG(1, 2)) //nolint:gosec // A fixed seed keeps the test repeatable.
	pick := func(values ...string) string { return values[random.IntN(len(values))] }
	for range 400 {
		entries := make([]corev1alpha1.AppProjectRole, 0, 3)
		for range random.IntN(4) {
			entry := corev1alpha1.AppProjectRole{Name: "r", Subjects: []string{pick("sam", "kim", "*")}}
			if random.IntN(3) == 0 {
				entry.Actions = []string{pick("read", "write", "admin", "*")}
			} else {
				entry.Role = pick("viewer", "deployer", "approver", "maintainer", "owner", "admin", "boss")
			}
			if random.IntN(2) == 0 {
				entry.Applications = []string{pick("web", "pay-*", "*", "[")}
			}
			entries = append(entries, entry)
		}
		limits := []RBACRule{{Subjects: []string{pick("sam", "*")}, Actions: []string{pick("read", "write", "*")}, Resources: []string{pick("applications", "*")}, Namespaces: []string{pick("prod", "test", "*")}}}
		authorizer := enforce(t, roleReader(t, roleProject("prod", "checkout", entries...)), limits...)
		old := NewRBACAuthorizer(limits)
		p := &Principal{Subject: pick("sam", "kim")}
		for permission := range knownPermissions() {
			scope, err := authorizer.ApplicationScope(context.Background(), p, permission, ProjectRef{Namespace: "prod", Name: "checkout"})
			require.NoError(t, err)
			action := ActionWrite
			if permission.ReadOnly() {
				action = ActionRead
			}
			for _, name := range []string{"web", "pay-api", "api"} {
				ctx := WithApplication(withPermission(context.Background(), permission), name)
				allowed := authorizer.Authorize(ctx, p, action, ResourceApplications, "prod", "checkout") == nil
				require.Equal(t, scope.Covers(name), allowed, "%s on %s: %+v", permission, name, entries)
				if allowed {
					require.NoError(t, old.Authorize(ctx, p, action, ResourceApplications, "prod", "checkout"))
				}
			}
		}
	}
}

func knownPermissions() map[Permission]bool {
	known := map[Permission]bool{}
	for _, permissions := range rolePermissions {
		for _, permission := range permissions {
			known[permission] = true
		}
	}
	return known
}

// The first check lets through who could be allowed. It must not let through
// someone with nothing where the call goes.
func TestInterceptorUnderEnforce(t *testing.T) {
	t.Parallel()
	secret := []byte("0123456789abcdef0123456789abcdef")
	interceptor, err := Interceptor(context.Background(), Config{
		Enabled: true, TokenSecret: secret, Roles: &RoleConfig{Mode: ModeEnforce, Owners: []string{"root"}},
	}, roleReader(t, roleProject("prod", "checkout", giveRole("viewer", "vic", "web"), giveRole("deployer", "dee", "web")), roleProject("test", "bank")))
	require.NoError(t, err)
	call := func(who, method string) error {
		token, err := IssueTokenWithOptions(TokenOptions{Subject: who, Audience: ConsoleAPIAudience, Secret: secret})
		require.NoError(t, err)
		procedure := "/paprika.v1.PaprikaService/" + method
		httpRequest := httptest.NewRequestWithContext(t.Context(), http.MethodPost, procedure, http.NoBody)
		httpRequest.Header.Set("Authorization", "Bearer "+token)
		_, err = interceptor.WrapUnary(func(context.Context, connect.AnyRequest) (connect.AnyResponse, error) {
			return nil, nil
		})(WithRequest(context.Background(), httpRequest), procedureRequest{AnyRequest: connect.NewRequest(&struct{}{}), procedure: procedure})
		return err
	}
	for who, want := range map[string][4]bool{"vic": {true, false, false, false}, "dee": {true, true, false, false}, "stranger": {}, "root": {true, true, true, true}} {
		for i, method := range []string{"ListApplications", "RollbackRelease", "ApproveGate", "ListNotificationConfigs"} {
			err := call(who, method)
			require.Equal(t, want[i], err == nil, "%s: %s: %v", who, method, err)
			if err != nil {
				require.Equal(t, connect.CodePermissionDenied, connect.CodeOf(err))
			}
		}
	}
}

func TestInstallAuthorizer(t *testing.T) {
	t.Parallel()
	old := RBACRule{Subjects: []string{"old"}, Actions: []string{"*"}, Resources: []string{"*"}, Namespaces: []string{"*"}}
	admin := RBACRule{Subjects: []string{"new"}, Role: RoleAdmin, Namespaces: []string{"*"}}
	for mode, want := range map[Mode]map[string]bool{
		"":          {"old": true},
		ModeLegacy:  {"old": true},
		ModeReport:  {"old": true},
		ModeEnforce: {"new": true, "root": true},
	} {
		authorizer, err := BuildInstallAuthorizer(&Config{Roles: &RoleConfig{Mode: mode, Owners: []string{"root"}}, RBACRules: []RBACRule{old, admin}})
		require.NoError(t, err)
		for _, who := range []string{"old", "new", "root", "stranger"} {
			err := authorizer.Authorize(context.Background(), &Principal{Subject: who}, ActionAdmin, ResourceAgents, "*", "*")
			require.Equal(t, want[who], err == nil, "%s in mode %q", who, mode)
		}
	}
	for _, mode := range []Mode{"", ModeReport} {
		empty, err := BuildInstallAuthorizer(&Config{Roles: &RoleConfig{Mode: mode}})
		require.NoError(t, err)
		require.Error(t, empty.Authorize(context.Background(), &Principal{Subject: "old"}, ActionRead, ResourceObservabilityProviders, "prod", ""), "no rules allow nobody")
	}
}

// A dashboard route knows a project by its name only.
func TestHTTPRoutesByRole(t *testing.T) {
	t.Parallel()
	reader := roleReader(t,
		roleProject("prod", "checkout", giveRole("viewer", "vic"), giveRole("viewer", "one", "web")),
		roleProject("prod", "bank", giveRole("viewer", "vic")),
		roleProject("test", "bank"),
	)
	rules := []RBACRule{
		{Subjects: []string{"old"}, Actions: []string{"read"}, Resources: []string{"insights"}, Namespaces: []string{"*"}},
		{Subjects: []string{"ida"}, Role: RoleViewer, Namespaces: []string{"*"}},
		{Subjects: []string{"pat"}, Role: RoleViewer, Namespaces: []string{"*"}, Projects: []string{"checkout"}},
		{Subjects: []string{"*"}, Actions: []string{"read"}, Resources: []string{"applications"}, Namespaces: []string{"*"}, Projects: []string{"x"}},
	}
	secret := []byte("0123456789abcdef0123456789abcdef")
	open := func(t *testing.T, cfg Config, who string, perProject bool) string {
		t.Helper()
		cfg.Enabled, cfg.TokenSecret = true, secret
		middleware, err := HTTPMiddlewareWithProjectScope(context.Background(), cfg, cfg, reader, func(*http.Request) HTTPRoute {
			return HTTPRoute{Action: ActionRead, Resource: ResourceInsights, Permission: PermissionDashboardsView, PerProject: perProject}
		})
		require.NoError(t, err)
		token, err := IssueTokenWithOptions(TokenOptions{Subject: who, Audience: ConsoleAPIAudience, Secret: secret})
		require.NoError(t, err)
		seen := "refused"
		request := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/", http.NoBody)
		request.Header.Set("Authorization", "Bearer "+token)
		middleware(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
			seen = "all"
			if projects := AllowedProjectsFromContext(r.Context()); projects != nil {
				seen = strings.Join(projects, ",")
			}
		})).ServeHTTP(httptest.NewRecorder(), request)
		return seen
	}

	roles := &RoleConfig{Mode: ModeEnforce, Owners: []string{"root"}}
	newRules := rules[1:3]
	for who, want := range map[string][2]string{
		"root":     {"all", "all"},
		"ida":      {"all", "all"},
		"pat":      {"checkout", "refused"},
		"vic":      {"checkout", "refused"}, // bank is also a project vic has nothing in
		"one":      {"refused", "refused"},
		"stranger": {"refused", "refused"},
	} {
		require.Equal(t, want[0], open(t, Config{Roles: roles, RBACRules: newRules}, who, true), who)
		require.Equal(t, want[1], open(t, Config{Roles: roles, RBACRules: newRules}, who, false), who)
	}
	require.Equal(t, "refused", open(t, Config{Roles: roles, RBACRules: rules}, "vic", true), "old rules still limit project roles")

	report := NewRefusalReport()
	for _, cfg := range []Config{{RBACRules: rules}, {RBACRules: rules, Roles: &RoleConfig{Mode: ModeReport, Refusals: report}}} {
		require.Equal(t, "all", open(t, cfg, "old", true))
		require.Equal(t, "refused", open(t, cfg, "ida", true), "a role gives nothing yet")
	}
	require.Len(t, report.seen, 1)
}

// An agent has what its person has, up to the ceiling.
func TestAgentsHaveACeiling(t *testing.T) {
	t.Parallel()
	reader := roleReader(t, roleProject("prod", "checkout", giveRole("maintainer", "max"), giveRole("viewer", "vic")))
	for _, tc := range []struct {
		ceiling, person Role
		who             *Principal
	}{
		{"", RoleMaintainer, &Principal{Subject: "max"}},
		{RoleViewer, RoleMaintainer, &Principal{Subject: "max"}},
		{RoleApprover, RoleMaintainer, &Principal{Subject: "max"}},
		{RoleMaintainer, RoleMaintainer, &Principal{Subject: "max"}},
		{"", RoleViewer, &Principal{Subject: "vic"}},
		{RoleMaintainer, RoleViewer, &Principal{Subject: "vic"}},
		{"", RoleAdmin, &Principal{Subject: "root"}},
		{RoleMaintainer, RoleAdmin, &Principal{Subject: "root"}},
	} {
		authorizer, err := BuildAuthorizer(Config{Roles: &RoleConfig{Mode: ModeEnforce, Owners: []string{"root"}, AgentRole: tc.ceiling}}, reader)
		require.NoError(t, err)
		enforcing, ok := authorizer.(*enforcingAuthorizer)
		require.True(t, ok)
		ceiling := cmp.Or(tc.ceiling, RoleDeployer)
		agent := *tc.who
		agent.Agent = "Claude"
		for permission := range knownPermissions() {
			ctx := WithApplication(withPermission(context.Background(), permission), "web")
			action := ActionWrite
			if permission.ReadOnly() {
				action = ActionRead
			}
			alone := authorizer.Authorize(ctx, tc.who, action, ResourceApplications, "prod", "checkout") == nil
			require.Equal(t, tc.person.Allows(permission), alone, permission)
			through := authorizer.Authorize(ctx, &agent, action, ResourceApplications, "prod", "checkout") == nil
			want := alone && (ceiling.Allows(permission) || permission == PermissionDashboardsEdit)
			require.Equal(t, want, through, "%s as an agent of a %s, up to %s", permission, tc.person, ceiling)
			scope, err := enforcing.ApplicationScope(ctx, &agent, permission, ProjectRef{Namespace: "prod", Name: "checkout"})
			require.NoError(t, err)
			require.Equal(t, want, scope.All, permission)
		}
		require.Error(t, authorizer.Authorize(withPermission(context.Background(), PermissionAccessManage), &agent, ActionWrite, ResourceApplications, "prod", "checkout"), "an agent never manages access")
	}

	// Nothing changes for agents while roles don't decide.
	rule := RBACRule{Subjects: []string{"*"}, Actions: []string{"*"}, Resources: []string{"*"}, Namespaces: []string{"*"}}
	report := NewRefusalReport()
	authorizer, err := BuildAuthorizer(Config{RBACRules: []RBACRule{rule}, Roles: &RoleConfig{Mode: ModeReport, Owners: []string{"root"}, Refusals: report}}, nil)
	require.NoError(t, err)
	ctx := withPermission(context.Background(), PermissionGatesApprove)
	require.NoError(t, authorizer.Authorize(ctx, &Principal{Subject: "root"}, ActionWrite, ResourceApplications, "prod", "checkout"))
	require.Empty(t, report.seen)
	require.NoError(t, authorizer.Authorize(ctx, &Principal{Subject: "root", Agent: "Claude"}, ActionWrite, ResourceApplications, "prod", "checkout"))
	require.Len(t, report.seen, 1)
}

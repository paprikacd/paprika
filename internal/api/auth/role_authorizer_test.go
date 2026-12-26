package auth

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"connectrpc.com/connect"
	"github.com/stretchr/testify/require"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	corev1alpha1 "github.com/benebsworth/paprika/api/core/v1alpha1"
)

// Every permission against every role, written out in full, so that a change to
// what a role may do is always a change to this table.
func TestRolePermissions(t *testing.T) {
	t.Parallel()
	const v, d, a, m, o, admin = "viewer", "deployer", "approver", "maintainer", "owner", "admin"
	want := map[Permission][]Role{
		PermissionApplicationsView:      {v, d, a, m, o, admin},
		PermissionApplicationsLogs:      {v, d, a, m, o, admin},
		PermissionApplicationsManifests: {v, d, a, m, o, admin},
		PermissionWorkflowsView:         {v, d, a, m, o, admin},
		PermissionWorkloadsView:         {v, d, a, m, o, admin},
		PermissionStreamView:            {v, d, a, m, o, admin},
		PermissionClustersView:          {v, d, a, m, o, admin},
		PermissionDashboardsView:        {v, d, a, m, o, admin},
		PermissionSignalsQuery:          {v, d, a, m, o, admin},
		PermissionProvidersView:         {v, d, a, m, o, admin},
		PermissionApplicationsSync:      {d, m, o, admin},
		PermissionApplicationsRestart:   {d, m, o, admin},
		PermissionReleasesRollback:      {d, m, o, admin},
		PermissionRolloutsControl:       {d, m, o, admin},
		PermissionStreamManage:          {d, m, o, admin},
		PermissionWorkflowsRun:          {d, m, o, admin},
		PermissionRecordsWrite:          {d, a, m, o, admin},
		PermissionGatesApprove:          {a, m, o, admin},
		PermissionApplicationsEdit:      {m, o, admin},
		PermissionApplicationsPatch:     {m, o, admin},
		PermissionPipelinesEdit:         {m, o, admin},
		PermissionRolloutsOverride:      {m, o, admin},
		PermissionWorkloadsRun:          {m, o, admin},
		PermissionApplicationsDelete:    {o, admin},
		PermissionAccessManage:          {o, admin},
		PermissionDashboardsEdit:        {admin},
		PermissionProvidersManage:       {admin},
		PermissionAgentsManage:          {admin},
		PermissionInstallView:           {admin},
	}
	for permission, roles := range want {
		for role := range rolePermissions {
			require.Equal(t, contains(roles, role), role.Allows(permission), "%s: %s", role, permission)
		}
		require.Contains(t, roles, permission.LeastRole())
	}
	for procedure, needs := range procedurePermissions {
		require.Contains(t, want, needs.Permission, procedure)
	}
	require.False(t, Role("").Allows(PermissionApplicationsView))
	require.False(t, Role("superuser").Known())
}

func contains(roles []Role, role Role) bool {
	for _, r := range roles {
		if r == role {
			return true
		}
	}
	return false
}

func roleReader(t *testing.T, projects ...*corev1alpha1.AppProject) client.Reader {
	t.Helper()
	scheme := runtime.NewScheme()
	require.NoError(t, corev1alpha1.AddToScheme(scheme))
	builder := fake.NewClientBuilder().WithScheme(scheme)
	for _, project := range projects {
		builder = builder.WithObjects(project)
	}
	return builder.Build()
}

func roleProject(namespace, name string, roles ...corev1alpha1.AppProjectRole) *corev1alpha1.AppProject {
	return &corev1alpha1.AppProject{
		ObjectMeta: metav1.ObjectMeta{Namespace: namespace, Name: name},
		Spec:       corev1alpha1.AppProjectSpec{Roles: roles},
	}
}

func TestRoleModel(t *testing.T) {
	t.Parallel()
	sam := &Principal{Subject: "1234", Email: "Sam@Example.com", EmailVerified: true, Groups: []string{"team"}}
	give := func(role string, subject string, applications ...string) corev1alpha1.AppProjectRole {
		return corev1alpha1.AppProjectRole{Name: "r", Role: role, Subjects: []string{subject}, Applications: applications}
	}
	old := func(actions ...string) corev1alpha1.AppProjectRole {
		return corev1alpha1.AppProjectRole{Name: "r", Subjects: []string{"1234"}, Actions: actions}
	}
	everyone := func(role string, actions ...string) corev1alpha1.AppProjectRole {
		return corev1alpha1.AppProjectRole{Name: "r", Subjects: []string{"*"}, Actions: actions, Role: role}
	}
	limit := func(action string) RBACRule {
		return RBACRule{Subjects: []string{"*"}, Actions: []string{action}, Resources: []string{"*"}, Namespaces: []string{"*"}}
	}
	install := func(role Role, namespaces, projects []string) RBACRule {
		return RBACRule{Subjects: []string{"group:team"}, Role: role, Namespaces: namespaces, Projects: projects}
	}
	sync := need{Permission: PermissionApplicationsSync, Action: ActionWrite, Resource: ResourceApplications, Namespace: "prod", Project: "checkout", Application: "payments-api"}
	with := func(change func(*need)) need { n := sync; change(&n); return n }
	view := with(func(n *need) { n.Permission, n.Action = PermissionApplicationsView, ActionRead })
	approve := with(func(n *need) { n.Permission = PermissionGatesApprove })
	providers := with(func(n *need) { n.Permission = PermissionProvidersManage })

	for name, tc := range map[string]struct {
		who    *Principal
		rules  []RBACRule
		owners []string
		roles  []corev1alpha1.AppProjectRole
		need   need
		want   bool
	}{
		"nobody has access by default":                        {need: view},
		"a role in the project":                               {roles: []corev1alpha1.AppProjectRole{give("deployer", "group:team")}, need: sync, want: true},
		"a role that holds less":                              {roles: []corev1alpha1.AppProjectRole{give("viewer", "group:team")}, need: sync},
		"a deployer can't approve":                            {roles: []corev1alpha1.AppProjectRole{give("deployer", "group:team")}, need: approve},
		"two roles add up":                                    {roles: []corev1alpha1.AppProjectRole{give("deployer", "group:team"), give("approver", "1234")}, need: approve, want: true},
		"a verified email, whatever its case":                 {roles: []corev1alpha1.AppProjectRole{give("deployer", "user:sam@example.com")}, need: sync, want: true},
		"an email nobody verified":                            {who: &Principal{Subject: "1234", Email: "sam@example.com"}, roles: []corev1alpha1.AppProjectRole{give("deployer", "user:sam@example.com")}, need: sync},
		"a subject spelled like someone's email grant":        {who: &Principal{Subject: "user:sam@example.com"}, roles: []corev1alpha1.AppProjectRole{give("deployer", "user:sam@example.com")}, need: sync},
		"a subject spelled like a group grant":                {who: &Principal{Subject: "group:team"}, roles: []corev1alpha1.AppProjectRole{give("deployer", "group:team")}, need: sync},
		"an empty email grant":                                {who: &Principal{Subject: "1", EmailVerified: true}, roles: []corev1alpha1.AppProjectRole{give("deployer", "user:")}, need: sync},
		"the application matches":                             {roles: []corev1alpha1.AppProjectRole{give("deployer", "1234", "payments-*")}, need: sync, want: true},
		"another application":                                 {roles: []corev1alpha1.AppProjectRole{give("deployer", "1234", "web")}, need: sync},
		"a pattern that can't be read covers nothing":         {roles: []corev1alpha1.AppProjectRole{give("deployer", "1234", "[")}, need: sync},
		"one application is not the whole project":            {roles: []corev1alpha1.AppProjectRole{give("deployer", "1234", "web")}, need: with(func(n *need) { n.Application = "" })},
		"one application could be the one":                    {roles: []corev1alpha1.AppProjectRole{give("deployer", "1234", "web")}, need: with(func(n *need) { n.Application, n.Possible = "", true }), want: true},
		"an unknown role gives nothing":                       {roles: []corev1alpha1.AppProjectRole{give("superuser", "1234")}, need: view},
		"a project can't give admin":                          {roles: []corev1alpha1.AppProjectRole{give("admin", "1234")}, need: view},
		"another project":                                     {roles: []corev1alpha1.AppProjectRole{give("owner", "1234")}, need: with(func(n *need) { n.Project = "bank" })},
		"the same project name in another namespace":          {roles: []corev1alpha1.AppProjectRole{give("owner", "1234")}, need: with(func(n *need) { n.Namespace = "test" })},
		"a call that names no project, with a role in one":    {roles: []corev1alpha1.AppProjectRole{give("deployer", "1234")}, need: with(func(n *need) { n.Project, n.Possible = "", true }), want: true},
		"a call that names no project, with a role elsewhere": {roles: []corev1alpha1.AppProjectRole{give("deployer", "1234")}, need: with(func(n *need) { n.Project, n.Namespace, n.Possible = "", "test", true })},
		"a namespace, with a role in its only project":        {roles: []corev1alpha1.AppProjectRole{give("deployer", "1234")}, need: with(func(n *need) { n.Project, n.Application = "", "" }), want: true},
		"a namespace, with a role in one of its projects":     {roles: []corev1alpha1.AppProjectRole{give("deployer", "1234")}, need: with(func(n *need) { n.Project, n.Application, n.Namespace = "", "", "shared" })},
		"a namespace, with a role for one application":        {roles: []corev1alpha1.AppProjectRole{give("deployer", "1234", "web")}, need: with(func(n *need) { n.Project, n.Application = "", "" })},
		"the whole install, with a role in a project":         {roles: []corev1alpha1.AppProjectRole{give("owner", "1234")}, need: with(func(n *need) { n.Project, n.Application, n.Namespace = "", "", "" })},
		"the whole install, with a role in a namespace":       {rules: []RBACRule{install(RoleOwner, []string{"prod"}, nil)}, need: with(func(n *need) { n.Project, n.Application, n.Namespace = "", "", "" })},
		"the whole install, with a role everywhere":           {rules: []RBACRule{install(RoleOwner, []string{"*"}, nil)}, need: with(func(n *need) { n.Project, n.Application, n.Namespace = "", "", "" }), want: true},
		"read actions are a viewer":                           {roles: []corev1alpha1.AppProjectRole{old("read")}, need: sync},
		"write actions are a maintainer":                      {roles: []corev1alpha1.AppProjectRole{old("write")}, need: approve, want: true},
		"write actions are no owner":                          {roles: []corev1alpha1.AppProjectRole{old("write")}, need: with(func(n *need) { n.Permission = PermissionAccessManage })},
		"admin actions are an owner":                          {roles: []corev1alpha1.AppProjectRole{old("*")}, need: with(func(n *need) { n.Permission = PermissionAccessManage }), want: true},
		"actions for everyone let them see":                   {roles: []corev1alpha1.AppProjectRole{everyone("", "read", "write")}, need: view, want: true},
		"actions for everyone change nothing":                 {roles: []corev1alpha1.AppProjectRole{everyone("", "read", "write")}, need: sync},
		"not even every action for everyone":                  {roles: []corev1alpha1.AppProjectRole{everyone("", "*")}, need: sync},
		"no action for everyone":                              {roles: []corev1alpha1.AppProjectRole{everyone("", "none")}, need: view},
		"a role for everyone":                                 {roles: []corev1alpha1.AppProjectRole{everyone("deployer", "read", "write")}, need: sync, want: true},
		"someone's own actions beside everyone's":             {roles: []corev1alpha1.AppProjectRole{everyone("", "read", "write"), old("write")}, need: sync, want: true},
		"a role replaces the actions beside it":               {roles: []corev1alpha1.AppProjectRole{{Subjects: []string{"1234"}, Actions: []string{"write"}, Role: "viewer"}}, need: sync},
		"an old rule still limits a project role":             {rules: []RBACRule{limit("read")}, roles: []corev1alpha1.AppProjectRole{give("owner", "1234")}, need: sync},
		"an old rule alone gives nothing":                     {rules: []RBACRule{limit("*")}, need: view},
		"an old rule and a project role":                      {rules: []RBACRule{limit("write")}, roles: []corev1alpha1.AppProjectRole{give("deployer", "1234")}, need: sync, want: true},
		"an install role needs no project role":               {rules: []RBACRule{limit("read"), install(RoleDeployer, []string{"prod"}, nil)}, need: sync, want: true},
		"an install role in another namespace":                {rules: []RBACRule{install(RoleDeployer, []string{"test"}, nil)}, need: sync},
		"an install role in another project":                  {rules: []RBACRule{install(RoleDeployer, []string{"*"}, []string{"bank"})}, need: sync},
		"an install owner is no admin":                        {rules: []RBACRule{install(RoleOwner, []string{"*"}, nil)}, need: providers},
		"an install admin":                                    {rules: []RBACRule{install(RoleAdmin, []string{"*"}, nil)}, need: providers, want: true},
		"the way back in":                                     {owners: []string{"user:sam@example.com"}, rules: []RBACRule{limit("read")}, need: providers, want: true},
		"the way back in is for a verified email only":        {who: &Principal{Subject: "x", Email: "sam@example.com"}, owners: []string{"user:sam@example.com"}, need: view},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			who := tc.who
			if who == nil {
				who = sam
			}
			model := newRoleModel(tc.rules, tc.owners, NewProjectAuthorizer(roleReader(t, roleProject("prod", "checkout", tc.roles...), roleProject("test", "other"),
				roleProject("shared", "checkout", tc.roles...), roleProject("shared", "bank"))))
			got, err := model.allows(context.Background(), who, &tc.need)
			require.NoError(t, err)
			require.Equal(t, tc.want, got)
		})
	}
}

func TestValidateRoles(t *testing.T) {
	t.Parallel()
	entry := func(change func(*RBACRule)) Config {
		rule := RBACRule{Subjects: []string{"a"}, Role: RoleViewer, Namespaces: []string{"*"}}
		change(&rule)
		return Config{Roles: &RoleConfig{Mode: ModeReport}, RBACRules: []RBACRule{rule}}
	}
	good := entry(func(*RBACRule) {})
	require.NoError(t, validateRoles(good.RBACRules, good.Roles))
	for name, cfg := range map[string]Config{
		"unknown role":  entry(func(r *RBACRule) { r.Role = "boss" }),
		"no subjects":   entry(func(r *RBACRule) { r.Subjects = nil }),
		"no namespaces": entry(func(r *RBACRule) { r.Namespaces = nil }),
		"everyone owns": {Roles: &RoleConfig{Mode: ModeReport, Owners: []string{"*"}}},
		"agents own":    {Roles: &RoleConfig{Mode: ModeReport, AgentRole: RoleOwner}},
		"agents rule":   {Roles: &RoleConfig{Mode: ModeReport, AgentRole: RoleAdmin}},
		"agents guess":  {Roles: &RoleConfig{Mode: ModeReport, AgentRole: "boss"}},
		"nobody owns":   {Roles: &RoleConfig{Mode: ModeEnforce}},
		"misspelt mode": {Roles: &RoleConfig{Mode: "reprot"}},
	} {
		_, err := BuildAuthorizer(cfg, roleReader(t))
		require.Error(t, err, name)
	}
}

// Roles change no answer until they are enforced: not in legacy mode, and not
// in report mode.
func TestRolesChangeNoAnswerYet(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	oldRole := corev1alpha1.AppProjectRole{Name: "old", Subjects: []string{"reader"}, Actions: []string{"read"}}
	newRole := corev1alpha1.AppProjectRole{Name: "new", Subjects: []string{"*"}, Role: "owner"}
	before := roleReader(t, roleProject("prod", "checkout", oldRole), roleProject("prod", "bank"))
	after := roleReader(t, roleProject("prod", "checkout", oldRole, newRole), roleProject("prod", "bank", newRole))
	oldRule := RBACRule{Subjects: []string{"reader"}, Actions: []string{"*"}, Resources: []string{"*"}, Namespaces: []string{"prod"}}
	newRule := RBACRule{Subjects: []string{"*"}, Role: RoleAdmin, Namespaces: []string{"*"}}

	for name, rules := range map[string][]RBACRule{"with old rules": {oldRule}, "with no old rules": nil} {
		want, err := BuildAuthorizer(Config{RBACRules: rules}, before)
		require.NoError(t, err)
		for _, mode := range []Mode{"", ModeLegacy, ModeReport} {
			got, err := BuildAuthorizer(Config{RBACRules: append([]RBACRule{newRule}, rules...), Roles: &RoleConfig{Mode: mode, Owners: []string{"stranger"}}}, after)
			require.NoError(t, err)
			for procedure, needs := range procedurePermissions {
				callCtx := withPermission(ctx, needs.Permission)
				for _, who := range []string{"reader", "stranger"} {
					p := &Principal{Subject: who}
					for _, ref := range []ProjectRef{{"prod", "checkout"}, {"prod", "bank"}, {"prod", "missing"}, {"prod", "default"}, {"prod", ""}, {"", ""}} {
						wantErr := want.Authorize(ctx, p, needs.Action, needs.Resource, ref.Namespace, ref.Name)
						gotErr := got.Authorize(callCtx, p, needs.Action, needs.Resource, ref.Namespace, ref.Name)
						require.Equal(t, wantErr == nil, gotErr == nil, "%s, mode %q: %s %s on %v", name, mode, who, procedure, ref)
						require.Equal(t, errors.Is(wantErr, ErrUnauthorized), errors.Is(gotErr, ErrUnauthorized))
					}
					refs := []ProjectRef{{"prod", "checkout"}, {"prod", "bank"}, {"prod", "default"}}
					wantRefs, wantErr := want.AuthorizedProjects(ctx, p, needs.Action, needs.Resource, refs)
					gotRefs, gotErr := got.AuthorizedProjects(callCtx, p, needs.Action, needs.Resource, refs)
					require.NoError(t, wantErr)
					require.NoError(t, gotErr)
					require.Equal(t, wantRefs, gotRefs)
				}
			}
		}
	}
}

func TestReportRecordsWhatRolesWouldRefuse(t *testing.T) {
	t.Parallel()
	report := NewRefusalReport()
	now := time.Unix(1_800_000_000, 0)
	report.now = func() time.Time { return now }
	authorizer, err := BuildAuthorizer(Config{
		Roles:     &RoleConfig{Mode: ModeReport, Refusals: report},
		RBACRules: []RBACRule{{Subjects: []string{"*"}, Actions: []string{"*"}, Resources: []string{"*"}, Namespaces: []string{"*"}}},
	}, roleReader(t, roleProject("prod", "checkout",
		corev1alpha1.AppProjectRole{Name: "all", Subjects: []string{"sam"}, Actions: []string{"*"}},
	), roleProject("prod", "bank",
		corev1alpha1.AppProjectRole{Name: "old", Subjects: []string{"sam"}, Actions: []string{"*"}, Role: "viewer", Applications: []string{"web"}},
	)))
	require.NoError(t, err)
	call := func(permission Permission, action Action, project, application string) {
		ctx := WithApplication(withPermission(context.Background(), permission), application)
		require.NoError(t, authorizer.Authorize(ctx, &Principal{Subject: "sam"}, action, ResourceApplications, "prod", project))
	}
	call(PermissionApplicationsSync, ActionWrite, "checkout", "web") // An owner.
	call(PermissionApplicationsView, ActionRead, "bank", "web")      // A viewer of this one.
	call(PermissionApplicationsView, ActionWrite, "bank", "web")     // A page asking what to offer.
	require.Empty(t, report.seen)

	call(PermissionApplicationsSync, ActionWrite, "bank", "web")
	call(PermissionApplicationsSync, ActionWrite, "bank", "web")
	require.Len(t, report.seen, 1)
	call(PermissionApplicationsView, ActionRead, "bank", "ledger")
	require.Len(t, report.seen, 2)

	same := refusal{subject: "sam", need: need{Permission: PermissionApplicationsSync, Action: ActionWrite, Resource: ResourceApplications, Namespace: "prod", Project: "bank", Application: "web"}}
	require.False(t, report.first(&same))
	now = now.Add(reportInterval)
	require.True(t, report.first(&same), "a refusal that goes on is logged again")
}

func TestRefusalReportIsBounded(t *testing.T) {
	t.Parallel()
	report := NewRefusalReport()
	now := time.Unix(1_800_000_000, 0)
	report.now = func() time.Time { return now }
	for i := range reportKeys {
		require.True(t, report.first(&refusal{subject: time.Unix(int64(i), 0).String()}))
	}
	require.False(t, report.first(&refusal{subject: "one more"}))
	require.Len(t, report.seen, reportKeys)
	now = now.Add(reportInterval)
	require.True(t, report.first(&refusal{subject: "one more"}))
	require.Len(t, report.seen, 1)
}

// The interceptor tells the report which permission a method needs.
func TestInterceptorNamesThePermission(t *testing.T) {
	t.Parallel()
	secret := []byte("0123456789abcdef0123456789abcdef")
	token, err := IssueTokenWithOptions(TokenOptions{Subject: "sam", Email: "sam@example.com", EmailVerified: true, Audience: ConsoleAPIAudience, Secret: secret})
	require.NoError(t, err)
	report := NewRefusalReport()
	interceptor, err := Interceptor(context.Background(), Config{
		Enabled: true, TokenSecret: secret, Roles: &RoleConfig{Mode: ModeReport, Refusals: report},
		RBACRules: []RBACRule{{Subjects: []string{"sam"}, Actions: []string{"*"}, Resources: []string{"*"}, Namespaces: []string{"*"}}},
	}, nil)
	require.NoError(t, err)
	const procedure = "/paprika.v1.PaprikaService/RollbackRelease"
	request := procedureRequest{AnyRequest: connect.NewRequest(&struct{}{}), procedure: procedure}
	httpRequest := httptest.NewRequestWithContext(t.Context(), http.MethodPost, procedure, http.NoBody)
	httpRequest.Header.Set("Authorization", "Bearer "+token)
	_, err = interceptor.WrapUnary(func(ctx context.Context, _ connect.AnyRequest) (connect.AnyResponse, error) {
		require.True(t, PrincipalFromContext(ctx).EmailVerified)
		return nil, nil
	})(WithRequest(context.Background(), httpRequest), request)
	require.NoError(t, err)
	require.Len(t, report.seen, 1)
	for r := range report.seen {
		require.Equal(t, PermissionReleasesRollback, r.need.Permission)
	}
}

package auth

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"connectrpc.com/connect"
	"github.com/stretchr/testify/require"

	corev1alpha1 "github.com/benebsworth/paprika/api/core/v1alpha1"
	paprikav1 "github.com/benebsworth/paprika/internal/api/paprika/v1"
)

func TestEveryPermissionHasALabel(t *testing.T) {
	t.Parallel()
	require.Len(t, Permissions(), len(knownPermissions()))
	for permission := range knownPermissions() {
		require.Contains(t, permissionLabels, permission)
	}
}

func TestARefusalSaysWhatIsMissingAndWhoToAsk(t *testing.T) {
	t.Parallel()
	reader := roleReader(t, roleProject("prod", "checkout",
		giveRole("viewer", "vic"), giveRole("approver", "both"), giveRole("deployer", "both"), giveRole("maintainer", "max"),
		giveRole("deployer", "one", "web"),
		giveRole("owner", "user:sam@example.com"), giveRole("owner", "group:checkout-leads"), giveRole("owner", "*", "other"),
	))
	explain := func(p *Principal, permission Permission, application string, rules ...RBACRule) string {
		authorizer := enforce(t, reader, rules...)
		ctx := WithPrincipal(WithApplication(withPermission(context.Background(), permission), application), p)
		err := authorizer.Authorize(ctx, p, ActionWrite, ResourceApplications, "prod", "checkout")
		require.ErrorIs(t, err, ErrUnauthorized)
		explained := explainRefusal(ctx, authorizer, connect.NewError(connect.CodePermissionDenied, err))
		require.ErrorIs(t, explained, ErrUnauthorized)
		var refused *connect.Error
		require.ErrorAs(t, explained, &refused)
		require.Equal(t, connect.CodePermissionDenied, refused.Code())
		return refused.Message()
	}
	owners := " Ask sam@example.com, the group checkout-leads or root@example.com."
	require.Equal(t, "You're a Viewer on application prod/web. Rolling back a release needs Deployer."+owners,
		explain(&Principal{Subject: "vic"}, PermissionReleasesRollback, "web"))
	require.Equal(t, "You're a Deployer and an Approver on application prod/web. Changing a live resource needs Maintainer."+owners,
		explain(&Principal{Subject: "both"}, PermissionApplicationsPatch, "web"))
	require.Equal(t, "Approving or rejecting a gate is more than an agent may do. Agents stop at Deployer, whoever they work for.",
		explain(&Principal{Subject: "max", Agent: "Claude Code"}, PermissionGatesApprove, "web"))
	require.Equal(t, "You're a Maintainer on application prod/web, but an older rule of this install allows less."+owners,
		explain(&Principal{Subject: "max"}, PermissionApplicationsSync, "web",
			RBACRule{Subjects: []string{"*"}, Actions: []string{"read"}, Resources: []string{"*"}, Namespaces: []string{"*"}}))

	// Someone with no role there isn't told where it is or who owns it.
	// Everyone here has a role on another application.
	for _, who := range []string{"stranger", "one"} {
		require.Equal(t, "Your roles don't cover this. Rolling back a release needs Deployer. Ask whoever runs this Paprika.",
			explain(&Principal{Subject: who}, PermissionReleasesRollback, "api"))
	}
}

// The interceptor refuses before it knows the project. The people to ask are
// still those of the projects the caller belongs to, and no others.
func TestARefusalBeforeTheProjectIsKnown(t *testing.T) {
	t.Parallel()
	authorizer := enforce(t, roleReader(t,
		roleProject("prod", "checkout", giveRole("viewer", "vic"), giveRole("owner", "user:sam@example.com")),
		roleProject("prod", "secret", giveRole("viewer", "bo"), giveRole("owner", "user:hidden@example.com")),
	))
	explain := func(who, namespace string, first bool) string {
		p := &Principal{Subject: who}
		ctx := WithPrincipal(withPermission(context.Background(), PermissionApplicationsSync), p)
		if first {
			ctx = WithFirstCheck(ctx)
		}
		var refused *connect.Error
		require.ErrorAs(t, explainRefusal(ctx, authorizer, connect.NewError(connect.CodePermissionDenied,
			authorizer.Authorize(ctx, p, ActionWrite, ResourceApplications, namespace, ""))), &refused)
		return refused.Message()
	}
	require.Equal(t, "You're a Viewer in namespace prod. Syncing needs Deployer. Ask sam@example.com or root@example.com.", explain("vic", "prod", true))
	require.Equal(t, "You have no role yet. Syncing needs Deployer. Ask whoever runs this Paprika.", explain("stranger", "prod", true))
	require.Equal(t, "Your roles don't cover this. Syncing needs Deployer. Ask whoever runs this Paprika.", explain("vic", "", false))
}

func TestOnlyARefusalByRolesIsExplained(t *testing.T) {
	t.Parallel()
	authorizer := enforce(t, roleReader(t, roleProject("prod", "checkout")))
	ctx := WithPrincipal(context.Background(), &Principal{Subject: "vic"})
	refusal := authorizer.Authorize(ctx, &Principal{Subject: "vic"}, ActionRead, ResourceApplications, "prod", "checkout")
	for _, err := range []error{
		nil, errors.New("boom"),
		connect.NewError(connect.CodePermissionDenied, ErrUnauthorized),
		connect.NewError(connect.CodeNotFound, refusal),
	} {
		require.Equal(t, err, explainRefusal(ctx, authorizer, err))
	}
	legacy, err := BuildAuthorizer(Config{}, roleReader(t))
	require.NoError(t, err)
	require.Equal(t, refusal, explainRefusal(ctx, legacy, refusal))
}

// A handler's own refusal reaches the client with the same details as one from
// the interceptor.
func TestInterceptorExplainsAHandlersRefusal(t *testing.T) {
	t.Parallel()
	secret := []byte("0123456789abcdef0123456789abcdef")
	config := Config{Enabled: true, TokenSecret: secret, Roles: &RoleConfig{Mode: ModeEnforce, Owners: []string{"root"}}}
	reader := roleReader(t, roleProject("prod", "checkout", giveRole("viewer", "one", "web"), giveRole("deployer", "one", "api")))
	interceptor, err := Interceptor(context.Background(), config, reader)
	require.NoError(t, err)
	handler, err := BuildAuthorizer(config, reader)
	require.NoError(t, err)
	token, err := IssueTokenWithOptions(TokenOptions{Subject: "one", Audience: ConsoleAPIAudience, Secret: secret})
	require.NoError(t, err)
	procedure := "/paprika.v1.PaprikaService/RollbackRelease"
	httpRequest := httptest.NewRequestWithContext(t.Context(), http.MethodPost, procedure, http.NoBody)
	httpRequest.Header.Set("Authorization", "Bearer "+token)
	_, err = interceptor.WrapUnary(func(ctx context.Context, _ connect.AnyRequest) (connect.AnyResponse, error) {
		return nil, connect.NewError(connect.CodePermissionDenied,
			handler.Authorize(WithApplication(ctx, "web"), PrincipalFromContext(ctx), ActionWrite, ResourceReleases, "prod", "checkout"))
	})(WithRequest(context.Background(), httpRequest), procedureRequest{AnyRequest: connect.NewRequest(&struct{}{}), procedure: procedure})
	var refused *connect.Error
	require.ErrorAs(t, err, &refused)
	require.Equal(t, "You're a Viewer on application prod/web. Rolling back a release needs Deployer. Ask root.", refused.Message())
	require.Len(t, refused.Details(), 1)
	value, err := refused.Details()[0].Value()
	require.NoError(t, err)
	detail, ok := value.(*paprikav1.AccessRefusal)
	require.True(t, ok)
	require.Equal(t, "releases.rollback", detail.Permission)
	require.Equal(t, "deployer", detail.Role)
	require.Equal(t, []string{"viewer"}, detail.Roles)
	require.Equal(t, []string{"root"}, detail.Owners)
}

func TestGrants(t *testing.T) {
	t.Parallel()
	reader := roleReader(t,
		roleProject("prod", "checkout", giveRole("deployer", "dee", "web-*"), giveRole("viewer", "vic")),
		roleProject("prod", "bank", corev1alpha1.AppProjectRole{Name: "old", Actions: []string{"read", "write"}, Subjects: []string{"dee"}}),
	)
	authorizer := enforce(t, reader,
		RBACRule{Subjects: []string{"dee"}, Role: RoleViewer, Namespaces: []string{"*"}},
		RBACRule{Subjects: []string{"*"}, Actions: []string{"read"}, Resources: []string{"*"}, Namespaces: []string{"*"}})
	grants, err := authorizer.Grants(context.Background(), &Principal{Subject: "dee"})
	require.NoError(t, err)
	require.Equal(t, []Grant{
		{Role: RoleViewer},
		{Role: RoleMaintainer, Namespaces: []string{"prod"}, Projects: []string{"bank"}, Limited: true},
		{Role: RoleDeployer, Namespaces: []string{"prod"}, Projects: []string{"checkout"}, Applications: []string{"web-*"}, Limited: true},
	}, grants)

	grants, err = authorizer.Grants(context.Background(), &Principal{Subject: "vic"})
	require.NoError(t, err)
	require.Equal(t, []Grant{{Role: RoleViewer, Namespaces: []string{"prod"}, Projects: []string{"checkout"}}}, grants)
	grants, err = authorizer.Grants(context.Background(), &Principal{Subject: "x", Email: "root@example.com", EmailVerified: true})
	require.NoError(t, err)
	require.Equal(t, []Grant{{Role: RoleAdmin}}, grants)
}

// What someone is told they may do is what the server then lets them do.
func TestAccessAtAgreesWithAuthorize(t *testing.T) {
	t.Parallel()
	reader := roleReader(t, roleProject("prod", "checkout",
		giveRole("viewer", "a"), giveRole("deployer", "b", "web"), giveRole("approver", "c"), giveRole("maintainer", "d"), giveRole("owner", "e")))
	authorizer := enforce(t, reader)
	for _, agent := range []string{"", "Claude Code"} {
		for _, subject := range []string{"a", "b", "c", "d", "e", "stranger"} {
			p := &Principal{Subject: subject, Agent: agent}
			access, err := authorizer.AccessAt(context.Background(), p, ProjectRef{Namespace: "prod", Name: "checkout"}, "web")
			require.NoError(t, err)
			for _, permission := range Permissions() {
				action := ActionWrite
				if permission.ReadOnly() {
					action = ActionRead
				}
				ctx := WithApplication(withPermission(context.Background(), permission), "web")
				err := authorizer.Authorize(ctx, p, action, ResourceApplications, "prod", "checkout")
				reason, refused := access.Refused[permission]
				require.Equal(t, err != nil, refused, "%s %s: %s", subject, permission, reason)
			}
		}
	}
}

package apiserver

import (
	"context"
	"testing"

	"connectrpc.com/connect"
	"github.com/stretchr/testify/require"

	"github.com/benebsworth/paprika/internal/api/auth"
	paprikav1 "github.com/benebsworth/paprika/internal/api/paprika/v1"
)

func TestGetMyAccess(t *testing.T) {
	t.Parallel()
	c, as := newEnforceCase(t)
	ask := func(ctx context.Context, application string) (*paprikav1.GetMyAccessResponse, error) {
		answer, err := c.srv.GetMyAccess(ctx, connect.NewRequest(&paprikav1.GetMyAccessRequest{Namespace: roleTestNamespace, Application: application}))
		if err != nil {
			return nil, err
		}
		return answer.Msg, nil
	}

	all, err := ask(as("dee"), "")
	require.NoError(t, err)
	require.Equal(t, "enforce", all.Mode)
	require.Equal(t, "dee", all.Subject)
	require.Equal(t, "deployer", all.AgentRole)
	require.Equal(t, []string{"deployer", "viewer"}, collect(all.Grants, (*paprikav1.AccessGrant).GetRole))
	require.Equal(t, []string{"web"}, all.Grants[0].Applications)
	require.Empty(t, all.Permissions)

	web, err := ask(as("dee"), "web")
	require.NoError(t, err)
	require.Equal(t, []string{"deployer"}, web.Roles)
	require.Equal(t, []string{"root"}, web.Owners)
	require.Len(t, web.Permissions, len(auth.Permissions()))
	for _, permission := range web.Permissions {
		require.Equal(t, auth.RoleDeployer.Allows(auth.Permission(permission.Permission)), permission.Allowed, permission.Permission)
		require.Equal(t, permission.Allowed, permission.Reason == "", permission.Permission)
	}

	// Someone without a role learns that they have none, and nothing about what
	// is there.
	none, err := ask(as("stranger"), "")
	require.NoError(t, err)
	require.Empty(t, none.Grants)
	_, hidden := ask(as("stranger"), "web")
	require.Equal(t, connect.CodeNotFound, connect.CodeOf(hidden))
	_, missing := ask(as("root"), "nothing")
	require.Equal(t, connect.CodeNotFound, connect.CodeOf(missing))
	_, err = ask(context.Background(), "")
	require.Equal(t, connect.CodeUnauthenticated, connect.CodeOf(err))
}

func TestGetMyAccessBeforeRolesDecide(t *testing.T) {
	t.Parallel()
	c, as := newEnforceCase(t)
	ask := func(options ...ServerOption) *paprikav1.GetMyAccessResponse {
		srv := NewPaprikaServer(c.cl, nil, options...)
		answer, err := srv.GetMyAccess(as("dee"), connect.NewRequest(&paprikav1.GetMyAccessRequest{Namespace: roleTestNamespace, Application: "web"}))
		require.NoError(t, err)
		return answer.Msg
	}
	require.Equal(t, "off", ask().Mode)

	open := []auth.RBACRule{{Subjects: []string{"*"}, Actions: []string{"*"}, Resources: []string{"*"}, Namespaces: []string{"*"}}}
	legacy, err := auth.BuildAuthorizer(auth.Config{Enabled: true, RBACRules: open}, nil)
	require.NoError(t, err)
	answer := ask(WithAuthorizer(legacy))
	require.Equal(t, "legacy", answer.Mode)
	require.Empty(t, answer.Permissions)

	// The report says what roles would decide, while today's rules still do.
	report, err := auth.BuildAuthorizer(auth.Config{Enabled: true, RBACRules: open, Roles: &auth.RoleConfig{Mode: auth.ModeReport}}, nil)
	require.NoError(t, err)
	answer = ask(WithAuthorizer(report))
	require.Equal(t, "report", answer.Mode)
	require.Empty(t, answer.Roles)
	require.Len(t, answer.Permissions, len(auth.Permissions()))
	require.False(t, answer.Permissions[0].Allowed)
}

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

func TestGetAccessReport(t *testing.T) {
	t.Parallel()
	c, as := newEnforceCase(t)
	ask := func(who string, options ...ServerOption) (*paprikav1.GetAccessReportResponse, error) {
		answer, err := NewPaprikaServer(c.cl, nil, options...).GetAccessReport(as(who), connect.NewRequest(&paprikav1.GetAccessReportRequest{}))
		if err != nil {
			return nil, err
		}
		return answer.Msg, nil
	}
	build := func(mode auth.Mode) auth.Authorizer {
		open := []auth.RBACRule{{Subjects: []string{"*"}, Actions: []string{"*"}, Resources: []string{"*"}, Namespaces: []string{"*"}}}
		authorizer, err := auth.BuildAuthorizer(auth.Config{Enabled: true, RBACRules: open, Roles: &auth.RoleConfig{Mode: mode, Owners: []string{"root"}}}, nil)
		require.NoError(t, err)
		return authorizer
	}
	off, err := ask("dee")
	require.NoError(t, err)
	require.Equal(t, "off", off.Mode)
	for _, mode := range []auth.Mode{auth.ModeLegacy, auth.ModeEnforce} {
		answer, askErr := ask("dee", WithAuthorizer(build(mode)))
		require.NoError(t, askErr)
		require.Equal(t, string(mode), answer.Mode)
		require.Empty(t, answer.Refusals)
		require.Zero(t, answer.SinceUnixMs)
	}

	report := build(auth.ModeReport)
	require.NoError(t, report.Authorize(auth.WithApplication(auth.WithPermission(t.Context(), auth.PermissionReleasesRollback), "web"),
		&auth.Principal{Subject: "dee"}, auth.ActionWrite, auth.ResourceReleases, roleTestNamespace, "shop"))
	_, err = ask("dee", WithAuthorizer(report))
	require.Equal(t, connect.CodePermissionDenied, connect.CodeOf(err), "it names people, so today's rules don't open it")
	answer, err := ask("root", WithAuthorizer(report))
	require.NoError(t, err)
	require.Equal(t, "report", answer.Mode)
	require.Equal(t, "deployer", answer.AgentRole)
	require.NotZero(t, answer.SinceUnixMs)
	require.False(t, answer.Kept)
	require.Len(t, answer.Refusals, 1)
	got := answer.Refusals[0]
	require.Equal(t, []string{"dee", "releases.rollback", "Rolling back a release", "deployer", roleTestNamespace, "shop", "web"},
		[]string{got.Subject, got.Permission, got.Label, got.Role, got.Namespace, got.Project, got.Application})
	require.Equal(t, int64(1), got.Count)
	require.NotZero(t, got.LastUnixMs)
}

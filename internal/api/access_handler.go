package apiserver

import (
	"context"
	"errors"
	"fmt"

	"connectrpc.com/connect"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"sigs.k8s.io/controller-runtime/pkg/client"

	pipelinesv1alpha1 "github.com/benebsworth/paprika/api/pipelines/v1alpha1"
	"github.com/benebsworth/paprika/internal/api/auth"
	paprikav1 "github.com/benebsworth/paprika/internal/api/paprika/v1"
)

// accessModeOff is the mode of an install that asks nobody to sign in.
const accessModeOff = "off"

// GetMyAccess says what the caller may do: everything they were given, or each
// permission on one application. It answers about the caller only.
func (s *PaprikaServer) GetMyAccess(
	ctx context.Context,
	req *connect.Request[paprikav1.GetMyAccessRequest],
) (*connect.Response[paprikav1.GetMyAccessResponse], error) {
	if s.authorizer == nil {
		return connect.NewResponse(&paprikav1.GetMyAccessResponse{Mode: accessModeOff}), nil
	}
	principal := auth.PrincipalFromContext(ctx)
	if principal == nil {
		return nil, connect.NewError(connect.CodeUnauthenticated, auth.ErrUnauthenticated)
	}
	answer := &paprikav1.GetMyAccessResponse{
		Mode: string(auth.ModeLegacy), Subject: principal.Subject, Email: principal.Email, Agent: principal.Agent,
	}
	teller, ok := s.authorizer.(auth.AccessTeller)
	if !ok {
		return connect.NewResponse(answer), nil
	}
	mode, agentRole := teller.RoleMode()
	answer.Mode, answer.AgentRole = string(mode), string(agentRole)

	var err error
	if req.Msg.Application == "" {
		err = addGrants(ctx, teller, principal, answer)
	} else {
		err = s.addApplicationAccess(ctx, teller, principal, req.Msg, answer)
	}
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(answer), nil
}

func addGrants(ctx context.Context, teller auth.AccessTeller, principal *auth.Principal, answer *paprikav1.GetMyAccessResponse) error {
	grants, err := teller.Grants(ctx, principal)
	if err != nil {
		return fmt.Errorf("list roles: %w", err)
	}
	for i := range grants {
		answer.Grants = append(answer.Grants, &paprikav1.AccessGrant{
			Role: string(grants[i].Role), Namespaces: grants[i].Namespaces, Projects: grants[i].Projects,
			Applications: grants[i].Applications, Limited: grants[i].Limited,
		})
	}
	return nil
}

func (s *PaprikaServer) addApplicationAccess(
	ctx context.Context,
	teller auth.AccessTeller,
	principal *auth.Principal,
	about *paprikav1.GetMyAccessRequest,
	answer *paprikav1.GetMyAccessResponse,
) error {
	// Someone who can't see the application is told what they would be told if
	// it didn't exist.
	notFound := connect.NewError(connect.CodeNotFound, fmt.Errorf("application %s/%s not found", about.Namespace, about.Application))
	var app pipelinesv1alpha1.Application
	err := s.client.Get(ctx, client.ObjectKey{Namespace: about.Namespace, Name: about.Application}, &app)
	if apierrors.IsNotFound(err) {
		return notFound
	}
	if err != nil {
		return fmt.Errorf("getting application: %w", err)
	}
	if err = s.authorizeApplication(ctx, auth.ActionRead, &app); errors.Is(err, auth.ErrUnauthorized) {
		return notFound
	}
	if err != nil {
		return fmt.Errorf("check access: %w", err)
	}

	project := app.Spec.Project
	if project == "" {
		project = defaultProjectName
	}
	access, err := teller.AccessAt(ctx, principal, auth.ProjectRef{Namespace: app.Namespace, Name: project}, app.Name)
	if err != nil {
		return fmt.Errorf("work out access: %w", err)
	}
	for _, role := range access.Roles {
		answer.Roles = append(answer.Roles, string(role))
	}
	answer.Owners = access.Owners
	for _, permission := range auth.Permissions() {
		reason, refused := access.Refused[permission]
		answer.Permissions = append(answer.Permissions, &paprikav1.AccessPermission{
			Permission: string(permission), Label: permission.Label(), Allowed: !refused,
			Role: string(permission.LeastRole()), Reason: reason,
		})
	}
	return nil
}

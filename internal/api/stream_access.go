package apiserver

import (
	"context"
	"fmt"
	"slices"
	"strings"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"sigs.k8s.io/controller-runtime/pkg/client"

	pipelinesv1alpha1 "github.com/benebsworth/paprika/api/pipelines/v1alpha1"
	"github.com/benebsworth/paprika/internal/api/auth"
	"github.com/benebsworth/paprika/internal/stream"
)

// streamScope is what a stream record, capsule, guard, breaker or trigger is
// about. Either part can be empty.
type streamScope struct {
	namespace   string
	application string
}

func newStreamScope(namespace, application string) streamScope {
	return streamScope{namespace: strings.TrimSpace(namespace), application: strings.ToLower(strings.TrimSpace(application))}
}

// authorizeStreamScope authorizes action in the project of the application the
// scope names. A scope that names no known application is authorized for its
// namespace.
func (s *StreamServer) authorizeStreamScope(ctx context.Context, action auth.Action, resource auth.Resource, scope streamScope) error {
	if s.authorizer == nil || (scope.namespace == "" && !s.rolesDecide()) {
		return nil
	}
	app, err := s.streamApplication(ctx, scope)
	if err != nil {
		return err
	}
	if app == nil {
		return s.authorizeProject(ctx, action, resource, scope.namespace, "")
	}
	return s.authorizeApplication(ctx, action, app)
}

// rolesDecide reports whether access comes from roles. A record that names no
// namespace is then for people with a role on the whole install.
func (s *StreamServer) rolesDecide() bool {
	_, ok := s.authorizer.(auth.ApplicationScoper)
	return ok
}

func (s *StreamServer) streamApplication(ctx context.Context, scope streamScope) (*pipelinesv1alpha1.Application, error) {
	if scope.namespace == "" || scope.application == "" || s.client == nil {
		return nil, nil
	}
	var app pipelinesv1alpha1.Application
	err := s.client.Get(ctx, client.ObjectKey{Namespace: scope.namespace, Name: scope.application}, &app)
	if apierrors.IsNotFound(err) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("getting application %s/%s: %w", scope.namespace, scope.application, err)
	}
	return &app, nil
}

// authorizeStreamProcedure is authorizeStreamScope for the action procedure
// needs, as a ready connect error.
func (s *StreamServer) authorizeStreamProcedure(ctx context.Context, procedure string, scope streamScope) error {
	action, resource := auth.ActionFor(procedure)
	if err := s.authorizeStreamScope(ctx, action, resource, scope); err != nil {
		return streamAuthzError(err)
	}
	return nil
}

// streamViewer answers what one caller may see in the stream, and remembers
// it, because one response asks about the same few applications many times.
type streamViewer struct {
	server  *StreamServer
	allowed map[streamScope]bool
}

// streamViewerCap bounds what a viewer that lives as long as a stream keeps.
const streamViewerCap = 1024

func (s *StreamServer) newStreamViewer() *streamViewer {
	return &streamViewer{server: s, allowed: make(map[streamScope]bool, 16)}
}

func (v *streamViewer) canSee(ctx context.Context, namespace, application string) bool {
	scope := newStreamScope(namespace, application)
	if v.server.authorizer == nil || (scope.namespace == "" && !v.server.rolesDecide()) {
		return true
	}
	if ok, known := v.allowed[scope]; known {
		return ok
	}
	if len(v.allowed) >= streamViewerCap {
		v.forget()
	}
	ok := v.server.authorizeStreamScope(ctx, auth.ActionRead, auth.ResourceApplications, scope) == nil
	v.allowed[scope] = ok
	return ok
}

func (v *streamViewer) forget() { clear(v.allowed) }

// canSeeAny reports whether the caller may see application in one of
// namespaces, for summaries that list the two apart. Where the application is
// known in some of them, only those count.
func (v *streamViewer) canSeeAny(ctx context.Context, namespaces []string, application string) bool {
	known := false
	for _, namespace := range namespaces {
		app, err := v.server.streamApplication(ctx, newStreamScope(namespace, application))
		if err != nil || app == nil {
			known = known || err != nil
			continue
		}
		known = true
		if v.canSee(ctx, namespace, application) {
			return true
		}
	}
	return !known && slices.ContainsFunc(namespaces, func(namespace string) bool { return v.canSee(ctx, namespace, "") })
}

// canSeeHit reports whether the caller may see anything a contagion alert says
// about one cluster. A hit that names no namespace is about none.
func (v *streamViewer) canSeeHit(ctx context.Context, hit *stream.ContagionClusterHit) bool {
	if len(hit.Namespaces) == 0 {
		return v.canSee(ctx, "", "")
	}
	if len(hit.Apps) == 0 {
		return v.canSeeAny(ctx, hit.Namespaces, "")
	}
	return slices.ContainsFunc(hit.Apps, func(app string) bool { return v.canSeeAny(ctx, hit.Namespaces, app) })
}

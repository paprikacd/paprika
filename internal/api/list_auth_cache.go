package apiserver

import (
	"context"

	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/benebsworth/paprika/internal/api/auth"
	"github.com/benebsworth/paprika/internal/engine"
)

type listAuthDecisionKey struct {
	namespace string
	project   string
	appName   string
}

type listOwnerKey struct {
	namespace string
	appName   string
}

// listReadAuthCache memoizes read authorization decisions strictly within a
// single List* RPC call. It is never shared across requests or principals,
// preserving exact authorization semantics while eliminating repeated
// AppProject / Role lookups across hundreds of objects in the same project.
type listReadAuthCache struct {
	server    *PaprikaServer
	resource  auth.Resource
	byRole    bool
	decisions map[listAuthDecisionKey]bool
	owners    map[listOwnerKey]string
}

func (s *PaprikaServer) newListReadAuthCache(resource auth.Resource) *listReadAuthCache {
	_, byRole := s.authorizer.(auth.ApplicationScoper)
	return &listReadAuthCache{
		server:   s,
		resource: resource,
		byRole:   byRole,
	}
}

func (c *listReadAuthCache) allowsLabeled(ctx context.Context, obj client.Object) bool {
	if c.server.authorizer == nil {
		return true
	}
	labels := obj.GetLabels()
	ns := obj.GetNamespace()
	appName := labels[engine.ApplicationNameLabelKey]
	project, ok := c.resolveLabeledProject(ctx, obj, ns, labels[projectLabelKey], appName)
	if !ok {
		return false
	}

	// Only include appName in the cache key when role scoping can differentiate
	// per-application grants; legacy ProjectAuthorizer decides strictly by
	// (namespace, project).
	cacheApp := ""
	if c.byRole {
		cacheApp = appName
	}
	key := listAuthDecisionKey{namespace: ns, project: project, appName: cacheApp}
	if allowed, cached := c.decisions[key]; cached {
		return allowed
	}
	authCtx := ctx
	if appName != "" {
		authCtx = auth.WithApplication(ctx, appName)
	}
	allowed := c.server.authorizeProject(authCtx, auth.ActionRead, c.resource, ns, project) == nil
	if c.decisions == nil {
		c.decisions = make(map[listAuthDecisionKey]bool, 8)
	}
	c.decisions[key] = allowed
	return allowed
}

func (c *listReadAuthCache) resolveLabeledProject(
	ctx context.Context,
	obj client.Object,
	ns, project, appName string,
) (string, bool) {
	if project != "" {
		return project, true
	}
	if !c.byRole || appName == "" {
		return defaultProjectName, true
	}
	ownerKey := listOwnerKey{namespace: ns, appName: appName}
	if resolved, ok := c.owners[ownerKey]; ok {
		if resolved == "" {
			return defaultProjectName, true
		}
		return resolved, true
	}
	app, err := c.server.owningApplication(ctx, obj)
	if err != nil {
		return "", false
	}
	if app != nil {
		project = app.Spec.Project
	}
	if c.owners == nil {
		c.owners = make(map[listOwnerKey]string, 8)
	}
	c.owners[ownerKey] = project
	if project == "" {
		return defaultProjectName, true
	}
	return project, true
}

func (c *listReadAuthCache) allowsNamespaceProject(ctx context.Context, namespace, project string) bool {
	if c.server.authorizer == nil {
		return true
	}
	if project == "" {
		project = defaultProjectName
	}
	key := listAuthDecisionKey{namespace: namespace, project: project}
	if allowed, ok := c.decisions[key]; ok {
		return allowed
	}
	allowed := c.server.authorizeNamespaceProject(ctx, namespace, project, auth.ActionRead, c.resource) == nil
	if c.decisions == nil {
		c.decisions = make(map[listAuthDecisionKey]bool, 8)
	}
	c.decisions[key] = allowed
	return allowed
}

func (c *listReadAuthCache) allowsNamespaceProjectExact(ctx context.Context, ns, project, appName string) bool {
	if c.server.authorizer == nil {
		return true
	}
	cacheApp := ""
	if c.byRole {
		cacheApp = appName
	}
	key := listAuthDecisionKey{namespace: ns, project: project, appName: cacheApp}
	if allowed, cached := c.decisions[key]; cached {
		return allowed
	}
	authCtx := ctx
	if appName != "" {
		authCtx = auth.WithApplication(ctx, appName)
	}
	allowed := c.server.authorizeNamespaceProject(authCtx, ns, project, auth.ActionRead, c.resource) == nil
	if c.decisions == nil {
		c.decisions = make(map[listAuthDecisionKey]bool, 8)
	}
	c.decisions[key] = allowed
	return allowed
}

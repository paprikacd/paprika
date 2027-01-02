package auth

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"path"
	"slices"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	toolscache "k8s.io/client-go/tools/cache"

	corev1alpha1 "github.com/benebsworth/paprika/api/core/v1alpha1"
)

// ModeEnforce lets roles decide every call. Rules without a role only limit
// what project roles give.
const ModeEnforce Mode = "enforce"

type firstCheckKey struct{}

// withFirstCheck marks the check an interceptor makes before the handler has
// read the object. It knows the method and the request, not the project or the
// application they lead to, so it only asks whether the caller could be allowed
// at all. The handler checks the real object after it.
func withFirstCheck(ctx context.Context, projectNamed bool) context.Context {
	return context.WithValue(ctx, firstCheckKey{}, projectNamed)
}

// WithFirstCheck marks the next checks as asking only whether the caller could
// be allowed. Use it where a handler checks each object it finds afterwards.
func WithFirstCheck(ctx context.Context) context.Context {
	return withFirstCheck(ctx, true)
}

// WithPermission says which permission the next checks are about, where that is
// not the one the API method itself needs.
func WithPermission(ctx context.Context, permission Permission) context.Context {
	return withPermission(ctx, permission)
}

// needFor works out what a check asks. asked is false when a method that only
// reads checks for more: a page finding out what it may offer.
func needFor(ctx context.Context, action Action, resource Resource, namespace, project string) (n need, asked bool) {
	n = need{Action: action, Resource: resource, Namespace: namespace, Project: project, Application: ApplicationFromContext(ctx)}
	projectNamed, first := ctx.Value(firstCheckKey{}).(bool)
	permission, declared := ctx.Value(permissionKey{}).(Permission)
	asked = declared && (first || action == ActionRead || !permission.ReadOnly())
	if !asked {
		permission = PermissionOf(action, resource)
	}
	n.Permission = permission
	n.Possible = first
	if first && !projectNamed && permission.ReadOnly() {
		// The interceptor fills in the default project. A list covers them all,
		// and its handler leaves out what the caller can't see.
		n.Project = ""
	}
	return n, asked
}

// permissionsOf are the permissions behind an action on a resource. The empty
// resource stands for every one that is not listed.
var permissionsOf = map[Action]map[Resource]Permission{
	ActionRead: {
		"":                             PermissionApplicationsView,
		ResourceInsights:               PermissionDashboardsView,
		ResourceObservabilityProviders: PermissionSignalsQuery,
		ResourceWorkloads:              PermissionWorkloadsView,
		ResourceCompute:                PermissionWorkloadsView,
		ResourceAgents:                 PermissionAgentsManage,
	},
	ActionWrite: {
		"":                             PermissionApplicationsEdit,
		ResourceInsights:               PermissionDashboardsEdit,
		ResourceObservabilityProviders: PermissionProvidersManage,
		ResourceWorkloads:              PermissionWorkloadsRun,
		ResourceCompute:                PermissionWorkloadsRun,
		ResourceAgents:                 PermissionAgentsManage,
		ResourcePipelines:              PermissionPipelinesEdit,
		ResourceReleases:               PermissionReleasesRollback,
		ResourceRollouts:               PermissionRolloutsControl,
	},
	ActionAdmin: {
		"":                             PermissionInstallView,
		ResourceInsights:               PermissionProvidersManage,
		ResourceObservabilityProviders: PermissionProvidersManage,
		ResourceAgents:                 PermissionAgentsManage,
	},
}

// PermissionOf is the permission behind a check that names only an action and a
// resource: a plain HTTP route, or a page asking what it may offer.
func PermissionOf(action Action, resource Resource) Permission {
	permissions, known := permissionsOf[action]
	if !known {
		permissions = permissionsOf[ActionAdmin]
	}
	if permission, listed := permissions[resource]; listed {
		return permission
	}
	return permissions[""]
}

// ApplicationScope is which applications of a project a permission covers.
type ApplicationScope struct {
	All      bool
	Patterns []string
}

// Covers reports whether the scope holds the application called name.
func (s *ApplicationScope) Covers(name string) bool {
	return s.All || slices.ContainsFunc(s.Patterns, func(pattern string) bool { return matchesApplication(pattern, name) })
}

// Empty reports whether the scope covers nothing.
func (s *ApplicationScope) Empty() bool { return !s.All && len(s.Patterns) == 0 }

func matchesApplication(pattern, name string) bool {
	matched, err := path.Match(pattern, name)
	return err == nil && matched
}

// ApplicationScoper is implemented by an authorizer that can give access to
// some applications of a project. A list asks it once per project instead of
// once per application.
type ApplicationScoper interface {
	ApplicationScope(ctx context.Context, p *Principal, permission Permission, project ProjectRef) (ApplicationScope, error)
}

// BatchApplicationScoper evaluates multiple permissions for one project using a
// single AppProject lookup.
type BatchApplicationScoper interface {
	ApplicationScoper
	ApplicationScopes(ctx context.Context, p *Principal, project ProjectRef, permissions []Permission) ([]ApplicationScope, error)
}

// enforcingAuthorizer decides from roles.
type enforcingAuthorizer struct {
	model *roleModel
}

var (
	_ Authorizer             = (*enforcingAuthorizer)(nil)
	_ ApplicationScoper      = (*enforcingAuthorizer)(nil)
	_ BatchApplicationScoper = (*enforcingAuthorizer)(nil)
)

// Authorize returns nil, or a *Refusal that names the role the caller would
// need.
func (e *enforcingAuthorizer) Authorize(ctx context.Context, p *Principal, action Action, resource Resource, namespace, project string) error {
	if p == nil {
		return fmt.Errorf("no signed-in person: %w", ErrUnauthorized)
	}
	n, _ := needFor(ctx, action, resource, namespace, project)
	allowed, err := e.model.allows(ctx, p, &n)
	if err != nil {
		return fmt.Errorf("work out access: %w", err)
	}
	if allowed {
		return nil
	}
	refusal := &Refusal{need: n}
	if !e.model.agentMay(p, n.Permission) {
		refusal.agentRole = e.model.agentRole
	}
	return refusal
}

// where names the narrowest thing n is about.
func (n *need) where() string {
	switch {
	case n.Application != "":
		return fmt.Sprintf(" on application %s/%s", n.Namespace, n.Application)
	case n.Project != "":
		return fmt.Sprintf(" in project %s/%s", n.Namespace, n.Project)
	case n.Namespace != "":
		return " in namespace " + n.Namespace
	default:
		return ""
	}
}

// AuthorizedProjects returns the candidates the caller has the permission in
// for every application.
func (e *enforcingAuthorizer) AuthorizedProjects(
	ctx context.Context,
	p *Principal,
	action Action,
	resource Resource,
	candidates []ProjectRef,
) ([]ProjectRef, error) {
	if len(candidates) == 0 {
		return nil, nil
	}
	if p == nil {
		return []ProjectRef{}, nil
	}
	baseNeed, _ := needFor(ctx, action, resource, "", "")
	if !e.model.agentMay(p, baseNeed.Permission) {
		return []ProjectRef{}, nil
	}
	if e.model.ownerGrants(p, baseNeed.Permission) {
		return slices.Clone(candidates), nil
	}
	var stackInstall [8]*compiledInstallRule
	installRules, installAll := e.model.matchingInstallRules(p, baseNeed.Permission, stackInstall[:0])
	if installAll {
		return slices.Clone(candidates), nil
	}
	return e.filterCandidateProjects(ctx, p, &baseNeed, installRules, candidates)
}

func (e *enforcingAuthorizer) filterCandidateProjects(
	ctx context.Context,
	p *Principal,
	baseNeed *need,
	installRules []*compiledInstallRule,
	candidates []ProjectRef,
) ([]ProjectRef, error) {
	projectNamed, first := ctx.Value(firstCheckKey{}).(bool)
	clearProject := first && !projectNamed && baseNeed.Permission.ReadOnly()

	var stackLimit [16]*compiledRBACRule
	limitRules, limitAll := e.model.matchingLimitRules(p, baseNeed.Action, baseNeed.Resource, stackLimit[:0])
	indexer := e.model.projectIndexer(ctx)

	authorized := make([]ProjectRef, 0, len(candidates))
	for _, candidate := range candidates {
		n := candidateNeed(baseNeed, candidate, clearProject)
		if installRulesCover(installRules, n.Namespace, n.Project, n.Possible) {
			authorized = append(authorized, candidate)
			continue
		}
		if !e.model.limitAllowsScope(limitRules, limitAll, n.Resource, n.Namespace, n.Project) {
			continue
		}
		allowed, err := e.model.allowsCandidateProject(ctx, indexer, p, &n)
		if err != nil {
			return nil, fmt.Errorf("authorize project %s/%s: %w", candidate.Namespace, candidate.Name, fmt.Errorf("work out access: %w", err))
		}
		if allowed {
			authorized = append(authorized, candidate)
		}
	}
	return authorized, nil
}

func candidateNeed(baseNeed *need, candidate ProjectRef, clearProject bool) need {
	n := *baseNeed
	n.Namespace = candidate.Namespace
	if !clearProject {
		n.Project = candidate.Name
	}
	return n
}

func (m *roleModel) matchingLimitRules(
	p *Principal,
	action Action,
	resource Resource,
	dst []*compiledRBACRule,
) (matched []*compiledRBACRule, allowAll bool) {
	if m.limit == nil {
		return nil, true
	}
	return m.limit.matchingRulesFor(p, action, resource, dst)
}

func (m *roleModel) projectIndexer(ctx context.Context) toolscache.Indexer {
	if m.projects == nil {
		return nil
	}
	if shared, ok := m.projects.appProjectInformer(ctx); ok && shared.HasSynced() {
		return shared.GetIndexer()
	}
	return nil
}

func (m *roleModel) allowsCandidateProject(
	ctx context.Context,
	indexer toolscache.Indexer,
	p *Principal,
	n *need,
) (bool, error) {
	if m.projects == nil {
		return false, nil
	}
	if n.Project == "" {
		return m.allowsFromProjects(ctx, p, n)
	}
	ns := defaultString(n.Namespace, "default")
	if indexer != nil {
		project, found, err := m.projects.lookupAppProjectFromIndexer(indexer, ns, n.Project)
		if err != nil || !found {
			return false, err
		}
		return projectAllows(project, p, n), nil
	}
	project, err := m.projects.appProject(ctx, ns, n.Project)
	if apierrors.IsNotFound(err) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return projectAllows(project, p, n), nil
}

// ApplicationScope returns which applications of project the caller has
// permission on.
func (e *enforcingAuthorizer) ApplicationScope(ctx context.Context, p *Principal, permission Permission, project ProjectRef) (ApplicationScope, error) {
	if p == nil {
		return ApplicationScope{}, nil
	}
	n := need{Permission: permission, Action: ActionWrite, Resource: ResourceApplications, Namespace: project.Namespace, Project: project.Name}
	if permission.ReadOnly() {
		n.Action = ActionRead
	}
	return e.model.scope(ctx, p, &n)
}

// ApplicationScopes evaluates multiple permissions for one project using at
// most one AppProject lookup.
func (e *enforcingAuthorizer) ApplicationScopes(
	ctx context.Context,
	p *Principal,
	project ProjectRef,
	permissions []Permission,
) ([]ApplicationScope, error) {
	scopes := make([]ApplicationScope, len(permissions))
	if p == nil || len(permissions) == 0 {
		return scopes, nil
	}
	var (
		candidatesLoaded bool
		candidates       []*corev1alpha1.AppProject
	)
	for i, permission := range permissions {
		n := need{
			Permission: permission,
			Action:     ActionWrite,
			Resource:   ResourceApplications,
			Namespace:  project.Namespace,
			Project:    project.Name,
		}
		if permission.ReadOnly() {
			n.Action = ActionRead
		}
		scope, loaded, loadedCandidates, err := e.model.scopeWithCandidates(ctx, p, &n, candidatesLoaded, candidates)
		if err != nil {
			return nil, err
		}
		candidatesLoaded = loaded
		candidates = loadedCandidates
		scopes[i] = scope
	}
	return scopes, nil
}

// scope is allows for every application of the project n names.
func (m *roleModel) scope(ctx context.Context, p *Principal, n *need) (ApplicationScope, error) {
	scope, _, _, err := m.scopeWithCandidates(ctx, p, n, false, nil)
	return scope, err
}

func (m *roleModel) scopeWithCandidates(
	ctx context.Context,
	p *Principal,
	n *need,
	candidatesLoaded bool,
	candidates []*corev1alpha1.AppProject,
) (ApplicationScope, bool, []*corev1alpha1.AppProject, error) {
	if !m.agentMay(p, n.Permission) {
		return ApplicationScope{}, candidatesLoaded, candidates, nil
	}
	if m.installGrants(p, n) {
		return ApplicationScope{All: true}, candidatesLoaded, candidates, nil
	}
	if m.limit != nil {
		err := m.limit.Authorize(ctx, p, n.Action, n.Resource, n.Namespace, n.Project)
		if errors.Is(err, ErrUnauthorized) {
			return ApplicationScope{}, candidatesLoaded, candidates, nil
		}
		if err != nil {
			return ApplicationScope{}, candidatesLoaded, candidates, err
		}
	}
	if !candidatesLoaded {
		loaded, err := m.candidateProjects(ctx, n)
		if err != nil {
			return ApplicationScope{}, false, nil, err
		}
		candidates = loaded
		candidatesLoaded = true
	}
	return applicationScopeFromProjects(candidates, p, n), candidatesLoaded, candidates, nil
}

func applicationScopeFromProjects(candidates []*corev1alpha1.AppProject, p *Principal, n *need) ApplicationScope {
	var scope ApplicationScope
	for _, project := range candidates {
		for j := range project.Spec.Roles {
			entry := &project.Spec.Roles[j]
			if !projectRoleGrants(entry, p, n) {
				continue
			}
			if entry.Role == "" || len(entry.Applications) == 0 {
				return ApplicationScope{All: true}
			}
			scope.Patterns = append(scope.Patterns, entry.Applications...)
		}
	}
	return scope
}

// projectNames returns the names of the projects p has n's permission in, for
// callers that know a project by its name only. everywhere means p needs no
// project.
func (m *roleModel) projectNames(ctx context.Context, p *Principal, n *need) (names []string, everywhere bool, err error) {
	if !m.agentMay(p, n.Permission) {
		return nil, false, nil
	}
	if everywhere, err = m.allows(ctx, p, n); err != nil || everywhere {
		return nil, everywhere, err
	}
	allowed, err := m.namesInProjects(ctx, p, n)
	if err != nil {
		return nil, false, err
	}
	for i := range m.install {
		rule := &m.install[i]
		if rule.role.Allows(n.Permission) && rule.subjects.matches(p) && rule.anyNamespace {
			for _, name := range rule.projects {
				allowed[name] = true
			}
		}
	}
	maps.DeleteFunc(allowed, func(_ string, ok bool) bool { return !ok })
	return slices.Sorted(maps.Keys(allowed)), false, nil
}

// namesInProjects says for each project name whether p has n's permission in
// every project called that, because the same name can be used in several
// namespaces.
func (m *roleModel) namesInProjects(ctx context.Context, p *Principal, n *need) (map[string]bool, error) {
	allowed := map[string]bool{}
	if m.projects == nil {
		return allowed, nil
	}
	projects, err := m.projects.appProjects(ctx, "")
	if err != nil {
		return nil, err
	}
	var stackInstall [8]*compiledInstallRule
	installRules, installAll := m.matchingInstallRules(p, n.Permission, stackInstall[:0])
	var (
		stackLimit [16]*compiledRBACRule
		limitRules []*compiledRBACRule
		limitAll   bool
	)
	if m.limit != nil {
		limitRules, limitAll = m.limit.matchingRulesFor(p, n.Action, n.Resource, stackLimit[:0])
	}
	for _, project := range projects {
		in := *n
		in.Namespace, in.Project = project.Namespace, project.Name
		ok := installAll ||
			installRulesCover(installRules, in.Namespace, in.Project, in.Possible) ||
			(m.limitAllowsScope(limitRules, limitAll, in.Resource, in.Namespace, in.Project) && projectAllows(project, p, &in))
		before, seen := allowed[project.Name]
		allowed[project.Name] = ok && (before || !seen)
	}
	return allowed, nil
}

// BuildInstallAuthorizer is BuildAuthorizer for what belongs to the whole
// install, such as observability providers and other people's agents. Only
// auth.rbac and the owners count, never a project. With neither, nobody is
// allowed.
func BuildInstallAuthorizer(cfg *Config) (Authorizer, error) {
	legacy := NewRBACAuthorizer(cfg.RBACRules)
	if cfg.Roles == nil || cfg.Roles.Mode == "" || cfg.Roles.Mode == ModeLegacy {
		return legacy, nil
	}
	authorizer, err := BuildAuthorizer(*cfg, nil)
	if err != nil {
		return nil, err
	}
	if reporting, ok := authorizer.(*reportingAuthorizer); ok {
		reporting.next = legacy
	}
	return authorizer, nil
}

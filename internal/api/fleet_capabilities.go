package apiserver

import (
	"context"
	"errors"
	"fmt"

	"github.com/benebsworth/paprika/internal/api/auth"
	"github.com/benebsworth/paprika/internal/fleet"
)

// fleetCapabilityGrant groups UI capabilities by their unique server-side
// permission tuple. In particular, rollback and gate approval are both release
// writes, so one authorization decision controls both capabilities.
type fleetCapabilityGrant struct {
	action       auth.Action
	resource     auth.Resource
	capabilities []fleet.Capability
}

var fleetCapabilityGrants = [...]fleetCapabilityGrant{
	{
		action:   auth.ActionWrite,
		resource: auth.ResourceApplications,
		capabilities: []fleet.Capability{
			fleet.CapabilityApplicationSync,
			// ApplyResourcePatch, SyncResources, and IgnoreDriftedField all
			// authorize write on the application — the same grant covers the
			// affordance bits the console gates their buttons on.
			fleet.CapabilityResourcePatch,
			fleet.CapabilityDriftIgnore,
			// HoldRollout and ResumeRollout authorize write on the application
			// that owns the rollout.
			fleet.CapabilityRolloutHold,
		},
	},
	{
		action:   auth.ActionWrite,
		resource: auth.ResourceReleases,
		capabilities: []fleet.Capability{
			fleet.CapabilityReleaseRollback,
			fleet.CapabilityGateApprove,
		},
	},
	{
		action:       auth.ActionWrite,
		resource:     auth.ResourcePipelines,
		capabilities: []fleet.Capability{fleet.CapabilityPipelineRetry},
	},
}

// capabilityPermissionGroups groups capabilities by unique role Permission so
// roleFleetQueryScope evaluates each permission once per project.
type capabilityPermissionGroup struct {
	permission   auth.Permission
	capabilities []fleet.Capability
}

var capabilityPermissionGroups = [...]capabilityPermissionGroup{
	{
		permission:   auth.PermissionApplicationsSync,
		capabilities: []fleet.Capability{fleet.CapabilityApplicationSync, fleet.CapabilityPipelineRetry},
	},
	{
		permission:   auth.PermissionReleasesRollback,
		capabilities: []fleet.Capability{fleet.CapabilityReleaseRollback},
	},
	{
		permission:   auth.PermissionGatesApprove,
		capabilities: []fleet.Capability{fleet.CapabilityGateApprove},
	},
	{
		permission:   auth.PermissionRolloutsControl,
		capabilities: []fleet.Capability{fleet.CapabilityRolloutHold},
	},
	{
		permission:   auth.PermissionApplicationsPatch,
		capabilities: []fleet.Capability{fleet.CapabilityResourcePatch},
	},
	{
		permission:   auth.PermissionApplicationsEdit,
		capabilities: []fleet.Capability{fleet.CapabilityDriftIgnore},
	},
}

// buildFleetReadOnlyScope derives project visibility only (omitting per-project
// write/admin capabilities) for read-only fleet aggregations such as
// QueryFleetMap, QueryFleetMatrix, ListClusters, GetCluster, and GetDataSources.
func buildFleetReadOnlyScope(
	ctx context.Context,
	reader fleet.Reader,
	authorizer auth.Authorizer,
	principal *auth.Principal,
	namespaces []string,
) (fleet.QueryScope, error) {
	if reader == nil {
		return fleet.QueryScope{}, &fleet.ErrUnavailable{Reason: "fleet reader is not configured"}
	}
	projectKeys, err := reader.ProjectKeys(ctx, namespaces)
	if err != nil {
		return fleet.QueryScope{}, fmt.Errorf("load fleet project candidates: %w", err)
	}
	return buildFleetReadOnlyScopeFromProjects(ctx, authorizer, principal, projectKeys)
}

func buildFleetReadOnlyScopeFromProjects(
	ctx context.Context,
	authorizer auth.Authorizer,
	principal *auth.Principal,
	projectKeys []fleet.ProjectKey,
) (fleet.QueryScope, error) {
	projectKeys = uniqueFleetProjectKeys(projectKeys)

	if authorizer == nil {
		return unrestrictedReadOnlyScope(projectKeys), nil
	}
	if principal == nil {
		return fleet.QueryScope{}, fmt.Errorf("authorize fleet project scope: missing principal: %w", auth.ErrUnauthorized)
	}
	if scoper, ok := authorizer.(auth.ApplicationScoper); ok {
		return roleFleetReadOnlyScope(ctx, scoper, principal, projectKeys)
	}

	candidates := fleetProjectRefs(projectKeys)
	authorized, err := authorizer.AuthorizedProjects(
		ctx,
		principal,
		auth.ActionRead,
		auth.ResourceApplications,
		candidates,
	)
	if err != nil {
		return fleet.QueryScope{}, fmt.Errorf("authorize fleet project scope: %w", err)
	}
	authorizedProjects := intersectFleetProjects(projectKeys, authorized)
	scope := fleet.QueryScope{
		Projects: make(fleet.ProjectSet, len(authorizedProjects)),
	}
	for _, project := range authorizedProjects {
		scope.Projects[project] = struct{}{}
	}
	return scope, nil
}

func unrestrictedReadOnlyScope(projects []fleet.ProjectKey) fleet.QueryScope {
	scope := fleet.QueryScope{
		Projects: make(fleet.ProjectSet, len(projects)),
	}
	for _, project := range projects {
		scope.Projects[project] = struct{}{}
	}
	return scope
}

func roleFleetReadOnlyScope(
	ctx context.Context,
	scoper auth.ApplicationScoper,
	principal *auth.Principal,
	projects []fleet.ProjectKey,
) (fleet.QueryScope, error) {
	scope := fleet.QueryScope{
		Projects: make(fleet.ProjectSet, len(projects)),
	}
	for _, project := range projects {
		ref := auth.ProjectRef{Namespace: project.Namespace, Name: project.Name}
		visible, err := scoper.ApplicationScope(ctx, principal, auth.PermissionApplicationsView, ref)
		if err != nil {
			return fleet.QueryScope{}, fmt.Errorf("work out visible applications: %w", err)
		}
		if visible.Empty() {
			continue
		}
		scope.Projects[project] = struct{}{}
		if !visible.All {
			if scope.Limits == nil {
				scope.Limits = make(map[fleet.ProjectKey]fleet.ApplicationLimit)
			}
			scope.Limits[project] = fleet.ApplicationLimit{Visible: visible.Covers}
		}
	}
	return scope, nil
}

// buildFleetQueryScope derives visibility and capabilities exactly once for a
// fleet request. Candidate projects always originate from the cache-only fleet
// Reader. The authorizer may remove candidates, but its response is intersected
// with that actual set so it cannot invent visibility.
func buildFleetQueryScope(
	ctx context.Context,
	reader fleet.Reader,
	authorizer auth.Authorizer,
	principal *auth.Principal,
	namespaces []string,
) (fleet.QueryScope, error) {
	if reader == nil {
		return fleet.QueryScope{}, &fleet.ErrUnavailable{Reason: "fleet reader is not configured"}
	}

	projectKeys, err := reader.ProjectKeys(ctx, namespaces)
	if err != nil {
		return fleet.QueryScope{}, fmt.Errorf("load fleet project candidates: %w", err)
	}
	return buildFleetQueryScopeFromProjects(ctx, authorizer, principal, projectKeys)
}

// buildFleetQueryScopeFromProjects derives authorization from candidates held
// by one already-loaded immutable snapshot.
func buildFleetQueryScopeFromProjects(
	ctx context.Context,
	authorizer auth.Authorizer,
	principal *auth.Principal,
	projectKeys []fleet.ProjectKey,
) (fleet.QueryScope, error) {
	projectKeys = uniqueFleetProjectKeys(projectKeys)

	if authorizer == nil {
		return unrestrictedFleetQueryScope(projectKeys), nil
	}
	if principal == nil {
		return fleet.QueryScope{}, fmt.Errorf("authorize fleet project scope: missing principal: %w", auth.ErrUnauthorized)
	}

	if scoper, ok := authorizer.(auth.ApplicationScoper); ok {
		return roleFleetQueryScope(ctx, scoper, principal, projectKeys)
	}
	if projectAuth, ok := authorizer.(*auth.ProjectAuthorizer); ok {
		return projectAuthorizerFleetQueryScope(ctx, projectAuth, principal, projectKeys)
	}

	candidates := fleetProjectRefs(projectKeys)
	authorized, err := authorizer.AuthorizedProjects(
		ctx,
		principal,
		auth.ActionRead,
		auth.ResourceApplications,
		candidates,
	)
	if err != nil {
		return fleet.QueryScope{}, fmt.Errorf("authorize fleet project scope: %w", err)
	}
	authorizedProjects := intersectFleetProjects(projectKeys, authorized)
	return authorizedFleetQueryScope(ctx, authorizer, principal, authorizedProjects)
}

func projectAuthorizerFleetQueryScope(
	ctx context.Context,
	authorizer *auth.ProjectAuthorizer,
	principal *auth.Principal,
	projectKeys []fleet.ProjectKey,
) (fleet.QueryScope, error) {
	accessList, err := authorizer.AuthorizedProjectAccess(ctx, principal, fleetProjectRefs(projectKeys))
	if err != nil {
		return fleet.QueryScope{}, fmt.Errorf("authorize fleet project scope: %w", err)
	}
	actualSet := make(map[fleet.ProjectKey]struct{}, len(projectKeys))
	for _, pk := range projectKeys {
		actualSet[pk] = struct{}{}
	}
	scope := fleet.QueryScope{
		Projects:              make(fleet.ProjectSet, len(accessList)),
		CapabilitiesByProject: make(map[fleet.ProjectKey]fleet.CapabilitySet, len(accessList)),
	}
	for _, entry := range accessList {
		pk := fleet.ProjectKey{Namespace: entry.Project.Namespace, Name: entry.Project.Name}
		if _, known := actualSet[pk]; !known {
			continue
		}
		scope.Projects[pk] = struct{}{}
		if entry.Write {
			scope.CapabilitiesByProject[pk] = allFleetCapabilities()
		} else {
			scope.CapabilitiesByProject[pk] = fleet.CapabilitySet{}
		}
	}
	return scope, nil
}

func allFleetCapabilities() fleet.CapabilitySet {
	capabilities := make(fleet.CapabilitySet, 7)
	for _, grant := range fleetCapabilityGrants {
		for _, capability := range grant.capabilities {
			capabilities[capability] = struct{}{}
		}
	}
	return capabilities
}

// roleFleetQueryScope is the scope of a caller whose access comes from roles,
// which can cover some applications of a project.
func roleFleetQueryScope(
	ctx context.Context,
	scoper auth.ApplicationScoper,
	principal *auth.Principal,
	projects []fleet.ProjectKey,
) (fleet.QueryScope, error) {
	scope := fleet.QueryScope{
		Projects:              make(fleet.ProjectSet, len(projects)),
		CapabilitiesByProject: make(map[fleet.ProjectKey]fleet.CapabilitySet, len(projects)),
	}
	for _, project := range projects {
		if err := populateRoleProjectScope(ctx, scoper, principal, project, &scope); err != nil {
			return fleet.QueryScope{}, err
		}
	}
	return scope, nil
}

type roleProjectCapabilityState struct {
	whole     fleet.CapabilitySet
	partial   bool
	limitCaps map[fleet.Capability]func(string) bool
}

func (st *roleProjectCapabilityState) record(capabilities []fleet.Capability, covered auth.ApplicationScope) {
	if covered.Empty() {
		return
	}
	if !covered.All && !st.partial {
		st.partial = true
		st.limitCaps = make(map[fleet.Capability]func(string) bool, 7)
		for existing := range st.whole {
			st.limitCaps[existing] = allApplicationsAllowed
		}
	}
	for _, capability := range capabilities {
		st.whole[capability] = struct{}{}
		if st.partial {
			st.limitCaps[capability] = covered.Covers
		}
	}
}

var roleScopeQueryPermissions = []auth.Permission{
	auth.PermissionApplicationsView,
	auth.PermissionApplicationsSync,
	auth.PermissionReleasesRollback,
	auth.PermissionGatesApprove,
	auth.PermissionRolloutsControl,
	auth.PermissionApplicationsPatch,
	auth.PermissionApplicationsEdit,
}

func populateRoleProjectScope(
	ctx context.Context,
	scoper auth.ApplicationScoper,
	principal *auth.Principal,
	project fleet.ProjectKey,
	scope *fleet.QueryScope,
) error {
	ref := auth.ProjectRef{Namespace: project.Namespace, Name: project.Name}
	if batch, ok := scoper.(auth.BatchApplicationScoper); ok {
		return populateRoleProjectScopeBatch(ctx, batch, principal, project, ref, scope)
	}
	visible, err := scoper.ApplicationScope(ctx, principal, auth.PermissionApplicationsView, ref)
	if err != nil {
		return fmt.Errorf("work out visible applications: %w", err)
	}
	if visible.Empty() {
		return nil
	}
	scope.Projects[project] = struct{}{}
	state := roleProjectCapabilityState{
		whole:   fleet.CapabilitySet{},
		partial: !visible.All,
	}
	if state.partial {
		state.limitCaps = make(map[fleet.Capability]func(string) bool, 7)
	}
	for _, group := range capabilityPermissionGroups {
		covered, scopeErr := scoper.ApplicationScope(ctx, principal, group.permission, ref)
		if scopeErr != nil {
			return fmt.Errorf("work out %s: %w", group.permission, scopeErr)
		}
		state.record(group.capabilities, covered)
	}
	applyRoleProjectCapabilityState(project, visible, &state, scope)
	return nil
}

func populateRoleProjectScopeBatch(
	ctx context.Context,
	scoper auth.BatchApplicationScoper,
	principal *auth.Principal,
	project fleet.ProjectKey,
	ref auth.ProjectRef,
	scope *fleet.QueryScope,
) error {
	scopes, err := scoper.ApplicationScopes(ctx, principal, ref, roleScopeQueryPermissions)
	if err != nil {
		return fmt.Errorf("work out project role scopes: %w", err)
	}
	visible := scopes[0]
	if visible.Empty() {
		return nil
	}
	scope.Projects[project] = struct{}{}
	state := roleProjectCapabilityState{
		whole:   fleet.CapabilitySet{},
		partial: !visible.All,
	}
	if state.partial {
		state.limitCaps = make(map[fleet.Capability]func(string) bool, 7)
	}
	for i, group := range capabilityPermissionGroups {
		state.record(group.capabilities, scopes[i+1])
	}
	applyRoleProjectCapabilityState(project, visible, &state, scope)
	return nil
}

func applyRoleProjectCapabilityState(
	project fleet.ProjectKey,
	visible auth.ApplicationScope,
	state *roleProjectCapabilityState,
	scope *fleet.QueryScope,
) {
	if state.partial {
		if scope.Limits == nil {
			scope.Limits = make(map[fleet.ProjectKey]fleet.ApplicationLimit)
		}
		scope.Limits[project] = fleet.ApplicationLimit{Visible: visible.Covers, Capabilities: state.limitCaps}
		return
	}
	scope.CapabilitiesByProject[project] = state.whole
}

func allApplicationsAllowed(string) bool { return true }

func fleetProjectRefs(projects []fleet.ProjectKey) []auth.ProjectRef {
	refs := make([]auth.ProjectRef, 0, len(projects))
	for _, project := range projects {
		refs = append(refs, auth.ProjectRef{Namespace: project.Namespace, Name: project.Name})
	}
	return refs
}

func authorizedFleetQueryScope(
	ctx context.Context,
	authorizer auth.Authorizer,
	principal *auth.Principal,
	projects []fleet.ProjectKey,
) (fleet.QueryScope, error) {
	scope := fleet.QueryScope{
		Projects:              make(fleet.ProjectSet, len(projects)),
		CapabilitiesByProject: make(map[fleet.ProjectKey]fleet.CapabilitySet, len(projects)),
	}
	for _, project := range projects {
		scope.Projects[project] = struct{}{}
		capabilities, capabilityErr := authorizeFleetCapabilities(ctx, authorizer, principal, project)
		if capabilityErr != nil {
			return fleet.QueryScope{}, capabilityErr
		}
		scope.CapabilitiesByProject[project] = capabilities
	}
	return scope, nil
}

func intersectFleetProjects(actual []fleet.ProjectKey, authorized []auth.ProjectRef) []fleet.ProjectKey {
	authorizedSet := make(map[auth.ProjectRef]struct{}, len(authorized))
	for _, project := range authorized {
		authorizedSet[project] = struct{}{}
	}

	// Iterate actual candidates, not the authorizer response: this is stable,
	// ignores invented/duplicate responses, and preserves namespaced identity.
	intersection := make([]fleet.ProjectKey, 0, len(actual))
	for _, project := range actual {
		ref := auth.ProjectRef{Namespace: project.Namespace, Name: project.Name}
		if _, allowed := authorizedSet[ref]; allowed {
			intersection = append(intersection, project)
		}
	}
	return intersection
}

func unrestrictedFleetQueryScope(projects []fleet.ProjectKey) fleet.QueryScope {
	scope := fleet.QueryScope{
		Projects:              make(fleet.ProjectSet, len(projects)),
		CapabilitiesByProject: make(map[fleet.ProjectKey]fleet.CapabilitySet, len(projects)),
	}
	for _, project := range projects {
		scope.Projects[project] = struct{}{}
		capabilities := make(fleet.CapabilitySet, 4)
		for _, grant := range fleetCapabilityGrants {
			for _, capability := range grant.capabilities {
				capabilities[capability] = struct{}{}
			}
		}
		scope.CapabilitiesByProject[project] = capabilities
	}
	return scope
}

func authorizeFleetCapabilities(
	ctx context.Context,
	authorizer auth.Authorizer,
	principal *auth.Principal,
	project fleet.ProjectKey,
) (fleet.CapabilitySet, error) {
	capabilities := make(fleet.CapabilitySet, 4)
	for _, grant := range fleetCapabilityGrants {
		err := authorizer.Authorize(
			ctx,
			principal,
			grant.action,
			grant.resource,
			project.Namespace,
			project.Name,
		)
		if errors.Is(err, auth.ErrUnauthorized) {
			continue
		}
		if err != nil {
			return nil, fmt.Errorf(
				"authorize fleet capability for %s/%s (%s %s): %w",
				project.Namespace,
				project.Name,
				grant.action,
				grant.resource,
				err,
			)
		}
		for _, capability := range grant.capabilities {
			capabilities[capability] = struct{}{}
		}
	}
	return capabilities, nil
}

func uniqueFleetProjectKeys(projects []fleet.ProjectKey) []fleet.ProjectKey {
	seen := make(map[fleet.ProjectKey]struct{}, len(projects))
	unique := make([]fleet.ProjectKey, 0, len(projects))
	for _, project := range projects {
		if project.Namespace == "" || project.Name == "" {
			continue
		}
		if _, exists := seen[project]; exists {
			continue
		}
		seen[project] = struct{}{}
		unique = append(unique, project)
	}
	return unique
}

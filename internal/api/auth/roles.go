package auth

import "slices"

// Role is a ready-made set of permissions. An owner gives one to a person, a
// group, a CI job or an agent, for a project or for named applications in it.
// See docs/superpowers/specs/2026-12-25-application-authorization-design.md.
type Role string

// DefaultAgentRole is the most an agent may do unless the install says
// otherwise: it can deploy and roll back, but not approve or change what an
// application is.
const DefaultAgentRole = RoleDeployer

const (
	RoleViewer     Role = "viewer"
	RoleDeployer   Role = "deployer"
	RoleApprover   Role = "approver"
	RoleMaintainer Role = "maintainer"
	RoleOwner      Role = "owner"
	// RoleAdmin is given for the whole install only. It holds every permission
	// on every project, and is the only role that manages what projects share.
	RoleAdmin Role = "admin"
)

var viewerPermissions = []Permission{
	PermissionApplicationsView, PermissionApplicationsLogs, PermissionApplicationsManifests,
	PermissionWorkflowsView, PermissionWorkloadsView, PermissionStreamView, PermissionClustersView,
	PermissionDashboardsView, PermissionSignalsQuery, PermissionProvidersView,
}

var deployerPermissions = []Permission{
	PermissionApplicationsSync, PermissionApplicationsRestart, PermissionReleasesRollback,
	PermissionRolloutsControl, PermissionRecordsWrite, PermissionStreamManage, PermissionWorkflowsRun,
}

var approverPermissions = []Permission{PermissionGatesApprove, PermissionRecordsWrite}

var maintainerPermissions = []Permission{
	PermissionApplicationsEdit, PermissionApplicationsPatch, PermissionPipelinesEdit,
	PermissionRolloutsOverride, PermissionWorkloadsRun,
}

var ownerPermissions = []Permission{PermissionApplicationsDelete, PermissionAccessManage}

var adminPermissions = []Permission{PermissionDashboardsEdit, PermissionProvidersManage, PermissionAgentsManage, PermissionInstallView}

// rolePermissions spells out what each role holds. Deployer and Approver are
// separate on purpose: a team can require one person to release and another to
// approve.
var rolePermissions = map[Role][]Permission{
	RoleViewer:     viewerPermissions,
	RoleDeployer:   slices.Concat(viewerPermissions, deployerPermissions),
	RoleApprover:   slices.Concat(viewerPermissions, approverPermissions),
	RoleMaintainer: slices.Concat(viewerPermissions, deployerPermissions, approverPermissions, maintainerPermissions),
	RoleOwner:      slices.Concat(viewerPermissions, deployerPermissions, approverPermissions, maintainerPermissions, ownerPermissions),
	RoleAdmin:      slices.Concat(viewerPermissions, deployerPermissions, approverPermissions, maintainerPermissions, ownerPermissions, adminPermissions),
}

// Allows reports whether the role holds p. An unknown role holds nothing.
func (r Role) Allows(p Permission) bool {
	return slices.Contains(rolePermissions[r], p)
}

// Known reports whether r is one of the roles above.
func (r Role) Known() bool {
	_, ok := rolePermissions[r]
	return ok
}

// leastRole returns the role with the fewest permissions that holds p.
func leastRole(p Permission) Role {
	for _, role := range []Role{RoleViewer, RoleDeployer, RoleApprover, RoleMaintainer, RoleOwner, RoleAdmin} {
		if role.Allows(p) {
			return role
		}
	}
	return ""
}

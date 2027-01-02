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

var (
	viewerPermissionSet     = permissionSet(rolePermissions[RoleViewer])
	deployerPermissionSet   = permissionSet(rolePermissions[RoleDeployer])
	approverPermissionSet   = permissionSet(rolePermissions[RoleApprover])
	maintainerPermissionSet = permissionSet(rolePermissions[RoleMaintainer])
	ownerPermissionSet      = permissionSet(rolePermissions[RoleOwner])
	adminPermissionSet      = permissionSet(rolePermissions[RoleAdmin])
)

func permissionSet(perms []Permission) map[Permission]struct{} {
	set := make(map[Permission]struct{}, len(perms))
	for _, p := range perms {
		set[p] = struct{}{}
	}
	return set
}

// Allows reports whether the role holds p. An unknown role holds nothing.
func (r Role) Allows(p Permission) bool {
	switch r {
	case RoleViewer:
		_, ok := viewerPermissionSet[p]
		return ok
	case RoleDeployer:
		_, ok := deployerPermissionSet[p]
		return ok
	case RoleApprover:
		_, ok := approverPermissionSet[p]
		return ok
	case RoleMaintainer:
		_, ok := maintainerPermissionSet[p]
		return ok
	case RoleOwner:
		_, ok := ownerPermissionSet[p]
		return ok
	case RoleAdmin:
		_, ok := adminPermissionSet[p]
		return ok
	default:
		return false
	}
}

// Known reports whether r is one of the roles above.
func (r Role) Known() bool {
	switch r {
	case RoleViewer, RoleDeployer, RoleApprover, RoleMaintainer, RoleOwner, RoleAdmin:
		return true
	default:
		return false
	}
}

// LeastRole returns the role with the fewest permissions that holds p.
func (p Permission) LeastRole() Role {
	for _, role := range roleOrder {
		if role.Allows(p) {
			return role
		}
	}
	return ""
}

package auth

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"connectrpc.com/connect"

	corev1alpha1 "github.com/benebsworth/paprika/api/core/v1alpha1"
	paprikav1 "github.com/benebsworth/paprika/internal/api/paprika/v1"
)

// maxOwners is how many people a refusal names to ask.
const maxOwners = 3

// roleOrder lists the roles from the least to the most.
var roleOrder = []Role{RoleViewer, RoleDeployer, RoleApprover, RoleMaintainer, RoleOwner, RoleAdmin}

// permissionLabels says each permission the way a sentence would.
var permissionLabels = map[Permission]string{
	PermissionApplicationsView:      "Seeing an application",
	PermissionApplicationsLogs:      "Reading logs",
	PermissionApplicationsManifests: "Reading manifests",
	PermissionApplicationsSync:      "Syncing",
	PermissionApplicationsRestart:   "Restarting or scaling a workload",
	PermissionApplicationsPatch:     "Changing a live resource",
	PermissionApplicationsEdit:      "Changing an application's settings",
	PermissionApplicationsDelete:    "Deleting an application",
	PermissionAccessManage:          "Giving and removing roles",
	PermissionAgentsManage:          "Ending other people's agents",
	PermissionGatesApprove:          "Approving or rejecting a gate",
	PermissionReleasesRollback:      "Rolling back a release",
	PermissionRolloutsControl:       "Moving a rollout along or back",
	PermissionRolloutsOverride:      "Overriding a rollout's checks",
	PermissionPipelinesEdit:         "Changing a pipeline",
	PermissionRecordsWrite:          "Writing plans, runbooks and casebooks",
	PermissionWorkflowsView:         "Seeing workflows",
	PermissionWorkflowsRun:          "Running a workflow",
	PermissionWorkloadsView:         "Seeing workloads",
	PermissionWorkloadsRun:          "Starting or stopping a workload",
	PermissionStreamView:            "Watching the live stream",
	PermissionStreamManage:          "Capturing from the live stream",
	PermissionClustersView:          "Seeing clusters",
	PermissionDashboardsView:        "Seeing dashboards",
	PermissionDashboardsEdit:        "Changing dashboards",
	PermissionSignalsQuery:          "Querying metrics, logs and traces",
	PermissionProvidersView:         "Seeing observability providers",
	PermissionProvidersManage:       "Changing observability providers",
	PermissionInstallView:           "Seeing what belongs to the whole install",
}

// Label is p in words that can start a sentence.
func (p Permission) Label() string {
	if label, ok := permissionLabels[p]; ok {
		return label
	}
	return string(p)
}

// Refusal is the error of a call that roles refuse.
type Refusal struct {
	need need
	// agentRole is set when the permission is beyond what any agent may do.
	agentRole Role
}

// Error names the permission and the role it needs. The interceptor sends the
// caller a fuller sentence instead.
func (r *Refusal) Error() string {
	if r.agentRole != "" {
		return fmt.Sprintf("%s is beyond the %s role, the most an agent may do here: %s", r.need.Permission, r.agentRole, ErrUnauthorized)
	}
	return fmt.Sprintf("%s needs the %s role%s: %s", r.need.Permission, r.need.Permission.LeastRole(), r.need.where(), ErrUnauthorized)
}

// Unwrap makes every refusal an ErrUnauthorized.
func (r *Refusal) Unwrap() error { return ErrUnauthorized }

// Explanation says why roles refuse something and who can change that.
type Explanation struct {
	Permission Permission
	// Roles are the caller's own there.
	Roles []Role
	// Owners can give the role. It is empty when the caller can't see the place.
	Owners []string
	// Reason is the whole explanation in sentences.
	Reason string
}

// explainedRefusal keeps the reason as the message a client shows.
type explainedRefusal struct{ reason string }

func (e *explainedRefusal) Error() string { return e.reason }
func (e *explainedRefusal) Unwrap() error { return ErrUnauthorized }

// explainRefusal turns an error that roles caused into one that tells the
// caller what they lack. Any other error comes back unchanged.
func explainRefusal(ctx context.Context, authorizer Authorizer, err error) error {
	var refusal *Refusal
	enforcing, ok := authorizer.(*enforcingAuthorizer)
	if !ok || !errors.As(err, &refusal) {
		return err
	}
	if code := connect.CodeOf(err); code != connect.CodePermissionDenied && code != connect.CodeUnknown {
		return err // The handler chose to say something else, such as not found.
	}
	why, explainErr := enforcing.model.explain(ctx, PrincipalFromContext(ctx), &refusal.need)
	if explainErr != nil {
		return err
	}
	explained := connect.NewError(connect.CodePermissionDenied, &explainedRefusal{reason: why.Reason})
	detail, detailErr := connect.NewErrorDetail(&paprikav1.AccessRefusal{
		Permission: string(why.Permission), Role: string(why.Permission.LeastRole()), Roles: roleNames(why.Roles), Owners: why.Owners,
	})
	if detailErr == nil {
		explained.AddDetail(detail)
	}
	return explained
}

func roleNames(roles []Role) []string {
	names := make([]string, len(roles))
	for i, role := range roles {
		names[i] = string(role)
	}
	return names
}

// explain says why p may not do n.
func (m *roleModel) explain(ctx context.Context, p *Principal, n *need) (*Explanation, error) {
	if p == nil {
		return nil, fmt.Errorf("no signed-in person: %w", ErrUnauthorized)
	}
	why := &Explanation{Permission: n.Permission}
	roles, err := m.rolesAt(ctx, p, n)
	if err != nil {
		return nil, err
	}
	why.Roles = roles
	holds := "You have no role yet"
	if len(roles) > 0 {
		// Only someone with a role there learns its name or who runs it.
		holds = fmt.Sprintf("You're %s %s", roleList(roles), n.place())
		if why.Owners, err = m.ownersAt(ctx, p, n); err != nil {
			return nil, err
		}
	} else if anywhere, err := m.rolesAt(ctx, p, &need{Possible: true}); err != nil {
		return nil, err
	} else if len(anywhere) > 0 {
		holds = "Your roles don't cover this"
	}
	why.Reason = m.reason(p, n, why, holds)
	return why, nil
}

func (m *roleModel) reason(p *Principal, n *need, why *Explanation, holds string) string {
	label := n.Permission.Label()
	if !m.agentMay(p, n.Permission) {
		return fmt.Sprintf("%s is more than an agent may do. Agents stop at %s, whoever they work for.", label, m.agentRole.Title())
	}
	ask := "Ask whoever runs this Paprika."
	if len(why.Owners) > 0 {
		ask = "Ask " + listOr(why.Owners) + "."
	}
	if slices.ContainsFunc(why.Roles, func(role Role) bool { return role.Allows(n.Permission) }) {
		return fmt.Sprintf("%s, but an older rule of this install allows less. %s", holds, ask)
	}
	return fmt.Sprintf("%s. %s needs %s. %s", holds, label, n.Permission.LeastRole().Title(), ask)
}

// place names where n is about.
func (n *need) place() string {
	if where := strings.TrimSpace(n.where()); where != "" {
		return where
	}
	return "on this install"
}

// Title is the role as people see it.
func (r Role) Title() string {
	if r == "" {
		return ""
	}
	return strings.ToUpper(string(r[:1])) + string(r[1:])
}

func roleList(roles []Role) string {
	words := make([]string, len(roles))
	for i, role := range roles {
		article := "a "
		if strings.ContainsRune("aeiou", rune(role[0])) {
			article = "an "
		}
		words[i] = article + role.Title()
	}
	return strings.Join(words, " and ")
}

func listOr(names []string) string {
	if len(names) == 1 {
		return names[0]
	}
	last := len(names) - 1
	return strings.Join(names[:last], ", ") + " or " + names[last]
}

// rolesAt returns the largest roles whose every permission p has where n is
// about. Rules without a role and the agents' limit are left out: they make a
// role do less, they don't take it away.
func (m *roleModel) rolesAt(ctx context.Context, p *Principal, n *need) ([]Role, error) {
	person, unlimited := *p, *m
	person.Agent, unlimited.limit = "", nil
	var roles []Role
	for _, role := range roleOrder {
		held, err := unlimited.holds(ctx, &person, n, role)
		if err != nil {
			return nil, err
		}
		if held {
			roles = append(slices.DeleteFunc(roles, role.includes), role)
		}
	}
	return roles, nil
}

func (m *roleModel) holds(ctx context.Context, p *Principal, n *need, role Role) (bool, error) {
	for _, permission := range rolePermissions[role] {
		at := *n
		at.Permission = permission
		if allowed, err := m.allows(ctx, p, &at); err != nil || !allowed {
			return false, err
		}
	}
	return true, nil
}

// includes reports whether r allows everything other does.
func (r Role) includes(other Role) bool {
	return !slices.ContainsFunc(rolePermissions[other], func(p Permission) bool { return !r.Allows(p) })
}

// ownersAt returns up to maxOwners people or groups who can give a role where n
// is about: the project's own owners first, then the install's.
func (m *roleModel) ownersAt(ctx context.Context, p *Principal, n *need) ([]string, error) {
	projects, err := m.projectsToAsk(ctx, p, n)
	if err != nil {
		return nil, err
	}
	at := *n
	at.Possible = false // Someone who may be an owner elsewhere is no one to ask.
	n = &at
	var subjects []string
	for _, project := range projects {
		for i := range project.Spec.Roles {
			if entry := &project.Spec.Roles[i]; projectRole(entry) == RoleOwner && coversApplication(entry, n) {
				subjects = append(subjects, entry.Subjects...)
			}
		}
	}
	for i := range m.install {
		if rule := &m.install[i]; rule.role.Allows(PermissionAccessManage) && rule.covers(n.Namespace, n.Project, n.Possible) {
			subjects = append(subjects, rule.raw.Subjects...)
		}
	}
	return ownerNames(append(subjects, m.rawOwners...)), nil
}

// projectsToAsk returns the project n names. When a call is refused before its
// project is known, it returns the ones in its namespace where p has a role.
func (m *roleModel) projectsToAsk(ctx context.Context, p *Principal, n *need) ([]*corev1alpha1.AppProject, error) {
	if n.Project != "" {
		return m.candidateProjects(ctx, n)
	}
	if n.Namespace == "" || !n.Possible {
		return nil, nil
	}
	projects, err := m.candidateProjects(ctx, n)
	if err != nil {
		return nil, err
	}
	return slices.DeleteFunc(slices.Clone(projects), func(project *corev1alpha1.AppProject) bool {
		return !slices.ContainsFunc(project.Spec.Roles, func(entry corev1alpha1.AppProjectRole) bool {
			return projectRole(&entry).Allows(PermissionApplicationsView) && roleSubjectMatches(entry.Subjects, p)
		})
	}), nil
}

func ownerNames(subjects []string) []string {
	var names []string
	for _, subject := range subjects {
		name := ownerName(subject)
		if name != "" && !slices.Contains(names, name) {
			names = append(names, name)
		}
	}
	return names[:min(len(names), maxOwners)]
}

// ownerName is a subject as a sentence would name it, or "" for one that is
// nobody to ask.
func ownerName(subject string) string {
	switch kind, name, _ := strings.Cut(subject, ":"); kind {
	case "*", "ci":
		return ""
	case "user":
		return name
	case "group":
		return "the group " + name
	default:
		return subject
	}
}

// Grant is a role someone was given. An empty list means all of them.
type Grant struct {
	Role         Role
	Namespaces   []string
	Projects     []string
	Applications []string
	// Limited means a rule without a role allows less there than Role does.
	Limited bool
}

// AccessTeller is implemented by an authorizer that knows about roles.
type AccessTeller interface {
	// RoleMode says whether roles decide or are only reported on, and the most
	// an agent may do.
	RoleMode() (Mode, Role)
	// Grants returns every role p was given.
	Grants(ctx context.Context, p *Principal) ([]Grant, error)
	// AccessAt returns, for each permission, whether roles give it to p on an
	// application, with an explanation where they don't.
	AccessAt(ctx context.Context, p *Principal, project ProjectRef, application string) (*Access, error)
}

// Access is what someone may do on one application.
type Access struct {
	Roles  []Role
	Owners []string
	// Refused holds the reason for each permission p lacks.
	Refused map[Permission]string
}

var (
	_ AccessTeller = (*enforcingAuthorizer)(nil)
	_ AccessTeller = (*reportingAuthorizer)(nil)
)

// RoleMode returns ModeEnforce.
func (e *enforcingAuthorizer) RoleMode() (Mode, Role) { return ModeEnforce, e.model.agentRole }

// Grants returns every role p was given.
func (e *enforcingAuthorizer) Grants(ctx context.Context, p *Principal) ([]Grant, error) {
	return e.model.grantsOf(ctx, p)
}

// AccessAt returns what p may do on an application.
func (e *enforcingAuthorizer) AccessAt(ctx context.Context, p *Principal, project ProjectRef, application string) (*Access, error) {
	return e.model.accessAt(ctx, p, project, application)
}

// RoleMode returns ModeReport.
func (r *reportingAuthorizer) RoleMode() (Mode, Role) { return ModeReport, r.model.agentRole }

// Grants returns every role p was given, though none decides yet.
func (r *reportingAuthorizer) Grants(ctx context.Context, p *Principal) ([]Grant, error) {
	return r.model.grantsOf(ctx, p)
}

// AccessAt returns what roles would let p do on an application.
func (r *reportingAuthorizer) AccessAt(ctx context.Context, p *Principal, project ProjectRef, application string) (*Access, error) {
	return r.model.accessAt(ctx, p, project, application)
}

func (m *roleModel) accessAt(ctx context.Context, p *Principal, project ProjectRef, application string) (*Access, error) {
	access := &Access{Refused: map[Permission]string{}}
	for _, permission := range Permissions() {
		n := need{
			Permission: permission, Action: ActionWrite, Resource: ResourceApplications,
			Namespace: project.Namespace, Project: project.Name, Application: application,
		}
		if permission.ReadOnly() {
			n.Action = ActionRead
		}
		allowed, err := m.allows(ctx, p, &n)
		if err != nil {
			return nil, err
		}
		if allowed {
			continue
		}
		why, err := m.explain(ctx, p, &n)
		if err != nil {
			return nil, err
		}
		access.Refused[permission] = why.Reason
	}
	var err error
	at := need{Permission: PermissionApplicationsView, Namespace: project.Namespace, Project: project.Name, Application: application}
	if access.Roles, err = m.rolesAt(ctx, p, &at); err != nil || len(access.Roles) == 0 {
		return access, err
	}
	access.Owners, err = m.ownersAt(ctx, p, &at)
	return access, err
}

func (m *roleModel) grantsOf(ctx context.Context, p *Principal) ([]Grant, error) {
	var grants []Grant
	if m.owners.matches(p) {
		grants = append(grants, Grant{Role: RoleAdmin})
	}
	for i := range m.install {
		if rule := &m.install[i]; rule.subjects.matches(p) {
			grants = append(grants, Grant{Role: rule.role, Namespaces: named(rule.raw.Namespaces), Projects: named(rule.raw.Projects)})
		}
	}
	inProjects, err := m.projectGrants(ctx, p)
	return append(grants, inProjects...), err
}

func (m *roleModel) projectGrants(ctx context.Context, p *Principal) ([]Grant, error) {
	if m.projects == nil {
		return nil, nil
	}
	projects, err := m.projects.appProjects(ctx, "")
	if err != nil {
		return nil, err
	}
	projects = slices.SortedFunc(slices.Values(projects), func(a, b *corev1alpha1.AppProject) int {
		return cmp.Or(strings.Compare(a.Namespace, b.Namespace), strings.Compare(a.Name, b.Name))
	})
	var grants []Grant
	for _, project := range projects {
		for i := range project.Spec.Roles {
			entry := &project.Spec.Roles[i]
			role := projectRole(entry)
			if !role.Known() || role == RoleAdmin || !roleSubjectMatches(entry.Subjects, p) {
				continue
			}
			grant := Grant{Role: role, Namespaces: []string{project.Namespace}, Projects: []string{project.Name}}
			if entry.Role != "" {
				grant.Applications = slices.Clone(entry.Applications)
			}
			if grant.Limited, err = m.limits(ctx, p, role, project); err != nil {
				return nil, err
			}
			grants = append(grants, grant)
		}
	}
	return grants, nil
}

// named drops the wildcard, which Grant spells as an empty list.
func named(scope []string) []string {
	if slices.Contains(scope, "*") {
		return nil
	}
	return slices.Clone(scope)
}

// limits reports whether the rules without a role allow p less in project than
// role does.
func (m *roleModel) limits(ctx context.Context, p *Principal, role Role, project *corev1alpha1.AppProject) (bool, error) {
	if m.limit == nil {
		return false, nil
	}
	actions := []Action{ActionRead}
	if role != RoleViewer {
		actions = append(actions, ActionWrite)
	}
	for _, action := range actions {
		err := m.limit.Authorize(ctx, p, action, ResourceApplications, project.Namespace, project.Name)
		if errors.Is(err, ErrUnauthorized) {
			return true, nil
		}
		if err != nil {
			return false, err
		}
	}
	return false, nil
}

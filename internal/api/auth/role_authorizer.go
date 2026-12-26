package auth

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	apierrors "k8s.io/apimachinery/pkg/api/errors"

	corev1alpha1 "github.com/benebsworth/paprika/api/core/v1alpha1"
)

// need is one question for the role model: may this person use Permission here?
type need struct {
	Permission Permission
	// Action and Resource are what rules without a role are matched against.
	Action      Action
	Resource    Resource
	Namespace   string
	Project     string
	Application string
	// Possible asks whether the caller could be allowed, before it is known
	// what the call leads to: an empty Namespace, Project or Application may be
	// any. Without it an empty one means all of them, so only a grant that
	// covers all of them counts.
	Possible bool
}

// roleModel decides access from roles:
//
//	allowed = an install-wide role grants it
//	       or (the rules without a role allow it, or there are none)
//	          and (a role in the project grants it)
//
// Nothing is denied by a rule, so the order of rules never matters.
type roleModel struct {
	// agentRole is the most an agent may do, whoever it acts for.
	agentRole Role
	owners    []string
	install   []RBACRule      // auth.rbac entries with a role
	limit     *RBACAuthorizer // auth.rbac entries without one; nil when there are none
	projects  *ProjectAuthorizer
}

func newRoleModel(rules []RBACRule, owners []string, projects *ProjectAuthorizer) *roleModel {
	m := &roleModel{agentRole: DefaultAgentRole, owners: owners, projects: projects}
	var limits []RBACRule
	for i := range rules {
		if rules[i].Role != "" {
			m.install = append(m.install, rules[i])
			continue
		}
		limits = append(limits, rules[i])
	}
	if len(limits) > 0 {
		m.limit = NewRBACAuthorizer(limits)
	}
	return m
}

// allows reports whether p may do n. An error means the answer is unknown.
func (m *roleModel) allows(ctx context.Context, p *Principal, n *need) (bool, error) {
	projects, installWide, err := m.grants(ctx, p, n)
	if err != nil || installWide {
		return installWide, err
	}
	covers := func(entries []*corev1alpha1.AppProjectRole) bool {
		return slices.ContainsFunc(entries, func(entry *corev1alpha1.AppProjectRole) bool { return coversApplication(entry, n) })
	}
	if n.Project != "" || n.Possible {
		return slices.ContainsFunc(projects, covers), nil
	}
	// About a whole namespace, or something in it that no project claims. A
	// role in each of its projects covers that; a role in one of them doesn't.
	return n.Namespace != "" && len(projects) > 0 &&
		!slices.ContainsFunc(projects, func(entries []*corev1alpha1.AppProjectRole) bool { return !covers(entries) }), nil
}

// grants returns, for each project n may be about, the entries that give p the
// permission there, whichever applications they are for. installWide means p
// has it without them.
func (m *roleModel) grants(ctx context.Context, p *Principal, n *need) (projects [][]*corev1alpha1.AppProjectRole, installWide bool, err error) {
	if !m.agentMay(p, n.Permission) {
		return nil, false, nil
	}
	if m.installGrants(p, n) {
		return nil, true, nil
	}
	if m.limit != nil {
		err = m.limit.Authorize(ctx, p, n.Action, n.Resource, n.Namespace, n.Project)
		if errors.Is(err, ErrUnauthorized) {
			return nil, false, nil
		}
		if err != nil {
			return nil, false, err
		}
	}
	candidates, err := m.candidateProjects(ctx, n)
	if err != nil {
		return nil, false, err
	}
	projects = make([][]*corev1alpha1.AppProjectRole, len(candidates))
	for i, project := range candidates {
		for j := range project.Spec.Roles {
			if projectRoleGrants(&project.Spec.Roles[j], p, n) {
				projects[i] = append(projects[i], &project.Spec.Roles[j])
			}
		}
	}
	return projects, false, nil
}

// agentMay reports whether permission is within what agents may do. A person
// acting themselves has no such limit. Dashboards are not an application's, and
// an agent needs its own consent to change them, so there the person's own
// access decides.
func (m *roleModel) agentMay(p *Principal, permission Permission) bool {
	return p.Agent == "" || m.agentRole.Allows(permission) || permission == PermissionDashboardsEdit
}

func (m *roleModel) installGrants(p *Principal, n *need) bool {
	if roleSubjectMatches(m.owners, p) {
		return RoleAdmin.Allows(n.Permission)
	}
	for i := range m.install {
		rule := &m.install[i]
		if rule.Role.Allows(n.Permission) && roleSubjectMatches(rule.Subjects, p) && ruleCovers(rule, n) {
			return true
		}
	}
	return false
}

// ruleCovers reports whether an install rule reaches where n is about.
func ruleCovers(rule *RBACRule, n *need) bool {
	return inScope(rule.Namespaces, n.Namespace, n.Possible) &&
		(len(rule.Projects) == 0 || inScope(rule.Projects, n.Project, n.Possible))
}

// inScope reports whether a grant's scope covers name. An empty name is all of
// them, or with possible any of them.
func inScope(scope []string, name string, possible bool) bool {
	if slices.Contains(scope, "*") {
		return true
	}
	if name == "" {
		return possible && len(scope) > 0
	}
	return slices.Contains(scope, name)
}

// candidateProjects returns the project n names, or every project it may be
// about when it names none.
func (m *roleModel) candidateProjects(ctx context.Context, n *need) ([]*corev1alpha1.AppProject, error) {
	if m.projects == nil {
		return nil, nil
	}
	if n.Project == "" {
		return m.projects.appProjects(ctx, n.Namespace)
	}
	project, err := m.projects.appProject(ctx, defaultString(n.Namespace, "default"), n.Project)
	if apierrors.IsNotFound(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return []*corev1alpha1.AppProject{project}, nil
}

func projectRoleGrants(entry *corev1alpha1.AppProjectRole, p *Principal, n *need) bool {
	role := projectRole(entry)
	return role != RoleAdmin && role.Allows(n.Permission) && roleSubjectMatches(entry.Subjects, p)
}

// projectRole is the role a project entry gives. An entry from before roles
// gets the nearest one to its actions, but one for everyone gives viewer at
// most: more than that for everyone has to be written as a role.
func projectRole(entry *corev1alpha1.AppProjectRole) Role {
	if entry.Role != "" {
		return Role(entry.Role)
	}
	role := roleForActions(entry.Actions)
	if role != "" && slices.Contains(entry.Subjects, "*") {
		return RoleViewer
	}
	return role
}

func roleForActions(actions []string) Role {
	switch {
	case actionAllowed(actions, ActionAdmin):
		return RoleOwner
	case actionAllowed(actions, ActionWrite):
		return RoleMaintainer
	case actionAllowed(actions, ActionRead):
		return RoleViewer
	default:
		return ""
	}
}

func coversApplication(entry *corev1alpha1.AppProjectRole, n *need) bool {
	if entry.Role == "" || len(entry.Applications) == 0 {
		return true
	}
	if n.Application == "" {
		return n.Possible
	}
	scope := ApplicationScope{Patterns: entry.Applications}
	return scope.Covers(n.Application)
}

// roleSubjectMatches reports whether p is one of subjects. Unlike rules without
// a role, it understands user:<email>, which only an email the sign-in provider
// verified can match. A kind of subject never matches another person's raw
// subject that happens to be spelled the same.
func roleSubjectMatches(subjects []string, p *Principal) bool {
	return slices.ContainsFunc(subjects, func(subject string) bool {
		switch kind, name, _ := strings.Cut(subject, ":"); kind {
		case "*":
			return true
		case "user":
			return name != "" && p.EmailVerified && strings.EqualFold(name, p.Email)
		case "group":
			return p.IsInGroup(name)
		case "ci":
			return false // Reserved for CI jobs.
		default:
			return subject != "" && subject == p.Subject
		}
	})
}

// validateRoles refuses settings the role model can't act on, so that a typing
// mistake stops the server instead of quietly giving nobody access.
func validateRoles(rules []RBACRule, config *RoleConfig) error {
	if err := validateRoleConfig(config); err != nil {
		return err
	}
	for i := range rules {
		rule := &rules[i]
		if rule.Role == "" {
			continue
		}
		switch {
		case !rule.Role.Known():
			return fmt.Errorf("auth.rbac entry %d: unknown role %q", i, rule.Role)
		case len(rule.Subjects) == 0:
			return fmt.Errorf("auth.rbac entry %d: role %q names no subjects", i, rule.Role)
		case len(rule.Namespaces) == 0:
			return fmt.Errorf("auth.rbac entry %d: role %q names no namespaces; use \"*\" for all", i, rule.Role)
		}
	}
	return nil
}

func validateRoleConfig(config *RoleConfig) error {
	switch {
	case config.Mode != ModeReport && config.Mode != ModeEnforce:
		return fmt.Errorf("unknown auth.authorization.mode %q: use %s, %s or %s", config.Mode, ModeLegacy, ModeReport, ModeEnforce)
	case config.Mode == ModeEnforce && len(config.Owners) == 0:
		return errors.New("auth.authorization.mode enforce needs auth.authorization.owners, so that someone can always get in")
	case slices.Contains(config.Owners, "*"):
		return errors.New("auth.authorization.owners can't be everyone; name people or groups")
	}
	switch config.AgentRole {
	case "", RoleViewer, RoleDeployer, RoleApprover, RoleMaintainer:
	case RoleOwner, RoleAdmin:
		return fmt.Errorf("auth.authorization.agentRole can't be %q: an agent never manages access", config.AgentRole)
	default:
		return fmt.Errorf("auth.authorization.agentRole: unknown role %q", config.AgentRole)
	}
	return nil
}

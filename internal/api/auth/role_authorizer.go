package auth

import (
	"context"
	"errors"
	"fmt"
	"path"
	"slices"
	"strings"

	apierrors "k8s.io/apimachinery/pkg/api/errors"

	corev1alpha1 "github.com/benebsworth/paprika/api/core/v1alpha1"
)

// need is one question for the role model: may this person use Permission here?
type need struct {
	Permission Permission
	// Action and Resource are what rules without a role are matched against.
	Action    Action
	Resource  Resource
	Namespace string
	Project   string
	// Application is empty when the caller has not said which application the
	// call is about. A grant limited to some applications then counts, because
	// it may be one of them.
	Application string
}

// roleModel decides access from roles:
//
//	allowed = an install-wide role grants it
//	       or (the rules without a role allow it, or there are none)
//	          and (a role in the project grants it)
//
// Nothing is denied by a rule, so the order of rules never matters.
type roleModel struct {
	owners   []string
	install  []RBACRule      // auth.rbac entries with a role
	limit    *RBACAuthorizer // auth.rbac entries without one; nil when there are none
	projects *ProjectAuthorizer
}

func newRoleModel(rules []RBACRule, owners []string, projects *ProjectAuthorizer) *roleModel {
	m := &roleModel{owners: owners, projects: projects}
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
	if m.installGrants(p, n) {
		return true, nil
	}
	if m.limit != nil {
		err := m.limit.Authorize(ctx, p, n.Action, n.Resource, n.Namespace, n.Project)
		if errors.Is(err, ErrUnauthorized) {
			return false, nil
		}
		if err != nil {
			return false, err
		}
	}
	projects, err := m.candidateProjects(ctx, n)
	if err != nil {
		return false, err
	}
	for _, project := range projects {
		for i := range project.Spec.Roles {
			if projectRoleGrants(&project.Spec.Roles[i], p, n) {
				return true, nil
			}
		}
	}
	return false, nil
}

func (m *roleModel) installGrants(p *Principal, n *need) bool {
	if roleSubjectMatches(m.owners, p) {
		return RoleAdmin.Allows(n.Permission)
	}
	for i := range m.install {
		rule := &m.install[i]
		if rule.Role.Allows(n.Permission) && roleSubjectMatches(rule.Subjects, p) &&
			inScope(rule.Namespaces, n.Namespace) && (len(rule.Projects) == 0 || inScope(rule.Projects, n.Project)) {
			return true
		}
	}
	return false
}

// inScope reports whether a grant's scope covers name. A call that names none
// is covered by any scope, because it may be about that one.
func inScope(scope []string, name string) bool {
	return len(scope) > 0 && (name == "" || slices.Contains(scope, "*") || slices.Contains(scope, name))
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
	return role != RoleAdmin && role.Allows(n.Permission) &&
		coversApplication(entry, n.Application) && roleSubjectMatches(entry.Subjects, p)
}

// projectRole is the role a project entry gives. An entry from before roles
// gets the nearest one to its actions.
func projectRole(entry *corev1alpha1.AppProjectRole) Role {
	switch {
	case entry.Role != "":
		return Role(entry.Role)
	case actionAllowed(entry.Actions, ActionAdmin):
		return RoleOwner
	case actionAllowed(entry.Actions, ActionWrite):
		return RoleMaintainer
	case actionAllowed(entry.Actions, ActionRead):
		return RoleViewer
	default:
		return ""
	}
}

func coversApplication(entry *corev1alpha1.AppProjectRole, application string) bool {
	if entry.Role == "" || len(entry.Applications) == 0 || application == "" {
		return true
	}
	return slices.ContainsFunc(entry.Applications, func(pattern string) bool {
		matched, err := path.Match(pattern, application)
		return err == nil && matched
	})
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
func validateRoles(rules []RBACRule, owners []string) error {
	if slices.Contains(owners, "*") {
		return errors.New("auth.authorization.owners can't be everyone; name people or groups")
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

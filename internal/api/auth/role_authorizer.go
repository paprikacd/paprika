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

type compiledRoleSubjectKind uint8

const (
	roleSubjectRaw compiledRoleSubjectKind = iota
	roleSubjectUser
	roleSubjectGroup
)

type compiledRoleSubject struct {
	kind  compiledRoleSubjectKind
	value string
}

type compiledRoleSubjects struct {
	any     bool
	entries []compiledRoleSubject
}

func compileRoleSubjects(subjects []string) compiledRoleSubjects {
	var compiled compiledRoleSubjects
	if len(subjects) == 0 {
		return compiled
	}
	entries := make([]compiledRoleSubject, 0, len(subjects))
	for _, subject := range subjects {
		kind, name, _ := strings.Cut(subject, ":")
		switch kind {
		case "*":
			compiled.any = true
			return compiled
		case "user":
			if name != "" {
				entries = append(entries, compiledRoleSubject{kind: roleSubjectUser, value: name})
			}
		case "group":
			entries = append(entries, compiledRoleSubject{kind: roleSubjectGroup, value: name})
		case "ci":
			// Reserved for CI jobs.
		default:
			if subject != "" {
				entries = append(entries, compiledRoleSubject{kind: roleSubjectRaw, value: subject})
			}
		}
	}
	compiled.entries = entries
	return compiled
}

func (c *compiledRoleSubjects) matches(p *Principal) bool {
	if c.any {
		return true
	}
	for i := range c.entries {
		entry := &c.entries[i]
		switch entry.kind {
		case roleSubjectUser:
			if p.EmailVerified && strings.EqualFold(entry.value, p.Email) {
				return true
			}
		case roleSubjectGroup:
			if p.IsInGroup(entry.value) {
				return true
			}
		case roleSubjectRaw:
			if entry.value == p.Subject {
				return true
			}
		}
	}
	return false
}

type compiledInstallRule struct {
	role         Role
	subjects     compiledRoleSubjects
	anyNamespace bool
	namespaces   []string
	noProjects   bool
	anyProject   bool
	projects     []string
	raw          RBACRule
}

func compileInstallRule(rule *RBACRule) compiledInstallRule {
	anyNS, namespaces := compileWildcardList(rule.Namespaces, false)
	anyProj, projects := compileWildcardList(rule.Projects, false)
	return compiledInstallRule{
		role:         rule.Role,
		subjects:     compileRoleSubjects(rule.Subjects),
		anyNamespace: anyNS,
		namespaces:   namespaces,
		noProjects:   len(rule.Projects) == 0,
		anyProject:   anyProj,
		projects:     projects,
		raw:          *rule,
	}
}

func (r *compiledInstallRule) covers(namespace, project string, possible bool) bool {
	return inCompiledScope(r.anyNamespace, r.namespaces, namespace, possible) &&
		(r.noProjects || inCompiledScope(r.anyProject, r.projects, project, possible))
}

func inCompiledScope(anyValue bool, exact []string, name string, possible bool) bool {
	if anyValue {
		return true
	}
	if name == "" {
		return possible && len(exact) > 0
	}
	return slices.Contains(exact, name)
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
	owners    compiledRoleSubjects
	rawOwners []string
	install   []compiledInstallRule // auth.rbac entries with a role
	limit     *RBACAuthorizer       // auth.rbac entries without one; nil when there are none
	projects  *ProjectAuthorizer
}

func newRoleModel(rules []RBACRule, owners []string, projects *ProjectAuthorizer) *roleModel {
	m := &roleModel{
		agentRole: DefaultAgentRole,
		owners:    compileRoleSubjects(owners),
		rawOwners: owners,
		projects:  projects,
	}
	var limits []RBACRule
	for i := range rules {
		if rules[i].Role != "" {
			m.install = append(m.install, compileInstallRule(&rules[i]))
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
	if !m.agentMay(p, n.Permission) {
		return false, nil
	}
	if m.installGrants(p, n) {
		return true, nil
	}
	if allowed, err := m.limitAllows(ctx, p, n); err != nil || !allowed {
		return false, err
	}
	return m.allowsFromProjects(ctx, p, n)
}

func (m *roleModel) limitAllows(ctx context.Context, p *Principal, n *need) (bool, error) {
	if m.limit == nil {
		return true, nil
	}
	err := m.limit.Authorize(ctx, p, n.Action, n.Resource, n.Namespace, n.Project)
	if errors.Is(err, ErrUnauthorized) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return true, nil
}

func (m *roleModel) allowsFromProjects(ctx context.Context, p *Principal, n *need) (bool, error) {
	if m.projects == nil {
		return false, nil
	}
	if n.Project != "" {
		project, err := m.projects.appProject(ctx, defaultString(n.Namespace, "default"), n.Project)
		if apierrors.IsNotFound(err) {
			return false, nil
		}
		if err != nil {
			return false, err
		}
		return projectAllows(project, p, n), nil
	}
	candidates, err := m.projects.appProjects(ctx, n.Namespace)
	if err != nil {
		return false, err
	}
	return allowsFromProjectList(candidates, p, n), nil
}

func allowsFromProjectList(candidates []*corev1alpha1.AppProject, p *Principal, n *need) bool {
	if n.Possible {
		for _, project := range candidates {
			if projectAllows(project, p, n) {
				return true
			}
		}
		return false
	}
	// About a whole namespace, or something in it that no project claims. A
	// role in each of its projects covers that; a role in one of them doesn't.
	if n.Namespace == "" || len(candidates) == 0 {
		return false
	}
	for _, project := range candidates {
		if !projectAllows(project, p, n) {
			return false
		}
	}
	return true
}

func projectAllows(project *corev1alpha1.AppProject, p *Principal, n *need) bool {
	for i := range project.Spec.Roles {
		entry := &project.Spec.Roles[i]
		if projectRoleGrants(entry, p, n) && coversApplication(entry, n) {
			return true
		}
	}
	return false
}

// agentMay reports whether permission is within what agents may do. A person
// acting themselves has no such limit. Dashboards are not an application's, and
// an agent needs its own consent to change them, so there the person's own
// access decides.
func (m *roleModel) agentMay(p *Principal, permission Permission) bool {
	return p.Agent == "" || m.agentRole.Allows(permission) || permission == PermissionDashboardsEdit
}

func (m *roleModel) ownerGrants(p *Principal, permission Permission) bool {
	return RoleAdmin.Allows(permission) && m.owners.matches(p)
}

func (m *roleModel) installGrants(p *Principal, n *need) bool {
	if m.ownerGrants(p, n.Permission) {
		return true
	}
	for i := range m.install {
		rule := &m.install[i]
		if rule.role.Allows(n.Permission) && rule.subjects.matches(p) && rule.covers(n.Namespace, n.Project, n.Possible) {
			return true
		}
	}
	return false
}

// matchingInstallRules filters compiled install rules once for (p, permission).
func (m *roleModel) matchingInstallRules(
	p *Principal,
	permission Permission,
	dst []*compiledInstallRule,
) (matched []*compiledInstallRule, grantsAll bool) {
	for i := range m.install {
		rule := &m.install[i]
		if !rule.role.Allows(permission) || !rule.subjects.matches(p) {
			continue
		}
		if rule.anyNamespace && (rule.noProjects || rule.anyProject) {
			return nil, true
		}
		dst = append(dst, rule)
	}
	return dst, false
}

func installRulesCover(rules []*compiledInstallRule, namespace, project string, possible bool) bool {
	for _, rule := range rules {
		if rule.covers(namespace, project, possible) {
			return true
		}
	}
	return false
}

func (m *roleModel) limitAllowsScope(
	limitRules []*compiledRBACRule,
	limitAll bool,
	resource Resource,
	namespace, project string,
) bool {
	if m.limit == nil || limitAll {
		return true
	}
	if len(limitRules) == 0 {
		return false
	}
	if resource == ResourceCompute && project == "" {
		project = "*"
	}
	return matchesAnyCompiledScope(limitRules, namespace, project)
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
	for _, subject := range subjects {
		if roleSubjectMatchesOne(subject, p) {
			return true
		}
	}
	return false
}

func roleSubjectMatchesOne(subject string, p *Principal) bool {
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

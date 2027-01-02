package auth

import (
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"slices"
	"strings"
)

// Action represents an API action.
type Action string

const (
	ActionRead  Action = "read"
	ActionWrite Action = "write"
	ActionAdmin Action = "admin"
)

// Resource represents an API resource type.
type Resource string

const (
	ResourceWorkloads    Resource = "workloads"
	ResourceCompute      Resource = "compute"
	ResourceApplications Resource = "applications"
	ResourcePipelines    Resource = "pipelines"
	ResourceReleases     Resource = "releases"
	ResourceStages       Resource = "stages"
	ResourceTemplates    Resource = "templates"
	ResourceArtifacts    Resource = "artifacts"
	ResourceRollouts     Resource = "rollouts"
	ResourceInsights     Resource = "insights"
	// ResourceAgents is the agent (MCP client) access people have approved.
	// Everyone manages their own; admin on it in every namespace and project
	// manages everyone's.
	ResourceAgents Resource = "agents"
	// ResourceObservabilityProviders is the control-plane config namespace
	// hosting ObservabilityProvider CRs and their credential Secrets.
	// Providers are not project-scoped workload objects, so handlers
	// authorize them by namespace alone (an empty project matches every
	// rule's project clause).
	ResourceObservabilityProviders Resource = "observabilityproviders"
)

// ProjectRef is the full identity of an AppProject. Project names are only
// unique within their Kubernetes namespace.
type ProjectRef struct {
	Namespace string
	Name      string
}

// Authorizer decides if a principal can perform an action on a resource.
type Authorizer interface {
	Authorize(ctx context.Context, p *Principal, action Action, resource Resource, namespace, project string) error
	AuthorizedProjects(ctx context.Context, p *Principal, action Action, resource Resource, candidates []ProjectRef) ([]ProjectRef, error)
}

// RBACRule defines a single RBAC permission.
type RBACRule struct {
	// Subjects is a list of user subjects or group names (with group: prefix).
	Subjects []string
	// Actions allowed (read, write, admin).
	Actions []string
	// Resources allowed (applications, pipelines, etc.). Use * for all.
	Resources []string
	// Namespaces allowed. Use * for all.
	Namespaces []string
	// Projects allowed. Use * for all. Empty means apply regardless of project.
	Projects []string `json:"projects,omitempty"`
	// Role gives Subjects a ready-made role in Namespaces and Projects. It has
	// no effect in ModeLegacy. Actions and Resources keep their meaning there
	// and are ignored once Role counts.
	Role Role `json:"role,omitempty"`
}

// ScopeDigester is implemented by an authorizer whose decisions for a principal
// depend on that principal only through a digest. Two principals with equal
// digests receive the same answer from every Authorize call, so a cache may
// share one entry between them. An authorizer that does not implement it must
// be treated as per-principal.
type ScopeDigester interface {
	ScopeDigest(p *Principal) string
}

const (
	rbacActionRead uint8 = 1 << iota
	rbacActionWrite
	rbacActionAdmin
)

type compiledRBACRule struct {
	anySubject   bool
	subjects     []string
	groups       []string
	anyAction    bool
	actionMask   uint8
	extraActions []string
	anyResource  bool
	resources    []string
	anyNamespace bool
	namespaces   []string
	anyProject   bool
	projects     []string
}

func compileRBACRule(rule *RBACRule) compiledRBACRule {
	var c compiledRBACRule
	compileRBACSubjects(rule.Subjects, &c)
	compileRBACActions(rule.Actions, &c)
	c.anyResource, c.resources = compileWildcardList(rule.Resources, false)
	c.anyNamespace, c.namespaces = compileWildcardList(rule.Namespaces, false)
	c.anyProject, c.projects = compileWildcardList(rule.Projects, true)
	return c
}

func compileRBACSubjects(subjects []string, out *compiledRBACRule) {
	if len(subjects) == 0 {
		out.anySubject = true
		return
	}
	for _, sub := range subjects {
		if sub == "*" {
			out.anySubject = true
			return
		}
		out.subjects = append(out.subjects, sub)
		if groupName, ok := strings.CutPrefix(sub, "group:"); ok {
			out.groups = append(out.groups, groupName)
		}
	}
}

func compileRBACActions(actions []string, out *compiledRBACRule) {
	for _, a := range actions {
		switch a {
		case "*", "admin":
			out.anyAction = true
			out.actionMask = rbacActionRead | rbacActionWrite | rbacActionAdmin
			return
		case "write":
			out.actionMask |= rbacActionRead | rbacActionWrite
		case "read":
			out.actionMask |= rbacActionRead
		default:
			out.extraActions = append(out.extraActions, a)
		}
	}
}

func compileWildcardList(values []string, emptyIsAny bool) (anyValue bool, exact []string) {
	if len(values) == 0 {
		return emptyIsAny, nil
	}
	if slices.Contains(values, "*") {
		return true, nil
	}
	return false, values
}

func (c *compiledRBACRule) matchesSubjects(p *Principal) bool {
	if c.anySubject {
		return true
	}
	if slices.Contains(c.subjects, p.Subject) {
		return true
	}
	for _, groupName := range c.groups {
		if p.IsInGroup(groupName) {
			return true
		}
	}
	return false
}

func (c *compiledRBACRule) matchesAction(action Action) bool {
	if c.anyAction {
		return true
	}
	switch action {
	case ActionRead:
		return c.actionMask&rbacActionRead != 0
	case ActionWrite:
		return c.actionMask&rbacActionWrite != 0
	case ActionAdmin:
		return c.actionMask&rbacActionAdmin != 0
	default:
		return slices.Contains(c.extraActions, string(action))
	}
}

func (c *compiledRBACRule) matchesResource(resource Resource) bool {
	return c.anyResource || slices.Contains(c.resources, string(resource))
}

func (c *compiledRBACRule) matchesNamespace(namespace string) bool {
	return c.anyNamespace || slices.Contains(c.namespaces, namespace)
}

func (c *compiledRBACRule) matchesProject(project string) bool {
	return c.anyProject || project == "" || slices.Contains(c.projects, project)
}

// RBACAuthorizer implements a simple RBAC authorizer.
type RBACAuthorizer struct {
	rules       []RBACRule
	compiled    []compiledRBACRule
	rulesDigest [sha256.Size]byte
}

// NewRBACAuthorizer creates a new RBAC authorizer from rules.
func NewRBACAuthorizer(rules []RBACRule) *RBACAuthorizer {
	if rules == nil {
		rules = []RBACRule{}
	}
	compiled := make([]compiledRBACRule, len(rules))
	for i := range rules {
		compiled[i] = compileRBACRule(&rules[i])
	}
	// %#v of a slice of structs of strings is deterministic, so it names the rules exactly.
	return &RBACAuthorizer{
		rules:       rules,
		compiled:    compiled,
		rulesDigest: sha256.Sum256([]byte(fmt.Sprintf("%#v", rules))),
	}
}

// ScopeDigest returns the hex SHA-256 of the rules and of the indices of the
// rules whose subjects match p. Authorize reads the principal only through
// matchesSubjects, so the digest fixes every decision for p: the same rules
// with the same matched indices give the same answer for every resource.
func (r *RBACAuthorizer) ScopeDigest(p *Principal) string {
	var stackBuf [256]byte
	buf := append(stackBuf[:0], r.rulesDigest[:]...)
	for i := range r.compiled {
		if !r.compiled[i].matchesSubjects(p) {
			continue
		}
		buf = binary.BigEndian.AppendUint32(buf, uint32(i))
	}
	sum := sha256.Sum256(buf)
	return hex.EncodeToString(sum[:])
}

// AllowAllAuthorizer allows all authenticated requests.
type AllowAllAuthorizer struct{}

// Authorize always returns nil.
func (a *AllowAllAuthorizer) Authorize(_ context.Context, _ *Principal, _ Action, _ Resource, _, _ string) error {
	return nil
}

// AuthorizedProjects returns a defensive copy of every supplied candidate.
func (a *AllowAllAuthorizer) AuthorizedProjects(
	_ context.Context,
	_ *Principal,
	_ Action,
	_ Resource,
	candidates []ProjectRef,
) ([]ProjectRef, error) {
	return append([]ProjectRef(nil), candidates...), nil
}

// DenyAllAuthorizer denies all requests. Used as a safe default fallback when
// no authorizer is configured, so that silence does not mean "allow".
type DenyAllAuthorizer struct{}

// Authorize always returns ErrUnauthorized.
func (a *DenyAllAuthorizer) Authorize(_ context.Context, _ *Principal, _ Action, _ Resource, _, _ string) error {
	return ErrUnauthorized
}

// AuthorizedProjects returns an empty authorized set.
func (a *DenyAllAuthorizer) AuthorizedProjects(
	context.Context,
	*Principal,
	Action,
	Resource,
	[]ProjectRef,
) ([]ProjectRef, error) {
	return nil, nil
}

// Authorize checks if the principal can perform the action.
func (r *RBACAuthorizer) Authorize(_ context.Context, p *Principal, action Action, resource Resource, namespace, project string) error {
	if resource == ResourceCompute && project == "" {
		// Compute reads Pods across the requested namespace.
		project = "*"
	}
	for i := range r.compiled {
		rule := &r.compiled[i]
		if !rule.matchesAction(action) || !rule.matchesResource(resource) {
			continue
		}
		if !rule.matchesNamespace(namespace) || !rule.matchesProject(project) {
			continue
		}
		if rule.matchesSubjects(p) {
			return nil
		}
	}
	return fmt.Errorf("%s cannot %s %s/%s (project=%s): %w", p.Subject, action, resource, namespace, project, ErrUnauthorized)
}

// AllowedProjectsFor returns the explicit projects a principal is allowed to
// access for (action, resource) under this RBAC policy. When global is true,
// at least one matching rule grants access across all projects (empty or "*").
func (r *RBACAuthorizer) AllowedProjectsFor(p *Principal, action Action, resource Resource) (projects []string, global bool) {
	seen := make(map[string]struct{})
	for i := range r.compiled {
		rule := &r.compiled[i]
		if !rule.matchesAction(action) || !rule.matchesResource(resource) || !rule.matchesSubjects(p) {
			continue
		}
		if collectRuleProjects(r.rules[i].Projects, seen) {
			return nil, true
		}
	}
	if len(seen) == 0 {
		return nil, false
	}
	out := make([]string, 0, len(seen))
	for proj := range seen {
		out = append(out, proj)
	}
	slices.Sort(out)
	return out, false
}

func collectRuleProjects(ruleProjects []string, seen map[string]struct{}) (isGlobal bool) {
	if len(ruleProjects) == 0 {
		return true
	}
	for _, proj := range ruleProjects {
		if proj == "*" {
			return true
		}
		if trimmed := strings.TrimSpace(proj); trimmed != "" {
			seen[trimmed] = struct{}{}
		}
	}
	return false
}

// AuthorizedProjects filters only the supplied candidates through the same
// RBAC rules used by Authorize, pre-filtering rules once for (p, action, resource)
// so candidates avoid repeated subject/action/resource checks and denied
// candidates never allocate formatted errors.
func (r *RBACAuthorizer) AuthorizedProjects(
	_ context.Context,
	p *Principal,
	action Action,
	resource Resource,
	candidates []ProjectRef,
) ([]ProjectRef, error) {
	if len(candidates) == 0 {
		return nil, nil
	}
	var stackMatched [16]*compiledRBACRule
	matched, allowAll := r.matchingRulesFor(p, action, resource, stackMatched[:0])
	if allowAll {
		return append([]ProjectRef(nil), candidates...), nil
	}
	if len(matched) == 0 {
		return nil, nil
	}
	authorized := make([]ProjectRef, 0, len(candidates))
	for _, candidate := range candidates {
		project := candidate.Name
		if resource == ResourceCompute && project == "" {
			project = "*"
		}
		if matchesAnyCompiledScope(matched, candidate.Namespace, project) {
			authorized = append(authorized, candidate)
		}
	}
	return authorized, nil
}

func (r *RBACAuthorizer) matchingRulesFor(
	p *Principal,
	action Action,
	resource Resource,
	dst []*compiledRBACRule,
) (matched []*compiledRBACRule, allowAll bool) {
	for i := range r.compiled {
		rule := &r.compiled[i]
		if !rule.matchesAction(action) || !rule.matchesResource(resource) || !rule.matchesSubjects(p) {
			continue
		}
		if rule.anyNamespace && rule.anyProject {
			return nil, true
		}
		dst = append(dst, rule)
	}
	return dst, false
}

func matchesAnyCompiledScope(rules []*compiledRBACRule, namespace, project string) bool {
	for _, rule := range rules {
		if rule.matchesNamespace(namespace) && rule.matchesProject(project) {
			return true
		}
	}
	return false
}

func filterAuthorizedProjects(
	ctx context.Context,
	authorizer interface {
		Authorize(context.Context, *Principal, Action, Resource, string, string) error
	},
	p *Principal,
	action Action,
	resource Resource,
	candidates []ProjectRef,
) ([]ProjectRef, error) {
	if len(candidates) == 0 {
		return nil, nil
	}
	authorized := make([]ProjectRef, 0, len(candidates))
	for _, candidate := range candidates {
		err := authorizer.Authorize(ctx, p, action, resource, candidate.Namespace, candidate.Name)
		switch {
		case err == nil:
			authorized = append(authorized, candidate)
		case errors.Is(err, ErrUnauthorized):
			continue
		default:
			return nil, fmt.Errorf("authorize project %s/%s: %w", candidate.Namespace, candidate.Name, err)
		}
	}
	return authorized, nil
}

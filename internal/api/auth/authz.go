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

// RBACAuthorizer implements a simple RBAC authorizer.
type RBACAuthorizer struct {
	rules       []RBACRule
	rulesDigest [sha256.Size]byte
}

// NewRBACAuthorizer creates a new RBAC authorizer from rules.
func NewRBACAuthorizer(rules []RBACRule) *RBACAuthorizer {
	if rules == nil {
		rules = []RBACRule{}
	}
	// %#v of a slice of structs of strings is deterministic, so it names the rules exactly.
	return &RBACAuthorizer{rules: rules, rulesDigest: sha256.Sum256([]byte(fmt.Sprintf("%#v", rules)))}
}

// ScopeDigest returns the hex SHA-256 of the rules and of the indices of the
// rules whose subjects match p. Authorize reads the principal only through
// matchesSubjects, so the digest fixes every decision for p: the same rules
// with the same matched indices give the same answer for every resource.
func (r *RBACAuthorizer) ScopeDigest(p *Principal) string {
	h := sha256.New()
	h.Write(r.rulesDigest[:])
	var index [4]byte
	for i := range r.rules {
		if !r.matchesSubjects(&r.rules[i], p) {
			continue
		}
		binary.BigEndian.PutUint32(index[:], uint32(i))
		h.Write(index[:])
	}
	return hex.EncodeToString(h.Sum(nil))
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
	for i := range r.rules {
		rule := &r.rules[i]
		if !r.matchesSubjects(rule, p) {
			continue
		}
		if !r.matchesActions(rule, action) {
			continue
		}
		if !r.matchesResources(rule, resource) {
			continue
		}
		if !r.matchesNamespaces(rule, namespace) {
			continue
		}
		if !r.matchesProjects(rule, project) {
			continue
		}
		return nil
	}
	return fmt.Errorf("%s cannot %s %s/%s (project=%s): %w", p.Subject, action, resource, namespace, project, ErrUnauthorized)
}

// AllowedProjectsFor returns the explicit projects a principal is allowed to
// access for (action, resource) under this RBAC policy. When global is true,
// at least one matching rule grants access across all projects (empty or "*").
func (r *RBACAuthorizer) AllowedProjectsFor(p *Principal, action Action, resource Resource) (projects []string, global bool) {
	seen := make(map[string]struct{})
	for i := range r.rules {
		rule := &r.rules[i]
		if !r.matchesSubjects(rule, p) || !r.matchesActions(rule, action) || !r.matchesResources(rule, resource) {
			continue
		}
		if collectRuleProjects(rule.Projects, seen) {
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
// RBAC rules used by Authorize.
func (r *RBACAuthorizer) AuthorizedProjects(
	ctx context.Context,
	p *Principal,
	action Action,
	resource Resource,
	candidates []ProjectRef,
) ([]ProjectRef, error) {
	return filterAuthorizedProjects(ctx, r, p, action, resource, candidates)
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

func (r *RBACAuthorizer) matchesSubjects(rule *RBACRule, p *Principal) bool {
	if len(rule.Subjects) == 0 {
		return true
	}
	for _, sub := range rule.Subjects {
		if sub == "*" || sub == p.Subject {
			return true
		}
		if strings.HasPrefix(sub, "group:") {
			groupName := strings.TrimPrefix(sub, "group:")
			if p.IsInGroup(groupName) {
				return true
			}
		}
	}
	return false
}

func (r *RBACAuthorizer) matchesActions(rule *RBACRule, action Action) bool {
	for _, a := range rule.Actions {
		if a == "*" || a == string(action) {
			return true
		}
		if a == "admin" {
			return true
		}
		if a == "write" && action == ActionRead {
			return true
		}
	}
	return false
}

func (r *RBACAuthorizer) matchesResources(rule *RBACRule, resource Resource) bool {
	for _, res := range rule.Resources {
		if res == "*" || res == string(resource) {
			return true
		}
	}
	return false
}

func (r *RBACAuthorizer) matchesNamespaces(rule *RBACRule, namespace string) bool {
	for _, ns := range rule.Namespaces {
		if ns == "*" || ns == namespace {
			return true
		}
	}
	return false
}

func (r *RBACAuthorizer) matchesProjects(rule *RBACRule, project string) bool {
	if len(rule.Projects) == 0 || project == "" {
		return true
	}
	for _, p := range rule.Projects {
		if p == "*" || p == project {
			return true
		}
	}
	return false
}

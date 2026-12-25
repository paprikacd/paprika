package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sort"

	sdkmcp "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/benebsworth/paprika/internal/api/auth"
	"github.com/benebsworth/paprika/internal/api/paprika/v1/v1connect"
)

// InvokeFunc executes a tool by calling the Connect API. Implementations hold
// no authorization logic: the interceptor chain behind client enforces it.
type InvokeFunc func(ctx context.Context, client v1connect.PaprikaServiceClient, args json.RawMessage) (any, error)

// Tool is one MCP tool. Scope is a required field and is never derived from
// the procedure name — see the spec's Context section for why that derivation
// is unsafe.
type Tool struct {
	Name         string
	Title        string
	Description  string
	Scope        Scope
	Destructive  bool
	InputSchema  json.RawMessage
	OutputSchema json.RawMessage
	// Permission is filled in by Register from toolPermissions when empty.
	Permission auth.Permission
	Meta       sdkmcp.Meta
	Icons      []sdkmcp.Icon
	Invoke     InvokeFunc
}

// Registry holds the tools exposed over MCP.
type Registry struct {
	tools map[string]Tool
}

func NewRegistry() *Registry {
	return &Registry{tools: make(map[string]Tool)}
}

func (r *Registry) Register(t Tool) error { //nolint:gocritic
	if t.Permission == "" {
		t.Permission = toolPermissions[t.Name]
	}
	if err := checkToolPermission(&t); err != nil {
		return err
	}
	switch {
	case t.Name == "":
		return errors.New("tool name is required")
	case !isKnownScope(t.Scope):
		return fmt.Errorf("tool %q: scope must be %q, %q, %q or %q", t.Name, ScopeRead, ScopeWrite, ScopeObserve, ScopeInsightsWrite)
	case t.Invoke == nil:
		return fmt.Errorf("tool %q: Invoke is required", t.Name)
	case t.Destructive && t.Scope != ScopeWrite:
		return fmt.Errorf("tool %q: destructive tools must have scope %q", t.Name, ScopeWrite)
	case len(t.InputSchema) == 0:
		return fmt.Errorf("tool %q: InputSchema is required", t.Name)
	}
	if _, exists := r.tools[t.Name]; exists {
		return fmt.Errorf("tool %q already registered", t.Name)
	}
	r.tools[t.Name] = t
	return nil
}

// checkToolPermission refuses a tool that declares no permission, or one whose
// scope and permission disagree about whether it changes anything.
func checkToolPermission(t *Tool) error {
	if t.Name == "" || !isKnownScope(t.Scope) {
		return nil // Register reports these itself.
	}
	if t.Permission == "" {
		return fmt.Errorf("tool %q: add the permission it needs to toolPermissions", t.Name)
	}
	if changes := t.Scope == ScopeWrite || t.Scope == ScopeInsightsWrite; changes == t.Permission.ReadOnly() {
		return fmt.Errorf("tool %q: scope %q and permission %q disagree about whether it changes anything", t.Name, t.Scope, t.Permission)
	}
	return nil
}

func (r *Registry) Lookup(name string) (Tool, bool) {
	t, ok := r.tools[name]
	return t, ok
}

// All returns tools sorted by name so listings are stable across calls.
func (r *Registry) All() []Tool {
	out := make([]Tool, 0, len(r.tools))
	for name := range r.tools {
		out = append(out, r.tools[name])
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

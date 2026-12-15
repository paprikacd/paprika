package auth

import (
	"context"
	"encoding/json"
	"net/http"
	"slices"

	"sigs.k8s.io/controller-runtime/pkg/client"
)

type allowedProjectsContextKey struct{}

// WithAllowedProjects attaches a verified list of permitted project names to ctx.
func WithAllowedProjects(ctx context.Context, projects []string) context.Context {
	return context.WithValue(ctx, allowedProjectsContextKey{}, slices.Clone(projects))
}

// AllowedProjectsFromContext returns the verified project allowlist attached to
// ctx, or nil when access is unrestricted ("*").
func AllowedProjectsFromContext(ctx context.Context) []string {
	v, ok := ctx.Value(allowedProjectsContextKey{}).([]string)
	if !ok {
		return nil
	}
	return slices.Clone(v)
}

// HTTPMiddlewareWithProjectScope applies the same authenticators and global RBAC
// policy as HTTPMiddleware, and when allowProjectScope(r) is true also admits
// principals whose RBAC rules grant explicit project-scoped access to (action, resource),
// attaching their sorted permitted project names to the request context.
func HTTPMiddlewareWithProjectScope(
	ctx context.Context,
	fullCfg Config,
	globalCfg Config,
	classifyRequest func(*http.Request) (Action, Resource, bool),
) (func(http.Handler) http.Handler, error) {
	if !fullCfg.Enabled {
		return func(next http.Handler) http.Handler { return next }, nil
	}
	authn, globalAuthz, err := buildAuthnAuthz(ctx, globalCfg, nil)
	if err != nil {
		return nil, err
	}
	projectRBAC := NewRBACAuthorizer(fullCfg.RBACRules)
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			requestCtx := WithRequest(r.Context(), r)
			principal, err := authn.Authenticate(requestCtx)
			if err != nil {
				httpAuthError(w, http.StatusUnauthorized, "authentication required")
				return
			}
			requestCtx = WithPrincipal(requestCtx, principal)
			action, resource, allowProjectScope := classifyRequest(r)
			if globalAuthz.Authorize(requestCtx, principal, action, resource, "", "") == nil {
				next.ServeHTTP(w, r.WithContext(requestCtx))
				return
			}
			if allowProjectScope {
				projects, isGlobal := projectRBAC.AllowedProjectsFor(principal, action, resource)
				if isGlobal {
					next.ServeHTTP(w, r.WithContext(requestCtx))
					return
				}
				if len(projects) > 0 {
					next.ServeHTTP(w, r.WithContext(WithAllowedProjects(requestCtx, projects)))
					return
				}
			}
			httpAuthError(w, http.StatusForbidden, "permission denied")
		})
	}, nil
}

// HTTPMiddleware applies the same authenticators and RBAC policy as the Connect
// API to ordinary HTTP handlers. Pass a nil reader for global resources whose
// access must be explicitly granted by global RBAC, rather than an AppProject.
func HTTPMiddleware(ctx context.Context, cfg Config, reader client.Reader, classifyRequest func(*http.Request) (Action, Resource)) (func(http.Handler) http.Handler, error) {
	if !cfg.Enabled {
		return func(next http.Handler) http.Handler { return next }, nil
	}
	authn, authz, err := buildAuthnAuthz(ctx, cfg, reader)
	if err != nil {
		return nil, err
	}
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			requestCtx := WithRequest(r.Context(), r)
			principal, err := authn.Authenticate(requestCtx)
			if err != nil {
				httpAuthError(w, http.StatusUnauthorized, "authentication required")
				return
			}
			requestCtx = WithPrincipal(requestCtx, principal)
			action, resource := classifyRequest(r)
			if err := authz.Authorize(requestCtx, principal, action, resource, "", ""); err != nil {
				httpAuthError(w, http.StatusForbidden, "permission denied")
				return
			}
			next.ServeHTTP(w, r.WithContext(requestCtx))
		})
	}, nil
}

func httpAuthError(w http.ResponseWriter, status int, message string) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]string{"error": message}) //nolint:errcheck // The status is already written; a failed error response cannot be recovered.
}

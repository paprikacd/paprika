package auth

import (
	"context"
	"encoding/json"
	"net/http"
	"slices"

	"sigs.k8s.io/controller-runtime/pkg/client"
	logf "sigs.k8s.io/controller-runtime/pkg/log"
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

// HTTPRoute is what a plain HTTP request needs.
type HTTPRoute struct {
	Action     Action
	Resource   Resource
	Permission Permission
	// PerProject means the route shows a caller with access in some projects
	// only those, from AllowedProjectsFromContext.
	PerProject bool
}

// HTTPMiddlewareWithProjectScope applies the same authenticators and global RBAC
// policy as HTTPMiddleware, and when the route is PerProject also admits
// principals whose access is limited to some projects, attaching their sorted
// permitted project names to the request context. reader finds the AppProjects
// that give roles; with nil only auth.rbac does.
func HTTPMiddlewareWithProjectScope(
	ctx context.Context,
	fullCfg Config,
	globalCfg Config,
	reader client.Reader,
	classifyRequest func(*http.Request) HTTPRoute,
) (func(http.Handler) http.Handler, error) {
	if !fullCfg.Enabled {
		return func(next http.Handler) http.Handler { return next }, nil
	}
	authn, err := BuildAuthenticator(ctx, fullCfg)
	if err != nil {
		return nil, err
	}
	access, err := newHTTPAccess(&fullCfg, globalCfg, reader)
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
			projects, everywhere := access.decide(requestCtx, principal, classifyRequest(r))
			if everywhere {
				next.ServeHTTP(w, r.WithContext(requestCtx))
				return
			}
			if len(projects) > 0 {
				next.ServeHTTP(w, r.WithContext(WithAllowedProjects(requestCtx, projects)))
				return
			}
			httpAuthError(w, http.StatusForbidden, "permission denied")
		})
	}, nil
}

// httpAccess decides HTTPMiddlewareWithProjectScope requests.
type httpAccess struct {
	mode    Mode
	legacy  Authorizer
	rules   *RBACAuthorizer
	model   *roleModel
	refused *RefusalReport
}

func newHTTPAccess(cfg *Config, globalCfg Config, reader client.Reader) (*httpAccess, error) {
	// Checks the settings, and makes the role model when they ask for one.
	authorizer, err := BuildAuthorizer(*cfg, reader)
	if err != nil {
		return nil, err
	}
	access := &httpAccess{mode: ModeLegacy, rules: NewRBACAuthorizer(cfg.RBACRules), legacy: buildLegacyAuthorizer(&globalCfg, nil)}
	switch a := authorizer.(type) {
	case *enforcingAuthorizer:
		access.mode, access.model = ModeEnforce, a.model
	case *reportingAuthorizer:
		access.mode, access.model, access.refused = ModeReport, a.model, a.report
	default:
	}
	return access, nil
}

// decide returns the projects p may use route for, or everywhere.
func (a *httpAccess) decide(ctx context.Context, p *Principal, route HTTPRoute) (projects []string, everywhere bool) {
	if a.mode == ModeEnforce {
		return a.fromRoles(ctx, p, route)
	}
	everywhere = a.legacy.Authorize(ctx, p, route.Action, route.Resource, "", "") == nil
	if !everywhere && route.PerProject {
		projects, everywhere = a.rules.AllowedProjectsFor(p, route.Action, route.Resource)
	}
	if a.mode == ModeReport && (everywhere || len(projects) > 0) {
		if wouldBe, all := a.fromRoles(ctx, p, route); !all && len(wouldBe) == 0 {
			a.refused.record(ctx, p, route.need(), !a.model.agentMay(p, route.Permission))
		}
	}
	return projects, everywhere
}

func (a *httpAccess) fromRoles(ctx context.Context, p *Principal, route HTTPRoute) (projects []string, everywhere bool) {
	projects, everywhere, err := a.model.projectNames(ctx, p, route.need())
	if err != nil {
		logf.FromContext(ctx).Error(err, "Could not work out access", "permission", route.Permission)
		return nil, false
	}
	if !route.PerProject {
		return nil, everywhere
	}
	return projects, everywhere
}

func (r HTTPRoute) need() *need {
	return &need{Permission: r.Permission, Action: r.Action, Resource: r.Resource}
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

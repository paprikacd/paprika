package apiserver

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httputil"
	"net/url"
	"path"
	"slices"
	"strings"
	"time"

	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/benebsworth/paprika/internal/api/auth"
	"github.com/benebsworth/paprika/internal/insights"
	"github.com/benebsworth/paprika/internal/insights/revisionsource"
)

const InsightsPrefix = "/api/insights"

// InsightsProxyOptions enables delegation to the separately authorized Observe gateway.
// The issuer must match that gateway's configured public URL.
type InsightsProxyOptions struct {
	ObservabilityIssuer string
	// Projects finds the AppProjects whose roles open dashboards. Without it
	// only auth.rbac does.
	Projects client.Reader
}

type insightsObserveTokenKey struct{}

// NewInsightsProxy keeps provider credentials and the service token out of the
// browser. Only configured destinations are accepted; browser-provided URLs,
// cookies, authorization, and forwarding headers are never sent upstream.
func NewInsightsProxy(ctx context.Context, cfg auth.Config, endpoint, token string, options ...InsightsProxyOptions) (http.Handler, error) {
	if endpoint == "" {
		return http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			insightsProxyError(w, http.StatusServiceUnavailable, "Insights service is not configured")
		}), nil
	}
	var issuer string
	var projects client.Reader
	if len(options) > 0 {
		issuer, projects = options[0].ObservabilityIssuer, options[0].Projects
	}
	if issuer != "" && (!cfg.Enabled || len(cfg.TokenSecret) == 0) {
		return nil, errors.New("insights observability integration requires authentication and a signing secret")
	}
	u, err := insightsEndpoint(endpoint, token)
	if err != nil {
		return nil, err
	}
	middleware, err := auth.HTTPMiddlewareWithProjectScope(ctx, cfg, insightsGlobalAuthConfig(cfg), projects, insightsRoute)
	if err != nil {
		return nil, fmt.Errorf("configure insights authentication: %w", err)
	}
	proxy, err := insightsReverseProxy(u, token)
	if err != nil {
		return nil, err
	}
	return rejectNonCanonicalInsightsPath(middleware(insightsProxyRequestHandler(proxy, cfg, issuer))), nil
}

// rejectNonCanonicalInsightsPath blocks path traversal, double slashes, trailing
// slashes, and percent-encoded dot/slash sequences before route classification
// runs, so a request can never be authorized under one Insights route prefix and
// routed to another upstream (such as /dashboards/../provider-configs).
func rejectNonCanonicalInsightsPath(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !isCanonicalInsightsPath(r.URL) {
			insightsProxyError(w, http.StatusBadRequest, "invalid Insights request path")
			return
		}
		next.ServeHTTP(w, r)
	})
}

func isCanonicalInsightsPath(u *url.URL) bool {
	if u == nil || u.Path == "" || u.Path != path.Clean(u.Path) {
		return false
	}
	if u.Path != InsightsPrefix && !strings.HasPrefix(u.Path, InsightsPrefix+"/") {
		return false
	}
	return !hasEncodedPathTraversal(u.RawPath)
}

func hasEncodedPathTraversal(rawPath string) bool {
	if rawPath == "" {
		return false
	}
	lower := strings.ToLower(rawPath)
	for _, bad := range []string{"%2e", "%2f", "%5c", ".."} {
		if strings.Contains(lower, bad) {
			return true
		}
	}
	return false
}

func insightsEndpoint(endpoint, token string) (*url.URL, error) {
	u, err := url.Parse(endpoint)
	if err != nil || !validInsightsOrigin(u) {
		return nil, errors.New("PAPRIKA_INSIGHTS_URL must be an HTTP(S) origin without credentials")
	}
	if len(token) < 32 || strings.ContainsAny(token, "\r\n") {
		return nil, errors.New("PAPRIKA_INSIGHTS_TOKEN must contain at least 32 characters")
	}
	return u, nil
}

func validInsightsOrigin(u *url.URL) bool {
	return u.Hostname() != "" && (u.Scheme == "http" || u.Scheme == "https") && u.User == nil && u.RawQuery == "" && u.Fragment == "" && (u.Path == "" || u.Path == "/")
}

func insightsGlobalAuthConfig(cfg auth.Config) auth.Config {
	// Insights currently exposes instance-wide providers/dashboards. Existing
	// project-scoped wildcard rules must not silently gain global access through
	// the ordinary authorizer's empty-project fallback.
	globalConfig := cfg
	globalConfig.RBACRules = nil
	for i := range cfg.RBACRules {
		rule := &cfg.RBACRules[i]
		if len(rule.Projects) == 0 || slices.Contains(rule.Projects, "*") {
			globalConfig.RBACRules = append(globalConfig.RBACRules, *rule)
		}
	}
	return globalConfig
}

func insightsRoute(r *http.Request) auth.HTTPRoute {
	cleanPath := path.Clean(r.URL.Path)
	action, resource := insightsRequestPermissionForPath(r.Method, cleanPath)
	return auth.HTTPRoute{
		Action: action, Resource: resource, Permission: auth.PermissionOf(action, resource),
		PerProject: insightsProjectScopedDashboardRoute(cleanPath),
	}
}

// insightsProjectScopedDashboardRoute reports whether a request targets
// dashboard document or revision CRUD routes that honor project-scoped RBAC.
// Live query / probe endpoints like /variable-options execute against
// instance-wide datasources and keep global Insights authorization.
func insightsProjectScopedDashboardRoute(path string) bool {
	if path == InsightsPrefix+"/dashboards" {
		return true
	}
	if !strings.HasPrefix(path, InsightsPrefix+"/dashboards/") {
		return false
	}
	if path == InsightsPrefix+"/dashboards/validate" ||
		path == InsightsPrefix+"/dashboards/convert" ||
		strings.HasSuffix(path, "/variable-options") {
		return false
	}
	return true
}

func insightsRequestPermission(r *http.Request) (auth.Action, auth.Resource) {
	return insightsRequestPermissionForPath(r.Method, path.Clean(r.URL.Path))
}

func insightsRequestPermissionForPath(method, cleanPath string) (auth.Action, auth.Resource) {
	if cleanPath == InsightsPrefix+"/provider-configs" || strings.HasPrefix(cleanPath, InsightsPrefix+"/provider-configs/") {
		return auth.ActionAdmin, auth.ResourceInsights
	}
	if method == http.MethodGet || method == http.MethodHead || (method == http.MethodPost && insightsReadPost(cleanPath)) {
		return auth.ActionRead, auth.ResourceInsights
	}
	return auth.ActionWrite, auth.ResourceInsights
}

// insightsReadPost lists the POST routes that read or probe without writing.
// The dry run validates a document and stores nothing, and convert only prints one, so both take the read permission.
func insightsReadPost(path string) bool {
	switch path {
	case InsightsPrefix + "/query", InsightsPrefix + "/query-dashboard", InsightsPrefix + "/related-logs",
		InsightsPrefix + "/logs/query", InsightsPrefix + "/profiles/compare",
		InsightsPrefix + "/rule-dryrun", InsightsPrefix + "/synthetic-journeys/summarize", InsightsPrefix + "/cost-allocation/evaluate",
		InsightsPrefix + "/alert-rules/test",
		InsightsPrefix + "/dashboards/validate", InsightsPrefix + "/dashboards/convert":
		return true
	}
	return (strings.HasPrefix(path, InsightsPrefix+"/providers/") && strings.HasSuffix(path, "/test")) ||
		(strings.HasPrefix(path, InsightsPrefix+"/dashboards/") && strings.HasSuffix(path, "/variable-options"))
}

// The API proxy bounds a whole Insights request, and its response-header wait is
// shorter, so the proxy gives up before the browser does. Both sit outside the
// Insights budgets, which the ordering test in this package checks.
const (
	insightsProxyContextTimeout = 28 * time.Second
	insightsProxyHeaderTimeout  = 25 * time.Second
)

func insightsReverseProxy(u *url.URL, token string) (*httputil.ReverseProxy, error) {
	base, ok := http.DefaultTransport.(*http.Transport)
	if !ok {
		return nil, errors.New("insights proxy requires an HTTP transport")
	}
	transport := base.Clone()
	transport.ResponseHeaderTimeout = insightsProxyHeaderTimeout
	transport.MaxIdleConnsPerHost = 16
	proxy := &httputil.ReverseProxy{
		Transport: transport,
		Rewrite: func(pr *httputil.ProxyRequest) {
			pr.SetURL(u)
			pr.Out.URL.Path = "/api" + strings.TrimPrefix(pr.In.URL.Path, InsightsPrefix)
			pr.Out.URL.RawPath = ""
			// Allow only API data, concurrency and receipt-opt-in headers, never end-user secrets.
			pr.Out.Header = make(http.Header)
			for _, name := range []string{"Content-Type", "If-Match", "If-None-Match", "X-Insights-Diagnostics", "X-Insights-Cache", "X-Insights-Revision-Message", "Paprika-Managed-By", "Paprika-Managed-Source", "Paprika-Managed-Adopt"} {
				if v := pr.In.Header.Get(name); v != "" {
					pr.Out.Header.Set(name, v)
				}
			}
			pr.Out.Header.Set("Accept", "application/json")
			// Forward gzip explicitly so Go's http.Transport does not transparently
			// decompress Insights' compressed JSON only to send raw JSON to the browser.
			// When the client does not advertise gzip, pin identity so Insights skips
			// unnecessary compression.
			if acceptsGzipEncoding(pr.In.Header.Get("Accept-Encoding")) {
				pr.Out.Header.Set("Accept-Encoding", "gzip")
			} else {
				pr.Out.Header.Set("Accept-Encoding", "identity")
			}
			pr.Out.Header.Set("Authorization", "Bearer "+token)
			if delegated, ok := pr.In.Context().Value(insightsObserveTokenKey{}).(string); ok {
				pr.Out.Header.Set("X-Paprika-Observe-Token", delegated)
			}
			if stamp, ok := pr.In.Context().Value(insightsRevisionStampKey{}).(insightsRevisionStamp); ok {
				setInsightsRevisionHeaders(pr.Out.Header, stamp)
			}
		},
		ModifyResponse: func(resp *http.Response) error {
			resp.Header.Del("Set-Cookie")
			if resp.StatusCode >= 300 && resp.StatusCode < 400 && resp.StatusCode != http.StatusNotModified {
				return errors.New("unexpected service redirect")
			}
			return nil
		},
		ErrorHandler: func(w http.ResponseWriter, _ *http.Request, _ error) {
			insightsProxyError(w, http.StatusBadGateway, "Insights service is unavailable")
		},
	}
	return proxy, nil
}

// insightsRevisionStamp is who is writing and from where, read from the request context by the proxy handler. It comes
// from the authenticated principal and the in-process caller, never from the browser's headers, so a revision cannot
// name another author. Only the subject and display name are kept; the email address is never forwarded. The name is
// percent-encoded so the header stays ASCII.
type insightsRevisionStamp struct {
	subject  string
	name     string
	source   string
	projects string
}

type insightsRevisionStampKey struct{}

func revisionStampFor(ctx context.Context) insightsRevisionStamp {
	stamp := insightsRevisionStamp{source: "ui", projects: "*"}
	if principal := auth.PrincipalFromContext(ctx); principal != nil && principal.Subject != "" {
		stamp.subject = principal.Subject
		stamp.name = url.PathEscape(principal.Name)
	}
	if revisionsource.From(ctx) == revisionsource.MCP {
		stamp.source = "mcp"
	}
	if projects := auth.AllowedProjectsFromContext(ctx); len(projects) > 0 {
		stamp.projects = strings.Join(projects, ",")
	}
	return stamp
}

func setInsightsRevisionHeaders(header http.Header, stamp insightsRevisionStamp) {
	if stamp.subject != "" {
		header.Set("X-Paprika-Revision-Author-Subject", stamp.subject)
		if stamp.name != "" {
			header.Set("X-Paprika-Revision-Author-Name", stamp.name)
		}
	}
	header.Set("X-Paprika-Revision-Source", stamp.source)
	if stamp.projects != "" {
		header.Set(insights.InsightsProjectsHeader, stamp.projects)
	}
}

func insightsProxyRequestHandler(proxy http.Handler, cfg auth.Config, issuer string) http.Handler {
	var delegatedCache observeTokenCache
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasPrefix(r.URL.Path, InsightsPrefix+"/") {
			insightsProxyError(w, 404, "Insights endpoint not found")
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), insightsProxyContextTimeout)
		defer cancel()
		ctx = context.WithValue(ctx, insightsRevisionStampKey{}, revisionStampFor(ctx))
		if issuer != "" {
			principal := auth.PrincipalFromContext(ctx)
			if principal == nil || principal.Subject == "" {
				insightsProxyError(w, http.StatusUnauthorized, "authentication required")
				return
			}
			delegated, err := delegatedCache.getOrMint(cfg.TokenSecret, issuer, principal, func() (string, error) {
				tok, mintErr := auth.IssueTokenWithOptions(auth.TokenOptions{
					Subject: principal.Subject, Email: principal.Email, Name: principal.Name,
					EmailVerified: principal.EmailVerified,
					Groups:        append([]string{}, principal.Groups...),
					Agent:         principal.Agent,
					Audience:      "paprika-observability", Issuer: issuer, Scope: "paprika:observe",
					TTL: insightsObserveTokenTTL, Secret: cfg.TokenSecret,
				})
				if mintErr != nil {
					return "", fmt.Errorf("issue delegated observability token: %w", mintErr)
				}
				return tok, nil
			})
			if err != nil {
				insightsProxyError(w, 503, "Observability authorization is unavailable")
				return
			}
			ctx = context.WithValue(ctx, insightsObserveTokenKey{}, delegated)
		}
		r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
		proxy.ServeHTTP(w, r.WithContext(ctx))
	})
}

func insightsProxyError(w http.ResponseWriter, status int, message string) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]string{"error": message}) //nolint:errcheck // The status is already written; a failed error response cannot be recovered.
}

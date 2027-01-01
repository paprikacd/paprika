package apiserver

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/benebsworth/paprika/internal/api/auth"
	"github.com/benebsworth/paprika/internal/insights"
)

func insightsAuthConfig(actions ...string) auth.Config {
	return auth.Config{Enabled: true, TokenSecret: []byte("browser-token-signing-secret"), RBACRules: []auth.RBACRule{{Subjects: []string{"reader"}, Actions: actions, Resources: []string{"insights"}, Namespaces: []string{"*"}}}}
}

func TestInsightsProxyAuthenticationAuthorizationAndHeaders(t *testing.T) {
	const serviceToken = "service-token-with-at-least-32-characters"
	calls := 0
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		allowedPath := r.URL.Path == "/api/query" || r.URL.Path == "/api/logs/query" || r.URL.Path == "/api/profiles/compare" || r.URL.Path == "/api/alert-rules/test"
		if !allowedPath || r.Header.Get("Authorization") != "Bearer "+serviceToken || r.Header.Get("Cookie") != "" || r.Header.Get("X-Forwarded-For") != "" || r.Header.Get("X-Injected") != "" {
			t.Errorf("unexpected proxied request: %s headers=%v", r.URL.Path, r.Header)
		}
		_, _ = io.WriteString(w, `{"series":[]}`)
	}))
	defer upstream.Close()
	cfg := insightsAuthConfig("read")
	h, err := NewInsightsProxy(context.Background(), cfg, upstream.URL, serviceToken)
	if err != nil {
		t.Fatal(err)
	}
	token, err := auth.IssueTokenWithOptions(auth.TokenOptions{Subject: "reader", Email: "reader@example.test", Name: "Reader", Secret: cfg.TokenSecret, Audience: auth.ConsoleAPIAudience})
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		method, path, token string
		status              int
	}{
		{"POST", "/api/insights/query", "", 401},
		{"PUT", "/api/insights/dashboards/demo", token, 403},
		{"POST", "/api/insights/alert-rules/rule-1/evaluate", token, 403},
		{"POST", "/api/insights/alert-rules/rule-1/silence", token, 403},
		{"POST", "/api/insights/query", token, 200},
		{"POST", "/api/insights/logs/query", token, 200},
		{"POST", "/api/insights/profiles/compare", token, 200},
		{"POST", "/api/insights/alert-rules/test", token, 200},
	} {
		r := httptest.NewRequestWithContext(context.Background(), tc.method, tc.path, strings.NewReader(`{}`))
		r.Header.Set("Authorization", "Bearer "+tc.token)
		r.Header.Set("Cookie", "private=user-cookie")
		r.Header.Set("X-Forwarded-For", "spoofed")
		r.Header.Set("X-Injected", "private-data")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != tc.status {
			t.Errorf("%s %s returned %d: %s", tc.method, tc.path, w.Code, w.Body)
		}
	}
	if calls != 4 {
		t.Fatalf("unexpected number of proxied requests: %d", calls)
	}
}

func TestInsightsProxyDashboardLifecycleAgainstRealService(t *testing.T) {
	const serviceToken = "service-token-with-at-least-32-characters"
	store, err := insights.OpenStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	service, err := insights.NewServer(insights.Config{Token: serviceToken}, store)
	if err != nil {
		t.Fatal(err)
	}
	upstream := httptest.NewServer(service.Handler())
	defer upstream.Close()
	cfg := insightsAuthConfig("write")
	h, err := NewInsightsProxy(context.Background(), cfg, upstream.URL, serviceToken)
	if err != nil {
		t.Fatal(err)
	}
	proxy := httptest.NewServer(h)
	defer proxy.Close()
	token, err := auth.IssueTokenWithOptions(auth.TokenOptions{Subject: "reader", Email: "reader@example.test", Name: "Reader", Secret: cfg.TokenSecret, Audience: auth.ConsoleAPIAudience})
	if err != nil {
		t.Fatal(err)
	}
	document := `{"schemaVersion":1,"id":"production","title":"Production","timeRange":"1h","refreshInterval":0,"widgets":[]}`
	var etag string
	for _, tc := range []struct {
		method, path, body string
		status             int
	}{
		{"PUT", "/api/insights/dashboards/production", document, 200},
		{"GET", "/api/insights/dashboards/production", "", 200},
		{"GET", "/api/insights/dashboards", "", 200},
		{"DELETE", "/api/insights/dashboards/production", "", 204},
		{"GET", "/api/insights/dashboards/production", "", 404},
	} {
		req, err := http.NewRequestWithContext(context.Background(), tc.method, proxy.URL+tc.path, strings.NewReader(tc.body))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Authorization", "Bearer "+token)
		if tc.method == "DELETE" {
			req.Header.Set("If-Match", etag)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		body, _ := io.ReadAll(resp.Body)
		if closeErr := resp.Body.Close(); closeErr != nil {
			t.Fatal(closeErr)
		}
		if resp.StatusCode != tc.status {
			t.Fatalf("%s %s: %d %s", tc.method, tc.path, resp.StatusCode, body)
		}
		if tc.method == "PUT" {
			etag = resp.Header.Get("ETag")
			if etag == "" {
				t.Fatal("ETag lost in proxy")
			}
		}
	}
}

func TestInsightsProxyConfigurationAndUnavailableResponse(t *testing.T) {
	for _, endpoint := range []string{"file:///tmp/secret", "http://user:password@service", "https://service/?token=secret", "http://service/subpath"} {
		if _, err := NewInsightsProxy(context.Background(), auth.Config{}, endpoint, strings.Repeat("a", 32)); err == nil {
			t.Fatalf("unsafe endpoint accepted: %s", endpoint)
		}
	}
	h, err := NewInsightsProxy(context.Background(), auth.Config{}, "", "")
	if err != nil {
		t.Fatal(err)
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequestWithContext(context.Background(), "GET", "/api/insights/providers", nil))
	var response map[string]string
	if w.Code != 503 || json.Unmarshal(w.Body.Bytes(), &response) != nil || response["error"] == "" {
		t.Fatalf("unconfigured service must return JSON 503: %d %s", w.Code, w.Body)
	}
}

func TestInsightsProxyRejectsProjectScopedWildcardGrant(t *testing.T) {
	cfg := insightsAuthConfig("read")
	cfg.RBACRules[0].Resources = []string{"*"}
	cfg.RBACRules[0].Projects = []string{"my-project"}
	h, err := NewInsightsProxy(context.Background(), cfg, "http://127.0.0.1:1", strings.Repeat("a", 32))
	if err != nil {
		t.Fatal(err)
	}
	token, err := auth.IssueTokenWithOptions(auth.TokenOptions{Subject: "reader", Email: "reader@example.test", Name: "Reader", Secret: cfg.TokenSecret, Audience: auth.ConsoleAPIAudience})
	if err != nil {
		t.Fatal(err)
	}
	r := httptest.NewRequestWithContext(context.Background(), "GET", "/api/insights/providers", nil)
	r.Header.Set("Authorization", "Bearer "+token)
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code != 403 {
		t.Fatalf("project-scoped rule granted instance-wide access: %d %s", w.Code, w.Body)
	}
}

func TestInsightsProviderConfigurationRequiresAdmin(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { _, _ = io.WriteString(w, `{}`) }))
	defer upstream.Close()
	for _, tc := range []struct {
		permission, method, path string
		status                   int
	}{
		{"read", "GET", "/api/insights/provider-configs", 403},
		{"write", "GET", "/api/insights/provider-configs", 403},
		{"write", "PUT", "/api/insights/provider-configs/metrics", 403},
		{"write", "DELETE", "/api/insights/provider-configs/metrics", 403},
		{"admin", "GET", "/api/insights/provider-configs", 200},
		{"admin", "PUT", "/api/insights/provider-configs/metrics", 200},
		{"admin", "DELETE", "/api/insights/provider-configs/metrics", 200},
		{"read", "GET", "/api/insights/providers/metrics/metadata?kind=metrics", 200},
		{"read", "POST", "/api/insights/providers/metrics/test", 200},
	} {
		t.Run(tc.permission+" "+tc.method+" "+tc.path, func(t *testing.T) {
			cfg := insightsAuthConfig(tc.permission)
			h, err := NewInsightsProxy(context.Background(), cfg, upstream.URL, strings.Repeat("a", 32))
			if err != nil {
				t.Fatal(err)
			}
			token, err := auth.IssueTokenWithOptions(auth.TokenOptions{Subject: "reader", Email: "reader@example.test", Name: "Reader", Secret: cfg.TokenSecret, Audience: auth.ConsoleAPIAudience})
			if err != nil {
				t.Fatal(err)
			}
			r := httptest.NewRequestWithContext(context.Background(), tc.method, tc.path, strings.NewReader(`{}`))
			r.Header.Set("Authorization", "Bearer "+token)
			w := httptest.NewRecorder()
			h.ServeHTTP(w, r)
			if w.Code != tc.status {
				t.Fatalf("got %d, want %d: %s", w.Code, tc.status, w.Body)
			}
		})
	}
}

func TestInsightsSavedQueryPermissionsAndConditionalHeaders(t *testing.T) {
	const expectedTag = `"saved-query-version"`
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("If-Match") != expectedTag || r.Header.Get("If-None-Match") != "*" {
			t.Errorf("conditional headers lost: %v", r.Header)
		}
		if !strings.HasPrefix(r.URL.Path, "/api/saved-queries") || r.Header.Get("Cookie") != "" {
			t.Errorf("unsafe saved-query proxy request: %s %v", r.URL.Path, r.Header)
		}
		w.Header().Set("ETag", expectedTag)
		_, _ = io.WriteString(w, `{}`)
	}))
	defer upstream.Close()
	for _, tc := range []struct {
		permission, method, path string
		status                   int
	}{
		{"read", "GET", "/api/insights/saved-queries?providerId=metrics", 200},
		{"read", "GET", "/api/insights/saved-queries/requests", 200},
		{"read", "PUT", "/api/insights/saved-queries/requests", 403},
		{"read", "DELETE", "/api/insights/saved-queries/requests", 403},
		{"write", "GET", "/api/insights/saved-queries/requests", 200},
		{"write", "PUT", "/api/insights/saved-queries/requests", 200},
		{"write", "DELETE", "/api/insights/saved-queries/requests", 200},
		{"admin", "PUT", "/api/insights/saved-queries/requests", 200},
	} {
		t.Run(tc.permission+" "+tc.method+" "+tc.path, func(t *testing.T) {
			cfg := insightsAuthConfig(tc.permission)
			h, err := NewInsightsProxy(context.Background(), cfg, upstream.URL, strings.Repeat("a", 32))
			if err != nil {
				t.Fatal(err)
			}
			token, err := auth.IssueTokenWithOptions(auth.TokenOptions{Subject: "reader", Email: "reader@example.test", Name: "Reader", Secret: cfg.TokenSecret, Audience: auth.ConsoleAPIAudience})
			if err != nil {
				t.Fatal(err)
			}
			r := httptest.NewRequestWithContext(context.Background(), tc.method, tc.path, strings.NewReader(`{}`))
			r.Header.Set("Authorization", "Bearer "+token)
			r.Header.Set("Cookie", "private=browser-session")
			r.Header.Set("If-Match", expectedTag)
			r.Header.Set("If-None-Match", "*")
			w := httptest.NewRecorder()
			h.ServeHTTP(w, r)
			if w.Code != tc.status {
				t.Fatalf("got %d, want %d: %s", w.Code, tc.status, w.Body)
			}
			if tc.status == 200 && w.Header().Get("ETag") != expectedTag {
				t.Fatal("ETag response header lost")
			}
		})
	}
}

func TestInsightsApplicationDashboardsIsReadOnly(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/application-dashboards" {
			t.Errorf("unexpected upstream path: %s", r.URL.Path)
		}
		_, _ = io.WriteString(w, `{}`)
	}))
	defer upstream.Close()
	for _, tc := range []struct {
		permission, method string
		status             int
	}{
		{"read", "GET", 200},
		{"read", "PUT", 403},
	} {
		t.Run(tc.permission+" "+tc.method, func(t *testing.T) {
			cfg := insightsAuthConfig(tc.permission)
			h, err := NewInsightsProxy(context.Background(), cfg, upstream.URL, strings.Repeat("a", 32))
			if err != nil {
				t.Fatal(err)
			}
			token, err := auth.IssueTokenWithOptions(auth.TokenOptions{Subject: "reader", Email: "reader@example.test", Name: "Reader", Secret: cfg.TokenSecret, Audience: auth.ConsoleAPIAudience})
			if err != nil {
				t.Fatal(err)
			}
			r := httptest.NewRequestWithContext(context.Background(), tc.method, "/api/insights/application-dashboards?namespace=payments&name=checkout", strings.NewReader(`{}`))
			r.Header.Set("Authorization", "Bearer "+token)
			w := httptest.NewRecorder()
			h.ServeHTTP(w, r)
			if w.Code != tc.status {
				t.Fatalf("got %d, want %d: %s", w.Code, tc.status, w.Body)
			}
		})
	}
}

func TestInsightsSavedQueryLifecycleThroughRealService(t *testing.T) {
	const serviceToken = "service-token-with-at-least-32-characters"
	store, err := insights.OpenStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	service, err := insights.NewServer(insights.Config{Token: serviceToken, Providers: []insights.ProviderConfig{{ID: "metrics", Name: "Metrics", Type: "prometheus", URL: "http://unused-provider:9090"}}}, store)
	if err != nil {
		t.Fatal(err)
	}
	upstream := httptest.NewServer(service.Handler())
	defer upstream.Close()
	cfg := insightsAuthConfig("write")
	h, err := NewInsightsProxy(context.Background(), cfg, upstream.URL, serviceToken)
	if err != nil {
		t.Fatal(err)
	}
	token, err := auth.IssueTokenWithOptions(auth.TokenOptions{Subject: "reader", Email: "reader@example.test", Name: "Reader", Secret: cfg.TokenSecret, Audience: auth.ConsoleAPIAudience})
	if err != nil {
		t.Fatal(err)
	}
	document := `{"schemaVersion":1,"id":"requests","name":"Requests","providerId":"metrics","kind":"metrics","query":"up{service={{service}}}","parameters":[{"name":"service","type":"string"}]}`
	tag := ""
	for _, tc := range []struct {
		method, path, match, noneMatch string
		status                         int
	}{
		{"PUT", "/api/insights/saved-queries/requests", "", "*", 200},
		{"GET", "/api/insights/saved-queries?providerId=metrics", "", "", 200},
		{"GET", "/api/insights/saved-queries/requests", "", "", 200},
		{"GET", "/api/insights/saved-queries/requests", "", "current", 304},
		{"PUT", "/api/insights/saved-queries/requests", `"stale"`, "", 412},
		{"DELETE", "/api/insights/saved-queries/requests", "", "", 428},
		{"DELETE", "/api/insights/saved-queries/requests", "current", "", 204},
		{"GET", "/api/insights/saved-queries/requests", "", "", 404},
	} {
		r := httptest.NewRequestWithContext(context.Background(), tc.method, tc.path, strings.NewReader(document))
		r.Header.Set("Authorization", "Bearer "+token)
		for name, value := range map[string]string{"If-Match": tc.match, "If-None-Match": tc.noneMatch} {
			if value == "current" {
				value = tag
			}
			if value != "" {
				r.Header.Set(name, value)
			}
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != tc.status {
			t.Fatalf("%s %s: %d %s", tc.method, tc.path, w.Code, w.Body)
		}
		if tc.method == "PUT" && tc.status == 200 {
			tag = w.Header().Get("ETag")
			if tag == "" {
				t.Fatal("saved query ETag lost")
			}
		}
	}
}

func TestInsightsProxyDelegatesHumanIdentityWithoutForwardingBrowserSecrets(t *testing.T) {
	const serviceToken = "service-token-with-at-least-32-characters"
	const issuer = "https://paprika.example.test"
	cfg := insightsAuthConfig("read")
	verifier, err := auth.NewSelfSignedAuthenticatorForAudience(cfg.TokenSecret, "paprika-observability", issuer)
	if err != nil {
		t.Fatal(err)
	}
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		delegated := r.Header.Get("X-Paprika-Observe-Token")
		if delegated == "" || delegated == "browser-injected" {
			t.Error("missing trusted delegation")
		}
		verification := httptest.NewRequestWithContext(r.Context(), "GET", "/observe/api/providers", nil)
		verification.Header.Set("Authorization", "Bearer "+delegated)
		principal, verifyErr := verifier.Authenticate(auth.WithRequest(r.Context(), verification))
		if verifyErr != nil {
			t.Fatal(verifyErr)
		}
		if principal.Subject != "reader" || principal.Email != "reader@example.test" || !slices.Equal(principal.Groups, []string{"metrics-readers"}) || !slices.Equal(principal.Scopes, []string{"paprika:observe"}) {
			t.Errorf("identity changed: %#v", principal)
		}
		if r.Header.Get("Authorization") != "Bearer "+serviceToken || r.Header.Get("Cookie") != "" {
			t.Error("browser secret leaked")
		}
		_, _ = io.WriteString(w, `{"providers":[]}`)
	}))
	defer upstream.Close()
	h, err := NewInsightsProxy(context.Background(), cfg, upstream.URL, serviceToken, InsightsProxyOptions{ObservabilityIssuer: issuer})
	if err != nil {
		t.Fatal(err)
	}
	token, err := auth.IssueTokenWithOptions(auth.TokenOptions{Subject: "reader", Email: "reader@example.test", Groups: []string{"metrics-readers"}, Secret: cfg.TokenSecret, Audience: auth.ConsoleAPIAudience})
	if err != nil {
		t.Fatal(err)
	}
	r := httptest.NewRequestWithContext(context.Background(), "GET", "/api/insights/providers", nil)
	r.Header.Set("Authorization", "Bearer "+token)
	r.Header.Set("X-Paprika-Observe-Token", "browser-injected")
	r.Header.Set("Cookie", "session=private")
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code != 200 {
		t.Fatalf("request failed: %d %s", w.Code, w.Body)
	}
	if _, err := NewInsightsProxy(context.Background(), auth.Config{}, upstream.URL, serviceToken, InsightsProxyOptions{ObservabilityIssuer: issuer}); err == nil {
		t.Fatal("unauthenticated delegation accepted")
	}
}

func TestInsightsValidateDryRunTakesReadPermissionOnly(t *testing.T) {
	const serviceToken = "service-token-with-at-least-32-characters"
	var upstreamPaths []string
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		upstreamPaths = append(upstreamPaths, r.Method+" "+r.URL.Path)
		_, _ = io.WriteString(w, `{"issues":[],"total":0,"truncated":false}`)
	}))
	defer upstream.Close()
	cfg := insightsAuthConfig("read")
	h, err := NewInsightsProxy(context.Background(), cfg, upstream.URL, serviceToken)
	if err != nil {
		t.Fatal(err)
	}
	token, err := auth.IssueTokenWithOptions(auth.TokenOptions{Subject: "reader", Email: "reader@example.test", Name: "Reader", Secret: cfg.TokenSecret, Audience: auth.ConsoleAPIAudience})
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		method, token string
		status        int
	}{
		{"POST", "", 401},
		{"POST", token, 200},
		{"PUT", token, 403},
	} {
		path := "/api/insights/dashboards/validate"
		if tc.method == "PUT" {
			path = "/api/insights/dashboards/demo"
		}
		r := httptest.NewRequestWithContext(context.Background(), tc.method, path, strings.NewReader(`{}`))
		r.Header.Set("Authorization", "Bearer "+tc.token)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != tc.status {
			t.Errorf("%s %s returned %d: %s", tc.method, path, w.Code, w.Body)
		}
	}
	if len(upstreamPaths) != 1 || upstreamPaths[0] != "POST /api/dashboards/validate" {
		t.Fatalf("upstream saw %v, want only the validate dry run", upstreamPaths)
	}
}

func TestInsightsProxyForwardsOwnershipHeadersAndNoOthers(t *testing.T) {
	const serviceToken = "service-token-with-at-least-32-characters"
	var forwarded http.Header
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		forwarded = r.Header.Clone()
		_, _ = io.WriteString(w, `{}`)
	}))
	defer upstream.Close()
	cfg := insightsAuthConfig("write")
	h, err := NewInsightsProxy(context.Background(), cfg, upstream.URL, serviceToken)
	if err != nil {
		t.Fatal(err)
	}
	token, err := auth.IssueTokenWithOptions(auth.TokenOptions{Subject: "reader", Email: "reader@example.test", Name: "Reader", Secret: cfg.TokenSecret, Audience: auth.ConsoleAPIAudience})
	if err != nil {
		t.Fatal(err)
	}
	r := httptest.NewRequestWithContext(context.Background(), "PUT", "/api/insights/dashboards/demo", strings.NewReader(`{}`))
	r.Header.Set("Authorization", "Bearer "+token)
	r.Header.Set("Paprika-Managed-By", "cli")
	r.Header.Set("Paprika-Managed-Source", "repo/dashboards/demo.json")
	r.Header.Set("Paprika-Managed-Adopt", "true")
	r.Header.Set("X-Injected", "private-data")
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code != http.StatusOK {
		t.Fatalf("managed save returned %d: %s", w.Code, w.Body)
	}
	if forwarded == nil {
		t.Fatal("the save did not reach the service")
	}
	if forwarded.Get("Paprika-Managed-By") != "cli" || forwarded.Get("Paprika-Managed-Source") != "repo/dashboards/demo.json" || forwarded.Get("Paprika-Managed-Adopt") != "true" {
		t.Errorf("ownership headers not forwarded: %v", forwarded)
	}
	if forwarded.Get("X-Injected") != "" {
		t.Errorf("an unlisted header reached the service: %v", forwarded)
	}
}

func TestInsightsConvertTakesReadPermissionOnly(t *testing.T) {
	const serviceToken = "service-token-with-at-least-32-characters"
	var upstreamPaths []string
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		upstreamPaths = append(upstreamPaths, r.Method+" "+r.URL.Path)
		_, _ = io.WriteString(w, `{}`)
	}))
	defer upstream.Close()
	cfg := insightsAuthConfig("read")
	h, err := NewInsightsProxy(context.Background(), cfg, upstream.URL, serviceToken)
	if err != nil {
		t.Fatal(err)
	}
	token, err := auth.IssueTokenWithOptions(auth.TokenOptions{Subject: "reader", Email: "reader@example.test", Name: "Reader", Secret: cfg.TokenSecret, Audience: auth.ConsoleAPIAudience})
	if err != nil {
		t.Fatal(err)
	}
	convert := httptest.NewRequestWithContext(context.Background(), "POST", "/api/insights/dashboards/convert", nil)
	if action, _ := insightsRequestPermission(convert); action != auth.ActionRead {
		t.Fatalf("convert takes %v, want read", action)
	}
	for _, tc := range []struct {
		token  string
		status int
	}{{"", 401}, {token, 200}} {
		r := httptest.NewRequestWithContext(context.Background(), "POST", "/api/insights/dashboards/convert", strings.NewReader(`{}`))
		r.Header.Set("Authorization", "Bearer "+tc.token)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != tc.status {
			t.Errorf("convert with token %q returned %d: %s", tc.token, w.Code, w.Body)
		}
	}
	if len(upstreamPaths) != 1 || upstreamPaths[0] != "POST /api/dashboards/convert" {
		t.Fatalf("upstream saw %v, want only the convert call", upstreamPaths)
	}
}

func TestInsightsProxyProjectScopedDashboards(t *testing.T) {
	const serviceToken = "service-token-with-at-least-32-characters"
	store, err := insights.OpenStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	service, err := insights.NewServer(insights.Config{Token: serviceToken}, store)
	if err != nil {
		t.Fatal(err)
	}
	upstream := httptest.NewServer(service.Handler())
	defer upstream.Close()

	cfg := auth.Config{
		Enabled:     true,
		TokenSecret: []byte("browser-token-signing-secret"),
		RBACRules: []auth.RBACRule{
			{Subjects: []string{"admin"}, Actions: []string{"read", "write"}, Resources: []string{"insights"}, Namespaces: []string{"*"}},
			{Subjects: []string{"payments-dev"}, Actions: []string{"read", "write"}, Resources: []string{"insights"}, Namespaces: []string{"*"}, Projects: []string{"payments"}},
		},
	}
	h, err := NewInsightsProxy(context.Background(), cfg, upstream.URL, serviceToken)
	if err != nil {
		t.Fatal(err)
	}
	adminTok, err := auth.IssueTokenWithOptions(auth.TokenOptions{Subject: "admin", Secret: cfg.TokenSecret, Audience: auth.ConsoleAPIAudience})
	if err != nil {
		t.Fatal(err)
	}
	payTok, err := auth.IssueTokenWithOptions(auth.TokenOptions{Subject: "payments-dev", Secret: cfg.TokenSecret, Audience: auth.ConsoleAPIAudience})
	if err != nil {
		t.Fatal(err)
	}

	call := func(method, path, tok, body string, spoofHeader bool) *httptest.ResponseRecorder {
		r := httptest.NewRequestWithContext(context.Background(), method, path, strings.NewReader(body))
		r.Header.Set("Authorization", "Bearer "+tok)
		r.Header.Set("Content-Type", "application/json")
		if spoofHeader {
			r.Header.Set(insights.InsightsProjectsHeader, "*")
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w
	}

	payDoc := `{"schemaVersion":1,"id":"pay-1","title":"Payments","project":"payments","timeRange":"1h","refreshInterval":0,"widgets":[]}`
	billDoc := `{"schemaVersion":1,"id":"bill-1","title":"Billing","project":"billing","timeRange":"1h","refreshInterval":0,"widgets":[]}`
	if w := call("PUT", "/api/insights/dashboards/pay-1", adminTok, payDoc, false); w.Code != 200 {
		t.Fatalf("admin seed pay-1: %d %s", w.Code, w.Body)
	}
	if w := call("PUT", "/api/insights/dashboards/bill-1", adminTok, billDoc, false); w.Code != 200 {
		t.Fatalf("admin seed bill-1: %d %s", w.Code, w.Body)
	}

	// Project-scoped caller cannot spoof X-Paprika-Insights-Projects: * to access billing or instance-wide providers.
	if w := call("GET", "/api/insights/providers", payTok, "", true); w.Code != 403 {
		t.Fatalf("expected 403 on global /providers, got %d %s", w.Code, w.Body)
	}
	if w := call("GET", "/api/insights/dashboards/bill-1", payTok, "", true); w.Code != 403 {
		t.Fatalf("expected 403 on billing dashboard even with spoofed header, got %d %s", w.Code, w.Body)
	}
	if w := call("GET", "/api/insights/dashboards/pay-1", payTok, "", true); w.Code != 200 {
		t.Fatalf("expected 200 on payments dashboard, got %d %s", w.Code, w.Body)
	}
	w := call("GET", "/api/insights/dashboards", payTok, "", true)
	if w.Code != 200 {
		t.Fatalf("expected 200 on payments list, got %d %s", w.Code, w.Body)
	}
	if strings.Contains(w.Body.String(), "bill-1") || !strings.Contains(w.Body.String(), "pay-1") {
		t.Fatalf("scoped list leaked wrong dashboards: %s", w.Body.String())
	}
}

func TestInsightsProxyRejectsNonCanonicalAndTraversalPaths(t *testing.T) {
	const serviceToken = "service-token-with-at-least-32-characters"
	upstreamHits := 0
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		upstreamHits++
		w.WriteHeader(http.StatusOK)
	}))
	defer upstream.Close()

	cfg := insightsAuthConfig("read")
	h, err := NewInsightsProxy(context.Background(), cfg, upstream.URL, serviceToken)
	if err != nil {
		t.Fatal(err)
	}
	token, err := auth.IssueTokenWithOptions(auth.TokenOptions{
		Subject: "reader", Email: "reader@example.test", Name: "Reader", Secret: cfg.TokenSecret, Audience: auth.ConsoleAPIAudience,
	})
	if err != nil {
		t.Fatal(err)
	}

	cases := []struct {
		method, path, rawPath string
	}{
		{http.MethodGet, "/api/insights/dashboards/../provider-configs", ""},
		{http.MethodPut, "/api/insights/dashboards/../provider-configs/evil", ""},
		{http.MethodPost, "/api/insights/dashboards/pay-1/variable-options/", ""},
		{http.MethodGet, "/api/insights//provider-configs", ""},
		{http.MethodGet, "/api/insights/./provider-configs", ""},
		{http.MethodGet, "/api/insights/dashboards/pay-1", "/api/insights/dashboards/%2e%2e/provider-configs"},
		{http.MethodPut, "/api/insights/provider-configs/p1", "/api/insights/provider-configs%2fp1"},
	}
	for _, tc := range cases {
		req := httptest.NewRequestWithContext(context.Background(), tc.method, tc.path, strings.NewReader(`{}`))
		if tc.rawPath != "" {
			req.URL.RawPath = tc.rawPath
		}
		req.Header.Set("Authorization", "Bearer "+token)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("%s path=%q rawPath=%q returned %d, want 400: %s", tc.method, tc.path, tc.rawPath, rec.Code, rec.Body.String())
		}
	}
	if upstreamHits != 0 {
		t.Fatalf("expected 0 upstream hits for non-canonical paths, got %d", upstreamHits)
	}
}

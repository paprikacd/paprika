package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"

	"sigs.k8s.io/controller-runtime/pkg/client"

	apiserver "github.com/benebsworth/paprika/internal/api"
	"github.com/benebsworth/paprika/internal/api/auth"
	"github.com/benebsworth/paprika/internal/api/mcp"
	"github.com/benebsworth/paprika/internal/api/paprika/stream/v1/streamv1connect"
	"github.com/benebsworth/paprika/internal/api/paprika/v1/v1connect"
	"github.com/benebsworth/paprika/internal/audit"
	"github.com/benebsworth/paprika/internal/cache"
	"github.com/benebsworth/paprika/internal/observabilitygateway"
)

const (
	localMCPTokenSecret = "paprika-local-dev-mcp-signing-secret-64bytes-minimum-padding-key" //nolint:gosec // Local-only loopback HMAC signing secret.
	localMCPConfirmTTL  = 5 * time.Minute
	localMCPTokenTTL    = time.Hour
	localObservePrefix  = "/observe"
)

func localMCPAuthConfig() auth.Config {
	return auth.Config{
		Enabled:     true,
		TokenSecret: []byte(localMCPTokenSecret),
		RBACRules: []auth.RBACRule{{
			Subjects:   []string{"group:paprika-admins", "local-operator"},
			Actions:    []string{"read", "write", "admin"},
			Resources:  []string{"*"},
			Namespaces: []string{"*"},
		}},
	}
}

// registerLocalMCP mounts both real production Paprika MCP surfaces and the real
// Observability Gateway REST API onto the local-dev mux:
//   - /mcp          (Fleet MCP: read + write control plane tools backed by envtest)
//   - /observe/mcp  (Observe + Insights MCP: metrics/logs/traces/profiles, dashboards, alert rules, alert instances, timeline events, native rendering)
//   - /observe/api/* (Observability Gateway REST API: providers, query, explore, catalog, usage, validate)
//
// Requests on loopback without an Authorization header automatically receive a
// locally signed dev bearer token so local MCP clients, curl, and the browser
// observability page work immediately without an OAuth login round-trip. Explicit
// Authorization headers are preserved as-is so OAuth flows can also be tested.
func registerLocalMCP(
	ctx context.Context,
	mux *http.ServeMux,
	publicURL, insightsURL string,
	k8sClient client.Client,
	connectHandler http.Handler,
) error {
	authCfg := localMCPAuthConfig()
	secret := authCfg.TokenSecret

	mcpCache, err := cache.New(ctx, cache.Config{Backend: cache.BackendMemory})
	if err != nil {
		return fmt.Errorf("init local MCP memory cache: %w", err)
	}
	signedIn, err := auth.BuildAuthenticator(ctx, authCfg)
	if err != nil {
		return fmt.Errorf("init local MCP console authenticator: %w", err)
	}
	consoleAuth := localConsoleAuthenticator{signedIn: signedIn}

	if fleetErr := registerLocalFleetMCP(mux, publicURL, secret, consoleAuth, mcpCache, connectHandler); fleetErr != nil {
		return fleetErr
	}
	if observeErr := registerLocalObserveMCP(ctx, mux, publicURL, insightsURL, authCfg, consoleAuth, mcpCache, k8sClient); observeErr != nil {
		return observeErr
	}
	return seedLocalAgents(ctx, mux, publicURL)
}

func registerLocalFleetMCP(
	mux *http.ServeMux,
	publicURL string,
	secret []byte,
	consoleAuth auth.Authenticator,
	mcpCache *cache.Cache,
	connectHandler http.Handler,
) error {
	fleetAuth, err := auth.NewSelfSignedAuthenticatorForAudience(secret, mcp.MCPTokenAudience, publicURL)
	if err != nil {
		return fmt.Errorf("init fleet MCP authenticator: %w", err)
	}
	registry := mcp.NewRegistry()
	if regErr := mcp.RegisterReadTools(registry); regErr != nil {
		return fmt.Errorf("register fleet MCP read tools: %w", regErr)
	}
	if regErr := mcp.RegisterWriteTools(registry); regErr != nil {
		return fmt.Errorf("register fleet MCP write tools: %w", regErr)
	}
	inProcHTTP := &http.Client{Transport: mcp.NewInProcessTransport(connectHandler)}
	mcpClient := v1connect.NewPaprikaServiceClient(inProcHTTP, "http://mcp-in-process")
	streamClient := streamv1connect.NewStreamServiceClient(inProcHTTP, "http://mcp-in-process")
	if regErr := mcp.RegisterStreamTools(registry, streamClient); regErr != nil {
		return fmt.Errorf("register fleet MCP stream tools: %w", regErr)
	}
	srv, err := mcp.NewServer(mcp.ServerConfig{
		Registry:                     registry,
		Authenticator:                fleetAuth,
		ConsoleAuthenticator:         consoleAuth,
		AgentAuthorizer:              auth.NewRBACAuthorizer(localMCPAuthConfig().RBACRules),
		Confirmer:                    mcp.NewConfirmer(mcpCache, localMCPConfirmTTL),
		Auditor:                      audit.NoopAuditor{},
		Cache:                        mcpCache,
		Secret:                       secret,
		PublicURL:                    publicURL,
		AllowDynamicRegistrationOnly: true,
		AccessTTL:                    localMCPTokenTTL,
		RefreshTTL:                   24 * time.Hour,
		Client:                       mcpClient,
	})
	if err != nil {
		return fmt.Errorf("build fleet MCP server: %w", err)
	}
	fleetScopes := string(mcp.ScopeRead) + " " + string(mcp.ScopeWrite)
	mux.Handle("/mcp", withLocalDevBearer(secret, mcp.MCPTokenAudience, publicURL, fleetScopes, srv.Handler()))
	srv.RegisterOAuthRoutes(mux)
	return nil
}

func registerLocalObserveMCP(
	ctx context.Context,
	mux *http.ServeMux,
	publicURL, insightsURL string,
	authCfg auth.Config,
	consoleAuth auth.Authenticator,
	mcpCache *cache.Cache,
	k8sClient client.Client,
) error {
	secret := authCfg.TokenSecret
	observeAuth, err := auth.NewSelfSignedAuthenticatorForAudience(secret, mcp.ObservabilityTokenAudience, publicURL)
	if err != nil {
		return fmt.Errorf("init observe MCP authenticator: %w", err)
	}
	backend := observabilitygateway.NewAuthorizedBackendWithBudget(
		k8sClient,
		auth.NewRBACAuthorizer(authCfg.RBACRules),
		observabilitygateway.DefaultBudgetConfig(),
	)
	usage := observabilitygateway.NewUsageTracker()
	registry := mcp.NewRegistry()
	if regErr := observabilitygateway.RegisterTools(registry, backend, usage); regErr != nil {
		return fmt.Errorf("register observe MCP telemetry tools: %w", regErr)
	}

	insightsProxy, err := apiserver.NewInsightsProxy(
		ctx,
		authCfg,
		insightsURL,
		localInsightsServiceToken,
		apiserver.InsightsProxyOptions{ObservabilityIssuer: publicURL},
	)
	if err != nil {
		return fmt.Errorf("init observe MCP insights proxy: %w", err)
	}
	authoring, err := observabilitygateway.NewInsightsAuthoringClient(insightsProxy, secret, publicURL, audit.NoopAuditor{})
	if err != nil {
		return fmt.Errorf("init observe MCP insights authoring client: %w", err)
	}
	if regErr := observabilitygateway.RegisterInsightsTools(registry, authoring, usage); regErr != nil {
		return fmt.Errorf("register observe MCP insights tools: %w", regErr)
	}

	srv, err := mcp.NewServer(mcp.ServerConfig{
		Registry:                     registry,
		Authenticator:                observeAuth,
		ConsoleAuthenticator:         consoleAuth,
		AgentAuthorizer:              auth.NewRBACAuthorizer(localMCPAuthConfig().RBACRules),
		Confirmer:                    mcp.NewConfirmer(mcpCache, localMCPConfirmTTL),
		Auditor:                      audit.NoopAuditor{},
		Cache:                        mcpCache,
		Secret:                       secret,
		PublicURL:                    publicURL,
		AllowDynamicRegistrationOnly: true,
		AccessTTL:                    localMCPTokenTTL,
		RefreshTTL:                   24 * time.Hour,
		RoutePrefix:                  localObservePrefix,
		ProtocolPath:                 localObservePrefix + "/mcp",
		Audience:                     mcp.ObservabilityTokenAudience,
		SupportedScopes:              []mcp.Scope{mcp.ScopeObserve, mcp.ScopeInsightsWrite},
		DisableConsoleResources:      true,
		RegisterResources:            observabilitygateway.RegisterInsightsAppResources,
		LinkRequestCancellation:      true,
	})
	if err != nil {
		return fmt.Errorf("build observe MCP server: %w", err)
	}

	observeScopes := string(mcp.ScopeObserve) + " " + string(mcp.ScopeInsightsWrite)
	wrapObserve := func(h http.Handler) http.Handler {
		return withLocalDevBearer(secret, mcp.ObservabilityTokenAudience, publicURL, observeScopes, h)
	}
	wrapObserveAPI := func(h http.Handler) http.Handler {
		return withLocalDevBearerFallback(observeAuth, secret, mcp.ObservabilityTokenAudience, publicURL, observeScopes, h)
	}

	mux.Handle(localObservePrefix+"/mcp", wrapObserve(srv.Handler()))
	srv.RegisterOAuthRoutes(mux)
	mux.Handle(localObservePrefix+"/consent", observabilitygateway.ConsentHandler())

	gatewayAPI := observabilitygateway.RequireObserveScope(observeAuth, publicURL, localObservePrefix)
	mux.Handle("GET "+localObservePrefix+"/api/usage", wrapObserveAPI(gatewayAPI(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(usage.Snapshot()) //nolint:errcheck // best-effort JSON response
	}))))
	mux.Handle("GET "+localObservePrefix+"/api/catalog", wrapObserveAPI(gatewayAPI(observabilitygateway.CatalogHandler())))
	mux.Handle("GET "+localObservePrefix+"/api/catalog/{type}", wrapObserveAPI(gatewayAPI(observabilitygateway.CatalogTypeHandler())))
	mux.Handle("POST "+localObservePrefix+"/api/validate", wrapObserveAPI(gatewayAPI(observabilitygateway.ValidateHandler())))
	mux.Handle("GET "+localObservePrefix+"/api/providers", wrapObserveAPI(gatewayAPI(observabilitygateway.DashboardProvidersHandler(backend, usage))))
	mux.Handle("POST "+localObservePrefix+"/api/query", wrapObserveAPI(gatewayAPI(observabilitygateway.DashboardQueryHandler(backend, usage))))
	mux.Handle("POST "+localObservePrefix+"/api/explore", wrapObserveAPI(gatewayAPI(observabilitygateway.DashboardExploreHandler(backend, usage))))
	return nil
}

// withLocalDevBearerFallback guarantees browser requests to local-dev /observe/api/*
// never bounce to /login/ because of a stale console JWT left in localStorage.
func withLocalDevBearerFallback(authenticator auth.Authenticator, secret []byte, audience, issuer, scope string, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		needsMint := strings.TrimSpace(r.Header.Get("Authorization")) == ""
		if !needsMint {
			if _, err := authenticator.Authenticate(auth.WithRequest(r.Context(), r)); err != nil {
				needsMint = true
			}
		}
		if needsMint {
			r = attachLocalDevBearer(r, secret, audience, issuer, scope)
		}
		next.ServeHTTP(w, r)
	})
}

func attachLocalDevBearer(r *http.Request, secret []byte, audience, issuer, scope string) *http.Request {
	token, err := auth.IssueTokenWithOptions(auth.TokenOptions{
		Subject:  "local-operator",
		Email:    "local-operator@paprika.local",
		Name:     "Local Operator",
		Groups:   []string{"paprika-admins"},
		Audience: audience,
		Issuer:   issuer,
		Scope:    scope,
		TTL:      5 * time.Minute,
		Secret:   secret,
	})
	if err != nil {
		return r
	}
	clone := r.Clone(r.Context())
	clone.Header = r.Header.Clone()
	clone.Header.Set("Authorization", "Bearer "+token)
	return clone
}

// withLocalDevBearer attaches a valid locally signed HMAC bearer JWT when no
// Authorization header is supplied so local dev tools and browser requests on
// loopback can query MCP and Observe APIs directly without OAuth friction.
func withLocalDevBearer(secret []byte, audience, issuer, scope string, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.TrimSpace(r.Header.Get("Authorization")) == "" {
			r = attachLocalDevBearer(r, secret, audience, issuer, scope)
		}
		next.ServeHTTP(w, r)
	})
}

package main

import (
	"context"
	"fmt"
	"net/http"
	"time"

	"connectrpc.com/connect"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	observabilityv1alpha1 "github.com/benebsworth/paprika/api/observability/v1alpha1"
	"github.com/benebsworth/paprika/internal/api/auth"
	"github.com/benebsworth/paprika/internal/api/mcp"
	v1 "github.com/benebsworth/paprika/internal/api/paprika/v1"
	"github.com/benebsworth/paprika/internal/api/paprika/v1/v1connect"
	"github.com/benebsworth/paprika/internal/audit"
	"github.com/benebsworth/paprika/internal/cache"
	"github.com/benebsworth/paprika/internal/observabilitygateway"
)

// oneApplication is a fleet with a single application, so an agent has
// something to answer with.
type oneApplication struct {
	v1connect.UnimplementedPaprikaServiceHandler
}

func (oneApplication) QueryApplications(context.Context, *connect.Request[v1.QueryApplicationsRequest]) (*connect.Response[v1.QueryApplicationsResponse], error) {
	return connect.NewResponse(&v1.QueryApplicationsResponse{
		Total: 1, Applications: []*v1.ApplicationSummary{{Identity: &v1.FleetObjectKey{Namespace: "shop", Name: "checkout"}}},
	}), nil
}

// registerAgentSurfaces mounts the production MCP servers of both surfaces,
// with their sign-in, on this fixture's origin. Only what the tools read is
// made up: one application, and one mock telemetry provider.
func registerAgentSurfaces(ctx context.Context, mux *http.ServeMux, config *auth.Config, publicURL string, oneAddress bool) error {
	console, err := auth.BuildAuthenticator(ctx, *config)
	if err != nil {
		return fmt.Errorf("build fixture console authenticator: %w", err)
	}
	store, err := cache.New(ctx, cache.Config{Backend: cache.BackendMemory})
	if err != nil {
		return fmt.Errorf("create fixture MCP cache: %w", err)
	}
	fleet, err := fleetSurface(console)
	if err != nil {
		return err
	}
	if oneAddress {
		fleet.Signals = &mcp.SignalsConfig{Endpoint: publicURL + "/observe/mcp", Authoring: true}
	}
	signals, err := signalSurface(config.TokenSecret, publicURL)
	if err != nil {
		return err
	}
	mux.Handle("/observe/consent", observabilitygateway.ConsentHandler())
	for _, surface := range []*mcp.ServerConfig{fleet, signals} {
		surface.ConsoleAuthenticator = console
		surface.Confirmer = mcp.NewConfirmer(store, time.Minute)
		surface.Cache, surface.Secret, surface.PublicURL = store, config.TokenSecret, publicURL
		surface.AllowDynamicRegistrationOnly = true
		if surface.Authenticator, err = auth.NewSelfSignedAuthenticatorForAudience(config.TokenSecret, surface.Audience, publicURL); err != nil {
			return fmt.Errorf("build fixture %s authenticator: %w", surface.Audience, err)
		}
		srv, err := mcp.NewServer(*surface)
		if err != nil {
			return fmt.Errorf("build fixture %s server: %w", surface.Audience, err)
		}
		mux.Handle(surface.ProtocolPath, srv.Handler())
		srv.RegisterOAuthRoutes(mux)
	}
	return nil
}

func fleetSurface(console auth.Authenticator) (*mcp.ServerConfig, error) {
	_, fleetAPI := v1connect.NewPaprikaServiceHandler(oneApplication{})
	inProcess := &http.Client{Transport: mcp.NewInProcessTransport(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if _, err := console.Authenticate(auth.WithRequest(r.Context(), r)); err != nil {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		fleetAPI.ServeHTTP(w, r)
	}))}
	tools := mcp.NewRegistry()
	if err := mcp.RegisterReadTools(tools); err != nil {
		return nil, fmt.Errorf("register fixture read tools: %w", err)
	}
	if err := mcp.RegisterWriteTools(tools); err != nil {
		return nil, fmt.Errorf("register fixture write tools: %w", err)
	}
	return &mcp.ServerConfig{
		Registry: tools, Audience: mcp.MCPTokenAudience, ProtocolPath: "/mcp",
		Client: v1connect.NewPaprikaServiceClient(inProcess, "http://mcp-in-process"),
	}, nil
}

func signalSurface(secret []byte, publicURL string) (*mcp.ServerConfig, error) {
	scheme := runtime.NewScheme()
	if err := observabilityv1alpha1.AddToScheme(scheme); err != nil {
		return nil, fmt.Errorf("build fixture scheme: %w", err)
	}
	kube := fake.NewClientBuilder().WithScheme(scheme).WithObjects(&observabilityv1alpha1.ObservabilityProvider{
		ObjectMeta: metav1.ObjectMeta{Namespace: "shop", Name: "signals"},
		Spec:       observabilityv1alpha1.ObservabilityProviderSpec{Type: "mock"},
	}).Build()
	everything := auth.NewRBACAuthorizer([]auth.RBACRule{{Subjects: []string{"*"}, Actions: []string{"*"}, Resources: []string{"*"}, Namespaces: []string{"*"}}})
	tools, usage := mcp.NewRegistry(), observabilitygateway.NewUsageTracker()
	backend := observabilitygateway.NewAuthorizedBackendWithBudget(kube, everything, observabilitygateway.DefaultBudgetConfig())
	if err := observabilitygateway.RegisterTools(tools, backend, usage); err != nil {
		return nil, fmt.Errorf("register fixture signal tools: %w", err)
	}
	// Nothing is stored here: a dashboard change gets as far as the permission
	// check and then finds no storage behind it.
	authoring, err := observabilitygateway.NewInsightsAuthoringClient(http.NotFoundHandler(), secret, publicURL, audit.NoopAuditor{})
	if err != nil {
		return nil, fmt.Errorf("build fixture dashboard client: %w", err)
	}
	if err = observabilitygateway.RegisterInsightsTools(tools, authoring, usage); err != nil {
		return nil, fmt.Errorf("register fixture dashboard tools: %w", err)
	}
	return &mcp.ServerConfig{
		Registry: tools, Audience: mcp.ObservabilityTokenAudience, RoutePrefix: "/observe", ProtocolPath: "/observe/mcp",
		SupportedScopes: []mcp.Scope{mcp.ScopeObserve, mcp.ScopeInsightsWrite}, DisableConsoleResources: true,
	}, nil
}
